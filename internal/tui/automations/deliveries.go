package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strconv"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// passage is a row of the Deliveries list: a delivery, or a place that is gone.
type passage struct {
	delivery *runnerv1.Queued
	gone     *runnerv1.DeadTarget
}

func (p passage) key() string {
	if p.gone != nil {
		return "gone/" + p.gone.GetKey()
	}
	return p.delivery.GetId()
}

func (p passage) group() string {
	switch {
	case p.gone != nil:
		return "Places that are gone"
	case p.delivery.GetResendable():
		return "Did not arrive"
	case p.delivery.GetState() == "delivered":
		return "Delivered"
	}
	return "On their way"
}

// deliveries lists what was sent and what waits, what did not arrive first, and the places the server gave up on.
var deliveries = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	useClock(c)
	queued := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*runnerv1.Queued, error) {
		all, err := runnerv1connect.NewRunnerServiceClient(conn).Deliveries(ctx, &runnerv1.DeliveriesRequest{Limit: 500})
		return all.GetDeliveries(), err
	})
	dead := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*runnerv1.DeadTarget, error) {
		all, err := runnerv1connect.NewRunnerServiceClient(conn).DeadTargets(ctx, &runnerv1.DeadTargetsRequest{})
		return all.GetTargets(), err
	})
	reload := func() { queued.Reload(); dead.Reload() }
	state.UseInterval(c, readEvery, reload)
	resend, drop := useResend(c), useDrop(c)
	revive := link.Do(c, link.Act[string]{Name: "Try the place again", Done: func(string, link.Outcome) { reload() },
		Call: func(ctx context.Context, conn link.Conn, key string) (link.Outcome, error) {
			done, err := runnerv1connect.NewRunnerServiceClient(conn).Revive(ctx, &runnerv1.ReviveRequest{Target: key, RequestId: rand.Text()})
			return link.Did(done.GetDone()), err
		}})
	return ui.Show(queued, func(all []*runnerv1.Queued) element.Node {
		return ui.Show(dead, func(gone []*runnerv1.DeadTarget) element.Node {
			var items []passage
			for _, q := range all {
				items = append(items, passage{delivery: q})
			}
			for _, d := range gone {
				items = append(items, passage{gone: d})
			}
			order := []string{"Did not arrive", "Places that are gone", "On their way", "Delivered"}
			slices.SortStableFunc(items, func(a, b passage) int { return slices.Index(order, a.group()) - slices.Index(order, b.group()) })
			return ui.Browse(ui.Browser[passage]{Label: "Deliveries", Items: items, Key: passage.key, Group: passage.group,
				Row: func(p passage) ui.Row {
					if p.gone != nil {
						return ui.Row{State: ui.Failed, Name: first(p.gone.GetAddress()), About: first(p.gone.GetReason()), Status: "gone"}
					}
					q := p.delivery
					return ui.Row{State: marks[q.GetState()], Name: first(cmp.Or(q.GetTitle(), q.GetSource())), About: "to " + first(cmp.Or(q.GetShown(), q.GetAddress())) + ", " + away(words, q.GetUpdated()), Status: q.GetState()}
				},
				Text: func(p passage) string { return p.delivery.GetAddress() + " " + p.delivery.GetError() },
				Commands: func(p passage) []ui.Command {
					var commands []ui.Command
					if p.gone != nil {
						return []ui.Command{ui.Do("Try it again", "r", revive, p.gone.GetKey())}
					}
					if p.delivery.GetResendable() {
						commands = append(commands, ui.Do("Send again", "s", resend, p.delivery.GetId()))
					}
					if p.delivery.GetDroppable() {
						commands = append(commands, ui.Do("Do not send it", "d", drop, p.delivery.GetId()))
					}
					if p.delivery.GetRun() != "" {
						commands = append(commands, ui.Can("Show the run", "v", func() { nav.Open("runs", "show "+p.delivery.GetRun()) }))
					}
					return commands
				},
				Detail: func(p passage) element.Node {
					var facts sheet
					if p.gone != nil {
						facts.add("Address", reveal(p.gone.GetAddress()))
						facts.add("Marked", at(words, p.gone.GetMarked()))
						facts.add("Tried again anyway", at(words, p.gone.GetExpires()))
						return stack(ui.Status(ui.Failed, reveal(p.gone.GetReason())), ui.Quiet("Results skip this place until it is tried again.", ui.Prose), ui.Sheet(facts...))
					}
					q := p.delivery
					var why element.Node
					if q.GetError() != "" {
						why = ui.Status(ui.Failed, reveal(q.GetError()))
					}
					facts.add("To", reveal(cmp.Or(q.GetShown(), q.GetAddress())), spelled(q.GetShown(), q.GetAddress()))
					facts.add("Held", q.GetHeld())
					facts.add("Tries", strconv.Itoa(int(q.GetTries())))
					facts.add("Tries again", at(words, q.GetNext()))
					facts.add("Made", at(words, q.GetCreated()))
					facts.add("Last change", at(words, q.GetUpdated()))
					if q.GetFailure() {
						facts.add("What it says", "That the run failed")
					}
					if q.GetState() == "unknown" {
						facts.add("Unknown", "icebath stopped while it was sent, so it may have arrived.")
					}
					return stack(why, ui.Sheet(facts...))
				},
				Empty: ui.Empty("Nothing was sent yet", "The result of a run goes where its schedule or webhook says, and each delivery is here with how it went.",
					ui.Can("See the runs", "", func() { nav.Open("runs", "") }))})
		})
	})
})

