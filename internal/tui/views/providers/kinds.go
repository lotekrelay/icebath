package providers

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type kindsProps struct {
	desk
	words string // Initial search text
}

// kinds lists the kinds of provider that can be added, grouped under the server's headings.
var kinds = component.New(func(c *state.Ctx, props kindsProps) element.Node {
	d := props.desk
	listed := read(c, d, func(ctx context.Context) (*providerv1.SpecsResponse, error) {
		return d.api().Specs(ctx, &providerv1.SpecsRequest{Profile: d.profile})
	})
	return kit.Load(listed, func(r *providerv1.SpecsResponse) element.Node {
		return kindList(kindListProps{desk: d, specs: r.GetSpecs(), words: props.words})
	})
})

type kindListProps struct {
	desk
	specs []*providerv1.Spec
	words string
}

var kindList = component.New(func(c *state.Ctx, props kindListProps) element.Node {
	d := props.desk
	query, setQuery := state.UseState(c, props.words)
	selected, choose := state.UseState(c, "")
	var shown []*providerv1.Spec
	for _, s := range props.specs {
		if holds(strings.Join(append([]string{s.GetName(), s.GetDisplayName(), s.GetDescription()}, s.GetAliases()...), " "), query) {
			shown = append(shown, s)
		}
	}
	var current *providerv1.Spec
	for _, s := range shown {
		if s.GetName() == selected {
			current = s
		}
	}
	if current == nil && len(shown) > 0 {
		current = shown[0]
	}
	var actions []kit.Action
	if current != nil {
		// Nothing is selected until the user moves, so the actions apply to the first kind.
		actions, selected = d.kindActions(current), current.GetName()
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This kind of provider")},
		component.List(component.ListProps[*providerv1.Spec]{
			Collection: component.Collection[*providerv1.Spec]{
				Props:    component.Props{Label: kit.T("Kinds of provider"), Style: kit.Fill},
				Items:    shown,
				ItemKey:  (*providerv1.Spec).GetName,
				ItemText: (*providerv1.Spec).GetDisplayName,
				Selected: state.Bind(selected, choose),
				Filter: component.Filter{
					Show: true, Manual: true, Query: state.Bind(query, setQuery), Placeholder: kit.T("Search provider kinds"),
				},
				OnActivate: func(e component.Entry[*providerv1.Spec]) { d.add(e.Item) },
			},
			Group: (*providerv1.Spec).GetGroupTitle,
			Render: func(e component.Entry[*providerv1.Spec]) element.Node {
				found := ""
				if e.Item.GetDetectedSource() != "" {
					found = kit.T("Found: %s", e.Item.GetDetectedSource())
				}
				added := ""
				if n := len(e.Item.GetProviders()); n > 0 {
					added = kit.T("Added")
				}
				return component.Row(component.Props{Gap: 1},
					component.Text(e.Item.GetDisplayName(), style.Style{FlexShrink: style.Off}),
					kit.Badge(added, style.Success), kit.Badge(found, style.Primary),
					kit.Quiet(e.Item.GetDescription()))
			},
		}),
		kindKeys(actions),
	)
})

// kindKeys shows buttons for the selected kind's actions and registers their keys.
var kindKeys = component.New(func(c *state.Ctx, actions []kit.Action) element.Node {
	kit.UseActions(c, kit.T("This kind of provider"), actions...)
	return kit.Buttons(actions...)
})

// kindActions returns the actions for a kind of provider.
func (d desk) kindActions(s *providerv1.Spec) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Add %s", s.GetDisplayName()), Key: "a", Primary: true, Do: func() { d.add(s) }},
		{Label: kit.T("Add without an account"), Key: "w", Hidden: s.GetSkipsCredentials(), Do: func() { d.addPlain(s) }},
		{Label: kit.T("Add with a key"), Key: "c", Hidden: !s.GetSkipsCredentials() || !s.GetKeyed() && !s.GetSignsIn(), Do: func() { d.connectKind(s) }},
		{Label: kit.T("Enter the fields by hand"), Key: "m", Do: func() {
			var address []field
			if f := addressField(s); f != nil {
				address = []field{*f}
			}
			d.enter(s.GetDisplayName(), &providerv1.ConnectRequest{Spec: s.GetName()}, nil, s.GetKeyed(), address)
		}},
		{Label: kit.T("Get a key"), Key: "g", Hidden: s.GetSignupUrl() == "", Do: func() { d.env.OpenLink(s.GetSignupUrl()) }},
		{Label: kit.T("Show details"), Key: "i", Do: func() { d.env.Show(s.GetDisplayName(), kit.Facts(kindFacts(s)...)) }},
	}
}

