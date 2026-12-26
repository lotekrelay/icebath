package views

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	extensionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// extensionsView lists the profile's extensions with the catalog, the packs, the project extensions, the sign-ins, the idle tasks and
// the events extensions send.
func extensionsView() View {
	return View{
		Target: "extensions", Also: []string{"extension", "plugins"}, Title: "Extensions",
		About: "Install, turn on and off, update and remove extensions, packs and project extensions", Group: GroupExtend,
		Words:  "plugins add-ons catalog packs install update sign-in oauth idle tasks events project",
		Render: func(open Open) m.Node { return extensionsPage(open) },
	}
}

// The extensions view's tabs.
const (
	extensionsInstalled = "installed"
	extensionsCatalog   = "catalog"
	extensionsPacks     = "packs"
	extensionsProject   = "project"
	extensionsSignIns   = "signins"
	extensionsIdle      = "idle"
	extensionsEvents    = "events"
)

// extensionsEventsKept is how many events the view keeps, counting back from the latest.
const extensionsEventsKept = 200

// extensionsAsked is what the argument the view opened with asks for.
type extensionsAsked struct {
	// profile is the profile an "@profile" prefix gives, and empty means the window's profile
	profile string
	// tab is the tab to show first, and choose the item to choose in it
	tab, choose string
	// start is the task the view starts on opening, and what is its subject
	start, what string
}

// extensionsAsk reads the /extensions argument for the view: each verb in the command's usage opens the tab with its data, chooses
// the item it names, or starts the task it asks for.
func extensionsAsk(argument string) extensionsAsked {
	words := strings.Fields(argument)
	asked := extensionsAsked{tab: extensionsInstalled}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") && len(words[0]) > 1 {
		asked.profile, words = words[0][1:], words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch verb {
	case "list", "help":
	case "show", "on", "off", "remove", "verify", "restart":
		asked.choose = first
	case "catalog", "presence":
		asked.tab = extensionsCatalog
	case "install", "add":
		if first == "" {
			asked.tab = extensionsCatalog
		} else {
			asked.start, asked.what = "install", strings.Join(rest, " ")
		}
	case "updates":
		asked.start = "updates"
	case "update":
		switch {
		case first == "" || strings.EqualFold(first, "all"):
			asked.start = "updates"
		default:
			asked.choose, asked.start, asked.what = first, "update", first
		}
	case "idle":
		asked.tab, asked.choose = extensionsIdle, first
	case "signins":
		asked.tab, asked.choose = extensionsSignIns, first
	case "signin", "signout", "refresh":
		asked.tab, asked.choose = extensionsSignIns, first
		if verb == "signin" && strings.Contains(first, ":") {
			asked.start, asked.what = "signin", first
		}
	case "pack", "packs":
		asked.tab = extensionsPacks
		next := ""
		if len(rest) > 1 {
			next = strings.Join(rest[1:], " ")
		}
		switch strings.ToLower(first) {
		case "", "list":
		case "show", "install":
			asked.start, asked.what = "pack", next
		case "export":
			asked.start = "export"
		case "remove":
			asked.choose = next
		default:
			asked.start, asked.what = "pack", strings.Join(rest, " ")
		}
	case "validate":
		asked.start, asked.what = "validate", strings.Join(rest, " ")
	case "doctor":
		asked.start, asked.what = "doctor", strings.Join(rest, " ")
	case "project", "projects":
		asked.tab = extensionsProject
		if len(rest) > 1 {
			asked.choose = rest[1]
		}
	default:
		asked.choose = words[0]
	}
	return asked
}

// extensionsAt is the tab the view shows and the item to choose when it opens.
type extensionsAt struct {
	// tab is the tab that shows
	tab string
	// choose is the key to choose in that tab
	choose string
	// from is where the user was before an action sent them here, and where the way back goes. A switch of tab leaves it nil
	from *extensionsAt
}

// extensionsFollowed is the latest word from the extension list stream.
type extensionsFollowed struct {
	// list is the last list the server sent
	list *extensionsv1.ListResponse
	// problem says why the list cannot be followed, empty while it can
	problem string
}

