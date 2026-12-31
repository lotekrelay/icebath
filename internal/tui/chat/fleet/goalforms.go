package fleet

import (
	"context"
	"fmt"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// wanted is what the person fills in for a goal.
type wanted struct {
	session string
	Text    string
	Draft   bool // The server writes the terms.
	Keep    bool // The criteria, the checks and the terms of the goal it replaces stay.
}

type setProps struct {
	open  bool
	goal  *agentv1.Goal // The goal that is set now.
	close func()
	set   func() // Called once the server has the goal, before the form closes.
}

// setGoal is the form for a goal. In a conversation that has not started, the goal starts it.
var setGoal = component.New(func(c *state.Ctx, p setProps) element.Node {
	chat, l := state.Use(c, thread.Current), state.Use(c, link.Current)
	set := link.Do(c, link.Act[wanted]{Name: "Set the goal", Inline: true,
		Done: func(_ wanted, out link.Outcome) {
			p.set()
			p.close()
			l.Tell(link.Notice{ID: "goal", Tone: link.Note, Title: "The goal is set", Body: out.Said})
		},
		Call: func(ctx context.Context, conn link.Conn, w wanted) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).SetGoal(ctx, &agentv1.SetGoalRequest{SessionId: w.session, Profile: chat.Profile,
				Text: w.Text, Draft: w.Draft, Keep: w.Keep, RequestId: request()})
			said := done.GetSaid() // It says the goal again first, and what comes of it last.
			return link.Did(strings.TrimSpace(said[strings.LastIndex(said, "\n\n")+1:])), err
		}})
	// A goal that starts the conversation is set after the form sent it, so its failure shows here rather than as the form's own.
	starts, start := state.UseState(c, false)
	var failed element.Node
	if out, over := set.Outcome(); starts && over && !out.OK() && !set.Pending() {
		failed = ui.Outcome(set)
	}
	done := func() {
		p.close()
		set.Clear()
	}
	title, text := "Set a goal", "The agent goes on by itself until the goal is reached."
	if p.goal != nil {
		title, text = "Set another goal", "It takes the place of “"+p.goal.GetText()+"” and starts with all its turns."
	}
	return ask(askProps[wanted]{title: title, about: text, yes: "Set the goal", open: p.open, close: done, start: wanted{Keep: p.goal != nil}, busy: set.Pending(), extra: failed,
		submit: func(ctx context.Context, w wanted) error {
			w.session = chat.ID
			if start(w.session == ""); w.session != "" {
				return set.Submit(ctx, w)
			}
			chat.Begin(func(id string) {
				w.session = id
				set.Run(w)
			})
			return nil // Setting the goal closes the form, and what goes wrong shows in it.
		},
		fields: func(w state.Binding[wanted]) element.Node {
			var keep element.Node
			if p.goal != nil {
				keep = component.Switch(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: "Keep the terms, criteria and checks there are"},
					Value: w.Field(func(w *wanted) *bool { return &w.Keep })}})
			}
			return component.Col(component.Props{Gap: 1},
				component.TextArea(component.TextAreaProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "What the agent achieves", AutoFocus: true},
					Value: w.Field(func(w *wanted) *string { return &w.Text }), Required: true, Hint: "A line such as verify: go test ./... becomes a term. Ctrl+Enter sets the goal."}}, Rows: 4, MaxRows: 8}),
				component.Col(component.Props{}, component.Switch(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: "Have the model write the terms from this"},
					Value: w.Field(func(w *wanted) *bool { return &w.Draft })}}), keep))
		}})
})

type addProps struct {
	open  bool
	close func()
}

// addCriterion adds something the goal needs beside its terms.
var addCriterion = component.New(func(c *state.Ctx, p addProps) element.Node {
	chat := state.Use(c, thread.Current)
	add := link.Do(c, link.Act[string]{Name: "Add the criterion", Inline: true, Done: func(string, link.Outcome) { p.close() },
		Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).AddSubgoal(ctx, &agentv1.AddSubgoalRequest{SessionId: chat.ID, Profile: chat.Profile, Text: text, RequestId: request()})
			return link.Outcome{}, err
		}})
	return ask(askProps[string]{title: "Add a criterion", about: "The goal is reached only once this is met too.", yes: "Add", open: p.open, close: p.close, submit: add.Submit,
		fields: func(text state.Binding[string]) element.Node {
			return input("Criterion", "The README explains the new option", true, "", text)
		}})
})

