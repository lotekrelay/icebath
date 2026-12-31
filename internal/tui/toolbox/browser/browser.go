// Package browser is the Browser page of the Toolbox: where the agent's browser runs, the browser of the person it is connected to, and
// what it fills into web pages for them.
package browser

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "browser", Title: "Browser", Aliases: []string{"autofill", "vault", "passwords", "chrome", "web pages"},
		Targets: []string{"vault"},
		Areas:   []string{"browser", "vault", "auxiliary.camofox_vision"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

const (
	main  = "main"
	vault = "vault"
)

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Browser", kit.UseTabs(c, v, main, func(v shell.Visit) string {
		if v.Target == vault || strings.HasPrefix(v.Argument, vault) || strings.HasPrefix(v.Argument, "autofill") {
			return vault
		}
		return main
	}),
		ui.Part{ID: main, Label: "Browser", Content: kit.Tab(main, places())},
		ui.Part{ID: vault, Label: "Autofill", Content: kit.Tab(vault, autofill())},
		settingsform.Part("browser", v))
})

// placeSetting is the setting that a Service's name goes into (browser.v1.Service.name).
const placeSetting = "browser.cloud_provider"

// automatic is the value of the setting that leaves the place to the server: a cloud service that is set up, or else this computer.
const automatic = "auto"

// chromium is the name of the program the agent's own browser is (PackageService).
const chromium = "chromium"

// row is a line of the page: the connection, a place the browser can run, the program it runs, or a browser of the person.
type row struct {
	key, group string
	place      *browserv1.Service
	program    *browserv1.Program
	profiles   []*browserv1.OwnProfile // Of the default browser.
}

const (
	connection = "connection"
	own        = "program"
	unread     = "unread"
)

// steps is what a connection said so far.
type steps []*browserv1.Progress

// closing is a browser of the person to close.
type closing struct{ key, title string }

var places = component.View(func(c *state.Ctx) element.Node {
	l, nav := state.Use(c, link.Current), state.Use(c, shell.Current)
	asking, ask := state.UseState(c, false)
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*browserv1.StatusResponse, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Status(ctx, &browserv1.StatusRequest{})
	})
	// The place is the server's own while nobody chose one, so it is not offered to leave it to the server then.
	saved := link.Load(c, func(ctx context.Context, conn link.Conn) (bool, error) {
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: placeSetting})
		return got.GetSetting().GetSource() != configv1.Source_SOURCE_DEFAULT, err
	})
	services := link.Load(c, func(ctx context.Context, conn link.Conn) (*browserv1.ServicesResponse, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Services(ctx, &browserv1.ServicesRequest{})
	})
	installed := link.Load(c, func(ctx context.Context, conn link.Conn) (*browserv1.InstalledResponse, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Installed(ctx, &browserv1.InstalledRequest{})
	})
	program := kit.UseProgram(c, chromium, services.Reload)

	connect := link.Task(c, link.Job[string, steps]{Name: "Connect a browser", Inline: true,
		Done: func(string, link.Outcome) { status.Reload(); services.Reload() },
		Run: link.Drain(func(ctx context.Context, conn link.Conn, address string) (icebath.Stream[browserv1.ConnectEvent], error) {
			return browserv1connect.NewBrowserServiceClient(conn).Connect(ctx, &browserv1.ConnectRequest{Url: address})
		}, connecting)})
	disconnect := link.Do(c, link.Act[struct{}]{Name: "Disconnect the browser",
		Done: func(struct{}, link.Outcome) { connect.Clear(); status.Reload(); services.Reload() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := browserv1connect.NewBrowserServiceClient(conn).Disconnect(ctx, &browserv1.DisconnectRequest{})
			out := link.Did(done.GetNote())
			if done.GetHeld() {
				out.Tone = link.Warned
			}
			return out, err
		}})
	choose := link.Do(c, link.Act[string]{Name: "Choose where the browser runs",
		Done: func(string, link.Outcome) { saved.Reload(); services.Reload(); status.Reload() },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: placeSetting, Value: strconv.Quote(name), Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})
	shut := link.Do(c, link.Act[closing]{Name: "Close the browser",
		Ask: func(b closing) *link.Question {
			return &link.Question{Title: "Close " + b.title + " on the server's computer?", Danger: true, Yes: "Close " + b.title,
				Text: "Every window of " + b.title + " that uses your own profile closes, and what you have not saved in its tabs is lost. The agent can then copy your profile and its sign-ins."}
		},
		Done: func(closing, link.Outcome) { installed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, b closing) (link.Outcome, error) {
			done, err := browserv1connect.NewBrowserServiceClient(conn).CloseProfile(ctx, &browserv1.CloseProfileRequest{Browser: b.key, RequestId: rand.Text()})
			return link.Judge(done.GetClosed(), done.GetMessage(), ""), err
		}})

	var form element.Node
	if asking {
		form = kit.Ask(kit.AskProps[string]{Title: "Connect a browser", Yes: "Connect", Shut: func() { ask(false) },
			About: "The agent then browses in that browser, with every site you are signed in to there. Leave the address empty to use the one that already " +
				"listens for a debugger on the server's computer, or to start one when none does.",
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Entry{Label: "Address", Example: "http://127.0.0.1:9222", Hint: "Where the browser takes a debugger", First: true}.In(value)
			},
			Send: func(_ context.Context, address string) error { connect.Run(strings.TrimSpace(address)); return nil }})
	}

	return element.Fragment(form, ui.Show(services, func(all *browserv1.ServicesResponse) element.Node {
		var page []ui.Command
		if by, _ := saved.Value(); by && all.GetChosen() != "" {
			page = append(page, ui.Do("Choose the place automatically", "a", choose, automatic))
		}
		return ui.Page(bar(page), ui.Browse(ui.Browser[row]{Label: "Where the agent browses", Items: rows(all, installed), Page: page,
			Key: func(r row) string { return r.key }, Group: func(r row) string { return r.group },
			Text: func(r row) string { return r.place.GetAbout() + " " + r.program.GetPath() },
			Row: func(r row) ui.Row {
				switch {
				case r.key == connection:
					return connected(status, connect)
				case r.key == own:
					return program.Row()
				case r.key == unread:
					return ui.Row{State: ui.Off, Name: "Browsers installed there", Status: "Not listed"}
				case r.program != nil:
					return ui.Row{Name: r.program.GetTitle(), About: r.program.GetPath(), Status: profiled(len(r.profiles))}
				}
				now, _ := status.Value()
				return placed(r.place, now.GetConnected())
			},
			Commands: func(r row) []ui.Command {
				switch {
				case r.key == connection:
					return linking(status, connect, disconnect, func() { ask(true) })
				case r.key == own:
					return program.Commands("i")
				case r.program != nil:
					k := ui.Do("Close "+r.program.GetTitle(), "x", shut, closing{r.program.GetKey(), r.program.GetTitle()})
					k.Description = "So the agent can copy your profile from it"
					return []ui.Command{k}
				case r.place == nil:
					return nil
				}
				return placing(r.place, all.GetChosen(), choose, nav, l)
			},
			Detail: func(r row) element.Node {
				switch {
				case r.key == connection:
					return linked(status, connect)
				case r.key == own:
					return program.Detail()
				case r.key == unread:
					return ui.Show(installed, func(*browserv1.InstalledResponse) element.Node { return nil })
				case r.program != nil:
					return profiles(r)
				}
				return placeDetail(r.place)
			}}))
	}))
})

