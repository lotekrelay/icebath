package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/prompts"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

// Run connects to icebath-server (saved remote -> local daemon -> embedded in-process server)
// and launches the production Matrix Text-Mode-first TUI.
func Run(ctx context.Context) error {
	runtime, err := rt.Connect(ctx, "", "v2.0")
	if err != nil {
		return err
	}
	defer runtime.Close()

	return app.Run(ctx, Root(runtime), &app.Options{
		WindowProps: app.WindowProps{Title: "icebath"},
		Theme:       theme.Dark,
	})
}

// Root returns the mountable root Matrix element for both production app.Run and E2E visual QA tests.
func Root(r *rt.Runtime) element.Node {
	return component.ToastProvider(component.ToastProviderProps{
		Style: style.Style{Margin: style.Edges{Bottom: 1, Right: 2}},
		Side:  style.Bottom | style.Right,
	}, shell(r))
}

type widgetLaunch struct {
	Widget *extensionsv1.Widget
	Arg    string
}

var shell = component.New(func(c *state.Ctx, r *rt.Runtime) element.Node {
	t := state.Use(c, app.Theme)
	seedBind := state.Use(c, app.ThemeSeed)
	vp := state.Use(c, app.Viewport)
	toasts := state.Use(c, component.Toasts)
	toastHist := state.Use(c, toasts.History())
	curApp := state.Use(c, app.Current)

	themeSel, setThemeSel := state.UseState(c, theme.SelectionFromSeed(seedBind.Get()))
	applyTheme := func(themeID string, variant theme.Variant) {
		spec, ok := theme.DefaultRegistry.Get(themeID)
		if !ok {
			spec = theme.DefaultRegistry.Default()
		}
		norm := spec.NormalizeVariant(variant)
		setThemeSel(theme.Selection{ThemeID: spec.ID, Variant: norm})
		seedBind.Update(func(prev style.Seed) style.Seed {
			return spec.SeedFor(norm, prev.Settings)
		})
	}
	themeCtrl := theme.Controller{
		Registry:  theme.DefaultRegistry,
		Selection: themeSel,
		Apply:     applyTheme,
	}

	notifOpen, setNotifOpen := state.UseState(c, false)
	seenNotifs, setSeenNotifs := state.UseState(c, map[string]bool{})
	dismissedNotifs, setDismissedNotifs := state.UseState(c, map[string]bool{})

	shellSnap := state.Use(c, r.ShellStore)
	sessSnap := state.Use(c, r.SessionStore)
	promptSnap := state.Use(c, r.Prompts.Store)
	voiceSnap := state.Use(c, r.Voice.Store)

	notifKey := func(item component.Toast) string {
		return item.ID + "|" + item.Time.Format(time.RFC3339Nano)
	}
	activeHistory := make([]component.Toast, 0, len(toastHist))
	for _, item := range toastHist {
		if !dismissedNotifs[notifKey(item)] {
			activeHistory = append(activeHistory, item)
		}
	}

	markAllSeen := func() {
		next := make(map[string]bool, len(seenNotifs)+len(activeHistory))
		for k, v := range seenNotifs {
			next[k] = v
		}
		for _, item := range activeHistory {
			next[notifKey(item)] = true
		}
		setSeenNotifs(next)
	}
	dismissOneNotif := func(item component.Toast) {
		if item.ID != "" {
			toasts.Dismiss(item.ID)
		}
		k := notifKey(item)
		nextDismissed := make(map[string]bool, len(dismissedNotifs)+1)
		for dk, dv := range dismissedNotifs {
			nextDismissed[dk] = dv
		}
		nextDismissed[k] = true
		setDismissedNotifs(nextDismissed)

		nextSeen := make(map[string]bool, len(seenNotifs)+1)
		for sk, sv := range seenNotifs {
			nextSeen[sk] = sv
		}
		nextSeen[k] = true
		setSeenNotifs(nextSeen)
	}
	clearRecentNotifs := func() {
		toasts.Clear()
		toasts.ClearHistory()
		nextDismissed := make(map[string]bool, len(dismissedNotifs)+len(toastHist))
		for dk, dv := range dismissedNotifs {
			nextDismissed[dk] = dv
		}
		for _, item := range toastHist {
			nextDismissed[notifKey(item)] = true
		}
		setDismissedNotifs(nextDismissed)
	}
	toggleNotifs := func() {
		if !notifOpen {
			markAllSeen()
		}
		setNotifOpen(!notifOpen)
	}

	// Unify pending user prompts (approvals, questions, device asks, etc.) with unread notifications on the bell.
	hasUnread := len(promptSnap.Items) > 0
	if !hasUnread && !notifOpen {
		for _, item := range activeHistory {
			if !seenNotifs[notifKey(item)] {
				hasUnread = true
				break
			}
		}
	}

	route, setRouteRaw := state.UseState(c, nav.Route{View: nav.ViewChat})
	navSeqRef := state.UseRef[uint64](c, 0)
	setRoute := func(next nav.Route) {
		navSeqRef.Current++
		next.NavSeq = navSeqRef.Current
		setRouteRaw(next)
	}
	sessionsOpen, setSessionsOpen := state.UseState(c, false)
	composer, setComposer := state.UseState(c, "")
	phase, setPhase := state.UseState(c, 0)
	paletteOpen, setPaletteOpen := state.UseState(c, false)
	shortcutsOpen, setShortcutsOpen := state.UseState(c, false)
	signInReq, setSignInReq := state.UseState[*engines.SignInRequest](c, nil)
	activeWidget, setActiveWidget := state.UseState[*widgetLaunch](c, nil)
	exportSessionID, setExportSessionID := state.UseState(c, "")
	deleteSession, setDeleteSession := state.UseState[*sessionsv1.Session](c, nil)
	quitMsg, setQuitMsg := state.UseState(c, "")
	stopOpen, setStopOpen := state.UseState(c, false)
	forceQuit := state.UseRef(c, false)
	refreshRev, setRefreshRev := state.UseState(c, 0)
	refreshRef := state.UseRef(c, 0)

	expandedTools, setExpandedTools := state.UseState(c, map[string]bool{})
	savedOutputs, setSavedOutputs := state.UseState(c, map[string]string{})
	savedMu := state.UseRef(c, &sync.Mutex{})
	savedCache := state.UseRef(c, map[string]string{})
	expandedRef := state.UseRef(c, map[string]bool{})
	lastNotice := state.UseRef(c, "")

	pushNotice := func(msg string) {
		msg = strings.TrimSpace(msg)
		if msg == "" {
			return
		}
		toasts.Push(component.Toast{
			Notification: app.Notification{
				Title: msg,
				Tone:  style.ToneAuto,
			},
			Duration: 4 * time.Second,
		})
	}

	// Surface runtime events (server moves, notices) cleanly as toasts.
	state.UseEffect(c, func() state.Cleanup {
		if shellSnap.Notice != "" && shellSnap.Notice != lastNotice.Current {
			lastNotice.Current = shellSnap.Notice
			pushNotice(shellSnap.Notice)
		}
		return nil
	}, state.On(shellSnap.Notice))

	// Animate floating 3D ice cubes on Welcome hero AND inline water/ice wave in composer during activity (zero idle CPU elsewhere).
	inWelcome := route.View == nav.ViewChat && sessSnap.SessionID == "" && sessSnap.Transcript == nil
	inActiveWave := route.View == nav.ViewChat && sessSnap.Busy
	phaseRef := state.UseRef(c, phase)
	var tickDur time.Duration
	if inWelcome || inActiveWave {
		tickDur = 60 * time.Millisecond
	}
	state.UseInterval(c, tickDur, func() {
		phaseRef.Current++
		setPhase(phaseRef.Current)
	})

	openWidgetByKey := func(extName, key, arg string) {
		svcs := r.Services()
		if svcs == nil || svcs.Widgets == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Widgets.List(bg, &extensionsv1.WidgetsRequest{})
			if err != nil {
				pushNotice(rt.DescribeError(err).Message)
				return
			}
			for _, w := range resp.GetWidgets() {
				if (extName == "" || w.GetExtension() == extName) && (w.GetKey() == key || (w.GetSpec() != nil && w.GetSpec().GetId() == key)) {
					setActiveWidget(&widgetLaunch{Widget: w, Arg: arg})
					return
				}
			}
			pushNotice("Widget not found: " + key)
		}()
	}

	// Register server slash UiAction dispatcher (OPEN_VIEW, OPEN_AREA, OPEN_SETTING, CLIENT_ACTION).
	state.UseEffect(c, func() state.Cleanup {
		r.SetActionHandler(func(act *slashv1.UiAction) {
			if act == nil {
				return
			}
			switch act.GetKind() {
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
				dest := nav.ResolveOpenView(act.GetTarget(), act.GetArgument())
				if dest.View == nav.ViewChat && dest.Section == "resume" {
					setRoute(nav.Route{View: nav.ViewChat})
					setSessionsOpen(true)
					return
				}
				if dest.View == nav.ViewChat && dest.Section == "search" {
					setPaletteOpen(true)
					return
				}
				setRoute(dest)
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA:
				setRoute(nav.Route{View: nav.ViewSettings, Section: act.GetTarget(), Target: act.GetTarget()})
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
				setRoute(nav.Route{View: nav.ViewSettings, Section: "config", Target: act.GetTarget()})
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET:
				openWidgetByKey(act.GetExtension(), act.GetTarget(), act.GetArgument())
			case slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION:
				target := strings.ToLower(strings.TrimSpace(act.GetTarget()))
				if target == "open_widget" || act.GetExtension() != "" {
					openWidgetByKey(act.GetExtension(), act.GetTarget(), act.GetArgument())
					return
				}
				if handled, err := icebath.OpenAction(r.Ctx(), act, nil); err != nil {
					pushNotice(rt.DescribeError(err).Message)
				} else if handled {
					pushNotice("Opened link in browser")
				}
			}
		})
		return func() { r.SetActionHandler(nil) }
	}, state.On(r))

	toggleTheme := func() {
		spec, _ := themeCtrl.Active()
		if !spec.HasBoth() {
			return
		}
		if t.Scheme == style.Light {
			applyTheme(spec.ID, theme.VariantDark)
		} else {
			applyTheme(spec.ID, theme.VariantLight)
		}
	}

	requestQuit := func() {
		if forceQuit.Current {
			if curApp != nil {
				curApp.Quit()
			}
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 2*time.Second)
			defer cancel()
			resp, err := r.Parting(bg)
			if err == nil && resp != nil && len(resp.GetSessions()) > 0 {
				var lines []string
				for _, ps := range resp.GetSessions() {
					if ps.GetWords() != "" {
						lines = append(lines, ps.GetWords())
					} else if ps.GetTitle() != "" {
						lines = append(lines, ps.GetTitle()+" ("+ps.GetPhase()+")")
					}
				}
				if len(lines) > 0 {
					setQuitMsg(strings.Join(lines, "\n"))
					return
				}
			}
			forceQuit.Current = true
			if curApp != nil {
				curApp.Quit()
			}
		}()
	}

	app.UseBeforeQuit(c, func() bool {
		if forceQuit.Current {
			return true
		}
		if sessSnap.Busy {
			setQuitMsg("An active response is still running. Quit icebath?")
			return false
		}
		return true
	})

	baseCmds := []component.Command{
		{
			Item:   component.Item{ID: "search", Label: "Jump to view, session, or command", Group: "Navigation"},
			Keys:   []string{"ctrl+k"},
			Global: true,
			Run:    func() { setPaletteOpen(!paletteOpen) },
		},
		{
			Item:   component.Item{ID: "notifications", Label: "Open notifications", Group: "Navigation"},
			Keys:   []string{"alt+n"},
			Global: true,
			Run:    toggleNotifs,
		},
		{
			Item:   component.Item{ID: "back", Label: "Back to chat or close overlay", Group: "Navigation"},
			Keys:   []string{"esc"},
			Global: false,
			Run: func() {
				if stopOpen {
					setStopOpen(false)
					return
				}
				if notifOpen {
					setNotifOpen(false)
					return
				}
				if shortcutsOpen {
					setShortcutsOpen(false)
					return
				}
				if signInReq != nil {
					setSignInReq(nil)
					return
				}
				if activeWidget != nil {
					setActiveWidget(nil)
					return
				}
				if paletteOpen {
					setPaletteOpen(false)
					if route.View != nav.ViewChat {
						setRoute(nav.Route{View: nav.ViewChat})
					}
					return
				}
				if route.View != nav.ViewChat {
					setRoute(nav.Route{View: nav.ViewChat})
					return
				}
				if sessSnap.Busy {
					go func() { _ = r.Stop(r.Ctx()) }()
				}
			},
		},
		{
			Item:   component.Item{ID: "sessions", Label: "Toggle sessions sidebar", Group: "Session"},
			Keys:   []string{"ctrl+b"},
			Global: true,
			Run: func() {
				setRoute(nav.Route{View: nav.ViewChat})
				setSessionsOpen(!sessionsOpen)
			},
		},
		{
			Item:   component.Item{ID: "new-chat", Label: "New chat", Group: "Session"},
			Keys:   []string{"ctrl+n"},
			Global: true,
			Run: func() {
				setRoute(nav.Route{View: nav.ViewChat})
				r.OpenSession("")
			},
		},
		{
			Item:   component.Item{ID: "voice", Label: "Toggle hands-free voice", Group: "Session"},
			Keys:   []string{"ctrl+v"},
			Global: true,
			Run: func() {
				if err := r.Voice.Toggle(r.Ctx(), r.Client(), shellSnap.Profile, sessSnap.SessionID); err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			},
		},
		{
			Item:   component.Item{ID: "emergency-stop", Label: "Emergency stop", Group: "General"},
			Keys:   []string{"alt+."},
			Global: true,
			Run:    func() { setStopOpen(true) },
		},
		{
			Item:   component.Item{ID: "theme", Label: "Toggle dark or light theme", Group: "General"},
			Keys:   []string{"alt+t"},
			Global: true,
			Run:    toggleTheme,
		},
		{
			Item:   component.Item{ID: "shortcuts", Label: "Keyboard shortcuts", Group: "General"},
			Keys:   []string{"?"},
			Global: false,
			Run:    func() { setShortcutsOpen(!shortcutsOpen) },
		},
		{
			Item:   component.Item{ID: "quit", Label: "Quit icebath", Group: "General"},
			Keys:   []string{"ctrl+q"},
			Global: true,
			Run:    requestQuit,
		},
	}
	component.UseCommands(c, baseCmds...)

	sendText := func(txt string) {
		txt = strings.TrimSpace(txt)
		if txt == "" {
			return
		}
		setComposer("")
		setRoute(nav.Route{View: nav.ViewChat})
		go func() {
			if err := r.Send(r.Ctx(), txt); err != nil {
				ref := rt.DescribeError(err)
				pushNotice(ref.Message)
				if ref.NeedsModel {
					setRoute(nav.Route{View: nav.ViewModels, Section: "providers"})
				}
			}
		}()
	}

	svcs := r.Services()
	promptHandlers := prompts.Handlers{
		OnApprove: func(sid, aid string, scope agentv1.ApprovalScope) {
			if svcs == nil || svcs.Agent == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Agent.Approve(bg, &agentv1.ApproveRequest{SessionId: sid, Id: aid, Scope: scope})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnDeny: func(sid, aid, reason string) {
			if svcs == nil || svcs.Agent == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Agent.Deny(bg, &agentv1.DenyRequest{SessionId: sid, Id: aid, Reason: reason})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnDevice: func(id uint64, dec icebath.DeviceDecision) {
			r.Prompts.ResolveDevice(id, dec)
		},
		OnAnswerQ: func(sid, bid, qid string, values []string) {
			if svcs == nil || svcs.Agent == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Agent.Answer(bg, &agentv1.AnswerRequest{
					SessionId:  sid,
					Id:         bid,
					QuestionId: qid,
					Answer:     &agentv1.Answer{Values: values},
				})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnDismissQ: func(sid, bid string) {
			if svcs == nil || svcs.Agent == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.Agent.Dismiss(bg, &agentv1.DismissRequest{SessionId: sid, Id: bid}); err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnAnswerSudo: func(id, password string) {
			if svcs == nil || svcs.Sudo == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Sudo.Answer(bg, &terminalv1.AnswerSudoRequest{Id: id, Password: password})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnAnswerCode: func(id, code string) {
			if svcs == nil || svcs.Browser == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Browser.Code(bg, &browserv1.CodeRequest{Id: id, Code: code})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnAnswerSec: func(id, val string) {
			if svcs == nil || svcs.Skills == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Skills.AnswerSecret(bg, &skillsv1.AnswerSecretRequest{Id: id, Value: val})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnRespondMCP: func(opID, sid string, settle bool) {
			if svcs == nil || svcs.MCP == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.MCP.Respond(bg, &mcpv1.RespondRequest{Id: opID, Session: sid, Settle: settle})
				if err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnPrev: r.Prompts.Prev,
		OnNext: r.Prompts.Next,
	}

	// Active top-level header (razor-minimal, ZERO bottom footer bar, unified bell notifications)
	notifTip := "Notifications"
	if n := len(promptSnap.Items); n == 1 {
		notifTip = "Notifications (1 action required)"
	} else if n > 1 {
		notifTip = fmt.Sprintf("Notifications (%d actions required)", n)
	}
	toggleVoice := func() {
		if err := r.Voice.Toggle(r.Ctx(), r.Client(), shellSnap.Profile, sessSnap.SessionID); err != nil {
			pushNotice(rt.DescribeError(err).Message)
		}
	}
	header := kit.HeaderBar(t, vp, kit.HeaderProps{
		ViewTitle:       route.Title(),
		SessionTitle:    sessSnap.Title,
		ServerName:      shellSnap.ServerName,
		ProfileName:     shellSnap.Profile,
		Paused:          shellSnap.Paused,
		VoiceEnabled:    voiceSnap.Enabled,
		VoiceActive:     voiceSnap.Active,
		VoiceWakeArmed:  voiceSnap.WakeArmed,
		VoiceWakePhrase: voiceSnap.WakePhrase,
		UpdateVersion:   shellSnap.UpdateVersion,
		HasUnread:       hasUnread,
		NotifTooltip:    notifTip,
		OnBackChat:      func() { setRoute(nav.Route{View: nav.ViewChat}) },
		OnToggleSess:    func() { setSessionsOpen(!sessionsOpen) },
		OnToggleVoice:   toggleVoice,
		OnServerClick:   func() { setRoute(nav.Route{View: nav.ViewSettings, Section: "server"}) },
		OnProfileClick:  func() { setRoute(nav.Route{View: nav.ViewSettings, Section: "profiles"}) },
		OnSearch:        func() { setPaletteOpen(true) },
		OnNotifications: toggleNotifs,
		OnShortcuts:     func() { setShortcutsOpen(true) },
	})

	// Primary workspace body: Chat (default) or any on-demand Domain View
	var body element.Node
	if route.View == nav.ViewChat || route.View == "" {
		var promptDeck element.Node
		if len(promptSnap.Items) > 0 {
			promptDeck = prompts.Dock(struct {
				Theme    style.Theme
				Viewport style.Size
				Snap     rt.PromptSnapshot
				H        prompts.Handlers
			}{
				Theme:    t,
				Viewport: vp,
				Snap:     promptSnap,
				H:        promptHandlers,
			})
		}

		body = chat.View(t, vp, chat.ViewProps{
			Shell:         shellSnap,
			Session:       sessSnap,
			Voice:         voiceSnap,
			PromptDeck:    promptDeck,
			SessionsOpen:  sessionsOpen,
			Composer:      state.Bind(composer, setComposer),
			Phase:         phase,
			ExpandedTools: expandedTools,
			SavedOutputs:  savedOutputs,
			WorkspaceDir:  r.CWD(),
			OnOpenSession: func(id string) {
				r.OpenSession(id)
				if vp.W < kit.WideFrom {
					setSessionsOpen(false)
				}
			},
			OnNewSession: func() { r.OpenSession("") },
			OnSearchSessions: func(ctx context.Context, query string) ([]chat.SessionSearchHit, error) {
				if svcs == nil || svcs.Sessions == nil {
					return nil, nil
				}
				qCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
				defer cancel()

				var listResp *sessionsv1.ListResponse
				var searchResp *sessionsv1.SearchResponse
				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					listResp, _ = svcs.Sessions.List(qCtx, &sessionsv1.ListRequest{
						Filter: &sessionsv1.Filter{Search: query, IncludeArchived: true, Limit: 40},
					})
				}()
				go func() {
					defer wg.Done()
					searchResp, _ = svcs.Sessions.Search(qCtx, &sessionsv1.SearchRequest{
						Query:  query,
						Limit:  30,
						Sort:   "newest",
						Fields: []string{"session_id", "title", "snippet", "role", "time"},
					})
				}()
				wg.Wait()
				if qCtx.Err() != nil {
					return nil, qCtx.Err()
				}

				var out []chat.SessionSearchHit
				idxByID := make(map[string]int)
				for _, s := range listResp.GetSessions() {
					if s == nil || s.GetId() == "" {
						continue
					}
					idxByID[s.GetId()] = len(out)
					out = append(out, chat.SessionSearchHit{
						Session:   s,
						SessionID: s.GetId(),
						Title:     s.GetTitle(),
					})
				}
				for _, h := range searchResp.GetHits() {
					if h == nil || h.GetSessionId() == "" {
						continue
					}
					if i, ok := idxByID[h.GetSessionId()]; ok {
						out[i].MatchCount++
						if out[i].Snippet == "" && h.GetSnippet() != "" {
							out[i].Snippet = h.GetSnippet()
						}
						continue
					}
					idxByID[h.GetSessionId()] = len(out)
					out = append(out, chat.SessionSearchHit{
						SessionID:  h.GetSessionId(),
						Title:      h.GetTitle(),
						Snippet:    h.GetSnippet(),
						MatchCount: 1,
					})
				}
				return out, nil
			},
			OnSessionAction: func(sess *sessionsv1.Session, action chat.SessionAction) {
				if sess == nil {
					return
				}
				cli := r.Client()
				switch action {
				case chat.SessionActionPin:
					if cli == nil {
						return
					}
					next := !sess.GetPinned()
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
						defer cancel()
						if _, err := cli.MarkSession(bg, sess, &sessionsv1.MarkRequest{Pinned: &next}); err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if next {
							pushNotice("Pinned session")
						} else {
							pushNotice("Unpinned session")
						}
						r.RefreshSessions()
					}()
				case chat.SessionActionClone:
					if cli == nil {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := cli.BranchSession(bg, sess, &sessionsv1.BranchRequest{})
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						r.RefreshSessions()
						if cloned := resp.GetSession(); cloned != nil && cloned.GetId() != "" {
							r.OpenSession(cloned.GetId())
							pushNotice("Cloned into " + cloned.GetTitle())
						} else {
							pushNotice("Session cloned")
						}
					}()
				case chat.SessionActionCopy:
					if svcs == nil || svcs.Sessions == nil {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Sessions.Export(bg, &sessionsv1.ExportRequest{
							Filter: &sessionsv1.Filter{Ids: []string{sess.GetId()}},
							Merged: true,
						})
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						md := formatTranscriptMarkdown(sess, resp.GetTranscripts())
						if curApp == nil {
							pushNotice("Clipboard unavailable")
							return
						}
						if err := curApp.Clipboard().Write(md); err != nil {
							pushNotice("Copied in-app (terminal has no clipboard access)")
							return
						}
						pushNotice("Copied transcript to clipboard")
					}()
				case chat.SessionActionExport:
					setExportSessionID(sess.GetId())
				case chat.SessionActionArchive:
					if cli == nil {
						return
					}
					next := !sess.GetArchived()
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
						defer cancel()
						if _, err := cli.MarkSession(bg, sess, &sessionsv1.MarkRequest{Archived: &next}); err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if next && sess.GetId() == sessSnap.SessionID {
							r.OpenSession("")
						}
						if next {
							pushNotice("Archived session")
						} else {
							pushNotice("Restored session from archive")
						}
						r.RefreshSessions()
					}()
				case chat.SessionActionDelete:
					setDeleteSession(sess)
				}
			},
			OnToggleSess: func() { setSessionsOpen(!sessionsOpen) },
			OnRoute:      setRoute,
			OnSubmit:     sendText,
			OnStop: func() {
				go func() { _ = r.Stop(r.Ctx()) }()
			},
			OnToggleTool: func(id string) {
				// Mutate ref first so synchronous batch toggles ("Read N files ▸") expand ALL N items instead of only the last!
				expandedRef.Current[id] = !expandedRef.Current[id]
				cp := make(map[string]bool, len(expandedRef.Current))
				for k, v := range expandedRef.Current {
					cp[k] = v
				}
				setExpandedTools(cp)
			},
			OnRemedy: func(rem *agentv1.Remedy) {
				if rem == nil {
					return
				}
				switch rem.GetKind() {
				case agentv1.RemedyKind_REMEDY_KIND_SIGN_IN:
					setSignInReq(&engines.SignInRequest{
						Kind:    icebath.SignInProvider,
						Name:    rem.GetProvider(),
						Account: rem.GetAccount(),
					})
				case agentv1.RemedyKind_REMEDY_KIND_RUN_DOCTOR:
					setRoute(nav.Route{View: nav.ViewSettings, Section: "doctor"})
				case agentv1.RemedyKind_REMEDY_KIND_CHANGE_KEY, agentv1.RemedyKind_REMEDY_KIND_CHECK_ENDPOINT:
					setRoute(nav.Route{View: nav.ViewModels, Section: "providers"})
				default:
					if rem.GetLine() != "" {
						sendText(rem.GetLine())
					}
				}
			},
			OnExpandSaved: func(msgID int64, path string) {
				if svcs == nil || svcs.Tools == nil {
					return
				}
				key := fmt.Sprintf("%d:%s", msgID, path)
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
					defer cancel()
					stream, err := svcs.Tools.Saved(bg, &toolsv1.SavedRequest{
						SessionId: sessSnap.SessionID,
						Message:   msgID,
						Path:      path,
						Limit:     8192,
					})
					if err != nil {
						pushNotice(rt.DescribeError(err).Message)
						return
					}
					defer stream.Close()
					var buf bytes.Buffer
					for {
						chunk, recvErr := stream.Receive()
						if recvErr != nil {
							if recvErr != io.EOF {
								pushNotice(rt.DescribeError(recvErr).Message)
							}
							break
						}
						if chunk.GetExpired() != "" {
							buf.WriteString(chunk.GetExpired())
							break
						}
						buf.Write(chunk.GetData())
						if chunk.GetDone() {
							break
						}
					}
					savedMu.Current.Lock()
					savedCache.Current[key] = buf.String()
					cp := make(map[string]string, len(savedCache.Current))
					for k, v := range savedCache.Current {
						cp[k] = v
					}
					savedMu.Current.Unlock()
					setSavedOutputs(cp)
				}()
			},
			OnSteerQueued: func(id string) {
				if svcs == nil || svcs.Agent == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Agent.SteerQueued(bg, &agentv1.SteerQueuedRequest{SessionId: sessSnap.SessionID, Id: id}); err != nil {
						pushNotice(rt.DescribeError(err).Message)
					}
				}()
			},
			OnEditQueued: func(id, txt string) {
				setComposer(txt)
				if svcs == nil || svcs.Agent == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Agent.RemoveQueued(bg, &agentv1.RemoveQueuedRequest{SessionId: sessSnap.SessionID, Id: id}); err != nil {
						pushNotice(rt.DescribeError(err).Message)
					}
				}()
			},
			OnDropQueued: func(id string) {
				if svcs == nil || svcs.Agent == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Agent.RemoveQueued(bg, &agentv1.RemoveQueuedRequest{SessionId: sessSnap.SessionID, Id: id}); err != nil {
						pushNotice(rt.DescribeError(err).Message)
					}
				}()
			},
		})
	} else {
		body = views.Render(views.RouterProps{
			Runtime:      r,
			Viewport:     vp,
			Route:        route,
			RefreshRev:   refreshRev,
			OnNavigate:   setRoute,
			OnSignIn:     func(req engines.SignInRequest) { reqCp := req; setSignInReq(&reqCp) },
			OnOpenWidget: func(w *extensionsv1.Widget, arg string) { setActiveWidget(&widgetLaunch{Widget: w, Arg: arg}) },
			OnNotice:     pushNotice,
		})
	}

	// Global modals: Ctrl+K Palette, ? Keyboard Shortcuts Dialog, Universal SignIn, On-Demand Widget, Parting Quit Confirm
	var overlays []element.Node

	overlays = append(overlays, nav.CommandPalette(nav.PaletteProps{
		Open:     state.Bind(paletteOpen, setPaletteOpen),
		Shell:    shellSnap,
		BaseCmds: baseCmds,
		OnRoute:  setRoute,
		OnSession: func(sid string) {
			setRoute(nav.Route{View: nav.ViewChat})
			r.OpenSession(sid)
		},
		OnSlashRun: sendText,
		OnSlashPrefill: func(prefix string) {
			setRoute(nav.Route{View: nav.ViewChat})
			setComposer(prefix)
		},
		OnClose: func() { setPaletteOpen(false) },
	}))

	if notifOpen {
		openPrompt := func(it rt.PromptItem) {
			setNotifOpen(false)
			setRoute(nav.Route{View: nav.ViewChat})
			if it.SessionID != "" && it.SessionID != sessSnap.SessionID {
				r.OpenSession(it.SessionID)
			}
			r.Prompts.SelectByKey(it.Key)
		}
		overlays = append(overlays, renderNotificationsDrawer(
			t, curApp, activeHistory, promptSnap.Items,
			openPrompt, dismissOneNotif, clearRecentNotifs, func() {
				markAllSeen()
				setNotifOpen(false)
			},
		))
	}

	if shortcutsOpen {
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "shortcuts-dialog",
			Title:    "Keyboard shortcuts",
			MaxWidth: 62,
			Open:     state.Bind(shortcutsOpen, setShortcutsOpen),
			OnClose:  func() { setShortcutsOpen(false) },
		}, renderShortcutsBody(t, baseCmds)))
	}

	if signInReq != nil {
		overlays = append(overlays, engines.SignInDialog(engines.SignInDialogProps{
			Runtime: r,
			Request: signInReq,
			OnClose: func() { setSignInReq(nil) },
			OnDone: func(id string) {
				refreshRef.Current++
				setRefreshRev(refreshRef.Current)
				if id != "" {
					pushNotice("Signed in as " + id)
				} else {
					pushNotice("Sign-in complete")
				}
			},
		}))
	}

	if activeWidget != nil {
		overlays = append(overlays, engines.WidgetDialog(engines.WidgetDialogProps{
			Runtime:    r,
			Widget:     activeWidget.Widget,
			Argument:   activeWidget.Arg,
			OnNavigate: setRoute,
			OnClose:    func() { setActiveWidget(nil) },
		}))
	}

	if exportSessionID != "" {
		overlays = append(overlays, engines.ArchiveDialog(engines.ArchiveDialogProps{
			Runtime: r,
			Action:  engines.ArchiveExportSessions,
			Target:  exportSessionID,
			OnClose: func() { setExportSessionID("") },
			OnDone:  pushNotice,
		}))
	}

	if deleteSession != nil {
		targetSess := deleteSession
		name := targetSess.GetTitle()
		if name == "" {
			name = targetSess.GetId()
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "delete-session-dialog",
			Title:        "Delete " + name + "?",
			Message:      "This permanently deletes the session and its continuations.",
			ConfirmLabel: "Delete",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setDeleteSession(nil) },
			OnConfirm: func() {
				setDeleteSession(nil)
				cli := r.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := cli.DeleteSession(bg, targetSess, &sessionsv1.DeleteRequest{}); err != nil {
						pushNotice(rt.DescribeError(err).Message)
						return
					}
					if targetSess.GetId() == sessSnap.SessionID {
						r.OpenSession("")
					}
					pushNotice("Deleted " + name)
					r.RefreshSessions()
				}()
			},
		}))
	}

	if quitMsg != "" {
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "quit-dialog",
			Title:        "Leave icebath?",
			Message:      quitMsg,
			ConfirmLabel: "Quit",
			CancelLabel:  "Stay",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setQuitMsg("") },
			OnConfirm: func() {
				setQuitMsg("")
				forceQuit.Current = true
				if curApp != nil {
					curApp.Quit()
				}
			},
		}))
	}

	// Emergency stop is appended last so it opens over any other dialog or prompt.
	if stopOpen {
		overlays = append(overlays, engines.StopDialog(engines.StopDialogProps{
			Runtime:  r,
			OnClose:  func() { setStopOpen(false) },
			OnNotice: pushNotice,
		}))
	}

	padX := 2
	if vp.W < kit.WideFrom {
		padX = 1
	}

	// Header keeps exact padX left/right margins; body gives ScrollViews their 1-cell scrollbar column
	// inside the right outer margin so scrolled content & Composer end pixel-flush with the Header bar.
	headerWrap := component.Box(component.Props{
		Width:      style.Full,
		Padding:    style.XY(padX, 0),
		FlexShrink: style.Off,
	}, header)
	bodyWrap := component.Col(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Left: style.Cells(padX), Right: style.Cells(padX - 1)},
	}, body)

	children := append([]element.Node{headerWrap, bodyWrap}, overlays...)
	return element.Provide(theme.Control, themeCtrl,
		component.Col(component.Props{
			ID:     "icebath-root",
			Width:  style.Full,
			Height: style.Full,
		}, children...),
	)
})

