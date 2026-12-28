package install

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// blankWay is the mode that turns optional features off.
const blankWay = "blank"

// blankStep is the step ID for turning them off. The step opens blankPage because it does not have its own settings.
const blankStep = "blank"

// setup makes the server calls for first-run setup.
type setup struct {
	env     *kit.Env
	client  setupv1connect.SetupServiceClient
	visited atomic.Pointer[string] // Step with its settings open, until the user returns.
}

// useSetup returns the component's setup value, which stays the same until the component unmounts.
func useSetup(c *state.Ctx) *setup {
	env := kit.Use(c)
	return state.UseMemo(c, func() *setup {
		return &setup{env: env, client: setupv1connect.NewSetupServiceClient(env.Conn())}
	}, state.OnMount)
}

// useStanding follows the state of setup. If tell is set, it also shows a toast when a run ends in any window.
func (s *setup) useStanding(c *state.Ctx, tell bool) kit.Query[*setupv1.StateResponse] {
	followed := kit.UseFollow(c, func(ctx context.Context, each func(*setupv1.StateResponse)) *icebath.Follower {
		return s.env.Client.FollowSetup(ctx, &setupv1.WatchRequest{}, func(r *setupv1.StateResponse) {
			if tell && r.GetEnded() != "" {
				s.env.Notify(style.Success, kit.T("Setup"), runEnded(r.GetEnded()))
			}
			each(r)
		}, icebath.FollowOptions{}).Follower
	})
	return followed
}

// runEnded describes how a setup run ended.
func runEnded(how string) string {
	switch how {
	case "finished":
		return kit.T("Setup is complete.")
	case "skipped":
		return kit.T("Setup has ended, and the remaining steps were skipped.")
	case "replaced":
		return kit.T("Setup was restarted.")
	}
	return kit.Humanize(how)
}

// usePlan returns the setup steps and loads them again when the revision changes.
func (s *setup) usePlan(c *state.Ctx, revision string) kit.Query[*setupv1.PlanResponse] {
	return kit.UseQuery(c, func(ctx context.Context) (*setupv1.PlanResponse, error) {
		return s.client.Plan(ctx, &setupv1.PlanRequest{})
	}, revision)
}

// useReturn marks a step as reviewed when the component shows again after the user visited the step's settings.
func (s *setup) useReturn(c *state.Ctx, reload func()) {
	state.UseEffect(c, func() state.Cleanup {
		if step := s.visited.Swap(nil); step != nil {
			s.env.Go(kit.T("Setup"), func(ctx context.Context) error {
				defer reload()
				return s.mark(ctx, setupv1.MarkAction_MARK_ACTION_GONE, *step)
			})
		}
		return nil
	}, state.OnMount)
}

// mark records an action in the setup run. If the server did anything else, a toast shows it.
func (s *setup) mark(ctx context.Context, action setupv1.MarkAction, about string) error {
	answer, err := s.client.Mark(ctx, &setupv1.MarkRequest{Action: action, About: about, RequestId: uuid.NewString()})
	if err == nil && answer.GetSaid() != "" {
		s.env.Notify(style.Success, kit.T("Setup"), answer.GetSaid())
	}
	return err
}

// marks returns a Run function for a kit.Action that records a setup action and then calls reload.
func (s *setup) marks(action setupv1.MarkAction, about string, reload func()) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		defer reload()
		return s.mark(ctx, action, about)
	}
}