// bar holds the commands of the page as buttons, and nothing while there are none.
func bar(page []ui.Command) []element.Node {
	if len(page) == 0 {
		return nil
	}
	return []element.Node{ui.Buttons(false, page...)}
}

// connecting adds a step of a connection. The last event says how it went.
func connecting(_ string, now steps, event *browserv1.ConnectEvent) (steps, *link.Outcome) {
	if step := event.GetProgress(); step != nil {
		return append(slices.Clip(now), step), nil
	}
	done := event.GetConnected()
	if done == nil {
		return now, nil
	}
	if done.GetConnected() {
		out := link.Did(done.GetNote())
		return now, &out
	}
	var why []string
	for _, step := range now {
		if step.GetLevel() == "error" {
			why = append(why, step.GetMessage())
		}
	}
	out := link.Outcome{Tone: link.Broke, Said: done.GetNote(), Detail: strings.Join(why, "\n")}
	return now, &out
}

// rows lists the connection, then the places in the server's order with a chosen one that is not ready before them, then the programs.
func rows(all *browserv1.ServicesResponse, installed link.Data[*browserv1.InstalledResponse]) []row {
	items := []row{{key: connection, group: "Now"}}
	for _, s := range all.GetServices() {
		if s.GetChosen() && !s.GetReady() {
			items = append(items, row{key: "place:" + s.GetName(), group: "Chosen and not ready", place: s})
		}
	}
	for _, s := range all.GetServices() {
		if !s.GetChosen() || s.GetReady() {
			items = append(items, row{key: "place:" + s.GetName(), group: "Runs in: " + s.GetGroup(), place: s})
		}
	}
	items = append(items, row{key: own, group: "The agent's own browser"})
	const found = "Browsers on the server's computer"
	there, ok := installed.Value()
	if !ok && installed.Phase() == link.Broken {
		return append(items, row{key: unread, group: found})
	}
	for _, p := range there.GetPrograms() {
		r := row{key: "found:" + p.GetKey(), group: found, program: p}
		if p.GetTitle() == there.GetBrowser() {
			r.profiles = there.GetProfiles()
		}
		items = append(items, r)
	}
	return items
}

func profiled(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 profile"
	}
	return strconv.Itoa(n) + " profiles"
}

