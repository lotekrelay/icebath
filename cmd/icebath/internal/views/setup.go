package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/firstrun"
	setupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
)

// setupView is first-run setup: the ways to set up, the steps in order, and what each step still needs.
func setupView() View {
	return View{
		Target: "setup", Title: "Setup", About: "Set up icebath step by step, and come back to any step later",
		Group: GroupSystem, Words: "first run onboarding welcome start steps checklist blank slate reset",
		Render: func(open Open) m.Node { return setupPage(open) },
	}
}

// setupAim is the row the setup list chooses when it shows again, and turn counts each time the view moves the choice.
type setupAim struct {
	// key is the row to choose, empty to choose by the plan
	key string
	// turn changes with each new aim, which draws the list again with key chosen
	turn int
}

// setupPage draws the setup checklist and takes its steps with the user: it opens where a step is set up, records the user coming
// back, runs the checks, and finishes, skips, starts over and resets the run.
var setupPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	state := m.UseStore(c, app.Setup)
	plan := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*setupv1.PlanResponse, error) {
		return setupv1connect.NewSetupServiceClient(conn).Plan(ctx, &setupv1.PlanRequest{})
	}, []string{"readiness"}, state.GetRevision())
	aimed, setAimed := m.UseUpdater(c, setupAim{})
	ended, setEnded := m.UseState(c, "")
	pending, setPending := m.UseState(c, "")
	backup, setBackup := m.UseState(c, "")
	proving, setProving := m.UseUpdater(c, map[string]bool{})
	checks, setChecks := m.UseUpdater(c, map[string]*setupv1.ProveResponse{})
	seen := m.UseRef(c, state)
	mine := m.UseRef(c, new(atomic.Bool))
	mountCtx := viewMountContext(c)

	aim := func(key string) {
		setAimed(func(at setupAim) setupAim { return setupAim{key: key, turn: at.turn + 1} })
	}
	told := func(said string) {
		if said = strings.TrimSpace(said); said != "" {
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Setup"), Text: said, Key: "setup"})
		}
	}
	mark := func(action setupv1.MarkAction, about string) {
		run.Do(w.T("Setup"), func(ctx context.Context, conn core.Conn) error {
			answer, err := setupv1connect.NewSetupServiceClient(conn).Mark(ctx, &setupv1.MarkRequest{About: about, Action: action,
				RequestId: uuid.NewString()})
			told(answer.GetSaid())
			return err
		}, plan.Reload)
	}
	// back records that the user came back from where a step is set up, and moves the choice to the step after it.
	back := func(away setupAway) {
		run.Do(w.T("Setup"), func(ctx context.Context, conn core.Conn) error {
			service := setupv1connect.NewSetupServiceClient(conn)
			if _, err := service.Mark(ctx, &setupv1.MarkRequest{Profile: away.profile, About: away.step,
				Action: setupv1.MarkAction_MARK_ACTION_GONE, RequestId: uuid.NewString()}); err != nil {
				return err
			}
			answer, err := service.Plan(ctx, &setupv1.PlanRequest{Profile: away.profile, After: away.step})
			if err != nil {
				return err
			}
			aim(cmp.Or(answer.GetNext(), setupRunKey))
			return nil
		}, plan.Reload)
	}
	// start begins or resumes the run in way, empty to keep the way chosen, and gives then its answer.
	start := func(way string, then func(ctx context.Context, service setupv1connect.SetupServiceClient, answer *setupv1.PlanResponse) error) {
		run.Do(w.T("Setup"), func(ctx context.Context, conn core.Conn) error {
			service := setupv1connect.NewSetupServiceClient(conn)
			answer, err := service.Start(ctx, &setupv1.StartRequest{Way: way, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			// A resumed run opens on the step where it stopped, which is notice enough.
			told(answer.GetSaid())
			return then(ctx, service, answer)
		}, plan.Reload)
	}
	prove := func(id, title string) {
		setProving(func(held map[string]bool) map[string]bool { return setupWith(held, id, true) })
		run.Do(w.T("Check"), func(ctx context.Context, conn core.Conn) error {
			defer setProving(func(held map[string]bool) map[string]bool { return setupWith(held, id, false) })
			answer, err := setupv1connect.NewSetupServiceClient(conn).Prove(ctx, &setupv1.ProveRequest{Step: id, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			setChecks(func(held map[string]*setupv1.ProveResponse) map[string]*setupv1.ProveResponse {
				next := make(map[string]*setupv1.ProveResponse, len(held)+1)
				for key, value := range held {
					next[key] = value
				}
				next[id] = answer
				return next
			})
			note := core.Note{Tone: core.ToneGood, Title: w.T("Check passed"), Text: w.T("%s: %s", title, answer.GetSaid()), Key: "setup-check-" + id}
			if !answer.GetWorked() {
				note.Tone, note.Title = core.ToneError, w.T("Check failed")
			}
			app.Notify(note)
			return nil
		}, plan.Reload)
	}
	// left is the step the user left the view to take, which the view marks as come back from once nothing lies over it again.
	left := m.UseRef(c, new(atomic.Pointer[setupAway]))
	setLeft := func(away setupAway) {
		val := away
		left.Current.Store(&val)
	}
	// reach opens the view named target for the step the user left to take, and reports whether the client has such a view.
	reach := func(target, argument string, away setupAway) bool {
		if strings.EqualFold(strings.TrimPrefix(target, "/"), "setup") {
			return false
		}
		setLeft(away)
		if nav.Open(target, argument) {
			return true
		}
		left.Current.Store(nil)
		return false
	}
	// command runs the slash command line that sets a step up, when the client has no view for it, and shows what the command asks
	// the window to show or what it answered.
	command := func(line string, away setupAway) {
		ctx := mountCtx()
		go func() {
			answer, err := app.Run(ctx, line)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				app.Fail(line, err)
				return
			}
			action := answer.GetUiAction()
			switch action.GetKind() {
			case slashv1.UiActionKind_UI_ACTION_KIND_UNSPECIFIED:
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
				if reach(action.GetTarget(), action.GetArgument(), away) {
					return
				}
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA, slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
				setLeft(away)
				nav.Setting(action.GetTarget())
				return
			default:
				app.Act(action)
			}
			output := strings.TrimSpace(answer.GetOutput())
			if output == "" {
				back(away)
				return
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: line, Prose: output, Failed: answer.GetOutcome() != "ran", Close: func() { close(); back(away) }})
			})
		}()
	}
	blank := func() {
		nav.Ask(func(close func()) m.Node {
			return setupBlank(setupBlankProps{close: close, done: func(answer *setupv1.BlankResponse) {
				if path := answer.GetBackupPath(); path != "" {
					setBackup(path)
				}
				plan.Reload()
				if said := strings.TrimSpace(answer.GetSaid()); said != "" {
					nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: w.T("Blank slate"), Text: said, Close: close})
					})
				}
			}})
		})
	}
	// take takes a step: it records that the user opened it, then opens where it is set up.
	take := func(step *setupv1.Step) {
		id := step.GetId()
		away := setupAway{profile: link.Reach.Profile, step: id}
		mark(setupv1.MarkAction_MARK_ACTION_VIEW, id)
		line := strings.TrimSpace(step.GetSlash())
		name, argument, _ := strings.Cut(strings.TrimPrefix(line, "/"), " ")
		name, argument = strings.TrimSpace(name), strings.TrimSpace(argument)
		switch key := cmp.Or(step.GetArea(), step.GetSetting()); {
		case name != "" && reach(name, argument, away):
		case key != "":
			setLeft(away)
			nav.Setting(key)
		case name != "" && !strings.EqualFold(name, "setup"):
			command(line, away)
		case id == firstrun.Blank:
			blank()
		default:
			mark(setupv1.MarkAction_MARK_ACTION_GONE, id)
		}
	}
	pickWay := func(ctx context.Context, way string) error {
		conn, err := app.Conn()
		if err != nil {
			return err
		}
		answer, err := setupv1connect.NewSetupServiceClient(conn).Mark(ctx, &setupv1.MarkRequest{About: way, Action: setupv1.MarkAction_MARK_ACTION_WAY,
			RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		told(answer.GetSaid())
		setEnded("")
		plan.Reload()
		aim(cmp.Or(answer.GetWayStep(), answer.GetCurrent(), setupRunKey))
		return nil
	}
	modes := func() {
		options := make([]kit.Option, 0, len(plan.Value.GetWays()))
		for _, way := range plan.Value.GetWays() {
			options = append(options, kit.Option{Value: way.GetId(), Title: cmp.Or(way.GetTitle(), way.GetId()), About: way.GetAbout()})
		}
		current := ""
		if plan.Value.GetProgress().GetWay() != "" {
			current = plan.Value.GetWay()
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("How would you like to set up?"), Options: options, Current: current, Close: close,
				Loading: !plan.Ready, Problem: plan.Problem, Submit: pickWay})
		})
	}
	finish := func() {
		left := setupLeft(plan.Value)
		done := func(ctx context.Context) error {
			conn, err := app.Conn()
			if err != nil {
				return err
			}
			answer, err := setupv1connect.NewSetupServiceClient(conn).Mark(ctx, &setupv1.MarkRequest{Action: setupv1.MarkAction_MARK_ACTION_FINISH,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			told(answer.GetSaid())
			setEnded("finished")
			plan.Reload()
			aim(setupRunKey)
			return nil
		}
		if left == 0 {
			run.Do(w.T("Setup"), func(ctx context.Context, _ core.Conn) error { return done(ctx) })
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Finish setup now?"), Action: w.T("Finish"), Close: close, Run: done,
				Detail: w.N(left, "%d step remaining.", "%d steps remaining.", left),
				About:  w.T("They stay in this list, so you can return to them whenever you like.")})
		})
	}
	skipAll := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Skip remaining steps?"), Action: w.T("Skip them"), Close: close,
				About: w.T("Finishing setup marks every remaining step as skipped. You can return to any of them later in this view."),
				Run: func(ctx context.Context) error {
					conn, err := app.Conn()
					if err != nil {
						return err
					}
					answer, err := setupv1connect.NewSetupServiceClient(conn).Skip(ctx, &setupv1.SkipRequest{RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					if answer.GetSkipped() {
						setEnded("skipped")
					} else {
						told(w.T("Setup was not running, so nothing was skipped."))
					}
					plan.Reload()
					aim(setupRunKey)
					return nil
				}})
		})
	}
	again := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Start setup over?"), Action: w.T("Start over"), Close: close,
				About: w.T("Skipped and reviewed steps become active again. Checks that passed stay passed, and no setting changes."),
				Run: func(ctx context.Context) error {
					mine.Current.Store(true)
					conn, err := app.Conn()
					if err != nil {
						return err
					}
					answer, err := setupv1connect.NewSetupServiceClient(conn).Mark(ctx, &setupv1.MarkRequest{Action: setupv1.MarkAction_MARK_ACTION_AGAIN,
						RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					told(answer.GetSaid())
					setEnded("")
					plan.Reload()
					aim(cmp.Or(answer.GetCurrent(), setupRunKey))
					return nil
				}})
		})
	}
	reset := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Reset this profile's settings?"), Danger: true, Action: w.T("Reset"), Close: close,
				About: w.T("Every setting you changed in this profile goes back to its default, and setup starts over. A copy of the settings file " +
					"is kept next to it."),
				Run: func(ctx context.Context) error {
					mine.Current.Store(true)
					conn, err := app.Conn()
					if err != nil {
						return err
					}
					answer, err := setupv1connect.NewSetupServiceClient(conn).Reset(ctx, &setupv1.ResetRequest{RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					if path := answer.GetBackupPath(); path != "" {
						setBackup(path)
					}
					if said := strings.TrimSpace(answer.GetSaid()); said != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Setup"), Text: said, Key: "setup-reset"})
					}
					setEnded("")
					plan.Reload()
					aim(cmp.Or(answer.GetCurrent(), setupRunKey))
					return nil
				}})
		})
	}
	home := func() {
		app.New()
		nav.Home()
	}
	leave := open.Close
	// begin starts the run once the view opens, and acts on the /setup words in its argument.
	begin := func(argument string) {
		words := strings.Fields(argument)
		verb, step := "", ""
		if len(words) > 0 {
			verb = strings.ToLower(words[0])
		}
		if len(words) > 1 {
			step = words[1]
		}
		switch verb {
		case firstrun.Quick, firstrun.Full, firstrun.Blank, firstrun.Import:
			start(verb, func(_ context.Context, _ setupv1connect.SetupServiceClient, answer *setupv1.PlanResponse) error {
				aim(cmp.Or(answer.GetWayStep(), answer.GetCurrent(), setupRunKey))
				if verb == firstrun.Blank {
					setPending(setupDoBlank)
				}
				return nil
			})
			return
		}
		start("", func(ctx context.Context, service setupv1connect.SetupServiceClient, answer *setupv1.PlanResponse) error {
			markStep := func(action setupv1.MarkAction) error {
				aim(step)
				marked, err := service.Mark(ctx, &setupv1.MarkRequest{About: step, Action: action, RequestId: uuid.NewString()})
				told(marked.GetSaid())
				return err
			}
			switch verb {
			case "", "status", "start":
			case "next":
				after, err := service.Plan(ctx, &setupv1.PlanRequest{After: step})
				if err != nil {
					return err
				}
				aim(cmp.Or(after.GetNext(), setupRunKey))
			case "modes":
				setPending(setupDoModes)
			case "test", "try":
				aim(step)
				prove(step, cmp.Or(setupStep(answer, step).GetTitle(), step))
			case "skip":
				if step == "" {
					setPending(setupDoSkip)
					return nil
				}
				return markStep(setupv1.MarkAction_MARK_ACTION_SKIP)
			case "unskip", "restore":
				return markStep(setupv1.MarkAction_MARK_ACTION_UNSKIP)
			case "reviewed":
				return markStep(setupv1.MarkAction_MARK_ACTION_GONE)
			case "finish", "done":
				setPending(setupDoFinish)
			case "again", "restart":
				setPending(setupDoAgain)
			case "reset":
				setPending(setupDoReset)
			default:
				step = words[0]
				return markStep(setupv1.MarkAction_MARK_ACTION_VIEW)
			}
			return nil
		})
	}

	// The view acts on its opening words once, records the user coming back from a step, and starts the run.
	m.UseEffect(c, func() m.Cleanup {
		begin(open.Argument)
		return nil
	}, m.OnMount)
	// The user is back from the step they left to take once nothing lies over the view again.
	m.UseEffect(c, func() m.Cleanup {
		if open.Front {
			if away := left.Current.Swap(nil); away != nil && away.step != "" {
				back(*away)
			}
		}
		return nil
	}, open.Front)
	// A dialog the opening words asked for shows once the plan was read.
	m.UseEffect(c, func() m.Cleanup {
		if pending == "" || !plan.Ready {
			return nil
		}
		setPending("")
		switch pending {
		case setupDoModes:
			modes()
		case setupDoBlank:
			blank()
		case setupDoSkip:
			skipAll()
		case setupDoFinish:
			finish()
		case setupDoAgain:
			again()
		case setupDoReset:
			reset()
		}
		return nil
	}, pending, plan.Ready)
	// A run that ended in any window shows here as ended, and the view tells the user when another window started the run over.
	m.UseEffect(c, func() m.Cleanup {
		if state == seen.Current {
			return nil
		}
		seen.Current = state
		switch state.GetEnded() {
		case "":
		case "replaced":
			if !mine.Current.Swap(false) {
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Setup"), Text: w.T("Another window started setup over."), Key: "setup"})
			}
			setEnded("")
			aim(cmp.Or(state.GetCurrent(), setupRunKey))
		default:
			setEnded(state.GetEnded())
			aim(setupRunKey)
		}
		return nil
	}, state)

	answer := plan.Value
	progress := answer.GetProgress()
	over := progress.GetFinished() != nil
	chosen := progress.GetWay() != "" || over
	way := setupWayTitle(answer)
	steps := map[string]*setupv1.Step{}
	var items []setupItem
	total, done := 0, 0
	if plan.Ready {
		if !chosen {
			for _, offered := range answer.GetWays() {
				items = append(items, setupItem{way: offered})
			}
		}
		for _, step := range answer.GetSteps() {
			steps[step.GetId()] = step
			switch step.GetState() {
			case setupv1.StepState_STEP_STATE_HIDDEN, setupv1.StepState_STEP_STATE_UNSPECIFIED:
				continue
			case setupv1.StepState_STEP_STATE_DONE, setupv1.StepState_STEP_STATE_GONE:
				done++
			}
			total++
			items = append(items, setupItem{step: step})
		}
		items = append(items, setupItem{})
	}
	group := ""
	if !chosen {
		group = w.T("Steps")
	}

	note := w.T("%d of %d done", done, total)
	switch {
	case !plan.Ready:
		note = ""
	case over && ended == "skipped":
		note = w.T("Ended")
	case over:
		note = w.T("Complete")
	case chosen && way != "":
		note = w.T("%s, %d of %d done", way, done, total)
	}

	aimAt := aimed.key
	if aimAt == "" {
		switch {
		case !chosen:
			aimAt = setupWayKey + answer.GetWay()
		case state.GetAttention() == setupv1.Attention_ATTENTION_STEP && state.GetAttentionStep() != "":
			aimAt = state.GetAttentionStep()
		case answer.GetCurrent() != "":
			aimAt = answer.GetCurrent()
		default:
			aimAt = setupRunKey
		}
	}

	runActs := []kit.Action{{Key: "enter", Title: w.T("finish"), Main: true, Run: finish}}
	if over {
		runActs = []kit.Action{{Key: "enter", Title: w.T("start a session"), Main: true, Run: home}}
	}
	runActs = append(runActs,
		kit.Action{Key: "space", Title: w.T("skip the rest"), Off: off(over, w.T("Setup is already over.")), Run: skipAll},
		// Starting over restarts setup, so it takes x, the key that restarts things in the other views.
		kit.Action{Key: "x", Title: w.T("start over"), Run: again},
		kit.Action{Key: "b", Title: w.T("blank slate"), Run: blank},
		kit.Action{Key: "d", Title: w.T("reset settings"), Danger: true, Run: reset},
	)

	modeTitle := w.T("choose setup mode")
	if chosen {
		modeTitle = w.T("change setup mode")
	}

	return m.Box(m.Props{Key: "setup-" + strconv.FormatBool(plan.Ready) + "-" + strconv.Itoa(aimed.turn), Style: kit.Fill()},
		kit.Browse(kit.BrowseProps[setupItem]{
			Page: kit.PageProps{
				Title: w.T("Setup"), Note: note, Close: leave, Busy: run.Busy || (plan.Loading && plan.Ready),
				Actions: []kit.Action{
					{Key: "m", Title: modeTitle, Run: modes,
						Off: off(!plan.Ready, w.T("Setup is still loading."))},
					{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("setup") }},
					{Key: "R", Title: w.T("refresh"), Run: plan.Reload},
				},
			},
			ID:     "setup",
			Items:  items,
			Choose: aimAt,
			Wide:   true,
			Empty: kit.EmptyProps{Loading: !plan.Ready && plan.Problem == "", Problem: plan.Problem, Title: w.T("Nothing to set up"),
				About: w.T("This profile has no setup steps.")},
			Row: func(item setupItem) kit.Row {
				switch {
				case item.way != nil:
					return kit.Row{Key: setupWayKey + item.way.GetId(), Title: cmp.Or(item.way.GetTitle(), item.way.GetId()),
						Note: kit.OneLine(item.way.GetAbout()), Plain: true, Group: w.T("How would you like to set up?")}
				case item.step != nil:
					id := item.step.GetId()
					word, tone := setupStanding(w, item.step, checks[id])
					return kit.Row{Key: id, Title: cmp.Or(item.step.GetTitle(), id), Note: kit.OneLine(cmp.Or(item.step.GetFound().GetSaid(),
						item.step.GetAbout())), Badge: word, Tone: tone, Busy: proving[id], Group: group, Find: id + " " + item.step.GetAbout(),
						Dim: item.step.GetState() == setupv1.StepState_STEP_STATE_SKIPPED}
				}
				return setupRunRow(w, answer, ended, group, done, total)
			},
			Detail: func(item setupItem) m.Node {
				switch {
				case item.way != nil:
					return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Heading(th, cmp.Or(item.way.GetTitle(), item.way.GetId()), item.way.GetAbout()),
						kit.Quiet(th, w.T("Choosing a mode starts setup. You can change setup mode later.")),
					)
				case item.step != nil:
					return setupStepDetail(th, w, item.step, checks[item.step.GetId()])
				}
				return setupRunDetail(th, w, answer, steps, ended, backup, way, done, total)
			},
			Actions: func(item setupItem) []kit.Action {
				switch {
				case item.way != nil:
					id := item.way.GetId()
					return []kit.Action{{Key: "enter", Title: w.T("use this mode"), Main: true, Run: func() {
						run.Do(w.T("Setup"), func(ctx context.Context, _ core.Conn) error { return pickWay(ctx, id) })
					}}}
				case item.step != nil:
					step := item.step
					id, title := step.GetId(), cmp.Or(step.GetTitle(), step.GetId())
					set := step.GetState() == setupv1.StepState_STEP_STATE_DONE || step.GetState() == setupv1.StepState_STEP_STATE_GONE
					placed := step.GetSlash() != "" || step.GetArea() != "" || step.GetSetting() != "" || id == firstrun.Blank
					enter := kit.Action{Key: "enter", Title: w.T("set up"), Main: true, Run: func() { take(step) }}
					switch {
					case !placed:
						enter.Title, enter.Off = w.T("mark done"), off(set, w.T("This step is done."))
					case set:
						enter.Title = w.T("review")
					}
					acts := []kit.Action{enter, {Key: "t", Title: w.T("check"), Run: func() { prove(id, title) },
						Off: cmp.Or(off(!step.GetProves(), w.T("This step has no check.")), off(proving[id], w.T("The check is running.")))}}
					if step.GetState() == setupv1.StepState_STEP_STATE_SKIPPED {
						return append(acts, kit.Action{Key: "space", Title: w.T("restore"),
							Run: func() { mark(setupv1.MarkAction_MARK_ACTION_UNSKIP, id) }})
					}
					return append(acts, kit.Action{Key: "space", Title: w.T("skip"), Off: off(set, w.T("A step that is set up cannot be skipped.")),
						Run: func() { mark(setupv1.MarkAction_MARK_ACTION_SKIP, id) }})
				}
				return runActs
			},
		}))
})