// renderNotificationsDrawer renders a calm, cohesive right-side notification sheet matching Icebath's
// tonal surface palette: flat hairline-separated rows (zero black-box nesting), directly clickable
// Action required items with full wrapped titles, and per-item × / section-level Clear for Recent notices.
func renderNotificationsDrawer(
	t style.Theme,
	curApp *app.App,
	history []component.Toast,
	promptItems []rt.PromptItem,
	onOpenPrompt func(rt.PromptItem),
	onDismissOne func(component.Toast),
	onClearRecent func(),
	onClose func(),
) *element.Element {
	drawerSurf := style.Surface{Material: style.Panel, Elevation: 1}
	drawerBG, _, _ := t.Paint(drawerSurf, 0)
	hoverBG, _, _ := t.Paint(style.Surface{Material: style.Panel, Elevation: 2}, 0)
	hairColor := style.Mix(t.Border, drawerBG, 0.30)
	edgeHairColor := style.Mix(t.Border, drawerBG, 0.45)
	metaFG := style.Mix(t.FGSecondary, t.FGDisabled, 0.35)

	hairDivider := func() *element.Element {
		return component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Color: hairColor},
			FlexShrink: style.Off,
		})
	}
	// Top-edge (▔) and bottom-edge (▁) hairlines trim the half-cell overhang so header and footer padding
	// stays strictly symmetric (~24px above == ~24px below) and aligns flush with the main HeaderBar hairline.
	topEdgeDivider := func() *element.Element {
		return component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Frame: style.Frame("▔▔▔  ▁▁▁"), Sides: style.Top, Color: edgeHairColor},
			FlexShrink: style.Off,
		})
	}
	bottomEdgeDivider := func() *element.Element {
		return component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Frame: style.Frame("▁▁▁  ▁▁▁"), Sides: style.Top, Color: edgeHairColor},
			FlexShrink: style.Off,
		})
	}

	now := time.Now()
	if curApp != nil {
		if clk := curApp.Clock(); clk != nil {
			now = clk.Now()
		}
	}

	var sections []element.Node

	// Section 1: Action required (blocking server prompts — directly clickable to open in chat, never clearable)
	if len(promptItems) > 0 {
		var promptRows []element.Node
		promptRows = append(promptRows, component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			FlexShrink:     style.Off,
		},
			component.RichText(component.Props{TextWrap: style.WrapNone},
				text.Span{Text: "Action required", Ink: style.Ink{FG: t.FGSecondary, Attrs: style.Bold}},
				text.Span{Text: fmt.Sprintf("  %d", len(promptItems)), Ink: style.Ink{FG: metaFG}},
			),
		))

		for idx, item := range promptItems {
			it := item
			_, title, detail, tone := describePromptNotice(it)
			dotCol := t.Primary
			switch tone {
			case style.Warning:
				dotCol = t.Warning
			case style.Danger:
				dotCol = theme.Crimson(t)
			}

			var textCol []element.Node
			textCol = append(textCol, component.Row(component.Props{
				Width:      style.Full,
				AlignItems: style.Start,
				Gap:        0,
			},
				component.Text("● ", style.Style{FG: dotCol, Width: style.Cells(2), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
			if detail != "" {
				textCol = append(textCol, component.Text(detail, style.Style{
					FG:       t.FGSecondary,
					Padding:  style.Edges{Left: 2},
					TextWrap: style.WrapWord,
				}))
			}

			if idx > 0 {
				promptRows = append(promptRows, hairDivider())
			}
			promptRows = append(promptRows, component.Col(component.Props{
				ID:         fmt.Sprintf("notif-prompt-%d", idx),
				Label:      title,
				Tooltip:    "Open in chat",
				Role:       "button",
				Focusable:  true,
				Width:      style.Full,
				Gap:        0,
				BG:         drawerBG,
				Border:     style.Border{Frame: style.FramePad, Sides: style.Top | style.Bottom},
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				When: style.When{
					style.Hovered:      {Ink: style.Ink{BG: hoverBG}},
					style.Pressed:      {Ink: style.Ink{BG: hoverBG}},
					style.FocusVisible: {Ink: style.Ink{BG: hoverBG}},
				},
				OnClick: func(*event.MouseEvent) {
					if onOpenPrompt != nil {
						onOpenPrompt(it)
					}
				},
				OnKeyDown: func(ev *event.KeyEvent) {
					if ev.Mod != 0 || ev.Repeat {
						return
					}
					if ev.Key == event.KeyEnter || ev.Key == event.KeySpace {
						ev.PreventDefault()
						ev.StopPropagation()
						if onOpenPrompt != nil {
							onOpenPrompt(it)
						}
					}
				},
			}, textCol...))
		}
		sections = append(sections, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, promptRows...))
	}

	// Section 2: Recent (individually dismissible via ×; bulk Clear anchored center-bottom)
	if len(history) > 0 {
		recentHeadPad := style.Edges{}
		if len(sections) > 0 {
			sections = append(sections, hairDivider())
			recentHeadPad = style.Edges{Top: 1}
		}
		var recentRows []element.Node
		recentRows = append(recentRows, component.Row(component.Props{
			Width:      style.Full,
			AlignItems: style.Center,
			Padding:    recentHeadPad,
			FlexShrink: style.Off,
		},
			component.Text("Recent", style.Style{FG: t.FGSecondary, Attrs: style.Bold, TextWrap: style.WrapNone}),
		))

		// Render newest notifications first.
		for revIdx := len(history) - 1; revIdx >= 0; revIdx-- {
			displayIdx := len(history) - 1 - revIdx
			it := history[revIdx]
			dotCol := t.Primary
			switch it.Tone {
			case style.Success:
				dotCol = t.Success
			case style.Warning:
				dotCol = t.Warning
			case style.Danger:
				dotCol = t.Danger
			}
			title := strings.TrimSpace(it.Title)
			if title == "" {
				title = "Notice"
			}
			age := formatRelativeAge(now, it.Time)

			var textCol []element.Node
			textCol = append(textCol, component.Row(component.Props{
				Width:      style.Full,
				AlignItems: style.Start,
				Gap:        0,
			},
				component.Text("● ", style.Style{FG: dotCol, Width: style.Cells(2), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(title, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
			if b := strings.TrimSpace(it.Body); b != "" {
				textCol = append(textCol, component.Text(b, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
			}
			if d := strings.TrimSpace(it.Detail); d != "" {
				textCol = append(textCol, component.Text(d, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
			}

			dismissBtn := component.Box(component.Props{
				ID:         fmt.Sprintf("notif-dismiss-%d", displayIdx),
				Label:      "Dismiss",
				Tooltip:    "Dismiss notification",
				Role:       "button",
				Focusable:  true,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered:      {Ink: style.Ink{FG: t.Danger}},
					style.FocusVisible: {Ink: style.Ink{FG: t.Danger}},
					style.Pressed:      {Ink: style.Ink{FG: t.Danger}},
				},
				OnClick: func(ev *event.MouseEvent) {
					ev.StopPropagation()
					if onDismissOne != nil {
						onDismissOne(it)
					}
				},
				OnKeyDown: func(ev *event.KeyEvent) {
					if ev.Mod != 0 || ev.Repeat {
						return
					}
					if ev.Key == event.KeyEnter || ev.Key == event.KeySpace || ev.Key == event.KeyDelete || ev.Key == event.KeyBackspace {
						ev.PreventDefault()
						ev.StopPropagation()
						if onDismissOne != nil {
							onDismissOne(it)
						}
					}
				},
			}, component.Text("×", style.Style{TextWrap: style.WrapNone}))

			if displayIdx > 0 {
				recentRows = append(recentRows, hairDivider())
			}
			recentRows = append(recentRows, component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Start,
				Gap:            2,
				BG:             drawerBG,
				Border:         style.Border{Frame: style.FramePad, Sides: style.Top | style.Bottom},
				FlexShrink:     style.Off,
				When: style.When{
					style.Hovered: {Ink: style.Ink{BG: hoverBG}},
				},
			},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, textCol...),
				component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
					kit.TextOrNil(age, style.Style{FG: metaFG, TextWrap: style.WrapNone, FlexShrink: style.Off}),
					dismissBtn,
				),
			))
		}
		sections = append(sections, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, recentRows...))
	}

	var body element.Node
	if len(sections) == 0 {
		body = component.Col(component.Props{
			Width:          style.Full,
			FlexGrow:       1,
			FlexBasis:      style.Zero,
			MinHeight:      style.Zero,
			JustifyContent: style.Center,
			AlignItems:     style.Center,
			Gap:            0,
		},
			component.Text("No notifications", style.Style{FG: t.FGSecondary, Attrs: style.Bold}),
			component.Text("You're all caught up", style.Style{FG: metaFG}),
		)
	} else {
		bodyParts := []element.Node{
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, sections...),
		}
		if len(history) > 0 {
			bodyParts = append(bodyParts, component.Col(component.Props{
				Width:      style.Full,
				Gap:        1,
				FlexShrink: style.Off,
			},
				bottomEdgeDivider(),
				component.Row(component.Props{
					Width:          style.Full,
					JustifyContent: style.Center,
					AlignItems:     style.Center,
					FlexShrink:     style.Off,
				},
					component.RichText(component.Props{
						ID:         "notif-clear-recent",
						Label:      "Clear recent",
						Tooltip:    "Clear recent notifications",
						Role:       "button",
						Focusable:  true,
						TextWrap:   style.WrapNone,
						FlexShrink: style.Off,
						MouseShape: style.MouseShapePointer,
						FG:         t.FGSecondary,
						When: style.When{
							style.Hovered:      {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
							style.FocusVisible: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
							style.Pressed:      {Ink: style.Ink{FG: t.Danger}},
						},
						OnClick: func(*event.MouseEvent) {
							if onClearRecent != nil {
								onClearRecent()
							}
						},
						OnKeyDown: func(ev *event.KeyEvent) {
							if ev.Mod != 0 || ev.Repeat {
								return
							}
							if ev.Key == event.KeyEnter || ev.Key == event.KeySpace {
								ev.PreventDefault()
								ev.StopPropagation()
								if onClearRecent != nil {
									onClearRecent()
								}
							}
						},
					}, text.Span{Text: "Clear"}),
				),
			))
		}
		body = component.Col(component.Props{
			Width:          style.Full,
			FlexGrow:       1,
			FlexBasis:      style.Zero,
			MinHeight:      style.Zero,
			JustifyContent: style.SpaceBetween,
			Gap:            1,
		}, bodyParts...)
	}

	header := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			FlexShrink:     style.Off,
		},
			component.Text("Notifications", style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapNone}),
			component.Box(component.Props{
				ID:         "notifications-drawer-close",
				Label:      "Close notifications",
				Tooltip:    "Close",
				Role:       "button",
				TabIndex:   -1,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
					style.Pressed: {Ink: style.Ink{FG: t.Danger}},
				},
				OnClick: func(*event.MouseEvent) {
					if onClose != nil {
						onClose()
					}
				},
			}, component.Text("×", style.Style{TextWrap: style.WrapNone})),
		),
		topEdgeDivider(),
	)

	return component.Dialog(component.DialogProps{
		Props: component.Props{
			Key:       "notifications-drawer",
			ID:        "notifications-drawer",
			Label:     "Notifications",
			Material:  drawerSurf.Material,
			Elevation: drawerSurf.Elevation,
			Width:     style.Clamp(44, style.Pct(38), 54),
			Border:    style.Border{Frame: style.FrameNone},
		},
		Open: state.Bind(true, func(open bool) {
			if !open && onClose != nil {
				onClose()
			}
		}),
		Side:    style.Right,
		NoClose: true,
		Parts:   component.Parts{Header: header},
	}, body)
}

