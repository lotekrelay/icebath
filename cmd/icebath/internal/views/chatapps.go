package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	gatewayv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	setupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// chatappsView lists the chat apps the profile connects with how each is doing, what needs the user, and the catalog chat apps an
// install adds.
func chatappsView() View {
	return View{
		Target: "chatapps", Also: []string{"platforms", "platform"}, Title: "Chat apps",
		About: "Connect chat apps, see how each is doing, and add new ones", Group: GroupChannels,
		Words:  "messaging bot gateway connect catalog install home chat mute handoff reconnect",
		Render: func(open Open) m.Node { return chatappsPage(open) },
	}
}

// chatappsApp is one chat app in the view's list: its connection and its setup, either of which the server may leave out.
type chatappsApp struct {
	// live is the app's connection, listed by GatewayService
	live *gatewayv1.App
	// setup is the app's setup status, listed by ChatAppsService
	setup *setupv1.ChatApp
}

// name returns the app's name, which its settings and sessions go by.
func (a chatappsApp) name() string { return cmp.Or(a.live.GetName(), a.setup.GetName()) }

// title returns the name the user reads.
func (a chatappsApp) title() string { return cmp.Or(a.live.GetTitle(), a.setup.GetTitle(), a.name()) }

// about returns one sentence about the app.
func (a chatappsApp) about() string { return cmp.Or(a.live.GetAbout(), a.setup.GetAbout()) }

// section returns the settings section key that configures the app.
func (a chatappsApp) section() string { return cmp.Or(a.live.GetSection(), a.setup.GetSettings()) }

// chatappsChats are the chats one app knows.
type chatappsChats struct {
	// app is the app the chats belong to
	app string
	// chats are the app's chats, listed by GatewayService
	chats []*gatewayv1.Chat
}

// chatappsAsked reads the /chatapps argument that opened the view: the tab to show and the app or catalog entry to choose.
func chatappsAsked(argument string) (tab, name string) {
	words := strings.Fields(strings.ToLower(argument))
	if len(words) == 0 {
		return "apps", ""
	}
	next := ""
	if len(words) > 1 {
		next = words[1]
	}
	switch words[0] {
	case "catalog", "add", "install":
		return "catalog", next
	case "list", "status":
		return "apps", ""
	case "attention", "notices":
		return "attention", ""
	case "on", "off", "reconnect", "fix", "pause", "resume":
		return "apps", next
	}
	return "apps", words[0]
}

// chatappsMerge joins each chat app's connection and setup by name: the apps that need the user first, then the apps turned on,
// then the apps turned off, each group in the order the server lists them.
func chatappsMerge(live *gatewayv1.ListResponse, setup *setupv1.ChatAppsResponse) []chatappsApp {
	byName := make(map[string]*setupv1.ChatApp, len(setup.GetApps()))
	for _, app := range setup.GetApps() {
		byName[app.GetName()] = app
	}
	out := make([]chatappsApp, 0, len(live.GetApps())+len(setup.GetApps()))
	seen := make(map[string]bool, len(live.GetApps()))
	for _, app := range live.GetApps() {
		seen[app.GetName()] = true
		out = append(out, chatappsApp{live: app, setup: byName[app.GetName()]})
	}
	for _, app := range setup.GetApps() {
		if !seen[app.GetName()] {
			out = append(out, chatappsApp{setup: app})
		}
	}
	slices.SortStableFunc(out, func(a, b chatappsApp) int { return chatappsRank(a) - chatappsRank(b) })
	return out
}

// chatappsRank returns an app's group in the list: 0 when it needs the user, 1 when it is turned on, and 2 when it is turned off.
func chatappsRank(a chatappsApp) int {
	_, _, stopped := chatappsTone(a)
	switch {
	case a.live.GetWaits():
		return 0
	case stopped:
		return 2
	}
	return 1
}

