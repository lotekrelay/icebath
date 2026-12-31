package messaging

import (
	"context"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// useGateway is a hook that follows how each chat app is connected.
func useGateway(c *state.Ctx) link.Data[*gatewayv1.ListResponse] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*gatewayv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowChatAppConnections(ctx, nil, emit, opts).Wait()
	})
}

// useSetups is a hook that follows what each chat app still lacks, and which ones the catalog has.
func useSetups(c *state.Ctx) link.Data[*setupv1.ChatAppsResponse] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*setupv1.ChatAppsResponse), opts icebath.FollowOptions) error {
		return w.FollowChatApps(ctx, nil, emit, opts).Wait()
	})
}

// needing counts the chat apps that need the person.
func needing(c *state.Ctx) shell.Count {
	now, _ := useGateway(c).Value()
	n := 0
	for _, app := range now.GetApps() {
		if app.GetWaits() {
			n++
		}
	}
	return shell.Count{N: n, Urgent: n > 0}
}

// lacking returns the keys of the settings an app still needs before it can connect. The server says what is missing in a sentence
// (ChatApp.missing), which shows above the form, and names no key. This is the one place that reads the keys.
func lacking(*setupv1.ChatApp) []string { return nil }

// markOf is the mark for how an app stands. Its word is App.standing.
func markOf(app *gatewayv1.App) ui.State {
	if app.GetState() == gatewayv1.State_STATE_CONNECTED && app.GetWaits() {
		return ui.Attention
	}
	return map[gatewayv1.State]ui.State{gatewayv1.State_STATE_OFF: ui.Off, gatewayv1.State_STATE_INCOMPLETE: ui.Attention, gatewayv1.State_STATE_CONNECTING: ui.Working,
		gatewayv1.State_STATE_CONNECTED: ui.Good, gatewayv1.State_STATE_FAILED: ui.Failed, gatewayv1.State_STATE_ELSEWHERE: ui.Plain}[app.GetState()]
}

func can(app *gatewayv1.App, action gatewayv1.AppAction) bool {
	return slices.Contains(app.GetActions(), action)
}

// chatApps is the page of the chat apps: how each is connected, and the settings they share.
var chatApps = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "apps")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		} else {
			show("apps")
		}
	})
	return ui.Parts("Chat apps", state.Bind(at, show), ui.Part{ID: "apps", Label: "Apps", Content: appList(v)}, settingsform.Part("chat-apps", v))
})

// entry is a row of the chat apps: one of this profile, or one the catalog offers.
type entry struct {
	app   *gatewayv1.App
	setup *setupv1.ChatApp
	offer *setupv1.CatalogApp
}

const offered = "add/" // Starts the key of an app the catalog offers.

func (e entry) key() string {
	if e.offer != nil {
		return offered + e.offer.GetName()
	}
	return e.app.GetName()
}

func (e entry) row() ui.Row {
	if e.offer != nil {
		word := "can be added"
		if e.offer.GetInstalled() {
			word = "turned off"
		}
		return ui.Row{State: ui.Off, Name: e.offer.GetTitle(), About: e.offer.GetSummary(), Status: word}
	}
	about := e.app.GetAbout()
	if e.app.GetAccount() != "" {
		about = flat(e.app.GetAccount())
	}
	return ui.Row{State: markOf(e.app), Name: e.app.GetTitle(), About: about, Status: e.app.GetStanding()}
}

func (e entry) group() string {
	switch {
	case e.offer != nil:
		return "From the catalog"
	case e.app.GetWaits():
		return "Needs you"
	case e.app.GetState() == gatewayv1.State_STATE_OFF:
		return "Off"
	}
	return "On"
}

// owed is a sign-in a chat app needs, with the profile it was added to.
type owed struct {
	*signinv1.SignIn
	profile string
}

// turning is a chat app to turn on or off, and holding one whose tries to connect are stopped or go on.
type turning struct {
	name, title, section string
	on                   bool
}

// question asks before an app is turned on or off. GatewayService.Turn asks nothing itself, so what turning it on means comes from the
// setting that does the same, in the server's words, with the app's rule for people the agent does not know.
func (t turning) question(ctx context.Context, conn link.Conn) (*link.Question, error) {
	if !t.on {
		return &link.Question{Title: "Turn off " + t.title + "?", Text: "The agent stops answering there. The settings are kept, so it can be turned on again.", Yes: "Turn off", Danger: true}, nil
	}
	got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: t.section + ".enabled"})
	if err != nil {
		return nil, err
	}
	who, err := accessv1connect.NewAccessServiceClient(conn).List(ctx, &accessv1.ListRequest{})
	if err != nil {
		return nil, err
	}
	return &link.Question{Title: "Turn on " + t.title + "?", Text: strings.Join(some(got.GetSetting().GetConsent(), appOf(who, t.name).GetSummary()), " "), Yes: "Turn on", Danger: true}, nil
}

