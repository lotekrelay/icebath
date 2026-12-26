package ui

import (
	"cmp"
	"context"
	"strings"
	"sync/atomic"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/views"
)

// The widths that decide what the window shows beside the conversation.
const (
	// sideWidth is how wide the session list is
	sideWidth = 32
	// wideEnough is how wide the window is before the session list shows without being asked for
	wideEnough = 112
	// hubWidth is how wide the navigation rail is beside a full-page view
	hubWidth = 26
	// hubWideEnough is how wide the window is before the navigation rail shows by default
	hubWideEnough = 104
	// detailsWidth is how wide the session's details are
	detailsWidth = 36
)

// The focus IDs the shell moves focus between.
const (
	focusComposer  = "composer"
	focusSessions  = "sessions"
	focusHubList   = "hub-list"
	focusHubFilter = "hub-filter"
)

// shellProps are the inputs for the shell.
type shellProps struct {
	app    *core.App
	router *router
}

// sidebarShown reports whether the session list is visible at width under prefs.
func sidebarShown(prefs core.Prefs, width int) bool {
	side := prefs.Sidebar == "on" || (prefs.Sidebar == "" && width >= wideEnough)
	if width < sideWidth+48 {
		return false
	}
	more := prefs.Details && width >= 48+detailsWidth
	if more && width < sideWidth+48+detailsWidth {
		return false
	}
	return side
}

// hubRailShown reports whether the navigation rail is visible beside a view at width under prefs.
func hubRailShown(prefs core.Prefs, width int) bool {
	shown := prefs.Sidebar == "on" || (prefs.Sidebar == "" && width >= hubWideEnough)
	if width < hubWidth+48 {
		return false
	}
	return shown
}

// shownMeta holds the session fields that drive window title and resize synchronization.
type shownMeta struct {
	id    string
	title string
}

type quitConfirmProps struct {
	detail   string
	sure     *atomic.Bool
	quitting *atomic.Bool
	handle   m.AppHandle
	close    func()
}

var quitConfirm = m.Component(func(c *m.Ctx, p quitConfirmProps) m.Node {
	w := kit.UseWords(c)
	m.UseEffect(c, func() m.Cleanup {
		return func() { p.quitting.Store(false) }
	}, m.OnMount)
	return kit.Confirm(kit.ConfirmProps{
		Title:  w.T("Close icebath?"),
		Action: w.T("Close"),
		Close:  p.close,
		About:  w.T("Active work will continue in the background and resume when you return."),
		Detail: p.detail,
		Run: func(context.Context) error {
			p.sure.Store(true)
			p.handle.Quit()
			return nil
		},
	})
})