// chatappsTone returns how a chat app is doing: the tone for its mark, whether it connects right now, and whether it is turned off.
func chatappsTone(a chatappsApp) (tone core.Tone, busy, stopped bool) {
	if a.live != nil {
		switch a.live.GetState() {
		case gatewayv1.State_STATE_CONNECTED:
			return core.ToneGood, false, false
		case gatewayv1.State_STATE_CONNECTING:
			return core.ToneInfo, true, false
		case gatewayv1.State_STATE_FAILED:
			return core.ToneError, false, false
		case gatewayv1.State_STATE_INCOMPLETE:
			return core.ToneWarn, false, false
		case gatewayv1.State_STATE_OFF:
			return core.ToneInfo, false, true
		}
		if a.live.GetWaits() {
			return core.ToneWarn, false, false
		}
		return core.ToneInfo, false, false
	}
	switch a.setup.GetConnection() {
	case "connected":
		return core.ToneGood, false, false
	case "connecting":
		return core.ToneInfo, true, false
	case "failed":
		return core.ToneError, false, false
	}
	if a.setup.GetEnabled() && !a.setup.GetReady() {
		return core.ToneWarn, false, false
	}
	return core.ToneInfo, false, !a.setup.GetEnabled()
}

// chatappsMainKey returns the key that runs the first thing the server offers for an app's state, turning the app off aside, and
// nothing when it offers nothing else.
func chatappsMainKey(actions []gatewayv1.AppAction) string {
	for _, offer := range actions {
		switch offer {
		case gatewayv1.AppAction_APP_ACTION_TURN_ON:
			return "space"
		case gatewayv1.AppAction_APP_ACTION_FIX:
			return "f"
		case gatewayv1.AppAction_APP_ACTION_RECONNECT:
			return "t"
		}
	}
	return ""
}

// chatappsStanding returns the app's short status: the server's own words, or the client's words for its setup status when the
// server does not send the app's connection.
func chatappsStanding(w *lang.Language, a chatappsApp) string {
	if standing := a.live.GetStanding(); standing != "" {
		return standing
	}
	switch a.setup.GetStatus() {
	case "configured":
		return w.As("state", "Set up")
	case "incomplete":
		return w.T("Missing credentials")
	case "off":
		return w.T("Off")
	}
	return a.setup.GetStatus()
}

// chatappsFacts returns what the detail pane says about an app: its status, account and problem, its retries, what fixes it, its
// credentials, home chat and addresses.
func chatappsFacts(w *lang.Language, a chatappsApp) []kit.Fact {
	tone, _, _ := chatappsTone(a)
	facts := []kit.Fact{
		{Name: w.T("Status"), Value: chatappsStanding(w, a), Tone: tone},
		{Name: w.T("Account"), Value: a.live.GetAccount()},
		{Name: w.T("Waiting for you"), Value: a.live.GetNote(), Tone: core.ToneWarn},
		{Name: w.T("Problem"), Value: cmp.Or(a.live.GetProblem(), a.setup.GetProblem()), Tone: core.ToneError},
		{Name: w.T("Since"), Value: kit.Since(w, chatappsTime(a.live.GetSince()))},
	}
	if failing := chatappsTime(a.live.GetFailing()); !failing.IsZero() {
		long := core.ToneInfo
		if a.live.GetAttention() {
			long = core.ToneError
		}
		facts = append(facts, kit.Fact{Name: w.T("Failing since"), Value: kit.Since(w, failing), Tone: long})
	}
	if tries := a.live.GetAttempts(); tries > 0 {
		facts = append(facts, kit.Fact{Name: w.T("Failed tries"), Value: w.Number(tries)})
	}
	switch {
	case a.live.GetPaused():
		facts = append(facts, kit.Fact{Name: w.T("Next try"), Value: w.T("Paused until you resume it"), Tone: core.ToneWarn})
	case a.live.GetState() == gatewayv1.State_STATE_FAILED:
		facts = append(facts, kit.Fact{Name: w.T("Next try"), Value: chatappsIn(w, chatappsTime(a.live.GetNext()))})
	}
	facts = append(facts,
		kit.Fact{Name: w.T("Program needed"), Value: a.live.GetNeeds(), Code: true},
		kit.Fact{Name: w.T("Fix"), Value: a.live.GetRemedy().GetState()},
	)
	return append(facts,
		kit.Fact{Name: w.T("Still needed"), Value: a.setup.GetMissing(), Tone: core.ToneWarn},
		kit.Fact{Name: w.T("Home chat"), Value: a.setup.GetHome(), Code: true},
		kit.Fact{Name: w.T("Webhook address"), Value: a.live.GetWebhook(), Code: true},
		kit.Fact{Name: w.T("Settings key"), Value: a.section(), Code: true},
	)
}