var appList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	nav, here, words, copied := state.Use(c, shell.Current), state.Use(c, ui.Here), link.Words(c), useCopy(c)
	l := state.Use(c, link.Current)
	links, setups, drafts := useGateway(c), useSetups(c), useDrafts(c)
	sending, send := state.UseState(c, "")
	account, sign := state.UseState[*owed](c, nil)

	turn := link.Do(c, link.Act[turning]{Name: "Turn the chat app on or off", Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
		if !link.Consented(ctx) {
			q, err := t.question(ctx, conn)
			return link.Outcome{Ask: q}, err
		}
		_, err := gatewayv1connect.NewGatewayServiceClient(conn).Turn(ctx, &gatewayv1.TurnRequest{App: t.name, On: t.on})
		return link.Outcome{}, err
	}})
	reconnect := link.Do(c, link.Act[turning]{Name: "Reconnect", Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
		_, err := gatewayv1connect.NewGatewayServiceClient(conn).Reconnect(ctx, &gatewayv1.ReconnectRequest{App: t.name})
		return link.Did(t.title + " connects again."), err
	}})
	hold := link.Do(c, link.Act[turning]{Name: "Change the tries to connect", Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
		done, err := gatewayv1connect.NewGatewayServiceClient(conn).Pause(ctx, &gatewayv1.PauseRequest{App: t.name, Paused: !t.on})
		return link.Did(done.GetMessage()), err
	}})
	fix := link.Task(c, link.Job[*gatewayv1.App, []string]{Name: "Fix the chat app", Ask: func(app *gatewayv1.App) *link.Question {
		return &link.Question{Title: "Fix " + app.GetTitle() + "?", Text: app.GetFixAsk(), Yes: "Fix it", Danger: true}
	}, Run: link.Drain(func(ctx context.Context, conn link.Conn, app *gatewayv1.App) (icebath.Stream[gatewayv1.FixResponse], error) {
		return gatewayv1connect.NewGatewayServiceClient(conn).Fix(ctx, &gatewayv1.FixRequest{App: app.GetName(), Consented: link.Consented(ctx)})
	}, func(_ *gatewayv1.App, told []string, m *gatewayv1.FixResponse) ([]string, *link.Outcome) {
		if m.GetSaid() != "" {
			out := link.Did(m.GetSaid())
			return told, &out
		}
		return append(slices.Clip(told), clean(m.GetProgress())), nil
	})})
	forget := link.Do(c, link.Act[*gatewayv1.App]{Name: "Remove the set-up", Call: unset})
	add := link.Do(c, link.Act[*setupv1.CatalogApp]{Name: "Add the chat app", Ask: func(o *setupv1.CatalogApp) *link.Question {
		if o.GetInstalled() {
			return nil
		}
		return &link.Question{Title: "Add " + o.GetTitle() + "?", Text: strings.Join(some(o.GetSummary(), o.GetDisclosure()), " ") + "\nThe server downloads it and runs it.", Yes: "Add it", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, o *setupv1.CatalogApp) (link.Outcome, error) {
		done, err := setupv1connect.NewChatAppsServiceClient(conn).Install(ctx, &setupv1.InstallAppRequest{Name: o.GetName()})
		if err != nil {
			return link.Outcome{}, err
		}
		out := link.Did(done.GetSaid())
		if len(done.GetWarnings()) > 0 {
			out.Tone, out.Detail = link.Warned, strings.Join(done.GetWarnings(), "\n")
		}
		// An app that signs in to its service has that sign-in with the server.
		accounts, err := signinv1connect.NewSignInServiceClient(conn).List(ctx, &signinv1.ListRequest{Subject: &signinv1.Subject{Kind: icebath.SignInExtension}})
		if err != nil {
			out.Tone, out.Next = link.Warned, "Whether it needs a sign-in could not be read. "+link.Sentence(err)
			return out, nil
		}
		for _, s := range accounts.GetSignIns() {
			if strings.HasPrefix(s.GetSubject().GetName(), done.GetExtension()+":") && s.GetState() == signinv1.State_STATE_SIGNED_OUT {
				sign(&owed{s, l.At(ctx).Profile})
				break
			}
		}
		return out, nil
	}})

	now, has := links.Value()
	known, _ := setups.Value()
	made := map[string]*setupv1.ChatApp{}
	for _, app := range known.GetApps() {
		made[app.GetName()] = app
	}
	var items []entry
	for _, app := range now.GetApps() {
		items = append(items, entry{app: app, setup: made[app.GetName()]})
	}
	slices.SortStableFunc(items, func(a, b entry) int { return strings.Index("NOo", a.group()[:1]) - strings.Index("NOo", b.group()[:1]) })
	for _, offer := range known.GetCatalog() {
		items = append(items, entry{offer: offer})
	}
	titled := func(name string) string {
		for _, app := range now.GetApps() {
			if app.GetName() == name {
				return app.GetTitle()
			}
		}
		return name
	}
	useWanted(c, wanted{v, has, func(argument string) {
		verb, name, _ := strings.Cut(argument, " ")
		switch {
		case settingsform.Asked(v) || verb == "catalog":
		case verb == "setup" && name != "":
			enter(here, "setup", name, "Set up "+titled(name))
		case verb == "bot" && name != "":
			enter(here, "bot", name, "The bot in "+titled(name))
		default:
			here.Open(verb, titled(verb))
		}
	}})

	commands := func(e entry) []ui.Command {
		if e.offer != nil {
			label := "Add it"
			if e.offer.GetInstalled() {
				label = "Turn it on"
			}
			k := ui.Do(label, "a", add, e.offer)
			k.Disabled = e.offer.GetBlocked() != ""
			return []ui.Command{k}
		}
		app, name, title := e.app, e.app.GetName(), e.app.GetTitle()
		setUp := ui.Can("Set up", "u", func() { enter(here, "setup", name, "Set up "+title) })
		var all []ui.Command
		if can(app, gatewayv1.AppAction_APP_ACTION_FIX) {
			all = append(all, ui.Do("Fix it", "f", fix, app))
		}
		all = append(all, setUp)
		if where := addressIn(app.GetNote()); where != "" {
			all = append(all, ui.Can("Open the link", "l", func() { l.Follow(where) }))
		}
		if can(app, gatewayv1.AppAction_APP_ACTION_RECONNECT) {
			all = append(all, ui.Do("Reconnect", "r", reconnect, turning{name, title, app.GetSection(), true}))
		}
		if app.GetState() == gatewayv1.State_STATE_FAILED {
			label := "Stop trying"
			if app.GetPaused() {
				label = "Try by itself again"
			}
			all = append(all, ui.Do(label, "p", hold, turning{name, title, app.GetSection(), app.GetPaused()}))
		}
		if app.GetState() == gatewayv1.State_STATE_CONNECTED {
			all = append(all, ui.Can("Send a message", "m", func() { send(name) }))
		}
		if app.GetState() != gatewayv1.State_STATE_OFF {
			all = append(all, ui.Can("Its chats", "c", func() { nav.Open("rooms", "chats "+name) }))
		}
		if app.GetWebhook() != "" {
			all = append(all, ui.Can("Copy the webhook address", "y", func() { copied("the webhook address", app.GetWebhook()) }))
		}
		all = append(all, ui.Can("Settings", "s", func() { nav.Setting(app.GetSection()) }))
		if can(app, gatewayv1.AppAction_APP_ACTION_TURN_OFF) {
			all = append(all, ui.Do("Turn off", "o", turn, turning{name, title, app.GetSection(), false}))
		} else if can(app, gatewayv1.AppAction_APP_ACTION_TURN_ON) && (e.setup.GetReady() || e.setup.GetLinks()) {
			all = append(all, ui.Do("Turn on", "o", turn, turning{name, title, app.GetSection(), true}))
		}
		return append(all, ui.Do("Remove the set-up", "x", forget, app))
	}
	list := ui.Show(links, func(*gatewayv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[entry]{Label: "Chat apps", Items: items, Key: entry.key, Row: entry.row, Group: entry.group, Commands: commands,
			Text: func(e entry) string { return e.key() + " " + e.app.GetAbout() },
			Detail: func(e entry) element.Node {
				if e.offer != nil {
					return offerDetail(e.offer)
				}
				var doing []string
				if on, going := fix.On(); going && on.GetName() == e.app.GetName() {
					doing = append([]string{"Working on it."}, fix.State()...)
				}
				return appDetail(words, e, doing)
			},
			Empty: ui.Empty("No chat apps", "Extensions bring chat apps.", ui.Can("Extensions", "e", func() { nav.Open("extensions", "") }))})
	})
	var trouble element.Node
	if setups.Err() != nil {
		trouble = ui.Status(ui.Attention, "What the apps still lack could not be read. "+link.Sentence(setups.Err()))
	}
	body := component.Col(ui.Filling(component.Props{Gap: 1}), gatewayBar(now), trouble, list)

	var open, dialog element.Node
	if verb, name := entered(here); verb != "" {
		at := slices.IndexFunc(items, func(e entry) bool { return e.key() == name })
		switch {
		case at < 0 && !has:
			open = component.Spinner(component.SpinnerProps{Label: "Loading"})
		case at < 0:
			open = ui.Status(ui.Failed, "This profile has no chat app "+name+".")
		case verb == "setup":
			open = setUp(setUpProps{entry: items[at], sections: sectionsOf(now), drafts: drafts, turn: turn})
		case verb == "bot":
			open = vendor(vendorProps{app: name, title: items[at].app.GetTitle()})
		}
	}
	switch {
	case account != nil:
		subject := account.GetSubject()
		shut := func() { sign(nil) }
		dialog = signin.Dialog(signin.DialogProps{Title: "Sign in to " + account.GetTitle(), Close: shut,
			Props: signin.Props{Profile: account.profile, Subject: icebath.SignInSubject{Kind: subject.GetKind(), Name: subject.GetName(), Account: subject.GetAccount()}, Done: func(*icebath.SignedIn) { shut() }}})
	case sending != "":
		dialog = message(messageProps{app: sending, title: titled(sending), shut: func() { send("") }})
	}
	return element.Fragment(layers(body, open), dialog)
})

