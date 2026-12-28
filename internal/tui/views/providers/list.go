package providers

import (
	"context"

	"github.com/google/uuid"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type listProps struct {
	desk
	listed *providerv1.ListResponse
	words  string // Initial filter text
}

// providerList is the table of configured providers. A line above the table shows the model for new sessions.
var providerList = component.New(func(c *state.Ctx, props listProps) element.Node {
	d := props.desk
	words, narrow := state.UseState(c, props.words)
	shown := narrowed(props.listed.GetProviders(), words)
	open := func(p *providerv1.Provider) { d.open(p, tabOverview) }

	var above element.Node
	if words != "" {
		above = kit.Banner(style.Secondary, kit.T("Showing the providers that match \"%s\".", words))
	} else {
		above = primaryLine(props.listed)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Show all"), Key: "b", Hidden: words == "", Do: func() { narrow("") }},
		{Label: kit.T("Model for new sessions"), Key: "m", Hidden: len(props.listed.GetProviders()) == 0, Do: func() { d.pickPrimary(props.listed.GetProviders()) }},
		{Label: kit.T("Sign-ins"), Key: "i", Do: func() { d.env.Open(viewSignIns, d.within("")) }},
		{Label: kit.T("Reload"), Key: "r", Do: d.touch},
	}},
		above,
		component.Responsive(component.Props{Key: "providers", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*providerv1.Provider]{
				{Title: kit.T("Provider"), Width: style.Fr(2), Text: (*providerv1.Provider).GetDisplayName},
				{Title: kit.T("State"), Width: style.Fr(2), Text: (*providerv1.Provider).GetState, Tone: standing},
				{Title: kit.T("Account"), Width: style.Fr(2), Text: accountInUse},
				{Title: kit.T("Default model"), Width: style.Fr(2), Text: (*providerv1.Provider).GetDefaultModel},
			}
			if size.W >= 95 {
				columns = append(columns, kit.Column[*providerv1.Provider]{Title: kit.T("Address"), Width: style.Fr(3), Quiet: true,
					Text: (*providerv1.Provider).GetBaseUrl})
			}
			return kit.Table(kit.TableProps[*providerv1.Provider]{
				Label: kit.T("Providers"), Items: shown, Key: (*providerv1.Provider).GetName, Filter: len(shown) > 8, Columns: columns, OnOpen: open,
				Empty:   kit.T("There are no providers yet. Open \"Add a provider\" to get started."),
				Actions: func(p *providerv1.Provider) []kit.Action { return d.providerActions(p, false, nil, nil) },
			})
		}),
	)
})

// open opens a provider's page.
func (d desk) open(p *providerv1.Provider, part string) {
	d.env.Push(p.GetDisplayName(), d.page(pageProps{desk: d, name: p.GetName(), part: part, leave: func() { d.env.Back() }}))
}

// primaryLine shows the model for new sessions.
func primaryLine(r *providerv1.ListResponse) element.Node {
	if len(r.GetProviders()) == 0 {
		return nil
	}
	p := named(r.GetProviders(), r.GetPrimaryProvider())
	switch {
	case p == nil || r.GetPrimaryModel() == "":
		return kit.Banner(style.Warning, kit.T("No model is chosen for new sessions."))
	case !p.GetReady():
		return kit.Banner(style.Warning, kit.T("New sessions use %s from %s, which is unavailable right now. %s",
			r.GetPrimaryModel(), p.GetDisplayName(), p.GetWhy()))
	}
	return kit.Banner(style.Success, kit.T("New sessions use %s from %s.", r.GetPrimaryModel(), p.GetDisplayName()))
}

// standing returns the tone for a provider's state.
func standing(p *providerv1.Provider) style.Tone {
	switch p.GetGroup() {
	case providerv1.ProviderGroup_PROVIDER_GROUP_READY:
		return style.Success
	case providerv1.ProviderGroup_PROVIDER_GROUP_NOT_CONNECTED:
		return style.Warning
	case providerv1.ProviderGroup_PROVIDER_GROUP_UNAVAILABLE:
		return style.Danger
	}
	return style.Neutral
}