// chatappsChatNote says what kind of chat a chat is, its address when it has a title, and whether it is the home chat or muted.
func chatappsChatNote(w *lang.Language, chat *gatewayv1.Chat) string {
	parts := make([]string, 0, 4)
	switch chat.GetKind() {
	case "":
	case "dm":
		parts = append(parts, w.T("direct chat"))
	case "group":
		parts = append(parts, w.T("group"))
	case "channel":
		parts = append(parts, w.T("channel"))
	default:
		parts = append(parts, kit.OneLine(chat.GetKind()))
	}
	if chat.GetTitle() != "" {
		parts = append(parts, kit.OneLine(chat.GetAddress()))
	}
	if chat.GetHome() {
		parts = append(parts, w.T("home chat"))
	}
	if chat.GetMuted() {
		if until := chatappsTime(chat.GetMutedUntil()); !until.IsZero() {
			parts = append(parts, w.T("muted until %s", roomsClock(w, until)))
		} else {
			parts = append(parts, w.T("muted"))
		}
	}
	return strings.Join(parts, ", ")
}

// chatappsChatsPart draws the chats the app name knows in the detail pane, from what the view read last.
func chatappsChatsPart(th m.Theme, w *lang.Language, name string, chats kit.Load[chatappsChats]) m.Node {
	if chats.Value.app != name {
		if chats.Problem != "" && !chats.Loading {
			return kit.Part(th, w.T("Chats"), m.Text(chats.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
		}
		return kit.Part(th, w.T("Chats"), kit.Quiet(th, w.T("Reading the chats")))
	}
	if len(chats.Value.chats) == 0 {
		return kit.Part(th, w.T("Chats"), kit.Quiet(th, w.T("No chats are known yet. A chat shows up here once the bot talks in it.")))
	}
	rows := make([]m.Node, 0, len(chats.Value.chats))
	for _, chat := range chats.Value.chats {
		rows = append(rows, m.Row(m.Props{Key: chat.GetAddress(), Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text(kit.OneLine(cmp.Or(chat.GetTitle(), chat.GetAddress())), kit.Line().FGColor(th.FG).Shrink(1).MinW(8)),
			m.Text(chatappsChatNote(w, chat), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		))
	}
	return kit.Part(th, w.T("Chats"), m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...))
}

// chatappsPage draws the chat apps with their status and chats, the catalog, and what needs attention, and turns apps on and off,
// reconnects, fixes, mutes, moves sessions to chat apps and installs from the catalog.
var chatappsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	first, asked := chatappsAsked(open.Argument)
	tab, setTab := m.UseState(c, first)
	chosen, setChosen := m.UseState(c, asked)
	listing, setListing := m.UseState(c, asked)
	fresh, setFresh := m.UseState(c, "")
	settled := m.UseRef(c, false)
	setup, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(chatappsHeld[setupv1.ChatAppsResponse])) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return chatappsFollow(ctx, each, func(got func(*setupv1.ChatAppsResponse), opts icebath.FollowOptions) func() {
			return client.FollowChatApps(ctx, &setupv1.ChatAppsRequest{}, got, opts).Stop
		})
	})
	live, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(chatappsHeld[gatewayv1.ListResponse])) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return chatappsFollow(ctx, each, func(got func(*gatewayv1.ListResponse), opts icebath.FollowOptions) func() {
			return client.FollowChatAppConnections(ctx, &gatewayv1.ListRequest{}, got, opts).Stop
		})
	})
	chats := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (chatappsChats, error) {
		if chosen == "" {
			return chatappsChats{}, nil
		}
		answer, err := gatewayv1connect.NewGatewayServiceClient(conn).Chats(ctx, &gatewayv1.ChatsRequest{App: chosen})
		return chatappsChats{app: chosen, chats: answer.GetChats()}, err
	}, []string{"platforms"}, chosen)

	apps := chatappsMerge(live.value, setup.value)
	catalog := setup.value.GetCatalog()
	notices := setup.value.GetNotices()
	// A name the view was opened with that no app has but a catalog entry has opens the catalog on it.
	m.UseEffect(c, func() m.Cleanup {
		if settled.Current || setup.value == nil {
			return nil
		}
		settled.Current = true
		if asked == "" || first != "apps" || slices.ContainsFunc(apps, func(a chatappsApp) bool { return a.name() == asked }) {
			return nil
		}
		if slices.ContainsFunc(catalog, func(offer *setupv1.CatalogApp) bool { return offer.GetName() == asked }) {
			setTab("catalog")
		}
		return nil
	}, setup.value != nil)
	// A chat app an install just added opens its settings once the list shows it, while it misses credentials.
	m.UseEffect(c, func() m.Cleanup {
		if fresh == "" {
			return nil
		}
		for _, a := range apps {
			if a.name() != fresh || a.section() == "" {
				continue
			}
			setFresh("")
			if a.setup != nil && !a.setup.GetReady() {
				nav.Setting(a.section())
			}
			return nil
		}
		return nil
	}, fresh, setup.value.GetSignature(), len(apps))

	problem := cmp.Or(live.problem, setup.problem)
	loading := live.value == nil && setup.value == nil && problem == ""
	tabs := []kit.Tab{{ID: "apps", Title: w.T("Apps"), Count: len(apps)}, {ID: "catalog", Title: w.T("Catalog"), Count: len(catalog)}}
	if len(notices) > 0 || tab == "attention" {
		tabs = append(tabs, kit.Tab{ID: "attention", Title: w.T("Needs attention"), Count: len(notices)})
	}
	note := ""
	switch {
	case live.value == nil:
	case live.value.GetEnabled() == 0:
		note = w.T("None turned on")
	default:
		note = w.T("%[1]d on, %[2]d connected", live.value.GetEnabled(), live.value.GetConnected())
	}
	pairing := kit.Action{Key: "a", Title: w.T("pairing"), Run: func() { nav.Open("pairing", "") }}
	page := kit.PageProps{Title: w.T("Chat apps"), Note: note, Tabs: tabs, Tab: tab, OnTab: setTab, Close: open.Close, Busy: run.Busy}

	// handoff moves the shown session to the app's home chat, and follows the move until an icebath process connected to the app
	// finished it. Closing the task while no process claimed the move yet fails it.
	handoff := func(name, title, home string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Continue this session in %s?", title), Detail: home, Action: w.T("Hand off"), Close: close,
				About: w.T("The session moves to the home chat and continues there, run by an icebath process connected to %s.", title),
				Run: func(context.Context) error {
					nav.Ask(func(close func()) m.Node {
						return kit.Task(kit.TaskProps{Title: w.T("Handing off to %s", title), Close: close,
							Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
								return chatappsHandoff(ctx, conn, w, session, name, title, tell)
							}})
					})
					return nil
				}})
		})
	}

	// fix asks the question the app's fix comes with, then runs the fix and shows the install's progress.
	fix := func(a chatappsApp) {
		name, title := a.name(), a.title()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Fix %s?", title), Action: w.As("verb", "Fix"), Close: close,
				About: cmp.Or(a.live.GetFixAsk(), a.live.GetRemedy().GetAsk()),
				Run: func(context.Context) error {
					nav.Ask(func(close func()) m.Node {
						return kit.Task(kit.TaskProps{Title: w.T("Fixing %s", title), Close: close,
							Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
								return chatappsFix(ctx, conn, name, tell)
							}})
					})
					return nil
				}})
		})
	}

	// appActs lists what the user can do with an app, and puts the action its state calls for most under enter.
	appActs := func(a chatappsApp) []kit.Action {
		name, title, section := a.name(), a.title(), a.section()
		state := a.live.GetState()
		home := a.setup.GetHome()
		has := func(want gatewayv1.AppAction) bool { return slices.Contains(a.live.GetActions(), want) }
		var acts []kit.Action
		if has(gatewayv1.AppAction_APP_ACTION_TURN_ON) {
			acts = append(acts, kit.Action{Key: "space", Title: w.T("turn on"), Run: func() {
				run.Do(w.T("Chat apps"), func(ctx context.Context, conn core.Conn) error {
					_, err := gatewayv1connect.NewGatewayServiceClient(conn).Turn(ctx, &gatewayv1.TurnRequest{App: name, On: true})
					if core.Code(err) == connect.CodeFailedPrecondition && section != "" {
						nav.Setting(section)
					}
					return err
				})
			}})
		}
		if has(gatewayv1.AppAction_APP_ACTION_FIX) {
			acts = append(acts, kit.Action{Key: "f", Title: w.T("fix"), Run: func() { fix(a) }})
		}
		if has(gatewayv1.AppAction_APP_ACTION_RECONNECT) {
			acts = append(acts, kit.Action{Key: "t", Title: w.T("reconnect"), Run: func() {
				run.Do(w.T("Chat apps"), func(ctx context.Context, conn core.Conn) error {
					_, err := gatewayv1connect.NewGatewayServiceClient(conn).Reconnect(ctx, &gatewayv1.ReconnectRequest{App: name,
						RequestId: uuid.NewString()})
					return err
				})
			}})
		}
		if paused := a.live.GetPaused(); paused || state == gatewayv1.State_STATE_FAILED {
			label := w.T("pause retries")
			if paused {
				label = w.T("resume retries")
			}
			acts = append(acts, kit.Action{Key: "p", Title: label, Run: func() {
				run.Do(w.T("Chat apps"), func(ctx context.Context, conn core.Conn) error {
					answer, err := gatewayv1connect.NewGatewayServiceClient(conn).Pause(ctx, &gatewayv1.PauseRequest{App: name, Paused: !paused,
						RequestId: uuid.NewString()})
					if err == nil && answer.GetMessage() != "" {
						app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Chat apps"), Text: answer.GetMessage(), Key: "chatapps-pause"})
					}
					return err
				})
			}})
		}
		acts = append(acts,
			kit.Action{Key: "h", Title: w.T("home chat"), Off: off(section == "", w.T("This chat app has no settings.")), Run: func() {
				nav.Ask(func(close func()) m.Node {
					return chatappsHome(chatappsHomeProps{name: name, title: title, section: section, close: close})
				})
			}},
			kit.Action{Key: "m", Title: w.T("mute"),
				Off: off(chats.Value.app == name && len(chats.Value.chats) == 0, w.T("No chats are known yet. A chat shows up once the bot talks in it.")),
				Run: func() {
					nav.Ask(func(close func()) m.Node {
						return chatappsMute(chatappsMuteProps{name: name, title: title, done: chats.Reload, close: close})
					})
				}},
			kit.Action{Key: "H", Title: w.T("hand off"),
				Off: cmp.Or(off(session == "", w.T("Open the session to hand off first.")), off(home == "", w.T("Set a home chat first."))),
				Run: func() { handoff(name, title, home) }},
		)
		if webhook := a.live.GetWebhook(); webhook != "" {
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy webhook"), Run: func() {
				clip.Copy(webhook)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Chat apps"), Text: w.T("Copied the webhook address."), Key: "chatapps-copy"})
			}})
		}
		acts = append(acts, kit.Action{Key: "s", Title: w.T("settings"), Off: off(section == "", w.T("This chat app has no settings.")),
			Run: func() { nav.Setting(section) }})
		if has(gatewayv1.AppAction_APP_ACTION_TURN_OFF) {
			acts = append(acts, kit.Action{Key: "space", Title: w.T("turn off"), Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn off %s?", title), Action: w.T("Turn off"), Close: close,
						About: w.T("The agent stops replying there. Its settings are kept."),
						Run: func(ctx context.Context) error {
							_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*gatewayv1.TurnResponse, error) {
								return gatewayv1connect.NewGatewayServiceClient(conn).Turn(ctx, &gatewayv1.TurnRequest{App: name})
							})
							return err
						}})
				})
			}})
		}
		// The main action is what the app's state calls for: its settings while it lacks something that turning it on does not get,
		// otherwise the first thing the server offers when the app needs the user or is off, and its settings in every other case.
		main := "s"
		ready := state != gatewayv1.State_STATE_INCOMPLETE && (a.setup == nil || a.setup.GetReady() || a.setup.GetLinks())
		if key := chatappsMainKey(a.live.GetActions()); ready && key != "" && (a.live.GetWaits() || state == gatewayv1.State_STATE_OFF) {
			main = key
		}
		for n, act := range acts {
			if act.Key == main && act.Off == "" {
				// The main action moves to the front and takes enter, its own key kept beside it.
				lead := act
				lead.Key, lead.Also, lead.Main = "enter", append([]string{act.Key}, act.Also...), true
				return append([]kit.Action{lead}, append(acts[:n:n], acts[n+1:]...)...)
			}
		}
		return acts
	}

	// install installs a catalog chat app after the user read what it does, or runs its slash command when the server cannot install
	// it here.
	install := func(offer *setupv1.CatalogApp) {
		name, title := offer.GetName(), cmp.Or(offer.GetTitle(), offer.GetName())
		if why := offer.GetBlocked(); why != "" {
			command := offer.GetInstall()
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Install %s?", title), Detail: command, About: why, Action: w.T("Run the command"),
					Close: close, Run: func(context.Context) error {
						nav.Command(command)
						return nil
					}})
			})
			return
		}
		about := kit.OneLine(offer.GetDisclosure())
		if offer.GetInstalled() {
			about = strings.TrimSpace(about + " " + w.T("It is installed but off, so installing starts it."))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Install %s?", title), Detail: kit.OneLine(offer.GetSummary()), About: about,
				Action: w.T("Install"), Close: close,
				Run: func(ctx context.Context) error {
					id := uuid.NewString()
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*setupv1.InstallAppResponse, error) {
						return setupv1connect.NewChatAppsServiceClient(conn).Install(ctx, &setupv1.InstallAppRequest{Name: name, RequestId: id})
					})
					if err != nil {
						return err
					}
					tone := core.ToneGood
					if len(answer.GetWarnings()) > 0 {
						tone = core.ToneWarn
					}
					if said := strings.TrimSpace(strings.Join(append([]string{answer.GetSaid()}, answer.GetWarnings()...), " ")); said != "" {
						app.Notify(core.Note{Tone: tone, Title: w.T("Chat apps"), Text: said, Key: "chatapps-install"})
					}
					if added := answer.GetApps(); len(added) > 0 {
						setChosen(added[0])
						setFresh(added[0])
					}
					setTab("apps")
					return nil
				}})
		})
	}

	switch tab {
	case "catalog":
		page.Actions = []kit.Action{pairing}
		return m.Fragment(kit.Browse(kit.BrowseProps[*setupv1.CatalogApp]{
			Page: page, ID: "chatapps-catalog", Items: catalog, Choose: listing,
			Chosen: func(offer *setupv1.CatalogApp) { setListing(offer.GetName()) },
			Empty: kit.EmptyProps{Loading: loading, Problem: problem, Title: w.T("Nothing new in the catalog"),
				About:  w.T("Every chat app the extension catalog offers is in this profile already. Extensions bring more."),
				Action: &kit.Action{Title: w.T("Browse extensions"), Run: func() { nav.Open("extensions", "") }}},
			Row: func(offer *setupv1.CatalogApp) kit.Row {
				row := kit.Row{Key: offer.GetName(), Title: cmp.Or(offer.GetTitle(), offer.GetName()), Note: kit.OneLine(offer.GetSummary()),
					Badge: offer.GetBadge(), Plain: true, Group: w.T("Not installed"), Find: offer.GetName()}
				if offer.GetInstalled() {
					row.Group = w.T("Installed and turned off")
				}
				if offer.GetBlocked() != "" {
					row.Plain, row.Tone, row.Dim = false, core.ToneWarn, true
				}
				return row
			},
			Detail: func(offer *setupv1.CatalogApp) m.Node {
				state := w.T("Not installed")
				if offer.GetInstalled() {
					state = w.T("Installed but off. Installing starts it.")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(offer.GetTitle(), offer.GetName()), offer.GetSummary()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: offer.GetName(), Code: true},
						{Name: w.T("Trust"), Value: offer.GetBadge()},
						{Name: w.T("State"), Value: state},
						{Name: w.T("Credentials from"), Value: strings.Join(offer.GetNeeds(), ", "), Code: true},
						{Name: w.T("Documentation"), Value: offer.GetDocs(), Code: true},
						{Name: w.T("Install command"), Value: offer.GetInstall(), Code: true},
						{Name: w.T("Cannot install here"), Value: offer.GetBlocked(), Tone: core.ToneWarn},
					}),
					kit.Part(th, w.As("heading", "About"), kit.Prose(offer.GetDisclosure())),
				)
			},
			Actions: func(offer *setupv1.CatalogApp) []kit.Action {
				acts := []kit.Action{
					{Key: "enter", Also: []string{"i"}, Title: w.T("install"), Main: true, Run: func() { install(offer) }},
				}
				if docs := offer.GetDocs(); docs != "" {
					acts = append(acts, kit.Action{Key: "o", Title: w.T("documentation"), Run: func() { nav.Link(docs) }})
				}
				if command := offer.GetInstall(); command != "" {
					acts = append(acts, kit.Action{Key: "c", Title: w.T("copy command"), Run: func() {
						clip.Copy(command)
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Chat apps"), Text: w.T("Copied %s.", command), Key: "chatapps-copy"})
					}})
				}
				return acts
			},
		})).Key("catalog")
	case "attention":
		page.Actions = []kit.Action{pairing}
		var body m.Node
		if len(notices) == 0 {
			body = kit.Empty(kit.EmptyProps{Loading: loading, Problem: problem, Title: w.T("Nothing needs attention"),
				About:  w.T("Chat app setup looks right. Notices show up here when an app misses a home chat or anyone can message the agent."),
				Action: &kit.Action{Title: w.T("Show the apps"), Run: func() { setTab("apps") }}})
		} else {
			body = kit.Scroll("chatapps-attention",
				kit.Heading(th, w.T("Needs attention"), w.T("Chat app setup that needs your attention.")),
				kit.Items(th, core.ToneWarn, notices...),
			)
		}
		return m.Fragment(kit.Page(page, body)).Key("attention")
	}
	page.Actions = []kit.Action{pairing}
	if len(apps) == 0 {
		page.Actions = append(page.Actions, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("gateway") }})
	}
	return m.Fragment(kit.Browse(kit.BrowseProps[chatappsApp]{
		Page: page, ID: "chatapps-apps", Items: apps, Choose: chosen,
		Chosen: func(a chatappsApp) { setChosen(a.name()) },
		Empty: kit.EmptyProps{Loading: loading, Problem: problem, Title: w.T("No chat apps yet"),
			About:  w.T("Chat apps let people message the agent from a phone or a team chat. Add an app from the catalog."),
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: func() { setTab("catalog") }}},
		Row: func(a chatappsApp) kit.Row {
			tone, busy, isOff := chatappsTone(a)
			row := kit.Row{Key: a.name(), Title: a.title(), Note: kit.OneLine(chatappsStanding(w, a)), Tone: tone, Busy: busy, Dim: isOff,
				Find: a.name() + " " + a.live.GetAccount(), Group: w.T("On")}
			switch chatappsRank(a) {
			case 0:
				row.Group = w.T("Needs you")
			case 2:
				// The heading says the apps are off, and the detail says what each still needs, so the rows leave the note empty.
				row.Group, row.Note = w.T("Off"), ""
			}
			switch {
			case a.live.GetPaused():
				row.Badge = w.T("paused")
			case a.live.GetAttention():
				row.Badge = w.T("failing")
			}
			return row
		},
		Detail: func(a chatappsApp) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, a.title(), a.about()),
				kit.Facts(chatappsFacts(w, a)),
				chatappsChatsPart(th, w, a.name(), chats),
			)
		},
		Actions: appActs,
	})).Key("apps")
})
