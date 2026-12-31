package views

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type toolsData struct {
	Rev            uint64
	ToolsLoading   bool
	MCPLoading     bool
	LSPLoading     bool
	SandboxLoading bool
	Tools          *toolsv1.ListResponse
	MCP            *mcpv1.ListResponse
	MCPEvents      *mcpv1.EventsResponse
	LSP            *lspv1.StatusResponse
	Backends       *terminalv1.BackendsResponse
	Err            string
}

// ToolsViewProps configures the Tools, MCP Servers, LSP & Sandbox workbench.
type ToolsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	RefreshRev int
	OnNavigate func(nav.Route)
	OnSignIn   func(engines.SignInRequest)
	OnNotice   func(string)
}

// ToolsView renders Tool groups (honest health dots, external-management deep links, expandable blocked details),
// MCP servers + OAuth/Reload/Probe/Remove/Events, Execution Sandboxes (checks + Prepare), and Language Servers.
var ToolsView = component.New(func(c *state.Ctx, p ToolsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(toolsData{
		ToolsLoading:   true,
		MCPLoading:     true,
		LSPLoading:     true,
		SandboxLoading: true,
	}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	resolveSec := func(sec string) string {
		switch sec {
		case "mcp", "mcp-events", "connections":
			return "mcp"
		case "lsp":
			return "lsp"
		case "sandbox":
			return "sandbox"
		default:
			return "tools"
		}
	}
	initSec := resolveSec(p.InitialSec)
	section, setSection := state.UseState(c, initSec)
	toolsFilter, setToolsFilter := state.UseState(c, "")
	expandedBlocked, setExpandedBlocked := state.UseState(c, map[string]bool{})
	removeMCP, setRemoveMCP := state.UseState[*mcpv1.Server](c, nil)

	updateData := func(fn func(*toolsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *toolsData) {
				d.ToolsLoading = false
				d.MCPLoading = false
				d.LSPLoading = false
				d.SandboxLoading = false
			})
			return
		}
		updateData(func(d *toolsData) {
			d.ToolsLoading = true
			d.MCPLoading = true
			d.LSPLoading = true
			d.SandboxLoading = true
			d.Err = ""
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			var wg sync.WaitGroup

			if svcs.Tools != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					tl, err := svcs.Tools.List(bg, &toolsv1.ListRequest{})
					updateData(func(d *toolsData) {
						d.ToolsLoading = false
						if err != nil {
							d.Err = rt.DescribeError(err).Message
						} else {
							d.Tools = tl
						}
					})
				}()
			} else {
				updateData(func(d *toolsData) { d.ToolsLoading = false })
			}

			if svcs.MCP != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					mc, _ := svcs.MCP.List(bg, &mcpv1.ListRequest{})
					ev, _ := svcs.MCP.Events(bg, &mcpv1.EventsRequest{})
					updateData(func(d *toolsData) {
						d.MCP = mc
						d.MCPEvents = ev
						d.MCPLoading = false
					})
				}()
			} else {
				updateData(func(d *toolsData) { d.MCPLoading = false })
			}

			if svcs.Backend != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					bk, _ := svcs.Backend.Backends(bg, &terminalv1.BackendsRequest{})
					updateData(func(d *toolsData) {
						d.Backends = bk
						d.SandboxLoading = false
					})
				}()
			} else {
				updateData(func(d *toolsData) { d.SandboxLoading = false })
			}

			if svcs.LSP != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ls, _ := svcs.LSP.Status(bg, &lspv1.StatusRequest{})
					updateData(func(d *toolsData) {
						d.LSP = ls
						d.LSPLoading = false
					})
				}()
			} else {
				updateData(func(d *toolsData) { d.LSPLoading = false })
			}

			wg.Wait()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, p.RefreshRev, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(resolveSec(p.InitialSec))
		return nil
	}, state.On(p.InitialSec, p.NavSeq))

	svcs := p.Runtime.Services()

	var rows []element.Node
	if data.Err != "" {
		rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	switch section {
	case "mcp":
		var srvs []*mcpv1.Server
		if data.MCP != nil {
			srvs = data.MCP.GetServers()
		}
		sub := fmt.Sprintf("%d configured", len(srvs))
		if data.MCPLoading && data.MCP == nil {
			sub = "Loading..."
		}
		var mcpHeadActs []element.Node
		if svcs != nil && svcs.MCP != nil {
			mcpHeadActs = append(mcpHeadActs, kit.SecondaryBtn("mcp-reload-all", "Reload", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					if _, err := svcs.MCP.Reload(bg, &mcpv1.ReloadRequest{}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Reloaded MCP servers")
					}
					reload()
				}()
			}))
		}
		mcpHeadActs = append(mcpHeadActs, kit.SecondaryBtn("mcp-refresh", "Refresh", style.ToneAuto, reload))
		rows = append(rows, kit.SectionHead(t, "MCP servers", sub, mcpHeadActs...))
		if data.MCPLoading && data.MCP == nil {
			rows = append(rows, kit.LoadingRow(t, "Loading MCP servers..."))
		} else if len(srvs) == 0 {
			rows = append(rows, kit.EmptyState(t, "No MCP servers configured", "Run /mcp add in Chat to register stdio or HTTP MCP servers.", nil))
		} else {
			var cardRows []element.Node
			for _, s := range srvs {
				srv := s
				dot := t.FGSecondary
				if srv.GetError() != "" || srv.GetNeedsAuth() {
					dot = t.Danger
				} else if srv.GetEnabled() && strings.EqualFold(srv.GetState(), "connected") {
					dot = t.Success
				} else if srv.GetEnabled() {
					dot = t.Warning
				}
				var right []element.Node
				if (srv.GetNeedsAuth() || (srv.GetOauth() && !srv.GetSignedIn())) && p.OnSignIn != nil {
					right = append(right, kit.PrimaryBtn("mcp-signin-"+srv.GetName(), "Sign in", style.Primary, func() {
						p.OnSignIn(engines.SignInRequest{Kind: icebath.SignInMCP, Name: srv.GetName()})
					}))
				}
				if svcs != nil && svcs.MCP != nil {
					sname := srv.GetName()
					right = append(right,
						kit.SecondaryBtn("mcp-probe-"+sname, "Probe", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
								defer cancel()
								if _, err := svcs.MCP.Probe(bg, &mcpv1.ProbeRequest{Name: sname}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Probed " + sname)
								}
								reload()
							}()
						}),
						component.Switch(component.ToggleProps{
							Field: component.Field[bool]{
								Props: component.Props{ID: "mcp-toggle-" + sname},
								Value: state.Bind(srv.GetEnabled(), func(next bool) {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
										defer cancel()
										if _, err := svcs.MCP.Enable(bg, &mcpv1.EnableRequest{Name: sname, Enabled: next}); err != nil && p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(err).Message)
										}
										reload()
									}()
								}),
							},
						}),
					)
					if srv.GetExtension() == "" {
						right = append(right, kit.SecondaryBtn("mcp-rm-"+sname, "Remove", style.ToneAuto, func() {
							setRemoveMCP(srv)
						}))
					}
				}
				meta := fmt.Sprintf("%d tools", srv.GetTools())
				if srv.GetTools() == 1 {
					meta = "1 tool"
				}
				desc := srv.GetError()
				if desc == "" && len(srv.GetMissing()) > 0 {
					desc = "Missing: " + strings.Join(srv.GetMissing(), ", ")
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, srv.GetName(), meta, desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if ev := data.MCPEvents; ev != nil && (len(ev.GetSubscriptions()) > 0 || len(ev.GetGrants()) > 0 || ev.GetUnreachable() != "") {
			var evRows []element.Node
			if ev.GetUnreachable() != "" {
				evRows = append(evRows, kit.StatusRow(t.Warning, t.Warning, ev.GetUnreachable()))
			}
			if len(ev.GetSubscriptions()) > 0 || len(ev.GetGrants()) > 0 {
				evRows = append(evRows, component.Text(
					fmt.Sprintf("%d active subscriptions · %d event grants", len(ev.GetSubscriptions()), len(ev.GetGrants())),
					style.Style{FG: t.FGSecondary},
				))
			}
			if card := kit.GroupCard(t, "MCP events", "", nil, evRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "lsp":
		var srvs []*lspv1.Server
		if data.LSP != nil {
			srvs = data.LSP.GetServers()
		}
		sub := fmt.Sprintf("%d known", len(srvs))
		if data.LSPLoading && data.LSP == nil {
			sub = "Loading..."
		}
		hasRunning := false
		hasUntrusted := false
		for _, s := range srvs {
			if len(s.GetRunning()) > 0 {
				hasRunning = true
			}
			if len(s.GetSkipped()) > 0 {
				hasUntrusted = true
			}
		}
		var lspHeadActs []element.Node
		if hasUntrusted && svcs != nil && svcs.LSP != nil {
			lspHeadActs = append(lspHeadActs, kit.PrimaryBtn("lsp-trust", "Trust workspace", style.Primary, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.LSP.Trust(bg, &lspv1.TrustRequest{}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Trusted workspace for language servers")
					}
					reload()
				}()
			}))
		}
		if hasRunning && svcs != nil && svcs.LSP != nil {
			lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-stop-all", "Stop all", style.Danger, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.LSP.Stop(bg, &lspv1.StopRequest{}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Stopped running language servers")
					}
					reload()
				}()
			}))
		}
		lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-refresh", "Refresh", style.ToneAuto, reload))
		rows = append(rows, kit.SectionHead(t, "Language servers", sub, lspHeadActs...))
		if data.LSPLoading && data.LSP == nil {
			rows = append(rows, kit.LoadingRow(t, "Probing language servers..."))
		} else if len(srvs) == 0 {
			rows = append(rows, kit.EmptyState(t, "No language servers detected", "Language servers provide diagnostics and symbol navigation.", nil))
		} else {
			var cardRows []element.Node
			for _, s := range srvs {
				srv := s
				dot := t.FGSecondary
				switch {
				case len(srv.GetRunning()) > 0:
					dot = t.Success
				case strings.EqualFold(srv.GetState(), "failed"):
					dot = t.Danger
				case strings.EqualFold(srv.GetState(), "installed"):
					dot = t.Primary
				}
				var right []element.Node
				if svcs != nil && svcs.LSP != nil {
					sid := srv.GetId()
					if srv.GetInstallable() {
						right = append(right, kit.SecondaryBtn("lsp-inst-"+sid, "Install", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
								defer cancel()
								stream, err := svcs.LSP.Install(bg, &lspv1.InstallRequest{Server: sid})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								defer stream.Close()
								for {
									if _, rerr := stream.Receive(); rerr != nil {
										if rerr != io.EOF && p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(rerr).Message)
										}
										break
									}
								}
								if p.OnNotice != nil {
									p.OnNotice("Installed " + sid)
								}
								reload()
							}()
						}))
					}
					isOn := !strings.EqualFold(srv.GetState(), "off")
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "lsp-turn-" + sid},
							Value: state.Bind(isOn, func(next bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									if _, err := svcs.LSP.Turn(bg, &lspv1.TurnRequest{Server: sid, On: next}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									reload()
								}()
							}),
						},
					}))
				}
				lspMeta := strings.Join(srv.GetExtensions(), ", ")
				cardRows = append(cardRows, kit.DotListRow(t, dot, srv.GetId(), lspMeta, srv.GetDescription(), right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "sandbox":
		var bks []*terminalv1.Backend
		if data.Backends != nil {
			bks = data.Backends.GetBackends()
		}
		var sbHeadActs []element.Node
		if len(bks) == 0 {
			sbHeadActs = append(sbHeadActs, kit.SecondaryBtn("sb-refresh", "Refresh", style.ToneAuto, reload))
		}
		rows = append(rows, kit.SectionHead(t, "Execution sandbox", "Choose where shell commands execute", sbHeadActs...))
		if data.SandboxLoading && data.Backends == nil {
			rows = append(rows, kit.LoadingRow(t, "Probing execution backends..."))
		} else if len(bks) == 0 {
			rows = append(rows, kit.EmptyState(t, "No execution backends reported", "Refresh to probe available local and container sandboxes.", nil))
		} else {
			const sandboxRightW = 20
			var cardRows []element.Node
			for _, b := range bks {
				bk := b
				dot := style.NoColor
				var right []element.Node
				switch {
				case bk.GetSelected():
					dot = t.Success
					right = append(right, kit.SecondaryBtn("sb-refresh", "Refresh", style.ToneAuto, reload))
				case bk.GetMissing():
					dot = t.FGDisabled
				case bk.GetReady():
					dot = t.Success
				default:
					dot = t.Warning
				}

				if !bk.GetSelected() && !bk.GetMissing() && svcs != nil && svcs.Backend != nil {
					bname := bk.GetName()
					btitle := bk.GetTitle()
					useTone := style.ToneAuto
					if bk.GetReady() {
						useTone = style.Primary
					}
					right = append(right, kit.SecondaryBtn("sb-use-"+bname, "Use", useTone, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							_, err := svcs.Backend.Use(bg, &terminalv1.UseRequest{Backend: bname})
							if err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Sandbox switched to " + btitle)
							}
							reload()
						}()
					}))
				}
				if bk.GetPrepares() && !bk.GetMissing() && svcs != nil && svcs.Backend != nil {
					bname := bk.GetName()
					btitle := bk.GetTitle()
					right = append(right, kit.SecondaryBtn("sb-prep-"+bname, "Prepare", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 3*time.Minute)
							defer cancel()
							stream, err := svcs.Backend.Prepare(bg, &terminalv1.PrepareRequest{Backend: bname})
							if err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							defer stream.Close()
							for {
								if _, rerr := stream.Receive(); rerr != nil {
									if rerr != io.EOF && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(rerr).Message)
									}
									break
								}
							}
							if p.OnNotice != nil {
								p.OnNotice("Prepared " + btitle)
							}
							reload()
						}()
					}))
				}

				desc := strings.TrimSpace(bk.GetAbout())
				var leftNotes []element.Node
				if !bk.GetReady() && !bk.GetSelected() {
					if note := conciseBackendHint(bk); note != "" {
						leftNotes = append(leftNotes, component.Text(note, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
					}
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, bk.GetTitle(), "", desc, leftNotes, sandboxRightW, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	default:
		var groups []*toolsv1.Group
		if data.Tools != nil {
			groups = data.Tools.GetGroups()
		}
		var toolHeadActs []element.Node
		if len(groups) <= 6 {
			toolHeadActs = append(toolHeadActs, kit.SecondaryBtn("tools-refresh", "Refresh", style.ToneAuto, reload))
		}
		rows = append(rows, kit.SectionHead(t, "Tool groups", "", toolHeadActs...))
		if data.ToolsLoading && data.Tools == nil {
			rows = append(rows, kit.LoadingRow(t, "Loading tool groups..."))
		} else if len(groups) == 0 {
			rows = append(rows, kit.EmptyState(t, "No tool groups registered", "", nil))
		} else {
			if len(groups) > 6 {
				rows = append(rows, component.Row(component.Props{
					Width:      style.Full,
					Gap:        1,
					AlignItems: style.Center,
					FlexShrink: style.Off,
				},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "tools-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
								Value: state.Bind(toolsFilter, setToolsFilter),
							},
							Placeholder: fmt.Sprintf("Filter %d tool groups...", len(groups)),
						},
						Prefix: "⌕ ",
					}),
					kit.SecondaryBtn("tools-refresh", "Refresh", style.ToneAuto, reload),
				))
			}
			q := strings.ToLower(strings.TrimSpace(toolsFilter))
			var cardRows []element.Node
			for _, g := range groups {
				grp := g
				gTitle := grp.GetTitle()
				if q != "" && !strings.Contains(strings.ToLower(gTitle+" "+grp.GetNote()+" "+grp.GetManagedNote()), q) {
					continue
				}
				onCount := int(grp.GetOn())
				blockedCount := len(grp.GetBlocked())
				on := onCount > 0
				isExternal := grp.GetManagement() == toolsv1.GroupManagement_GROUP_MANAGEMENT_EXTERNAL

				dot := t.FGDisabled
				if on {
					dot = t.Success
				}
				meta := fmt.Sprintf("%d / %d", grp.GetOn(), grp.GetTotal())
				if blockedCount > 0 && on {
					if blockedCount >= onCount {
						dot = t.Danger
						if grp.GetTotal() == 1 {
							meta = "1 tool · blocked"
						} else {
							meta = fmt.Sprintf("%d tools · blocked", grp.GetTotal())
						}
					} else {
						dot = t.Warning
						meta = fmt.Sprintf("%d / %d · %d blocked", onCount-blockedCount, grp.GetTotal(), blockedCount)
					}
				}
				if isExternal {
					meta = ""
				}
				desc := strings.TrimSpace(grp.GetNote())
				if isExternal && strings.TrimSpace(grp.GetManagedNote()) != "" {
					desc = grp.GetManagedNote()
				}
				if blockedCount > 0 && on && strings.Contains(strings.ToLower(desc), "can't run") {
					desc = ""
				}

				var right []element.Node
				if blockedCount > 0 && on {
					isOpen := expandedBlocked[gTitle]
					detLbl := "Details"
					if isOpen {
						detLbl = "Hide"
					}
					right = append(right, kit.PlainBtn("tool-blk-"+gTitle, detLbl, t.Primary, false, func() {
						next := make(map[string]bool, len(expandedBlocked)+1)
						for k, v := range expandedBlocked {
							next[k] = v
						}
						next[gTitle] = !isOpen
						setExpandedBlocked(next)
					}))
				}

				if isExternal {
					if p.OnNavigate != nil {
						linkSec := ""
						linkLbl := "Configure"
						if lk := grp.GetLink(); lk != nil {
							linkSec = lk.GetConfigSection()
							if lk.GetLabel() != "" {
								linkLbl = lk.GetLabel()
							}
						} else if len(grp.GetSectionRefs()) > 0 {
							linkSec = grp.GetSectionRefs()[0].GetKey()
						}
						if linkSec != "" {
							secTarget := linkSec
							right = append(right, kit.SecondaryBtn("tool-ext-"+gTitle, linkLbl, style.ToneAuto, func() {
								p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: secTarget, Target: secTarget})
							}))
						}
					}
				} else if svcs != nil && svcs.Tools != nil {
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "tool-grp-" + gTitle},
							Value: state.Bind(on, func(next bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									if _, err := svcs.Tools.Turn(bg, &toolsv1.TurnRequest{Words: []string{gTitle}, On: next}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									reload()
								}()
							}),
						},
					}))
				}

				var leftNotes []element.Node
				if blockedCount > 0 && expandedBlocked[gTitle] {
					for _, blk := range grp.GetBlocked() {
						leftNotes = append(leftNotes, component.Text(blk.GetTool()+": "+blk.GetWhy(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
					}
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, gTitle, meta, desc, leftNotes, 0, right...))
			}
			if len(cardRows) == 0 {
				rows = append(rows, kit.EmptyState(t, "No tool groups match \""+toolsFilter+"\"", "Clear the filter to see all groups.", nil))
			} else if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
	}

	items := []kit.SegmentOption{
		{ID: "tools-nav-tools", Label: "Tool groups", Value: "tools"},
		{ID: "tools-nav-mcp", Label: "MCP servers", Value: "mcp"},
		{ID: "tools-nav-sandbox", Label: "Execution sandbox", Value: "sandbox"},
		{ID: "tools-nav-lsp", Label: "Language servers", Value: "lsp"},
	}
	wb := kit.SidebarWorkbench(t, "tools-split", p.Viewport, "Tools", items, section, setSection, nil, kit.ScrollBody(false, rows...))
	if removeMCP == nil {
		return wb
	}

	srv := removeMCP
	dlg := kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "mcp-remove-confirm",
		Title:        "Remove MCP server " + srv.GetName() + "?",
		Message:      "This disconnects and removes the MCP server configuration from this profile.",
		ConfirmLabel: "Remove",
		CancelLabel:  "Cancel",
		ConfirmTone:  style.Danger,
		OnCancel:     func() { setRemoveMCP(nil) },
		OnConfirm: func() {
			setRemoveMCP(nil)
			if svcs == nil || svcs.MCP == nil {
				return
			}
			sname := srv.GetName()
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.MCP.Remove(bg, &mcpv1.RemoveRequest{Name: sname}); err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if p.OnNotice != nil {
					p.OnNotice("Removed MCP server " + sname)
				}
				reload()
			}()
		},
	})
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, wb, dlg)
})

