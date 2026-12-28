package mcp

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the events view.
const (
	tabSubscriptions = "subscriptions"
	tabApprovals     = "approvals"
)

// numbered returns the entry number at the end of the /mcp-events argument, counting from 1. It returns 0 if there is no number.
func numbered(arg string) int {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return 0
	}
	n, err := strconv.Atoi(words[len(words)-1])
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// grantKey returns a key that identifies a lasting approval.
func grantKey(g *mcpv1.EventGrant) string {
	return g.GetServer() + "\n" + g.GetEvent() + "\n" + g.GetDeliver()
}

// lone returns the approvals that no subscription uses. The /mcp-events command numbers them after the subscriptions.
func lone(r *mcpv1.EventsResponse) []*mcpv1.EventGrant {
	used := map[string]bool{}
	for _, s := range r.GetSubscriptions() {
		used[grantKey(&mcpv1.EventGrant{Server: s.GetServer(), Event: s.GetEvent(), Deliver: s.GetDeliver()})] = true
	}
	var all []*mcpv1.EventGrant
	for _, g := range r.GetGrants() {
		if !used[grantKey(g)] {
			all = append(all, g)
		}
	}
	return all
}

// useEvents returns the profile's event subscriptions and reloads them regularly while the component is mounted.
func useEvents(c *state.Ctx, d desk) kit.Query[*mcpv1.EventsResponse] {
	got := kit.UseQuery(c, func(ctx context.Context) (*mcpv1.EventsResponse, error) {
		return d.api().Events(ctx, &mcpv1.EventsRequest{})
	})
	state.UseInterval(c, refreshEvery, got.Reload)
	return asked(c, got, "")
}

// eventsView shows the events that start work for the agent, and the approvals that let it subscribe without asking.
var eventsView = component.New(func(c *state.Ctx, arg string) element.Node {
	d := desk{env: kit.Use(c)}
	got := useEvents(c, d)
	return kit.Body(kit.BodyProps{
		About: kit.T("MCP servers can send events to icebath, and each event starts work for the agent. The agent subscribes to events when you ask it to."),
	}, kit.Load(got, func(r *mcpv1.EventsResponse) element.Node {
		return eventsBody(eventsProps{desk: d, events: r, number: numbered(arg)})
	}))
})

// eventsProps are the props of eventsBody.
type eventsProps struct {
	desk   desk
	events *mcpv1.EventsResponse
	number int // Number of the entry to select first, counting from 1
}