// extensionsHeard are the events the extensions sent while the view was open, newest last.
type extensionsHeard struct {
	// events are the events kept
	events []*extensionsv1.ExtensionEvent
	// dropped counts the events the stream skipped because they came faster than the window took them
	dropped uint64
}

// with returns h with event added, and drops events beyond extensionsEventsKept from the start.
func (h extensionsHeard) with(event *extensionsv1.ExtensionEvent) extensionsHeard {
	kept := append(slices.Clone(h.events), event)
	if len(kept) > extensionsEventsKept {
		kept = kept[len(kept)-extensionsEventsKept:]
	}
	return extensionsHeard{events: kept, dropped: h.dropped + event.GetDropped()}
}

// extensionsTab is the input every extensions tab draws from.
type extensionsTab struct {
	// frame is the frame every tab shares: the title, the tabs and the way back
	frame kit.PageProps
	// do is how the tab does what the view does in more than one tab
	do extensionsDo
	// choose is the key the tab chooses on opening
	choose string
	// turn changes each time the lists read from the server are to be read again
	turn int
	// followed is the extension list the server streams
	followed extensionsFollowed
	// ready says the extension list arrived once
	ready bool
	// heard are the events the extensions sent
	heard extensionsHeard
	// clear forgets the events heard
	clear func()
}

// extensionsDo is what the extensions view does from more than one place: installing, reviewing, updating and signing in.
type extensionsDo struct {
	// app is the window, w its words, nav the way around it and run how the view does things in the background
	app *core.App
	w   *lang.Language
	nav kit.Nav
	run kit.Run
	// profile is the profile the view manages, and empty means the window's profile
	profile string
	// here says the client runs on the host, so a folder on this computer is a folder the server reads
	here bool
	// show switches to tab and chooses the item key there
	show func(tab, key string)
	// reread reads every list of the view again after a change no stream tells
	reread func()
}

// service returns the extension service of conn.
func (d extensionsDo) service(conn core.Conn) extensionsv1connect.ExtensionServiceClient {
	return extensionsv1connect.NewExtensionServiceClient(conn)
}

