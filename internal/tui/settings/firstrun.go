package settings

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// firstRun shows how setup stands and runs it when the person asks. Opening the page starts nothing.
var firstRun = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, program := state.Use(c, ui.Here), state.Use(c, app.Current)
	running, run := state.UseState(c, noSteps)
	ended, end := state.UseState(c, false)
	// The steps go with whatever of them has the keyboard, and the list that takes their place gets it. A person who is elsewhere, such as in
	// the rail, stays there.
	box, theirs := state.UseRef[*element.Host](c, nil), state.UseRef(c, false)
	leave := func() {
		on := program.Read(app.ActiveElement)
		theirs.Current = on == nil || box.Current != nil && box.Current.Contains(on)
		run(noSteps)
	}
	first := setup.Use(c, setup.Chat{Ended: func() {
		if running != noSteps {
			leave()
			end(true)
		}
	}})
	// The server tells every change of a step, also one made in another window.
	told := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*setupv1.StateResponse), opts icebath.FollowOptions) error {
		return w.FollowSetup(ctx, nil, emit, opts).Wait()
	})
	now, _ := told.Value()
	state.UseLayoutEffect(c, func() state.Cleanup {
		if running == noSteps && theirs.Current {
			theirs.Current = false
			at.Come()
		}
		return nil
	}, state.On(running))
	if running != noSteps {
		body := first.Steps()
		if running == newRun {
			body = first.Again()
		}
		return component.Col(ui.Filling(component.Props{Ref: box, Gap: 1}), component.Row(component.Props{FlexShrink: style.Off}, ui.Buttons(false, ui.Can("Leave it for later", "", leave))), body)
	}
	return standingOf(standingProps{ended: ended, revision: now.GetRevision(), start: func(s steps) { end(false); run(s) }})
})

// steps says which steps of setup the page shows.
type steps uint8

const (
	noSteps steps = iota
	openRun       // Those of the run that was left for later.
	newRun        // Those of a new run, which takes the place of the one before.
)

type standingProps struct {
	ended    bool   // A run ended a moment ago.
	revision string // Changes with every step's state.
	start    func(steps)
}