// recordPage is how many entries of the record show at once.
const recordPage = 100

// record is everything the server's ledger holds, the newest first: each try of a run and each try to deliver, back to where the settings
// have it forget.
var record = component.View(func(c *state.Ctx) element.Node {
	words, nav, chat := link.Words(c), state.Use(c, shell.Current), useChat(c)
	offset, move := state.UseState(c, 0)
	kind, setKind := state.UseState(c, "")
	page := link.Load(c, func(ctx context.Context, conn link.Conn) (*runnerv1.AttemptsResponse, error) {
		return runnerv1connect.NewRunnerServiceClient(conn).Attempts(ctx, &runnerv1.AttemptsRequest{Kind: kind, Limit: recordPage, Offset: int32(offset)})
	}, kind, offset)
	state.UseInterval(c, readEvery, page.Reload)
	return ui.Show(page, func(all *runnerv1.AttemptsResponse) element.Node {
		next := map[string]string{"": "run", "run": "delivery", "delivery": ""}[kind]
		older, newer := ui.Can("Older", "b", func() { move(offset + recordPage) }), ui.Can("Newer", "n", func() { move(max(offset-recordPage, 0)) })
		older.Disabled, newer.Disabled = offset+recordPage >= int(all.GetTotal()), offset == 0
		turn := ui.Can(map[string]string{"": "Runs and deliveries", "run": "Runs", "delivery": "Deliveries"}[next], "f", func() { setKind(next); move(0) })
		bar := []ui.Command{turn, newer, older}
		shown := "Nothing on record"
		if n := len(all.GetAttempts()); n > 0 {
			shown = words.Number(offset+1) + " to " + words.Number(offset+n) + " of " + words.Number(int(all.GetTotal()))
		}
		return ui.Page([]element.Node{ui.Quiet(shown, style.Style{MinWidth: 18}), ui.Buttons(false, bar...)}, ui.Browse(ui.Browser[*runnerv1.Attempt]{Label: "Record", Items: all.GetAttempts(), Key: (*runnerv1.Attempt).GetId, Page: bar,
			Row: func(a *runnerv1.Attempt) ui.Row {
				about := word(a.GetSource()) + ", " + away(words, started(a))
				if a.GetKind() == "delivery" {
					about = "to " + first(a.GetAddress()) + ", " + away(words, started(a))
				}
				return ui.Row{State: marks[a.GetStatus()], Name: first(cmp.Or(a.GetTitle(), a.GetSource())), About: about, Status: word(a.GetStatus())}
			},
			Text: func(a *runnerv1.Attempt) string { return a.GetError() + " " + a.GetOutcome() + " " + a.GetSession() },
			Commands: func(a *runnerv1.Attempt) []ui.Command {
				var commands []ui.Command
				if a.GetSession() != "" {
					commands = append(commands, ui.Can("Open the conversation", "o", func() { chat(a.GetSession()) }))
				}
				if a.GetRun() != "" {
					commands = append(commands, ui.Can("Show the run", "v", func() { nav.Open("runs", "show "+a.GetRun()) }))
				}
				return commands
			},
			Detail: func(a *runnerv1.Attempt) element.Node { return attemptDetail(words, a) },
			Empty:  ui.Empty("Nothing is on record", "Each run and each try to deliver a result leaves an entry here.", ui.Can("See the schedules", "", func() { nav.Open("schedules", "") }))}))
	})
})

// attemptDetail shows everything the ledger holds about one try.
func attemptDetail(words *lang.Language, a *runnerv1.Attempt) element.Node {
	var why element.Node
	if a.GetError() != "" {
		state := marks[a.GetStatus()]
		if state == ui.Good {
			state = ui.Attention
		}
		why = ui.Status(state, reveal(a.GetError()))
	}
	var facts sheet
	facts.add("What", a.GetKind()+", try "+strconv.Itoa(int(a.GetNumber())))
	facts.add("Started by", word(a.GetSource()))
	facts.add("To", reveal(a.GetAddress()))
	facts.add("Was due", at(words, a.GetScheduled()))
	facts.add("Started", at(words, a.GetStarted()))
	facts.add("Ended", at(words, a.GetFinished()))
	facts.add("Took", took(words, a.GetStarted(), a.GetFinished()))
	if a.GetFinished() == nil {
		facts.add("Last sign of life", at(words, a.GetProgress()))
	}
	facts.add("Result", word(a.GetOutcome()))
	facts.add("Stopped by", word(a.GetHalt()))
	facts.add("Cause", word(a.GetCause()))
	facts.add("Reason", word(a.GetReason()))
	if a.GetExited() {
		facts.add("Its program ended with", strconv.Itoa(int(a.GetExit())))
	}
	facts.add("Used", spent(words, a.GetInputTokens(), a.GetOutputTokens(), a.GetCost()))
	facts.add("Conversation", a.GetSession())
	return stack(why, ui.Sheet(facts...))
}
