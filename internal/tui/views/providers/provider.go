package providers

import (
	"context"
	"slices"
	"strings"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type pageProps struct {
	desk
	name  string // Provider to show
	part  string // Initial tab
	leave func() // Called after the provider is removed
}

// providerPage is a provider's page. It shows the provider's status, accounts, models, limits, timeouts and usage.
var providerPage = component.New(func(c *state.Ctx, props pageProps) element.Node {
	d := props.desk
	listed := useProviders(c, d)
	// A new title also changes the provider's name, so the page follows the new name. Until the list includes that name, the page shows
	// the provider from the rename's answer.
	name, follow := state.UseState(c, props.name)
	moved, setMoved := state.UseState[*providerv1.Provider](c, nil)
	found := named(listed.Value.GetProviders(), name)
	state.UseEffect(c, func() state.Cleanup {
		if found != nil && moved != nil {
			setMoved(nil)
		}
		return nil
	}, state.On(found != nil, moved != nil))
	renamed := func(p *providerv1.Provider) {
		setMoved(p)
		follow(p.GetName())
	}
	return kit.Load(listed, func(r *providerv1.ListResponse) element.Node {
		p := found
		if p == nil && moved.GetName() == name {
			p = moved
		}
		if p == nil {
			return kit.Empty(kit.T("The provider %s no longer exists.", name))
		}
		primary := ""
		if r.GetPrimaryProvider() == p.GetName() {
			primary = r.GetPrimaryModel()
		}
		var starts element.Node
		if primary != "" {
			starts = kit.Badge(kit.T("New sessions"), style.Primary)
		}
		one := oneProps{desk: d, provider: p, primary: primary}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1, Padding: style.XY(1, 0)})},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(p.GetDisplayName()), kit.Badge(p.GetState(), standing(p)), starts),
			kit.Tabs(props.part,
				kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: overview(overviewProps{oneProps: one, renamed: renamed, leave: props.leave})},
				kit.Tab{ID: tabAccounts, Label: kit.T("Accounts"), Badge: count(len(p.GetAccounts())), Content: accounts(one)},
				kit.Tab{ID: tabModels, Label: kit.T("Models"), Content: models(one)},
				kit.Tab{ID: tabLimits, Label: kit.T("Limits"), Content: limits(limitsProps{desk: d, listed: []*providerv1.Provider{p}, one: true})},
				kit.Tab{ID: tabTimeouts, Label: kit.T("Timeouts"), Badge: count(len(p.GetModelTimeouts())), Content: timeouts(one)},
				kit.Tab{ID: tabUsage, Label: kit.T("Usage"), Content: usage(one)},
			),
		)
	})
})

// oneProps are the props for components that show part of a single provider.
type oneProps struct {
	desk
	provider *providerv1.Provider
	primary  string // Model for new sessions, or empty if they use another provider
}

type overviewProps struct {
	oneProps
	renamed func(*providerv1.Provider)
	leave   func()
}

// overview shows a provider's status and all of its actions.
var overview = component.New(func(c *state.Ctx, props overviewProps) element.Node {
	p := props.provider
	var why, instead element.Node
	if !p.GetReady() && !p.GetDisabled() && p.GetWhy() != "" {
		why = kit.Banner(style.Warning, p.GetWhy())
	}
	if p.GetInstead() != "" {
		instead = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Quiet(p.GetInstead()), kit.Buttons(kit.Action{
			Label: kit.T("Open the setting"), Hidden: p.GetInsteadOf() == "",
			Do: func() { props.env.Open(kit.SettingsView, props.within(p.GetInsteadOf())) },
		}))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This provider"), Actions: props.providerActions(p, true, props.renamed, props.leave)},
		scroll(why, instead, kit.Facts(providerFacts(p, props.primary)...), checked(props.oneProps)))
})

