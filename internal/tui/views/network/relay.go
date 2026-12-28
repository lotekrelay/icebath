package network

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The relay settings that the view changes.
const (
	relayEnabled   = "relay.enabled"
	relayProviders = "relay.providers"
)

// The relay view's tabs.
const (
	tabClients   = "clients"
	tabProviders = "providers"
	tabModels    = "models"
	tabDetails   = "details"
)

// relayPlace is the parsed view argument.
type relayPlace struct {
	tab    string
	client string // Client to select
	open   string // The dialog or page to open: "add", "edit" or "page"
	draft  clientDraft
}

// parseRelay parses the /relay argument: a verb with a client name and the verb's operands, or only a client name.
func parseRelay(arg string) relayPlace {
	verb, rest := split(arg)
	name := word(rest, 0)
	p := relayPlace{tab: tabClients, client: name}
	switch verb {
	case "", "help":
		p.client = ""
	case "status", "on", "off":
		p.client = ""
	case "models":
		p.tab, p.client = tabModels, ""
	case "providers":
		p.tab, p.client = tabProviders, ""
	case "add":
		p.open, p.client = "add", ""
		p.draft.name = name
		if len(rest) > 1 {
			p.draft.providers, p.draft.limit = limited(rest[1:])
		}
	case "limit", "allow":
		if name != "" {
			p.open = "edit"
		}
	case "renew", "remove":
		if name != "" {
			p.open = "page"
		}
	default:
		p.client = word(strings.Fields(arg), 0)
	}
	return p
}

// limited parses the words after a new client's name: the providers, then optionally the word limit and a number.
func limited(words []string) (providers []string, limit float64) {
	if n := len(words); n >= 2 && strings.EqualFold(words[n-2], "limit") {
		if parsed, err := strconv.Atoi(words[n-1]); err == nil && parsed >= 0 {
			return words[:n-2], float64(parsed)
		}
	}
	return words, 0
}

// relayService returns the client for the server's relay service.
func relayService(env *kit.Env) relayv1connect.RelayServiceClient {
	return relayv1connect.NewRelayServiceClient(env.Conn())
}

// useRelay follows the relay's status. It also returns a function that fetches the status right away.
func useRelay(c *state.Ctx) (kit.Query[*relayv1.StatusResponse], func(ctx context.Context) error) {
	env := kit.Use(c)
	live := kit.UseFollow(c, func(ctx context.Context, each func(*relayv1.StatusResponse)) *icebath.Follower {
		return env.Client.FollowRelay(ctx, &relayv1.StatusRequest{}, each, icebath.FollowOptions{}).Follower
	})
	return useAsked(c, live, func(ctx context.Context) (*relayv1.StatusResponse, error) {
		return relayService(env).Status(ctx, &relayv1.StatusRequest{})
	})
}

// relayView shows the relay: its status, its clients, and the providers and models it offers.
var relayView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	place := state.UseMemo(c, func() relayPlace { return parseRelay(arg) }, state.OnMount)
	relay, refresh := useRelay(c)
	now := relay.Value
	once(c, relay.Loaded, func() {
		switch place.open {
		case "add":
			askClient(env, now, nil, place.draft)
		case "edit":
			if client := clientNamed(now, place.client); client != nil {
				askClient(env, now, client, clientDraft{})
			}
		case "page":
			if client := clientNamed(now, place.client); client != nil {
				openClient(env, client.GetName())
			}
		}
	})
	return kit.Body(kit.BodyProps{
		About: kit.T("The relay lets other applications use your providers. Each application has its own key."),
		Actions: []kit.Action{
			relaySwitch(env, now),
			{Label: kit.T("Copy the address"), Key: "c", Disabled: now.GetBaseUrl() == "", Do: func() { env.Copy(now.GetBaseUrl()) }},
			{Label: kit.T("Settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, "relay") }},
			{Label: kit.T("Log"), Key: "l", Do: func() { env.Open("logs", "relay") }},
			{Label: kit.T("Reload"), Key: "r", Run: refresh},
		},
	}, kit.Load(relay, func(r *relayv1.StatusResponse) element.Node {
		return column(
			relayStanding(r),
			kit.Tabs(place.tab,
				kit.Tab{ID: tabClients, Label: kit.T("Clients"), Badge: count(len(r.GetClients())),
					Content: relayClients(relayClientsProps{relay: r, start: place.client})},
				kit.Tab{ID: tabProviders, Label: kit.T("Providers"), Content: relayOffers(r)},
				kit.Tab{ID: tabModels, Label: kit.T("Models"), Content: relayModels(offers(r))},
				kit.Tab{ID: tabDetails, Label: kit.T("Details"), Content: relayDetails(r)},
			),
		)
	}))
})