// newCheck is what the person fills in for a check.
type newCheck struct{ Command, Freeze string }

// addCheck adds a command that must pass.
var addCheck = component.New(func(c *state.Ctx, p addProps) element.Node {
	chat := state.Use(c, thread.Current)
	add := link.Do(c, link.Act[newCheck]{Name: "Add the check", Inline: true, Done: func(newCheck, link.Outcome) { p.close() },
		Call: func(ctx context.Context, conn link.Conn, check newCheck) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).AddGate(ctx, &agentv1.AddGateRequest{SessionId: chat.ID, Profile: chat.Profile, Command: check.Command,
				Freeze: paths(check.Freeze), RequestId: request()})
			return link.Outcome{}, err
		}})
	return ask(askProps[newCheck]{title: "Add a check", about: "The command runs in the folder of this conversation. The goal is reached only once it passes.", yes: "Add", open: p.open, close: p.close,
		submit: add.Submit, fields: func(check state.Binding[newCheck]) element.Node {
			return component.Col(component.Props{Gap: 1}, input("Command", "go test ./...", true, "", check.Field(func(n *newCheck) *string { return &n.Command })),
				component.TextArea(component.TextAreaProps{TextField: component.TextField{Placeholder: "internal/parser_test.go", Field: component.Field[string]{Props: component.Props{Label: "Files and folders that must stay as they are"},
					Value: check.Field(func(n *newCheck) *string { return &n.Freeze }), Hint: "One on each line, from the folder of this conversation. The check fails when one changes."}}, Rows: 2, MaxRows: 5}))
		}})
})

// paths returns the lines of text that name something.
func paths(text string) []string {
	var all []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			all = append(all, line)
		}
	}
	return all
}

func input(label, example string, first bool, hint string, value state.Binding[string]) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{Placeholder: example, Field: component.Field[string]{Props: component.Props{Label: label, AutoFocus: first},
		Value: value, Required: true, Hint: hint}}})
}

// kinds are the terms a goal has, as the lines of SetGoalRequest.text start.
var kinds = []component.Choice[string]{
	{Item: component.Item{Label: "Outcome", Description: "What is true in the end"}, Value: "outcome"},
	{Item: component.Item{Label: "Verification", Description: "What proves it"}, Value: "verification"},
	{Item: component.Item{Label: "Constraints", Description: "What must not change"}, Value: "constraints"},
	{Item: component.Item{Label: "Boundaries", Description: "What the agent may work on"}, Value: "boundaries"},
	{Item: component.Item{Label: "Stop when blocked", Description: "When it stops and asks"}, Value: "stop when"},
}

// newTerm is what the person fills in for a term.
type newTerm struct{ Kind, Text string }

// lineOf returns the line of a goal's text that sets a term.
func lineOf(t *agentv1.GoalTerm) string {
	kind := strings.ToLower(t.GetTitle())
	if i := slices.IndexFunc(kinds, func(k component.Choice[string]) bool { return k.Label == t.GetTitle() }); i >= 0 {
		kind = kinds[i].Value
	}
	return "\n" + kind + ": " + flat(t.GetText())
}

// addTerm adds a term to the goal, or puts another in the place of the one of its kind. The terms are part of the goal's text, so the
// goal is set again with everything else it has.
var addTerm = component.New(func(c *state.Ctx, p addProps) element.Node {
	chat := state.Use(c, thread.Current)
	add := link.Do(c, link.Act[newTerm]{Name: "Add the term", Inline: true, Done: func(newTerm, link.Outcome) { p.close() },
		Call: func(ctx context.Context, conn link.Conn, term newTerm) (link.Outcome, error) {
			agent := agentv1connect.NewAgentServiceClient(conn)
			now, err := agent.Controls(ctx, &agentv1.ControlsRequest{SessionId: chat.ID, Profile: chat.Profile})
			if err != nil {
				return link.Outcome{}, err
			}
			goal := now.GetControl().GetGoal()
			if goal == nil {
				return link.Judge(false, "The goal ended in the meantime, so there is nothing to add this to.", ""), nil
			}
			_, err = agent.SetGoal(ctx, &agentv1.SetGoalRequest{SessionId: chat.ID, Profile: chat.Profile, Keep: true, RequestId: request(),
				Text: goal.GetText() + "\n" + term.Kind + ": " + flat(term.Text)})
			return link.Outcome{}, err
		}})
	return ask(askProps[newTerm]{title: "Add a term", about: "The goal starts again with this term, and with everything else it has.", yes: "Add", open: p.open, close: p.close,
		start: newTerm{Kind: "verification"}, submit: add.Submit, fields: func(term state.Binding[newTerm]) element.Node {
			return component.Col(component.Props{Gap: 1},
				ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: component.Props{Label: "Kind", AutoFocus: true}, Value: term.Field(func(n *newTerm) *string { return &n.Kind })},
					Choices: component.Choices[string]{Options: kinds}}),
				input("Term", "go test ./... passes", false, "It takes the place of a term of the same kind.", term.Field(func(n *newTerm) *string { return &n.Text })))
		}})
})

