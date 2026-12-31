package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// source is a row of the events: a subscription, or a lasting approval to make one.
type source struct {
	sub   *mcpv1.EventSubscription
	grant *mcpv1.EventGrant
}

func (s source) key() string {
	if s.sub != nil {
		return "sub:" + s.sub.GetRoute()
	}
	return "grant:" + s.grant.GetServer() + "/" + s.grant.GetEvent() + "/" + s.grant.GetDeliver()
}

// acting is what the person does to a subscription or an approval.
type acting struct{ verb, route, server, event string }

func (a acting) question() *link.Question {
	of := kit.Plain(a.event) + " of " + kit.Plain(a.server)
	switch a.verb {
	case "remove":
		return &link.Question{Title: "End the subscription to " + of + "?", Text: "The server stops sending the event, and the agent no longer runs for it. The agent can subscribe again.", Yes: "End it", Danger: true}
	case "forget":
		return &link.Question{Title: "Forget the approval for " + of + "?", Text: "The agent has to ask you before it subscribes to the event again.", Yes: "Forget it", Danger: true}
	}
	return nil
}

// happens says how a subscription goes.
func happens(s *mcpv1.EventSubscription) ui.State {
	switch {
	case s.GetPaused() == "person":
		return ui.Off
	case s.GetPaused() != "", s.GetProblem() != "":
		return ui.Failed
	case s.GetTries() > 0:
		return ui.Attention
	}
	return ui.Good
}

// eventList shows the events of MCP servers that start the agent, and the approvals that let it subscribe without asking.
var eventList = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (*mcpv1.EventsResponse, error) {
		return mcpv1connect.NewMcpServiceClient(conn).Events(ctx, &mcpv1.EventsRequest{})
	})
	state.UseInterval(c, readEvery, all.Reload)
	act := link.Do(c, link.Act[acting]{Name: "Change the subscription", Ask: acting.question, Done: func(acting, link.Outcome) { all.Reload() },
		Call: func(ctx context.Context, conn link.Conn, a acting) (link.Outcome, error) {
			done, err := mcpv1connect.NewMcpServiceClient(conn).EventAction(ctx, &mcpv1.EventActionRequest{Route: a.route, Action: a.verb, Server: a.server, Event: a.event, RequestId: rand.Text()})
			return link.Did(kit.Plain(done.GetSaid())), err
		}})
	return ui.Show(all, func(r *mcpv1.EventsResponse) element.Node {
		var items []source
		for _, s := range r.GetSubscriptions() {
			items = append(items, source{sub: s})
		}
		slices.SortStableFunc(items, func(a, b source) int {
			bad := func(s source) int {
				if at := happens(s.sub); at == ui.Failed || at == ui.Attention {
					return 0
				}
				return 1
			}
			return cmp.Compare(bad(a), bad(b))
		})
		for _, g := range r.GetGrants() {
			items = append(items, source{grant: g})
		}
		var unreachable element.Node
		if r.GetUnreachable() != "" {
			unreachable = component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off}, ui.Status(ui.Attention, kit.Plain(r.GetUnreachable())), kit.Named(r.GetUnreachable(), "s"))
		}
		return ui.Page(nil, unreachable, ui.Browse(ui.Browser[source]{Label: "Events", Items: items, Key: source.key,
			Group: func(s source) string {
				if s.sub != nil {
					return "Subscriptions"
				}
				return "Approved for good"
			},
			Row: func(s source) ui.Row {
				if s.grant != nil {
					return ui.Row{Name: kit.Plain(s.grant.GetServer() + " " + s.grant.GetEvent()), About: "To " + kit.Plain(s.grant.GetDeliver()), Status: "approved"}
				}
				return ui.Row{State: happens(s.sub), Name: kit.Plain(s.sub.GetServer() + " " + s.sub.GetEvent()), About: kit.Plain(cmp.Or(s.sub.GetProblem(), s.sub.GetInstructions())), Status: kit.Plain(s.sub.GetState())}
			},
			Commands: func(s source) []ui.Command {
				if s.grant != nil {
					return []ui.Command{ui.Do("Forget the approval", "f", act, acting{verb: "forget", server: s.grant.GetServer(), event: s.grant.GetEvent()})}
				}
				a := func(verb string) acting {
					return acting{verb, s.sub.GetRoute(), s.sub.GetServer(), s.sub.GetEvent()}
				}
				all := []ui.Command{ui.Do("Pause", "p", act, a("pause"))}
				if s.sub.GetPaused() != "" {
					all[0] = ui.Do("Resume", "p", act, a("resume"))
				}
				all = append(all, ui.Do("End it", "d", act, a("remove")))
				if s.sub.GetGranted() {
					all = append(all, ui.Do("Forget the approval", "f", act, a("forget")))
				}
				return all
			},
			Detail: func(s source) element.Node { return sourceDetail(words, s) },
			Empty:  ui.Empty("No event subscriptions", "An MCP server can send events that start the agent. The agent subscribes when you ask it to, and the server has to allow it with its setting Events.", ui.Can("Read them again", "r", all.Reload))}))
	})
})

func sourceDetail(words *lang.Language, s source) element.Node {
	var facts kit.Facts
	if g := s.grant; g != nil {
		facts.Add("What it allows", "The agent subscribes to "+kit.Plain(g.GetEvent())+" of "+kit.Plain(g.GetServer())+" without asking")
		facts.Add("Delivered to", kit.Plain(g.GetDeliver()))
		facts.Add("You approved it", kit.Away(words, g.GetApprovedAt()))
		return ui.Sheet(facts...)
	}
	e := s.sub
	var trouble element.Node
	if e.GetProblem() != "" {
		trouble = ui.Status(ui.Failed, kit.Plain(e.GetProblem()))
	}
	facts.Add("What the agent does", kit.Plain(e.GetInstructions()))
	facts.Add("Delivered to", kit.Plain(e.GetDeliver()))
	if e.GetArguments() != "null" && e.GetArguments() != "{}" {
		facts.Add("Only for", kit.Plain(e.GetArguments()))
	}
	last := ""
	if e.GetLastDelivery() != nil {
		last = "The last one " + kit.Away(words, e.GetLastDelivery()) + "."
	}
	facts.Add("Delivered so far", words.Number(e.GetDeliveries()), last)
	if e.GetFailures() > 0 {
		facts.Mark(ui.Failed, "Failed in a row", words.Number(e.GetFailures()))
	}
	if e.GetTries() > 0 {
		facts.Mark(ui.Attention, "Refresh tried", words.Number(e.GetTries())+" times")
	}
	if e.GetRetryAt() != nil {
		facts.Add("Tried again", words.When(e.GetRetryAt().AsTime().Local()))
	}
	if e.GetRefreshBefore() != nil {
		facts.Add("The server allows it until", words.When(e.GetRefreshBefore().AsTime().Local()))
	}
	facts.Add("Subscribed", kit.Away(words, e.GetCreated()))
	if e.GetGranted() {
		facts.Add("Approval", "Lasting, so the agent may subscribe again without asking")
	}
	return kit.Stack(trouble, ui.Sheet(facts...))
}