// accountInUse returns the title of the account that a provider uses, or its credential source if it does not use an account.
func accountInUse(p *providerv1.Provider) string {
	for _, a := range p.GetAccounts() {
		if a.GetName() == p.GetUsing() {
			return a.GetTitle()
		}
	}
	switch {
	case p.GetOutsideUsed():
		return p.GetCredentialSource()
	case p.GetCredentialOrigin() == providerv1.Origin_ORIGIN_UNNEEDED:
		return kit.T("None needed")
	}
	return "-"
}

// providerActions returns a provider's actions. The list shows only the common actions, and the provider's page shows all of them.
// Renaming the provider calls renamed, and removing it calls leave.
func (d desk) providerActions(p *providerv1.Provider, all bool, renamed func(*providerv1.Provider), leave func()) []kit.Action {
	name, title := p.GetName(), p.GetDisplayName()
	turn := kit.T("Turn off")
	if p.GetDisabled() {
		turn = kit.T("Turn on")
	}
	offer := kit.T("Hide in the model picker")
	if p.GetHidden() {
		offer = kit.T("Show in the model picker")
	}
	outside := outsideSources(p)
	return []kit.Action{
		{Label: kit.T("Connect an account"), Key: "c", Primary: all && !p.GetReady(), Do: func() { d.connectProvider(p) }},
		{Label: turn, Key: "t", Run: func(ctx context.Context) error {
			answer, err := d.api().SetEnabled(ctx, &providerv1.SetEnabledRequest{Provider: name, On: p.GetDisabled(), Profile: d.profile})
			if err == nil {
				d.done(title, answer.GetSaid())
			}
			return err
		}},
		{Label: offer, Key: "h", Hidden: !all, Run: func(ctx context.Context) error {
			answer, err := d.api().SetOffered(ctx, &providerv1.SetOfferedRequest{Provider: name, On: p.GetHidden(), Profile: d.profile})
			if err == nil {
				d.done(title, answer.GetSaid())
			}
			return err
		}},
		{Label: kit.T("Rename"), Key: "n", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Rename %s", title), Label: kit.T("Name"), Value: title, Optional: true, Yes: kit.T("Rename"),
				Hint: kit.T("Settings, sessions and jobs that use the provider are updated. If you leave it empty, the kind's name is used."),
				Submit: func(ctx context.Context, next string) error {
					answer, err := d.api().Rename(ctx, &providerv1.RenameRequest{Provider: name, Title: next, Profile: d.profile, RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					if renamed != nil {
						renamed(answer.GetProvider())
					}
					d.done(answer.GetProvider().GetDisplayName(), kit.T("The provider is renamed."))
					return nil
				},
			})
		}},
		{Label: kit.T("Change the address"), Key: "a", Hidden: !all, Do: func() { d.changeAddress(p) }},
		{Label: kit.T("External keys"), Key: "x", Hidden: !all || len(outside) == 0, Do: func() { d.chooseOutside(p, outside) }},
		{Label: kit.T("Get a key"), Key: "g", Hidden: !all || p.GetSignupUrl() == "", Do: func() { d.env.OpenLink(p.GetSignupUrl()) }},
		{Label: kit.T("More settings"), Key: "s", Hidden: !all || p.GetSection() == "", Do: func() { d.env.Open(kit.SettingsView, d.within(p.GetSection())) }},
		{Label: kit.T("Sign out"), Key: "o", Tone: style.Danger, Hidden: !all || len(p.GetAccounts()) == 0 && !p.GetOutsideUsed(),
			Do: func() { d.signOutProvider(p) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove %s? Its accounts and their keys are deleted, and every setting, session, scheduled job and kanban task stops using it.", title),
			Run: func(ctx context.Context) error {
				answer, err := d.api().Remove(ctx, &providerv1.RemoveRequest{Provider: name, Profile: d.profile, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				if leave != nil {
					leave()
				}
				d.done(kit.T("%s is removed", title), answer.GetSaid())
				return nil
			}},
	}
}

// within returns the argument that opens another view at arg in the desk's profile.
func (d desk) within(arg string) string {
	if d.profile != "" {
		return "@" + d.profile + " " + arg
	}
	return arg
}

// changeAddress asks for a provider's server address. A saved key is never sent to a different server, so if the new address belongs to
// another server, the user is asked for a new key.
func (d desk) changeAddress(p *providerv1.Provider) {
	title := p.GetDisplayName()
	// The two calls are separate requests, so each gets its own request ID.
	send := func(ctx context.Context, address string, key *string) (*providerv1.SetAddressResponse, error) {
		return d.api().SetAddress(ctx, &providerv1.SetAddressRequest{
			Provider: p.GetName(), Address: address, Key: key, Profile: d.profile, RequestId: uuid.NewString(),
		})
	}
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Address for %s", title), Label: kit.T("Address"), Value: p.GetBaseUrl(), Placeholder: "https://", Optional: true,
		Yes: kit.T("Save"), Hint: kit.T("The provider's server address. If you leave it empty, the usual address is used."),
		Submit: func(ctx context.Context, address string) error {
			answer, err := send(ctx, address, nil)
			if err != nil {
				return err
			}
			if !answer.GetNeedsKey() {
				d.done(title, answer.GetSaid())
				return nil
			}
			d.ask(sheet{
				Title: kit.T("Key for the new address"), Yes: kit.T("Save"),
				About: kit.T("The saved key is for %s and is not sent to %s.", answer.GetFrom(), answer.GetTo()),
				Notes: []string{kit.T("If you continue, the saved key is removed.")},
				Fields: []field{{ID: "key", Label: kit.T("API key"), Secret: true,
					Hint: kit.T("The key for the new address. Leave it empty if that server does not need a key.")}},
				Submit: func(ctx context.Context, values map[string]string) error {
					key := values["key"]
					answer, err := send(ctx, address, &key)
					if err == nil {
						d.done(title, answer.GetSaid())
					}
					return err
				},
			})
			return nil
		},
	})
}