// extensionsPage draws the extensions view: it follows the extension list and the events extensions send, and shows the tab the user
// is on.
var extensionsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	asked := extensionsAsk(open.Argument)
	at, setAt := m.UseState(c, extensionsAt{tab: asked.tab, choose: asked.choose})
	heard, setHeard := m.UseUpdater(c, extensionsHeard{})
	turn, setTurn := m.UseUpdater(c, 0)
	bump := func() { setTurn(func(n int) int { return n + 1 }) }
	seenList := m.UseRef(c, false)
	followed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(extensionsFollowed)) func() {
		seenList.Current = false
		client := app.Client()
		if client == nil {
			return nil
		}
		go func() {
			err := client.FollowExtensions(ctx, icebath.ListFollow{Profile: asked.profile}, func(list *extensionsv1.ListResponse) {
				each(extensionsFollowed{list: list})
				if seenList.Current {
					setTurn(func(n int) int { return n + 1 })
				}
				seenList.Current = true
			})
			if err != nil && ctx.Err() == nil {
				each(extensionsFollowed{problem: app.Say(err)})
			}
		}()
		return nil
	}, asked.profile)
	kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*extensionsv1.ExtensionEvent)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowExtensionEvents(ctx, &extensionsv1.EventsRequest{Profile: asked.profile}, func(event *extensionsv1.ExtensionEvent) {
			// The event that opens the stream says the broadcasts sent while it was down are lost, so the lists are read again.
			if event.GetSequence() == 0 {
				setTurn(func(n int) int { return n + 1 })
				return
			}
			setHeard(func(h extensionsHeard) extensionsHeard { return h.with(event) })
			each(event)
		}, icebath.FollowOptions{}).Stop
	}, asked.profile)

	do := extensionsDo{app: app, w: w, nav: nav, run: run, profile: asked.profile, here: link.Reach.Server == "" || link.Reach.Local,
		show: func(tab, key string) {
			setAt(extensionsAt{tab: tab, choose: key, from: &extensionsAt{tab: at.tab, choose: at.choose, from: at.from}})
		}, reread: bump}
	// The way back leaves a tab an action sent the user to for the tab they came from, and leaves the view from anywhere else.
	back := open.Close
	if at.from != nil {
		back = func() { setAt(*at.from) }
	}
	m.UseEffect(c, func() m.Cleanup {
		switch asked.start {
		case "install":
			do.inspect(asked.what)
		case "update":
			do.update(asked.what)
		case "updates":
			do.updates()
		case "signin":
			extension, id, _ := strings.Cut(asked.what, ":")
			do.signIn(extension, id)
		case "pack":
			if asked.what == "" {
				do.askPack()
			} else {
				do.showPack(asked.what)
			}
		case "export":
			do.exportPack()
		case "validate":
			if asked.what == "" {
				do.askValidate()
			} else {
				do.validate(asked.what)
			}
		case "doctor":
			args := strings.TrimSpace("extensions " + asked.what)
			if asked.profile != "" {
				args = "@" + asked.profile + " " + args
			}
			nav.Open("doctor", args)
		}
		return nil
	}, m.OnMount)

	count := len(followed.list.GetExtensions())
	tabs := []kit.Tab{
		{ID: extensionsInstalled, Title: w.T("Installed"), Count: count},
		{ID: extensionsCatalog, Title: w.T("Catalog")},
		{ID: extensionsPacks, Title: w.T("Packs")},
		{ID: extensionsProject, Title: w.T("Project")},
		{ID: extensionsSignIns, Title: w.T("Sign-ins")},
		{ID: extensionsIdle, Title: w.T("Idle tasks")},
		{ID: extensionsEvents, Title: w.T("Events"), Count: len(heard.events)},
	}
	title := w.T("Extensions")
	if asked.profile != "" {
		title = w.T("Extensions in %s", asked.profile)
	}
	tab := extensionsTab{
		frame: kit.PageProps{Title: title, Tabs: tabs, Tab: at.tab, Close: back, Busy: run.Busy,
			OnTab: func(id string) { setAt(extensionsAt{tab: id}) }},
		do: do, choose: at.choose, turn: turn, followed: followed, ready: ready, heard: heard,
		clear: func() { setHeard(func(extensionsHeard) extensionsHeard { return extensionsHeard{} }) },
	}
	var body m.Node
	switch at.tab {
	case extensionsCatalog:
		body = extensionsCatalogTab(tab)
	case extensionsPacks:
		body = extensionsPacksTab(tab)
	case extensionsProject:
		body = extensionsProjectTab(tab)
	case extensionsSignIns:
		body = extensionsSignInsTab(tab)
	case extensionsIdle:
		body = extensionsIdleTab(tab)
	case extensionsEvents:
		body = extensionsEventsTab(tab)
	default:
		body = extensionsInstalledTab(tab)
	}
	return m.Box(m.Props{Key: at.tab + "\x00" + at.choose, Style: kit.Fill()}, body)
})

// extensionsShown is the data one installed extension's detail shows beside the list row.
type extensionsShown struct {
	// idle are the extension's idle tasks
	idle []*extensionsv1.IdleTaskState
	// signIns are the OAuth clients the extension declares
	signIns []*extensionsv1.ExtensionSignIn
}

