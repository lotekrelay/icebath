package engines

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type serverSnapshot struct {
	Rev       uint64
	Busy      *serverv1.BusyResponse
	BusyErr   string
	Saved     *remotev1.GetResponse
	ShellPath *shellpathv1.ReportResponse
	PathErr   string
}

// ServerPanelProps configures the live server cards shown under Settings -> Server.
type ServerPanelProps struct {
	Runtime       *rt.Runtime
	HideWebClient bool
	Compact       bool
	OnNotice      func(string)
}

// ServerPanel renders running work, open clients, the background service, the web client, and host maintenance.
var ServerPanel = component.New(func(c *state.Ctx, p ServerPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(serverSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	dialog, setDialog := state.UseState(c, "")

	update := func(fn func(*serverSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	loadBusy := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Server == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Server.Busy(bg, &serverv1.BusyRequest{})
			update(func(s *serverSnapshot) {
				if err != nil {
					s.BusyErr = rt.DescribeError(err).Message
					return
				}
				s.Busy, s.BusyErr = resp, ""
			})
		}()
	}

	loadPath := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.ShellPath == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.ShellPath.Report(bg, &shellpathv1.ReportRequest{})
			update(func(s *serverSnapshot) {
				if err != nil {
					s.PathErr = rt.DescribeError(err).Message
					return
				}
				s.ShellPath, s.PathErr = resp, ""
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		update(func(s *serverSnapshot) { *s = serverSnapshot{Rev: s.Rev} })
		loadBusy()
		loadPath()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		f := cli.FollowSavedServer(p.Runtime.Ctx(), &remotev1.GetRequest{}, func(resp *remotev1.GetResponse) {
			update(func(s *serverSnapshot) { s.Saved = resp })
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))
	state.UseInterval(c, 5*time.Second, loadBusy)

	workDot, workMeta, workDesc := t.FGDisabled, "", ""
	if b := snap.Busy; b != nil {
		var parts []string
		if n := b.GetWorkingSessions(); n > 0 {
			parts = append(parts, fmt.Sprintf("%d working", n))
		}
		if n := b.GetWaitingSessions(); n > 0 {
			parts = append(parts, fmt.Sprintf("%d waiting", n))
		}
		if n := b.GetRunningSubagents(); n > 0 {
			parts = append(parts, kit.Plural(int(n), "subagent", "subagents"))
		}
		workDot, workMeta, workDesc = t.Success, "Idle", "No sessions or subagents running."
		if len(parts) > 0 || b.GetProfileBusy() != "" {
			workDot, workMeta = t.Warning, strings.Join(parts, " · ")
			workDesc = b.GetSummary()
			if workDesc == "" {
				workDesc = b.GetProfileBusy()
			}
		}
	}
	if snap.BusyErr != "" {
		workDot, workMeta, workDesc = t.Danger, "", snap.BusyErr
	}

	savedMeta := "None"
	savedDesc := "Default server address for clients on the server host."
	if snap.Saved != nil {
		if s := snap.Saved.GetShown(); s != "" {
			savedMeta = s
		}
		if snap.Saved.GetProblem() != "" {
			savedDesc = snap.Saved.GetProblem()
		}
	}

	pathMeta, pathDesc := "", "How shells find the icebath program."
	pathDot := t.FGDisabled
	if snap.PathErr != "" {
		pathDot, pathDesc = t.Danger, snap.PathErr
	} else if snap.ShellPath != nil {
		issues := 0
		pathDot = t.Success
		for _, it := range snap.ShellPath.GetItems() {
			switch it.GetState() {
			case "bad":
				issues++
				pathDot = t.Danger
			case "warn":
				issues++
				if pathDot != t.Danger {
					pathDot = t.Warning
				}
			}
		}
		if issues == 0 {
			pathMeta = "OK"
		} else {
			pathMeta = kit.Plural(issues, "issue", "issues")
		}
	}

	if svcs := p.Runtime.Services(); svcs == nil || svcs.Server == nil {
		return kit.GroupCard(t, "Server", "", nil,
			kit.StatusRow(t.FGDisabled, t.FGSecondary, "Server not connected — start or connect to a server to manage remote access."),
		)
	}

	nodes := []element.Node{
		kit.GroupCard(t, "Server status", "", nil,
			kit.DotListRow(t, workDot, "Running work", workMeta, workDesc),
			kit.ListRow(t, "Open clients", "", "Clients that have a session open.",
				kit.SecondaryBtn("server-clients-btn", "View", style.ToneAuto, func() { setDialog("clients") }),
			),
			kit.ListRow(t, "Saved server", savedMeta, savedDesc,
				kit.SecondaryBtn("server-saved-btn", "Edit", style.ToneAuto, func() { setDialog("saved") }),
			),
		),
	}
	if !p.Compact {
		nodes = append(nodes, ServicePanel(ServicePanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}))
	}
	if !p.HideWebClient {
		nodes = append(nodes, WebClientPanel(WebClientPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}))
	}
	if !p.Compact {
		nodes = append(nodes,
			kit.GroupCard(t, "Host installation", "", nil,
				kit.DotListRow(t, pathDot, "Shell PATH", pathMeta, pathDesc,
					kit.SecondaryBtn("server-path-btn", "View", style.ToneAuto, func() { setDialog("path") }),
				),
				kit.ListRow(t, "Uninstall", "", "Remove icebath, profile data, or both.",
					kit.SecondaryBtn("server-uninstall-btn", "Uninstall", style.Danger, func() { setDialog("uninstall") }),
				),
			),
		)
	}

	closeDialog := func() { setDialog("") }
	switch dialog {
	case "clients":
		nodes = append(nodes, ClientsDialog(ClientsDialogProps{Runtime: p.Runtime, OnClose: closeDialog}))
	case "saved":
		nodes = append(nodes, SavedServerDialog(SavedServerDialogProps{Runtime: p.Runtime, OnClose: closeDialog, OnNotice: p.OnNotice}))
	case "path":
		nodes = append(nodes, ShellPathDialog(ShellPathDialogProps{
			Runtime: p.Runtime,
			Report:  snap.ShellPath,
			Err:     snap.PathErr,
			OnClose: closeDialog,
			Reload:  loadPath,
		}))
	case "uninstall":
		nodes = append(nodes, UninstallDialog(UninstallDialogProps{Runtime: p.Runtime, OnClose: closeDialog}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// HostMaintenancePanelProps configures the background daemon, Shell PATH, and Uninstall panel embedded in System -> Settings.
type HostMaintenancePanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// HostMaintenancePanel renders the background daemon installer, Shell PATH check, and Uninstall workflow
// without duplicating web client or remote server status shown in Connect -> Browser & sharing.
var HostMaintenancePanel = component.New(func(c *state.Ctx, p HostMaintenancePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(serverSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	dialog, setDialog := state.UseState(c, "")

	update := func(fn func(*serverSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	loadPath := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.ShellPath == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.ShellPath.Report(bg, &shellpathv1.ReportRequest{})
			update(func(s *serverSnapshot) {
				if err != nil {
					s.PathErr = rt.DescribeError(err).Message
					return
				}
				s.ShellPath, s.PathErr = resp, ""
			})
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		update(func(s *serverSnapshot) { *s = serverSnapshot{Rev: s.Rev} })
		loadPath()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))

	if svcs := p.Runtime.Services(); svcs == nil || svcs.Server == nil {
		return nil
	}

	pathMeta, pathDesc := "", "How shells find the icebath program."
	pathDot := t.FGDisabled
	if snap.PathErr != "" {
		pathDot, pathDesc = t.Danger, snap.PathErr
	} else if snap.ShellPath != nil {
		issues := 0
		pathDot = t.Success
		for _, it := range snap.ShellPath.GetItems() {
			switch it.GetState() {
			case "bad":
				issues++
				pathDot = t.Danger
			case "warn":
				issues++
				if pathDot != t.Danger {
					pathDot = t.Warning
				}
			}
		}
		if issues == 0 {
			pathMeta = "OK"
		} else {
			pathMeta = kit.Plural(issues, "issue", "issues")
		}
	}

	nodes := []element.Node{
		ServicePanel(ServicePanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
		kit.GroupCard(t, "Host installation", "", nil,
			kit.DotListRow(t, pathDot, "Shell PATH", pathMeta, pathDesc,
				kit.SecondaryBtn("server-path-btn", "View", style.ToneAuto, func() { setDialog("path") }),
			),
			kit.ListRow(t, "Uninstall", "", "Remove icebath, profile data, or both.",
				kit.SecondaryBtn("server-uninstall-btn", "Uninstall", style.Danger, func() { setDialog("uninstall") }),
			),
		),
	}
	closeDialog := func() { setDialog("") }
	switch dialog {
	case "path":
		nodes = append(nodes, ShellPathDialog(ShellPathDialogProps{
			Runtime: p.Runtime,
			Report:  snap.ShellPath,
			Err:     snap.PathErr,
			OnClose: closeDialog,
			Reload:  loadPath,
		}))
	case "uninstall":
		nodes = append(nodes, UninstallDialog(UninstallDialogProps{Runtime: p.Runtime, OnClose: closeDialog}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// RemoteAccessPanelProps configures remote server connection, device bridge, invite link sharing, and pause controls.
type RemoteAccessPanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// RemoteAccessPanel renders remote server connection, device bridge mode, invite link sharing, and pause controls
// on Connect -> Browser & sharing.
var RemoteAccessPanel = component.New(func(c *state.Ctx, p RemoteAccessPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shell := state.Use(c, p.Runtime.ShellStore)
	remoteAddr, setRemoteAddr := state.UseState(c, shell.SavedServer)
	remotePass, setRemotePass := state.UseState(c, "")
	remotePassReveal, setRemotePassReveal := state.UseState(c, false)
	shareLink, setShareLink := state.UseState(c, "")
	shareAddr, setShareAddr := state.UseState(c, "")
	sharePass, setSharePass := state.UseState(c, "")
	shareReveal, setShareReveal := state.UseState(c, false)
	pauseConfirm, setPauseConfirm := state.UseState(c, false)

	svcs := p.Runtime.Services()
	devMode := strings.ToLower(strings.TrimSpace(shell.DeviceMode))
	if devMode == "" {
		devMode = "ask"
	}
	devOpts := []kit.SegmentOption{
		{ID: "device-mode-off", Label: "Off", Value: "off"},
		{ID: "device-mode-ask", Label: "Ask", Value: "ask"},
		{ID: "device-mode-always", Label: "Always", Value: "always"},
	}

	pauseLabel := "Pause all"
	pauseTone := style.Danger
	if shell.Paused {
		pauseLabel = "Resume all"
		pauseTone = style.Success
	}

	connectServer := func(addr, pass string) {
		addr = strings.TrimSpace(addr)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			redacted, err := p.Runtime.SaveRemoteServer(bg, addr, pass)
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setRemotePass("")
			if p.OnNotice != nil {
				if addr == "" {
					p.OnNotice("Switched to local server")
				} else {
					p.OnNotice("Connecting to " + cmp.Or(redacted, addr))
				}
			}
		}()
	}

	passMask := '•'
	passRevealLbl := "Show"
	if remotePassReveal {
		passMask = 0
		passRevealLbl = "Hide"
	}
	trimmedAddr := strings.TrimSpace(remoteAddr)
	hasSavedRemote := strings.TrimSpace(shell.SavedServer) != ""
	canConnect := trimmedAddr != ""
	connectTip := "Connect to this remote server"
	if !canConnect {
		connectTip = "Enter a remote server address or invite link first"
	}

	inputRow := component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.End, FlexWrap: style.On},
		component.Col(component.Props{FlexGrow: 2, FlexBasis: style.Zero, MinWidth: style.Cells(28), Gap: 0},
			component.Text("Remote server URL", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "server-addr-input", Width: style.Full},
						Value: state.Bind(remoteAddr, setRemoteAddr),
					},
					Placeholder: "https://host:7433 or invite link",
					OnSubmit: func(v string) {
						if strings.TrimSpace(v) != "" {
							connectServer(v, remotePass)
						}
					},
				},
			}),
		),
		component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), Gap: 0},
			component.Text("Remote password", style.Style{FG: t.FGSecondary}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "server-pass-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(14)},
							Value: state.Bind(remotePass, setRemotePass),
						},
						Placeholder: "Optional password",
						OnSubmit: func(v string) {
							if strings.TrimSpace(remoteAddr) != "" {
								connectServer(remoteAddr, v)
							}
						},
					},
					Mask: passMask,
				}),
				kit.MarkTall(component.Button(component.ButtonProps{
					Props: component.Props{
						ID:         "server-pass-reveal",
						Label:      passRevealLbl,
						Material:   style.Tint,
						Tone:       style.ToneAuto,
						Disabled:   remotePass == "",
						FlexShrink: style.Off,
						OnClick: func(*event.MouseEvent) {
							if remotePass != "" {
								setRemotePassReveal(!remotePassReveal)
							}
						},
					},
				})),
			),
		),
	)

	var remoteActions []element.Node
	if (shell.Local || shell.ServerAddress == "") && (trimmedAddr != "" || hasSavedRemote) {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-test-btn", "Test", style.ToneAuto, func() {
			testServer(p.Runtime, p.OnNotice, remoteAddr, remotePass)
		}))
	}
	if !shell.Local {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-local-btn", "Use local", style.ToneAuto, func() {
			setRemoteAddr("")
			connectServer("", "")
		}))
	} else if hasSavedRemote {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-local-btn", "Clear saved remote", style.ToneAuto, func() {
			setRemoteAddr("")
			connectServer("", "")
		}))
	}
	if shell.ReachFell != "" && shell.ReachAnswers {
		remoteActions = append(remoteActions, kit.SecondaryBtn("server-reconnect-btn", "Reconnect", style.Primary, func() {
			cli := p.Runtime.Client()
			if cli == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
				defer cancel()
				if err := cli.Move(bg, nil); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
			}()
		}))
	}
	remoteActions = append(remoteActions, kit.MarkTall(component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         "server-connect-btn",
			Label:      "Connect",
			Tooltip:    connectTip,
			Material:   style.Tint,
			Tone:       style.Primary,
			Disabled:   !canConnect,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if canConnect {
					connectServer(remoteAddr, remotePass)
				}
			},
		},
	})))

	connNote := "Using this computer's local server. Enter a URL above to connect elsewhere."
	if !shell.Local && shell.ServerName != "" {
		connNote = "Connected to remote server " + shell.ServerName + "."
	} else if shell.ReachFell != "" {
		connNote = "Using local fallback while " + shell.ReachFell + " is unreachable."
	}
	hostRow := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		inputRow,
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexWrap: style.On},
			component.Text(connNote, style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, remoteActions...),
		),
	)

	devDesc := "Prompt before a remote server uses this computer's mic, clipboard, or browser."
	switch devMode {
	case "off":
		devDesc = "Block remote servers from using this computer's mic, clipboard, or browser."
	case "always":
		devDesc = "Allow remote servers to use this computer's mic, clipboard, or browser without asking."
	}
	if shell.Local {
		devDesc += " Applies only to remote servers."
	}
	devRow := kit.SettingRow(
		t,
		"Device bridge",
		"",
		devDesc,
		kit.SegmentedBar("device-mode", devOpts, devMode, func(next string) {
			if err := p.Runtime.SetDeviceMode(next); err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if p.OnNotice != nil && len(next) > 0 {
				p.OnNotice("Device bridge mode: " + strings.ToUpper(next[:1]) + next[1:])
			}
		}),
		false,
	)

	var nodes []element.Node
	nodes = append(nodes, kit.GroupCard(t, "Connect to a remote server", "Point this client at an icebath server on another computer", nil, hostRow, devRow))

	if svcs != nil && svcs.Server != nil {
		shareBtn := kit.SecondaryBtn("server-share-btn", "Share link", style.ToneAuto, func() {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				res, err := svcs.Server.Link(bg, &serverv1.LinkRequest{})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if res.GetProblem() != "" {
					if p.OnNotice != nil {
						p.OnNotice(res.GetProblem())
					}
					return
				}
				link := cmp.Or(res.GetUrl(), res.GetAddress())
				if link != "" || res.GetAddress() != "" {
					setShareLink(link)
					setShareAddr(res.GetAddress())
					setSharePass(res.GetPassword())
					setShareReveal(false)
				}
			}()
		})
		var shareRow element.Node = kit.SettingRow(
			t,
			"Share link",
			"",
			"Generate a connection link so another client can connect to this server.",
			shareBtn,
			false,
		)
		if shareLink != "" {
			shownLink := setMaskInviteLink(shareLink)
			revealLbl := "Show"
			if shareReveal {
				shownLink = shareLink
				revealLbl = "Hide"
			}
			var detailLines []element.Node
			detailLines = append(detailLines, component.Text("Invite link: "+shownLink, style.Style{FG: t.Primary, TextWrap: style.WrapWord}))
			if shareAddr != "" && shareAddr != shareLink {
				detailLines = append(detailLines, component.Text("Address: "+shareAddr, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			if sharePass != "" {
				passDisp := "••••••••"
				if shareReveal {
					passDisp = sharePass
				}
				detailLines = append(detailLines, component.Text("Password: "+passDisp, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			shareRow = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				shareRow,
				kit.TintBar(t, style.Primary, 2,
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, detailLines...),
					component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
						kit.SecondaryBtn("share-copy", "Copy", style.Primary, func() {
							if curApp != nil && curApp.Clipboard().Write(shareLink) == nil {
								if p.OnNotice != nil {
									p.OnNotice("Copied invite link")
								}
							} else if p.OnNotice != nil {
								p.OnNotice("Clipboard unavailable")
							}
						}),
						kit.SecondaryBtn("share-toggle", revealLbl, style.ToneAuto, func() { setShareReveal(!shareReveal) }),
						kit.SecondaryBtn("share-dismiss", "Dismiss", style.ToneAuto, func() {
							setShareLink("")
							setShareAddr("")
							setSharePass("")
							setShareReveal(false)
						}),
					),
				),
			)
		}

		pauseDesc := "Temporarily pause all background server jobs and agent turns."
		if shell.Paused {
			pauseDesc = "All background server activity is paused."
		}
		pauseRow := kit.SettingRow(
			t,
			"Pause activity",
			"",
			pauseDesc,
			kit.SecondaryBtn("server-pause-btn", pauseLabel, pauseTone, func() {
				if svcs.Pause == nil {
					return
				}
				if !shell.Paused {
					setPauseConfirm(true)
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Pause.Unpause(bg, &pausev1.UnpauseRequest{Everything: true}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Resumed server activity")
					}
				}()
			}),
			false,
		)
		nodes = append(nodes, kit.GroupCard(t, "Server controls", "", nil, shareRow, pauseRow))
	}

	if pauseConfirm {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "server-pause-confirm",
			Title:        "Pause all server activity?",
			Message:      "This pauses all background jobs and active agent turns until resumed.",
			ConfirmLabel: "Pause all",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setPauseConfirm(false) },
			OnConfirm: func() {
				setPauseConfirm(false)
				if svcs == nil || svcs.Pause == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Pause.Pause(bg, &pausev1.PauseRequest{Everything: true}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Paused all server activity")
					}
				}()
			},
		}))
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// testServer checks that a server answers and accepts the password, without saving it.
func testServer(r *rt.Runtime, notice func(string), addr, pass string) {
	svcs := r.Services()
	if svcs == nil || svcs.Remote == nil || notice == nil {
		return
	}
	notice("Testing connection...")
	go func() {
		bg, cancel := context.WithTimeout(r.Ctx(), 20*time.Second)
		defer cancel()
		resp, err := svcs.Remote.Check(bg, &remotev1.CheckRequest{Address: strings.TrimSpace(addr), Password: pass})
		if err != nil {
			notice(rt.DescribeError(err).Message)
			return
		}
		notice(describeServerCheck(resp))
	}()
}