// outsideSource is a key or a sign-in that the server found outside icebath.
type outsideSource struct {
	name string // Source variable or program
	used bool   // The provider may use it
}

// outsideSources returns the external sources that a provider uses, could use or ignores.
func outsideSources(p *providerv1.Provider) []outsideSource {
	var out []outsideSource
	seen := map[string]bool{}
	add := func(name string, used bool) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, outsideSource{name: name, used: used})
		}
	}
	if p.GetOutsideUsed() {
		add(p.GetCredentialSource(), true)
	}
	add(p.GetOutsideSource(), true)
	for _, name := range p.GetIgnored() {
		add(name, false)
	}
	return out
}

// chooseOutside asks which external keys and sign-ins a provider may use.
func (d desk) chooseOutside(p *providerv1.Provider, sources []outsideSource) {
	options := make([]kit.Choice, len(sources))
	for i, s := range sources {
		options[i] = kit.Choice{Value: s.name, Label: s.name, Badge: kit.T("Ignored"), About: kit.T("Select it to use it again")}
		if s.used {
			options[i].Badge, options[i].About = kit.T("Used"), kit.T("Select it to ignore it")
		}
	}
	d.env.Choose(kit.Choosing{
		Title: kit.T("External keys and sign-ins for %s", p.GetDisplayName()), Options: options,
		Pick: func(ctx context.Context, name string) error {
			on := true
			for _, s := range sources {
				if s.name == name {
					on = !s.used
				}
			}
			answer, err := d.api().SetOutside(ctx, &providerv1.SetOutsideRequest{Provider: p.GetName(), Source: name, On: on, Profile: d.profile})
			if err == nil {
				d.done(p.GetDisplayName(), answer.GetSaid())
			}
			return err
		},
	})
}

// signOutProvider asks which of a provider's accounts to sign out, and signs them out.
func (d desk) signOutProvider(p *providerv1.Provider) {
	var fields []field
	if len(p.GetAccounts()) > 1 {
		fields = []field{{ID: "all", Label: kit.T("Accounts to sign out"), Choices: []kit.Choice{
			{Value: "", Label: kit.T("The account in use")},
			{Value: "all", Label: kit.T("All accounts")},
		}}}
	}
	d.ask(sheet{
		Title: kit.T("Sign out of %s", p.GetDisplayName()), Fields: fields, Yes: kit.T("Sign out"), Tone: style.Danger,
		About: kit.T("The account and its saved keys are deleted, external keys are ignored, and settings that start sessions with this provider are cleared."),
		Submit: func(ctx context.Context, values map[string]string) error {
			answer, err := d.api().SignOut(ctx, &providerv1.SignOutRequest{
				Provider: p.GetName(), All: values["all"] != "", Profile: d.profile, RequestId: uuid.NewString(),
			})
			if err == nil {
				d.done(p.GetDisplayName(), answer.GetSaid())
			}
			return err
		},
	})
}
