package views

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	codexappserverv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/codexappserver/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/codexappserver/v1/codexappserverv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// codexView shows which of the profile's providers run through the Codex program, and manages that program: its install, its own
// account, the sessions it serves and the plugins and servers set up in it.
func codexView() View {
	return View{
		Target: "codex", Title: "Codex", About: "Run providers through the Codex program, and manage its install and account",
		Group: GroupChannels, Words: "codex app server backend sandbox plugins sign in program",
		Render: func(open Open) m.Node { return codexPage(open) },
	}
}

// codexExtra is one plugin or MCP server set up in Codex itself, listed on the extras tab.
type codexExtra struct {
	// plugin is set when the extra is a plugin
	plugin *codexappserverv1.Plugin
	// server is set when the extra is an MCP server
	server *codexappserverv1.Server
}

// codexHandover says which of the profile's MCP servers and which Codex plugins reach Codex sessions, and how, one line each.
func codexHandover(w *lang.Language, handover *codexappserverv1.Handover) []string {
	lines := make([]string, 0, 8)
	for _, server := range handover.GetHanded() {
		line := w.T("%[1]s runs inside Codex as %[2]s", server.GetName(), server.GetCodexName())
		if dropped := server.GetDropped(); len(dropped) > 0 {
			line = w.T("%[1]s, without %[2]s", line, w.List(dropped...))
		}
		lines = append(lines, line)
	}
	for _, server := range handover.GetKept() {
		lines = append(lines, w.T("%[1]s stays with icebath: %[2]s", server.GetName(), server.GetReason()))
	}
	for _, name := range handover.GetOwned() {
		lines = append(lines, w.T("%s comes from the Codex settings and replaces the profile's server", name))
	}
	if ready := handover.GetReady(); len(ready) > 0 {
		lines = append(lines, w.T("Codex plugins on: %s", w.List(ready...)))
	}
	for _, plugin := range handover.GetOff() {
		lines = append(lines, w.T("%[1]s is off because Codex reports it %[2]s", cmp.Or(plugin.GetId(), plugin.GetName()),
			strings.ToLower(cmp.Or(plugin.GetAvailability(), w.T("unavailable")))))
	}
	return lines
}

