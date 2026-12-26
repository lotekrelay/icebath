package views

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// mcpEventsView is the view for the events MCP servers send the agent: the running subscriptions, and the lasting approvals that let the
// agent subscribe without asking.
func mcpEventsView() View {
	return View{
		Target: "mcp-events", Title: "MCP events", Group: GroupExtend,
		About:  "Events MCP servers send the agent, and the approvals that let it subscribe without asking",
		Words:  "subscriptions notifications deliveries approvals grants",
		Render: func(open Open) m.Node { return mcpEventsPage(open) },
	}
}

// mcpEventsItem is one row in the MCP events view: a subscription, or a lasting approval.
type mcpEventsItem struct {
	// sub is the subscription, or nil in an approval's row
	sub *mcpv1.EventSubscription
	// grant is the lasting approval, or nil in a subscription's row
	grant *mcpv1.EventGrant
	// number is the entry's number in the count of /mcp-events. An approval that belongs to a subscription has number zero
	number int
}

// key returns a key that no other item in the view shares.
func (i mcpEventsItem) key() string {
	if i.sub != nil {
		return "sub:" + i.sub.GetRoute()
	}
	return "grant:" + i.grant.GetServer() + "\x00" + i.grant.GetEvent() + "\x00" + i.grant.GetDeliver()
}