var eventsBody = component.New(func(c *state.Ctx, props eventsProps) element.Node {
	d, r := props.desk, props.events
	// The argument's entry is looked up only once, in the first list that arrives after the view opens.
	type first struct{ tab, route, grant string }
	start := state.UseMemo(c, func() first {
		subs, rest := r.GetSubscriptions(), lone(r)
		switch n := props.number; {
		case n > 0 && n <= len(subs):
			return first{tab: tabSubscriptions, route: subs[n-1].GetRoute()}
		case n > len(subs) && n <= len(subs)+len(rest):
			return first{tab: tabApprovals, grant: grantKey(rest[n-len(subs)-1])}
		}
		return first{tab: tabSubscriptions}
	}, state.OnMount)
	route, setRoute := state.UseState(c, start.route)
	grant, setGrant := state.UseState(c, start.grant)
	var problem element.Node
	if r.GetUnreachable() != "" {
		problem = kit.Banner(style.Warning, r.GetUnreachable())
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, problem, kit.Tabs(start.tab,
		kit.Tab{ID: tabSubscriptions, Label: kit.T("Subscriptions"), Badge: count(len(r.GetSubscriptions())),
			Content: kit.Table(kit.TableProps[*mcpv1.EventSubscription]{
				Label: kit.T("Event subscriptions"), Items: r.GetSubscriptions(), Key: (*mcpv1.EventSubscription).GetRoute,
				Selected: state.Bind(route, setRoute),
				Empty:    kit.T("There are no subscriptions. Ask the agent to subscribe to a server's events."),
				Columns: []kit.Column[*mcpv1.EventSubscription]{
					{Title: kit.T("Event"), Width: style.Fr(3), Text: (*mcpv1.EventSubscription).GetEvent},
					{Title: kit.T("Server"), Width: style.Fr(2), Text: (*mcpv1.EventSubscription).GetServer},
					{Title: kit.T("State"), Width: 24, Text: (*mcpv1.EventSubscription).GetState, Tone: eventTone},
					{Title: kit.T("Delivers to"), Width: style.Fr(2), Text: (*mcpv1.EventSubscription).GetDeliver, Quiet: true},
					{Title: kit.T("Last event"), Width: 14, Quiet: true,
						Text: func(s *mcpv1.EventSubscription) string { return kit.Short(timeOf(s.GetLastDelivery())) }},
				},
				OnOpen: func(s *mcpv1.EventSubscription) {
					d.env.Push(s.GetEvent(), eventPage(eventPageProps{desk: d, route: s.GetRoute()}))
				},
				Actions: func(s *mcpv1.EventSubscription) []kit.Action { return d.eventActions(s, nil) },
			})},
		kit.Tab{ID: tabApprovals, Label: kit.T("Lasting approvals"), Badge: count(len(r.GetGrants())),
			Content: kit.Table(kit.TableProps[*mcpv1.EventGrant]{
				Label: kit.T("Lasting approvals"), Items: r.GetGrants(), Key: grantKey, Selected: state.Bind(grant, setGrant),
				Empty: kit.T("There are no lasting approvals, so the agent asks before each new subscription."),
				Columns: []kit.Column[*mcpv1.EventGrant]{
					{Title: kit.T("Event"), Width: style.Fr(3), Text: (*mcpv1.EventGrant).GetEvent},
					{Title: kit.T("Server"), Width: style.Fr(2), Text: (*mcpv1.EventGrant).GetServer},
					{Title: kit.T("Delivers to"), Width: style.Fr(2), Text: (*mcpv1.EventGrant).GetDeliver, Quiet: true},
					{Title: kit.T("Approved"), Width: 20, Quiet: true, Text: func(g *mcpv1.EventGrant) string { return kit.Ago(timeOf(g.GetApprovedAt())) }},
				},
				Actions: func(g *mcpv1.EventGrant) []kit.Action {
					return []kit.Action{d.forgetting(g.GetServer(), g.GetEvent(), &mcpv1.EventActionRequest{Server: g.GetServer(), Event: g.GetEvent()})}
				},
			})},
	))
})

// eventTone returns the tone for a subscription's state.
func eventTone(s *mcpv1.EventSubscription) style.Tone {
	switch {
	case s.GetPaused() == "failures" || s.GetProblem() != "":
		return style.Danger
	case s.GetPaused() != "":
		return style.Warning
	}
	return style.Success
}

// act changes a subscription or an approval and shows the server's answer in a toast.
func (d desk) act(ctx context.Context, title string, request *mcpv1.EventActionRequest) error {
	request.RequestId = uuid.NewString()
	answer, err := d.api().EventAction(ctx, request)
	if err == nil {
		changed()
		d.env.Notify(style.Success, title, answer.GetSaid())
	}
	return err
}

// forgetting returns the action that revokes a lasting approval.
func (d desk) forgetting(server, event string, request *mcpv1.EventActionRequest) kit.Action {
	label := kit.T("Forget the approval")
	request.Action = "forget"
	return kit.Action{Label: label, Key: "f", Tone: style.Danger,
		Confirm: kit.T("Forget the approval for %s on %s? The agent asks you before it subscribes to the event again.", event, server),
		Run:     func(ctx context.Context) error { return d.act(ctx, label, request) }}
}