// codexPage draws the providers with the way each runs, the Codex program with its account, the sessions Codex serves, and the
// plugins and servers set up in Codex, and routes providers through Codex, installs Codex and signs it in and out.
var codexPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	sessions := m.UseStore(c, app.Sessions)
	words := strings.Fields(strings.ToLower(open.Argument))
	verb := ""
	if len(words) > 0 {
		verb, words = words[0], words[1:]
	}
	first := "providers"
	switch verb {
	case "status", "account", "install", "signin", "signout":
		first = "program"
	case "extras", "addons", "plugins":
		first = "extras"
	}
	tab, setTab := m.UseState(c, first)
	acted := m.UseRef(c, false)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*codexappserverv1.StatusResponse, error) {
		return codexappserverv1connect.NewCodexAppServiceClient(conn).Status(ctx, &codexappserverv1.StatusRequest{Look: true})
	}, nil)
	byCodex := status.Value.GetSignIn() == "codex"
	account := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*codexappserverv1.AccountResponse, error) {
		if !byCodex {
			return nil, nil
		}
		return codexappserverv1connect.NewCodexAppServiceClient(conn).Account(ctx, &codexappserverv1.AccountRequest{})
	}, nil, byCodex)
	extras := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*codexappserverv1.ExtrasResponse, error) {
		if tab != "extras" {
			return nil, nil
		}
		return codexappserverv1connect.NewCodexAppServiceClient(conn).Extras(ctx, &codexappserverv1.ExtrasRequest{})
	}, nil, tab)
	reread := func() {
		status.Reload()
		account.Reload()
		extras.Reload()
	}

	// use routes provider through Codex or back to icebath, only for the shown session when here is set, and shows what changed.
	use := func(provider, title string, on, here bool) {
		heading, action := w.T("Run %s through Codex?", title), w.T("Use Codex")
		about := w.T("Starting with the next message, Codex runs the replies. It runs commands in its own sandbox and asks for approvals its own way.")
		if !on {
			heading, action = w.T("Run %s in icebath again?", title), w.T("Use icebath")
			about = w.T("Starting with the next message, icebath runs the replies with its own tools and approvals.")
		}
		if here {
			about = w.T("%s This applies to the session you see.", about)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: heading, Action: action, About: about, Close: close,
				Run: func(ctx context.Context) error {
					target := ""
					if here {
						target = session
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*codexappserverv1.UseResponse, error) {
						return codexappserverv1connect.NewCodexAppServiceClient(conn).Use(ctx, &codexappserverv1.UseRequest{Provider: provider,
							Session: target, On: on, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					status.Reload()
					if lines := answer.GetLines(); len(lines) > 0 && !answer.GetAlready() {
						nav.Ask(func(close func()) m.Node {
							return kit.Show(kit.ShowProps{Title: title, Text: strings.Join(lines, "\n"), Close: close})
						})
						return nil
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Codex"), Text: answer.GetNote(), Key: "codex"})
					return nil
				}})
		})
	}
	install := func() {
		heading, action := w.T("Install Codex?"), w.T("Install")
		about := w.T("icebath installs the Codex program at the release it pins, beside its other programs.")
		if status.Value.GetProgram() != "" {
			heading, action = w.T("Update Codex?"), w.T("Update")
			about = w.T("icebath brings the Codex program to the release it pins. Nothing changes when the program has that release already.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: heading, Action: action, Close: close, About: about,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*codexappserverv1.InstallResponse, error) {
						return codexappserverv1connect.NewCodexAppServiceClient(conn).Install(ctx, &codexappserverv1.InstallRequest{})
					})
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Codex"), Key: "codex",
						Text: w.T("Codex %[1]s is installed at %[2]s.", answer.GetVersion(), kit.Tilde(answer.GetProgram()))})
					reread()
					return nil
				}})
		})
	}
	signIn := func(device bool) {
		run.Do(w.T("Codex"), func(ctx context.Context, conn core.Conn) error {
			answer, err := codexappserverv1connect.NewCodexAppServiceClient(conn).SignIn(ctx, &codexappserverv1.SignInRequest{Device: device,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			about := w.T("Finish signing Codex in with the browser window that opens.")
			if answer.GetCode() != "" {
				about = w.T("Open the link and type this code there to connect your Codex account.")
			}
			nav.Ask(func(close func()) m.Node {
				return chatappsReveal(chatappsRevealProps{title: w.T("Sign Codex in"), about: about, value: answer.GetCode(), link: answer.GetUrl(),
					opened: true, checking: w.T("I signed in"), close: close,
					check: func(ctx context.Context) error {
						signed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*codexappserverv1.AccountResponse, error) {
							return codexappserverv1connect.NewCodexAppServiceClient(conn).Account(ctx, &codexappserverv1.AccountRequest{})
						})
						if err != nil {
							return err
						}
						if !signed.GetSigned() {
							return errors.New(w.T("Codex is not signed in yet."))
						}
						reread()
						return nil
					}})
			})
			return nil
		})
	}
	signOut := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Sign Codex out?"), Danger: true, Action: w.T("Sign out"), Close: close,
				About: w.T("Sessions that use Codex's own account stop working until you sign Codex in again."),
				Run: func(ctx context.Context) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*codexappserverv1.SignOutResponse, error) {
						return codexappserverv1connect.NewCodexAppServiceClient(conn).SignOut(ctx, &codexappserverv1.SignOutRequest{})
					})
					if err == nil {
						reread()
					}
					return err
				}})
		})
	}

	// Once the status was read, a /codex verb that does something asks for that action.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !status.Ready {
			return nil
		}
		acted.Current = true
		switch verb {
		case "install":
			install()
		case "signin":
			signIn(len(words) > 0 && words[0] == "device")
		case "signout":
			signOut()
		case "on", "off":
			here := len(words) > 0 && words[len(words)-1] == "here"
			name := ""
			if len(words) > 0 && words[0] != "here" {
				name = words[0]
			}
			if name == "" && session != "" {
				if shown := app.Shown.Get(); shown.T != nil {
					name = shown.T.State().GetProvider()
				}
			}
			for _, provider := range status.Value.GetProviders() {
				if strings.EqualFold(provider.GetName(), name) {
					use(provider.GetName(), cmp.Or(provider.GetTitle(), provider.GetName()), verb == "on", here && session != "")
				}
			}
		}
		return nil
	}, status.Ready)

	codex := status.Value
	note := ""
	switch {
	case !status.Ready:
	case codex.GetProblem() != "":
		note = w.T("Cannot run")
	case codex.GetVersion() != "":
		note = w.T("Codex %s", codex.GetVersion())
	}
	page := kit.PageProps{Title: w.T("Codex"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close,
		Busy: run.Busy || status.Loading && status.Ready,
		Tabs: []kit.Tab{
			{ID: "providers", Title: w.T("Providers"), Count: len(codex.GetProviders())},
			{ID: "program", Title: w.T("Program")},
			{ID: "sessions", Title: w.T("Sessions"), Count: len(codex.GetLive())},
			{ID: "extras", Title: w.T("Add-ons")},
		}}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("codex_app") }}
	again := kit.Action{Key: "R", Title: w.T("refresh"), Run: reread}
	installAct := kit.Action{Key: "i", Title: w.T("install"), Run: install}
	if codex.GetProgram() != "" {
		installAct.Title = w.T("update")
	}
	loading := !status.Ready && status.Problem == ""

	switch tab {
	case "providers":
		page.Actions = []kit.Action{installAct, settings, again}
		choose := ""
		if (verb == "on" || verb == "off") && len(words) > 0 {
			choose = words[0]
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*codexappserverv1.Provider]{
			Page: page, ID: "codex-providers", Items: codex.GetProviders(), Choose: choose,
			Empty: kit.EmptyProps{Loading: loading, Problem: status.Problem, Title: w.T("The profile has no providers yet"),
				About:  w.T("Providers added to the profile can run their replies through Codex."),
				Action: &kit.Action{Title: w.T("Open providers"), Run: func() { nav.Open("providers", "") }}},
			Row: func(provider *codexappserverv1.Provider) kit.Row {
				row := kit.Row{Key: provider.GetName(), Title: cmp.Or(provider.GetTitle(), provider.GetName()), Note: w.T("Runs in icebath"),
					Plain: true, Find: provider.GetName()}
				if provider.GetOn() {
					row.Note, row.Plain, row.Tone, row.Badge = w.T("Runs through Codex"), false, core.ToneGood, w.T("codex")
				}
				return row
			},
			Detail: func(provider *codexappserverv1.Provider) m.Node {
				way := w.T("icebath runs its replies with its own tools and approvals.")
				if provider.GetOn() {
					way = w.T("The Codex program runs its replies, in its own sandbox.")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(provider.GetTitle(), provider.GetName()), way),
					kit.Facts([]kit.Fact{
						{Name: w.T("Provider"), Value: provider.GetName(), Code: true},
						{Name: w.T("Codex"), Value: codex.GetProblem(), Tone: core.ToneError},
					}))
			},
			Actions: func(provider *codexappserverv1.Provider) []kit.Action {
				name, title, on := provider.GetName(), cmp.Or(provider.GetTitle(), provider.GetName()), provider.GetOn()
				flip, here := w.T("use Codex"), w.T("use Codex in this session")
				if on {
					flip, here = w.T("use icebath"), w.T("use icebath in this session")
				}
				return []kit.Action{
					{Key: "enter", Also: []string{"space"}, Title: flip, Main: true, Run: func() { use(name, title, !on, false) }},
					{Key: "h", Title: here, Off: off(session == "", w.T("Open a session first.")), Run: func() { use(name, title, !on, true) }},
				}
			},
		})).Key("providers")
	case "sessions":
		page.Actions = []kit.Action{again}
		titles := map[string]string{}
		for _, row := range sessions.Rows {
			titles[row.GetId()] = kit.OneLine(cmp.Or(row.GetTitle(), row.GetPreview()))
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*codexappserverv1.Live]{
			Page: page, ID: "codex-sessions", Items: codex.GetLive(),
			Empty: kit.EmptyProps{Loading: loading, Problem: status.Problem, Title: w.T("No session runs through Codex right now"),
				About:  w.T("A Codex app server starts for each session whose provider runs through Codex."),
				Action: &kit.Action{Title: w.T("Show the providers"), Run: func() { setTab("providers") }}},
			Row: func(live *codexappserverv1.Live) kit.Row {
				row := kit.Row{Key: live.GetSession(), Title: cmp.Or(titles[live.GetSession()], live.GetSession()), Note: live.GetModel(), Tone: core.ToneGood}
				if live.GetWorking() {
					row.Busy, row.Badge = true, w.T("working")
				}
				return row
			},
			Detail: func(live *codexappserverv1.Live) m.Node {
				share := 0.0
				if live.GetWindow() > 0 {
					share = float64(live.GetTokens()) / float64(live.GetWindow())
				}
				state := w.T("Idle")
				if live.GetWorking() {
					state = w.T("Working on a turn")
				}
				var meter m.Node
				if live.GetWindow() > 0 {
					meter = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, kit.Meter(th, share, 30),
						m.Text(w.T("%[1]s of %[2]s tokens", kit.Short(live.GetTokens()), kit.Short(live.GetWindow())), kit.Line().FGColor(th.FGSecondary)))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(titles[live.GetSession()], live.GetSession()), state),
					kit.Facts([]kit.Fact{
						{Name: w.T("Model"), Value: live.GetModel()},
						{Name: w.T("Last served"), Value: kit.Since(w, chatappsTime(live.GetServed()))},
						{Name: w.T("Compactions"), Value: chatappsWhen(live.GetCompactions() > 0, w.Number(live.GetCompactions()))},
						{Name: w.T("Process"), Value: chatappsWhen(live.GetPid() > 0, w.Number(live.GetPid()))},
						{Name: w.T("Thread"), Value: live.GetThread(), Code: true},
						{Name: w.T("Session"), Value: live.GetSession(), Code: true},
					}),
					kit.Part(th, w.T("Context"), meter),
				)
			},
			Actions: func(live *codexappserverv1.Live) []kit.Action {
				id := live.GetSession()
				return []kit.Action{{Key: "enter", Title: w.T("open session"), Main: true, Run: func() { nav.Session(id) }}}
			},
		})).Key("sessions")
	case "extras":
		page.Actions = []kit.Action{again, settings}
		items := make([]codexExtra, 0, len(extras.Value.GetPlugins())+len(extras.Value.GetServers()))
		for _, plugin := range extras.Value.GetPlugins() {
			items = append(items, codexExtra{plugin: plugin})
		}
		for _, server := range extras.Value.GetServers() {
			items = append(items, codexExtra{server: server})
		}
		problem := cmp.Or(extras.Problem, extras.Value.GetProblem())
		if len(items) > 0 && extras.Value.GetProblem() != "" {
			page.Note = extras.Value.GetProblem()
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[codexExtra]{
			Page: page, ID: "codex-extras", Items: items,
			Empty: kit.EmptyProps{Loading: extras.Value == nil && extras.Problem == "", Problem: problem, Title: w.T("Nothing is set up in Codex itself"),
				About:  w.T("Plugins and MCP servers set up in Codex show up here. They work apart from icebath's own tools."),
				Action: &kit.Action{Title: w.T("Refresh"), Run: again.Run}},
			Row: func(extra codexExtra) kit.Row {
				if plugin := extra.plugin; plugin != nil {
					row := kit.Row{Key: "plugin:" + cmp.Or(plugin.GetId(), plugin.GetName()), Title: plugin.GetName(), Note: plugin.GetMarketplace(),
						Group: w.T("Plugins"), Tone: core.ToneGood}
					switch {
					case !plugin.GetEnabled():
						row.Dim, row.Plain, row.Badge = true, true, w.T("off")
					case !plugin.GetUsable():
						row.Tone, row.Badge = core.ToneWarn, w.T("unavailable")
					}
					return row
				}
				server := extra.server
				row := kit.Row{Key: "server:" + server.GetName(), Title: server.GetName(), Group: w.T("MCP servers"), Tone: core.ToneGood,
					Note: w.N(server.GetTools(), "%d tool", "%d tools", server.GetTools())}
				if server.GetFailure() != "" {
					row.Tone = core.ToneError
				}
				return row
			},
			Detail: func(extra codexExtra) m.Node {
				if plugin := extra.plugin; plugin != nil {
					usable := core.ToneInfo
					if !plugin.GetUsable() {
						usable = core.ToneWarn
					}
					return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Heading(th, plugin.GetName(), plugin.GetMarketplace()),
						kit.Facts([]kit.Fact{
							{Name: w.T("State"), Value: w.OnOff(plugin.GetEnabled())},
							{Name: w.T("Availability"), Value: plugin.GetAvailability(), Tone: usable},
							{Name: w.T("Plugin"), Value: plugin.GetId(), Code: true},
						}))
				}
				server := extra.server
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, server.GetName(), w.N(server.GetTools(), "%d tool", "%d tools", server.GetTools())),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: server.GetState()},
						{Name: w.T("Sign-in"), Value: server.GetAuth()},
						{Name: w.T("Problem"), Value: server.GetFailure(), Tone: core.ToneError},
					}))
			},
		})).Key("extras")
	}

	// Codex signs in only with its own account, and then the step that fits its state is the one that runs.
	signed := account.Value.GetSigned()
	signInAct := kit.Action{Key: "a", Title: w.T("sign in"), Main: byCodex && !signed, Run: func() { signIn(false) },
		Off: cmp.Or(off(!byCodex, w.T("Codex uses the provider account icebath manages. Change the sign-in setting to sign Codex in itself.")),
			off(signed, w.T("Codex is signed in already.")))}
	codeAct := kit.Action{Key: "A", Title: w.T("sign in with a code"), Off: signInAct.Off, Run: func() { signIn(true) }}
	signOutAct := kit.Action{Key: "d", Title: w.T("sign out"), Danger: true, Off: off(!signed, w.T("Codex has no account signed in yet.")), Run: signOut}
	page.Actions = []kit.Action{installAct, signInAct, codeAct, signOutAct, settings, again}
	if !status.Ready {
		return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: loading, Problem: status.Problem,
			Action: &kit.Action{Title: w.T("Refresh"), Run: reread}}))).Key("program")
	}
	heading, about := w.T("Codex is ready"), w.T("Providers that run through Codex use this program.")
	if codex.GetProblem() != "" {
		heading, about = w.T("Codex cannot run"), ""
	}
	installer := w.T("You")
	if codex.GetManaged() {
		installer = w.T("icebath")
	}
	signs := w.T("The provider account icebath manages")
	if byCodex {
		signs = w.T("Codex's own account")
	}
	limits := make([]string, 0, len(account.Value.GetLimits()))
	for _, limit := range account.Value.GetLimits() {
		line := w.T("%d%% used", limit.GetUsed())
		if minutes := limit.GetMinutes(); minutes > 0 {
			line = w.T("%[1]s of a %[2]s window", line, w.Span(time.Duration(minutes)*time.Minute))
		}
		if resets := chatappsTime(limit.GetResets()); !resets.IsZero() {
			line = w.T("%[1]s, resets %[2]s", line, chatappsIn(w, resets))
		}
		limits = append(limits, line)
	}
	program := []kit.Fact{
		{Name: w.T("Problem"), Value: codex.GetProblem(), Tone: core.ToneError},
		{Name: w.T("Version"), Value: codex.GetVersion()},
		{Name: w.T("Oldest supported version"), Value: codex.GetLeast()},
		{Name: w.T("Installed by"), Value: chatappsWhen(codex.GetProgram() != "", installer)},
		{Name: w.T("Program"), Value: kit.Tilde(codex.GetProgram()), Code: true},
		{Name: w.T("Codex folder"), Value: kit.Tilde(codex.GetFolder()), Code: true},
		{Name: w.T("Signs in with"), Value: signs},
	}
	var signedFacts []kit.Fact
	if byCodex {
		signedIn, signedTone := w.T("Not signed in"), core.ToneWarn
		if account.Value.GetSigned() {
			signedIn, signedTone = cmp.Or(account.Value.GetSaid(), w.T("Signed in")), core.ToneGood
		}
		signedFacts = []kit.Fact{
			{Name: w.T("Signed in"), Value: signedIn, Tone: signedTone},
			{Name: w.As("subscription", "Plan"), Value: account.Value.GetPlan()},
			{Name: w.T("Email"), Value: account.Value.GetEmail()},
			{Name: w.T("Problem"), Value: account.Problem, Tone: core.ToneError},
		}
	}
	// The program's sheet and the account's sheet share one name column, so their values start in one line.
	width := kit.FactsWidth(program, signedFacts)
	var accountPart m.Node
	if byCodex {
		accountPart = kit.Part(th, w.T("Codex account"), kit.FactsWide(signedFacts, width), kit.Items(th, core.ToneInfo, limits...))
	}
	return m.Fragment(kit.Page(page, kit.Scroll("codex-program",
		kit.Heading(th, heading, about),
		kit.FactsWide(program, width),
		accountPart,
		kit.Part(th, w.T("Servers and plugins for Codex sessions"), kit.Items(th, core.ToneInfo, codexHandover(w, codex.GetHandover())...)),
		kit.Part(th, w.T("Handover problem"), kit.Quiet(th, codex.GetHandover().GetProblem())),
		kit.Buttons("codex-act", installAct, signInAct, codeAct, signOutAct, settings),
	))).Key("program")
})