// extensionsInstalledTab lists the installed extensions with their standing, what each adds and asks for, and the actions on each.
var extensionsInstalledTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	widgets := m.UseStore(c, app.Widgets)
	d := p.do
	chosen, setChosen := m.UseState(c, p.choose)
	shown := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (extensionsShown, error) {
		if chosen == "" {
			return extensionsShown{}, nil
		}
		service := d.service(conn)
		idle, err := service.IdleTasks(ctx, &extensionsv1.IdleTasksRequest{Profile: d.profile, Extension: chosen})
		if err != nil {
			return extensionsShown{}, err
		}
		signIns, err := service.SignIns(ctx, &extensionsv1.SignInsRequest{Profile: d.profile, Extension: chosen})
		if err != nil {
			return extensionsShown{}, err
		}
		return extensionsShown{idle: idle.GetTasks(), signIns: signIns.GetSignIns()}, nil
	}, []string{"extensions"}, chosen, p.turn)

	list := p.followed.list
	page := p.frame
	page.Note = w.N(len(list.GetExtensions()), "%d extension", "%d extensions", len(list.GetExtensions()))
	if list.GetSafe() {
		page.Note = w.T("Safe mode: no extension loads")
	}
	page.Actions = []kit.Action{
		{Key: "i", Title: w.T("install"), Run: d.chooser},
		{Key: "U", Title: w.T("update all"), Off: off(len(list.GetExtensions()) == 0, w.T("No extension is installed.")), Run: d.updates},
		{Key: "C", Title: w.T("check for updates"), Off: off(len(list.GetExtensions()) == 0, w.T("No extension is installed.")), Run: d.check},
		{Key: "h", Title: w.T("doctor"), Run: func() {
			args := "extensions"
			if d.profile != "" {
				args = "@" + d.profile + " " + args
			}
			nav.Open("doctor", args)
		}},
		{Key: "R", Title: w.T("refresh"), Run: func() {
			d.reread()
			shown.Reload()
		}},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("extensions") }},
	}
	return kit.Browse(kit.BrowseProps[*extensionsv1.Extension]{
		Page:   page,
		ID:     "extensions-installed",
		Items:  list.GetExtensions(),
		Choose: p.choose,
		Chosen: func(e *extensionsv1.Extension) { setChosen(e.GetName()) },
		Empty: kit.EmptyProps{Loading: !p.ready && p.followed.problem == "", Problem: p.followed.problem,
			Title:  w.T("No extensions yet"),
			About:  w.T("Extensions bring tools, slash commands, chat apps and widgets. The catalog lists every extension icebath offers."),
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: func() { d.show(extensionsCatalog, "") }}},
		Row: func(e *extensionsv1.Extension) kit.Row {
			return kit.Row{Key: e.GetName(), Title: cmp.Or(e.GetTitle(), e.GetName()), Note: e.GetStandingLabel(), Badge: e.GetVersion(),
				Tone: extensionsTone(e.GetSeverity()), Dim: e.GetStanding() == extensionsv1.Standing_STANDING_OFF,
				Find: e.GetName() + " " + strings.Join(e.GetTags(), " ") + " " + e.GetDescription()}
		},
		Detail: func(e *extensionsv1.Extension) m.Node {
			var held extensionsShown
			if chosen == e.GetName() {
				held = shown.Value
			}
			return extensionsDetail(th, w, e, held, widgets.Listed, p.heard.events)
		},
		Actions: func(e *extensionsv1.Extension) []kit.Action {
			return d.actions(e, shown.Value.signIns, widgets.Listed)
		},
	})
})

