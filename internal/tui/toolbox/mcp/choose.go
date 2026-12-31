package mcp

import (
	"context"
	"strings"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type toolsProps struct {
	name   string
	done   func()
	filter func() // Opens the filter of the server, which takes patterns.
}

// offered are the tools of a server with what each costs.
type offered struct {
	tools []*mcpv1.ToolSummary
	chars map[string]int32
}

// toolsOf lists the tools a server offers, each on or off for the agent.
var toolsOf = component.New(func(c *state.Ctx, p toolsProps) element.Node {
	words := link.Words(c)
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (offered, error) {
		tried, err := mcpv1connect.NewMcpServiceClient(conn).Probe(ctx, &mcpv1.ProbeRequest{Name: p.name, Live: true})
		if err == nil && !tried.GetOk() {
			err = unreached(p.name, tried)
		}
		return offered{tried.GetTools(), tried.GetSchemaChars()}, err
	}, p.name)
	turned, turnedTo := state.UseState[[]*mcpv1.ToolSummary](c, nil) // The tools as the last change left them.
	turn := link.Do(c, link.Act[turning]{Name: "Turn the tool on or off", Inline: true, Done: func(turning, link.Outcome) { p.done() },
		Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
			now, err := mcpv1connect.NewMcpServiceClient(conn).SetTools(ctx, &mcpv1.SetToolsRequest{Name: p.name, Tools: map[string]bool{t.name: t.on}})
			if err == nil {
				turnedTo(now.GetTools())
			}
			return link.Outcome{}, err
		}})
	clear := link.Do(c, link.Act[struct{}]{Name: "Turn every tool on", Inline: true, Done: func(struct{}, link.Outcome) { turnedTo(nil); all.Reload(); p.done() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			_, err := mcpv1connect.NewMcpServiceClient(conn).SetFilter(ctx, &mcpv1.SetFilterRequest{Name: p.name, Clear: true})
			return link.Outcome{}, err
		}})
	return ui.Page(nil, ui.Outcome(turn), ui.Outcome(clear), ui.Show(all, func(o offered) element.Node {
		if turned != nil {
			o.tools = turned
		}
		on := 0
		for _, t := range o.tools {
			if t.GetEnabled() {
				on++
			}
		}
		page := []ui.Command{ui.Do("Every tool on", "a", clear, struct{}{}), ui.Can("By name pattern", "f", p.filter)}
		return ui.Page([]element.Node{ui.Quiet(words.Number(on) + " of " + words.Number(len(o.tools)) + " tools are on for the agent."), ui.Buttons(false, page...)},
			ui.Browse(ui.Browser[*mcpv1.ToolSummary]{Label: "Tools", Items: o.tools, Key: (*mcpv1.ToolSummary).GetName, Page: page,
				Row: func(t *mcpv1.ToolSummary) ui.Row {
					about, _, _ := strings.Cut(t.GetDescription(), "\n")
					r := ui.Row{State: ui.Off, Name: kit.Plain(t.GetName()), About: kit.Plain(about), Status: "off"}
					if t.GetEnabled() {
						r.State, r.Status = ui.Good, "on"
					}
					return r
				},
				Commands: func(t *mcpv1.ToolSummary) []ui.Command {
					if t.GetEnabled() {
						return []ui.Command{ui.Do("Turn off", "o", turn, turning{t.GetName(), false})}
					}
					return []ui.Command{ui.Do("Turn on", "o", turn, turning{t.GetName(), true})}
				},
				Detail: func(t *mcpv1.ToolSummary) element.Node {
					var facts kit.Facts
					var claims []element.Node
					h := t.GetHints()
					hint := func(says *bool, yes, no string) {
						mark, text := ui.Plain, no
						if says == nil {
							return
						} else if *says {
							text = yes
						}
						if says == h.Destructive && *says {
							mark = ui.Attention
						}
						claims = append(claims, ui.Status(mark, text))
					}
					if h != nil {
						hint(h.Destructive, "It says it can destroy things.", "It says it destroys nothing.")
						hint(h.ReadOnly, "It says it only reads.", "It says it changes things.")
						hint(h.Idempotent, "It says that running it twice does the same as once.", "It says that running it again does more.")
						hint(h.OpenWorld, "It says it reaches things outside the server.", "It says it reaches nothing outside the server.")
						claims = append(claims, ui.Quiet("The MCP server says so, and icebath cannot check it.", ui.Prose))
					}
					if n := o.chars[t.GetName()]; n > 0 {
						facts.Add("Cost", words.Number(n)+" characters in every request that has it")
					}
					return kit.Stack(component.Text(kit.Plain(t.GetDescription()), ui.Prose), component.Col(component.Props{FlexShrink: style.Off}, claims...), ui.Sheet(facts...))
				},
				Empty: ui.Empty("No tools", "The server connects and offers no tool.", ui.Can("Ask it again", "", all.Reload))}))
	}))
})
