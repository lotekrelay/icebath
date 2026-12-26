package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	browserv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The picker kinds of the browser settings this view picks (contract section 3.4): where the agent's browser runs, the program it
// starts, and the browser profile it copies from the user's own browser.
const (
	browserPlace   = "browser place"
	browserProgram = "browser program"
	browserProfile = "browser profile"
)

// The browser view's tabs.
const (
	browserTabPlaces = "places"
	browserTabYours  = "yours"
)

// browserSection is the settings section of the agent's browser.
const browserSection = "browser"

// browserUsual is the picker value that stands for the default browser on the host, which CloseProfile takes as no key.
const browserUsual = "\x00"

// browserView shows where the agent's browser runs and whether it browses in the user's own browser, and changes both.
func browserView() View {
	return View{
		Target: "browser", Title: "Browser", About: "Where the agent's browser runs, and its connection to your own browser", Group: GroupWorkspace,
		Words:  "chromium chrome cdp cloud browser profile sign-ins devtools",
		Render: func(open Open) m.Node { return browserPage(open) },
	}
}

// browserChoiceProps are what the picker for one browser setting needs.
type browserChoiceProps struct {
	// profile is the profile the setting belongs to, and the window's own profile when it is empty
	profile string
	// setting is the setting the picker sets
	setting *configv1.Setting
	// saved hears that a choice was saved
	saved func()
	// close closes the picker
	close func()
}

// browserChoice lets the user pick a value of one setting from the choices ConfigService.Options gives for it, and saves the choice
// with the settings it sets beside it in one write.
var browserChoice = m.Component(func(c *m.Ctx, p browserChoiceProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	key := p.setting.GetKey()
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: p.profile, Key: key})
	}, nil, key, p.profile)
	options := make([]kit.Option, 0, len(listed.Value.GetOptions()))
	beside := map[string]map[string]string{}
	current := ""
	for _, option := range listed.Value.GetOptions() {
		options = append(options, kit.Option{Value: option.GetValue(), Title: cmp.Or(option.GetTitle(), option.GetValue()),
			About: kit.OneLine(option.GetDescription()), Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
		beside[option.GetValue()] = option.GetSets()
		if option.GetCurrent() {
			current = option.GetValue()
		}
	}
	return kit.Pick(kit.PickProps{
		Title: cmp.Or(p.setting.GetTitle(), key), Options: options, Current: current, Custom: listed.Value.GetAllowCustom(),
		Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, About: listed.Value.GetNote(), Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			encoded, err := icebath.EncodeValue(value)
			if err != nil {
				return err
			}
			values := []*configv1.KeyValue{{Key: key, Value: encoded}}
			sets := beside[value]
			for _, other := range slices.Sorted(maps.Keys(sets)) {
				values = append(values, &configv1.KeyValue{Key: other, Value: sets[other]})
			}
			saved, err := core.Call(app, func(_ context.Context, conn core.Conn) (*configv1.SetAllResponse, error) {
				return configv1connect.NewConfigServiceClient(conn).SetAll(ctx, &configv1.SetAllRequest{Profile: p.profile, Values: values})
			})
			if err != nil {
				return err
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Browser"), Text: cmp.Or(saved.GetNote(), w.T("Saved.")), Key: "browser"})
			if p.saved != nil {
				p.saved()
			}
			return nil
		},
	})
})

