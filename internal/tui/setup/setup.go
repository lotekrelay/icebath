// Package setup is the first run: the steps that take a new person from an empty server to a first reply, shown in the conversation in
// place of its empty state. The steps, their order, their words and what counts as done all come from the server's SetupService.
//
// # In the conversation
//
// [Use] is the conversation's reading of setup. It follows the server, so it changes by itself:
//
//	first := setup.Use(c, setup.Chat{
//		Send:  send,                                       // Sends a message in the open chat, as Enter in the composer does.
//		Field: func() ui.Target { return field.Current }, // The composer.
//	})
//
//	submit := func(text string) {
//		if first.Take(text) {
//			return // Setup is due and nothing can answer yet. It keeps the message and hands it to send once a model answers.
//		}
//		send(text)
//	}
//	if first.Due {
//		empty = first.Steps() // In place of the empty state. The composer stays below it.
//	}
//
// Use stands in for ui.UseArrival of the composer: the composer has the keyboard from the first moment, the steps take it as they appear,
// and the composer gets it back as setup ends. A person who typed before the steps came, or moved to the composer themselves, stays there.
//
// [First.Held] is the message that waits, for the composer to show that it is kept. [First.Give] hands it back to a person who changed
// their mind.
//
// # On a page of its own
//
// A page outside the conversation, such as the one that runs setup again, shows [First.Again] when the person asks for it. It begins a new
// run on the server as it appears, also after one that finished. [Chat.Ended] says when it is over. [First.Due] does not: a run on a
// server where every step is configured is never due.
//
//	first := setup.Use(c, setup.Chat{Ended: func() { run(false) }})
//
// # When an action needs a model
//
// [Needed] is what the window shows when an action fails because no model can answer (link.NeedModel in shell.Place.Sheets). It runs the
// action again once one does.
//
// [Model] is the same choice for a page: connect a provider or run a model on this computer, choose the model, and prove it answers.
package setup

import (
	"cmp"
	"context"
	"slices"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// First is how first-run setup stands for the conversation.
type First struct {
	Due   bool // The server wants something of the person before or beside their first message, so [First.Steps] shows.
	Ready bool // A model can answer.

	// Held is the message that waits for a model, empty when none does. It lasts as long as the window and is never stored here. A message
	// goes out only in the window it was sent in, so after a restart the conversation puts its own copy back into the field as a draft.
	Held string

	take  func(string)
	above ui.Trail // The page as the steps find it, whose composer gives them the keyboard until the person used it.
	steps stepsProps
}

// Take keeps a message while setup is due and nothing can answer it, and reports whether it did. A message kept before gets this one added
// under it. Once the person skipped setup nothing is due, so Take returns false and keeps nothing: the message is sent, the server refuses it
// for want of a model, and the window shows [Needed]. A message kept before the skip goes on waiting and is sent once a model answers.
func (f First) Take(text string) bool {
	if !f.Due || f.Ready || text == "" {
		return false
	}
	if f.Held != "" {
		text = f.Held + "\n" + text
	}
	f.take(text)
	return true
}

// Give returns the message that waits and stops keeping it, so it is not sent. It returns nothing when none waits.
func (f First) Give() string {
	if f.Held != "" {
		f.take("")
	}
	return f.Held
}

// Steps draws the setup steps, one open at a time. It begins the run, or goes on with the one that is open.
func (f First) Steps() element.Node { return element.Provide(ui.Here, f.above, steps(f.steps)) }

// Again draws the steps of a new run, which begins as it appears and takes the place of the one before.
func (f First) Again() element.Node {
	p := f.steps
	p.alone, p.again = "", true
	return steps(p)
}

// Chat is what setup needs of the conversation it shows in.
type Chat struct {
	Send  func(text string) // Sends a message. It gets the one [First.Take] kept once a model answers.
	Field func() ui.Target  // The composer, which has the keyboard whenever setup does not. Nil on a page without one.
	Ended func()            // Runs each time a run of setup ends, finished or skipped, in any window. Nil for a caller that goes by First.Due.
}

// Use is a hook that follows first-run setup of the window's profile.
func Use(c *state.Ctx, chat Chat) First {
	here := state.Use(c, ui.Here)
	held, hold := state.UseState(c, "")
	answered, answer := state.UseState(c, false)
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*setupv1.StateResponse), opts icebath.FollowOptions) error {
		return w.FollowSetup(ctx, nil, emit, opts).Wait()
	})
	told, _ := now.Value()
	due := told.GetAttention() != setupv1.Attention_ATTENTION_UNSPECIFIED
	state.UseEffect(c, func() state.Cleanup {
		if held != "" && told.GetReady() && (answered || !due) {
			hold("")
			chat.Send(held)
		}
		return nil
	}, state.On(held, told.GetReady(), answered, due))
	end := ""
	if told.GetEnded() != "" {
		end = told.GetEnded() + "/" + told.GetStarted().AsTime().String()
	}
	saw := state.UseRef(c, "")
	state.UseEffect(c, func() state.Cleanup {
		if end != "" && end != saw.Current && chat.Ended != nil {
			chat.Ended()
		}
		saw.Current = end
		return nil
	}, state.On(end))
	// The composer has the keyboard from the first moment, before the server said whether setup is due, so what the person types then is
	// theirs. It keeps it until the first thing to choose shows, which takes it only from a person who has not used it yet.
	l, came := state.Use(c, link.Current), state.UseMemo(c, time.Now, state.OnMount)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if chat.Field != nil && !due && here.Take() {
			chat.Field().Focus()
		}
		return nil
	}, state.On(due))
	above := here
	above.Take = func() bool { return here.Take() || !l.Touched(came) }
	return First{Due: due, Ready: told.GetReady(), Held: held, take: hold, above: above,
		steps: stepsProps{alone: told.GetAttentionStep(), revision: told.GetRevision(), held: held != "", answered: func() { answer(true) }}}
}

