package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	relayv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// relayView shows the relay that serves the profile's providers to other applications, and the applications that hold its keys.
func relayView() View {
	return View{
		Target: "relay", Title: "Relay", About: "Serve this profile's providers to other applications, each with its own key",
		Group: GroupChannels, Words: "proxy compatible api key clients applications share providers base url",
		Render: func(open Open) m.Node { return relayPage(open) },
	}
}

// The relay's settings: the view turns the relay on and off and chooses its providers with them.
const (
	// relaySection is the relay's settings section key
	relaySection = "relay"
	// relayEnabled turns the relay on
	relayEnabled = relaySection + ".enabled"
	// relayProviders lists the providers the relay offers, and an empty list offers every provider
	relayProviders = relaySection + ".providers"
)

// relayLimit says how many requests a minute a client may send.
func relayLimit(w *lang.Language, limit int32) string {
	if limit <= 0 {
		return w.T("No limit")
	}
	return w.N(limit, "%d request a minute", "%d requests a minute", limit)
}

// relayProviderTitles returns the titles of the providers a client may use, by their names.
func relayProviderTitles(w *lang.Language, names []string, providers []*relayv1.Provider) string {
	if len(names) == 0 {
		return w.T("Every provider the relay offers")
	}
	titles := make([]string, 0, len(names))
	for _, name := range names {
		title := name
		for _, provider := range providers {
			if provider.GetName() == name {
				title = cmp.Or(provider.GetTitle(), name)
			}
		}
		titles = append(titles, title)
	}
	return w.List(titles...)
}

