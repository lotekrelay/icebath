package views

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type mcpEndpointDialogProps struct {
	Runtime    *rt.Runtime
	OnClose    func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

type mcpEndpointState struct {
	Rev      uint64
	Err      string
	Endpoint *mcpv1.EndpointResponse
	Served   *mcpv1.ServeToolsResponse
}

func toolsMCPEndpointSnippet(ep *mcpv1.EndpointResponse) string {
	endpointURL := ep.GetLocalUrl()
	if endpointURL == "" {
		endpointURL = ep.GetUrl()
	}
	if endpointURL == "" {
		return ""
	}
	authVal := "Bearer <API_KEY>"
	if ep.GetKey() != "" {
		authVal = "Bearer " + ep.GetKey()
	} else if ep.GetKeyVariable() != "" {
		authVal = "Bearer ${" + ep.GetKeyVariable() + "}"
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"icebath": map[string]any{
				"url": endpointURL,
				"headers": map[string]string{
					"Authorization": authVal,
				},
			},
		},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ""
	}
	return string(b)
}

// mcpEndpointDialog shows the address and key other MCP clients connect to icebath with, and the tools they get.
var mcpEndpointDialog = component.New(func(c *state.Ctx, p mcpEndpointDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	storeRef := state.UseRef(c, state.NewStore(mcpEndpointState{}))
	initedRef := state.UseRef(c, false)
	snap := state.Use(c, storeRef.Current)
	agentTools, setAgentTools := state.UseState(c, false)
	acceptHooks, setAcceptHooks := state.UseState(c, false)
	schema, setSchema := state.UseState(c, "")
	showInstr, setShowInstr := state.UseState(c, false)
	showSnippet, setShowSnippet := state.UseState(c, false)
	reloadRev, bumpReload := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)
	toggling, setToggling := state.UseState(c, false)

	update := func(fn func(*mcpEndpointState)) {
		storeRef.Current.Update(func(cur mcpEndpointState) mcpEndpointState {
			fn(&cur)
			cur.Rev++
			return cur
		})
	}
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			ep, err := svcs.MCP.Endpoint(bg, &mcpv1.EndpointRequest{})
			if err != nil {
				if bg.Err() == nil {
					update(func(s *mcpEndpointState) { s.Err = rt.DescribeError(err).Message })
				}
				return
			}
			if !initedRef.Current {
				initedRef.Current = true
				setAgentTools(ep.GetTools())
				setAcceptHooks(ep.GetAcceptHooks())
			}
			update(func(s *mcpEndpointState) { s.Endpoint = ep })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, reloadRev))
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			served, err := svcs.MCP.ServeTools(bg, &mcpv1.ServeToolsRequest{Tools: agentTools, AcceptHooks: acceptHooks})
			if err != nil {
				if bg.Err() == nil {
					update(func(s *mcpEndpointState) { s.Err = rt.DescribeError(err).Message })
				}
				return
			}
			update(func(s *mcpEndpointState) { s.Served = served })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, agentTools, acceptHooks))

	copyBtn := func(id, what, val string) element.Node {
		return kit.SecondaryBtn(id, "Copy", style.ToneAuto, func() {
			if curApp != nil {
				_ = curApp.Clipboard().Write(val)
			}
			if p.OnNotice != nil {
				p.OnNotice("Copied " + what)
			}
		})
	}

	var body []element.Node
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if ep := snap.Endpoint; ep != nil {
		dot, lbl := t.FGDisabled, "Off"
		if ep.GetEnabled() {
			dot, lbl = t.Success, "On"
		}
		meta := kit.Plural(int(ep.GetSessions()), "session", "sessions")
		var right []element.Node
		svcs := p.Runtime.Services()
		if svcs != nil && svcs.Config != nil {
			right = append(right, component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "mcp-endpoint-toggle", Disabled: toggling},
					Value: state.Bind(ep.GetEnabled(), func(next bool) {
						if toggling {
							return
						}
						setToggling(true)
						go func() {
							defer setToggling(false)
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Config.Set(bg, &configv1.SetRequest{
								Key:       "tools.mcp.serve.enabled",
								Value:     strconv.FormatBool(next),
								Consented: true,
							}); err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								if next {
									p.OnNotice("Enabled MCP server endpoint")
								} else {
									p.OnNotice("Disabled MCP server endpoint")
								}
							}
							bumpReload(0)
						}()
					}),
				},
			}))
		}
		if p.OnNavigate != nil {
			right = append(right, kit.SecondaryBtn("mcp-endpoint-cfg", "Configure", style.ToneAuto, func() {
				p.OnClose()
				p.OnNavigate(nav.ResolveConfigRoute("tools.mcp.serve.enabled", "tools.mcp"))
			}))
		}
		body = append(body, kit.DotListRow(t, dot, lbl, meta, "", right...))
		if ep.GetLocalUrl() != "" {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Local URL", "", ep.GetLocalUrl(), copyBtn("mcp-endpoint-copy-local", "local URL", ep.GetLocalUrl())))
		} else {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Local URL", "", "Server is not listening on an HTTP address"))
		}
		if ep.GetUrl() != "" {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Network URL", "", ep.GetUrl(), copyBtn("mcp-endpoint-copy-url", "network URL", ep.GetUrl())))
		} else if ep.GetProblem() != "" {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Network URL", "", ep.GetProblem()))
		}
		if ep.GetKey() != "" {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "API key", ep.GetKeyVariable(), "••••••••••••", copyBtn("mcp-endpoint-copy-key", "API key", ep.GetKey())))
		} else if ep.GetWithheld() != "" {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "API key", ep.GetKeyVariable(), ep.GetWithheld()))
		} else if ep.GetKeyVariable() != "" {
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "API key", ep.GetKeyVariable(), "Not configured"))
		}
		if snippet := toolsMCPEndpointSnippet(ep); snippet != "" {
			snipLbl := "Show JSON"
			if showSnippet {
				snipLbl = "Hide JSON"
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Client config", "", "Paste into another MCP client's configuration.",
				kit.PlainBtn("mcp-endpoint-snippet-toggle", snipLbl, t.Primary, false, func() { setShowSnippet(!showSnippet) }),
				copyBtn("mcp-endpoint-copy-snippet", "client config", snippet),
			))
			if showSnippet {
				body = append(body, component.Text(snippet, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
	} else if snap.Err == "" {
		body = append(body, kit.LoadingRow(t, "Loading endpoint..."))
	}

	svcs := p.Runtime.Services()
	saveBoolSetting := func(key, label string, next bool, applyLocal func(bool)) {
		applyLocal(next)
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			if _, err := svcs.Config.Set(bg, &configv1.SetRequest{
				Key:       key,
				Value:     strconv.FormatBool(next),
				Consented: true,
			}); err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				bumpReload(0)
				return
			}
			if p.OnNotice != nil {
				if next {
					p.OnNotice("Enabled " + label)
				} else {
					p.OnNotice("Disabled " + label)
				}
			}
			bumpReload(0)
		}()
	}

	if served := snap.Served; served != nil {
		hasInstr := strings.TrimSpace(served.GetInstructions()) != ""
		var instrBtn element.Node
		if hasInstr {
			instrLbl := "Instructions"
			if showInstr {
				instrLbl = "Hide"
			}
			instrBtn = kit.PlainBtn("mcp-endpoint-instr", instrLbl, t.Primary, false, func() { setShowInstr(!showInstr) })
		}
		body = append(body, kit.Hairline(t, 1),
			kit.SettingRow(t, fmt.Sprintf("Tools (%d)", len(served.GetTools())), "", "", instrBtn, false),
			kit.SettingRow(t, "Include agent tools", "", "Web, browser, image, skills, and speech tools.", component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "mcp-endpoint-agent"},
					Value: state.Bind(agentTools, func(next bool) {
						saveBoolSetting("tools.mcp.serve.tools", "agent tools on MCP endpoint", next, setAgentTools)
					}),
				},
			}), false),
			kit.SettingRow(t, "Run hooks without asking", "", "Applies when agent tools are included.", component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "mcp-endpoint-hooks"},
					Value: state.Bind(acceptHooks, func(next bool) {
						saveBoolSetting("tools.mcp.serve.accept_hooks", "running hooks on MCP endpoint", next, setAcceptHooks)
					}),
				},
			}), false),
		)
		if hasInstr && showInstr {
			body = append(body, component.Text(served.GetInstructions(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		for _, tl := range served.GetTools() {
			tool := tl
			lbl, next := "Schema", tool.GetName()
			if schema == tool.GetName() {
				lbl, next = "Hide", ""
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, tool.GetName(), "", firstLine(tool.GetDescription(), 120),
				kit.PlainBtn("mcp-serve-"+tool.GetName(), lbl, t.Primary, false, func() { setSchema(next) })))
			if schema == tool.GetName() {
				body = append(body, component.Text(indentJSON(tool.GetSchema()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "mcp-endpoint-dialog",
		Title:    "MCP endpoint",
		Subtitle: "Connect other MCP clients to icebath",
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.PrimaryBtn("mcp-endpoint-done", "Done", style.Primary, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