func describeServerCheck(resp *remotev1.CheckResponse) string {
	switch {
	case resp.GetAnswers():
		return "Connected to " + resp.GetAddress()
	case resp.GetProblem() != "":
		return resp.GetProblem()
	case resp.GetRejected():
		return "Password rejected by " + resp.GetAddress()
	}
	return "No response from " + resp.GetAddress()
}

type clientsSnapshot struct {
	Rev      uint64
	Loaded   bool
	Err      string
	Sessions []sessionClients
}

type sessionClients struct {
	ID      string
	Title   string
	Clients []*serverv1.Viewer
}

// ClientsDialogProps configures the open clients dialog.
type ClientsDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// ClientsDialog lists the clients that have each recent session open.
var ClientsDialog = component.New(func(c *state.Ctx, p ClientsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(clientsSnapshot{}))
	snap := state.Use(c, storeRef.Current)

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Server == nil {
			storeRef.Current.Set(clientsSnapshot{Rev: storeRef.Current.Get().Rev + 1, Loaded: true})
			return
		}
		sessions := shell.Sessions
		if len(sessions) > 50 {
			sessions = sessions[:50]
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			results := make([]*sessionClients, len(sessions))
			var errMu sync.Mutex
			firstErr := ""
			sem := make(chan struct{}, 8)
			var wg sync.WaitGroup
			for i, sess := range sessions {
				idx, s := i, sess
				wg.Go(func() {
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-bg.Done():
						return
					}
					resp, err := svcs.Server.Viewers(bg, &serverv1.ViewersRequest{Profile: s.GetProfile(), SessionId: s.GetId()})
					if err != nil {
						errMu.Lock()
						if firstErr == "" {
							firstErr = rt.DescribeError(err).Message
						}
						errMu.Unlock()
						return
					}
					if len(resp.GetViewers()) == 0 {
						return
					}
					title := s.GetTitle()
					if title == "" {
						title = "Untitled session"
					}
					results[idx] = &sessionClients{ID: s.GetId(), Title: title, Clients: resp.GetViewers()}
				})
			}
			wg.Wait()
			next := clientsSnapshot{Loaded: true, Err: firstErr}
			for _, r := range results {
				if r != nil {
					next.Sessions = append(next.Sessions, *r)
				}
			}
			next.Rev = storeRef.Current.Get().Rev + 1
			storeRef.Current.Set(next)
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, len(shell.Sessions)))

	var body []element.Node
	if snap.Err != "" {
		body = append(body, kit.StatusRow(t.Danger, t.Danger, snap.Err))
	}
	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading clients..."))
	case len(snap.Sessions) == 0 && snap.Err == "":
		body = append(body, component.Text("No recent session is open in a client.", style.Style{FG: t.FGSecondary}))
	}
	for i, s := range snap.Sessions {
		if i > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		rows := []element.Node{component.Text(s.Title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate})}
		for _, v := range s.Clients {
			rows = append(rows, kit.StatusRow(t.Success, t.FG, describeViewer(v)))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, rows...))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "server-clients-dialog",
		Title:    "Open clients",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("server-clients-refresh", "Refresh", style.ToneAuto, reload),
			kit.SecondaryBtn("server-clients-close", "Close", style.ToneAuto, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func describeViewer(v *serverv1.Viewer) string {
	kind := v.GetKind()
	switch kind {
	case icebath.KindTUI:
		kind = "terminal"
	case icebath.KindWebapp:
		kind = "browser"
	case icebath.KindCLI:
		kind = "command line"
	}
	name := v.GetName()
	if name == "" {
		name = "Unnamed client"
	}
	parts := []string{name}
	if kind != "" {
		parts = append(parts, kind)
	}
	if v.IdleSeconds != nil {
		idle := kit.FormatDurationShort(time.Duration(v.GetIdleSeconds() * float64(time.Second)).Round(time.Second))
		if idle == "" || idle == "0s" {
			parts = append(parts, "active now")
		} else {
			parts = append(parts, "active "+idle+" ago")
		}
	}
	if v.CanAlert != nil && !v.GetCanAlert() {
		parts = append(parts, "no notifications")
	}
	return strings.Join(parts, " · ")
}

// setMaskInviteLink hides the password/secret portion of a server invite link for display.
func setMaskInviteLink(link string) string {
	if link == "" {
		return ""
	}
	masked := link
	changed := false
	if idx := strings.Index(masked, "#"); idx >= 0 {
		masked = masked[:idx+1] + "••••••••"
		changed = true
	}
	if q := strings.Index(masked, "?"); q >= 0 {
		masked = masked[:q+1] + "••••••••"
		changed = true
	}
	if at := strings.Index(masked, "@"); at >= 0 {
		if scheme := strings.Index(masked, "://"); scheme >= 0 && scheme+3 < at {
			masked = masked[:scheme+3] + "••••••••" + masked[at:]
			changed = true
		}
	}
	if !changed {
		return "••••••••"
	}
	return masked
}
