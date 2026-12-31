package automations

import (
	"cmp"
	"context"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// origin names what starts runs: a source with the ID of a scheduled job, the name of a webhook or the conversation of a loop. seen changes
// when one of its runs may have started or ended, and has its runs read again.
type origin struct {
	source, id string
	seen       string
}

// usePast is a hook that reads the runs of an origin, the newest first, with the occurrences that were missed among them. The server lists
// only the runs whose conversation is still there with it (Runs), and its record has every one (Attempts), such as a script that ran without
// the agent.
func usePast(c *state.Ctx, o origin, most int32) link.Data[[]*runnerv1.RunSession] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) ([]*runnerv1.RunSession, error) {
		runner := runnerv1connect.NewRunnerServiceClient(conn)
		booked, err := runner.Attempts(ctx, &runnerv1.AttemptsRequest{Source: o.source, Origin: o.id, Kind: "run", Limit: most})
		if err != nil {
			return nil, err
		}
		talks, err := runner.Runs(ctx, &runnerv1.RunsRequest{Source: o.source, Origin: o.id, Limit: most})
		if err != nil {
			return nil, err
		}
		all := make([]*runnerv1.RunSession, len(booked.GetAttempts()))
		for i, a := range booked.GetAttempts() {
			all[i] = &runnerv1.RunSession{Attempt: a}
			for _, r := range talks.GetRuns() {
				if r.GetAttempt().GetRun() == a.GetRun() {
					all[i].Session = r.GetSession()
				}
			}
		}
		return all, nil
	}, o, most)
}

type pastProps struct {
	words *lang.Language
	origin
}

// past shows the last few runs of an origin as facts, for the detail of what starts them.
var past = component.New(func(c *state.Ctx, p pastProps) element.Node {
	return ui.Show(usePast(c, p.origin, 5), func(all []*runnerv1.RunSession) element.Node {
		if len(all) == 0 {
			return ui.Quiet("It has not run yet.")
		}
		var facts sheet
		for _, r := range all {
			a := r.GetAttempt()
			facts.mark(marks[a.GetStatus()], away(p.words, started(a)), outcomeOf(a), reveal(a.GetError()))
		}
		return ui.Sheet(facts...)
	})
})

// outcomeOf says how a try went, and what became of its result where the server says it.
func outcomeOf(a *runnerv1.Attempt) string {
	if a.GetOutcome() == "" {
		return word(a.GetStatus())
	}
	return word(a.GetStatus()) + ", " + word(a.GetOutcome())
}

type historyProps struct {
	title string
	origin
	shut func()
}

// history is a dialog with the runs of one origin, each with what it said in full.
var history = component.New(func(c *state.Ctx, p historyProps) element.Node {
	return reading("Runs of "+p.title, p.shut, func() element.Node { return historyList(p) })
})

var historyList = component.New(func(c *state.Ctx, p historyProps) element.Node {
	words, chat := link.Words(c), useChat(c)
	useClock(c)
	return ui.Show(usePast(c, p.origin, 200), func(all []*runnerv1.RunSession) element.Node {
		return ui.Browse(ui.Browser[*runnerv1.RunSession]{Label: "Runs", Items: all, Key: func(r *runnerv1.RunSession) string { return r.GetAttempt().GetId() },
			Row: func(r *runnerv1.RunSession) ui.Row {
				a := r.GetAttempt()
				return ui.Row{State: marks[a.GetStatus()], Name: words.When(started(a).AsTime().Local()), About: first(cmp.Or(a.GetError(), r.GetSession().GetTitle())), Status: outcomeOf(a)}
			},
			Commands: func(r *runnerv1.RunSession) []ui.Command {
				if r.GetSession() == nil {
					return nil // It had none, or it was deleted.
				}
				return []ui.Command{ui.Can("Open the conversation", "o", func() { p.shut(); chat(r.GetAttempt().GetSession()) })}
			},
			Detail: func(r *runnerv1.RunSession) element.Node {
				a := r.GetAttempt()
				var why, told element.Node
				if a.GetError() != "" {
					why = ui.Status(marks[a.GetStatus()], reveal(a.GetError()))
				}
				if a.GetStatus() != "missed" {
					told = part("What it said", said(spokenBy(a)))
				}
				var facts sheet
				facts.add("Was due", at(words, a.GetScheduled()))
				facts.add("Started", at(words, a.GetStarted()))
				facts.add("Took", took(words, a.GetStarted(), a.GetFinished()))
				facts.add("Used", spent(words, a.GetInputTokens(), a.GetOutputTokens(), a.GetCost()))
				return stack(why, ui.Sheet(facts...), told)
			},
			Empty: ui.Empty("It has not run yet", "Each run is here with what it said, once there is one.", ui.Can("Close", "", p.shut))})
	})
})