type stepsProps struct {
	alone    string // The one step to take when setup itself is not due.
	again    bool   // It is a new run, whatever became of the one before.
	revision string // Changes with every step's state.
	held     bool   // A message waits for a model.
	answered func() // Runs once a model answered.
}

// move is what the person did with a step.
type move struct {
	action setupv1.MarkAction
	about  string
	after  string // Without an action: the step the person took, to go on from.
}

var steps = component.New(func(c *state.Ctx, p stepsProps) element.Node {
	at, open := state.UseState(c, p.alone)
	ways, showWays := state.UseState(c, false)
	begun, began := state.UseState(c, !p.again)
	asked := state.UseRef(c, false)
	told, tell := state.UseState[*setupv1.PlanResponse](c, nil) // The plan the last action answered with, until a newer one is read.
	asking, ask := state.UseState(c, true)                      // What is read from now on was asked for after that answer.
	plan := link.Load(c, func(ctx context.Context, conn link.Conn) (*setupv1.PlanResponse, error) {
		if p.alone != "" || p.again {
			return setupv1connect.NewSetupServiceClient(conn).Plan(ctx, &setupv1.PlanRequest{})
		}
		// Start begins the run, and goes on with one that is open.
		return setupv1connect.NewSetupServiceClient(conn).Start(ctx, &setupv1.StartRequest{})
	}, p.alone, p.again)
	state.UseEffect(c, func() state.Cleanup { plan.Reload(); return nil }, state.On(p.revision))
	// A new run begins once, however often the plan is read.
	begin := link.Do(c, link.Act[struct{}]{Name: "Start setup", Inline: true, Done: func(struct{}, link.Outcome) { began(true); plan.Reload() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			_, err := setupv1connect.NewSetupServiceClient(conn).Start(ctx, &setupv1.StartRequest{Rerun: true})
			return link.Outcome{}, err
		}})
	state.UseEffect(c, func() state.Cleanup {
		if p.again && !asked.Current {
			asked.Current = true
			begin.Run(struct{}{})
		}
		return nil
	}, state.OnMount)
	took := link.Do(c, link.Act[move]{Name: "Setup", Inline: true, Done: func(move, link.Outcome) { ask(true); plan.Reload() }, Call: func(ctx context.Context, conn link.Conn, m move) (link.Outcome, error) {
		service := setupv1connect.NewSetupServiceClient(conn)
		var now *setupv1.PlanResponse
		var err error
		to := ""
		if m.action == setupv1.MarkAction_MARK_ACTION_UNSPECIFIED {
			now, err = service.Plan(ctx, &setupv1.PlanRequest{After: m.after})
			to = now.GetNext()
		} else {
			now, err = service.Mark(ctx, &setupv1.MarkRequest{About: m.about, Action: m.action})
			to = now.GetCurrent()
		}
		if err == nil && p.alone == "" && to == "" && now.GetReady() && !now.GetFinished() {
			// Nothing waits any more, and the run ends once it is told so.
			now, err = service.Mark(ctx, &setupv1.MarkRequest{Action: setupv1.MarkAction_MARK_ACTION_FINISH})
		}
		if err != nil {
			return link.Outcome{}, err
		}
		// This answer marks the step the person took as the next one opens, a second or more before the plan is read again. The server can
		// answer from a look at the steps that began before the choice was saved. It accepted the choice, so the step counts as done until
		// the next answer. That one is asked for once this one is here, so its look began after the choice, and it is believed either way.
		for _, step := range now.GetSteps() {
			if step.GetId() == m.after && step.GetState() == setupv1.StepState_STEP_STATE_DUE {
				step.State = setupv1.StepState_STEP_STATE_DONE
			}
		}
		ask(false)
		tell(now)
		open(to)
		return link.Did(now.GetSaid()), nil
	}})
	read, _ := plan.Value()
	state.UseEffect(c, func() state.Cleanup {
		if asking {
			tell(nil)
		}
		return nil
	}, state.On(read))
	leave := link.Do(c, link.Act[struct{}]{Name: "Skip setup", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		_, err := setupv1connect.NewSetupServiceClient(conn).Skip(ctx, &setupv1.SkipRequest{})
		return link.Outcome{}, err
	}})

	if !begun {
		if out, over := begin.Outcome(); over && !out.OK() {
			return component.Col(component.Props{Gap: 1}, ui.Outcome(begin), signin.Buttons(false, ui.Do("Try again", "", begin, struct{}{})))
		}
		return ui.Status(ui.Working, "Starting setup")
	}
	return signin.Steady("plan", plan, func(all *setupv1.PlanResponse) element.Node {
		if told != nil {
			all = told
		}
		shown := slices.DeleteFunc(slices.Clone(all.GetSteps()), func(s *setupv1.Step) bool {
			if p.alone != "" {
				return s.GetId() != p.alone
			}
			return s.GetState() == setupv1.StepState_STEP_STATE_HIDDEN
		})
		current := at
		if current == "" {
			current = all.GetCurrent()
		}
		i := max(0, slices.IndexFunc(shown, func(s *setupv1.Step) bool { return s.GetId() == current }))
		going := "" // The step the person took, while the server answers.
		if m, on := took.On(); on {
			going = cmp.Or(m.after, m.about)
		}
		title := "Set up icebath"
		if p.alone != "" {
			title = "icebath needs one thing"
		}
		var body, about element.Node
		commands := []ui.Command{}
		if len(shown) > 0 {
			step := shown[i]
			about = ui.Quiet(step.GetAbout(), ui.Prose)
			body = stage(stageProps{step: step, blank: step.GetId() == all.GetWayStep(), done: func() { took.Run(move{after: step.GetId()}) },
				reviewed: func() { took.Run(move{action: setupv1.MarkAction_MARK_ACTION_GONE, about: step.GetId()}) }, answered: p.answered}).Key(step.GetId())
			if s := step.GetState(); s == setupv1.StepState_STEP_STATE_DUE && len(shown) > 1 {
				commands = append(commands, ui.Do("Skip this step", "", took, move{action: setupv1.MarkAction_MARK_ACTION_SKIP, about: step.GetId()}))
			}
			if i > 0 {
				commands = append(commands, ui.Can("Step before", "", func() { open(shown[i-1].GetId()) }))
			}
		}
		if ways {
			body = choosingWay(wayProps{ways: all.GetWays(), now: all.GetWay(), back: func() { showWays(false) }, pick: func(id string) {
				showWays(false)
				took.Run(move{action: setupv1.MarkAction_MARK_ACTION_WAY, about: id})
			}})
			about = nil
		} else if p.alone == "" {
			commands = append(commands, ui.Can("Other ways to set up", "", func() { showWays(true) }))
		}
		skip := ui.Do("Skip setup", "", leave, struct{}{})
		var held element.Node
		if p.held {
			held = ui.Status(ui.Working, "Your message is kept and goes out once a model answers.")
		}
		return component.Col(ui.Filling(component.Props{Gap: 1, Label: title, Role: "group", MaxWidth: 104}),
			component.Col(component.Props{FlexShrink: style.Off}, component.Row(component.Props{ColumnGap: 3, FlexWrap: style.On}, ui.Title(title), trail(trailProps{shown, i, going})), about, held),
			ui.Outcome(took), ui.Outcome(leave),
			component.Col(ui.Filling(component.Props{}), body),
			ui.Buttons(false, append(commands, skip)...))
	})
})