// standingOf lists the steps of setup with what the server found for each, and offers to run it, to start over, and to reset the settings.
var standingOf = component.New(func(c *state.Ctx, p standingProps) element.Node {
	nav := state.Use(c, shell.Current)
	plan := link.Load(c, func(ctx context.Context, conn link.Conn) (*setupv1.PlanResponse, error) {
		return setupv1connect.NewSetupServiceClient(conn).Plan(ctx, &setupv1.PlanRequest{})
	})
	// The steps are read again under what shows. As a key the revision would take them away for a moment, and the page's keys with them.
	state.UseEffect(c, func() state.Cleanup {
		if p.revision != "" {
			plan.Reload()
		}
		return nil
	}, state.On(p.revision))
	back := link.Do(c, link.Act[string]{Name: "Bring the step back", Done: func(string, link.Outcome) { plan.Reload() }, Call: func(ctx context.Context, conn link.Conn, step string) (link.Outcome, error) {
		done, err := setupv1connect.NewSetupServiceClient(conn).Mark(ctx, &setupv1.MarkRequest{About: step, Action: setupv1.MarkAction_MARK_ACTION_UNSKIP, RequestId: rand.Text()})
		return link.Did(done.GetSaid()), err
	}})
	prove := link.Do(c, link.Act[string]{Name: "Check the step", Done: func(string, link.Outcome) { plan.Reload() }, Call: func(ctx context.Context, conn link.Conn, step string) (link.Outcome, error) {
		done, err := setupv1connect.NewSetupServiceClient(conn).Prove(ctx, &setupv1.ProveRequest{Step: step, RequestId: rand.Text()})
		return link.Judge(done.GetWorked(), done.GetSaid(), ""), err
	}})
	reset := link.Do(c, link.Act[struct{}]{Name: "Reset the settings", Done: func(struct{}, link.Outcome) { plan.Reload() },
		Ask: func(struct{}) *link.Question {
			return &link.Question{Title: "Reset every setting of this profile?", Text: "The server copies the settings file next to itself, brings every setting back to its default, and setup starts over. Your sessions stay.", Yes: "Reset", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := setupv1connect.NewSetupServiceClient(conn).Reset(ctx, &setupv1.ResetRequest{RequestId: rand.Text()})
			return link.Outcome{Said: cmp.Or(done.GetSaid(), "The settings are at their defaults."), Detail: done.GetBackupPath()}, err
		}})
	return ui.Show(plan, func(all *setupv1.PlanResponse) element.Node {
		steps := slices.DeleteFunc(slices.Clone(all.GetSteps()), func(s *setupv1.Step) bool { return s.GetFound().GetAbsent() })
		over := all.GetProgress().GetFinished() != nil
		label, which := "Run setup", newRun
		switch {
		case over:
			label = "Run setup again"
		case all.GetProgress().GetStarted() != nil:
			label, which = "Go on with setup", openRun
		}
		page := []ui.Command{ui.Can(label, "g", func() { p.start(which) }), ui.Do("Reset every setting", "shift+x", reset, struct{}{})}
		at, words := ui.Attention, "The agent cannot reply yet. It needs: "+strings.Join(titles(steps, all.GetNeeds()), ", ")+"."
		switch {
		case p.ended && all.GetReady():
			at, words = ui.Good, "Setup is over, and the agent can reply."
		case p.ended:
			words = "Setup is over. " + words
		case all.GetReady() && over:
			at, words = ui.Good, "Setup is finished, and the agent can reply."
		case all.GetReady():
			at, words = ui.Good, "The agent can reply. Setup was not run to its end."
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Status(at, words), ui.Buttons(false, page...)),
			ui.Browse(ui.Browser[*setupv1.Step]{Label: "steps", Items: steps, Key: (*setupv1.Step).GetId, Page: page,
				Row: func(s *setupv1.Step) ui.Row {
					row := ui.Row{State: ui.Off, Name: s.GetTitle(), About: cmp.Or(s.GetFound().GetSaid(), s.GetAbout()), Status: "not set up"}
					switch {
					case s.GetFound().GetLacks():
						row.State, row.Status = ui.Attention, "incomplete"
					case s.GetProved():
						row.State, row.Status = ui.Good, "works"
					case s.GetFound().GetDone():
						row.State, row.Status = ui.Good, "set up"
					case s.GetNeeded():
						row.State, row.Status = ui.Attention, "needed"
					case s.GetState() == setupv1.StepState_STEP_STATE_SKIPPED:
						row.Status = "skipped"
					}
					return row
				},
				Detail: func(s *setupv1.Step) element.Node {
					facts := []ui.Fact{{Label: "What it does", Value: s.GetAbout()}}
					if s.GetFound().GetSaid() != "" {
						facts = append(facts, ui.Fact{Label: "Found", Value: s.GetFound().GetSaid(), Notes: s.GetFound().GetOffers()})
					}
					if s.GetScope() == setupv1.StepScope_STEP_SCOPE_HOST {
						facts = append(facts, ui.Fact{Label: "Reaches", Value: "The whole computer, not this profile alone"})
					}
					return ui.Sheet(facts...)
				},
				Commands: func(s *setupv1.Step) []ui.Command {
					var commands []ui.Command
					if to := cmp.Or(s.GetSetting(), s.GetArea()); to != "" {
						commands = append(commands, ui.Can("Open its settings", "", func() { nav.Setting(to) }))
					} else if s.GetSlash() != "" {
						commands = append(commands, ui.Can("Run /"+s.GetSlash(), "", func() { nav.Say("/" + s.GetSlash()) }))
					}
					if s.GetProves() && s.GetFound().GetDone() {
						commands = append(commands, ui.Do("Check that it works", "c", prove, s.GetId()))
					}
					if s.GetState() == setupv1.StepState_STEP_STATE_SKIPPED {
						commands = append(commands, ui.Do("Bring it back", "b", back, s.GetId()))
					}
					return commands
				}}))
	})
})

// titles returns the titles of the steps with these IDs.
func titles(steps []*setupv1.Step, ids []string) []string {
	var all []string
	for _, s := range steps {
		if slices.Contains(ids, s.GetId()) {
			all = append(all, s.GetTitle())
		}
	}
	return all
}
