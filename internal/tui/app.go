package tui

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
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
	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/prompts"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/settings"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

// Run connects to icebath-server (saved remote -> local daemon -> embedded in-process server)
// and launches the production Matrix Text-Mode-first TUI.
func Run(ctx context.Context) error {
	runtime, err := rt.Connect(ctx, "", "")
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
	return rootHost(r)
}

var rootHost = component.New(func(c *state.Ctx, r *rt.Runtime) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	keySvc := r.Keys
	if keySvc == nil {
		keySvc = state.UseMemo(c, func() *keys.Service { return keys.New("") }, state.OnMount)
	}
	km := state.Use(c, keySvc.Store)
	roomy := vp.H >= kit.RoomyFrom && vp.W >= kit.WideFrom
	maxVis := 1
	if roomy {
		maxVis = 2
	}
	return element.Provide(component.KeyBindings, km,
		element.Provide(keys.Current, keySvc,
			component.ToastProvider(component.ToastProviderProps{
				Style:      style.Style{Margin: style.Edges{Right: 2, Bottom: 1}},
				Side:       style.Bottom | style.Right,
				MaxVisible: maxVis,
				Render: func(toast component.Toast, dismiss func()) element.Node {
					dotCol := t.Primary
					switch toast.Tone {
					case style.Success:
						dotCol = t.Success
					case style.Warning:
						dotCol = t.Warning
					case style.Danger:
						dotCol = t.Danger
					}
					msg := strings.Join(strings.Fields(strings.TrimSpace(toast.Title)), " ")
					if msg == "" {
						msg = strings.Join(strings.Fields(strings.TrimSpace(toast.Body)), " ")
					}
					if msg == "" {
						msg = "Notice"
					}
					toastMaxW := max(28, min(vp.W-6, 48))
					return component.Row(component.Props{
						ID:         "toast-" + toast.ID,
						Label:      msg,
						Role:       "status",
						Material:   style.Panel,
						Elevation:  2,
						Padding:    style.XY(2, 0),
						Gap:        1,
						MaxWidth:   style.Cells(toastMaxW),
						MaxHeight:  style.Cells(4),
						Overflow:   style.OverflowHidden,
						AlignItems: style.Start,
						MouseShape: style.MouseShapePointer,
						OnClick: func(*event.MouseEvent) {
							if dismiss != nil {
								dismiss()
							}
						},
					},
						component.Text("●", style.Style{FG: dotCol, TextWrap: style.WrapNone, FlexShrink: style.Off}),
						component.Text(msg, style.Style{FG: t.FGHighlight, FlexShrink: style.On, TextWrap: style.WrapWord}),
						component.Text("×", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
					)
				},
			}, shell(r)),
		),
	)
})

type widgetLaunch struct {
	Widget *extensionsv1.Widget
	Arg    string
}

type deletePrompt struct {
	Session       *sessionsv1.Session
	ClearBlockers bool
	KeepPinned    bool
	Detail        string
}

