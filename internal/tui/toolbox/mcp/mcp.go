// Package mcp is the MCP servers page of the Toolbox: the servers that bring the agent more tools, how each stands and what to do about it,
// their tools, their sign-ins, and the events they send.
package mcp

import (
	"context"
	"time"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often the page reads the servers again. No stream sends how they stand.
const readEvery = 3 * time.Second

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "mcp", Title: "MCP servers", Aliases: []string{"model context protocol", "connect a server", "mcp events"},
		Targets: []string{"mcp-events", "connections"},
		Areas:   []string{"tools.mcp", "auxiliary.mcp"},
		View:    func(v shell.Visit) element.Node { return view(v) },
		Count: func(c *state.Ctx) shell.Count {
			n := len(asking(state.Use(c, state.Use(c, link.Current).Waiting())))
			return shell.Count{N: n, Urgent: n > 0}
		}}
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	nav, l := state.Use(c, shell.Current), state.Use(c, link.Current)
	at := kit.UseTabs(c, v, "servers", func(v shell.Visit) string {
		if v.Target == "mcp-events" {
			return "events"
		}
		return "servers"
	})
	waiting := state.Use(c, l.Waiting())
	shell.UseVisit(c, v, func(v shell.Visit) {
		if all := asking(waiting); v.Target == "connections" && len(all) > 0 {
			nav.Requests(all[0].Key)
		}
	})
	return ui.Parts("MCP servers", at,
		ui.Part{ID: "servers", Label: "Servers", Content: kit.Tab("servers", serverList(v))},
		ui.Part{ID: "events", Label: "Events", Content: kit.Tab("events", eventList())},
		settingsform.Part("mcp", v))
})

// asking returns the requests that wait for the person to connect something.
func asking(waiting []link.Request) []link.Request {
	var all []link.Request
	for _, r := range waiting {
		if r.Connection != nil {
			all = append(all, r)
		}
	}
	return all
}

// prompt names a connection prompt.
type prompt struct{ id, session, profile string }

// waits says that the agent waits for the person to connect something, leads to the request, and has the server look again.
var waits = component.View(func(c *state.Ctx) element.Node {
	nav, l := state.Use(c, shell.Current), state.Use(c, link.Current)
	all := asking(state.Use(c, l.Waiting()))
	wake := link.Do(c, link.Act[prompt]{Name: "Look again", Call: func(ctx context.Context, conn link.Conn, p prompt) (link.Outcome, error) {
		_, err := mcpv1connect.NewMcpServiceClient(conn).Wake(ctx, &mcpv1.WakeRequest{Id: p.id, Session: p.session, Profile: p.profile})
		return link.Did("The server looked again at what the agent wants to connect."), err
	}})
	var commands []ui.Command
	said := ""
	if len(all) > 0 {
		first := all[0]
		said = "The agent waits for you to connect something."
		if names := targets(first.Connection); names != "" {
			said = "The agent waits for you to connect " + names + "."
		}
		commands = []ui.Command{ui.Can("Answer", "q", func() { nav.Requests(first.Key) }),
			ui.Do("Look again", "c", wake, prompt{first.Connection.GetId(), first.Session, first.Profile})}
	}
	ui.UseCommands(c, commands...)
	if len(all) == 0 {
		return nil
	}
	return component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off, AlignItems: style.Center},
		ui.Status(ui.Attention, said), ui.Buttons(false, commands...))
})

func targets(op *mcpv1.Operation) string {
	said := ""
	for i, t := range op.GetTargets() {
		if i > 0 {
			said += ", "
		}
		said += kit.Plain(t.GetName())
	}
	return said
}
