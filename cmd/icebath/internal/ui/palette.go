package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/views"
	"github.com/lotekrelay/icebath/v2/pkg/clipimage"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
)

// paletteProps are the data for drawing the command palette.
type paletteProps struct {
	app    *core.App
	router *router
	// query is what the palette opens with
	query string
}

// palette shows quick actions, key destinations, and recent sessions when empty, and searches every action, view, slash command,
// session, and setting when the user types.
var palette = m.Component(func(c *m.Ctx, p paletteProps) m.Node {
	app, router := p.app, p.router
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	commands := m.UseStore(c, app.Commands)
	sessions := m.UseStore(c, app.Sessions)
	voice := m.UseStore(c, app.Voice)
	at := m.UseStore(c, router.store)
	win := m.UseWindowSize(c)
	query, setQuery := m.UseState(c, p.query)
	settings, setSettings := m.UseState(c, []*configv1.Hit(nil))
	trimmed := strings.TrimSpace(query)
	asked := m.UseDebounce(c, trimmed, 150*time.Millisecond)

	// Settings are found by the server, which knows their titles, their descriptions and their values.
	m.UseEffect(c, func() m.Cleanup {
		if len(asked) < 2 {
			setSettings(nil)
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*configv1.FindResponse, error) {
				return configv1connect.NewConfigServiceClient(conn).Find(ctx, &configv1.FindRequest{Query: asked})
			})
			if err == nil && ctx.Err() == nil {
				setSettings(answer.GetHits())
			}
		}()
		return cancel
	}, asked)

	pasteImage := func() {
		router.home()
		go func() {
			answer, err := app.PasteImage(app.Context())
			switch {
			case errors.Is(err, clipimage.ErrNone):
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Paste"), Text: w.T("No image on clipboard."), Key: "paste"})
			case err != nil:
				app.Fail(w.T("Paste"), err)
			default:
				if note := answer.GetNote(); note != "" {
					app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Attach"), Text: note, Key: "attach"})
				}
			}
		}()
	}
	toggleSide := func() {
		shown := sidebarShown(app.Prefs.Get(), win.W)
		if len(at.Pages) > 0 {
			shown = hubRailShown(app.Prefs.Get(), win.W)
		}
		app.SetPrefs(func(p *core.Prefs) {
			if shown {
				p.Sidebar = "off"
			} else {
				p.Sidebar = "on"
			}
		})
	}
	openBrowse := func() {
		if !hubRailShown(app.Prefs.Get(), win.W) && win.W >= hubWidth+48 {
			app.SetPrefs(func(p *core.Prefs) { p.Sidebar = "on" })
		}
		if len(at.Pages) == 0 {
			router.openHub()
		}
		router.focusHub()
	}
	openKeys := func() {
		router.store.Update(func(at route) route { at.Palette, at.Keys = false, true; return at })
	}

	var items []m.CommandItem
	add := func(id, title, about, category, keys string, words []string, run func()) {
		items = append(items, m.CommandItem{ID: id, Title: title, Description: about, Category: category, Shortcut: keys, Keywords: words,
			Action: run})
	}

	if trimmed == "" {
		items = make([]m.CommandItem, 0, 20)
		quick := w.T("Quick actions")
		if len(at.Pages) > 0 {
			add("conversation", w.T("Return to chat"), "", quick, "ctrl+g", []string{"home", "chat"}, router.home)
		}
		add("new", w.T("New conversation"), "", quick, "ctrl+n", []string{"session", "chat", "start"}, func() { router.home(); app.New() })
		add("view:model", w.T("Switch model"), "", quick, "", []string{"model", "provider"}, func() { router.open("model", "") })
		add("attach", w.T("Attach file"), "", quick, "", []string{"image", "upload", "pdf"}, func() { router.home(); attachFile(app, router) })
		add("paste", w.T("Paste image"), "", quick, "ctrl+v", []string{"clipboard", "screenshot"}, pasteImage)
		if voice.On() {
			add("talk-end", w.T("Stop voice mode"), "", quick, "ctrl+t", []string{"voice", "microphone"}, app.StopVoice)
		} else {
			add("talk", w.T("Push to talk"), "", quick, "ctrl+t", []string{"voice", "microphone", "speak", "push"},
				func() { router.home(); app.Talk(core.VoicePush) })
		}
		add("sidebar", w.T("Toggle sidebar"), "", quick, "ctrl+b", []string{"sidebar", "sessions", "rail"}, toggleSide)
		add("details", w.T("Session details"), "", quick, "ctrl+o", []string{"todo", "tasks", "panel"},
			func() { router.home(); app.SetPrefs(func(p *core.Prefs) { p.Details = !p.Details }) })

		goTo := w.T("Go to")
		add("browse", w.T("Browse all views"), "", goTo, "f2", []string{"menu", "hub", "views", "navigate"}, openBrowse)
		add("view:settings", w.T("Settings"), "", goTo, "", []string{"config", "preferences"}, func() { router.open("settings", "") })
		add("view:providers", w.T("Providers"), "", goTo, "", []string{"connect", "models"}, func() { router.open("providers", "") })
		add("view:doctor", w.T("Doctor"), "", goTo, "", []string{"diagnose", "health", "checkup"}, func() { router.open("doctor", "") })
		add("view:update", w.T("Updates"), "", goTo, "", []string{"upgrade", "version"}, func() { router.open("update", "") })
		add("view:appearance", w.T("Appearance"), "", goTo, "", []string{"theme", "dark", "light", "accent"}, func() { router.open("appearance", "") })
		add("keys", w.T("Keyboard shortcuts"), "", goTo, "f1", []string{"help", "shortcuts", "keys"}, openKeys)

		recent := w.T("Recent sessions")
		shown := 0
		for _, session := range sessions.Rows {
			if session.GetArchived() || session.GetDepth() > 0 {
				continue
			}
			id := session.GetId()
			title := kit.OneLine(said(session.GetTitle(), session.GetPreview(), w.T("Untitled")))
			add("session:"+id, title, kit.Since(w, kit.At(session.GetUpdated())), recent, "", []string{session.GetGitBranch()},
				func() { router.session(id) })
			shown++
			if shown >= recentShown {
				break
			}
		}
	} else {
		items = make([]m.CommandItem, 0, 112+len(commands)+len(sessions.Rows))
		here := w.T("This window")
		add("new", w.T("New conversation"), "", here, "ctrl+n", []string{"session", "chat", "start"}, func() { router.home(); app.New() })
		add("browse", w.T("Browse all views"), w.T("Open the view navigation rail"), here, "f2", []string{"menu", "hub", "views", "navigate"}, openBrowse)
		if len(at.Pages) > 0 {
			add("conversation", w.T("Return to chat"), "", here, "ctrl+g", []string{"home", "chat"}, router.home)
		}
		add("attach", w.T("Attach file"), w.T("Attach an image, PDF, or file to your next message"), here, "",
			[]string{"image", "upload", "pdf"}, func() { router.home(); attachFile(app, router) })
		add("paste", w.T("Paste image"), w.T("Attach image from clipboard"), here, "ctrl+v", []string{"clipboard", "screenshot"}, pasteImage)
		if voice.On() {
			add("talk-end", w.T("Stop voice mode"), w.T("End voice session"), here, "ctrl+t", []string{"voice", "microphone"}, app.StopVoice)
		} else {
			add("talk", w.T("Push to talk"), w.T("Hold or press space to speak"), here, "ctrl+t",
				[]string{"voice", "microphone", "speak", "push"}, func() { router.home(); app.Talk(core.VoicePush) })
			add("talk-open", w.T("Hands-free voice"), w.T("Keep microphone open for continuous conversation"), here, "",
				[]string{"voice", "microphone", "speak"}, func() { router.home(); app.Talk(core.VoiceOpen) })
			add("talk-wake", w.T("Wake word voice"), w.T("Listen for the wake phrase"), here, "",
				[]string{"voice", "microphone", "speak", "wake word"}, func() { router.home(); app.Talk(core.VoiceWake) })
		}
		add("sidebar", w.T("Toggle sidebar"), w.T("Show or hide the sidebar"), here, "ctrl+b", []string{"sidebar", "sessions", "rail"}, toggleSide)
		add("details", w.T("Session details"), w.T("Show or hide session tasks, agents, and stats"), here, "ctrl+o",
			[]string{"todo", "tasks", "panel"}, func() { router.home(); app.SetPrefs(func(p *core.Prefs) { p.Details = !p.Details }) })
		add("keys", w.T("Keyboard shortcuts"), w.T("View all keyboard shortcuts"), here, "f1", []string{"help", "shortcuts", "keyboard", "keys"}, openKeys)
		owned := map[string]bool{}
		for _, view := range views.All() {
			target := view.Target
			owned[target] = true
			for _, also := range view.Also {
				owned[also] = true
			}
			words := append(append(strings.Fields(view.Words), target, "/"+target), view.Also...)
			add("view:"+target, w.Copy("", view.Title), w.Copy("", view.About), w.Copy("", view.Group), "", words, func() { router.open(target, "") })
		}
		for _, command := range commands {
			// A command with its own view is listed as that view, so nothing appears twice. The view takes the command's name and aliases as
			// search words.
			if owned[command.GetName()] {
				continue
			}
			name := "/" + command.GetName()
			run := func() { runCommand(app, router, command) }
			words := append([]string{command.GetGroup()}, command.GetAliases()...)
			add("slash:"+command.GetName(), name, kit.OneLine(command.GetHelp()), w.T("Commands"), "", words, run)
		}
		for _, hit := range settings {
			key, title := hit.GetKey(), hit.GetTitle()
			if key == "" || title == "" || hit.GetCustom() {
				continue
			}
			add("setting:"+key, title, kit.OneLine(hit.GetDescription()), w.T("Settings"), "", []string{key, asked}, func() { router.open("settings", key) })
		}
		for _, session := range sessions.Rows {
			id := session.GetId()
			title := kit.OneLine(said(session.GetTitle(), session.GetPreview(), w.T("Untitled")))
			add("session:"+id, title, kit.Since(w, kit.At(session.GetUpdated())), w.T("Sessions"), "", []string{session.GetGitBranch()},
				func() { router.session(id) })
		}
		add("quit", w.T("Quit icebath"), "", here, "ctrl+c", []string{"exit", "close", "leave"}, handle.Quit)
	}

	return m.CommandPalette(m.CommandPaletteProps{
		Open:          true,
		Commands:      items,
		Query:         &query,
		OnQueryChange: setQuery,
		Placeholder:   w.T("Search commands, views, sessions, and settings..."),
		Empty:         w.T("No matches"),
		Layout:        m.PaletteGrouped,
		HidePrefix:    true,
		MaxRows:       max(8, win.H-12),
		Width:         kit.DialogWidth(win.W, 96),
		ID:            "palette",
		OnClose:       router.back,
	})
})