// relaySwitch returns the action that turns the relay on or off. Before turning it on, the user has to accept the server's notice.
func relaySwitch(env *kit.Env, r *relayv1.StatusResponse) kit.Action {
	set := func(on string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(ctx, &configv1.SetRequest{
				Key: relayEnabled, Value: on, Consented: on == "true",
			})
			if err == nil && answer.GetNote() != "" {
				env.Notify(style.Success, kit.T("Relay"), answer.GetNote())
			}
			return err
		}
	}
	if r.GetEnabled() {
		return kit.Action{
			Label: kit.T("Turn the relay off"), Key: "o", Tone: style.Danger,
			Confirm: kit.T("Turn the relay off? Applications that use it lose their connection. The clients and their keys are kept."),
			Run:     set("false"),
		}
	}
	return kit.Action{
		Label: kit.T("Turn the relay on"), Key: "o", Primary: true, Disabled: r == nil, Tone: style.Primary,
		Confirm: kit.T("%s Turn the relay on?", r.GetNotice()), Run: set("true"),
	}
}

// relayStanding says whether applications can reach the relay, and shows the problem if they cannot reach it.
func relayStanding(r *relayv1.StatusResponse) element.Node {
	var open element.Node
	if r.GetEnabled() && !r.GetLoopback() {
		open = kit.Banner(style.Warning, kit.T("Other computers can reach this address. Every request needs a key, which is sent without encryption."))
	}
	switch {
	case !r.GetEnabled():
		return kit.Banner(style.Neutral, kit.T("The relay is off. No application can use your providers."))
	case r.GetListening() && !r.GetHere():
		return stack(kit.Banner(style.Success, kit.T("The relay listens at %s. Another icebath process on the server's computer runs it.", r.GetBaseUrl())), open)
	case r.GetListening():
		return stack(kit.Banner(style.Success, kit.T("The relay listens at %s.", r.GetBaseUrl())), open)
	case r.GetStarting():
		return stack(kit.Banner(style.Primary, kit.T("The relay is starting. It will listen at %s.", r.GetBaseUrl())), open)
	}
	return stack(kit.Banner(style.Danger, kit.T("The relay is on, but it is not listening. %s", r.GetProblem())), open)
}

// offers returns a text that changes whenever the offered providers change, so that the models load again.
func offers(r *relayv1.StatusResponse) string {
	var names []string
	for _, p := range r.GetProviders() {
		if p.GetOffered() {
			names = append(names, p.GetName())
		}
	}
	return strings.Join(names, "\n")
}

// relayOffers shows the profile's providers in a table, with an action that starts or stops offering a provider to applications.
var relayOffers = component.New(func(c *state.Ctx, r *relayv1.StatusResponse) element.Node {
	env := kit.Use(c)
	providers := r.GetProviders()
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("This profile's providers. Choose which providers applications can use.")},
		lead(kit.Table(kit.TableProps[*relayv1.Provider]{
			Label: kit.T("Providers"), Items: providers, Key: (*relayv1.Provider).GetName, Filter: len(providers) > 8,
			Selected: useRow(c, providers, (*relayv1.Provider).GetName, ""),
			Empty:    kit.T("This profile has no providers yet. Add a provider in the providers view."),
			Columns: []kit.Column[*relayv1.Provider]{
				{Title: kit.T("Provider"), Width: style.Fr(2), Text: (*relayv1.Provider).GetTitle},
				{Title: kit.T("Name"), Width: style.Fr(2), Quiet: true, Text: (*relayv1.Provider).GetName},
				{Title: kit.T("Offered"), Width: 10, Text: func(p *relayv1.Provider) string { return offered(p) },
					Tone: func(p *relayv1.Provider) style.Tone {
						if p.GetOffered() {
							return style.Success
						}
						return style.Neutral
					}},
			},
			Actions: func(p *relayv1.Provider) []kit.Action {
				label := kit.T("Offer to applications")
				if p.GetOffered() {
					label = kit.T("Stop offering")
				}
				return []kit.Action{{Label: label, Key: "p", Run: func(ctx context.Context) error { return offer(ctx, env, providers, p) }}}
			},
		})))
})