// eventActions returns the actions for a subscription. After the subscription is removed, leave is called.
func (d desk) eventActions(s *mcpv1.EventSubscription, leave func()) []kit.Action {
	route := s.GetRoute()
	turn := kit.Action{Label: kit.T("Pause"), Key: "p", Run: func(ctx context.Context) error {
		return d.act(ctx, kit.T("Paused"), &mcpv1.EventActionRequest{Route: route, Action: "pause"})
	}}
	if s.GetPaused() != "" {
		turn = kit.Action{Label: kit.T("Resume"), Key: "p", Primary: true, Run: func(ctx context.Context) error {
			return d.act(ctx, kit.T("Resumed"), &mcpv1.EventActionRequest{Route: route, Action: "resume"})
		}}
	}
	forget := d.forgetting(s.GetServer(), s.GetEvent(), &mcpv1.EventActionRequest{Route: route})
	forget.Hidden = !s.GetGranted()
	return []kit.Action{turn, forget,
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove the subscription to %s on %s? The event no longer starts any work.", s.GetEvent(), s.GetServer()),
			Run: func(ctx context.Context) error {
				err := d.act(ctx, kit.T("Removed"), &mcpv1.EventActionRequest{Route: route, Action: "remove"})
				if err == nil && leave != nil {
					leave()
				}
				return err
			}},
	}
}

// eventPageProps are the props of eventPage.
type eventPageProps struct {
	desk  desk
	route string
}

// eventPage shows a subscription: the agent's instructions for each event, and the delivery status.
var eventPage = component.New(func(c *state.Ctx, props eventPageProps) element.Node {
	d := props.desk
	return kit.Load(useEvents(c, d), func(r *mcpv1.EventsResponse) element.Node {
		for _, s := range r.GetSubscriptions() {
			if s.GetRoute() == props.route {
				return kit.Body(kit.BodyProps{Actions: d.eventActions(s, func() { d.env.Back() })}, scroll(eventParts(s)...))
			}
		}
		return kit.Empty(kit.T("This subscription was removed."))
	})
})

// eventParts returns the parts of a subscription's page.
func eventParts(s *mcpv1.EventSubscription) []element.Node {
	paused := ""
	switch s.GetPaused() {
	case "person":
		paused = kit.T("By you")
	case "failures":
		paused = kit.T("Because its work failed several times in a row")
	}
	number := func(n int32) string {
		if n == 0 {
			return ""
		}
		return kit.Number(n)
	}
	var does, filter element.Node
	if s.GetInstructions() != "" {
		does = kit.Section(kit.T("Instructions for the agent"), component.Markdown(component.MarkdownProps{Content: s.GetInstructions()}))
	}
	if args := strings.TrimSpace(s.GetArguments()); args != "" && args != "{}" && args != "null" {
		filter = kit.Section(kit.T("Event filter"), code(args))
	}
	return []element.Node{
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: s.GetState(), Tone: eventTone(s)},
			kit.Fact{Label: kit.T("Paused"), Value: paused, Tone: style.Warning},
			kit.Fact{Label: kit.T("Problem"), Value: s.GetProblem(), Tone: style.Danger},
			kit.Fact{Label: kit.T("Attempts in a row"), Value: number(s.GetTries())},
			kit.Fact{Label: kit.T("Next attempt"), Value: longTime(s.GetRetryAt())},
			kit.Fact{Label: kit.T("Event"), Value: s.GetEvent()},
			kit.Fact{Label: kit.T("Server"), Value: s.GetServer()},
			kit.Fact{Label: kit.T("Delivers to"), Value: s.GetDeliver()},
			kit.Fact{Label: kit.T("Events so far"), Value: kit.Number(s.GetDeliveries())},
			kit.Fact{Label: kit.T("Last event"), Value: longTime(s.GetLastDelivery())},
			kit.Fact{Label: kit.T("Failures in a row"), Value: number(s.GetFailures()), Tone: style.Danger},
			kit.Fact{Label: kit.T("Created"), Value: longTime(s.GetCreated())},
			kit.Fact{Label: kit.T("Granted until"), Value: longTime(s.GetRefreshBefore()), Hint: kit.T("It is renewed automatically before then.")},
			kit.Fact{Label: kit.T("Lasting approval"), Value: yesNo(s.GetGranted())},
			kit.Fact{Label: kit.T("ID"), Value: s.GetRoute()},
		),
		does, filter,
	}
}