// extensionsDetail draws one installed extension and its health: its standing, its origin, its additions, its granted permissions,
// its widgets, idle tasks and sign-ins, and its latest events.
func extensionsDetail(th m.Theme, w *lang.Language, e *extensionsv1.Extension, held extensionsShown, widgets []*extensionsv1.Widget,
	events []*extensionsv1.ExtensionEvent) m.Node {
	format := ""
	if e.GetPortable() {
		format = w.T("Agent Plugins manifest")
	}
	facts := kit.Facts([]kit.Fact{
		{Name: w.T("State"), Value: e.GetStandingLabel(), Tone: extensionsTone(e.GetSeverity())},
		{Name: w.T("Cannot load"), Value: e.GetProblem(), Tone: core.ToneError},
		{Name: w.T("Stopped"), Value: e.GetFailed(), Tone: core.ToneError},
		{Name: w.T("Needs values"), Value: strings.Join(e.GetMissing(), ", "), Tone: core.ToneWarn},
		{Name: w.As("noun", "Update"), Value: extensionsMove(w, e.GetUpdate().GetFrom(), e.GetUpdate().GetTo())},
		{Name: w.T("Name"), Value: e.GetName(), Code: true},
		{Name: w.T("Version"), Value: e.GetVersion()},
		{Name: w.T("Runs as"), Value: extensionsRuntime(w, e.GetRuntime())},
		{Name: w.T("Comes from"), Value: extensionsSource(w, e.GetSource())},
		{Name: w.T("Address"), Value: e.GetUrl(), Code: true},
		{Name: w.T("Ref"), Value: e.GetRef(), Code: true},
		{Name: w.T("Commit"), Value: extensionsCommit(e.GetCommit()), Code: true},
		{Name: w.T("Installed"), Value: extensionsWhen(w, e.GetInstalled())},
		{Name: w.T("Updated"), Value: extensionsWhen(w, e.GetUpdated())},
		{Name: w.T("Author"), Value: e.GetAuthor()},
		{Name: w.T("Website"), Value: e.GetHomepage(), Code: true},
		{Name: w.T("License"), Value: e.GetLicense()},
		{Name: w.T("Tags"), Value: strings.Join(e.GetTags(), ", ")},
		{Name: w.T("Works with"), Value: strings.Join(e.GetWorks(), ", ")},
		{Name: w.T("Packs"), Value: strings.Join(e.GetPacks(), ", ")},
		{Name: w.T("Format"), Value: format},
		{Name: w.T("Settings"), Value: e.GetSettings(), Code: true},
	})
	var adds []string
	for _, group := range e.GetAdds() {
		names := slices.Clone(group.GetNames())
		if group.GetSlash() {
			for n, name := range names {
				names[n] = "/" + name
			}
		}
		adds = append(adds, group.GetNoun()+": "+strings.Join(names, ", "))
	}
	var shows []string
	for _, widget := range widgets {
		if widget.GetExtension() != e.GetName() {
			continue
		}
		spec := widget.GetSpec()
		shows = append(shows, strings.TrimSpace("/"+spec.GetId()+" "+spec.GetUsage())+": "+cmp.Or(spec.GetHelp(), w.T("No description")))
	}
	var idle []string
	for _, task := range held.idle {
		line := task.GetTask() + ": " + cmp.Or(task.GetAbout(), task.GetSummary())
		if task.GetPaused() {
			line += " (" + w.T("paused") + ")"
		}
		idle = append(idle, line)
	}
	var signIns []string
	for _, signIn := range held.signIns {
		signIns = append(signIns, signIn.GetId()+": "+extensionsSignInState(w, signIn.GetState()))
	}
	var said []string
	for n := len(events) - 1; n >= 0 && len(said) < 5; n-- {
		if events[n].GetExtension() == e.GetName() {
			line := events[n].GetEvent()
			if when := kit.Since(w, memoryAt(events[n].GetAt())); when != "" {
				line += ", " + when
			}
			said = append(said, line)
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(e.GetTitle(), e.GetName()), e.GetDescription()),
		facts,
		kit.Part(th, w.T("Adds"), kit.Items(th, core.ToneInfo, adds...)),
		kit.Part(th, w.T("Permissions"), kit.Items(th, core.ToneWarn, e.GetGrants()...)),
		kit.Part(th, w.T("Widgets"), kit.Items(th, core.ToneInfo, shows...)),
		kit.Part(th, w.T("Idle tasks"), kit.Items(th, core.ToneInfo, idle...)),
		kit.Part(th, w.T("Sign-ins"), kit.Items(th, core.ToneInfo, signIns...)),
		kit.Part(th, w.T("Recent events"), kit.Items(th, core.ToneInfo, said...)),
	)
}