func sectionsOf(now *gatewayv1.ListResponse) []string {
	all := make([]string, len(now.GetApps()))
	for i, app := range now.GetApps() {
		all[i] = app.GetSection()
	}
	return all
}

// unset turns an app off and takes every value in its section back to its default. It asks first, with what the server says each default
// takes away.
func unset(ctx context.Context, conn link.Conn, app *gatewayv1.App) (link.Outcome, error) {
	service := configv1connect.NewConfigServiceClient(conn)
	all, err := service.List(ctx, &configv1.ListRequest{})
	if err != nil {
		return link.Outcome{}, err
	}
	changed := slices.DeleteFunc(all.GetSettings(), func(x *configv1.Setting) bool {
		return !within(x, app.GetSection()) || !x.GetChanged() && !x.GetInvalid()
	})
	if !link.Consented(ctx) {
		text := []string{"It is turned off, and every value it has goes back to its default: its account, its keys, its chats and who may write there. None of it can be shown again, so keep a copy of what you need."}
		for _, x := range changed {
			if x.GetConsent() == "" {
				continue
			}
			said, err := service.Validate(ctx, &configv1.ValidateRequest{Key: x.GetKey(), Input: &configv1.ValidateRequest_Value{Value: x.GetDefaultValue()}})
			if err != nil {
				return link.Outcome{}, err
			}
			if said.GetRefusal() == icebath.DetailConfigConsent && !slices.Contains(text, x.GetConsent()) {
				text = append(text, x.GetConsent())
			}
		}
		return link.Outcome{Ask: &link.Question{Title: "Remove the set-up of " + app.GetTitle() + "?", Text: strings.Join(text, "\n"), Yes: "Remove", Danger: true}}, nil
	}
	if can(app, gatewayv1.AppAction_APP_ACTION_TURN_OFF) {
		if _, err := gatewayv1connect.NewGatewayServiceClient(conn).Turn(ctx, &gatewayv1.TurnRequest{App: app.GetName()}); err != nil {
			return link.Outcome{}, err
		}
	}
	var left []string
	for _, x := range changed {
		if _, err := service.Unset(ctx, &configv1.UnsetRequest{Key: x.GetKey(), Consented: true}); err != nil {
			left = append(left, x.GetTitle()+": "+link.Sentence(err))
		}
	}
	if len(left) > 0 {
		return link.Outcome{Tone: link.Warned, Said: "Some values of " + app.GetTitle() + " are still there.", Detail: strings.Join(left, "\n")}, nil
	}
	return link.Did(app.GetTitle() + " is as it was before it was set up."), nil
}