// stripEnvInstructions removes shell environment-variable workarounds ("or export FOO_BAR...")
// and trailing periods from server-supplied hints so the UI never instructs users to rely on shell envs.
func stripEnvInstructions(s string) string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, pat := range []string{", or export ", " or export ", ", or set env ", " or set env "} {
		if idx := strings.Index(low, pat); idx > 0 {
			s = strings.TrimSpace(s[:idx])
			low = strings.ToLower(s)
		}
	}
	s = strings.TrimRight(s, " ,;.")
	return s
}

// conciseBackendHint synthesizes ONE non-redundant setup/install hint from a backend's checks or why field.
func conciseBackendHint(bk *terminalv1.Backend) string {
	for _, chk := range bk.GetChecks() {
		if chk == nil || chk.GetOk() {
			continue
		}
		fix := stripEnvInstructions(chk.GetFix())
		lbl := strings.TrimSpace(chk.GetLabel())
		st := strings.TrimSpace(chk.GetState())
		if fix != "" {
			if strings.EqualFold(st, "not installed") && lbl != "" {
				// Avoid repeating the binary name if fix starts with "Install <lbl>..."
				cleanFix := fix
				prefix := "Install " + lbl + " "
				if strings.HasPrefix(strings.ToLower(cleanFix), strings.ToLower(prefix)) {
					cleanFix = "install " + strings.TrimSpace(cleanFix[len(prefix):])
				}
				return "Missing " + strings.ToLower(lbl) + " — " + cleanFix
			}
			if st != "" && !strings.Contains(strings.ToLower(fix), strings.ToLower(st)) {
				return st + " — " + fix
			}
			return fix
		}
		if lbl != "" && st != "" {
			return lbl + ": " + st
		}
	}
	return stripEnvInstructions(bk.GetWhy())
}