// relayPage draws the relay's state, its clients with their usage, the providers it offers and the model IDs it serves, and turns
// the relay on and off, makes and renews client keys, limits clients and removes them.
var relayPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	words := strings.Fields(open.Argument)
	verb := ""
	if len(words) > 0 {
		verb, words = strings.ToLower(words[0]), words[1:]
	}
	first := "status"
	switch verb {
	case "add", "renew", "remove", "limit", "allow":
		first = "clients"
	case "models":
		first = "models"
	}
	tab, setTab := m.UseState(c, first)
	added, setAdded := m.UseState(c, "")
	acted := m.UseRef(c, false)
	// The server sends the relay's status again whenever it changes: its listener, a problem, a client, a request or a setting.
	held, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(chatappsHeld[relayv1.StatusResponse])) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return chatappsFollow(ctx, each, func(got func(*relayv1.StatusResponse), opts icebath.FollowOptions) func() {
			return client.FollowRelay(ctx, &relayv1.StatusRequest{}, got, opts).Stop
		})
	})
	relay := held.value
	providers := relay.GetProviders()
	ready := relay != nil
	starting := relay.GetStarting()
	// The model IDs follow the providers the relay offers, so the list reloads when they change.
	offered := make([]string, 0, len(providers))
	for _, provider := range providers {
		if provider.GetOffered() {
			offered = append(offered, provider.GetName())
		}
	}
	models := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]string, error) {
		if tab != "models" {
			return nil, nil
		}
		answer, err := relayv1connect.NewRelayServiceClient(conn).Models(ctx, &relayv1.ModelsRequest{})
		return answer.GetModels(), err
	}, nil, tab, strings.Join(offered, " "))
	reread := kit.Action{Key: "R", Title: w.T("refresh"), Run: models.Reload}
	// set saves value as the setting key, with the consent the user gave.
	set := func(ctx context.Context, key string, value any, consented bool) error {
		encoded, err := icebath.EncodeValue(value)
		if err != nil {
			return err
		}
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*configv1.SetResponse, error) {
			return configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: key, Value: encoded, Consented: consented})
		})
		if err != nil {
			return err
		}
		if note := answer.GetNote(); note != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Relay"), Text: note, Key: "relay-set"})
		}
		return nil
	}
	turn := func(on bool) {
		if on {
			reach := w.T("Applications on this host with a key can reach your providers there.")
			if !relay.GetLoopback() {
				reach = w.T("Applications on other hosts on the network with a key can reach your providers there too.")
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn the relay on?"), Detail: relay.GetBaseUrl(), Action: w.T("Turn on"), Close: close,
					About: strings.TrimSpace(reach + " " + relay.GetNotice()),
					Run:   func(ctx context.Context) error { return set(ctx, relayEnabled, true, true) }})
			})
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn the relay off?"), Action: w.T("Turn off"), Close: close,
				About: w.T("Applications that reach your providers through the relay stop getting answers. Their keys are kept."),
				Run:   func(ctx context.Context) error { return set(ctx, relayEnabled, false, false) }})
		})
	}
	// reveal shows a key the relay just made for the client name, which the relay never shows again.
	reveal := func(name, key string) {
		nav.Ask(func(close func()) m.Node {
			return chatappsReveal(chatappsRevealProps{title: w.T("Key for %s", name), value: key, close: close,
				about: w.T("Copy the key now. The relay keeps only a hash, so this is the one time you see it."),
				facts: []kit.Fact{
					{Name: w.T("Base URL"), Value: relay.GetBaseUrl(), Code: true},
					{Name: w.T("Model IDs"), Value: w.T("Written as provider/model. The Models tab lists them.")},
				}})
		})
	}
	// pick asks which providers a client may use, where marking nothing allows every provider the relay offers, and passes them to then.
	pick := func(heading, action string, chosen []string, then func(ctx context.Context, picked []string) error) {
		options := make([]kit.Option, 0, len(providers))
		for _, provider := range providers {
			about := ""
			if !provider.GetOffered() {
				about = w.T("The relay does not offer it")
			}
			options = append(options, kit.Option{Value: provider.GetName(), Title: cmp.Or(provider.GetTitle(), provider.GetName()), About: about,
				Badge: provider.GetName()})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Many(kit.ManyProps{Title: heading, Options: options, Chosen: chosen, Action: action, Close: close,
				About:  w.T("Select providers to restrict access, or leave all unmarked to allow every provider the relay offers."),
				Submit: then})
		})
	}
	add := func(name string, chosen []string, limit string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Add an application"), Action: w.T("Next"), Close: close,
				About: w.T("Each application gets its own key, so you can track its usage and revoke it independently."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Hint: w.T("editor"), Value: name, Needed: true,
						Help: w.T("Up to 40 letters, digits, dots, dashes or underscores.")},
					{Key: "limit", Label: w.T("Requests a minute"), Hint: w.T("No limit"), Value: limit,
						Help: w.T("How many requests a minute the application may send. Leave it out for no limit.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					name := strings.TrimSpace(values["name"])
					limit, err := relayNumber(w, values["limit"])
					if err != nil {
						return err
					}
					create := func(ctx context.Context, picked []string) error {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*relayv1.KeyResponse, error) {
							return relayv1connect.NewRelayServiceClient(conn).AddClient(ctx, &relayv1.AddClientRequest{Name: name, Providers: picked,
								Limit: limit, RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						// The list of applications opens on the one just added, under the dialog that shows its key.
						setAdded(name)
						setTab("clients")
						reveal(name, answer.GetKey())
						return nil
					}
					if len(providers) == 0 {
						return create(ctx, nil)
					}
					pick(w.T("Providers for %s", name), w.T("Create key"), chosen, create)
					return nil
				}})
		})
	}
	renew := func(name string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Replace the key for %s?", name), Danger: true, Action: w.T("Replace key"), Close: close,
				About: w.T("The old key stops working at once. The application needs the new key to reach the relay."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*relayv1.KeyResponse, error) {
						return relayv1connect.NewRelayServiceClient(conn).RenewClient(ctx, &relayv1.ClientRequest{Name: name, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					reveal(name, answer.GetKey())
					return nil
				}})
		})
	}
	remove := func(name string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", name), Danger: true, Action: w.T("Remove"), Close: close,
				About: w.T("Its key stops working at once, and its usage totals are deleted with it."),
				Run: func(ctx context.Context) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*relayv1.RemoveClientResponse, error) {
						return relayv1connect.NewRelayServiceClient(conn).RemoveClient(ctx, &relayv1.ClientRequest{Name: name, RequestId: uuid.NewString()})
					})
					return err
				}})
		})
	}
	update := func(ctx context.Context, request *relayv1.UpdateClientRequest) error {
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*relayv1.UpdateClientResponse, error) {
			return relayv1connect.NewRelayServiceClient(conn).UpdateClient(ctx, request)
		})
		if err != nil {
			return err
		}
		saved := answer.GetClient()
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Relay"), Key: "relay-update",
			Text: w.T("Saved %[1]s: %[2]s, %[3]s.", saved.GetName(), relayLimit(w, saved.GetLimit()),
				relayProviderTitles(w, saved.GetProviders(), providers))})
		return nil
	}
	limit := func(name string, now int32, typed string) {
		value := typed
		if value == "" && now > 0 {
			value = strconv.Itoa(int(now))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Requests a minute for %s", name), Value: value, Hint: w.T("No limit"), Action: w.T("Save"),
				About: w.T("How many requests a minute the application may send. Leave it out for no limit."), Close: close,
				Submit: func(ctx context.Context, typed string) error {
					limit, err := relayNumber(w, typed)
					if err != nil {
						return err
					}
					return update(ctx, &relayv1.UpdateClientRequest{Name: name, Limit: &limit})
				}})
		})
	}
	allow := func(name string, chosen []string) {
		pick(w.T("Providers for %s", name), w.T("Save"), chosen, func(ctx context.Context, picked []string) error {
			return update(ctx, &relayv1.UpdateClientRequest{Name: name, ReplaceProviders: true, Providers: picked})
		})
	}

	// Each /relay verb that asks for something opens its dialog once the status was read.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		name := ""
		if len(words) > 0 {
			name = words[0]
		}
		var now *relayv1.Client
		for _, client := range relay.GetClients() {
			if strings.EqualFold(client.GetName(), name) {
				now = client
			}
		}
		switch {
		case verb == "on" && !relay.GetEnabled():
			turn(true)
		case verb == "off" && relay.GetEnabled():
			turn(false)
		case verb == "add":
			chosen, typed := []string(nil), ""
			if len(words) > 1 {
				chosen = words[1:]
				if n := len(chosen); n >= 2 && strings.EqualFold(chosen[n-2], "limit") {
					typed, chosen = chosen[n-1], chosen[:n-2]
				}
			}
			add(name, chosen, typed)
		case now == nil:
		case verb == "renew":
			renew(now.GetName())
		case verb == "remove":
			remove(now.GetName())
		case verb == "limit":
			typed := ""
			if len(words) > 1 {
				typed = words[1]
			}
			limit(now.GetName(), now.GetLimit(), typed)
		case verb == "allow":
			allow(now.GetName(), now.GetProviders())
		}
		return nil
	}, ready)

	note := w.T("Off")
	switch {
	case relay.GetEnabled() && relay.GetListening():
		note = w.T("Listening at %s", relay.GetBaseUrl())
	case starting:
		note = w.T("Starting")
	case relay.GetEnabled():
		note = w.T("On, not listening")
	}
	if !ready {
		note = ""
	}
	page := kit.PageProps{Title: w.T("Relay"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close,
		Busy: run.Busy,
		Tabs: []kit.Tab{
			{ID: "status", Title: w.T("Status")},
			{ID: "clients", Title: w.T("Applications"), Count: len(relay.GetClients())},
			{ID: "providers", Title: w.T("Providers"), Count: len(providers)},
			{ID: "models", Title: w.T("Models"), Count: len(models.Value)},
		}}
	newKey := kit.Action{Key: "n", Title: w.T("add application"), Run: func() { add("", nil, "") }}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(relaySection) }}
	loading := !ready && held.problem == ""

	switch tab {
	case "clients":
		page.Actions = []kit.Action{newKey, settings}
		choose := added
		if choose == "" && len(words) > 0 {
			choose = words[0]
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*relayv1.Client]{
			Page: page, ID: "relay-clients", Items: relay.GetClients(), Choose: choose,
			Empty: kit.EmptyProps{Loading: loading, Problem: held.problem, Title: w.T("No application has a key yet"),
				About:  w.T("Give each application that should reach your providers through the relay its own key."),
				Action: &kit.Action{Title: w.T("Add an application"), Run: newKey.Run}},
			Row: func(client *relayv1.Client) kit.Row {
				row := kit.Row{Key: client.GetName(), Title: client.GetName(), Tone: core.ToneGood,
					Note: w.N(client.GetRequests(), "%d request", "%d requests", client.GetRequests())}
				if last := chatappsTime(client.GetLast()); !last.IsZero() {
					row.Note = w.T("%[1]s, last %[2]s", row.Note, kit.Since(w, last))
				}
				switch {
				case client.GetRequests() == 0:
					row.Tone = core.ToneInfo
				case client.GetRefused() > 0:
					row.Tone = core.ToneWarn
				}
				if client.GetLimit() > 0 {
					row.Badge = w.T("%d a minute", client.GetLimit())
				}
				return row
			},
			Detail: func(client *relayv1.Client) m.Node {
				made := ""
				if at := chatappsTime(client.GetMade()); !at.IsZero() {
					made = w.T("Added %s", roomsClock(w, at))
				}
				refused := ""
				if client.GetRefused() > 0 {
					refused = w.Number(client.GetRefused())
				}
				usage := []kit.Fact{
					{Name: w.T("Requests"), Value: w.Number(client.GetRequests())},
					{Name: w.T("Refused"), Value: refused, Tone: core.ToneWarn},
					{Name: w.T("Last request"), Value: kit.Since(w, chatappsTime(client.GetLast()))},
					{Name: w.T("Cost"), Value: kit.Cost(client.GetCost())},
					{Name: w.T("Limit"), Value: relayLimit(w, client.GetLimit())},
					{Name: w.T("Providers"), Value: relayProviderTitles(w, client.GetProviders(), providers)},
				}
				var tokens []kit.Fact
				if client.GetRequests() > 0 {
					tokens = []kit.Fact{
						{Name: w.T("Read"), Value: kit.Short(client.GetInput())},
						{Name: w.T("Written"), Value: kit.Short(client.GetOutput())},
						{Name: w.T("Read from cache"), Value: kit.Short(client.GetCacheRead())},
						{Name: w.T("Reasoning"), Value: kit.Short(client.GetReasoning())},
					}
				}
				// The two sheets share one name column, so their values start in one line.
				width := kit.FactsWidth(usage, tokens)
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, client.GetName(), made),
					kit.FactsWide(usage, width),
					kit.Part(th, w.T("Tokens"), chatappsShown(client.GetRequests() > 0, kit.FactsWide(tokens, width))),
				)
			},
			Actions: func(client *relayv1.Client) []kit.Action {
				name := client.GetName()
				return []kit.Action{
					{Key: "u", Title: w.T("replace key"), Run: func() { renew(name) }},
					{Key: "e", Title: w.T("edit limit"), Run: func() { limit(name, client.GetLimit(), "") }},
					{Key: "p", Title: w.T("providers"), Off: off(len(providers) == 0, w.T("The profile has no providers yet.")),
						Run: func() { allow(name, client.GetProviders()) }},
					{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { remove(name) }},
				}
			},
		})).Key("clients")
	case "providers":
		page.Actions = []kit.Action{{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(relayProviders) }}}
		var all, serving []string
		for _, provider := range providers {
			all = append(all, provider.GetName())
			if provider.GetOffered() {
				serving = append(serving, provider.GetName())
			}
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*relayv1.Provider]{
			Page: page, ID: "relay-providers", Items: providers,
			Empty: kit.EmptyProps{Loading: loading, Problem: held.problem, Title: w.T("The profile has no providers yet"),
				About:  w.T("The relay serves the providers this profile connects. Add a provider under Providers."),
				Action: &kit.Action{Title: w.T("Open providers"), Run: func() { nav.Open("providers", "") }}},
			Row: func(provider *relayv1.Provider) kit.Row {
				row := kit.Row{Key: provider.GetName(), Title: cmp.Or(provider.GetTitle(), provider.GetName()), Note: provider.GetName(),
					Tone: core.ToneGood, Badge: w.T("offered")}
				if !provider.GetOffered() {
					row.Dim, row.Plain, row.Badge = true, true, w.T("not offered")
				}
				return row
			},
			Detail: func(provider *relayv1.Provider) m.Node {
				state := w.T("The relay offers it to applications.")
				if !provider.GetOffered() {
					state = w.T("The relay keeps it from applications.")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(provider.GetTitle(), provider.GetName()), state),
					kit.Facts([]kit.Fact{{Name: w.T("Name"), Value: provider.GetName(), Code: true}}))
			},
			Actions: func(provider *relayv1.Provider) []kit.Action {
				name := provider.GetName()
				next := slices.DeleteFunc(slices.Clone(serving), func(have string) bool { return have == name })
				title := w.T("stop offering")
				if !provider.GetOffered() {
					next, title = append(slices.Clone(serving), name), w.T("offer")
				}
				flip := func() {
					run.Do(w.T("Relay"), func(ctx context.Context, _ core.Conn) error {
						if len(next) == len(all) {
							return set(ctx, relayProviders, []string{}, false)
						}
						return set(ctx, relayProviders, next, false)
					})
				}
				why := off(len(next) == 0, w.T("The relay must offer at least one provider. Turning the relay off stops offering them all."))
				return []kit.Action{
					{Key: "enter", Also: []string{"space"}, Title: title, Main: true, Off: why, Run: flip},
				}
			},
		})).Key("providers")
	case "models":
		page.Actions = []kit.Action{reread}
		return m.Fragment(kit.Browse(kit.BrowseProps[string]{
			Page: page, ID: "relay-models", Items: models.Value, Wide: true,
			Empty: kit.EmptyProps{Loading: !models.Ready && models.Problem == "", Problem: models.Problem, Title: w.T("There are no models to offer yet"),
				About:  w.T("Applications ask for a model as provider/model. Check which providers the relay offers and the models they have."),
				Action: &kit.Action{Title: w.T("Show the providers"), Run: func() { setTab("providers") }}},
			Row: func(model string) kit.Row {
				provider, _, _ := strings.Cut(model, "/")
				return kit.Row{Key: model, Title: model, Group: provider, Plain: true}
			},
			Detail: func(model string) m.Node {
				provider, name, _ := strings.Cut(model, "/")
				title := provider
				for _, offered := range providers {
					if offered.GetName() == provider {
						title = cmp.Or(offered.GetTitle(), provider)
					}
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, model, w.T("Applications ask for this model by this ID.")),
					kit.Facts([]kit.Fact{
						{Name: w.T("Provider"), Value: title},
						{Name: w.T("Model"), Value: name, Code: true},
					}))
			},
			Actions: func(model string) []kit.Action {
				copyModel := func() {
					clip.Copy(model)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Relay"), Text: w.T("Copied %s.", model), Key: "relay-copy"})
				}
				return []kit.Action{
					{Key: "enter", Also: []string{"c"}, Title: w.T("copy"), Main: true, Run: copyModel},
				}
			},
		})).Key("models")
	}

	var power kit.Action
	if relay.GetEnabled() {
		power = kit.Action{Key: "space", Title: w.T("turn off"), Run: func() { turn(false) }}
	} else {
		power = kit.Action{Key: "space", Title: w.T("turn on"), Main: true, Run: func() { turn(true) }}
	}
	copyURL := kit.Action{Key: "c", Title: w.T("copy base URL"), Off: off(relay.GetBaseUrl() == "", w.T("The relay has no address yet.")), Run: func() {
		clip.Copy(relay.GetBaseUrl())
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Relay"), Text: w.T("Copied %s.", relay.GetBaseUrl()), Key: "relay-copy"})
	}}
	page.Actions = []kit.Action{power, newKey, copyURL, settings}
	if !ready {
		return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: loading, Problem: held.problem,
			Action: &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}}))).Key("status")
	}
	heading, about, tone := w.T("The relay is off"), w.T("Turn it on to let applications with a key reach your providers."), core.ToneInfo
	switch {
	case relay.GetEnabled() && relay.GetListening():
		heading, about, tone = w.T("The relay is on"), w.T("Applications with a key reach your providers at the base URL."), core.ToneGood
	case starting:
		heading, about, tone = w.T("The relay is starting"), w.T("It listens at the base URL in a moment."), core.ToneInfo
	case relay.GetEnabled():
		heading, about, tone = w.T("The relay is on but does not listen"), relay.GetProblem(), core.ToneError
	}
	state := w.T("Off")
	switch {
	case relay.GetEnabled() && relay.GetListening():
		state = w.As("network", "Listening")
	case starting:
		state = w.T("Starting")
	case relay.GetEnabled():
		state = w.T("Not listening")
	}
	reach := w.T("This host only")
	if !relay.GetLoopback() {
		reach = w.T("Other hosts on the network too")
	}
	served := ""
	if relay.GetListening() {
		served = w.T("Another icebath process")
		if relay.GetHere() {
			served = w.T("This icebath process")
		}
	}
	return m.Fragment(kit.Page(page, kit.Scroll("relay-status",
		kit.Heading(th, heading, about),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: tone},
			{Name: w.T("Base URL"), Value: relay.GetBaseUrl(), Code: true},
			{Name: w.T("Address"), Value: relay.GetAddress(), Code: true},
			{Name: w.T("Reachable from"), Value: reach},
			{Name: w.T("Served by"), Value: served},
			{Name: w.T("Problem"), Value: relay.GetProblem(), Tone: core.ToneError},
			{Name: w.T("Applications"), Value: w.Number(len(relay.GetClients()))},
			{Name: w.T("Log"), Value: kit.Tilde(relay.GetLog()), Code: true},
		}),
		kit.Part(th, w.T("Provider terms"), kit.Quiet(th, relay.GetNotice())),
		kit.Buttons("relay-act", power, newKey, copyURL, settings),
	))).Key("status")
})

// relayNumber reads a number of requests a minute the user typed, where nothing is no limit.
func relayNumber(w *lang.Language, typed string) (int32, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(typed)
	if err != nil || n < 0 || n > 1<<31-1 {
		return 0, errors.New(w.T("Type a whole number, or leave it out for no limit."))
	}
	return int32(n), nil
}