// actions returns what the user can do with the installed extension e, given the sign-ins declared and the widgets the profile has.
func (d extensionsDo) actions(e *extensionsv1.Extension, declared []*extensionsv1.ExtensionSignIn, widgets []*extensionsv1.Widget) []kit.Action {
	w := d.w
	name, title := e.GetName(), cmp.Or(e.GetTitle(), e.GetName())
	var signIns []*extensionsv1.ExtensionSignIn
	for _, signIn := range declared {
		if signIn.GetExtension() == name {
			signIns = append(signIns, signIn)
		}
	}
	var commands []string
	for _, group := range e.GetAdds() {
		if group.GetSlash() {
			commands = append(commands, group.GetNames()...)
		}
	}
	var served []*extensionsv1.Widget
	for _, widget := range widgets {
		if widget.GetExtension() == name {
			served = append(served, widget)
		}
	}
	turn := w.T("turn on")
	if e.GetOn() {
		turn = w.T("turn off")
	}
	return []kit.Action{
		{Key: "enter", Title: w.T("extension settings"), Main: e.GetUpdate() == nil, Off: off(e.GetSettings() == "", w.T("This extension has no settings.")),
			Run: func() { d.nav.Setting(e.GetSettings()) }},
		{Key: "space", Title: turn, Run: func() { d.turn(name, title, !e.GetOn()) }},
		{Key: "u", Title: w.T("update"), Main: e.GetUpdate() != nil, Run: func() { d.update(name) }},
		{Key: "t", Title: w.T("verify"), Run: func() { d.verify(name, title) }},
		{Key: "x", Title: w.T("restart"), Off: off(!e.GetRunning(), w.T("The extension does not run a program right now.")),
			Run: func() { d.restart(name, title) }},
		{Key: "a", Title: w.T("sign in"), Off: off(len(signIns) == 0, w.T("This extension does not declare a sign-in.")),
			Run: func() {
				if len(signIns) == 1 {
					d.signIn(name, signIns[0].GetId())
					return
				}
				d.show(extensionsSignIns, name)
			}},
		{Key: "m", Title: w.T("commands"), Off: off(len(commands) == 0, w.T("This extension does not add a slash command.")),
			Run: func() { d.commands(title, commands) }},
		{Key: "w", Title: w.T("widgets"), Off: off(len(served) == 0, w.T("This extension does not serve a widget.")),
			Run: func() { d.nav.Open("widgets", name) }},
		{Key: "T", Title: w.T("tools"), Run: func() { d.nav.Open("tools", name) }},
		{Key: "o", Title: w.T("log"), Run: func() {
			d.nav.Ask(func(close func()) m.Node {
				return extensionsLog(extensionsLogProps{name: name, title: title, close: close})
			})
		}},
		{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { d.remove(name, title, false) }},
		{Key: "D", Title: w.T("remove with its data"), Danger: true, Run: func() { d.remove(name, title, true) }},
	}
}

// turn turns the extension name on or off, and tells what it does once it is on.
func (d extensionsDo) turn(name, title string, on bool) {
	var answer *extensionsv1.TurnResponse
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
		var err error
		answer, err = d.service(conn).Turn(ctx, &extensionsv1.TurnRequest{Profile: d.profile, Name: name, On: on, RequestId: uuid.NewString()})
		return err
	}, func() {
		if !on {
			d.app.Notify(core.Note{Tone: core.ToneInfo, Title: d.w.T("Extensions"), Text: d.w.T("%s is off.", title), Key: "extension:" + name})
			return
		}
		d.activated(title, answer.GetActivation())
	})
}

// activated tells the user what the extension title does once it loaded, or why it did not load.
func (d extensionsDo) activated(title string, a *extensionsv1.Activation) {
	switch {
	case a.GetFailed() != "":
		d.app.Notify(core.Note{Tone: core.ToneError, Title: d.w.T("Extensions"), Text: a.GetFailed(), Key: "extension:" + a.GetName()})
	case a.GetNotice() != "":
		d.app.Notify(core.Note{Tone: core.ToneGood, Title: d.w.T("Extensions"), Text: a.GetNotice(), Key: "extension:" + a.GetName()})
	default:
		d.app.Notify(core.Note{Tone: core.ToneGood, Title: d.w.T("Extensions"), Text: d.w.T("%s is on.", title), Key: "extension:" + a.GetName()})
	}
}

// verify compares the extension's files with its installed checksums and tells the user the verdict.
func (d extensionsDo) verify(name, title string) {
	var answer *extensionsv1.VerifyResponse
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
		var err error
		answer, err = d.service(conn).Verify(ctx, &extensionsv1.VerifyRequest{Profile: d.profile, Name: name})
		return err
	}, func() {
		if answer.GetOk() {
			d.app.Notify(core.Note{Tone: core.ToneGood, Title: d.w.T("Extensions"), Text: d.w.T("%s matches its installed checksums.", title)})
			return
		}
		d.app.Notify(core.Note{Tone: core.ToneError, Title: d.w.T("Extensions"),
			Text: cmp.Or(answer.GetReason(), d.w.T("%s changed since it was installed.", title))})
	})
}

