package browser

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// webView shows the services that search the web and read pages, and lets the user choose between them. Its argument is a service name.
var webView = component.New(func(c *state.Ctx, to aim) element.Node {
	env := kit.Use(c)
	d := desk{env: env, profile: to.profile}
	client := webv1connect.NewWebServiceClient(env.Conn())
	listed := kit.UseQuery(c, func(ctx context.Context) (*webv1.ListResponse, error) {
		return client.List(ctx, &webv1.ListRequest{Profile: d.profile})
	}, d.profile)
	set := useSettings(c, d, "web")
	useChanged(c, set.stamp(), listed.Reload)
	choose := func(ctx context.Context, title string, request *webv1.ChooseRequest) error {
		request.Profile = d.profile
		answer, err := client.Choose(ctx, request)
		if err != nil {
			return err
		}
		env.Notify(style.Success, title, answer.GetNote())
		listed.Reload()
		return nil
	}
	services := listed.Value.GetBackends()
	selected, row := useRow(c, services, (*webv1.Backend).GetName, to.verb())
	return kit.Body(kit.BodyProps{
		About: kit.T("One service can search the web and read pages, or you can use a different service for each."),
		Actions: []kit.Action{
			{Label: kit.T("Choose automatically"), Key: "a", Run: func(ctx context.Context) error {
				return choose(ctx, kit.T("Choose automatically"), &webv1.ChooseRequest{})
			}},
			{Label: kit.T("Use free services only"), Key: "f", Run: func(ctx context.Context) error {
				return choose(ctx, kit.T("Use free services only"), &webv1.ChooseRequest{Backend: "free", Use: webv1.Use_USE_BOTH})
			}},
			{Label: kit.T("Settings"), Key: "e", Do: func() { d.settings("web") }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	},
		about(d.profile),
		kit.Load(listed, func(r *webv1.ListResponse) element.Node {
			var detail element.Node
			if row != nil {
				detail = kit.Panel(kit.Or((*row).GetTitle(), (*row).GetName()), backendDetail(*row, r.GetTiers()[(*row).GetName()]))
			}
			return column(
				serving(r),
				kit.Split("web-services", 0.55, kit.Table(kit.TableProps[*webv1.Backend]{
					Label: kit.T("Services"), Items: services, Key: (*webv1.Backend).GetName, Selected: selected,
					Columns: []kit.Column[*webv1.Backend]{
						{Title: kit.T("Service"), Width: style.Fr(2), Text: func(b *webv1.Backend) string { return kit.Or(b.GetTitle(), b.GetName()) }},
						{Title: kit.T("State"), Width: style.Fr(2), Text: (*webv1.Backend).GetState,
							Tone: func(b *webv1.Backend) style.Tone { return good(b.GetUsable()) }},
						{Title: kit.T("Search"), Width: 9, Text: func(b *webv1.Backend) string { return part(b.GetSearch(), b.GetSearching()) },
							Tone: func(b *webv1.Backend) style.Tone { return inUse(b.GetSearching()) }},
						{Title: kit.T("Pages"), Width: 9, Text: func(b *webv1.Backend) string { return part(b.GetExtract(), b.GetReading()) },
							Tone: func(b *webv1.Backend) style.Tone { return inUse(b.GetReading()) }},
					},
					Actions: func(b *webv1.Backend) []kit.Action { return backendActions(d, b, choose, listed.Reload) },
				}), detail),
			)
		}),
	)
})

// backendActions returns a service's actions: use it for searches or pages, choose its plan, and enter its key or address.
func backendActions(d desk, b *webv1.Backend, choose func(context.Context, string, *webv1.ChooseRequest) error, reload func()) []kit.Action {
	env, title := d.env, kit.Or(b.GetTitle(), b.GetName())
	use := func(use webv1.Use) func(context.Context) error {
		return func(ctx context.Context) error {
			return choose(ctx, title, &webv1.ChooseRequest{Backend: b.GetName(), Use: use})
		}
	}
	tiers := false
	var key, account *webv1.Plan
	for _, p := range b.GetPlans() {
		tiers = tiers || p.GetTier() != ""
		if p.GetKey() != "" && key == nil {
			key = p
		}
		if p.GetNeeds() == webv1.Needs_NEEDS_SIGN_IN && account == nil {
			account = p
		}
	}
	asks := kit.T("Enter the API key")
	if key.GetNeeds() == webv1.Needs_NEEDS_ADDRESS {
		asks = kit.T("Enter the address")
	}
	return []kit.Action{
		{Label: kit.T("Use for both"), Key: "b", Primary: true, Hidden: !b.GetSearch() || !b.GetExtract(), Run: use(webv1.Use_USE_BOTH)},
		{Label: kit.T("Use for searches"), Key: "s", Hidden: !b.GetSearch(), Run: use(webv1.Use_USE_SEARCH)},
		{Label: kit.T("Use for pages"), Key: "p", Hidden: !b.GetExtract(), Run: use(webv1.Use_USE_PAGES)},
		{Label: kit.T("Choose a plan"), Key: "l", Hidden: !tiers, Do: func() {
			options := []kit.Choice{{Value: "auto", Label: kit.T("Automatic"), About: kit.T("Use the plan that matches the service's setup")}}
			seen := map[string]bool{}
			for _, p := range b.GetPlans() {
				if p.GetTier() != "" && !seen[p.GetTier()] {
					seen[p.GetTier()] = true
					options = append(options, kit.Choice{Value: p.GetTier(), Label: p.GetTitle(), Badge: p.GetBadge(), About: p.GetDescription()})
				}
			}
			env.Choose(kit.Choosing{Title: kit.T("Plan for %s", title), Options: options, Pick: func(ctx context.Context, plan string) error {
				return choose(ctx, title, &webv1.ChooseRequest{Backend: b.GetName(), Plan: plan})
			}})
		}},
		{Label: asks, Key: "k", Hidden: key == nil, Do: func() {
			hint := key.GetDescription()
			if key.GetLink() != "" {
				hint = kit.T("You can get it at %s.", key.GetLink())
			}
			env.Prompt(kit.Prompt{
				Title: title, Label: kit.Or(key.GetPrompt(), asks), Secret: key.GetNeeds() == webv1.Needs_NEEDS_API_KEY, Hint: hint,
				Submit: func(ctx context.Context, value string) error {
					return d.save(ctx, title, reload, icebath.SettingValue{Key: key.GetKey(), Value: strings.TrimSpace(value)})
				},
			})
		}},
		{Label: kit.T("Get a key"), Key: "g", Hidden: key.GetLink() == "", Do: func() { env.OpenLink(key.GetLink()) }},
		{Label: kit.T("Sign in"), Key: "i", Hidden: account == nil, Do: func() { env.Open("providers", account.GetSignIn()) }},
		{Label: kit.T("More settings"), Key: "o", Hidden: b.GetSection() == "", Do: func() { d.settings(b.GetSection()) }},
	}
}

// serving shows which services currently search and read.
func serving(r *webv1.ListResponse) element.Node {
	tone := style.Success
	if !r.GetAvailable() {
		tone = style.Warning
	}
	return kit.Banner(tone, r.GetServing())
}

// part returns whether a service can do a part of the work, and whether it does it now.
func part(can, does bool) string {
	switch {
	case does:
		return kit.T("In use")
	case can:
		return kit.T("Can")
	}
	return "-"
}

// inUse returns the success tone if so is true, and the neutral tone otherwise.
func inUse(so bool) style.Tone {
	if so {
		return style.Success
	}
	return style.Neutral
}

// backendDetail shows a service with its plans. The tier is the plan chosen in the settings.
func backendDetail(b *webv1.Backend, tier string) element.Node {
	how := ""
	switch {
	case b.GetExplicit():
		how = kit.T("Only when chosen by name")
	case b.GetRotating():
		how = kit.T("In turn with the other free services")
	}
	children := []element.Node{
		component.Text(b.GetDescription()),
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: b.GetState(), Tone: good(b.GetUsable())},
			kit.Fact{Label: kit.T("Set up"), Value: yesNo(b.GetReady())},
			kit.Fact{Label: kit.T("Free right now"), Value: yesNo(b.GetFree())},
			kit.Fact{Label: kit.T("Plan"), Value: planName(kit.Or(tier, b.GetTier()))},
			kit.Fact{Label: kit.T("Used"), Value: how},
			kit.Fact{Label: kit.T("Settings"), Value: strings.Join(b.GetSettings(), ", ")},
		),
	}
	for _, p := range b.GetPlans() {
		children = append(children, component.Col(component.Props{},
			component.Row(component.Props{Gap: 1}, kit.Strong(p.GetTitle()), kit.Badge(p.GetBadge(), style.Neutral)),
			kit.Quiet(p.GetDescription()),
			kit.Facts(
				kit.Fact{Label: kit.T("Needs"), Value: need(p.GetNeeds())},
				kit.Fact{Label: kit.T("Get it at"), Value: p.GetLink()},
			),
		))
	}
	return scroll(children...)
}

// planName returns a tier's display name.
func planName(tier string) string {
	switch tier {
	case "free":
		return kit.T("Free")
	case "paid":
		return kit.T("Paid")
	case "auto", "":
		return kit.T("Automatic")
	}
	return tier
}

// need returns a plan's requirement in words.
func need(n webv1.Needs) string {
	switch n {
	case webv1.Needs_NEEDS_NOTHING:
		return kit.T("Nothing")
	case webv1.Needs_NEEDS_API_KEY:
		return kit.T("An API key")
	case webv1.Needs_NEEDS_ADDRESS:
		return kit.T("Your server's address")
	case webv1.Needs_NEEDS_SIGN_IN:
		return kit.T("A signed-in account")
	}
	return ""
}