// useRemoveTerm returns what takes a term off the goal. No call does that alone, so the goal is set again without it, and its criteria
// and checks are added again. The goal is paused meanwhile, so it can never be found reached before its checks are back.
func useRemoveTerm(c *state.Ctx, reload func()) link.Doing[string, struct{}] {
	chat := state.Use(c, thread.Current)
	return link.Task(c, link.Job[string, struct{}]{Name: "Remove the term", Done: func(string, link.Outcome) { reload() },
		Ask: func(title string) *link.Question {
			return &link.Question{Title: "Remove the term “" + title + "”?", Yes: "Remove",
				Text: "The goal starts again without it, with all its turns and with its criteria and checks. Files that a check keeps as they are count from how they are now."}
		},
		Run: func(ctx context.Context, w *icebath.Client, title string, _ func(struct{})) (link.Outcome, error) {
			return withoutTerm(ctx, link.ConnOf(ctx, w), chat.ID, chat.Profile, title)
		}})
}

func withoutTerm(ctx context.Context, conn link.Conn, id, profile, title string) (link.Outcome, error) {
	agent := agentv1connect.NewAgentServiceClient(conn)
	now, err := agent.Controls(ctx, &agentv1.ControlsRequest{SessionId: id, Profile: profile})
	if err != nil {
		return link.Outcome{}, err
	}
	goal := now.GetControl().GetGoal()
	text, found := goal.GetText(), false
	for _, term := range goal.GetContract() {
		if term.GetTitle() == title {
			found = true
			continue
		}
		text += lineOf(term)
	}
	if !found {
		return gone, nil
	}
	if _, err := agent.SetGoal(ctx, &agentv1.SetGoalRequest{SessionId: id, Profile: profile, Text: text, RequestId: request()}); err != nil {
		return link.Outcome{}, err
	}
	// From here on the goal is another one, so a failure says what is missing from it.
	_, err = agent.PauseGoal(ctx, &agentv1.PauseGoalRequest{SessionId: id, Profile: profile})
	var lost []string
	if err != nil {
		lost = append(lost, link.Sentence(err))
	}
	for _, criterion := range goal.GetSubgoals() {
		if _, err := agent.AddSubgoal(ctx, &agentv1.AddSubgoalRequest{SessionId: id, Profile: profile, Text: criterion, RequestId: request()}); err != nil {
			lost = append(lost, fmt.Sprintf("The criterion “%s” is missing: %s", criterion, link.Sentence(err)))
		}
	}
	for _, check := range goal.GetGates() {
		if _, err := agent.AddGate(ctx, &agentv1.AddGateRequest{SessionId: id, Profile: profile, Command: check.GetCommand(), Freeze: check.GetFrozen(), RequestId: request()}); err != nil {
			lost = append(lost, fmt.Sprintf("The check “%s” is missing: %s", check.GetCommand(), link.Sentence(err)))
		}
	}
	if len(lost) > 0 {
		return link.Outcome{Tone: link.Warned, Said: "The term is gone, but the goal is not complete, so it stays paused.", Detail: strings.Join(lost, "\n"), Next: "Add what is missing and resume the goal."}, nil
	}
	if goal.GetStatus() == "paused" {
		return link.Outcome{}, nil
	}
	_, err = agent.ResumeGoal(ctx, &agentv1.ResumeGoalRequest{SessionId: id, Profile: profile, RequestId: request()})
	return link.Outcome{}, err
}