// shell lays the window out: the conversation with the session list beside it, the view over it, the dialogs over that, and the keys
// that work everywhere.
var shell = m.Component(func(c *m.Ctx, p shellProps) m.Node {
	app, router := p.app, p.router
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	toast := m.UseToast(c)
	at := m.UseStore(c, router.store)
	prefs := m.UseStore(c, app.Prefs)
	win := m.UseWindowSize(c)

	side := sidebarShown(prefs, win.W)
	rail := hubRailShown(prefs, win.W)
	home := len(at.Pages) == 0
	widgets := m.UseStore(c, app.Widgets)
	var modalWidget *core.Widget
	for n := range widgets.Open {
		if widgets.Open[n].Modal() {
			modalWidget = &widgets.Open[n]
		}
	}
	over := at.Palette || at.Keys || len(at.Dialogs) > 0 || modalWidget != nil
	more := prefs.Details && win.W >= 48+detailsWidth

	// The window tells the server what it knows about its terminal, which the doctor and the status report show.
	m.UseEffect(c, func() m.Cleanup {
		caps := handle.Capabilities()
		colors := "16"
		switch caps.ColorProfile {
		case m.ProfileTrueColor:
			colors = "24-bit"
		case m.ProfileANSI256:
			colors = "256"
		case m.ProfileNone, m.ProfilePlain:
			colors = "none"
		}
		graphics := ""
		switch {
		case caps.KittyGraphics:
			graphics = "kitty"
		case caps.ITerm2Graphics:
			graphics = "iterm2"
		case caps.Sixel:
			graphics = "sixel"
		}
		app.SetTerminal(core.Terminal{Name: caps.TerminalName, Cols: win.W, Rows: win.H, Colors: colors, Graphics: graphics,
			Releases: caps.KittyKeyboard, Clipboard: caps.OSC52, Links: caps.OSC8})
		return nil
	}, win.W, win.H)
	// The session learns how wide the window shows the output of its commands.
	wide := win.W - 4
	if side {
		wide -= sideWidth
	}
	if more {
		wide -= detailsWidth
	}
	wide = max(20, min(wide, measure)-6)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) shownMeta {
		title := ""
		if s.T != nil {
			title = s.T.Title()
		}
		return shownMeta{id: s.ID, title: title}
	})
	shownID := shown.id
	m.UseEffect(c, func() m.Cleanup {
		app.Resize(wide, max(4, win.H-10))
		return nil
	}, wide, win.H, shownID)

	// Quitting asks for confirmation when active work is running in open sessions.
	leaving, setLeaving := m.UseState(c, false)
	sure := m.UseRef(c, &atomic.Bool{})
	quitting := m.UseRef(c, &atomic.Bool{})
	quit := func() {
		if !quitting.Current.CompareAndSwap(false, true) {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(app.Context(), 2*time.Second)
			parting := app.Parting(ctx)
			cancel()
			var goes []string
			for _, session := range parting {
				if session.GetPhase() == "" && session.GetSubagents() == 0 && session.GetBackground() == 0 {
					continue
				}
				goes = append(goes, strings.TrimSpace(cmp.Or(kit.OneLine(session.GetTitle()), w.T("Untitled"))+": "+
					cmp.Or(session.GetWords(), session.GetPhase())))
			}
			if len(goes) == 0 {
				sure.Current.Store(true)
				handle.Quit()
				return
			}
			detail := strings.Join(goes, "\n")
			router.ask(func(close func()) m.Node {
				return quitConfirm(quitConfirmProps{detail: detail, sure: sure.Current, quitting: quitting.Current, handle: handle, close: close})
			})
		}()
	}
	m.UseBeforeQuit(c, func() bool {
		if sure.Current.Load() {
			return true
		}
		quit()
		return false
	})
	leave := func() {
		if leaving {
			setLeaving(false)
			quit()
			return
		}
		setLeaving(true)
		if !home || over {
			toast.Push(m.ToastItem{ID: "quit", Message: w.T("Press Ctrl+C again to quit."), Level: m.ToastInfo})
		}
	}
	m.UseEffect(c, func() m.Cleanup {
		if !leaving {
			return nil
		}
		timer := time.AfterFunc(2*time.Second, func() { setLeaving(false) })
		return func() { timer.Stop() }
	}, leaving)

	// The notices the client tells become toasts, each once.
	notes := m.UseStore(c, app.Notes)
	told := m.UseRef(c, uint64(0))
	m.UseEffect(c, func() m.Cleanup {
		for _, note := range notes {
			if note.Seq <= told.Current {
				continue
			}
			told.Current = note.Seq
			level := m.ToastInfo
			switch note.Tone {
			case core.ToneGood:
				level = m.ToastSuccess
			case core.ToneWarn:
				level = m.ToastWarning
			case core.ToneError:
				level = m.ToastError
			}
			toast.Push(m.ToastItem{ID: note.Key, Title: note.Title, Message: note.Text, Level: level})
		}
		return nil
	}, len(notes), lastSeq(notes))

	// What slash commands ask the window to show is done once each.
	acts := m.UseStore(c, app.Acts)
	done := m.UseRef(c, uint64(0))
	m.UseEffect(c, func() m.Cleanup {
		for _, act := range acts {
			if act.Seq <= done.Current {
				continue
			}
			done.Current = act.Seq
			router.act(act)
		}
		return nil
	}, len(acts), lastAct(acts))

	// Prompts in the conversation that wait for the user, which the window points at while a view covers them.
	asks := m.UseStore(c, app.Asks)
	waits := m.UseStoreSelect(c, app.Shown, func(s core.Shown) int {
		if s.T == nil {
			return 0
		}
		count := len(s.T.Approvals())
		if s.T.Questions().GetId() != "" {
			count++
		}
		return count
	})
	for _, ask := range asks {
		if ask.Session == "" || ask.Session == shownID {
			waits++
		}
	}
	// Focus returns to the composer when no view, overlay, or waiting prompt is active.
	m.UseEffect(c, func() m.Cleanup {
		if home && !over && waits == 0 {
			handle.SetFocus(focusComposer)
		}
		return nil
	}, home, over, waits)

	toggleSide := func() {
		shown := side
		if !home {
			shown = rail
		}
		app.SetPrefs(func(p *core.Prefs) {
			if shown {
				p.Sidebar = "off"
			} else {
				p.Sidebar = "on"
			}
		})
	}
	m.UseCommands(c,
		m.Command("palette", w.T("Commands"), func() { router.palette("") }, "ctrl+k").WithGlobal(true).WithDisabled(len(at.Dialogs) > 0 || modalWidget != nil),
		m.Command("browse", w.T("Browse"), router.browse, "f2").WithGlobal(true).WithDisabled(over),
		m.Command("new", w.T("New conversation"), func() { router.home(); app.New() }, "ctrl+n").WithGlobal(true).WithDisabled(over),
		m.Command("sessions", w.T("Sessions"), func() { router.open("resume", "") }, "ctrl+r").WithGlobal(true).WithDisabled(over),
		m.Command("sidebar", w.T("Sidebar"), toggleSide, "ctrl+b").WithGlobal(true).WithDisabled(over),
		m.Command("details", w.T("Session details"), func() { app.SetPrefs(func(p *core.Prefs) { p.Details = !p.Details }) }, "ctrl+o").
			WithGlobal(true).WithDisabled(over || !home),
		m.Command("keys", w.As("keyboard", "Keys"), func() { router.store.Update(func(at route) route { at.Keys = !at.Keys; return at }) }, "f1").
			WithGlobal(true).WithDisabled(modalWidget != nil),
		m.Command("home", w.T("Conversation"), router.home, "ctrl+g").WithGlobal(true).WithDisabled(home && !over),
		m.Command("talk", w.T("Talk"), func() {
			if app.Voice.Get().On() {
				app.StopVoice()
			} else {
				app.Talk(core.VoicePush)
			}
		}, "ctrl+t").WithGlobal(true).WithDisabled(over || !home),
	)
	m.UseKey(c, func(ev *m.KeyEvent) {
		app.Touch()
		// Ctrl+C that nothing else took asks to quit, and asks again before it does.
		if ev.Matches("ctrl+c") && !ev.PropagationStopped() && !ev.DefaultPrevented() {
			ev.PreventDefault()
			leave()
		}
	})

	var strip m.Node
	if !home && waits > 0 {
		strip = m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().PadXY(2, 0).GapAll(2).BGColor(th.FGHighlightBG).CursorShape(m.MouseShapePointer),
			OnClick: func(*m.MouseEvent) { router.home() }},
			m.Row(m.Props{Style: m.NewStyle().H(1).GapAll(1).Flex(1).MinW(0)},
				kit.Dot(th, core.ToneWarn),
				m.Text(w.N(waits, "Waiting for your response in chat", "Waiting for %d responses in chat", waits),
					kit.Line().FGColor(th.FGHighlight).Flex(1).MinW(0))),
			kit.Hints(th, kit.Hint{Key: "ctrl+g", Does: w.T("go to chat"), Run: router.home}),
		)
	}

	// Every view on the stack stays alive under the one on top, so the user returns to each view just the way they left it.
	pages := make([]m.Node, 0, len(at.Pages))
	for n, open := range at.Pages {
		top := n == len(at.Pages)-1
		pages = append(pages, m.Activity(top, m.Box(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0)},
			open.view.Render(views.Open{Name: open.name, Argument: open.argument, Close: router.back, Front: top && !over}))).Key(open.key))
	}
	layers := make([]m.Node, 0, len(at.Dialogs)+2)
	for _, shown := range at.Dialogs {
		key := shown.key
		layers = append(layers, m.Fragment(shown.render(func() { router.dismiss(key) })).Key(key))
	}
	if at.Palette {
		layers = append(layers, palette(paletteProps{app: app, router: router, query: at.Query}).Key("palette"))
	}
	if at.Keys {
		layers = append(layers, keysDialog(keysProps{close: router.back}).Key("keys"))
	}
	if modalWidget != nil {
		layers = append(layers, modal(modalProps{app: app, shown: *modalWidget}).Key("widget:"+widgetID(modalWidget.Key)))
	}

	var workspace m.Node
	if !home {
		active := at.Pages[len(at.Pages)-1].view.Target
		workspace = m.Row(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0)},
			m.Activity(rail, hubRail(hubProps{router: router, active: active, focusFilter: at.HubFocus, covered: over})),
			m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0).HPct(100)}, pages...),
		)
	}

	return m.Col(m.Props{Style: m.NewStyle().WPct(100).HPct(100).BGColor(th.BG).FGColor(th.FG)},
		m.Window(m.WindowProps{Title: windowTitle(shown.title, app.Folder)}),
		m.Activity(home, m.Row(m.Props{Style: m.NewStyle().WPct(100).HPct(100)},
			m.Activity(side, sidebar(sidebarProps{app: app, router: router})),
			chat(chatProps{app: app, router: router, draft: at.Draft, draftSeq: at.DraftSeq, add: at.Add, addSeq: at.AddSeq,
				covered: !home || over, details: more, leaving: leaving, leave: leave}),
		)),
		strip,
		workspace,
		m.Fragment(layers...),
	)
})

// lastSeq returns the sequence number of the newest notice.
func lastSeq(notes []core.Note) uint64 {
	if len(notes) == 0 {
		return 0
	}
	return notes[len(notes)-1].Seq
}

// lastAct returns the sequence number of the newest action.
func lastAct(acts []core.Act) uint64 {
	if len(acts) == 0 {
		return 0
	}
	return acts[len(acts)-1].Seq
}