func connected(status link.Data[*browserv1.StatusResponse], connect link.Doing[string, steps]) ui.Row {
	r := ui.Row{Name: "Your own browser"}
	now, ok := status.Value()
	out, over := connect.Outcome()
	switch {
	case connect.Pending():
		r.State, r.Status = ui.Working, "Connecting"
	case !ok && status.Phase() == link.Loading:
		r.State, r.Status = ui.Working, "Loading"
	case !ok:
		r.State, r.Status = ui.Failed, "Unknown"
	case now.GetConnected():
		r.State, r.About, r.Status = ui.Good, now.GetUrl(), "Connected"
	case over && !out.OK():
		r.State, r.About, r.Status = ui.Failed, out.Said, "Could not connect"
	default:
		r.State, r.Status = ui.Off, "Not connected"
	}
	return r
}

func linking(status link.Data[*browserv1.StatusResponse], connect link.Doing[string, steps], disconnect link.Doing[struct{}, struct{}], ask func()) []ui.Command {
	now, _ := status.Value()
	switch {
	case connect.Pending():
		return []ui.Command{ui.Can("Stop connecting", "x", connect.Cancel)}
	case now.GetConnected():
		return []ui.Command{ui.Do("Disconnect", "x", disconnect, struct{}{}), ui.Can("Connect another", "c", ask)}
	}
	return []ui.Command{ui.Can("Connect or start one", "c", ask)}
}

func linked(status link.Data[*browserv1.StatusResponse], connect link.Doing[string, steps]) element.Node {
	var said []element.Node
	for _, step := range connect.State() {
		mark := ui.Plain
		if step.GetLevel() == "error" {
			mark = ui.Failed
		}
		said = append(said, ui.Status(mark, step.GetMessage()))
	}
	var how element.Node
	if _, over := connect.Outcome(); over || connect.Pending() {
		how = kit.Section("The last connection", append(said, ui.Outcome(connect))...)
	}
	return kit.Stack(ui.Show(status, func(now *browserv1.StatusResponse) element.Node {
		if !now.GetConnected() {
			return component.Text("The agent uses the place chosen in the list. Connect a browser of yours and it browses there, with the sites you are signed in to.", ui.Prose)
		}
		facts := []ui.Fact{{Label: "Connected at", Value: now.GetUrl(), State: ui.Good}}
		if now.GetVariable() != "" {
			facts = append(facts, ui.Fact{Label: "Set by", Value: now.GetVariable(), State: ui.Attention, Notes: []string{"This environment variable of the server wins over the saved address, so Disconnect alone does not end it."}})
		}
		return ui.Sheet(facts...)
	}), how)
}

// placed is a place the browser can run. A connected browser of the person takes the place of the chosen one.
func placed(s *browserv1.Service, connected bool) ui.Row {
	r := ui.Row{Name: kit.Plain(s.GetTitle()), About: kit.Plain(s.GetAbout()), Status: s.GetState()}
	switch {
	case s.GetChosen() && s.GetReady() && connected:
		r.Status = "Chosen"
	case s.GetChosen() && s.GetReady():
		r.State, r.Status = ui.Good, "In use"
	case s.GetChosen():
		r.State = ui.Failed
	case !s.GetReady():
		r.State = ui.Off
	}
	return r
}

func placing(s *browserv1.Service, chosen string, choose link.Doing[string, struct{}], nav shell.Nav, l *link.Link) []ui.Command {
	var all []ui.Command
	setting := s.GetSection()
	if len(s.GetKeys()) > 0 {
		setting = s.GetKeys()[0]
	}
	set := ui.Can("Set it up", "p", func() { nav.Setting(setting) })
	if setting != "" && !s.GetReady() {
		all = append(all, set)
	}
	if chosen != s.GetName() && s.GetReady() {
		all = append(all, ui.Do("Use it", "u", choose, s.GetName()))
	}
	if s.GetWatch() != "" {
		all = append(all, ui.Can("Watch it", "o", func() { l.Follow(s.GetWatch()) }))
	}
	if setting != "" && s.GetReady() {
		set.Label = "Its settings"
		all = append(all, set)
	}
	return all
}

func placeDetail(s *browserv1.Service) element.Node {
	var facts []ui.Fact
	for _, f := range []ui.Fact{{Label: "Address", Value: s.GetAddress()}, {Label: "Browser user", Value: s.GetIdentity()}, {Label: "Watch it at", Value: s.GetWatch()}, {Label: "Cost", Value: s.GetCost()}} {
		if f.Value != "" {
			f.Value = kit.Plain(f.Value)
			facts = append(facts, f)
		}
	}
	return kit.Stack(component.Text(kit.Plain(s.GetAbout()), ui.Prose), ui.Sheet(facts...))
}

func profiles(r row) element.Node {
	facts := []ui.Fact{{Label: "Program", Value: r.program.GetPath()}}
	for i, p := range r.profiles {
		f := ui.Fact{Value: kit.Plain(cmp.Or(p.GetName(), p.GetFolder())), Notes: []string{"Folder " + kit.Plain(p.GetFolder())}}
		if i == 0 {
			f.Label = "Your profiles"
		}
		if p.GetLast() {
			f.Notes = append(f.Notes, "Used last")
		}
		facts = append(facts, f)
	}
	return ui.Sheet(facts...)
}