func formatRelativeAge(now, ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	d := now.Sub(ts)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func describePromptNotice(it rt.PromptItem) (kindLabel, title, detail string, tone style.Tone) {
	switch it.Kind {
	case rt.PromptDevice:
		if it.Device != nil {
			return "This computer", it.Device.Ask.Tool, it.Device.Ask.Summary, style.Danger
		}
	case rt.PromptApproval:
		if ap := it.Approval; ap != nil {
			t := ap.GetTitle()
			if t == "" {
				t = ap.GetReason()
			}
			if t == "" {
				t = "Action approval"
			}
			if ap.GetSmartDenied() {
				return "Flagged", t, ap.GetCommand(), style.Danger
			}
			return "Approval", t, ap.GetCommand(), style.Warning
		}
	case rt.PromptQuestions:
		if qb := it.Questions; qb != nil && len(qb.GetQuestions()) > 0 {
			return "Question", qb.GetQuestions()[0].GetText(), "", style.Primary
		}
		return "Question", "Agent question", "", style.Primary
	case rt.PromptSudo:
		if it.Sudo != nil {
			return "Sudo password", it.Sudo.GetCommand(), "", style.Warning
		}
	case rt.PromptCode:
		if it.Code != nil {
			return "One-time code", it.Code.GetSite(), it.Code.GetHint(), style.Primary
		}
	case rt.PromptSecret:
		if it.Secret != nil {
			return "Secret", it.Secret.GetSkill() + " (" + it.Secret.GetVariable() + ")", it.Secret.GetPrompt(), style.Warning
		}
	case rt.PromptConnection:
		if it.Connection != nil {
			var names []string
			for _, tgt := range it.Connection.GetTargets() {
				names = append(names, tgt.GetName())
			}
			return "MCP connection", it.Connection.GetAction(), strings.Join(names, ", "), style.Primary
		}
	}
	return "Action", "Pending request", "", style.Warning
}

// renderShortcutsBody renders a crisp, zero-touching, zero-0-pad-BG grouped shortcuts list
// using consistent "Ctrl+K" notation matching the top bar.
func renderShortcutsBody(t style.Theme, cmds []component.Command) element.Node {
	var groups []string
	byGroup := map[string][]component.Command{}
	for _, cmd := range cmds {
		if len(cmd.Keys) == 0 {
			continue
		}
		g := cmd.Group
		if g == "" {
			g = "General"
		}
		if _, seen := byGroup[g]; !seen {
			groups = append(groups, g)
		}
		byGroup[g] = append(byGroup[g], cmd)
	}

	var sections []element.Node
	for i, g := range groups {
		if i > 0 {
			sections = append(sections, kit.Hairline(t, 1))
		}
		var rows []element.Node
		rows = append(rows, component.Text(g, style.Style{FG: t.FGSecondary, Attrs: style.Bold}))
		for _, cmd := range byGroup[g] {
			key := formatShortcutKey(cmd.Keys[0])
			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center},
				component.Text(key, style.Style{FG: t.Primary, Attrs: style.Bold, Width: style.Cells(10), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(cmd.Label, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
		}
		sections = append(sections, component.Col(component.Props{Width: style.Full, Gap: 0}, rows...))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1}, sections...)
}

func formatShortcutKey(raw string) string {
	parts := strings.Split(raw, "+")
	for i, part := range parts {
		if len(part) == 0 {
			continue
		}
		switch strings.ToLower(part) {
		case "ctrl":
			parts[i] = "Ctrl"
		case "alt":
			parts[i] = "Alt"
		case "shift":
			parts[i] = "Shift"
		case "esc":
			parts[i] = "Esc"
		default:
			parts[i] = strings.ToUpper(part)
		}
	}
	return strings.Join(parts, "+")
}

func formatTranscriptMarkdown(sess *sessionsv1.Session, transcripts []*sessionsv1.Transcript) string {
	var b strings.Builder
	title := sess.GetTitle()
	if title == "" {
		title = sess.GetId()
	}
	b.WriteString("# " + title + "\n\n")
	for _, tr := range transcripts {
		for _, m := range tr.GetMessages() {
			if m == nil || m.GetRemoved() || m.GetModelOnly() {
				continue
			}
			txt := strings.TrimSpace(m.GetShown())
			if txt == "" {
				txt = strings.TrimSpace(m.GetText())
			}
			if txt == "" {
				continue
			}
			role := "Message"
			switch m.GetRole() {
			case sessionsv1.Role_ROLE_USER:
				role = "User"
			case sessionsv1.Role_ROLE_ASSISTANT:
				role = "Assistant"
			case sessionsv1.Role_ROLE_TOOL:
				role = "Tool (" + m.GetToolName() + ")"
			}
			b.WriteString("## " + role + "\n\n")
			b.WriteString(txt + "\n\n")
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}