// providerFacts returns the details on a provider's page.
func providerFacts(p *providerv1.Provider, primary string) []kit.Fact {
	offered := kit.T("All listed models")
	if chosen := offeredModels(p); len(chosen) > 0 {
		offered = strings.Join(chosen, ", ")
	}
	if p.GetHidden() {
		offered = kit.T("None, the provider is hidden in the model picker")
	}
	where := ""
	switch {
	case p.GetLocal():
		where = kit.T("On your own hardware")
	case p.GetAggregator():
		where = kit.T("A gateway to models from many vendors")
	}
	return []kit.Fact{
		{Label: kit.T("State"), Value: kit.Or(p.GetStanding(), p.GetState()), Tone: standing(p)},
		{Label: kit.T("Model for new sessions"), Value: primary},
		{Label: kit.T("Default model"), Value: kit.Or(p.GetDefaultModel(), kit.T("Not set"))},
		{Label: kit.T("Offered models"), Value: offered},
		{Label: kit.T("Account"), Value: accountInUse(p)},
		{Label: kit.T("Key source"), Value: origin(p.GetCredentialOrigin(), p.GetCredentialSource())},
		{Label: kit.T("Also found"), Value: origin(p.GetOutsideOrigin(), p.GetOutsideSource())},
		{Label: kit.T("Ignored"), Value: strings.Join(p.GetIgnored(), ", ")},
		{Label: kit.T("Address"), Value: p.GetBaseUrl()},
		{Label: kit.T("Kind"), Value: p.GetSpec()},
		{Label: kit.T("Description"), Value: p.GetDescription()},
		{Label: kit.T("Where it runs"), Value: where},
		{Label: kit.T("Request format"), Value: p.GetApiMode()},
		{Label: kit.T("Key variables"), Value: strings.Join(p.GetKeyEnv(), ", ")},
		{Label: kit.T("Get a key at"), Value: p.GetSignupUrl()},
		{Label: kit.T("Name in settings"), Value: p.GetName()},
	}
}

// origin describes a key's or a sign-in's source.
func origin(from providerv1.Origin, source string) string {
	switch from {
	case providerv1.Origin_ORIGIN_SAVED:
		return kit.T("Saved in the profile")
	case providerv1.Origin_ORIGIN_ENVIRONMENT:
		return kit.T("The environment variable %s", source)
	case providerv1.Origin_ORIGIN_EXTERNAL:
		return kit.T("Another program, %s", source)
	case providerv1.Origin_ORIGIN_UNNEEDED:
		return kit.T("None needed")
	}
	return ""
}

// noModels is the entry in a provider's model list that hides all its models.
const noModels = "@none"

// offeredModels returns the models that the user chose to offer from a provider. It is empty if every listed model is offered.
func offeredModels(p *providerv1.Provider) []string {
	return slices.DeleteFunc(slices.Clone(p.GetModels()), func(m string) bool { return m == noModels })
}

// checked shows the provider's sign-in status. Its button sends a request to the provider, which can take a moment.
var checked = component.New(func(c *state.Ctx, props oneProps) element.Node {
	asked, ask := state.UseState(c, false)
	status := read(c, props.desk, func(ctx context.Context) (*providerv1.StatusResponse, error) {
		return props.api().Status(ctx, &providerv1.StatusRequest{Provider: props.provider.GetName(), Profile: props.profile, Check: asked})
	}, props.provider.GetName(), asked)
	button := kit.Action{Label: kit.T("Check now"), Key: "v", Disabled: status.Pending, Do: func() {
		if asked {
			status.Reload()
			return
		}
		ask(true)
	}}
	kit.UseActions(c, kit.T("This provider"), button)

	var said, facts element.Node
	switch {
	case status.Err != nil:
		said = kit.Banner(style.Danger, kit.Said(status.Err))
	case status.Pending && (asked || !status.Loaded):
		said = component.Spinner(component.SpinnerProps{Label: kit.T("Checking the provider")})
	case status.Value.GetError() != "":
		said = kit.Toned(status.Value.GetError(), style.Warning)
	case status.Value.GetLoggedIn() && asked:
		said = kit.Toned(kit.T("The provider was checked and accepts requests."), style.Success)
	case status.Value.GetLoggedIn():
		said = kit.Toned(kit.T("The provider can send requests."), style.Success)
	}
	var rows []kit.Fact
	for _, detail := range status.Value.GetDetails() {
		rows = append(rows, kit.Fact{Label: detail.GetName(), Value: detail.GetValue()})
	}
	facts = kit.Facts(rows...)
	return kit.Section(kit.T("Sign-in"), said, facts, kit.Buttons(button))
})