type signInRetry struct {
	SessionID string
	Provider  string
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
			toasts.Clear()
			markAllSeen()
		}
		setNotifOpen(!notifOpen)
	}
	state.UseEffect(c, func() state.Cleanup {
		if notifOpen {
			toasts.Clear()
		}
		return nil
	}, state.On(notifOpen))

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

	chatHome := nav.CanvasRoute(nav.ViewConversations, "chat", "", "", "")
	navStack, setNavStack := state.UseState(c, nav.NewStack(chatHome))
	navStackRef := state.UseRef(c, navStack)
	navStackRef.Current = navStack
	route := navStack.Current()
	transientMu := state.UseRef(c, &sync.Mutex{})
	transientIDs := state.UseRef(c, []string(nil))
	clearTransientToasts := func() {
		transientMu.Current.Lock()
		ids := append([]string(nil), transientIDs.Current...)
		transientIDs.Current = nil
		transientMu.Current.Unlock()
		for _, id := range ids {
			toasts.Dismiss(id)
		}
	}
	navPush := func(next nav.Route) {
		cur := navStackRef.Current.Current()
		if next.EffectiveView() != cur.EffectiveView() {
			clearTransientToasts()
		}
		updated := navStackRef.Current.Push(next)
		navStackRef.Current = updated
		setNavStack(updated)
	}
	navReplace := func(next nav.Route) {
		cur := navStackRef.Current.Current()
		if next.EffectiveView() != cur.EffectiveView() {
			clearTransientToasts()
		}
		updated := navStackRef.Current.Replace(next)
		navStackRef.Current = updated
		setNavStack(updated)
	}
	navReset := func(next nav.Route) {
		clearTransientToasts()
		updated := navStackRef.Current.Reset(next)
		navStackRef.Current = updated
		setNavStack(updated)
	}
	navPop := func() bool {
		cur := navStackRef.Current.Current()
		updated, ok := navStackRef.Current.Pop()
		if !ok {
			return false
		}
		if updated.Current().EffectiveView() != cur.EffectiveView() {
			clearTransientToasts()
		}
		navStackRef.Current = updated
		setNavStack(updated)
		return true
	}
	warmCanvasRef := state.UseRef[*nav.Route](c, nil)
	if !route.IsPrimaryChat() && route.EffectiveView() != nav.ViewSettings {
		rCopy := route
		warmCanvasRef.Current = &rCopy
	}
	if route.IsPrimaryChat() {
		warmCanvasRef.Current = nil
	}
	sessionsOpen, setSessionsOpen := state.UseState(c, false)
	modelsOpen, setModelsOpen := state.UseState(c, false)
	composer, setComposer := state.UseState(c, "")
	composerRef := state.UseRef(c, "")
	composerRef.Current = composer
	phase, setPhase := state.UseState(c, 0)
	paletteOpen, setPaletteOpen := state.UseState(c, false)
	paletteQuery, setPaletteQuery := state.UseState(c, "")
	shortcutsOpen, setShortcutsOpen := state.UseState(c, false)
	signInReq, setSignInReq := state.UseState[*engines.SignInRequest](c, nil)
	postSignInRetry := state.UseRef[*signInRetry](c, nil)
	activeWidget, setActiveWidget := state.UseState[*widgetLaunch](c, nil)
	exportSessionID, setExportSessionID := state.UseState(c, "")
	deletePromptState, setDeletePrompt := state.UseState[*deletePrompt](c, nil)
	discardLostOpen, setDiscardLostOpen := state.UseState(c, false)
	setupDismissed, setSetupDismissed := state.UseState(c, false)
	quitMsg, setQuitMsg := state.UseState(c, "")
	stopOpen, setStopOpen := state.UseState(c, false)
	libraryTab, setLibraryTab := state.UseState(c, "")
	shellLine, setShellLine := state.UseState[*string](c, nil)
	sessDialog, setSessDialog := state.UseState[*sessionDialog](c, nil)
	lastSessionID := state.UseRef(c, "")
	treesOpen, setTreesOpen := state.UseState(c, false)
	profilesOpen, setProfilesOpen := state.UseState(c, false)
	voiceOpen, setVoiceOpen := state.UseState(c, false)
	checkpointsOpen, setCheckpointsOpen := state.UseState(c, false)
	lastWorkRoute := state.UseRef[*nav.Route](c, nil)
	composerTools := useComposerTools(c, r, state.Bind(composer, setComposer))
	turns := useChatTurns(c, r, func() { navPush(chatHome) })
	sessionSettingsOpen, setSessionSettingsOpen := state.UseState(c, false)
	contextUsageOpen, setContextUsageOpen := state.UseState(c, false)
	useSessionSize(c, r, sessSnap, vp, sessionsOpen, modelsOpen)
	forceQuit := state.UseRef(c, false)
	refreshRev, setRefreshRev := state.UseState(c, 0)
	refreshRef := state.UseRef(c, 0)
	dictating, setDictating := state.UseState(c, false)
	dictatingRef := state.UseRef(c, false)
	dictatingRef.Current = dictating

	sentHistory, setSentHistory := state.UseState(c, []string{})
	expandedTools, setExpandedTools := state.UseState(c, map[string]bool{})
	savedOutputs, setSavedOutputs := state.UseState(c, map[string]string{})
	savedHasMore, setSavedHasMore := state.UseState(c, map[string]bool{})
	savedMu := state.UseRef(c, &sync.Mutex{})
	savedCache := state.UseRef(c, map[string]string{})
	savedOffsets := state.UseRef(c, map[string]int64{})
	savedMoreCache := state.UseRef(c, map[string]bool{})
	expandedRef := state.UseRef(c, map[string]bool{})
	lastNotice := state.UseRef(c, "")

	// Clear per-session caches whenever active session or profile changes so saved outputs & tool toggles never leak across sessions.
	state.UseEffect(c, func() state.Cleanup {
		savedMu.Current.Lock()
		savedCache.Current = map[string]string{}
		savedOffsets.Current = map[string]int64{}
		savedMoreCache.Current = map[string]bool{}
		savedMu.Current.Unlock()
		expandedRef.Current = map[string]bool{}
		setSavedOutputs(map[string]string{})
		setSavedHasMore(map[string]bool{})
		setExpandedTools(map[string]bool{})
		setDiscardLostOpen(false)
		return nil
	}, state.On(sessSnap.SessionID, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSetupDismissed(false)
		return nil
	}, state.On(shellSnap.Profile))

	pushNoticeTone := func(msg string, tone style.Tone) {
		msg = strings.TrimSpace(msg)
		if msg == "" {
			return
		}
		if tone == style.ToneAuto {
			tone = inferNoticeTone(msg)
		}
		id := toasts.Push(component.Toast{
			Notification: app.Notification{
				Title: msg,
				Tone:  tone,
			},
			Duration: 4 * time.Second,
		})
		if id != "" && tone != style.Danger && tone != style.Warning {
			transientMu.Current.Lock()
			transientIDs.Current = append(transientIDs.Current, id)
			if len(transientIDs.Current) > 32 {
				transientIDs.Current = transientIDs.Current[len(transientIDs.Current)-32:]
			}
			transientMu.Current.Unlock()
		}
	}
	pushNotice := func(msg string) {
		pushNoticeTone(msg, style.ToneAuto)
	}
	pushError := func(err error) {
		if err == nil {
			return
		}
		pushNoticeTone(rt.DescribeError(err).Message, style.Danger)
	}

	chatModels := useChatModels(c, r, shellSnap, sessSnap, modelsOpen, func() {
		if vp.W < kit.WideFrom {
			setModelsOpen(false)
		}
	}, pushNotice)

	// Surface runtime events (server moves, notices) cleanly as toasts.
	state.UseEffect(c, func() state.Cleanup {
		if shellSnap.Notice != "" && shellSnap.Notice != lastNotice.Current {
			lastNotice.Current = shellSnap.Notice
			pushNotice(shellSnap.Notice)
		}
		return nil
	}, state.On(shellSnap.Notice))

	// Animate floating 3D ice cubes on Welcome hero AND inline water/ice wave in composer during activity (zero idle CPU elsewhere).
	inWelcome := route.IsPrimaryChat() && sessSnap.SessionID == "" && sessSnap.Transcript == nil
	inActiveWave := route.IsPrimaryChat() && sessSnap.Busy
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
				pushError(err)
				return
			}
			for _, w := range resp.GetWidgets() {
				if (extName == "" || w.GetExtension() == extName) && (w.GetKey() == key || (w.GetSpec() != nil && w.GetSpec().GetId() == key)) {
					setActiveWidget(&widgetLaunch{Widget: w, Arg: arg})
					return
				}
			}
			pushNoticeTone("Widget not found: "+key, style.Warning)
		}()
	}

	// Unified navigation router handling every Conversations:Chat inline target, overlay shortcut,
	// Command Palette jump, Settings deep-link, and server UiAction via nav.Stack.
	navigateWith := func(dest nav.Route, replace bool) {
		commit := navPush
		if replace {
			commit = navReplace
		}
		if dest.EffectiveView() == nav.ViewSettings && dest.Category == nav.SettingsExtensions && dest.EffectiveLeaf() == "mcp" && dest.Tab == "connections" {
			for _, it := range promptSnap.Items {
				if it.Kind == rt.PromptConnection {
					navPush(chatHome)
					r.Prompts.SelectByKey(it.Key)
					return
				}
			}
		}
		if dest.IsPrimaryChat() {
			if navStackRef.Current.Current().EffectiveView() == nav.ViewWork {
				rCopy := navStackRef.Current.Current()
				lastWorkRoute.Current = &rCopy
			} else if !navStackRef.Current.Current().IsPrimaryChat() {
				lastWorkRoute.Current = nil
			}
			switch strings.ToLower(strings.TrimSpace(dest.Target)) {
			case "pause":
				setStopOpen(true)
				return
			case "context":
				setContextUsageOpen(true)
				return
			case "reasoning":
				setSessionSettingsOpen(true)
				return
			case "model":
				commit(chatHome)
				setModelsOpen(true)
				return
			case "history":
				curID := r.ActiveSessionID()
				if curID != "" {
					var curSess *sessionsv1.Session
					for _, s := range r.ShellStore.Get().Sessions {
						if s != nil && s.GetId() == curID {
							curSess = s
							break
						}
					}
					if curSess == nil {
						curSess = &sessionsv1.Session{Id: curID, Title: r.SessionStore.Get().Title}
					}
					setSessDialog(&sessionDialog{Kind: "details", Session: curSess})
					return
				}
				commit(chatHome)
				setSessionsOpen(true)
				return
			case "resume":
				commit(chatHome)
				if arg := strings.TrimSpace(dest.Argument); arg != "" {
					svcs := r.Services()
					if svcs != nil && svcs.Sessions != nil {
						go func() {
							bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
							defer cancel()
							resp, err := svcs.Sessions.Resolve(bg, &sessionsv1.ResolveRequest{Ref: arg})
							if err != nil {
								pushNotice(rt.DescribeError(err).Message)
								setSessionsOpen(true)
								return
							}
							if resolved := resp.GetSession(); resolved != nil && resolved.GetId() != "" {
								r.OpenSession(resolved.GetId())
								return
							}
							r.OpenSession(arg)
						}()
						return
					}
					r.OpenSession(arg)
					return
				}
				setSessionsOpen(true)
				return
			case "search":
				setPaletteQuery(strings.TrimSpace(dest.Argument))
				setPaletteOpen(true)
				return
			case "queue":
				commit(chatHome)
				return
			}
		} else if dest.EffectiveView() != nav.ViewWork {
			lastWorkRoute.Current = nil
		}
		commit(dest)
	}
	navigate := func(dest nav.Route) { navigateWith(dest, false) }
	navigateReplace := func(dest nav.Route) { navigateWith(dest, true) }
	navigateRef := state.UseRef(c, navigate)
	navigateRef.Current = navigate

	// Register server slash UiAction dispatcher (OPEN_VIEW, OPEN_AREA, OPEN_SETTING, OPEN_WIDGET, CLIENT_ACTION).
	state.UseEffect(c, func() state.Cleanup {
		r.SetActionHandler(func(act *slashv1.UiAction) {
			if act == nil {
				return
			}
			switch act.GetKind() {
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
				dest := nav.ResolveOpenView(act.GetTarget(), act.GetArgument())
				navigateRef.Current(dest)
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA:
				dest := nav.ResolveConfigRoute(act.GetTarget(), act.GetTarget())
				dest.Argument = act.GetArgument()
				navigateRef.Current(dest)
			case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
				dest := nav.ResolveConfigRoute(act.GetTarget(), "")
				dest.Argument = act.GetArgument()
				navigateRef.Current(dest)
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
		bg, cancel := context.WithTimeout(r.Ctx(), 1200*time.Millisecond)
		defer cancel()
		if resp, err := r.Parting(bg); err == nil && resp != nil && len(resp.GetSessions()) > 0 {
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
				return false
			}
		}
		return true
	})

	startOrFinishDictation := func() {
		if dictatingRef.Current {
			r.Voice.FinishDictation()
			return
		}
		dictatingRef.Current = true
		setDictating(true)
		err := r.Voice.Dictate(r.Ctx(), r.Client(), shellSnap.Profile, sessSnap.SessionID, func(tr *speechv1.Transcript, derr error) {
			dictatingRef.Current = false
			setDictating(false)
			if derr != nil {
				pushNotice(rt.DescribeError(derr).Message)
				return
			}
			if tr == nil {
				return
			}
			heard := strings.TrimSpace(tr.GetText())
			if heard == "" {
				return
			}
			cur := composerRef.Current
			if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
				cur += " "
			}
			setComposer(cur + heard)
			navPush(chatHome)
		})
		if err != nil {
			dictatingRef.Current = false
			setDictating(false)
			pushNotice(rt.DescribeError(err).Message)
		}
	}

	// All command keybindings resolve centrally via component.KeyBindings (r.Keys); zero hardcoded Keys here.
	canCreateSession := shellSnap.Connected && chat.HasModel(shellSnap, sessSnap)
	shellCmd := func(id string, disabled bool, run func()) component.Command {
		spec, _ := keys.SpecByID(id)
		return component.Command{
			Item: component.Item{
				ID:          id,
				Label:       spec.Label,
				Description: spec.Description,
				Group:       spec.Group,
				Disabled:    disabled,
			},
			Global:       spec.Global,
			AllowInInput: spec.AllowInInput,
			Run:          run,
		}
	}
	baseCmds := []component.Command{
		shellCmd(keys.CmdPalette, false, func() {
			setPaletteQuery("")
			setPaletteOpen(!paletteOpen)
		}),
		shellCmd(keys.CmdNotifications, false, toggleNotifs),
		shellCmd(keys.CmdBack, false, func() {
			// Exact Esc precedence ladder (TUI_SPEC.md Section 3):
			// (1) Confirms
			if deletePromptState != nil {
				setDeletePrompt(nil)
				return
			}
			if discardLostOpen {
				setDiscardLostOpen(false)
				return
			}
			if quitMsg != "" {
				setQuitMsg("")
				return
			}
			// (2) Modals & drawers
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
				postSignInRetry.Current = nil
				setSignInReq(nil)
				return
			}
			if activeWidget != nil {
				setActiveWidget(nil)
				return
			}
			if paletteOpen {
				setPaletteOpen(false)
				setPaletteQuery("")
				return
			}
			if exportSessionID != "" {
				setExportSessionID("")
				return
			}
			if libraryTab != "" {
				setLibraryTab("")
				return
			}
			if shellLine != nil {
				setShellLine(nil)
				return
			}
			if sessDialog != nil {
				setSessDialog(nil)
				return
			}
			if treesOpen {
				setTreesOpen(false)
				return
			}
			if profilesOpen {
				setProfilesOpen(false)
				return
			}
			if voiceOpen {
				setVoiceOpen(false)
				return
			}
			if checkpointsOpen {
				setCheckpointsOpen(false)
				return
			}
			if chatModels.CloseOverlay() {
				return
			}
			if sessionSettingsOpen {
				setSessionSettingsOpen(false)
				return
			}
			if contextUsageOpen {
				setContextUsageOpen(false)
				return
			}
			if turns.hasOverlay() {
				turns.close()
				return
			}
			if composerTools.closeOverlay() {
				return
			}
			// (4) Navigation stack Pop (or return to Conversations:Chat)
			if navPop() {
				return
			}
			if !route.IsPrimaryChat() {
				navReset(chatHome)
				return
			}
			// (6) Conversations root: interrupt Voice -> finish Dictation -> stop turn
			if voiceSnap.Active && voiceSnap.Stage == "SPEAKING" {
				r.Voice.Interrupt()
				return
			}
			if dictatingRef.Current {
				r.Voice.FinishDictation()
				return
			}
			if sessSnap.Busy {
				go func() { _ = r.Stop(r.Ctx()) }()
			}
		}),
		shellCmd(keys.CmdSessions, false, func() {
			if !route.IsPrimaryChat() {
				navPush(chatHome)
			}
			setSessionsOpen(!sessionsOpen)
		}),
		shellCmd(keys.CmdModels, false, func() {
			if !route.IsPrimaryChat() {
				navPush(chatHome)
			}
			setModelsOpen(!modelsOpen)
		}),
		shellCmd(keys.CmdNewChat, !canCreateSession, func() {
			navPush(chatHome)
			r.OpenSession("")
		}),
		shellCmd(keys.CmdVoice, false, func() {
			if err := r.Voice.Toggle(r.Ctx(), r.Client(), shellSnap.Profile, sessSnap.SessionID); err != nil {
				pushNotice(rt.DescribeError(err).Message)
			}
		}),
		shellCmd(keys.CmdDictate, false, startOrFinishDictation),
		shellCmd(keys.CmdEmergencyStop, false, func() { setStopOpen(true) }),
		shellCmd(keys.CmdTheme, false, toggleTheme),
		shellCmd(keys.CmdShortcuts, false, func() { setShortcutsOpen(!shortcutsOpen) }),
		shellCmd(keys.CmdQuit, false, requestQuit),
	}
	baseCmds = append(baseCmds,
		component.Command{
			Item: component.Item{ID: "model-aliases", Label: "Model aliases", Group: "Profile"},
			Run:  func() { setLibraryTab(engines.LibraryAliases) },
		},
		component.Command{
			Item: component.Item{ID: "quick-commands", Label: "Quick commands", Group: "Profile"},
			Run:  func() { setLibraryTab(engines.LibraryCommands) },
		},
		component.Command{
			Item: component.Item{ID: "personalities", Label: "Personalities", Group: "Profile"},
			Run:  func() { setLibraryTab(engines.LibraryPersonalities) },
		},
	)
	if sessSnap.SessionID != "" {
		lastSessionID.Current = sessSnap.SessionID
	}
	openSessionInChat := func(id string) {
		navPush(chatHome)
		r.OpenSession(id)
	}
	useSessionNotices(c, r, shellSnap, pushNotice)
	var sessCmds []component.Command
	sessCmds = append(sessCmds, component.Command{
		Item: component.Item{ID: "shell-command", Label: "Run shell command", Group: "Conversations", Keywords: []string{"!", "terminal", "exec"}},
		Run:  func() { setShellLine(new(string)) },
	})
	sessCmds = append(sessCmds, sessionCommands(
		canCreateSession,
		func(kind string) { setSessDialog(&sessionDialog{Kind: kind}) },
		func() { continueSession(r, lastSessionID.Current, openSessionInChat, pushNotice) },
	)...)
	sessCmds = append(sessCmds, component.Command{
		Item: component.Item{ID: "spawn-trees", Label: "Spawn trees", Group: "Conversations", Keywords: []string{"subagents", "replay", "compare"}},
		Run:  func() { setTreesOpen(true) },
	})
	composerTools.notice = pushNotice
	sessCmds = append(sessCmds, composerTools.commands(func() { navPush(chatHome) })...)
	sessCmds = append(sessCmds, turns.commands(sessSnap, state.Bind(composer, setComposer), pushNotice)...)
	sessCmds = append(sessCmds,
		component.Command{
			Item: component.Item{ID: "session-settings", Label: "Session settings", Group: "Conversations", Keywords: []string{"model", "effort", "speed", "account", "mixture", "approval", "directory"}},
			Run:  func() { setSessionSettingsOpen(true) },
		},
		component.Command{
			Item: component.Item{ID: "context-usage", Label: "Context usage", Group: "Conversations", Keywords: []string{"tokens", "window"}},
			Run:  func() { setContextUsageOpen(true) },
		},
	)
	insertAt := len(baseCmds)
	for i := len(baseCmds) - 1; i >= 0; i-- {
		if baseCmds[i].Group == "Conversations" {
			insertAt = i + 1
			break
		}
	}
	mergedCmds := make([]component.Command, 0, len(baseCmds)+len(sessCmds))
	mergedCmds = append(mergedCmds, baseCmds[:insertAt]...)
	mergedCmds = append(mergedCmds, sessCmds...)
	mergedCmds = append(mergedCmds, baseCmds[insertAt:]...)
	baseCmds = mergedCmds
	component.UseCommands(c, baseCmds...)

	sendText := func(txt string) {
		txt = strings.TrimSpace(txt)
		if txt == "" {
			return
		}
		if voiceSnap.Active && voiceSnap.Stage == "SPEAKING" {
			r.Voice.Interrupt()
		}
		if line, ok := strings.CutPrefix(txt, "!"); ok {
			line = strings.TrimSpace(line)
			setComposer("")
			setShellLine(&line)
			return
		}
		low := strings.ToLower(txt)
		if low == "/clear" || low == "/new" || low == "/reset" {
			setComposer("")
			lastWorkRoute.Current = nil
			navReset(chatHome)
			if sessSnap.SessionID == "" {
				r.OpenSession("")
				pushNotice("Started a new conversation")
				return
			}
		}
		setComposer("")
		if len(sentHistory) == 0 || sentHistory[len(sentHistory)-1] != txt {
			nextHist := append(append([]string(nil), sentHistory...), txt)
			if len(nextHist) > 50 {
				nextHist = nextHist[len(nextHist)-50:]
			}
			setSentHistory(nextHist)
		}
		if !route.IsPrimaryChat() {
			navPush(chatHome)
		}
		go func() {
			if stop, err := r.Voice.StopPhrase(r.Ctx(), txt); err == nil && stop {
				return
			}
			if err := r.Send(r.Ctx(), txt); err != nil {
				ref := rt.DescribeError(err)
				pushNoticeTone(ref.Message, style.Danger)
				if ref.NeedsModel {
					setModelsOpen(true)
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
				resp, err := svcs.Agent.Approve(bg, &agentv1.ApproveRequest{SessionId: sid, Id: aid, Scope: scope, RequestId: rand.Text()})
				if err != nil {
					pushError(err)
					return
				}
				if resp.GetCount() == 0 {
					pushNoticeTone("Approval already resolved", style.Warning)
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
				resp, err := svcs.Agent.Deny(bg, &agentv1.DenyRequest{SessionId: sid, Id: aid, Reason: reason, RequestId: rand.Text()})
				if err != nil {
					pushError(err)
					return
				}
				if resp.GetCount() == 0 {
					pushNoticeTone("Approval already resolved", style.Warning)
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
					RequestId:  rand.Text(),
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
				if _, err := svcs.Agent.Dismiss(bg, &agentv1.DismissRequest{SessionId: sid, Id: bid, RequestId: rand.Text()}); err != nil {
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
		OnRespondMCP: func(req *mcpv1.RespondRequest, done func()) {
			if svcs == nil || svcs.MCP == nil {
				done()
				return
			}
			go func() {
				defer done()
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.MCP.Respond(bg, req); err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnFollowSignIn: func(step *signinv1.Step, opts icebath.SignInOptions) func() {
			bg, cancel := context.WithCancel(r.Ctx())
			if cli := r.Client(); cli != nil {
				go func() {
					if err := cli.FollowSignIn(bg, step, opts); err != nil && bg.Err() == nil {
						pushNotice(rt.DescribeError(err).Message)
					}
				}()
			}
			return cancel
		},
		OnCancelSignIn: func(id string) {
			if svcs == nil || svcs.SignIn == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.SignIn.Cancel(bg, &signinv1.CancelRequest{Id: id}); err != nil {
					pushNotice(rt.DescribeError(err).Message)
				}
			}()
		},
		OnOpenLink: func(link string) {
			go func() {
				act := &slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION, Target: icebath.ActionOpen, Argument: link}
				if _, err := icebath.OpenAction(r.Ctx(), act, nil); err != nil {
					pushNotice(rt.DescribeError(err).Message)
					return
				}
				pushNotice("Opened link in browser")
			}()
		},
		OnPrev: r.Prompts.Prev,
		OnNext: r.Prompts.Next,
	}

	// Minimal zero-tab Top Bar (TUI_SPEC.md Section 2)
	notifTip := "Notifications"
	if n := len(promptSnap.Items); n == 1 {
		notifTip = "Notifications (1 action required)"
	} else if n > 1 {
		notifTip = fmt.Sprintf("Notifications (%d actions required)", n)
	}
	toggleVoice := func() {
		if dictatingRef.Current {
			r.Voice.FinishDictation()
			return
		}
		if err := r.Voice.Toggle(r.Ctx(), r.Client(), shellSnap.Profile, sessSnap.SessionID); err != nil {
			pushNotice(rt.DescribeError(err).Message)
		}
	}
	activeTasks := len(shellSnap.Live) + len(shellSnap.Roster) + shellSnap.RunningProcesses + shellSnap.RunningJobs + shellSnap.DegradedServices
	if activeTasks == 0 && sessSnap.RunningSubagents > 0 {
		activeTasks = sessSnap.RunningSubagents
	}
	crumbLabel, crumbMuted := route.ContextCrumb(sessSnap.Title)
	crumbTip := "Switch canvas or settings"
	onContextClick := func() {
		setPaletteQuery("")
		setPaletteOpen(true)
	}
	if route.IsPrimaryChat() && sessSnap.SessionID != "" {
		crumbTip = "Session details"
		onContextClick = func() {
			for _, s := range shellSnap.Sessions {
				if s != nil && s.GetId() == sessSnap.SessionID {
					setSessDialog(&sessionDialog{Kind: string(chat.SessionActionDetails), Session: s})
					return
				}
			}
			setSessionSettingsOpen(true)
		}
	}
	header := kit.HeaderBar(t, vp, kit.HeaderProps{
		ContextLabel:    crumbLabel,
		ContextTooltip:  crumbTip,
		ContextMuted:    crumbMuted,
		OnContext:       onContextClick,
		ActiveTasks:     activeTasks,
		OnActivity:      func() { navigate(nav.CanvasRoute(nav.ViewActivity, "overview", "", "runs", "")) },
		ServerName:      shellSnap.ServerName,
		ProfileName:     shellSnap.Profile,
		Paused:          shellSnap.Paused,
		VoiceActive:     voiceSnap.Active,
		VoiceDictating:  dictating,
		VoiceWakeArmed:  voiceSnap.WakeArmed,
		VoiceWakePhrase: voiceSnap.WakePhrase,
		UpdateVersion:   shellSnap.UpdateVersion,
		HasUnread:       hasUnread,
		BlockingPrompts: len(promptSnap.Items),
		NotifTooltip:    notifTip,
		OnBrand:         func() { navReset(chatHome) },
		OnVoice:         toggleVoice,
		OnServer:        func() { navigate(nav.SettingsRoute(nav.SettingsSystem, "server", "server", "")) },
		OnProfile:       func() { setProfilesOpen(true) },
		OnPaused:        func() { setStopOpen(true) },
		OnUpdate:        func() { navigate(nav.SettingsRoute(nav.SettingsSystem, "updates", "update", "")) },
		OnSearch: func() {
			setPaletteQuery("")
			setPaletteOpen(true)
		},
		OnNotifications: toggleNotifs,
		OnShortcuts:     func() { setShortcutsOpen(true) },
	})

	loadSavedOutput := func(msgID int64, path string, appendMore bool) {
		if svcs == nil || svcs.Tools == nil {
			return
		}
		sid := sessSnap.SessionID
		key := fmt.Sprintf("%s:%d:%s", sid, msgID, path)
		startOffset := int64(0)
		if appendMore {
			savedMu.Current.Lock()
			startOffset = savedOffsets.Current[key]
			savedMu.Current.Unlock()
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
			defer cancel()
			stream, err := svcs.Tools.Saved(bg, &toolsv1.SavedRequest{
				SessionId: sid,
				Message:   msgID,
				Path:      path,
				Offset:    startOffset,
				Limit:     8192,
			})
			if err != nil {
				pushNotice(rt.DescribeError(err).Message)
				return
			}
			defer stream.Close()
			var buf bytes.Buffer
			var totalSize int64
			expired := false
			for {
				chunk, recvErr := stream.Receive()
				if recvErr != nil {
					if recvErr != io.EOF {
						pushNotice(rt.DescribeError(recvErr).Message)
					}
					break
				}
				if chunk.GetSize() > 0 {
					totalSize = chunk.GetSize()
				}
				if chunk.GetExpired() != "" {
					buf.WriteString(chunk.GetExpired())
					expired = true
					break
				}
				buf.Write(chunk.GetData())
				if chunk.GetDone() {
					break
				}
			}
			if r.ActiveSessionID() != sid {
				return
			}
			nextOff := startOffset + int64(buf.Len())
			hasMore := !expired && totalSize > 0 && nextOff < totalSize
			savedMu.Current.Lock()
			if appendMore {
				savedCache.Current[key] += buf.String()
			} else {
				savedCache.Current[key] = buf.String()
			}
			savedOffsets.Current[key] = nextOff
			savedMoreCache.Current[key] = hasMore
			cp := make(map[string]string, len(savedCache.Current))
			for k, v := range savedCache.Current {
				cp[k] = v
			}
			moreCp := make(map[string]bool, len(savedMoreCache.Current))
			for k, v := range savedMoreCache.Current {
				moreCp[k] = v
			}
			savedMu.Current.Unlock()
			setSavedOutputs(cp)
			setSavedHasMore(moreCp)
		}()
	}

	cloneActiveSession := func() {
		sid := sessSnap.SessionID
		if sid == "" || svcs == nil || svcs.Sessions == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Sessions.Branch(bg, &sessionsv1.BranchRequest{
				Id:        sid,
				RequestId: rand.Text(),
			})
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
	}

	// Combine historical user prompts from the active transcript with prompts sent during this run for Up/Down recall.
	var composerHistory []string
	if sessSnap.Transcript != nil {
		for _, e := range sessSnap.Transcript.Entries() {
			m := e.Message
			if m == nil || m.GetRemoved() || m.GetModelOnly() || m.GetRole() != sessionsv1.Role_ROLE_USER {
				continue
			}
			txt := strings.TrimSpace(cmp.Or(m.GetShown(), m.GetText()))
			if txt != "" && (len(composerHistory) == 0 || composerHistory[len(composerHistory)-1] != txt) {
				composerHistory = append(composerHistory, txt)
			}
		}
	}
	for _, h := range sentHistory {
		if len(composerHistory) == 0 || composerHistory[len(composerHistory)-1] != h {
			composerHistory = append(composerHistory, h)
		}
	}

	// Primary workspace body: Chat (default) or any on-demand Domain View.
	// Keeping the last non-Chat workspace mounted in DisplayNone inside a constant parent Col preserves
	// scroll position and loaded RPC state when hopping to Chat and back.
	var body, chatSurface, warmCanvasSurface, wsSurface element.Node
	isChatView := route.IsPrimaryChat()
	if isChatView {
		var promptDeck element.Node
		if len(promptSnap.Items) > 0 {
			promptDeck = prompts.Dock(prompts.DockProps{
				Theme:    t,
				Viewport: vp,
				Snap:     promptSnap,
				ReadOnly: sessSnap.ReadOnly(),
				H:        promptHandlers,
			})
		}

		chatSurface = chat.View(t, vp, chat.ViewProps{
			Shell:          shellSnap,
			Session:        sessSnap,
			Voice:          voiceSnap,
			PromptDeck:      promptDeck,
			SessionsOpen:    sessionsOpen,
			ModelsOpen:      modelsOpen,
			ModelGroups:     chatModels.Groups,
			ModelsLoading:   chatModels.Loading,
			ModelsErr:       chatModels.Err,
			Composer:        state.Bind(composer, setComposer),
			Phase:           phase,
			ExpandedTools:   expandedTools,
			SavedOutputs:    savedOutputs,
			SavedHasMore:    savedHasMore,
			WorkspaceDir:    r.CWD(),
			SetupDismissed:  setupDismissed,
			OnToggleModels:  func() { setModelsOpen(!modelsOpen) },
			OnSelectModel:   chatModels.Select,
			OnRefreshModels: chatModels.Refresh,
			OnOpenSession: func(id string) {
				r.OpenSession(id)
				if vp.W < kit.WideFrom {
					setSessionsOpen(false)
				}
			},
			OnNewSession: func() {
				if canCreateSession {
					lastWorkRoute.Current = nil
					r.OpenSession("")
				}
			},
			OnNewInFolder: func() {
				if canCreateSession {
					setSessDialog(&sessionDialog{Kind: "create"})
				}
			},
			OnImportSessions: func() { setSessDialog(&sessionDialog{Kind: "import"}) },
			OnArchiveOld:     func() { setSessDialog(&sessionDialog{Kind: "archive"}) },
			OnLoadMoreSess:   func() { go r.LoadMoreSessions() },
			OnDismissSetup:   func() { setSetupDismissed(true) },
			OnContinueLost:   func() { sendText("/continue") },
			OnDiscardLost:    func() { setDiscardLostOpen(true) },
			OnCloneSession:   cloneActiveSession,
			OnOpenContext:    func() { setContextUsageOpen(true) },
			OnOpenSessCfg:    func() { setSessionSettingsOpen(true) },
			OnOpenFiles:      func() { composerTools.setFiles(true) },
			OnOpenUndo:       func() { setCheckpointsOpen(true) },
			OnOpenDetails: func() {
				for _, s := range shellSnap.Sessions {
					if s != nil && s.GetId() == sessSnap.SessionID {
						setSessDialog(&sessionDialog{Kind: string(chat.SessionActionDetails), Session: s})
						return
					}
				}
				setSessionSettingsOpen(true)
			},
			BackRoute: lastWorkRoute.Current,
			OnSearchSessions: func(ctx context.Context, query string) ([]chat.SessionSearchHit, error) {
				if svcs == nil || svcs.Sessions == nil {
					return nil, nil
				}
				qCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
				defer cancel()

				var listResp *sessionsv1.ListResponse
				var searchResp *sessionsv1.SearchResponse
				var listErr, searchErr error
				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					listResp, listErr = svcs.Sessions.List(qCtx, &sessionsv1.ListRequest{
						Filter: &sessionsv1.Filter{Search: query, IncludeArchived: true, Limit: 40},
					})
				}()
				go func() {
					defer wg.Done()
					searchResp, searchErr = svcs.Sessions.Search(qCtx, &sessionsv1.SearchRequest{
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
				if listErr != nil && searchErr != nil {
					return nil, searchErr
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
				if len(out) == 0 && (listErr != nil || searchErr != nil) {
					return nil, cmp.Or(searchErr, listErr)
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
							pushNoticeTone("Copied (in-app clipboard only)", style.Warning)
							return
						}
						pushNoticeTone("Copied transcript to clipboard", style.Success)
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
				case chat.SessionActionEnd:
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						msgs, err := r.End(bg, sess.GetId())
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if len(msgs) > 0 {
							pushNotice(strings.Join(msgs, "\n"))
						} else {
							pushNotice("Ended session")
						}
					}()
				case chat.SessionActionShut:
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
						defer cancel()
						if err := r.Shut(bg, sess.GetId(), false); err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						pushNotice("Stopped running session")
					}()
				case chat.SessionActionLeave:
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
						defer cancel()
						resp, err := r.Leave(bg, sess.GetId(), "client_leave")
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if len(resp.GetMessages()) > 0 {
							pushNotice(strings.Join(resp.GetMessages(), "\n"))
						} else if resp.GetPending() {
							pushNotice("Left session (ends after active work)")
						} else if resp.GetEnded() {
							pushNotice("Left and ended session")
						} else {
							pushNotice("Left session")
						}
					}()
				case chat.SessionActionDelete:
					setDeletePrompt(&deletePrompt{Session: sess, KeepPinned: true})
				case chat.SessionActionRename, chat.SessionActionDetails, chat.SessionActionUpload:
					setSessDialog(&sessionDialog{Kind: string(action), Session: sess})
				}
			},
			OnToggleSess: func() { setSessionsOpen(!sessionsOpen) },
			OnRoute:      navigate,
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
				sid := sessSnap.SessionID
				prov := rem.GetProvider()
				waitAcc := func(now bool) {
					if svcs == nil || svcs.Agent == nil || sid == "" {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Agent.WaitAccount(bg, &agentv1.WaitAccountRequest{
							SessionId: sid,
							Provider:  prov,
							Now:       now,
							RequestId: rand.Text(),
						})
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						switch resp.GetState() {
						case "armed":
							if at := resp.GetRetryAt(); at != nil {
								pushNotice("Retry scheduled for " + at.AsTime().Local().Format("15:04"))
							} else {
								pushNotice("Waiting for quota reset before retrying")
							}
						case "retried":
							pushNotice("Retrying last message")
						}
					}()
				}
				switch rem.GetKind() {
				case agentv1.RemedyKind_REMEDY_KIND_WAIT_RESET:
					waitAcc(false)
				case agentv1.RemedyKind_REMEDY_KIND_RETRY_AT:
					now := rem.GetAt() != nil && !time.Now().Before(rem.GetAt().AsTime())
					waitAcc(now)
				case agentv1.RemedyKind_REMEDY_KIND_RETRY_NOW:
					waitAcc(true)
				case agentv1.RemedyKind_REMEDY_KIND_RETRY:
					sendText(cmp.Or(rem.GetLine(), "/retry"))
				case agentv1.RemedyKind_REMEDY_KIND_SWITCH_ACCOUNT:
					if svcs == nil || svcs.Agent == nil || sid == "" {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Agent.SetAccount(bg, &agentv1.SetAccountRequest{
							SessionId: sid,
							Provider:  prov,
							Account:   rem.GetAccount(),
							Retry:     true,
							RequestId: rand.Text(),
						})
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if msg := cmp.Or(resp.GetWarning(), resp.GetSaid()); msg != "" {
							pushNotice(msg)
						}
					}()
				case agentv1.RemedyKind_REMEDY_KIND_ROTATE_SESSION:
					if svcs == nil || svcs.Agent == nil || sid == "" {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Agent.SetAccount(bg, &agentv1.SetAccountRequest{
							SessionId:   sid,
							Provider:    prov,
							OnExhausted: "rotate",
							Retry:       true,
							RequestId:   rand.Text(),
						})
						if err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if msg := cmp.Or(resp.GetWarning(), resp.GetSaid()); msg != "" {
							pushNotice(msg)
						}
					}()
				case agentv1.RemedyKind_REMEDY_KIND_ROTATE_ALWAYS:
					if svcs == nil || svcs.Providers == nil || svcs.Agent == nil || sid == "" {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						if _, err := svcs.Providers.SetOnExhausted(bg, &providerv1.SetOnExhaustedRequest{
							Provider: prov,
							Policy:   "rotate",
						}); err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						if _, err := svcs.Agent.WaitAccount(bg, &agentv1.WaitAccountRequest{
							SessionId: sid,
							Provider:  prov,
							Now:       true,
							RequestId: rand.Text(),
						}); err != nil {
							pushNotice(rt.DescribeError(err).Message)
							return
						}
						pushNotice("Enabled automatic account rotation and retried")
					}()
				case agentv1.RemedyKind_REMEDY_KIND_SIGN_IN, agentv1.RemedyKind_REMEDY_KIND_ADD_ACCOUNT:
					if sid != "" {
						postSignInRetry.Current = &signInRetry{SessionID: sid, Provider: prov}
					}
					setSignInReq(&engines.SignInRequest{
						Kind:    icebath.SignInProvider,
						Name:    prov,
						Account: rem.GetAccount(),
					})
				case agentv1.RemedyKind_REMEDY_KIND_RUN_DOCTOR:
					navigate(nav.SettingsRoute(nav.SettingsSystem, "diagnostics", "doctor", ""))
				case agentv1.RemedyKind_REMEDY_KIND_CHANGE_KEY,
					agentv1.RemedyKind_REMEDY_KIND_CHECK_ENDPOINT,
					agentv1.RemedyKind_REMEDY_KIND_ADD_CREDIT,
					agentv1.RemedyKind_REMEDY_KIND_OPEN_PROVIDERS,
					agentv1.RemedyKind_REMEDY_KIND_CONNECT_PROVIDER:
					navigate(nav.SettingsRoute(nav.SettingsIntegrations, "providers", "providers", prov))
				case agentv1.RemedyKind_REMEDY_KIND_PICK_MODEL, agentv1.RemedyKind_REMEDY_KIND_CHOOSE_EFFORT:
					setSessionSettingsOpen(true)
				case agentv1.RemedyKind_REMEDY_KIND_COMPRESS:
					sendText(cmp.Or(rem.GetLine(), "/compress"))
				case agentv1.RemedyKind_REMEDY_KIND_NEW_SESSION:
					sendText(cmp.Or(rem.GetLine(), "/new"))
				default:
					if rem.GetLine() != "" {
						sendText(rem.GetLine())
					}
				}
			},
			OnExpandSaved:   func(msgID int64, path string) { loadSavedOutput(msgID, path, false) },
			OnLoadMoreSaved: func(msgID int64, path string) { loadSavedOutput(msgID, path, true) },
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
			Compose:       composerTools.props(composerHistory),
			Sides:         turns.sideResults(sessSnap),
			OnDismissSide: turns.dismissSide,
			OnMessageMenu: turns.openMenu,
			OnSubagents:   turns.openSubagents,
			OnOpenPalette: func() { setPaletteOpen(true) },
		})
	}
	// Keep originating non-Chat Canvas warm behind DisplayNone while inspecting Settings so Esc / Return preserves state.
	if route.EffectiveView() == nav.ViewSettings && warmCanvasRef.Current != nil {
		wc := *warmCanvasRef.Current
		warmCanvasSurface = component.Box(component.Props{
			Key:     "warm-canvas-" + string(wc.EffectiveView()),
			Display: style.DisplayNone,
		}, views.Render(views.RouterProps{
			Runtime:      r,
			Viewport:     vp,
			Route:        wc,
			RefreshRev:   refreshRev,
			OnNavigate:   navigate,
			OnReplace:    navigateReplace,
			OnSignIn:     func(req engines.SignInRequest) { reqCp := req; setSignInReq(&reqCp) },
			OnOpenWidget:  func(w *extensionsv1.Widget, arg string) { setActiveWidget(&widgetLaunch{Widget: w, Arg: arg}) },
			OnOpenSession: func(id string) { r.OpenSession(id); navReset(chatHome) },
			OnNotice:      pushNotice,
		}))
	}
	if !isChatView {
		var activeContent element.Node
		if route.EffectiveView() == nav.ViewSettings {
			activeContent = settings.View(settings.ViewProps{
				Runtime:      r,
				Viewport:     vp,
				Route:        route,
				ReturnLabel:  navStack.OriginLabel(),
				OnReturn:     func() { navPop() },
				RefreshRev:   refreshRev,
				OnNavigate:   navigate,
				OnReplace:    navigateReplace,
				OnSignIn:     func(req engines.SignInRequest) { reqCp := req; setSignInReq(&reqCp) },
				OnOpenWidget: func(w *extensionsv1.Widget, arg string) { setActiveWidget(&widgetLaunch{Widget: w, Arg: arg}) },
				OnNotice:     pushNotice,
			})
		} else {
			activeContent = views.Render(views.RouterProps{
				Runtime:       r,
				Viewport:      vp,
				Route:         route,
				ReturnLabel:   navStack.OriginLabel(),
				OnReturn:      func() { navPop() },
				RefreshRev:    refreshRev,
				OnNavigate:    navigate,
				OnReplace:     navigateReplace,
				OnSignIn:      func(req engines.SignInRequest) { reqCp := req; setSignInReq(&reqCp) },
				OnOpenWidget:  func(w *extensionsv1.Widget, arg string) { setActiveWidget(&widgetLaunch{Widget: w, Arg: arg}) },
				OnOpenSession: func(id string) { r.OpenSession(id); navReset(chatHome) },
				OnNotice:      pushNotice,
			})
		}
		wsSurface = component.Box(component.Props{
			Key:       "active-view-" + string(route.EffectiveView()),
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
		}, activeContent)
	}
	body = component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	}, chatSurface, warmCanvasSurface, wsSurface)

	// Global modals: Command Palette, Keyboard Shortcuts, Universal SignIn, On-Demand Widget, Parting Quit Confirm
	var overlays []element.Node

	var onFindConfig func(context.Context, string) ([]*configv1.Hit, error)
	if svcs != nil && svcs.Config != nil {
		cfgSvc := svcs.Config
		onFindConfig = func(ctx context.Context, q string) ([]*configv1.Hit, error) {
			resp, err := cfgSvc.Find(ctx, &configv1.FindRequest{Query: q})
			if err != nil {
				return nil, err
			}
			return resp.GetHits(), nil
		}
	}

	overlays = append(overlays, nav.CommandPalette(nav.PaletteProps{
		Open:         state.Bind(paletteOpen, setPaletteOpen),
		InitialQuery: paletteQuery,
		CurrentRoute: route,
		ReturnLabel:  navStack.OriginLabel(),
		OnReturn:     func() { navPop() },
		Shell:        shellSnap,
		BaseCmds:     baseCmds,
		OnFindConfig: onFindConfig,
		OnRoute:      navigate,
		OnSession: func(sid string) {
			navPush(chatHome)
			r.OpenSession(sid)
		},
		OnSlashRun: sendText,
		OnSlashPrefill: func(prefix string) {
			navPush(chatHome)
			setComposer(prefix)
		},
		OnClose: func() {
			setPaletteOpen(false)
			setPaletteQuery("")
		},
	}))

	if notifOpen {
		openPrompt := func(it rt.PromptItem) {
			setNotifOpen(false)
			navPush(chatHome)
			if it.SessionID != "" && it.SessionID != sessSnap.SessionID {
				r.OpenSession(it.SessionID)
			}
			r.Prompts.SelectByKey(it.Key)
		}
		overlays = append(overlays, renderNotificationsDrawer(
			t, curApp, activeHistory, promptSnap.Items,
			openPrompt, dismissOneNotif, clearRecentNotifs, func(cmd string) {
				setNotifOpen(false)
				sendText(cmd)
			}, func() {
				markAllSeen()
				setNotifOpen(false)
			},
		))
	}

	if shortcutsOpen {
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "shortcuts-dialog",
			Title:    "Keyboard shortcuts",
			MaxWidth: 66,
			Open:     state.Bind(shortcutsOpen, setShortcutsOpen),
			OnClose:  func() { setShortcutsOpen(false) },
		}, component.ScrollView(component.ScrollViewProps{
			Props: component.Props{
				Width:     style.Full,
				MaxHeight: style.Cells(max(vp.H-10, 10)),
			},
		}, renderShortcutsBody(c, t))))
	}

	if signInReq != nil {
		overlays = append(overlays, engines.SignInDialog(engines.SignInDialogProps{
			Runtime: r,
			Request: signInReq,
			OnClose: func() {
				postSignInRetry.Current = nil
				setSignInReq(nil)
			},
			OnDone: func(id string) {
				refreshRef.Current++
				setRefreshRev(refreshRef.Current)
				if id != "" {
					pushNotice("Signed in as " + id)
				} else {
					pushNotice("Sign-in complete")
				}
				if retry := postSignInRetry.Current; retry != nil && svcs != nil && svcs.Agent != nil {
					postSignInRetry.Current = nil
					go func(sr signInRetry) {
						bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
						defer cancel()
						if _, err := svcs.Agent.WaitAccount(bg, &agentv1.WaitAccountRequest{
							SessionId: sr.SessionID,
							Provider:  sr.Provider,
							Now:       true,
							RequestId: rand.Text(),
						}); err != nil {
							pushNotice(rt.DescribeError(err).Message)
						}
					}(*retry)
				}
			},
		}))
	}

	if activeWidget != nil {
		overlays = append(overlays, engines.WidgetDialog(engines.WidgetDialogProps{
			Runtime:    r,
			Widget:     activeWidget.Widget,
			Argument:   activeWidget.Arg,
			OnNavigate: navigate,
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

	if deletePromptState != nil && deletePromptState.Session != nil {
		dp := *deletePromptState
		targetSess := dp.Session
		name := targetSess.GetTitle()
		if name == "" {
			name = targetSess.GetId()
		}
		dlgTitle := "Delete " + name + "?"
		dlgMsg := "This permanently deletes the session and its continuations."
		confirmLbl := "Delete"
		if dp.ClearBlockers {
			dlgTitle = "Clear blockers and delete " + name + "?"
			dlgMsg = "Discards interrupted turns and clears queued messages, then permanently deletes the session."
			confirmLbl = "Clear and delete"
		} else if !dp.KeepPinned {
			dlgTitle = "Delete pinned sessions in " + name + "?"
			dlgMsg = "This session tree contains pinned sessions. Delete all of them permanently?"
			confirmLbl = "Delete all"
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "delete-session-dialog",
			Title:        dlgTitle,
			Message:      dlgMsg,
			Detail:       dp.Detail,
			ConfirmLabel: confirmLbl,
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setDeletePrompt(nil) },
			OnConfirm: func() {
				setDeletePrompt(nil)
				cli := r.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
					defer cancel()
					req := &sessionsv1.DeleteRequest{
						KeepPinned:    dp.KeepPinned,
						ClearBlockers: dp.ClearBlockers,
					}
					if _, err := cli.DeleteSession(bg, targetSess, req); err != nil {
						info := rt.DescribeError(err)
						if !dp.ClearBlockers && (info.SessionReason == "session_busy" || info.SessionReason == "unknown_execution") {
							setDeletePrompt(&deletePrompt{
								Session:       targetSess,
								ClearBlockers: true,
								KeepPinned:    dp.KeepPinned,
								Detail:        info.Message,
							})
							return
						}
						if dp.KeepPinned && info.SessionReason == "session_pinned" {
							setDeletePrompt(&deletePrompt{
								Session:       targetSess,
								ClearBlockers: dp.ClearBlockers,
								KeepPinned:    false,
								Detail:        info.Message,
							})
							return
						}
						pushNotice(info.Message)
						return
					}
					if targetSess.GetId() == sessSnap.SessionID {
						r.OpenSession("")
					}
					pushNoticeTone("Deleted session: "+name, style.Success)
					r.RefreshSessions()
				}()
			},
		}))
	}

	if discardLostOpen {
		sid := sessSnap.SessionID
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "discard-lost-dialog",
			Title:        "Discard interrupted turn?",
			Message:      "You won't be able to continue this turn later. Earlier messages are kept.",
			ConfirmLabel: "Discard",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setDiscardLostOpen(false) },
			OnConfirm: func() {
				setDiscardLostOpen(false)
				if svcs == nil || svcs.Sessions == nil || sid == "" {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Sessions.Discard(bg, &sessionsv1.DiscardRequest{
						Session:   sid,
						RequestId: rand.Text(),
					}); err != nil {
						pushNotice(rt.DescribeError(err).Message)
						return
					}
					r.RefreshLost()
					pushNotice("Discarded interrupted turn")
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

	if libraryTab != "" {
		overlays = append(overlays, engines.LibraryDialog(engines.LibraryDialogProps{
			Runtime:  r,
			Tab:      libraryTab,
			OnClose:  func() { setLibraryTab("") },
			OnNotice: pushNotice,
		}))
	}

	if sessDialog != nil {
		overlays = append(overlays, renderSessionDialog(
			r,
			sessDialog,
			func() { setSessDialog(nil) },
			openSessionInChat,
			func(id string) {
				setSessDialog(nil)
				openSessionInChat(id)
				sendText("/continue")
			},
			pushNotice,
		))
	}

	overlays = append(overlays, composerTools.overlays(t)...)

	// Place turns (including ActivityDialog) before Shell/Trees/Header drawers so dialogs launched
	// from ActivityDialog or HeaderBar always render cleanly on top with deterministic z-order.
	if dlg := turns.overlay(t, curApp, sessSnap, state.Bind(composer, setComposer), func() { sendText("/retry") }, pushNotice, func() { setShellLine(new(string)) }, func() { setTreesOpen(true) }); dlg != nil {
		overlays = append(overlays, dlg)
	}
	if shellLine != nil {
		overlays = append(overlays, engines.ShellLineDialog(engines.ShellLineDialogProps{
			Runtime:  r,
			Line:     *shellLine,
			OnClose:  func() { setShellLine(nil) },
			OnNotice: pushNotice,
		}))
	}
	if treesOpen {
		overlays = append(overlays, engines.TreesDialog(engines.TreesDialogProps{
			Runtime: r,
			OnClose: func() { setTreesOpen(false) },
		}))
	}
	if dlg := chatModels.Overlay(t); dlg != nil {
		overlays = append(overlays, dlg)
	}
	if sessionSettingsOpen {
		overlays = append(overlays, engines.SessionSettingsDialog(engines.SessionSettingsDialogProps{
			Runtime: r,
			OnClose: func() { setSessionSettingsOpen(false) },
		}))
	}
	if contextUsageOpen {
		overlays = append(overlays, engines.ContextUsageDialog(engines.ContextUsageDialogProps{
			Runtime: r,
			OnClose: func() { setContextUsageOpen(false) },
		}))
	}
	if profilesOpen {
		overlays = append(overlays, engines.ProfilesDialog(engines.ProfilesDialogProps{
			Runtime:  r,
			OnClose:  func() { setProfilesOpen(false) },
			OnNotice: pushNotice,
		}))
	}
	if voiceOpen {
		overlays = append(overlays, engines.VoiceDialog(engines.VoiceDialogProps{
			Runtime:    r,
			OnNavigate: navigate,
			OnClose:    func() { setVoiceOpen(false) },
			OnNotice:   pushNotice,
		}))
	}
	if checkpointsOpen {
		overlays = append(overlays, views.CheckpointsDialog(views.CheckpointsDialogProps{
			Runtime:  r,
			OnClose:  func() { setCheckpointsOpen(false) },
			OnNotice: pushNotice,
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
	bodyPad := style.Edges{Left: style.Cells(padX), Right: style.Cells(padX - 1)}
	if route.IsPrimaryChat() {
		// Chat owns its own symmetric content margins so the full-width composer bar runs 0-gap edge to edge.
		bodyPad = style.Edges{}
	}
	bodyWrap := component.Col(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   bodyPad,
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
	onRunCommand func(string),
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
			if onRunCommand != nil {
				if confirmCmd, refuseCmd := parseConfirmNotice(title + " " + it.Body + " " + it.Detail); confirmCmd != "" {
					cCmd, rCmd := confirmCmd, refuseCmd
					var actBtns []element.Node
					actBtns = append(actBtns, kit.PlainBtn(fmt.Sprintf("notif-confirm-%d", displayIdx), "Confirm", t.Primary, true, func() {
						onRunCommand(cCmd)
					}))
					if rCmd != "" {
						actBtns = append(actBtns, kit.PlainBtn(fmt.Sprintf("notif-refuse-%d", displayIdx), "Refuse", t.Danger, true, func() {
							onRunCommand(rCmd)
						}))
					}
					textCol = append(textCol, component.Row(component.Props{Padding: style.Edges{Left: 2}, Gap: 2, FlexShrink: style.Off}, actBtns...))
				}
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
			if len(names) == 0 {
				names = it.Connection.GetDisplay().GetSuggested()
			}
			action := "MCP connection"
			switch strings.ToLower(strings.TrimSpace(it.Connection.GetAction())) {
			case "", "display":
				action = "Suggested connections"
			case "authorize", "signin", "sign_in":
				action = "MCP sign-in"
			case "disconnect", "disable", "remove":
				action = "Disconnect server"
			}
			return "MCP connection", action, strings.Join(names, ", "), style.Primary
		}
	}
	return "Action", "Pending request", "", style.Warning
}

// renderShortcutsBody renders every bindable command and editor shortcut dynamically from component.KeyBindings.
func renderShortcutsBody(c *state.Ctx, t style.Theme) element.Node {
	km := component.UseKeyMap(c)
	keySvc := state.Use(c, keys.Current)

	var groups []string
	byGroup := map[string][]keys.Spec{}
	for _, spec := range keys.Catalog {
		g := cmp.Or(spec.Group, "General")
		if _, seen := byGroup[g]; !seen {
			groups = append(groups, g)
		}
		byGroup[g] = append(byGroup[g], spec)
	}

	var sections []element.Node
	for i, g := range groups {
		if i > 0 {
			sections = append(sections, kit.Hairline(t, 1))
		}
		var rows []element.Node
		rows = append(rows, component.Text(g, style.Style{FG: t.FGSecondary, Attrs: style.Bold}))
		for _, spec := range byGroup[g] {
			keyLabel := keys.Format(km.First(spec.ID, spec.Default...))
			keyFG := t.Primary
			if keyLabel == "" {
				keyLabel = "Unbound"
				keyFG = t.FGDisabled
			}
			var customBadge element.Node
			if keySvc != nil && keySvc.IsCustom(spec.ID) {
				customBadge = component.Text("custom", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off})
			}
			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center},
				component.Text(keyLabel, style.Style{FG: keyFG, Attrs: style.Bold, Width: style.Cells(14), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(spec.Label, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				customBadge,
			))
		}
		sections = append(sections, component.Col(component.Props{Width: style.Full, Gap: 0}, rows...))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1}, sections...)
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

func inferNoticeTone(msg string) style.Tone {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return style.ToneAuto
	}
	if strings.HasPrefix(low, "⚠") || strings.Contains(low, "warning") || strings.Contains(low, "already resolved") || strings.Contains(low, "in-app clipboard") || strings.Contains(low, "canceled") {
		return style.Warning
	}
	for _, bad := range []string{"failed", "error", "could not", "cannot", "can't ", "unable to", "not connected", "not found", "unavailable", "refused", "rejected", "denied", "timed out", "invalid"} {
		if strings.Contains(low, bad) {
			return style.Danger
		}
	}
	for _, good := range []string{"saved", "copied", "signed in", "sign-in complete", "deleted", "renamed", "pinned", "unpinned", "archived", "restored", "cloned", "branched", "resumed", "enabled", "removed", "exported", "imported", "uploaded", "discarded"} {
		if strings.HasPrefix(low, good) {
			return style.Success
		}
	}
	return style.Primary
}