// kindFacts returns the details for a kind of provider.
func kindFacts(s *providerv1.Spec) []kit.Fact {
	return []kit.Fact{
		{Label: kit.T("Description"), Value: s.GetDescription()},
		{Label: kit.T("Category"), Value: s.GetGroupTitle()},
		{Label: kit.T("Already added"), Value: strings.Join(s.GetProviders(), ", ")},
		{Label: kit.T("Found on the server"), Value: origin(s.GetDetectedOrigin(), s.GetDetectedSource())},
		{Label: kit.T("Supports sign-in"), Value: yes(s.GetSignsIn())},
		{Label: kit.T("Supports keys"), Value: yes(s.GetKeyed())},
		{Label: kit.T("Key variables"), Value: strings.Join(s.GetKeyEnv(), ", ")},
		{Label: kit.T("Get a key at"), Value: s.GetSignupUrl()},
		{Label: kit.T("Needs an address"), Value: yes(s.GetNeedsAddress())},
		{Label: kit.T("On your own hardware"), Value: yes(s.GetLocal())},
		{Label: kit.T("Multiple vendors"), Value: yes(s.GetAggregator())},
		{Label: kit.T("Request format"), Value: s.GetApiMode()},
		{Label: kit.T("Also known as"), Value: strings.Join(s.GetAliases(), ", ")},
		{Label: kit.T("Name in settings"), Value: s.GetName()},
	}
}

// addressField returns the input for the server's address, or nil if the kind does not take an address.
func addressField(s *providerv1.Spec) *field {
	if !s.GetOwn() && !s.GetNeedsAddress() {
		return nil
	}
	f := field{ID: "base_url", Label: kit.T("Address"), Need: s.GetNeedsAddress(), Place: "http://localhost:8000/v1",
		Hint: kit.T("The model server's address, as seen from the icebath server.")}
	if !f.Need {
		f.Hint += " " + kit.T("If you leave it empty, this kind's usual address is used.")
	}
	return &f
}

// add adds a provider. If the kind needs credentials, it starts with a sign-in or a key.
func (d desk) add(s *providerv1.Spec) {
	if s.GetSkipsCredentials() {
		d.addPlain(s)
		return
	}
	d.connectKind(s)
}

// connectKind connects an account for a kind of provider. The server adds the provider itself.
func (d desk) connectKind(s *providerv1.Spec) {
	d.connect(connecting{
		title: s.GetDisplayName(), subject: icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: s.GetName()}, address: addressField(s),
		done: func(signed *icebath.SignedIn) {
			subject := signed.SignIn.GetSubject()
			if subject.GetKind() != icebath.SignInProvider {
				return
			}
			d.env.Push(s.GetDisplayName(), d.page(pageProps{
				desk: d, name: subject.GetName(), part: tabOverview, leave: func() { d.env.Back() },
			}))
		},
	})
}

// addPlain adds a provider without connecting an account.
func (d desk) addPlain(s *providerv1.Spec) {
	fields := []field{
		{ID: "title", Label: kit.T("Name"), Place: s.GetDisplayName(), Hint: kit.T("The provider's display name. If you leave it empty, the kind's name is used.")},
		{ID: "name", Label: kit.T("Name in settings"), Hint: kit.T("A short name for settings and commands. If you leave it empty, it is derived from the name.")},
	}
	if f := addressField(s); f != nil {
		fields = append([]field{*f}, fields...)
	}
	d.ask(sheet{
		Title: kit.T("Add %s", s.GetDisplayName()), About: s.GetDescription(), Fields: fields, Yes: kit.T("Add"),
		Submit: func(ctx context.Context, values map[string]string) error {
			answer, err := d.api().Add(ctx, &providerv1.AddRequest{
				Spec: s.GetName(), Name: strings.TrimSpace(values["name"]), Title: strings.TrimSpace(values["title"]),
				BaseUrl: strings.TrimSpace(values["base_url"]), Profile: d.profile, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			d.done(answer.GetProvider().GetDisplayName(), answer.GetProvider().GetStanding())
			d.open(answer.GetProvider(), tabOverview)
			return nil
		},
	})
}

// kind returns the kind of provider with the given name, or nil if it cannot be added.
func (d desk) kind(ctx context.Context, name string) (*providerv1.Spec, error) {
	r, err := d.api().Specs(ctx, &providerv1.SpecsRequest{Profile: d.profile})
	if err != nil {
		return nil, err
	}
	for _, s := range r.GetSpecs() {
		if strings.EqualFold(s.GetName(), name) {
			return s, nil
		}
	}
	return nil, nil
}