// service is the name of the background service that keeps the connections of the chat apps.
const service = "chatapps"

// gatewayBar says how many apps are connected and how the service that keeps the connections does, and restarts it.
var gatewayBar = component.New(func(c *state.Ctx, now *gatewayv1.ListResponse) element.Node {
	services := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*runnerv1.ServicesResponse), opts icebath.FollowOptions) error {
		return w.FollowBackgroundServices(ctx, nil, emit, opts).Wait()
	})
	control := link.Do(c, link.Act[string]{Name: "Restart the chat app connections", Ask: func(verb string) *link.Question {
		if verb != "restart" {
			return nil
		}
		return &link.Question{Title: "Restart the connections?", Text: "Every chat app is disconnected and connects again. A reply on its way there can be cut off.", Yes: "Restart", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, verb string) (link.Outcome, error) {
		done, err := runnerv1connect.NewRunnerServiceClient(conn).Control(ctx, &runnerv1.ControlRequest{Name: service, Verb: verb})
		if err != nil {
			return link.Outcome{}, err
		}
		return link.Judge(done.GetRefusal() == "", strings.Join(some(done.GetDone(), done.GetRefusal()), " "), done.GetHint()), nil
	}})
	parts := []element.Node{ui.Quiet(strconv.Itoa(int(now.GetConnected())) + " connected, " + strconv.Itoa(int(now.GetEnabled())) + " on")}
	all, _ := services.Value()
	var commands []ui.Command
	for _, s := range all.GetServices() {
		if s.GetName() != service || s.GetElsewhere() {
			continue
		}
		mark := map[string]ui.State{"well": ui.Good, "unwell": ui.Attention, "stopped": ui.Off, "failed": ui.Failed}[s.GetHealth()]
		parts = append(parts, ui.Status(mark, strings.Join(some("Connections: "+s.GetSaid(), s.GetUnwell()), ". ")))
		for _, k := range []struct{ verb, label string }{{"restart", "Restart"}, {"up", "Start"}} {
			if slices.Contains(s.GetVerbs(), k.verb) {
				commands = append(commands, ui.Do(k.label+" the connections", "g", control, k.verb))
				break
			}
		}
	}
	ui.UseCommands(c, commands...)
	return component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On, FlexShrink: off}, append(parts, ui.Buttons(false, commands...))...)
})

