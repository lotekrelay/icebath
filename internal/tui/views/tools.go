package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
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
	LSPPaths       map[string]string // resolved by LspService.Which, keyed by server ID
	LSPSettings    map[string]any    // saved settings, keyed by server ID
	ToolsErr       string
	MCPErr         string
	MCPProbeServer string
	MCPProbeErr    string
	LSPErr         string
	SandboxErr     string
}

type toolsMCPReloadConfirm struct {
	Message string
	Rev     string
}

// ToolsViewProps configures the Tools, MCP Servers, LSP & Sandbox workbench.
type ToolsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	RefreshRev int
	Embedded   bool
	InlineFlow bool
	OnNavigate func(nav.Route)
	OnSignIn   func(engines.SignInRequest)
	OnNotice   func(string)
}

// ToolsView renders Tool groups (honest health dots, external-management deep links, per-tool inspection),
// Toolsets, MCP servers + OAuth/Reload/Probe/Remove/Values/Events, Execution Sandboxes (checks + Prepare), and Language Servers.
var ToolsView = component.New(func(c *state.Ctx, p ToolsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	promptSnap := state.Use(c, p.Runtime.Prompts.Store)
	storeRef := state.UseRef(c, state.NewStore(toolsData{
		ToolsLoading:   true,
		MCPLoading:     true,
		LSPLoading:     true,
		SandboxLoading: true,
	}))
	muRef := state.UseRef(c, &sync.Mutex{})
	reloadGenRef := state.UseRef(c, &atomic.Uint64{})
	prevProfileRef := state.UseRef(c, shellSnap.Profile)
	data := state.Use(c, storeRef.Current)

	resolveSec := func(sec string) string {
		switch sec {
		case "mcp", "mcp-events", "connections":
			return "mcp"
		case "lsp":
			return "lsp"
		case "sandbox", "terminal":
			return "sandbox"
		case "places", "toolsets", "tools.places":
			return "places"
		default:
			return "tools"
		}
	}
	initSec := resolveSec(p.InitialSec)
	section, setSection := state.UseState(c, initSec)
	focusMCPEvents, setFocusMCPEvents := state.UseState(c, p.InitialSec == "mcp-events" || p.Target == "mcp-events")
	toolsFilter, setToolsFilter := state.UseState(c, "")
	expandedBlocked, setExpandedBlocked := state.UseState(c, map[string]bool{})
	inspectGroup, setInspectGroup := state.UseState(c, "")
	removeMCP, setRemoveMCP := state.UseState[*mcpv1.Server](c, nil)
	removeMCPPurge, setRemoveMCPPurge := state.UseState(c, false)
	signOutMCP, setSignOutMCP := state.UseState(c, "")
	reloadMCPConfirm, setReloadMCPConfirm := state.UseState[*toolsMCPReloadConfirm](c, nil)
	addMCP, setAddMCP := state.UseState(c, false)
	editMCP, setEditMCP := state.UseState(c, "")
	endpointOpen, setEndpointOpen := state.UseState(c, false)
	mcpValuesOpen, setMCPValuesOpen := state.UseState(c, false)
	endMCPEvent, setEndMCPEvent := state.UseState[*mcpv1.EventActionRequest](c, nil)
	addLSP, setAddLSP := state.UseState(c, false)
	editLSP, setEditLSP := state.UseState(c, "")
	removeLSP, setRemoveLSP := state.UseState[*lspv1.Server](c, nil)
	trustLSPConfirm, setTrustLSPConfirm := state.UseState(c, false)
	lspInstall, setLSPInstall := state.UseState[*lspInstallTarget](c, nil)
	backendPrep, setBackendPrep := state.UseState[*backendPrepareTarget](c, nil)
	searchOpen, setSearchOpen := state.UseState(c, false)
	editPlace, setEditPlace := state.UseState(c, "")

	updateData := func(fn func(*toolsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		gen := reloadGenRef.Current.Add(1)
		isCurrent := func() bool { return reloadGenRef.Current.Load() == gen }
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
		needTools := !p.Embedded || section == "tools" || section == "places"
		needMCP := !p.Embedded || section == "mcp"
		needSandbox := !p.Embedded || section == "sandbox"
		needLSP := !p.Embedded || section == "lsp"
		updateData(func(d *toolsData) {
			d.ToolsLoading = needTools
			d.MCPLoading = needMCP
			d.LSPLoading = needLSP
			d.SandboxLoading = needSandbox
			if needTools {
				d.ToolsErr = ""
			}
			if needMCP {
				d.MCPErr = ""
			}
			if needLSP {
				d.LSPErr = ""
			}
			if needSandbox {
				d.SandboxErr = ""
			}
		})
		cwd := p.Runtime.CWD()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			var wg sync.WaitGroup

			if needTools && svcs.Tools != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					tl, err := svcs.Tools.List(bg, &toolsv1.ListRequest{})
					if !isCurrent() {
						return
					}
					updateData(func(d *toolsData) {
						d.ToolsLoading = false
						if err != nil {
							d.ToolsErr = rt.DescribeError(err).Message
						} else {
							d.Tools = tl
						}
					})
				}()
			} else if needTools {
				updateData(func(d *toolsData) { d.ToolsLoading = false })
			}

			if needMCP && svcs.MCP != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					mc, mcErr := svcs.MCP.List(bg, &mcpv1.ListRequest{})
					ev, evErr := svcs.MCP.Events(bg, &mcpv1.EventsRequest{})
					if !isCurrent() {
						return
					}
					updateData(func(d *toolsData) {
						d.MCPLoading = false
						if mcErr != nil {
							d.MCPErr = rt.DescribeError(mcErr).Message
						} else {
							d.MCP = mc
						}
						if evErr == nil {
							d.MCPEvents = ev
						} else if d.MCPErr == "" {
							d.MCPErr = rt.DescribeError(evErr).Message
						}
					})
				}()
			} else if needMCP {
				updateData(func(d *toolsData) { d.MCPLoading = false })
			}

			if needSandbox && svcs.Backend != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					bk, err := svcs.Backend.Backends(bg, &terminalv1.BackendsRequest{Folder: cwd})
					if !isCurrent() {
						return
					}
					updateData(func(d *toolsData) {
						d.SandboxLoading = false
						if err != nil {
							d.SandboxErr = rt.DescribeError(err).Message
						} else {
							d.Backends = bk
						}
					})
				}()
			} else if needSandbox {
				updateData(func(d *toolsData) { d.SandboxLoading = false })
			}

			if needLSP && svcs.LSP != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ls, err := svcs.LSP.Status(bg, &lspv1.StatusRequest{})
					var saved map[string]any
					if svcs.Config != nil {
						if resp, cerr := svcs.Config.Get(bg, &configv1.GetRequest{Key: "tools.lsp.servers"}); cerr == nil {
							held, _ := icebath.DecodeValue(resp.GetSetting().GetValue())
							saved, _ = held.(map[string]any)
						}
					}
					if !isCurrent() {
						return
					}
					updateData(func(d *toolsData) {
						d.LSPLoading = false
						if err != nil {
							d.LSPErr = rt.DescribeError(err).Message
						} else {
							d.LSP = ls
							d.LSPSettings = saved
						}
					})
				}()
			} else if needLSP {
				updateData(func(d *toolsData) { d.LSPLoading = false })
			}

			wg.Wait()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		if prevProfileRef.Current != shellSnap.Profile {
			prevProfileRef.Current = shellSnap.Profile
			updateData(func(d *toolsData) {
				*d = toolsData{
					Rev:            d.Rev,
					ToolsLoading:   true,
					MCPLoading:     true,
					LSPLoading:     true,
					SandboxLoading: true,
				}
			})
			setInspectGroup("")
			setRemoveMCP(nil)
			setRemoveMCPPurge(false)
			setSignOutMCP("")
			setReloadMCPConfirm(nil)
			setAddMCP(false)
			setEditMCP("")
			setEndpointOpen(false)
			setMCPValuesOpen(false)
			setEndMCPEvent(nil)
			setAddLSP(false)
			setEditLSP("")
			setRemoveLSP(nil)
			setTrustLSPConfirm(false)
			setLSPInstall(nil)
			setBackendPrep(nil)
			setSearchOpen(false)
			setEditPlace("")
			setFocusMCPEvents(false)
		}
		reload()
		return nil
	}, state.On(p.Runtime, p.RefreshRev, shellSnap.Profile, section))

	state.UseEffect(c, func() state.Cleanup {
		sec := resolveSec(p.InitialSec)
		setSection(sec)
		wantsEvents := p.InitialSec == "mcp-events" || p.Target == "mcp-events"
		arg := strings.TrimSpace(p.Argument)
		if arg == "" {
			setFocusMCPEvents(wantsEvents)
			return nil
		}
		fields := strings.Fields(arg)
		verb := strings.ToLower(fields[0])
		rest := ""
		if len(fields) > 1 {
			rest = strings.TrimSpace(strings.Join(fields[1:], " "))
		}
		switch sec {
		case "mcp":
			switch verb {
			case "events":
				wantsEvents = true
			case "add":
				setAddMCP(true)
			case "values":
				setMCPValuesOpen(true)
			case "endpoint":
				setEndpointOpen(true)
			case "show", "edit":
				if rest != "" {
					setEditMCP(rest)
				}
			default:
				setEditMCP(arg)
			}
		case "lsp":
			switch verb {
			case "add":
				setAddLSP(true)
			case "install-all":
				setLSPInstall(&lspInstallTarget{All: true})
			case "install":
				if rest != "" {
					setLSPInstall(&lspInstallTarget{Server: rest})
				} else {
					setLSPInstall(&lspInstallTarget{All: true})
				}
			case "trust":
				setTrustLSPConfirm(true)
			}
		case "places":
			setEditPlace(arg)
		case "tools":
			setToolsFilter(arg)
		}
		setFocusMCPEvents(wantsEvents)
		return nil
	}, state.On(p.InitialSec, p.Target, p.Argument, p.NavSeq))

	svcs := p.Runtime.Services()

	runMCPEvent := func(req *mcpv1.EventActionRequest) {
		if svcs == nil || svcs.MCP == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.MCP.EventAction(bg, req)
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			updateData(func(d *toolsData) { d.MCPEvents = resp.GetEvents() })
			if p.OnNotice != nil {
				p.OnNotice(resp.GetSaid())
			}
		}()
	}

	runMCPReload := func(ask, always bool, rev string) {
		if svcs == nil || svcs.MCP == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.MCP.Reload(bg, &mcpv1.ReloadRequest{Ask: ask, Always: always, Rev: rev})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if resp.GetConfirmRequired() {
				msg := strings.TrimSpace(resp.GetMessage())
				if msg == "" {
					msg = "Reconnect configured MCP servers now?"
				}
				setReloadMCPConfirm(&toolsMCPReloadConfirm{Message: msg, Rev: rev})
				return
			}
			if p.OnNotice != nil {
				switch {
				case len(resp.GetFailed()) > 0:
					p.OnNotice("MCP reload failed for: " + strings.Join(resp.GetFailed(), ", "))
				case resp.GetServers() > 0:
					p.OnNotice(fmt.Sprintf("Reloaded %s (%s ready)",
						kit.Plural(int(resp.GetServers()), "MCP server", "MCP servers"),
						kit.Plural(int(resp.GetTools()), "tool", "tools"),
					))
				default:
					p.OnNotice("Reloaded MCP servers")
				}
			}
			reload()
		}()
	}

	var rows []element.Node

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
		clearProbeErr := func() {
			if data.MCPProbeErr != "" || data.MCPProbeServer != "" {
				updateData(func(d *toolsData) {
					d.MCPProbeServer = ""
					d.MCPProbeErr = ""
				})
			}
		}
		compact := p.Viewport.W < kit.WideFrom
		var mcpHeadActs []element.Node
		if compact {
			if svcs != nil && svcs.MCP != nil {
				mcpHeadActs = append(mcpHeadActs, kit.PrimaryBtn("mcp-add", "Add server", style.Primary, func() {
					clearProbeErr()
					setAddMCP(true)
				}))
			}
			var moreOpts []kit.SplitOption
			if svcs != nil && svcs.MCP != nil {
				moreOpts = append(moreOpts,
					kit.SplitOption{ID: "reload", Label: "Reload servers", Run: func() {
						clearProbeErr()
						runMCPReload(true, false, data.MCP.GetRev())
					}},
					kit.SplitOption{ID: "secrets", Label: "Secrets", Run: func() {
						clearProbeErr()
						setMCPValuesOpen(true)
					}},
				)
			}
			if p.OnNavigate != nil {
				moreOpts = append(moreOpts, kit.SplitOption{ID: "settings", Label: "Settings", DividerBefore: len(moreOpts) > 0, Run: func() {
					p.OnNavigate(nav.SettingsRoute(nav.SettingsExtensions, "mcp", "tools.mcp", ""))
				}})
			}
			if len(moreOpts) > 0 {
				mcpHeadActs = append(mcpHeadActs, kit.SplitButton(kit.SplitButtonProps{
					ID:      "mcp-more",
					Label:   "More",
					Options: moreOpts,
				}))
			}
			mcpHeadActs = append(mcpHeadActs, kit.SecondaryBtn("mcp-refresh", "Refresh", style.ToneAuto, func() {
				clearProbeErr()
				reload()
			}))
		} else {
			if svcs != nil && svcs.MCP != nil {
				mcpHeadActs = append(mcpHeadActs,
					kit.PrimaryBtn("mcp-add", "Add server", style.Primary, func() {
						clearProbeErr()
						setAddMCP(true)
					}),
					kit.SecondaryBtn("mcp-reload-all", "Reload", style.ToneAuto, func() {
						clearProbeErr()
						runMCPReload(true, false, data.MCP.GetRev())
					}),
					kit.SecondaryBtn("mcp-values", "Secrets", style.ToneAuto, func() {
						clearProbeErr()
						setMCPValuesOpen(true)
					}),
				)
			}
			if p.OnNavigate != nil {
				mcpHeadActs = append(mcpHeadActs, kit.SecondaryBtn("mcp-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.SettingsRoute(nav.SettingsExtensions, "mcp", "tools.mcp", ""))
				}))
			}
			mcpHeadActs = append(mcpHeadActs, kit.SecondaryBtn("mcp-refresh", "Refresh", style.ToneAuto, func() {
				clearProbeErr()
				reload()
			}))
		}
		rows = append(rows, kit.SectionHead(t, "MCP servers", sub, mcpHeadActs...))
		if data.MCPErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.MCPErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if data.MCPProbeErr != "" {
			var probeLines []element.Node
			if data.MCPProbeServer != "" {
				probeLines = append(probeLines, component.Text(data.MCPProbeServer+" probe failed", style.Style{FG: t.Danger, Attrs: style.Bold}))
			}
			probeLines = append(probeLines, component.Text(data.MCPProbeErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, probeLines...),
					kit.PlainBtn("mcp-probe-err-dismiss", "Dismiss", t.FGSecondary, true, clearProbeErr),
				),
			))
		}
		rows = append(rows, renderMCPConnections(t, promptSnap.Items, func(op *mcpv1.Operation) {
			if svcs == nil || svcs.MCP == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				msg := "Checking connections"
				if _, err := svcs.MCP.Wake(bg, &mcpv1.WakeRequest{Id: op.GetId(), Session: op.GetSession()}); err != nil {
					msg = rt.DescribeError(err).Message
				}
				if p.OnNotice != nil {
					p.OnNotice(msg)
				}
			}()
		}, func(op *mcpv1.Operation, target string) {
			if svcs == nil || svcs.MCP == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
				defer cancel()
				msg := "Retrying " + target
				resp, err := svcs.MCP.Retry(bg, &mcpv1.RetryRequest{Id: op.GetId(), Session: op.GetSession(), Names: []string{target}})
				if err != nil {
					msg = rt.DescribeError(err).Message
				}
				for _, tg := range resp.GetOperation().GetTargets() {
					if tg.GetName() == target && tg.GetDetail() != "" {
						msg = target + ": " + tg.GetDetail()
					}
				}
				if p.OnNotice != nil {
					p.OnNotice(msg)
				}
			}()
		})...)
		var mcpEventsCard element.Node
		if ev := data.MCPEvents; focusMCPEvents || (ev != nil && (len(ev.GetSubscriptions()) > 0 || len(ev.GetGrants()) > 0 || ev.GetUnreachable() != "")) {
			var evRows []element.Node
			if ev != nil && ev.GetUnreachable() != "" {
				unreach := toolsCleanWebhookNote(ev.GetUnreachable())
				var whBtn element.Node
				if p.OnNavigate != nil {
					whBtn = kit.SecondaryBtn("mcp-events-webhook-settings", "Open settings", style.ToneAuto, func() {
						p.OnNavigate(nav.ResolveConfigRoute("webhook_listener.enabled", "webhook_listener"))
					})
				}
				evRows = append(evRows, kit.DotListRow(t, t.Warning, "Webhook listener is off", "", unreach, whBtn))
			}
			if ev != nil && (len(ev.GetSubscriptions()) > 0 || len(ev.GetGrants()) > 0) {
				evRows = append(evRows, component.Text(
					kit.Plural(len(ev.GetSubscriptions()), "active subscription", "active subscriptions")+" · "+kit.Plural(len(ev.GetGrants()), "event grant", "event grants"),
					style.Style{FG: t.FGSecondary},
				))
				evRows = append(evRows, renderMCPEventRows(t, ev, runMCPEvent, setEndMCPEvent)...)
			} else if focusMCPEvents && len(evRows) == 0 {
				evRows = append(evRows, component.Text("No active event subscriptions or approvals.", style.Style{FG: t.FGSecondary}))
			}
			if card := kit.GroupCard(t, "MCP events", "", nil, evRows...); card != nil {
				mcpEventsCard = component.Box(component.Props{ID: "mcp-events-section", Width: style.Full, FlexShrink: style.Off}, card)
			}
		}
		if focusMCPEvents && mcpEventsCard != nil {
			rows = append(rows, mcpEventsCard)
		}
		if data.MCPLoading && data.MCP == nil {
			rows = append(rows, kit.LoadingRow(t, "Loading MCP servers..."))
		} else if len(srvs) == 0 && data.MCPErr == "" {
			rows = append(rows, kit.EmptyState(t, "No MCP servers configured", "Add a stdio or HTTP server, or install one from the catalog.", nil))
		} else if len(srvs) > 0 {
			var cardRows []element.Node
			for _, s := range srvs {
				srv := s
				sname := srv.GetName()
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
					right = append(right, kit.PrimaryBtn("mcp-signin-"+sname, "Sign in", style.Primary, func() {
						clearProbeErr()
						p.OnSignIn(engines.SignInRequest{Kind: icebath.SignInMCP, Name: sname})
					}))
				} else if srv.GetOauth() && srv.GetSignedIn() && svcs != nil && svcs.SignIn != nil {
					right = append(right, kit.SecondaryBtn("mcp-signout-"+sname, "Sign out", style.ToneAuto, func() {
						clearProbeErr()
						setSignOutMCP(sname)
					}))
				}
				if svcs != nil && svcs.MCP != nil {
					runProbe := func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
							defer cancel()
							resp, err := svcs.MCP.Probe(bg, &mcpv1.ProbeRequest{Name: sname})
							if err != nil {
								msg := rt.DescribeError(err).Message
								updateData(func(d *toolsData) {
									d.MCPProbeServer = sname
									d.MCPProbeErr = msg
								})
								if p.OnNotice != nil {
									p.OnNotice(msg)
								}
								return
							}
							if !resp.GetOk() {
								msg := strings.TrimSpace(resp.GetError() + "\n" + resp.GetNextStep())
								if msg == "" {
									msg = sname + " did not connect"
								}
								updateData(func(d *toolsData) {
									d.MCPProbeServer = sname
									d.MCPProbeErr = msg
								})
								if p.OnNotice != nil {
									p.OnNotice(msg)
								}
							} else {
								updateData(func(d *toolsData) {
									d.MCPProbeServer = ""
									d.MCPProbeErr = ""
								})
								if p.OnNotice != nil {
									p.OnNotice(sname + " connected · " + kit.Plural(len(resp.GetTools()), "tool", "tools"))
								}
							}
							reload()
						}()
					}
					if compact {
						opts := []kit.SplitOption{
							{ID: "probe", Label: "Probe connection", Run: runProbe},
						}
						if srv.GetExtension() == "" {
							opts = append(opts, kit.SplitOption{
								ID:            "remove",
								Label:         "Remove server",
								DividerBefore: true,
								Danger:        true,
								Run: func() {
									setRemoveMCPPurge(false)
									setRemoveMCP(srv)
								},
							})
						}
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:    "mcp-edit-" + sname,
							Label: "Edit",
							OnDefault: func() {
								clearProbeErr()
								setEditMCP(sname)
							},
							Options: opts,
						}))
					} else {
						right = append(right,
							kit.SecondaryBtn("mcp-edit-"+sname, "Edit", style.ToneAuto, func() {
								clearProbeErr()
								setEditMCP(sname)
							}),
							kit.SecondaryBtn("mcp-probe-"+sname, "Probe", style.ToneAuto, runProbe),
						)
						if srv.GetExtension() == "" {
							right = append(right, kit.SecondaryBtn("mcp-rm-"+sname, "Remove", style.ToneAuto, func() {
								setRemoveMCPPurge(false)
								setRemoveMCP(srv)
							}))
						}
					}
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "mcp-toggle-" + sname, Tooltip: "Enable or disable " + sname},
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
					}))
				}
				var metaParts []string
				if srv.GetShown() != "" {
					metaParts = append(metaParts, srv.GetShown())
				}
				if srv.GetTransport() != "" {
					metaParts = append(metaParts, srv.GetTransport())
				}
				metaParts = append(metaParts, kit.Plural(int(srv.GetTools()), "tool", "tools"))
				if srv.GetExtension() != "" {
					metaParts = append(metaParts, "extension: "+srv.GetExtension())
				}
				desc := srv.GetError()
				if desc == "" && len(srv.GetMissing()) > 0 {
					desc = "Missing: " + strings.Join(srv.GetMissing(), ", ")
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, sname, strings.Join(metaParts, " · "), desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if !focusMCPEvents && mcpEventsCard != nil {
			rows = append(rows, mcpEventsCard)
		}
		if svcs != nil && svcs.MCP != nil {
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.ListRow(t, "MCP endpoint", "", "Connect other MCP clients to icebath",
					kit.SecondaryBtn("mcp-endpoint", "Open", style.ToneAuto, func() { setEndpointOpen(true) })),
			))
		}

	case "places":
		rows = append(rows, renderToolPlaces(t, data, setEditPlace, reload)...)

	case "lsp":
		compact := p.Viewport.W < kit.WideFrom
		var srvs []*lspv1.Server
		if data.LSP != nil {
			srvs = data.LSP.GetServers()
		}
		hasAutoInstallNote := false
		for _, s := range srvs {
			if toolsIsAutoInstallBoilerplate(s.GetInstall()) {
				hasAutoInstallNote = true
				break
			}
		}
		sub := kit.Plural(len(srvs), "server", "servers")
		if hasAutoInstallNote {
			sub += " · Installed automatically on first use"
		}
		if data.LSPLoading && data.LSP == nil {
			sub = "Loading..."
		}
		hasRunning := false
		hasUntrusted := false
		hasInstallable := false
		for _, s := range srvs {
			if len(s.GetRunning()) > 0 {
				hasRunning = true
			}
			if len(s.GetSkipped()) > 0 {
				hasUntrusted = true
			}
			if s.GetInstallable() {
				hasInstallable = true
			}
		}
		if data.LSP != nil && len(data.LSP.GetSkipped()) > 0 {
			hasUntrusted = true
		}
		stopAllLSP := func() {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.LSP.Stop(bg, &lspv1.StopRequest{})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					if resp.GetStopped() > 0 {
						p.OnNotice("Stopped " + kit.Plural(int(resp.GetStopped()), "language server", "language servers"))
					} else {
						p.OnNotice("No running language servers to stop")
					}
				}
				reload()
			}()
		}
		var lspHeadActs []element.Node
		if compact {
			if hasUntrusted && svcs != nil && svcs.LSP != nil {
				lspHeadActs = append(lspHeadActs, kit.PrimaryBtn("lsp-trust", "Trust workspace", style.Primary, func() {
					setTrustLSPConfirm(true)
				}))
			} else if hasInstallable && svcs != nil && svcs.LSP != nil {
				lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-inst-all", "Install all", style.ToneAuto, func() {
					setLSPInstall(&lspInstallTarget{All: true})
				}))
			}
			var moreOpts []kit.SplitOption
			if hasUntrusted && hasInstallable && svcs != nil && svcs.LSP != nil {
				moreOpts = append(moreOpts, kit.SplitOption{ID: "install-all", Label: "Install all", Run: func() {
					setLSPInstall(&lspInstallTarget{All: true})
				}})
			}
			if svcs != nil && svcs.LSP != nil {
				moreOpts = append(moreOpts, kit.SplitOption{ID: "add", Label: "Add server", Run: func() { setAddLSP(true) }})
			}
			if hasRunning && svcs != nil && svcs.LSP != nil {
				moreOpts = append(moreOpts, kit.SplitOption{ID: "stop-all", Label: "Stop all", Danger: true, Run: stopAllLSP})
			}
			if p.OnNavigate != nil {
				moreOpts = append(moreOpts, kit.SplitOption{ID: "settings", Label: "Settings", DividerBefore: len(moreOpts) > 0, Run: func() {
					p.OnNavigate(nav.SettingsRoute(nav.SettingsExtensions, "lsp", "tools.lsp", ""))
				}})
			}
			if len(moreOpts) > 0 {
				lspHeadActs = append(lspHeadActs, kit.SplitButton(kit.SplitButtonProps{
					ID:      "lsp-more",
					Label:   "More",
					Options: moreOpts,
				}))
			}
			lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-refresh", "Refresh", style.ToneAuto, reload))
		} else {
			if hasUntrusted && svcs != nil && svcs.LSP != nil {
				lspHeadActs = append(lspHeadActs, kit.PrimaryBtn("lsp-trust", "Trust workspace", style.Primary, func() {
					setTrustLSPConfirm(true)
				}))
			}
			if hasInstallable && svcs != nil && svcs.LSP != nil {
				lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-inst-all", "Install all", style.ToneAuto, func() {
					setLSPInstall(&lspInstallTarget{All: true})
				}))
			}
			if hasRunning && svcs != nil && svcs.LSP != nil {
				lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-stop-all", "Stop all", style.Danger, stopAllLSP))
			}
			if svcs != nil && svcs.LSP != nil {
				lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-add", "Add server", style.ToneAuto, func() { setAddLSP(true) }))
			}
			if p.OnNavigate != nil {
				lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.SettingsRoute(nav.SettingsExtensions, "lsp", "tools.lsp", ""))
				}))
			}
			lspHeadActs = append(lspHeadActs, kit.SecondaryBtn("lsp-refresh", "Refresh", style.ToneAuto, reload))
		}
		rows = append(rows, kit.SectionHead(t, "Language servers", sub, lspHeadActs...))
		if data.LSPErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.LSPErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if ls := data.LSP; ls != nil {
			if !ls.GetChecking() {
				var lspActs []element.Node
				if svcs != nil && svcs.Config != nil {
					lspActs = append(lspActs, kit.PrimaryBtn("lsp-checking-enable", "Turn on", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Config.Set(bg, &configv1.SetRequest{
								Key:       "tools.lsp.enabled",
								Value:     "true",
								Consented: true,
							}); err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Enabled language server checks")
							}
							reload()
						}()
					}))
				}
				if p.OnNavigate != nil {
					lspActs = append(lspActs, kit.SecondaryBtn("lsp-checking-cfg", "Settings", style.ToneAuto, func() {
						p.OnNavigate(nav.SettingsRoute(nav.SettingsExtensions, "lsp", "tools.lsp", ""))
					}))
				}
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 1,
					kit.ListRow(t, "LSP diagnostics checking is turned off", "", "Run language servers on edited files to catch errors early.", lspActs...),
				))
			}
			if ls.GetExcludeRootsInvalid() {
				var cfgBtn element.Node
				if p.OnNavigate != nil {
					cfgBtn = kit.SecondaryBtn("lsp-exclude-roots-cfg", "Open settings", style.ToneAuto, func() {
						p.OnNavigate(nav.ResolveConfigRoute("tools.lsp.exclude_roots", "tools.lsp"))
					})
				}
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 1,
					kit.ListRow(t, "Excluded LSP roots setting is invalid", "", "All folders are currently skipped. Update excluded LSP roots in Settings.", cfgBtn),
				))
			}
			for _, w := range ls.GetWarnings() {
				if strings.TrimSpace(w) != "" {
					rows = append(rows, kit.StatusRow(t.Warning, t.Warning, w))
				}
			}
			if skipped := ls.GetSkipped(); len(skipped) > 0 {
				rows = append(rows, kit.StatusRow(t.Warning, t.Warning,
					fmt.Sprintf("%s skipped because they are untrusted: %s", kit.Plural(len(skipped), "folder", "folders"), strings.Join(skipped, ", ")),
				))
			}
		}
		if data.LSPLoading && data.LSP == nil {
			rows = append(rows, kit.LoadingRow(t, "Probing language servers..."))
		} else if len(srvs) == 0 && data.LSPErr == "" {
			rows = append(rows, kit.EmptyState(t, "No language servers detected", "Language servers provide diagnostics and symbol navigation.", nil))
		} else if len(srvs) > 0 {
			var cardRows []element.Node
			for _, s := range srvs {
				srv := s
				sid := srv.GetId()
				dot := t.FGSecondary
				switch {
				case len(srv.GetRunning()) > 0:
					dot = t.Success
				case len(srv.GetFailed()) > 0 || strings.EqualFold(srv.GetState(), "failed"):
					dot = t.Danger
				case len(srv.GetSkipped()) > 0:
					dot = t.Warning
				case srv.GetPath() != "" || strings.EqualFold(srv.GetState(), "installed"):
					dot = t.Primary
				}
				var right []element.Node
				if svcs != nil && svcs.LSP != nil {
					_, located := data.LSPPaths[sid]
					pathLbl := "Binary"
					if located {
						pathLbl = "Hide path"
					}
					togglePath := func() {
						go func() {
							path := ""
							if !located {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := svcs.LSP.Which(bg, &lspv1.WhichRequest{Server: sid})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								path = resp.GetPath()
							}
							updateData(func(d *toolsData) {
								next := make(map[string]string, len(d.LSPPaths)+1)
								for k, v := range d.LSPPaths {
									next[k] = v
								}
								if located {
									delete(next, sid)
								} else {
									next[sid] = path
								}
								d.LSPPaths = next
							})
						}()
					}
					canEdit := svcs.Config != nil && (srv.GetAdded() || data.LSPSettings[sid] != nil)
					_, hasSaved := data.LSPSettings[sid]
					if compact {
						if srv.GetInstallable() {
							right = append(right, kit.SecondaryBtn("lsp-inst-"+sid, "Install", style.Primary, func() {
								setLSPInstall(&lspInstallTarget{Server: sid})
							}))
						}
						var manageOpts []kit.SplitOption
						manageOpts = append(manageOpts, kit.SplitOption{ID: "path", Label: pathLbl, Run: togglePath})
						if canEdit {
							manageOpts = append(manageOpts, kit.SplitOption{ID: "edit", Label: "Edit", Run: func() { setEditLSP(sid) }})
						}
						if srv.GetAdded() {
							manageOpts = append(manageOpts, kit.SplitOption{ID: "remove", Label: "Remove", DividerBefore: true, Danger: true, Run: func() { setRemoveLSP(srv) }})
						} else if hasSaved {
							manageOpts = append(manageOpts, kit.SplitOption{ID: "reset", Label: "Reset", DividerBefore: true, Danger: true, Run: func() { setRemoveLSP(srv) }})
						}
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:      "lsp-manage-" + sid,
							Label:   "Manage",
							Options: manageOpts,
						}))
					} else {
						right = append(right, kit.PlainBtn("lsp-path-"+sid, pathLbl, t.Primary, false, togglePath))
						if srv.GetInstallable() {
							right = append(right, kit.SecondaryBtn("lsp-inst-"+sid, "Install", style.Primary, func() {
								setLSPInstall(&lspInstallTarget{Server: sid})
							}))
						}
						if canEdit {
							right = append(right, kit.SecondaryBtn("lsp-edit-"+sid, "Edit", style.ToneAuto, func() {
								setEditLSP(sid)
							}))
						}
						if srv.GetAdded() {
							right = append(right, kit.SecondaryBtn("lsp-rm-"+sid, "Remove", style.ToneAuto, func() { setRemoveLSP(srv) }))
						} else if hasSaved {
							right = append(right, kit.SecondaryBtn("lsp-reset-"+sid, "Reset", style.ToneAuto, func() { setRemoveLSP(srv) }))
						}
					}
					isOn := !strings.EqualFold(srv.GetState(), "off")
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "lsp-turn-" + sid, Tooltip: "Enable or disable " + sid},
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
				var metaParts []string
				if srv.GetState() != "" {
					metaParts = append(metaParts, srv.GetState())
				}
				if len(srv.GetExtensions()) > 0 {
					metaParts = append(metaParts, strings.Join(srv.GetExtensions(), ", "))
				}
				var leftNotes []element.Node
				if srv.GetAdded() && srv.GetCommand() != "" {
					leftNotes = append(leftNotes, component.Text("Command: "+srv.GetCommand(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				if srv.GetStandsInFor() != "" {
					leftNotes = append(leftNotes, component.Text("Fallback for "+srv.GetStandsInFor(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				if srv.GetInstall() != "" && srv.GetPath() == "" && !toolsIsAutoInstallBoilerplate(srv.GetInstall()) {
					leftNotes = append(leftNotes, component.Text(srv.GetInstall(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
				}
				if len(srv.GetRunning()) > 0 {
					leftNotes = append(leftNotes, component.Text("Running in: "+strings.Join(srv.GetRunning(), ", "), style.Style{FG: t.Success, TextWrap: style.WrapWord}))
				}
				if len(srv.GetFailed()) > 0 {
					msg := "Failed in: " + strings.Join(srv.GetFailed(), ", ")
					if srv.GetRetry() != "" {
						msg += " · retry in " + srv.GetRetry()
					}
					leftNotes = append(leftNotes, component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
				}
				if len(srv.GetSkipped()) > 0 {
					leftNotes = append(leftNotes, component.Text("Skipped (untrusted): "+strings.Join(srv.GetSkipped(), ", "), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				if len(srv.GetDeclined()) > 0 {
					leftNotes = append(leftNotes, component.Text("Delegated to primary: "+strings.Join(srv.GetDeclined(), ", "), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
				}
				if path, ok := data.LSPPaths[sid]; ok {
					if path == "" {
						path = "Not installed"
					}
					leftNotes = append(leftNotes, component.Text(path, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, sid, strings.Join(metaParts, " · "), srv.GetDescription(), leftNotes, 0, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if ls := data.LSP; ls != nil {
			var cfgRows []element.Node
			trusted := "None"
			if len(ls.GetTrustedWorkspaces()) > 0 {
				trusted = strings.Join(ls.GetTrustedWorkspaces(), ", ")
			}
			excluded := "None"
			if len(ls.GetExcludeRoots()) > 0 {
				excluded = strings.Join(ls.GetExcludeRoots(), ", ")
			}
			retryText := "Disabled until restart"
			if ls.GetBrokenRetrySeconds() > 0 {
				retryText = fmt.Sprintf("%.0fs", ls.GetBrokenRetrySeconds())
			}
			autoInst := "Off"
			if ls.GetInstallWhenNeeded() {
				autoInst = "On"
			}
			cfgRows = append(cfgRows,
				kit.ListRow(t, "Trusted workspaces", "", trusted),
				kit.ListRow(t, "Excluded roots", "", excluded),
				kit.ListRow(t, "Diagnostics timing", "",
					fmt.Sprintf("Mode: %s · wait %.0fs · warmup %.0fs · retry: %s · auto-install: %s",
						ls.GetWaitMode(), ls.GetWaitTimeout(), ls.GetWarmupTimeout(), retryText, autoInst)),
			)
			if card := kit.GroupCard(t, "Workspaces and timing", "", nil, cfgRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "sandbox":
		var bks []*terminalv1.Backend
		if data.Backends != nil {
			bks = data.Backends.GetBackends()
		}
		var sbHeadActs []element.Node
		if p.OnNavigate != nil {
			sbHeadActs = append(sbHeadActs, kit.SecondaryBtn("sb-settings", "Settings", style.ToneAuto, func() {
				p.OnNavigate(nav.SettingsRoute(nav.SettingsSecurity, "sandbox", "terminal", ""))
			}))
		}
		sbHeadActs = append(sbHeadActs, kit.SecondaryBtn("sb-refresh", "Refresh", style.ToneAuto, reload))
		rows = append(rows, kit.SectionHead(t, "Execution sandbox", "Choose where shell commands execute", sbHeadActs...))
		if data.SandboxErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.SandboxErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if v := strings.TrimSpace(data.Backends.GetVariable()); v != "" {
			rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text("Active sandbox backend is overridden by environment variable "+v+".", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		}
		if data.SandboxLoading && data.Backends == nil {
			rows = append(rows, kit.LoadingRow(t, "Probing execution backends..."))
		} else if len(bks) == 0 && data.SandboxErr == "" {
			rows = append(rows, kit.EmptyState(t, "No execution backends reported", "Refresh to probe available local and container sandboxes.", nil))
		} else if len(bks) > 0 {
			var cardRows []element.Node
			for _, b := range bks {
				bk := b
				bname := bk.GetName()
				btitle := bk.GetTitle()
				dot := style.NoColor
				switch {
				case bk.GetMissing():
					if bk.GetSelected() {
						dot = t.Danger
					} else {
						dot = t.FGDisabled
					}
				case !bk.GetReady():
					if bk.GetSelected() {
						dot = t.Danger
					} else {
						dot = t.Warning
					}
				default:
					dot = t.Success
				}

				var right []element.Node
				cfgSetting := ""
				for _, chk := range bk.GetChecks() {
					if chk != nil && !chk.GetOk() && chk.GetSetting() != "" {
						cfgSetting = chk.GetSetting()
						break
					}
				}
				if p.OnNavigate != nil && (cfgSetting != "" || bk.GetSection() != "") {
					sec, key := bk.GetSection(), cfgSetting
					right = append(right, kit.SecondaryBtn("sb-cfg-"+bname, "Configure", style.ToneAuto, func() {
						if key != "" {
							p.OnNavigate(nav.ResolveConfigRoute(key, ""))
						} else {
							p.OnNavigate(nav.ResolveConfigRoute(sec, sec))
						}
					}))
				}
				if !bk.GetSelected() && !bk.GetMissing() && svcs != nil && svcs.Backend != nil {
					useTone := style.ToneAuto
					if bk.GetReady() {
						useTone = style.Primary
					}
					right = append(right, kit.SecondaryBtn("sb-use-"+bname, "Use", useTone, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.Backend.Use(bg, &terminalv1.UseRequest{Backend: bname, Folder: p.Runtime.CWD()})
							if err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								note := strings.TrimSpace(resp.GetNote())
								switch {
								case resp.GetHeld():
									if note == "" {
										note = "Saved " + btitle + ", but an environment variable overrides the active backend."
									}
									p.OnNotice(note)
								case note != "":
									p.OnNotice(note)
								default:
									p.OnNotice("Sandbox switched to " + btitle)
								}
							}
							reload()
						}()
					}))
				}
				showPrepare := bk.GetPrepares() && !bk.GetMissing() && svcs != nil && svcs.Backend != nil
				if showPrepare {
					right = append(right, kit.SecondaryBtn("sb-prep-"+bname, "Prepare", style.ToneAuto, func() {
						setBackendPrep(&backendPrepareTarget{Name: bname, Title: btitle})
					}))
				}

				var metaParts []string
				if bk.GetSelected() {
					metaParts = append(metaParts, "Active")
				}
				if bk.GetState() != "" && (!bk.GetSelected() || !bk.GetReady()) {
					metaParts = append(metaParts, bk.GetState())
				}
				desc := toolsCleanSandboxAbout(bk.GetAbout())
				var leftNotes []element.Node
				if !bk.GetReady() {
					if note := conciseBackendHint(bk); note != "" {
						noteColor := t.FGDisabled
						if bk.GetSelected() {
							noteColor = t.Danger
						}
						leftNotes = append(leftNotes, component.Text(note, style.Style{FG: noteColor, TextWrap: style.WrapWord}))
					}
				}
				if showPrepare && bk.GetReadies() != "" {
					leftNotes = append(leftNotes, component.Text(bk.GetReadies(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, btitle, strings.Join(metaParts, " · "), desc, leftNotes, 0, right...))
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
		if svcs != nil && svcs.Tools != nil {
			toolHeadActs = append(toolHeadActs, kit.SecondaryBtn("tools-search", "Search tools", style.ToneAuto, func() { setSearchOpen(true) }))
		}
		if len(groups) <= 6 {
			toolHeadActs = append(toolHeadActs, kit.SecondaryBtn("tools-refresh", "Refresh", style.ToneAuto, reload))
		}
		rows = append(rows, kit.SectionHead(t, "Tool groups", "", toolHeadActs...))
		if data.ToolsErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.ToolsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if data.Tools != nil {
			for _, prob := range data.Tools.GetProblems() {
				if strings.TrimSpace(prob) != "" {
					rows = append(rows, kit.StatusRow(t.Warning, t.Warning, prob))
				}
			}
			if srch := data.Tools.GetSearching(); srch != nil {
				var onSearchConfig func()
				if p.OnNavigate != nil {
					onSearchConfig = func() {
						p.OnNavigate(nav.ResolveConfigRoute("tools.tool_search", "tools"))
					}
				}
				if card := toolsSearchCard(t, srch, onSearchConfig); card != nil {
					rows = append(rows, card)
				}
			}
		}
		if data.ToolsLoading && data.Tools == nil {
			rows = append(rows, kit.LoadingRow(t, "Loading tool groups..."))
		} else if len(groups) == 0 && data.ToolsErr == "" {
			rows = append(rows, kit.EmptyState(t, "No tool groups registered", "", nil))
		} else if len(groups) > 0 {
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
							Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(groups), "tool group", "tool groups")),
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
						meta = kit.Plural(int(grp.GetTotal()), "tool", "tools") + " · blocked"
					} else {
						dot = t.Warning
						meta = fmt.Sprintf("%d / %d · %d blocked", onCount-blockedCount, grp.GetTotal(), blockedCount)
					}
				}
				if isExternal {
					meta = grp.GetManagedState()
				}
				desc := strings.TrimSpace(grp.GetNote())
				if isExternal && strings.TrimSpace(grp.GetManagedNote()) != "" {
					desc = strings.TrimSpace(grp.GetManagedNote())
				} else if blockedCount > 0 && on && desc == strings.TrimSpace(grp.GetNote()) {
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

				right = append(right, kit.PlainBtn("tool-inspect-"+gTitle, "Tools", t.Primary, false, func() {
					setInspectGroup(gTitle)
				}))

				var leftNotes []element.Node
				if isExternal {
					if p.OnNavigate != nil {
						lk := grp.GetLink()
						linkLbl := "Configure"
						if lk != nil && lk.GetLabel() != "" {
							linkLbl = lk.GetLabel()
						}
						switch {
						case lk != nil && lk.GetConfigSection() != "":
							secTarget, resID := lk.GetConfigSection(), lk.GetResourceId()
							right = append(right, kit.SecondaryBtn("tool-ext-"+gTitle, linkLbl, style.ToneAuto, func() {
								r := nav.ResolveConfigRoute(secTarget, secTarget)
								r.Argument = resID
								p.OnNavigate(r)
							}))
						case lk != nil && lk.GetSlashCommand() != "":
							cmd, resID := lk.GetSlashCommand(), lk.GetResourceId()
							right = append(right, kit.SecondaryBtn("tool-ext-"+gTitle, linkLbl, style.ToneAuto, func() {
								p.OnNavigate(nav.ResolveOpenView(cmd, resID))
							}))
						case len(grp.GetSectionRefs()) > 0:
							secTarget := grp.GetSectionRefs()[0].GetKey()
							right = append(right, kit.SecondaryBtn("tool-ext-"+gTitle, linkLbl, style.ToneAuto, func() {
								p.OnNavigate(nav.ResolveConfigRoute(secTarget, secTarget))
							}))
						}
						if lk != nil && strings.TrimSpace(lk.GetGuidance()) != "" && lk.GetConfigSection() == "" && lk.GetSlashCommand() == "" {
							leftNotes = append(leftNotes, component.Text(strings.TrimSpace(lk.GetGuidance()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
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
		{ID: "tools-nav-places", Label: "Session access", Value: "places"},
		{ID: "tools-nav-mcp", Label: "MCP servers", Value: "mcp"},
		{ID: "tools-nav-sandbox", Label: "Execution sandbox", Value: "sandbox"},
		{ID: "tools-nav-lsp", Label: "Language servers", Value: "lsp"},
	}
	var wb element.Node
	if p.InlineFlow {
		wb = kit.InlineBody("tools-inline-"+section, rows...)
	} else if p.Embedded {
		wb = kit.KeyedScrollBody("tools-body-"+section, false, rows...)
	} else {
		wb = kit.SidebarWorkbench(t, "tools-split", p.Viewport, "Tools", items, section, func(next string) {
			setFocusMCPEvents(false)
			setSection(next)
		}, nil, kit.KeyedScrollBody("tools-body-"+section, false, rows...))
	}

	var overlays []element.Node
	if addMCP {
		overlays = append(overlays, mcpAddDialog(mcpAddDialogProps{
			Runtime:  p.Runtime,
			Servers:  data.MCP.GetServers(),
			OnClose:  func() { setAddMCP(false) },
			OnNotice: p.OnNotice,
			OnDone:   reload,
		}))
	}
	for _, s := range data.MCP.GetServers() {
		if editMCP != "" && s.GetName() == editMCP {
			overlays = append(overlays, mcpServerDialog(mcpServerDialogProps{
				Runtime:   p.Runtime,
				Server:    s,
				OnClose:   func() { setEditMCP("") },
				OnSignIn:  p.OnSignIn,
				OnNotice:  p.OnNotice,
				OnChanged: reload,
			}))
		}
	}
	if mcpValuesOpen {
		overlays = append(overlays, mcpValuesDialog(mcpValuesDialogProps{
			Runtime:   p.Runtime,
			MCP:       data.MCP,
			OnClose:   func() { setMCPValuesOpen(false) },
			OnNotice:  p.OnNotice,
			OnChanged: reload,
		}))
	}
	if endpointOpen {
		overlays = append(overlays, mcpEndpointDialog(mcpEndpointDialogProps{
			Runtime:    p.Runtime,
			OnClose:    func() { setEndpointOpen(false) },
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}))
	}
	if addLSP {
		overlays = append(overlays, lspAddDialog(lspAddDialogProps{
			Runtime:  p.Runtime,
			OnClose:  func() { setAddLSP(false) },
			OnNotice: p.OnNotice,
			OnDone:   reload,
		}))
	}
	if editLSP != "" && data.LSP != nil {
		for _, s := range data.LSP.GetServers() {
			if s.GetId() == editLSP {
				saved, _ := data.LSPSettings[s.GetId()].(map[string]any)
				overlays = append(overlays, lspEditDialog(lspEditDialogProps{
					Runtime:  p.Runtime,
					Server:   s,
					Saved:    saved,
					OnClose:  func() { setEditLSP("") },
					OnNotice: p.OnNotice,
					OnDone:   reload,
				}))
				break
			}
		}
	}
	if lspInstall != nil {
		tgt := *lspInstall
		overlays = append(overlays, lspInstallDialog(lspInstallDialogProps{
			Runtime:    p.Runtime,
			Target:     tgt,
			OnClose:    func() { setLSPInstall(nil) },
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
			OnDone:     reload,
		}))
	}
	if backendPrep != nil {
		tgt := *backendPrep
		overlays = append(overlays, backendPrepareDialog(backendPrepareDialogProps{
			Runtime:  p.Runtime,
			Target:   tgt,
			OnClose:  func() { setBackendPrep(nil) },
			OnNotice: p.OnNotice,
			OnDone:   reload,
		}))
	}
	if searchOpen {
		overlays = append(overlays, toolSearchDialog(toolSearchDialogProps{
			Runtime: p.Runtime,
			OnClose: func() { setSearchOpen(false) },
		}))
	}
	if inspectGroup != "" && data.Tools != nil {
		for _, g := range data.Tools.GetGroups() {
			if g.GetTitle() == inspectGroup {
				overlays = append(overlays, toolGroupDialog(toolGroupDialogProps{
					Runtime:    p.Runtime,
					Group:      g,
					Tools:      data.Tools.GetTools(),
					OnClose:    func() { setInspectGroup("") },
					OnNavigate: p.OnNavigate,
					OnNotice:   p.OnNotice,
					OnChanged:  reload,
				}))
				break
			}
		}
	}
	for _, pl := range data.Tools.GetPlaces() {
		if editPlace != "" && pl.GetName() == editPlace {
			overlays = append(overlays, toolPlaceDialog(toolPlaceDialogProps{
				Runtime:   p.Runtime,
				Place:     pl,
				Sets:      data.Tools.GetSets(),
				OnClose:   func() { setEditPlace("") },
				OnNotice:  p.OnNotice,
				OnChanged: reload,
			}))
		}
	}
	if reloadMCPConfirm != nil {
		rc := reloadMCPConfirm
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mcp-reload-confirm",
			Title:    "Reconnect MCP servers?",
			MaxWidth: 58,
			OnClose:  func() { setReloadMCPConfirm(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("mcp-reload-confirm-cancel", "Cancel", style.ToneAuto, func() { setReloadMCPConfirm(nil) }),
				kit.SecondaryBtn("mcp-reload-confirm-always", "Always reload", style.ToneAuto, func() {
					setReloadMCPConfirm(nil)
					runMCPReload(false, true, rc.Rev)
				}),
				kit.PrimaryBtn("mcp-reload-confirm-confirm", "Reload", style.Primary, func() {
					setReloadMCPConfirm(nil)
					runMCPReload(false, false, rc.Rev)
				}),
			},
		}, component.Text(rc.Message, style.Style{FG: t.FG, TextWrap: style.WrapWord})))
	}
	if signOutMCP != "" {
		sname := signOutMCP
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mcp-signout-confirm",
			Title:        "Sign out of " + sname + "?",
			Message:      "Removes the saved OAuth sign-in for this MCP server.",
			ConfirmLabel: "Sign out",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setSignOutMCP("") },
			OnConfirm: func() {
				setSignOutMCP("")
				if svcs == nil || svcs.SignIn == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.SignIn.SignOut(bg, &signinv1.SignOutRequest{
						Subject: &signinv1.Subject{Kind: icebath.SignInMCP, Name: sname},
					})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						msg := strings.TrimSpace(resp.GetSaid())
						if msg == "" {
							msg = "Signed out of " + sname
						}
						p.OnNotice(msg)
					}
					reload()
				}()
			},
		}))
	}
	if trustLSPConfirm {
		var folders []string
		if data.LSP != nil {
			folders = data.LSP.GetSkipped()
		}
		detail := "No untrusted folders are currently queued."
		if len(folders) > 0 {
			detail = "Folders to trust:\n• " + strings.Join(folders, "\n• ")
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "lsp-trust-confirm",
			Title:        "Trust workspace folders?",
			Message:      "A language server can run tools shipped inside a project folder with your user permissions.",
			Detail:       detail,
			ConfirmLabel: "Trust folders",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setTrustLSPConfirm(false) },
			OnConfirm: func() {
				setTrustLSPConfirm(false)
				if svcs == nil || svcs.LSP == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.LSP.Trust(bg, &lspv1.TrustRequest{})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						if len(resp.GetFolders()) > 0 {
							p.OnNotice("Trusted " + strings.Join(resp.GetFolders(), ", "))
						} else {
							p.OnNotice("Trusted workspace for language servers")
						}
					}
					reload()
				}()
			},
		}))
	}
	if endMCPEvent != nil {
		req := endMCPEvent
		title, msg, lbl := "Remove subscription to "+req.GetEvent()+"?", "Stops events from "+req.GetServer()+" and deletes the subscription.", "Remove"
		if req.GetAction() == "forget" {
			title, msg, lbl = "Revoke approval for "+req.GetEvent()+"?", "The agent must ask before subscribing to this "+req.GetServer()+" event again.", "Revoke"
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mcp-event-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: lbl,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setEndMCPEvent(nil) },
			OnConfirm: func() {
				setEndMCPEvent(nil)
				runMCPEvent(req)
			},
		}))
	}
	if removeLSP != nil {
		sid := removeLSP.GetId()
		title, msg, lbl, done := "Remove language server "+sid+"?", "Removes the language server from this profile.", "Remove", "Removed language server "+sid
		if !removeLSP.GetAdded() {
			title, msg, lbl, done = "Reset language server "+sid+"?", "Clears your settings for this server and restores its defaults.", "Reset", "Reset language server "+sid
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "lsp-remove-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: lbl,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemoveLSP(nil) },
			OnConfirm: func() {
				setRemoveLSP(nil)
				if svcs == nil || svcs.LSP == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.LSP.Remove(bg, &lspv1.RemoveRequest{Server: sid}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice(done)
					}
					reload()
				}()
			},
		}))
	}
	if removeMCP != nil {
		srv := removeMCP
		sname := srv.GetName()
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mcp-remove-confirm",
			Title:    "Remove MCP server " + sname + "?",
			MaxWidth: 58,
			OnClose:  func() { setRemoveMCP(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("mcp-remove-confirm-cancel", "Cancel", style.ToneAuto, func() { setRemoveMCP(nil) }),
				kit.PrimaryBtn("mcp-remove-confirm-confirm", "Remove", style.Danger, func() {
					purge := removeMCPPurge
					setRemoveMCP(nil)
					setRemoveMCPPurge(false)
					if svcs == nil || svcs.MCP == nil {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						if _, err := svcs.MCP.Remove(bg, &mcpv1.RemoveRequest{Name: sname, Purge: purge}); err != nil {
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
				}),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1},
			component.Text("Disconnects and removes the MCP server configuration from this profile.", style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.SettingRow(t, "Also delete cloned source files", "", "Removes the folder cloned by a catalog source install.", component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "mcp-remove-purge"},
					Value: state.Bind(removeMCPPurge, setRemoveMCPPurge),
				},
			}), false),
		)))
	}

	if p.InlineFlow {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, append([]element.Node{wb}, overlays...)...)
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{wb}, overlays...)...)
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
	s = strings.ReplaceAll(s, "with the modal program", "with the Modal CLI")
	s = strings.TrimRight(s, " ,;.")
	return s
}

func toolsFormatInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	raw := fmt.Sprintf("%d", n)
	if len(raw) <= 3 {
		if neg {
			return "-" + raw
		}
		return raw
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(raw) % 3
	if rem > 0 {
		b.WriteString(raw[:rem])
		if rem < len(raw) {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(raw); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(raw[i : i+3])
	}
	return b.String()
}

type toolsSearchInfo struct {
	DotColor    style.Color
	StatusLabel string
	StatusColor style.Color
	Desc        string
	ShowBar     bool
	BarValue    float64
	BarMax      float64
	BarTone     style.Tone
	Telemetry   string
}

func toolsSearchDisplay(t style.Theme, srch *toolsv1.Searching) toolsSearchInfo {
	when := strings.ToLower(strings.TrimSpace(srch.GetWhen()))
	on := srch.GetOn()
	tokens := srch.GetTokens()
	thresh := srch.GetThreshold()
	found := srch.GetFound()

	toks := toolsFormatInt(int64(tokens))
	threshStr := toolsFormatInt(int64(thresh))
	var toolsPart string
	if found > 0 {
		toolsPart = kit.Plural(int(found), "deferrable tool", "deferrable tools")
	}
	joinTelemetry := func(parts ...string) string {
		var out []string
		for _, p := range parts {
			if p != "" {
				out = append(out, p)
			}
		}
		return strings.Join(out, " · ")
	}

	info := toolsSearchInfo{
		DotColor:    t.FGDisabled,
		StatusLabel: "Disabled",
		StatusColor: t.FGDisabled,
		Desc:        "All enabled tool schemas are loaded upfront in every prompt.",
		BarTone:     style.Primary,
	}

	switch when {
	case "auto":
		if on {
			info.DotColor = t.Success
			info.StatusLabel = "Active (Auto)"
			info.StatusColor = t.Success
			info.Desc = "Tool schemas load on demand when the agent searches for them."
			info.BarTone = style.Success
		} else {
			info.DotColor = t.Primary
			info.StatusLabel = "Standby (Auto)"
			info.StatusColor = t.FGSecondary
			info.Desc = "Defers loading tool schemas until needed once they exceed the token limit."
			info.BarTone = style.Primary
		}
		if thresh > 0 {
			info.ShowBar = true
			info.BarValue = float64(tokens)
			info.BarMax = float64(thresh)
			info.Telemetry = joinTelemetry(fmt.Sprintf("%s / %s tok", toks, threshStr), toolsPart)
		} else if tokens > 0 {
			info.Telemetry = joinTelemetry(toks+" tok", toolsPart)
		} else if toolsPart != "" {
			info.Telemetry = toolsPart
		}
	case "on", "always":
		info.DotColor = t.Success
		info.StatusLabel = "Always on"
		info.StatusColor = t.Success
		info.Desc = "Tool schemas load on demand when the agent searches for them."
		info.BarTone = style.Success
		if tokens > 0 {
			info.Telemetry = joinTelemetry(toks+" tok", toolsPart)
		} else if toolsPart != "" {
			info.Telemetry = toolsPart
		}
	case "off", "never":
		if tokens > 0 {
			info.Telemetry = joinTelemetry(toks+" tok", toolsPart)
		} else if toolsPart != "" {
			info.Telemetry = toolsPart
		}
	default:
		if on {
			info.DotColor = t.Success
			info.StatusLabel = "Active"
			info.StatusColor = t.Success
			info.Desc = "Tool schemas load on demand when the agent searches for them."
			info.BarTone = style.Success
		} else if about := strings.TrimSpace(srch.GetAbout()); about != "" {
			about = strings.TrimPrefix(about, "Off: ")
			about = strings.TrimPrefix(about, "On: ")
			info.Desc = about
		}
		if thresh > 0 {
			info.ShowBar = true
			info.BarValue = float64(tokens)
			info.BarMax = float64(thresh)
			info.Telemetry = joinTelemetry(fmt.Sprintf("%s / %s tok", toks, threshStr), toolsPart)
		} else if tokens > 0 {
			info.Telemetry = joinTelemetry(toks+" tok", toolsPart)
		} else if toolsPart != "" {
			info.Telemetry = toolsPart
		}
	}
	return info
}

func toolsSearchCard(t style.Theme, srch *toolsv1.Searching, onConfigure func()) element.Node {
	if srch == nil {
		return nil
	}
	info := toolsSearchDisplay(t, srch)
	left := component.Row(component.Props{
		FlexGrow:   1,
		FlexBasis:  style.Zero,
		MinWidth:   style.Zero,
		Gap:        0,
		AlignItems: style.Center,
	},
		component.Text("● ", style.Style{FG: info.DotColor, Width: style.Cells(2), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text("On-demand tool search", style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
	)

	rightNodes := []element.Node{
		component.Text(info.StatusLabel, style.Style{FG: info.StatusColor, TextWrap: style.WrapNone, FlexShrink: style.Off}),
	}
	if onConfigure != nil {
		rightNodes = append(rightNodes,
			component.Text("·", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			kit.PlainBtn("tools-search-settings", "Configure", t.Primary, true, onConfigure),
		)
	}
	header := component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            2,
		FlexShrink:     style.Off,
	},
		left,
		component.Row(component.Props{AlignItems: style.Center, Gap: 1, FlexShrink: style.Off}, rightNodes...),
	)

	body := []element.Node{
		header,
		component.Text(info.Desc, style.Style{
			FG:       t.FGSecondary,
			Padding:  style.Edges{Left: 2},
			TextWrap: style.WrapWord,
		}),
	}

	if info.ShowBar || info.Telemetry != "" {
		var meterNodes []element.Node
		if info.ShowBar {
			meterNodes = append(meterNodes, component.Progress(component.ProgressProps{
				Props: component.Props{
					Width:      style.Cells(24),
					Tone:       info.BarTone,
					FlexShrink: style.Off,
				},
				Value: info.BarValue,
				Max:   info.BarMax,
			}))
		}
		if info.Telemetry != "" {
			meterNodes = append(meterNodes, component.Text(info.Telemetry, style.Style{
				FG:        t.FGDisabled,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
				TextWrap:  style.WrapWord,
			}))
		}
		body = append(body, component.Row(component.Props{
			Width:      style.Full,
			AlignItems: style.Center,
			Gap:        2,
			Padding:    style.Edges{Left: 2, Top: 1},
			FlexShrink: style.Off,
		}, meterNodes...))
	}

	return kit.GroupCard(t, "", "", nil, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, body...))
}

func toolsSearchSummary(srch *toolsv1.Searching) (meta, desc string) {
	when := strings.ToLower(strings.TrimSpace(srch.GetWhen()))
	var modeLbl string
	switch when {
	case "auto":
		modeLbl = "Auto"
	case "on", "always":
		modeLbl = "On"
	case "off", "never":
		modeLbl = "Off"
	default:
		if srch.GetOn() {
			modeLbl = "On"
		} else {
			modeLbl = "Off"
		}
	}
	meta = fmt.Sprintf("%s · %s", modeLbl, kit.Plural(int(srch.GetFound()), "tool", "tools"))
	toks := toolsFormatInt(int64(srch.GetTokens()))
	thresh := toolsFormatInt(int64(srch.GetThreshold()))
	switch {
	case when == "auto" && srch.GetThreshold() > 0:
		stateLbl := "Off"
		if srch.GetOn() {
			stateLbl = "Active"
		}
		desc = fmt.Sprintf("%s — %s / %s token threshold", stateLbl, toks, thresh)
	case when == "on" || when == "always":
		if srch.GetTokens() > 0 {
			desc = fmt.Sprintf("Active — %s tokens indexed", toks)
		} else {
			desc = "Always loads tools on demand"
		}
	case when == "off" || when == "never":
		desc = "All enabled tools are sent directly"
	default:
		about := strings.TrimSpace(srch.GetAbout())
		about = strings.TrimPrefix(about, "Off: ")
		about = strings.TrimPrefix(about, "On: ")
		desc = about
	}
	return meta, desc
}

func toolsCleanWebhookNote(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "webhook_listener") {
		return "Enable the webhook listener in Settings so external services can post events."
	}
	return s
}

func toolsIsAutoInstallBoilerplate(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	return strings.Contains(low, "first time a file needs it") || strings.Contains(low, "icebath installs it")
}

func toolsCleanSandboxAbout(raw string) string {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(strings.TrimSuffix(s, ".")) {
	case "commands run right on this computer":
		return "Runs directly on the host"
	case "a locked-down docker container on this computer":
		return "Runs in a local Docker container"
	case "a cloud sandbox on your modal account":
		return "Runs in Modal containers"
	default:
		return strings.ReplaceAll(s, "with the modal program", "with the Modal CLI")
	}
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
		det := strings.TrimSpace(chk.GetDetail())
		if fix != "" {
			if bk.GetMissing() && lbl != "" {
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
		if det != "" {
			if lbl != "" {
				return lbl + ": " + det
			}
			return det
		}
		if lbl != "" && st != "" {
			return lbl + ": " + st
		}
	}
	return stripEnvInstructions(bk.GetWhy())
}