// mcpEventsPage draws the profile's MCP event subscriptions with how their deliveries go, and the lasting approvals, and pauses,
// resumes, removes and forgets them.
var mcpEventsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.EventsResponse, error) {
		return mcpService(conn).Events(ctx, &mcpv1.EventsRequest{})
	}, nil)

	subs := listed.Value.GetSubscriptions()
	items := make([]mcpEventsItem, 0, len(subs)+len(listed.Value.GetGrants()))
	for n, sub := range subs {
		items = append(items, mcpEventsItem{sub: sub, number: n + 1})
	}
	// /mcp-events counts the approvals without a subscription after the subscriptions, and the view counts them the same way.
	lone := len(subs)
	for _, grant := range listed.Value.GetGrants() {
		number := 0
		held := false
		for _, sub := range subs {
			held = held || (sub.GetServer() == grant.GetServer() && sub.GetEvent() == grant.GetEvent() && sub.GetDeliver() == grant.GetDeliver())
		}
		if !held {
			lone++
			number = lone
		}
		items = append(items, mcpEventsItem{grant: grant, number: number})
	}
	choose := ""
	for _, word := range strings.Fields(open.Argument) {
		if n, err := strconv.Atoi(word); err == nil {
			for _, item := range items {
				if item.number == n {
					choose = item.key()
				}
			}
		}
	}

	act := func(action string, sub *mcpv1.EventSubscription) {
		run.Do(w.T("MCP events"), func(ctx context.Context, conn core.Conn) error {
			answer, err := mcpService(conn).EventAction(ctx, &mcpv1.EventActionRequest{Route: sub.GetRoute(), Action: action,
				RequestId: uuid.NewString()})
			if err == nil && answer.GetSaid() != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP events"), Text: answer.GetSaid(), Key: "mcp-events"})
			}
			return err
		}, listed.Reload)
	}
	confirm := func(title, about, action, verb string, item mcpEventsItem) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Danger: true, Action: action, Close: close,
				Run: func(ctx context.Context) error {
					req := &mcpv1.EventActionRequest{Action: verb, RequestId: uuid.NewString()}
					switch {
					case verb == "remove":
						req.Route = item.sub.GetRoute()
					case item.sub != nil:
						req.Server, req.Event = item.sub.GetServer(), item.sub.GetEvent()
					default:
						req.Server, req.Event = item.grant.GetServer(), item.grant.GetEvent()
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.EventActionResponse, error) {
						return mcpService(conn).EventAction(ctx, req)
					})
					if err == nil {
						if said := answer.GetSaid(); said != "" {
							app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP events"), Text: said, Key: "mcp-events"})
						}
						listed.Reload()
					}
					return err
				}})
		})
	}

	// The header says in a few words that events cannot arrive, and the list and each subscription say why.
	unreachable := listed.Value.GetUnreachable()
	note := ""
	switch {
	case unreachable != "":
		note = w.T("Events cannot arrive")
	case len(subs) > 0:
		note = w.N(len(subs), "%d subscription", "%d subscriptions", len(subs))
	}
	listener := &kit.Action{Title: w.T("Open the webhook listener setting"), Run: func() { nav.Setting(mcpEventsListener) }}
	if unreachable == "" {
		listener = &kit.Action{Title: w.T("MCP servers"), Run: func() { nav.Open("mcp", "") }}
	}
	return kit.Browse(kit.BrowseProps[mcpEventsItem]{
		Page: kit.PageProps{Title: w.T("MCP events"), Note: note, Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready),
			Actions: []kit.Action{
				{Key: "m", Title: w.T("servers"), Run: func() { nav.Open("mcp", "") }},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.mcp") }},
				{Key: "R", Title: w.T("refresh"), Quiet: true, Run: listed.Reload},
			}},
		ID:     "mcp-events",
		Items:  items,
		Choose: choose,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No MCP event subscriptions"),
			About: strings.TrimSpace(w.T("The agent subscribes to events an MCP server sends, such as a new message, when you approve it. They "+
				"show here.") + " " + unreachable),
			Action: listener,
		},
		Row: func(item mcpEventsItem) kit.Row {
			if sub := item.sub; sub != nil {
				row := kit.Row{Key: item.key(), Title: w.T("%s on %s", sub.GetEvent(), sub.GetServer()), Note: sub.GetState(),
					Group: w.T("Subscriptions"), Tone: core.ToneGood, Find: sub.GetDeliver() + " " + sub.GetInstructions()}
				switch {
				case sub.GetPaused() == "failures" || sub.GetProblem() != "":
					row.Tone, row.Badge = core.ToneError, w.T("failing")
				case sub.GetPaused() != "":
					row.Tone, row.Badge, row.Dim = core.ToneWarn, w.T("paused"), true
				case sub.GetGranted():
					row.Badge = w.T("approved")
				}
				return row
			}
			grant := item.grant
			return kit.Row{Key: item.key(), Title: w.T("%s on %s", grant.GetEvent(), grant.GetServer()),
				Note: w.T("delivers to %s", grant.GetDeliver()), Group: w.T("Lasting approvals"), Tone: core.ToneInfo}
		},
		Detail: func(item mcpEventsItem) m.Node { return mcpEventsDetail(th, w, item, unreachable) },
		Actions: func(item mcpEventsItem) []kit.Action {
			if sub := item.sub; sub != nil {
				title := w.T("%s on %s", sub.GetEvent(), sub.GetServer())
				pause := kit.Action{Key: "space", Title: w.T("pause"), Run: func() { act("pause", sub) }}
				if sub.GetPaused() != "" {
					pause = kit.Action{Key: "space", Title: w.T("resume"), Main: true, Run: func() { act("resume", sub) }}
				}
				acts := []kit.Action{pause,
					{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
						confirm(w.T("Remove the subscription to %s?", title), w.T("The agent will no longer receive this event. A lasting approval stays, so "+
							"the agent may subscribe again without asking."), w.T("Remove"), "remove", item)
					}},
				}
				if sub.GetGranted() {
					acts = append(acts, kit.Action{Key: "f", Title: w.T("forget the approval"), Danger: true, Run: func() {
						confirm(w.T("Forget the approval for %s?", title), w.T("The agent asks you again before it subscribes to this event."),
							w.T("Forget"), "forget", item)
					}})
				}
				return acts
			}
			grant := item.grant
			title := w.T("%s on %s", grant.GetEvent(), grant.GetServer())
			return []kit.Action{{Key: "d", Title: w.T("forget"), Danger: true, Run: func() {
				confirm(w.T("Forget the approval for %s?", title), w.T("The agent asks you again before it subscribes to this event."),
					w.T("Forget"), "forget", item)
			}}}
		},
	})
})