func appDetail(words *lang.Language, e entry, doing []string) element.Node {
	app := e.app
	var parts []element.Node
	if len(doing) > 0 {
		parts = append(parts, ui.Status(ui.Working, strings.Join(doing[max(0, len(doing)-6):], "\n")))
	}
	failed := app.GetState() == gatewayv1.State_STATE_FAILED
	if app.GetNote() != "" {
		parts = append(parts, ui.Status(ui.Attention, clean(app.GetNote())))
	}
	if app.GetProblem() != "" && failed {
		parts = append(parts, ui.Status(ui.Failed, clean(app.GetProblem())))
	}
	if app.GetAttention() {
		parts = append(parts, ui.Status(ui.Attention, "It has not connected for a while."))
	}
	if e.setup.GetMissing() != "" {
		parts = append(parts, ui.Status(ui.Attention, e.setup.GetMissing()))
	}
	if can(app, gatewayv1.AppAction_APP_ACTION_FIX) && app.GetFixAsk() != "" {
		parts = append(parts, component.Text(app.GetFixAsk(), ui.Prose))
	}
	parts = append(parts, component.Text(app.GetAbout(), ui.Prose))
	next := ""
	if failed {
		switch {
		case app.GetPaused():
			next = "Not by itself"
		case app.GetNext() != nil:
			next = words.Clock(app.GetNext().AsTime().Local())
		}
	}
	tries := ""
	if failed && app.GetAttempts() > 0 {
		tries = strconv.Itoa(int(app.GetAttempts()))
	}
	return column(append(parts, facts(ui.Fact{Label: "Account", Value: flat(app.GetAccount())}, ui.Fact{Label: "Since", Value: ago(words, app.GetSince())}, ui.Fact{Label: "Home chat", Value: e.setup.GetHome()},
		ui.Fact{Label: "Failing since", Value: when(words, app.GetFailing())}, ui.Fact{Label: "Tries", Value: tries}, ui.Fact{Label: "Next try", Value: next},
		ui.Fact{Label: "Webhook address", Value: app.GetWebhook()}))...)
}

func offerDetail(o *setupv1.CatalogApp) element.Node {
	var parts []element.Node
	if o.GetBlocked() != "" {
		parts = append(parts, ui.Status(ui.Attention, o.GetBlocked()))
	}
	return column(append(parts, component.Text(clean(strings.Join(some(o.GetSummary(), o.GetDisclosure()), " ")), ui.Prose),
		facts(ui.Fact{Label: "Trust", Value: o.GetBadge()}, ui.Fact{Label: "Reads its keys from", Value: strings.Join(o.GetNeeds(), ", ")}, ui.Fact{Label: "About it", Value: o.GetDocs()}, ui.Fact{Label: "Command", Value: o.GetInstall()}))...)
}