// begin starts a setup run or continues the current run. If the last run has finished, begin starts a new run.
func (s *setup) begin(ctx context.Context, p *setupv1.PlanResponse, way string) error {
	answer, err := s.client.Start(ctx, &setupv1.StartRequest{
		Way: way, Rerun: p.GetProgress().GetFinished() != nil, RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	if answer.GetResumed() && way == "" {
		s.env.Notify(style.Success, kit.T("Setup"), kit.T("Setup continues where you left off."))
	}
	first := kit.Or(answer.GetWayStep(), answer.GetCurrent())
	if way == blankWay {
		s.env.Push(kit.T("Blank slate"), blankPage(s))
	} else if first != "" {
		s.open(first)
	}
	return nil
}

// open shows a step's page.
func (s *setup) open(id string) {
	s.env.Push(kit.T("Setup step"), stepPage(stepProps{setup: s, id: id}))
}

// next shows the step that follows after. If after is empty, it shows the first step to take.
func (s *setup) next(ctx context.Context, after string) error {
	answer, err := s.client.Plan(ctx, &setupv1.PlanRequest{After: after})
	if err != nil {
		return err
	}
	if answer.GetNext() == "" || answer.GetNext() == after {
		s.env.Notify(style.Success, kit.T("Setup"), kit.T("There are no more steps."))
		return nil
	}
	if after != "" {
		// The next step's page replaces the current page, so that going back leads to the list.
		s.env.Back()
	}
	s.open(answer.GetNext())
	return nil
}

// chooseWay asks for the setup mode.
func (s *setup) chooseWay(p *setupv1.PlanResponse, reload func()) {
	options := make([]kit.Choice, len(p.GetWays()))
	for i, w := range p.GetWays() {
		options[i] = kit.Choice{Value: w.GetId(), Label: w.GetTitle(), About: w.GetAbout()}
		if w.GetId() == p.GetWay() && p.GetProgress().GetStarted() != nil {
			options[i].Badge = kit.T("Chosen")
		}
	}
	s.env.Choose(kit.Choosing{Title: kit.T("How to set up"), Options: options, Pick: func(ctx context.Context, way string) error {
		defer reload()
		progress := p.GetProgress()
		if progress.GetStarted() == nil || progress.GetFinished() != nil {
			return s.begin(ctx, p, way)
		}
		if err := s.mark(ctx, setupv1.MarkAction_MARK_ACTION_WAY, way); err != nil {
			return err
		}
		if way == blankWay {
			s.env.Push(kit.T("Blank slate"), blankPage(s))
		}
		return nil
	}})
}

// resetAction returns the action that resets the profile's settings to their defaults.
func (s *setup) resetAction(reload func()) kit.Action {
	return kit.Action{Label: kit.T("Reset all settings"), Key: "z", Tone: style.Danger,
		Confirm: kit.T("Reset every setting in this profile to its default and start setup over? The settings file is copied first."),
		Run: func(ctx context.Context) error {
			answer, err := s.client.Reset(ctx, &setupv1.ResetRequest{RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			reload()
			tell(s.env, kit.T("Reset all settings"), answer.GetSaid(), copyAt(answer.GetBackupPath(), answer.GetSaid()))
			return nil
		}}
}

// copyAt returns a sentence with the path to the settings file's copy, unless said already mentions the path.
func copyAt(path, said string) string {
	if path == "" || strings.Contains(said, path) {
		return ""
	}
	return kit.T("The settings file was copied to %s.", path)
}

// parseSetup parses the /setup argument and returns the page or the step to open, if any.
func parseSetup(arg string) (page, step string) {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return "", ""
	}
	name := ""
	if len(words) > 1 {
		name = words[1]
	}
	switch verb := strings.ToLower(words[0]); verb {
	case "status", "start", "quick", "full", "import", "finish", "done", "again", "restart", "reset":
		return "", ""
	case "modes", blankWay:
		return verb, ""
	case "next":
		return verb, name
	case "test", "try", "skip", "unskip", "restore", "reviewed":
		if name == "" {
			return "", ""
		}
		return "step", name
	}
	return "step", words[0]
}

// setupView is the first-run setup view.
var setupView = component.New(func(c *state.Ctx, arg string) element.Node {
	s := useSetup(c)
	env := s.env
	every, setEvery := state.UseState(c, false)
	followed := s.useStanding(c, true)
	revision := followed.Value.GetRevision()
	// The plain call provides the state until the stream's first message arrives, and again after a reload.
	asked := kit.UseQuery(c, func(ctx context.Context) (*setupv1.StateResponse, error) {
		return s.client.State(ctx, &setupv1.StateRequest{})
	}, revision)
	plan := s.usePlan(c, revision)
	reload := func() {
		asked.Reload()
		plan.Reload()
	}
	s.useReturn(c, reload)
	once(c, func() {
		switch page, step := parseSetup(arg); page {
		case "step":
			s.open(step)
		case "next":
			env.Go(kit.T("Setup"), func(ctx context.Context) error {
				answer, err := s.client.Plan(ctx, &setupv1.PlanRequest{After: step})
				if err == nil && answer.GetNext() != "" {
					s.open(answer.GetNext())
				}
				return err
			})
		case blankWay:
			env.Push(kit.T("Blank slate"), blankPage(s))
		case "modes":
			env.Go(kit.T("Setup"), func(ctx context.Context) error {
				answer, err := s.client.Plan(ctx, &setupv1.PlanRequest{})
				if err == nil {
					s.chooseWay(answer, reload)
				}
				return err
			})
		}
	})

	p := plan.Value
	started, finished := p.GetProgress().GetStarted() != nil, p.GetProgress().GetFinished() != nil
	begin := kit.T("Start setup")
	switch {
	case finished:
		begin = kit.T("Run setup again")
	case started:
		begin = kit.T("Continue")
	}
	show := kit.T("Show all steps")
	if every {
		show = kit.T("Show only this mode")
	}
	return kit.Body(kit.BodyProps{},
		toolbar([]kit.Action{
			{Label: begin, Key: "s", Primary: true, Disabled: !plan.Loaded, Run: func(ctx context.Context) error {
				defer reload()
				return s.begin(ctx, p, "")
			}},
			{Label: kit.T("Choose a mode"), Key: "m", Disabled: !plan.Loaded, Do: func() { s.chooseWay(p, reload) }},
			{Label: show, Key: "a", Do: func() { setEvery(!every) }},
			{Label: kit.T("Finish"), Key: "f", Hidden: !started || finished, Tone: style.Success,
				Run: s.marks(setupv1.MarkAction_MARK_ACTION_FINISH, "", reload)},
			{Label: kit.T("Skip the rest"), Key: "e", Hidden: finished || !started && !p.GetDue(), Tone: style.Warning,
				Confirm: kit.T("End setup and skip all remaining steps? You can start it again at any time."),
				Run: func(ctx context.Context) error {
					defer reload()
					answer, err := s.client.Skip(ctx, &setupv1.SkipRequest{RequestId: uuid.NewString()})
					if err == nil && !answer.GetSkipped() {
						env.Notify(style.Neutral, kit.T("Setup"), kit.T("Setup is not in progress, so there is nothing to skip."))
					}
					return err
				}},
			{Label: kit.T("Start over"), Key: "g", Hidden: !started, Tone: style.Warning,
				Confirm: kit.T("Start setup over? Skipped and reviewed steps become due again. Your settings do not change."),
				Run:     s.marks(setupv1.MarkAction_MARK_ACTION_AGAIN, "", reload)},
			{Label: kit.T("Blank slate"), Key: "b", Do: func() { env.Push(kit.T("Blank slate"), blankPage(s)) }},
			s.resetAction(reload),
			{Label: kit.T("Reload"), Key: "r", Do: reload},
		}),
		kit.Load(plan, func(p *setupv1.PlanResponse) element.Node {
			var steps []*setupv1.Step
			for _, st := range p.GetSteps() {
				if every || st.GetState() != setupv1.StepState_STEP_STATE_HIDDEN {
					steps = append(steps, st)
				}
			}
			return column(
				setupStanding(p, asked.Value),
				ways(s, p, reload),
				lead(kit.Table(kit.TableProps[*setupv1.Step]{
					Label: kit.T("Steps"), Items: steps, NoSort: true, Empty: kit.T("This window does not have any setup steps."),
					Key:      func(st *setupv1.Step) string { return st.GetId() },
					Selected: state.Default(p.GetCurrent()),
					Columns: []kit.Column[*setupv1.Step]{
						{Title: "", Width: 2, Text: func(st *setupv1.Step) string {
							if st.GetId() == p.GetCurrent() {
								return ">"
							}
							return ""
						}},
						{Title: kit.T("Step"), Width: 22, Text: func(st *setupv1.Step) string { return st.GetTitle() }},
						{Title: kit.T("State"), Width: 20, Text: func(st *setupv1.Step) string { words, _ := stepState(st); return words },
							Tone: func(st *setupv1.Step) style.Tone { _, tone := stepState(st); return tone }},
						{Title: kit.T("Details"), Width: style.Fr(1), Quiet: true, Text: func(st *setupv1.Step) string {
							return kit.Or(st.GetFound().GetSaid(), st.GetAbout())
						}},
					},
					OnOpen:  func(st *setupv1.Step) { s.open(st.GetId()) },
					Actions: func(st *setupv1.Step) []kit.Action { return s.stepActions(st, reload) },
				})),
			)
		}),
	)
})

// setupStanding summarizes the state of setup in one line, with anything the user still has to do.
func setupStanding(p *setupv1.PlanResponse, now *setupv1.StateResponse) element.Node {
	title := func(id string) string {
		for _, st := range p.GetSteps() {
			if st.GetId() == id {
				return st.GetTitle()
			}
		}
		return id
	}
	mode := p.GetWay()
	for _, w := range p.GetWays() {
		if w.GetId() == mode {
			mode = w.GetTitle()
		}
	}
	progress := p.GetProgress()
	said, tone := kit.T("Setup has not started."), style.Primary
	switch {
	case p.GetFinished() || progress.GetFinished() != nil:
		said, tone = kit.T("Setup was completed %s, in the mode %s.", ago(progress.GetFinished()), mode), style.Success
	case progress.GetStarted() != nil:
		said = kit.T("Setup was started %s, in the mode %s.", ago(progress.GetStarted()), mode)
	}
	if !p.GetReady() {
		tone = style.Warning
		needs := make([]string, len(p.GetNeeds()))
		for i, id := range p.GetNeeds() {
			needs[i] = title(id)
		}
		said += " " + kit.T("The agent cannot reply until this is set up: %s.", kit.Language().List(needs...))
	} else if now.GetAttention() == setupv1.Attention_ATTENTION_STEP {
		said += " " + kit.T("One step needs your attention: %s.", title(now.GetAttentionStep()))
	} else if p.GetDue() {
		said += " " + kit.T("Complete the steps below, or skip them.")
	}
	if !p.GetHere() {
		said += " " + kit.T("Steps for the server's computer are shown only on that computer.")
	}
	return kit.Banner(tone, said)
}

// ways offers the setup modes. It returns nil once setup has started.
func ways(s *setup, p *setupv1.PlanResponse, reload func()) element.Node {
	if p.GetProgress().GetStarted() != nil || p.GetProgress().GetFinished() != nil {
		return nil
	}
	return kit.Section(kit.T("Choose how to set up"), kit.Table(kit.TableProps[*setupv1.Way]{
		Label: kit.T("Modes"), Items: p.GetWays(), Rows: 4, NoSort: true,
		Key: func(w *setupv1.Way) string { return w.GetId() },
		Columns: []kit.Column[*setupv1.Way]{
			{Title: kit.T("Mode"), Width: 10, Text: func(w *setupv1.Way) string { return w.GetTitle() }},
			{Title: kit.T("About"), Width: style.Fr(1), Quiet: true, Text: func(w *setupv1.Way) string { return w.GetAbout() }},
		},
		OnOpen: func(w *setupv1.Way) {
			s.env.Go(kit.T("Start setup"), func(ctx context.Context) error {
				defer reload()
				return s.begin(ctx, p, w.GetId())
			})
		},
	}))
}

// stepState describes a step's state and mentions a passed check.
func stepState(st *setupv1.Step) (string, style.Tone) {
	words, tone := "", style.Neutral
	switch st.GetState() {
	case setupv1.StepState_STEP_STATE_DONE:
		words, tone = kit.T("Set up"), style.Success
	case setupv1.StepState_STEP_STATE_GONE:
		words, tone = kit.T("Reviewed"), style.Success
	case setupv1.StepState_STEP_STATE_SKIPPED:
		words = kit.T("Skipped")
	case setupv1.StepState_STEP_STATE_HIDDEN:
		words = kit.T("Not in this mode")
	case setupv1.StepState_STEP_STATE_DUE:
		switch {
		case st.GetNeeded():
			words, tone = kit.T("Needed"), style.Danger
		case st.GetFound().GetLacks():
			words, tone = kit.T("Incomplete"), style.Warning
		default:
			words, tone = kit.T("To do"), style.Warning
		}
	default:
		words = kit.Enum(st.GetState())
	}
	if st.GetProved() {
		words = kit.T("%s, checked", words)
	}
	return words, tone
}

// stepActions returns the actions available in a step's current state.
func (s *setup) stepActions(st *setupv1.Step, reload func()) []kit.Action {
	taken := slices.Contains([]setupv1.StepState{
		setupv1.StepState_STEP_STATE_DONE, setupv1.StepState_STEP_STATE_GONE,
	}, st.GetState())
	skipped := st.GetState() == setupv1.StepState_STEP_STATE_SKIPPED
	return []kit.Action{
		{Label: kit.T("Set up"), Key: "o", Primary: !taken, Hidden: placeOf(st) == "", Run: func(ctx context.Context) error {
			return s.configure(ctx, st)
		}},
		{Label: kit.T("Check that it works"), Key: "c", Hidden: !st.GetProves(), Run: func(ctx context.Context) error {
			defer reload()
			return s.prove(ctx, st)
		}},
		{Label: kit.T("Skip"), Key: "k", Hidden: taken || skipped, Run: s.marks(setupv1.MarkAction_MARK_ACTION_SKIP, st.GetId(), reload)},
		{Label: kit.T("Undo skip"), Key: "u", Hidden: !skipped,
			Run: s.marks(setupv1.MarkAction_MARK_ACTION_UNSKIP, st.GetId(), reload)},
		{Label: kit.T("Mark as reviewed"), Key: "v", Hidden: taken, Run: s.marks(setupv1.MarkAction_MARK_ACTION_GONE, st.GetId(), reload)},
	}
}