// restart starts the extension's program again.
func (d extensionsDo) restart(name, title string) {
	d.run.Do(d.w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
		_, err := d.service(conn).Restart(ctx, &extensionsv1.RestartRequest{Profile: d.profile, Name: name, RequestId: uuid.NewString()})
		return err
	}, func() {
		d.app.Notify(core.Note{Tone: core.ToneGood, Title: d.w.T("Extensions"), Text: d.w.T("%s started again.", title)})
	})
}

// remove asks before it uninstalls the extension name, and with purge deletes its data and settings too.
func (d extensionsDo) remove(name, title string, purge bool) {
	w := d.w
	about := w.T("Its tools, commands and widgets go away. Its data and settings stay, so installing it again picks them up.")
	action := w.T("Remove")
	if purge {
		about = w.T("Its tools, commands and widgets go away, and its data and settings are deleted with it.")
		action = w.T("Remove and delete")
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", title), About: about, Action: action, Danger: true, Close: close,
			Run: func(ctx context.Context) error {
				_, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.RemoveResponse, error) {
					return d.service(conn).Remove(ctx, &extensionsv1.RemoveRequest{Profile: d.profile, Name: name, Purge: purge,
						RequestId: uuid.NewString()})
				})
				if err == nil {
					d.reread()
				}
				return err
			}})
	})
}

// commands lets the user pick one of the slash commands the extension title adds, and puts it in the message field to complete and send.
func (d extensionsDo) commands(title string, names []string) {
	options := make([]kit.Option, 0, len(names))
	for _, name := range names {
		options = append(options, kit.Option{Value: name, Title: "/" + name})
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: d.w.T("%s commands", title), Options: options, Close: close,
			Submit: func(_ context.Context, name string) error {
				d.nav.Compose("/" + name + " ")
				return nil
			}})
	})
}

// extensionsTone returns the tone for a severity the server sends.
func extensionsTone(severity extensionsv1.Severity) core.Tone {
	switch severity {
	case extensionsv1.Severity_SEVERITY_FINE:
		return core.ToneGood
	case extensionsv1.Severity_SEVERITY_HEED:
		return core.ToneWarn
	case extensionsv1.Severity_SEVERITY_BROKEN:
		return core.ToneError
	}
	return core.ToneInfo
}

// extensionsRuntime says how an extension runs, by its runtime.
func extensionsRuntime(w *lang.Language, runtime string) string {
	switch runtime {
	case "program":
		return w.T("A program")
	case "wasm":
		return w.T("WebAssembly")
	case "":
		return w.T("Files only")
	}
	return runtime
}

// extensionsSource says where an extension came from, by its source kind.
func extensionsSource(w *lang.Language, source string) string {
	switch source {
	case "catalog":
		return w.T("The catalog")
	case "git":
		return w.T("A git repository")
	case "folder":
		return w.T("A folder")
	}
	return source
}

// extensionsCommit returns the short form of a commit hash.
func extensionsCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// extensionsMove says what an update moves from and to, and nothing when there is none.
func extensionsMove(w *lang.Language, from, to string) string {
	if from == "" && to == "" {
		return ""
	}
	return w.As("change", "%s to %s", cmp.Or(extensionsCommit(from), "?"), cmp.Or(extensionsCommit(to), "?"))
}

// extensionsWhen returns the moment at in the window's language, and an empty string when the server left it out.
func extensionsWhen(w *lang.Language, at *timestamppb.Timestamp) string {
	if !at.IsValid() || at.GetSeconds() == 0 {
		return ""
	}
	return w.When(kit.At(at))
}

// extensionsLocal returns the folder text names on this computer, with a leading ~ for the home folder and a relative path read from
// folder, and reports whether such a folder exists.
func extensionsLocal(folder, text string) (string, bool) {
	path := strings.TrimSpace(text)
	if path == "" {
		return "", false
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		path = filepath.Join(home, path[1:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(folder, path)
	}
	info, err := os.Stat(path)
	return filepath.Clean(path), err == nil && info.IsDir()
}