// browserPage draws every place where the agent's browser can run, with the place in use marked, and the agent's connection to the
// user's own browser, with the program and the profile it uses. The argument narrows it like the argument to /browser: an "@profile"
// first, then a place to choose, or connect, disconnect or close-profile and the words each takes.
var browserPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	profile, rest := desktopSplit(open.Argument)
	verb, given, _ := strings.Cut(rest, " ")
	verb, given = strings.ToLower(strings.TrimSpace(verb)), strings.TrimSpace(given)
	first := browserTabPlaces
	switch verb {
	case "status", "connect", "disconnect", "close-profile":
		first = browserTabYours
	}
	tab, setTab := m.UseState(c, first)
	turn, setTurn := m.UseUpdater(c, 0)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*browserv1.StatusResponse, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Status(ctx, &browserv1.StatusRequest{Profile: profile})
	}, nil, profile, turn)
	services := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*browserv1.ServicesResponse, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Services(ctx, &browserv1.ServicesRequest{Profile: profile})
	}, nil, profile, turn)
	installed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*browserv1.InstalledResponse, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Installed(ctx, &browserv1.InstalledRequest{})
	}, nil)
	picked := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (map[string]*configv1.Setting, error) {
		listed, err := configv1connect.NewConfigServiceClient(conn).List(ctx, &configv1.ListRequest{Profile: profile, Bare: true})
		if err != nil {
			return nil, err
		}
		found := map[string]*configv1.Setting{}
		for _, setting := range listed.GetSettings() {
			kind, _, _ := strings.Cut(setting.GetPicks(), ":")
			switch kind {
			case browserPlace, browserProgram, browserProfile:
				if found[kind] == nil {
					found[kind] = setting
				}
			}
		}
		return found, nil
	}, nil, profile, turn)
	keys := make([]string, 0, 3)
	for _, kind := range []string{browserPlace, browserProgram, browserProfile} {
		if setting := picked.Value[kind]; setting != nil {
			keys = append(keys, setting.GetKey())
		}
	}
	// The view follows the settings it shows, so a change from another window or a file edit shows here too.
	kit.UseFollow(c, func(ctx context.Context, app *core.App, _ func(int)) func() {
		client := app.Client()
		if client == nil || len(keys) == 0 {
			return nil
		}
		watched := slices.Clone(keys)
		go func() {
			opened := false
			_ = client.FollowSettings(ctx, profile, watched, func([]icebath.Change) {
				if !opened {
					opened = true
					return
				}
				setTurn(func(n int) int { return n + 1 })
			})
		}()
		return nil
	}, strings.Join(keys, "\n"), profile)

	local := link.Reach.Server == "" || link.Reach.Local
	elsewhere := w.T("Only an icebath client on the host reaches the browsers there.")
	again := func() {
		setTurn(func(n int) int { return n + 1 })
		installed.Reload()
	}
	// pick opens the picker for the setting kind names.
	pick := func(kind string) {
		setting := picked.Value[kind]
		if setting == nil {
			return
		}
		nav.Ask(func(close func()) m.Node {
			return browserChoice(browserChoiceProps{profile: profile, setting: setting, saved: again, close: close})
		})
	}
	// pickOff says why the setting kind names cannot be picked right now, and nothing when it can.
	pickOff := func(kind string) string {
		setting := picked.Value[kind]
		switch {
		case !picked.Ready:
			return w.T("The settings are still being read.")
		case setting == nil:
			return w.T("This server has no setting for it.")
		}
		return setting.GetLocked()
	}
	connect := func(address string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Connect your browser"), Value: address, Action: w.T("Connect"), Close: close,
				Hint: w.T("The local debugging port"),
				About: w.T("The agent then browses in your browser, with every site you are signed in to. Type the address your browser " +
					"listens at for debugging, or leave it blank for the local debugging port. icebath starts the browser when it does not run."),
				Submit: func(_ context.Context, typed string) error {
					typed = strings.TrimSpace(typed)
					nav.Ask(func(done func()) m.Node {
						return kit.Task(kit.TaskProps{Title: w.T("Connect your browser"), Close: func() { again(); done() }, Done: again,
							Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
								stream, err := browserv1connect.NewBrowserServiceClient(conn).Connect(ctx, &browserv1.ConnectRequest{Profile: profile,
									Url: typed})
								if err != nil {
									return "", err
								}
								defer stream.Close()
								for {
									event, err := stream.Receive()
									if errors.Is(err, io.EOF) {
										return "", lang.Errorf("The connection ended before it said how it went.")
									}
									if err != nil {
										return "", err
									}
									if step := event.GetProgress(); step != nil {
										if step.GetLevel() == "error" {
											tell(w.T("Problem: %s", step.GetMessage()))
										} else {
											tell(step.GetMessage())
										}
									}
									if ended := event.GetConnected(); ended != nil {
										if !ended.GetConnected() {
											return "", errors.New(cmp.Or(ended.GetNote(), w.T("The browser is not connected.")))
										}
										return ended.GetNote(), nil
									}
								}
							}})
					})
					return nil
				}})
		})
	}
	disconnect := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Disconnect your browser?"), Action: w.T("Disconnect"), Close: close,
				Detail: status.Value.GetUrl(),
				About:  w.T("The agent stops browsing in your browser, and the saved address is cleared. Your browser keeps running."),
				Run: func(ctx context.Context) error {
					left, err := core.Call(app, func(_ context.Context, conn core.Conn) (*browserv1.DisconnectResponse, error) {
						return browserv1connect.NewBrowserServiceClient(conn).Disconnect(ctx, &browserv1.DisconnectRequest{Profile: profile})
					})
					if err != nil {
						return err
					}
					again()
					tone := core.ToneGood
					if left.GetHeld() {
						tone = core.ToneWarn
					}
					app.Notify(core.Note{Tone: tone, Title: w.T("Browser"), Text: left.GetNote(), Key: "browser"})
					return nil
				}})
		})
	}
	closeBrowser := func(key, title string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Close %s?", title), Danger: true, Action: w.T("Close it"), Close: close,
				About: w.T("Its windows close on the host, and tabs it did not save are lost. The agent can then copy its " +
					"profile and sign-ins."),
				Run: func(ctx context.Context) error {
					closed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*browserv1.CloseProfileResponse, error) {
						return browserv1connect.NewBrowserServiceClient(conn).CloseProfile(ctx, &browserv1.CloseProfileRequest{Profile: profile,
							Browser: key, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					tone := core.ToneGood
					if !closed.GetClosed() {
						tone = core.ToneWarn
					}
					app.Notify(core.Note{Tone: tone, Title: w.T("Browser"), Text: closed.GetMessage(), Key: "browser"})
					return nil
				}})
		})
	}
	// closeOne asks which of the browsers on the host to close, the default browser first, and then whether to close it.
	closeOne := func(named string) {
		programs := installed.Value.GetPrograms()
		usual := cmp.Or(installed.Value.GetBrowser(), w.T("Your default browser"))
		if named != "" {
			title := named
			for _, program := range programs {
				if program.GetKey() == named {
					title = cmp.Or(program.GetTitle(), named)
				}
			}
			closeBrowser(named, title)
			return
		}
		if len(programs) == 0 {
			closeBrowser("", usual)
			return
		}
		options := []kit.Option{{Value: browserUsual, Title: usual, Badge: w.T("default")}}
		titles := map[string]string{browserUsual: usual}
		for _, program := range programs {
			if program.GetKey() == "" {
				continue
			}
			titles[program.GetKey()] = cmp.Or(program.GetTitle(), program.GetKey())
			options = append(options, kit.Option{Value: program.GetKey(), Title: cmp.Or(program.GetTitle(), program.GetKey()),
				About: kit.Tilde(program.GetPath())})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Close which browser?"), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					key := value
					if key == browserUsual {
						key = ""
					}
					closeBrowser(key, titles[value])
					return nil
				}})
		})
	}

	// The connect and close-profile verbs open their dialog once, filled in from the rest of the argument.
	asked := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if asked.Current || !local {
			return nil
		}
		switch {
		case verb == "connect":
			asked.Current = true
			connect(given)
		case verb == "close-profile" && installed.Ready:
			asked.Current = true
			closeOne(given)
		}
		return nil
	}, installed.Ready, local)

	listed := services.Value
	// The settings choose the place in use, and while they choose no place, the agent picks a place automatically.
	chosenTitle := ""
	for _, service := range listed.GetServices() {
		if service.GetChosen() {
			chosenTitle = cmp.Or(service.GetTitle(), service.GetName())
		}
	}
	note := w.T("runs on %s", chosenTitle)
	switch {
	case chosenTitle == "":
		chosenTitle, note = w.T("Picked by the agent"), w.T("the agent picks where it runs")
	case listed.GetChosen() == "":
		note = w.T("runs on %s, picked by the agent", chosenTitle)
		chosenTitle = w.T("%s, picked by the agent", chosenTitle)
	}
	if status.Value.GetConnected() {
		note = w.T("browses in your browser")
	}
	if profile != "" {
		note = strings.TrimSpace(w.T("profile %s", profile) + "  " + note)
	}
	page := kit.PageProps{
		Title: w.T("Browser"), Note: note, Close: open.Close, Tab: tab, OnTab: setTab,
		Busy: run.Busy || ((status.Loading || services.Loading) && status.Ready && services.Ready),
		Tabs: []kit.Tab{
			{ID: browserTabPlaces, Title: w.T("Where it runs"), Count: len(listed.GetServices())},
			{ID: browserTabYours, Title: w.T("Your browser")},
		},
	}

	if tab == browserTabPlaces {
		place := picked.Value[browserPlace]
		page.Actions = []kit.Action{
			{Key: "p", Title: w.T("pick place"), Run: func() { pick(browserPlace) }, Off: pickOff(browserPlace)},
			{Key: "R", Title: w.T("refresh"), Run: again},
		}
		choose := ""
		if verb != "status" && verb != "services" {
			choose = verb
		}
		return kit.Browse(kit.BrowseProps[*browserv1.Service]{
			Page:   page,
			ID:     "browser-places",
			Items:  listed.GetServices(),
			Choose: choose,
			Empty: kit.EmptyProps{Loading: !services.Ready && services.Problem == "", Problem: services.Problem, Title: w.T("No places"),
				About: w.T("The agent's browser runs on the host or in a cloud browser, and this server knows neither.")},
			Row: func(service *browserv1.Service) kit.Row {
				row := kit.Row{Key: service.GetName(), Title: cmp.Or(service.GetTitle(), service.GetName()), Note: kit.OneLine(service.GetState()),
					Tone: core.ToneGood, Group: w.Capital(service.GetGroup()), Find: service.GetName() + " " + service.GetAbout()}
				if !service.GetReady() {
					row.Tone, row.Dim = core.ToneWarn, true
				}
				if service.GetChosen() {
					row.Badge = w.T("in use")
				}
				return row
			},
			Detail: func(service *browserv1.Service) m.Node {
				tone := core.ToneGood
				if !service.GetReady() {
					tone = core.ToneWarn
				}
				how := ""
				switch {
				case service.GetChosen() && listed.GetChosen() == "":
					how = w.T("The agent picked it automatically, since no place is chosen.")
				case service.GetChosen():
					how = w.T("Chosen in the settings.")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(service.GetTitle(), service.GetName()), service.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: service.GetState(), Tone: tone},
						{Name: w.T("In use"), Value: how},
						{Name: w.T("Name"), Value: service.GetName(), Code: true},
						{Name: w.T("Watch at"), Value: service.GetWatch(), Code: true},
						{Name: w.T("Settings"), Value: service.GetSection(), Code: true},
					}),
					kit.Part(th, w.T("Cost"), kit.Quiet(th, service.GetCost())),
					kit.Part(th, w.T("Other settings it reads"), kit.Items(th, core.ToneInfo, service.GetKeys()...)),
				)
			},
			Actions: func(service *browserv1.Service) []kit.Action {
				name, section, watch, others := service.GetName(), service.GetSection(), service.GetWatch(), service.GetKeys()
				useOff := pickOff(browserPlace)
				if useOff == "" && listed.GetChosen() == name {
					useOff = w.T("The agent's browser runs here already.")
				}
				acts := []kit.Action{
					{Key: "enter", Title: w.T("use"), Main: true, Off: useOff, Run: func() {
						run.Do(w.T("Browser"), func(ctx context.Context, conn core.Conn) error {
							encoded, err := icebath.EncodeValue(name)
							if err != nil {
								return err
							}
							saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: place.GetKey(),
								Value: encoded, Profile: profile})
							if err != nil {
								return err
							}
							if said := saved.GetNote(); said != "" {
								app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Browser"), Text: said, Key: "browser"})
							}
							return nil
						}, again)
					}},
				}
				// A place offers to be watched only when it has a link to watch, and its settings are its own section or the browser section.
				if watch != "" {
					acts = append(acts, kit.Action{Key: "o", Title: w.T("watch"), Run: func() { nav.Link(watch) }})
				}
				acts = append(acts, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(cmp.Or(section, browserSection)) }})
				if len(others) > 0 {
					acts = append(acts, kit.Action{Key: "e", Title: w.T("other settings"), Run: func() {
						if len(others) == 1 {
							nav.Setting(others[0])
							return
						}
						options := make([]kit.Option, 0, len(others))
						for _, key := range others {
							options = append(options, kit.Option{Value: key, Title: key})
						}
						nav.Ask(func(close func()) m.Node {
							return kit.Pick(kit.PickProps{Title: w.T("Settings for %s", cmp.Or(service.GetTitle(), name)), Options: options,
								Close: close,
								Submit: func(_ context.Context, key string) error {
									nav.Setting(key)
									return nil
								}})
						})
					}})
				}
				return acts
			},
		})
	}

	// The tab for the user's own browser reports the connection, the program and profile the agent uses, and the browsers on the
	// host.
	st := status.Value
	connected := st.GetConnected()
	toggle := kit.Action{Key: "space", Title: w.T("connect"), Main: true, Run: func() { connect("") }, Off: off(!local, elsewhere)}
	if connected {
		toggle = kit.Action{Key: "space", Title: w.T("disconnect"), Main: true, Run: disconnect}
	}
	page.Actions = []kit.Action{
		toggle,
		{Key: "b", Title: w.T("program"), Run: func() { pick(browserProgram) }, Off: pickOff(browserProgram)},
		{Key: "p", Title: w.T("profile"), Run: func() { pick(browserProfile) }, Off: pickOff(browserProfile)},
		{Key: "x", Title: w.T("close your browser"), Danger: true, Run: func() { closeOne("") }, Off: off(!local, elsewhere)},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(browserSection) }},
		{Key: "R", Title: w.T("refresh"), Run: again},
	}
	if !status.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "", Problem: status.Problem}))
	}
	heading, about := w.T("The agent uses its own browser"), w.T("Connect your own browser to let the agent use your sign-ins.")
	if connected {
		heading, about = w.T("The agent browses in your browser"), w.T("It uses every site you are signed in to there.")
	}
	held := ""
	if variable := st.GetVariable(); variable != "" {
		held = w.T("The environment variable %s", variable)
	}
	// setting draws the value of the setting kind names under its part's title, why it cannot change when it cannot, and what it does.
	setting := func(kind string) m.Node {
		one := picked.Value[kind]
		if one == nil {
			return nil
		}
		var locked m.Node
		if why := one.GetLocked(); why != "" {
			locked = m.Text(kit.Clean(why), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord))
		}
		return m.Col(m.Props{Style: m.NewStyle().WPct(100)},
			m.Text(kit.OneLine(cmp.Or(one.GetShown(), one.GetDefaultShown(), w.T("Not set"))), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
			locked,
			kit.Quiet(th, strings.TrimSpace(one.GetDescription()+" "+one.GetHelp())),
		)
	}
	var browsers []string
	for _, program := range installed.Value.GetPrograms() {
		browsers = append(browsers, strings.TrimSpace(cmp.Or(program.GetTitle(), program.GetKey())+"  "+kit.Tilde(program.GetPath())))
	}
	var profiles []string
	for _, own := range installed.Value.GetProfiles() {
		line := cmp.Or(own.GetName(), own.GetFolder())
		if own.GetName() != "" && own.GetFolder() != own.GetName() {
			line += "  " + own.GetFolder()
		}
		if own.GetLast() {
			line += "  " + w.T("used last")
		}
		profiles = append(profiles, line)
	}
	var found m.Node
	switch {
	case installed.Problem != "":
		found = kit.Quiet(th, installed.Problem)
	case installed.Ready && len(browsers) == 0:
		found = kit.Quiet(th, w.T("No browser was found on the host."))
	default:
		found = kit.Items(th, core.ToneInfo, browsers...)
	}
	runs := w.T("Runs on")
	if connected {
		runs = w.T("Its own browser")
	}
	return kit.Page(page, kit.Scroll("browser-yours",
		kit.Heading(th, heading, about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Address"), Value: st.GetUrl(), Code: true},
			{Name: w.T("Set by"), Value: held, Tone: core.ToneWarn},
			{Name: runs, Value: chosenTitle},
		}),
		kit.Part(th, w.T("Program"), setting(browserProgram)),
		kit.Part(th, w.T("Profile it copies"), setting(browserProfile)),
		kit.Part(th, w.T("Browsers on the host"), found),
		kit.Part(th, w.T("%s profiles", cmp.Or(installed.Value.GetBrowser(), w.T("Default browser"))), kit.Items(th, core.ToneInfo, profiles...)),
		kit.Buttons("browser-act", page.Actions...),
	))
})