// offered says whether the relay offers a provider.
func offered(p *relayv1.Provider) string {
	if p.GetOffered() {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// offer starts or stops offering a provider through the relay. An empty list in the setting means that every provider is offered.
func offer(ctx context.Context, env *kit.Env, all []*relayv1.Provider, p *relayv1.Provider) error {
	if p.GetOffered() && !slices.ContainsFunc(all, func(o *relayv1.Provider) bool { return o.GetOffered() && o != p }) {
		return errors.New(kit.T("This is the only provider the relay offers. To stop offering it, turn the relay off."))
	}
	note, err := changeList(ctx, env, relayProviders, func(now []string) []string {
		if len(now) == 0 {
			for _, o := range all {
				now = append(now, o.GetName())
			}
		}
		if p.GetOffered() {
			return slices.DeleteFunc(now, func(name string) bool { return name == p.GetName() })
		}
		return append(now, p.GetName())
	})
	if err == nil {
		env.Notify(style.Success, p.GetTitle(), kit.Or(note, kit.T("Saved.")))
	}
	return err
}

// relayModels is the list of models that applications can request from the relay. Its props are the text that offers returns.
var relayModels = component.New(func(c *state.Ctx, offers string) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*relayv1.ModelsResponse, error) {
		return relayService(env).Models(ctx, &relayv1.ModelsRequest{})
	}, offers)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Applications use these names to choose a model. Each name starts with the provider."),
		Actions: []kit.Action{{Label: kit.T("Reload models"), Key: "m", Do: listed.Reload}},
	}, kit.Load(listed, func(r *relayv1.ModelsResponse) element.Node {
		return lead(modelTable(r.GetModels()))
	}))
})

// modelTable shows model names in a table.
var modelTable = component.New(func(c *state.Ctx, models []string) element.Node {
	env := kit.Use(c)
	self := func(model string) string { return model }
	return kit.Table(kit.TableProps[string]{
		Label: kit.T("Models"), Items: models, Key: self, Filter: len(models) > 8, Selected: useRow(c, models, self, ""),
		Empty: kit.T("The relay has no models to offer yet. Check that a provider is set up and that the relay offers it."),
		Columns: []kit.Column[string]{
			{Title: kit.T("Model"), Width: style.Fr(3), Text: self},
			{Title: kit.T("Provider"), Width: style.Fr(1), Quiet: true, Text: func(model string) string {
				provider, _, _ := strings.Cut(model, "/")
				return provider
			}},
		},
		OnOpen: env.Copy,
		Actions: func(model string) []kit.Action {
			return []kit.Action{{Label: kit.T("Copy the name"), Key: "y", Do: func() { env.Copy(model) }}}
		},
	})
})

// relayDetails shows the relay's address and the information for setting up an application.
func relayDetails(r *relayv1.StatusResponse) element.Node {
	reach := kit.T("Only the server's computer")
	if !r.GetLoopback() {
		reach = kit.T("Other computers too")
	}
	return scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Base URL"), Value: r.GetBaseUrl(), Hint: kit.T("Enter this address in the application's settings.")},
			kit.Fact{Label: kit.T("Listens at"), Value: r.GetAddress()},
			kit.Fact{Label: kit.T("Reachable from"), Value: reach},
			kit.Fact{Label: kit.T("Log file"), Value: r.GetLog()},
		),
		kit.Section(kit.T("Set up an application"), component.Text(kit.T("Add a client for the application, then give the application the base URL, "+
			"the client's key and a name from the list of models. The application can use the OpenAI or the Anthropic API format."))),
		kit.Section(kit.T("Terms"), component.Text(r.GetNotice())),
	)
}