type trailProps struct {
	steps []*setupv1.Step
	at    int
	going string // The step that is being saved.
}

// trail shows every step of the run with how it stands, and marks the open one.
var trail = component.New(func(c *state.Ctx, p trailProps) element.Node {
	if len(p.steps) < 2 {
		return nil
	}
	all := make([]element.Node, len(p.steps))
	for i, s := range p.steps {
		mark := map[setupv1.StepState]ui.State{setupv1.StepState_STEP_STATE_DONE: ui.Good, setupv1.StepState_STEP_STATE_GONE: ui.Good}[s.GetState()]
		switch {
		case s.GetId() == p.going:
			mark = ui.Working
		case mark == ui.Plain:
			mark = ui.Off
		}
		words := element.Node(ui.Quiet(s.GetTitle()))
		if i == p.at {
			words = ui.Title(s.GetTitle())
		}
		all[i] = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(mark), words)
	}
	return component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On}, all...)
})

type wayProps struct {
	ways []*setupv1.Way
	now  string
	pick func(string)
	back func()
}

// choosingWay lists the modes of setup.
var choosingWay = component.New(func(c *state.Ctx, p wayProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return component.Col(component.Props{Gap: 1}, component.List(component.ListProps[*setupv1.Way]{Collection: component.Collection[*setupv1.Way]{
		Props: component.Props{Label: "Ways to set up"}, Ref: list, Items: p.ways, ItemKey: (*setupv1.Way).GetId, ItemText: (*setupv1.Way).GetTitle,
		Selected: state.Default(p.now), OnActivate: func(e component.Entry[*setupv1.Way]) { p.pick(e.Key) }},
		Render: func(e component.Entry[*setupv1.Way]) element.Node {
			return component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, component.Text(e.Item.GetTitle(), style.Style{Width: 10, FlexShrink: style.Off}), ui.Quiet(e.Item.GetAbout(), ui.Line))
		}}), ui.Buttons(false, ui.Can("Back", "", p.back)))
})