// mcpEventsDetail draws one subscription with how its deliveries go, or one lasting approval. unreachable says why events cannot reach
// the profile now, empty when they can.
func mcpEventsDetail(th m.Theme, w *lang.Language, item mcpEventsItem, unreachable string) m.Node {
	if sub := item.sub; sub != nil {
		paused := ""
		switch sub.GetPaused() {
		case "person":
			paused = w.T("Paused by you")
		case "failures":
			paused = w.T("Paused after deliveries failed")
		case "":
		default:
			paused = sub.GetPaused()
		}
		last := w.T("None yet")
		if at := mcpWhen(sub.GetLastDelivery()); !at.IsZero() {
			last = w.When(at)
		}
		facts := []kit.Fact{
			{Name: w.T("Cannot arrive"), Value: unreachable, Tone: core.ToneWarn},
			{Name: w.T("State"), Value: sub.GetState()},
			{Name: w.T("Server"), Value: sub.GetServer()},
			{Name: w.T("Event"), Value: sub.GetEvent(), Code: true},
			{Name: w.T("Delivers to"), Value: sub.GetDeliver()},
			{Name: w.T("Paused"), Value: paused, Tone: core.ToneWarn},
			{Name: w.T("Last delivered"), Value: last},
			{Name: w.T("Delivered"), Value: w.N(sub.GetDeliveries(), "%d event", "%d events", sub.GetDeliveries())},
			{Name: w.T("Failed in a row"), Value: mcpEventsCount(w, sub.GetFailures()), Tone: core.ToneError},
			{Name: w.T("Renewal failed"), Value: sub.GetProblem(), Tone: core.ToneError},
			{Name: w.T("Renewal tries"), Value: mcpEventsCount(w, sub.GetTries()), Tone: core.ToneWarn},
			{Name: w.T("Renews again"), Value: mcpEventsAt(w, sub.GetRetryAt())},
			{Name: w.T("Expires"), Value: mcpEventsAt(w, sub.GetRefreshBefore())},
			{Name: w.T("Approved for good"), Value: off(sub.GetGranted(), w.T("Yes, so the agent may subscribe again without asking"))},
			{Name: w.T("Made"), Value: mcpEventsAt(w, sub.GetCreated())},
		}
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Heading(th, w.T("%s on %s", sub.GetEvent(), sub.GetServer()), ""),
			kit.Facts(facts),
			kit.Part(th, w.T("Instructions for each event"), kit.Quiet(th, sub.GetInstructions())),
			kit.Part(th, w.As("noun", "Filter"), kit.Block(th, off(strings.TrimSpace(sub.GetArguments()) != "" && sub.GetArguments() != "{}",
				mcpPretty(sub.GetArguments())))),
		)
	}
	grant := item.grant
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, w.T("%s on %s", grant.GetEvent(), grant.GetServer()), w.T("A lasting approval")),
		kit.Facts([]kit.Fact{
			{Name: w.T("Server"), Value: grant.GetServer()},
			{Name: w.T("Event"), Value: grant.GetEvent(), Code: true},
			{Name: w.T("Delivers to"), Value: grant.GetDeliver()},
			{Name: w.T("Approved"), Value: mcpEventsAt(w, grant.GetApprovedAt())},
		}),
		kit.Quiet(th, w.T("The agent may subscribe to this event and deliver it there without asking you first.")),
	)
}

// mcpEventsListener is the setting that turns on the webhook listener, by which MCP events arrive.
const mcpEventsListener = "webhook_listener.enabled"

// mcpEventsCount says a count of tries or failures, and nothing when the count is zero.
func mcpEventsCount(w *lang.Language, n int32) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// mcpEventsAt formats the server timestamp in the local time zone, or returns empty when nil.
func mcpEventsAt(w *lang.Language, stamp *timestamppb.Timestamp) string {
	if stamp == nil {
		return ""
	}
	return w.When(kit.At(stamp))
}