// runCommand runs a slash command the user picked without typing it: it shows the view the bare command opens, sends a command that needs
// no argument, and puts a command that needs an argument in the message field for the user to finish.
func runCommand(app *core.App, router *router, command *slashv1.Command) {
	name := "/" + command.GetName()
	switch {
	case command.GetUiAction().GetKind() != slashv1.UiActionKind_UI_ACTION_KIND_UNSPECIFIED:
		router.home()
		app.Act(command.GetUiAction())
	case command.GetArgumentRequired():
		router.compose(name + " ")
	case command.GetNeedsSession() || app.Shown.Get().ID != "":
		router.home()
		app.Send(core.Outgoing{Text: name}, func(err error) {
			if err != nil {
				app.Fail(name, err)
			}
		})
	default:
		router.home()
		router.command(name)
	}
}

type attachFileProps struct {
	app    *core.App
	router *router
	folder string
	close  func()
}

var attachFileDialog = m.Component(func(c *m.Ctx, p attachFileProps) m.Node {
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Attach file"), Width: kit.DialogWidth(win.W, 84), OnClose: p.close, HideClose: true},
		m.FilePicker(m.FilePickerProps{ID: "attach-file", AutoFocus: true, DefaultDir: p.folder, ShowSize: true,
			Height: min(18, max(8, win.H-10)),
			Style:  m.NewStyle().WPct(100),
			OnSelect: func(path string) {
				p.close()
				go func() {
					answer, err := p.app.Attach(p.app.Context(), path)
					if err != nil {
						p.app.Fail(w.T("Attach"), err)
						return
					}
					for _, item := range answer.GetStaged() {
						if item.GetKind() != "image" && answer.GetText() != "" {
							p.router.insert(answer.GetText() + " ")
							break
						}
					}
					if note := answer.GetNote(); note != "" {
						p.app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Attach"), Text: note, Key: "attach"})
					}
				}()
			}}))
})

// attachFile opens a local file picker and stages the selected file for the next message.
func attachFile(app *core.App, router *router) {
	folder := app.Folder
	reach := app.Link.Get().Reach
	if shown := app.Shown.Get(); shown.T != nil && shown.T.State().GetDirectory() != "" && (reach.Server == "" || reach.Local) {
		folder = shown.T.State().GetDirectory()
	}
	router.ask(func(close func()) m.Node {
		return attachFileDialog(attachFileProps{app: app, router: router, folder: folder, close: close})
	})
}
