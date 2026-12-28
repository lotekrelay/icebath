package model

import (
	"context"
	"slices"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// rotation is the server's name for taking turns among a provider's accounts.
const rotation = "@rotate"

// Policies for an account that has reached its limit.
const (
	exhaustedFail   = "fail"
	exhaustedRotate = "rotate"
)

// accountTab shows the accounts for the provider that answers: the account this session uses, the policy when it reaches its limit, and the
// actions for continuing after that.
var accountTab = component.New(func(c *state.Ctx, props partProps) element.Node {
	s, b := props.sight, props.board
	env, now := s.env, s.chat.Value
	chosen := state.Use(c, b.account)
	name := kit.Or(chosen, now.GetProvider())
	listed := kit.UseQuery(c, func(ctx context.Context) (*providerv1.ListResponse, error) {
		return providers(env).List(ctx, &providerv1.ListRequest{Profile: s.session.Profile})
	}, s.session.Profile)
	// A request without changes returns the session's policy for an account that has reached its limit.
	held := kit.UseQuery(c, func(ctx context.Context) (*agentv1.SetAccountResponse, error) {
		if !s.own() || name == "" {
			return nil, nil
		}
		return agent(env).SetAccount(ctx, &agentv1.SetAccountRequest{SessionId: s.session.ID, Profile: s.session.Profile, Provider: name})
	}, s.session.ID, name)
	useReload(c, listed.Reload, now)

	var provider *providerv1.Provider
	for _, p := range listed.Value.GetProviders() {
		if p.GetName() == name {
			provider = p
		}
	}
	changed := func(title, said string) {
		s.said(title, said)
		listed.Reload()
		held.Reload()
	}
	wait := func(title string, request *agentv1.WaitAccountRequest) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			request.SessionId, request.Profile, request.Provider = s.session.ID, s.session.Profile, name
			request.RequestId = uuid.NewString()
			answer, err := agent(env).WaitAccount(ctx, request)
			if err == nil {
				changed(title, waited(answer))
			}
			return err
		}
	}
	actions := []kit.Action{
		{Label: kit.T("Wait for the reset"), Key: "w", Hidden: !s.own(), Run: wait(kit.T("Wait for the reset"), &agentv1.WaitAccountRequest{})},
		{Label: kit.T("Try again now"), Key: "n", Hidden: !s.own(), Run: wait(kit.T("Try again now"), &agentv1.WaitAccountRequest{Now: true})},
		{Label: kit.T("Stop waiting"), Key: "x", Hidden: !s.own(), Run: wait(kit.T("Stop waiting"), &agentv1.WaitAccountRequest{Cancel: true})},
		{Label: kit.T("Another provider"), Key: "p", Do: func() {
			list := catalog{providers: listed.Value.GetProviders()}
			env.Choose(kit.Choosing{Title: kit.T("Choose a provider"), Options: list.providerChoices(),
				Pick: func(_ context.Context, name string) error {
					b.account.Set(name)
					return nil
				}})
		}},
		{Label: kit.T("Account for new sessions"), Key: "s", Hidden: provider == nil, Do: func() {
			env.PickOption(kit.OptionPick{
				Title: kit.T("Account for new sessions"), Picks: "account", Key: icebath.SettingKey("providers", name, "account"),
				Pick: func(ctx context.Context, o *configv1.Option) error {
					if err := useAccount(ctx, env, name, o.GetValue()); err != nil {
						return err
					}
					changed(kit.T("Account"), kit.T("New sessions use %s.", kit.Or(o.GetTitle(), o.GetValue())))
					return nil
				},
			})
		}},
		{Label: kit.T("Providers"), Key: "c", Do: func() { env.Open("providers", name) }},
	}
	about := kit.T("Choose a model first to see its provider's accounts.")
	switch {
	case name == "":
	case s.own():
		about = kit.T("Your %s accounts, including the one this session uses.", kit.Or(provider.GetDisplayName(), name))
	default:
		about = kit.T("Your %s accounts, including the one new sessions use.", kit.Or(provider.GetDisplayName(), name))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions, About: about},
		kit.Load(listed, func(*providerv1.ListResponse) element.Node {
			var items []option
			if provider != nil {
				items = s.accounts(provider, held.Value, changed)
			}
			return optionList(optionsProps{
				label: kit.T("Accounts"), items: items, start: accountNamed(provider, b.aim.start),
				empty: kit.T("There are no accounts to choose from. You can connect a provider under \"Providers\"."),
			})
		}),
	)
})

// accountNamed returns the option ID for the account with this name or title, or an empty string.
func accountNamed(p *providerv1.Provider, name string) string {
	for _, a := range p.GetAccounts() {
		if a.GetName() == name || a.GetTitle() == name {
			return "account:" + a.GetName()
		}
	}
	return ""
}

// useAccount sets the provider's account for new sessions.
func useAccount(ctx context.Context, env *kit.Env, provider, account string) error {
	_, err := providers(env).UseAccount(ctx, &providerv1.UseAccountRequest{Provider: provider, Account: account})
	return err
}

// waited describes the result after waiting for an account.
func waited(r *agentv1.WaitAccountResponse) string {
	switch r.GetState() {
	case "armed":
		return kit.T("%s has reached its limit. The last message will be sent again at %s.",
			kit.Or(r.GetAccount().GetName(), kit.T("The account")), kit.When(r.GetRetryAt().AsTime().Local()))
	case "retried":
		return kit.T("The last message was sent again.")
	case "cancelled":
		return kit.T("The last message will not be sent again automatically.")
	}
	return kit.T("There is nothing to wait for.")
}

// accounts returns the options for a provider: the ways to choose an account, the accounts, and the policies for an account that has
// reached its limit.
func (s sight) accounts(p *providerv1.Provider, held *agentv1.SetAccountResponse, changed func(title, said string)) []option {
	now := s.chat.Value
	current := p.GetName() == now.GetProvider()
	set := func(title string, request *agentv1.SetAccountRequest) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			request.SessionId, request.Profile, request.Provider = s.session.ID, s.session.Profile, p.GetName()
			request.RequestId = uuid.NewString()
			answer, err := agent(s.env).SetAccount(ctx, request)
			if err != nil {
				return err
			}
			said := answer.GetSaid()
			if answer.GetRetried() {
				said += " " + kit.T("The last message was sent again.")
			}
			changed(title, said)
			if answer.GetWarning() != "" {
				s.env.Notify(style.Warning, title, answer.GetWarning())
			}
			return nil
		}
	}
	title := kit.T("Account")
	// always returns the action that uses an account for new sessions.
	always := func(account, called string) kit.Action {
		return kit.Action{Label: kit.T("Use for new sessions"), Key: "g", Primary: !s.own(), Run: func(ctx context.Context) error {
			err := useAccount(ctx, s.env, p.GetName(), account)
			if err == nil {
				changed(title, kit.T("New sessions use %s.", called))
			}
			return err
		}}
	}
	pinned := now.GetAccount()
	if !current {
		pinned = held.GetAccount()
	}
	turns := option{
		id: "account:" + rotation, group: title, title: kit.T("Take turns"), used: s.own() && pinned == rotation,
		about: kit.T("The accounts in the rotation take turns answering."),
		actions: shown([]kit.Action{
			{Label: kit.T("Use here"), Key: "u", Primary: true, Hidden: !s.own(), Run: set(title, &agentv1.SetAccountRequest{Account: rotation})},
			{Label: kit.T("Use and try again"), Key: "t", Hidden: !s.own(),
				Run: set(title, &agentv1.SetAccountRequest{Account: rotation, Retry: true})},
			always(rotation, kit.T("the accounts in turn")),
		}),
	}
	var items []option
	if s.own() {
		items = append(items, option{
			id: "account:", group: title, title: kit.T("Same as new sessions"), used: pinned == "",
			about:   kit.T("The provider's settings decide which account answers and what happens at a limit."),
			actions: []kit.Action{{Label: kit.T("Use here"), Key: "u", Primary: true, Run: set(title, &agentv1.SetAccountRequest{Clear: true})}},
		})
	}
	items = append(items, turns)
	for _, a := range p.GetAccounts() {
		called := kit.Or(a.GetTitle(), a.GetName())
		o := option{
			id: "account:" + a.GetName(), group: title, title: called, used: s.own() && pinned == a.GetName() || !s.own() && a.GetActive(),
			about: joined(kit.Or(a.GetTrouble(), a.GetStanding()), a.GetIdentity()),
			actions: shown([]kit.Action{
				{Label: kit.T("Use here"), Key: "u", Primary: true, Hidden: !s.own(),
					Run: set(title, &agentv1.SetAccountRequest{Account: a.GetName()})},
				{Label: kit.T("Use and try again"), Key: "t", Hidden: !s.own(),
					Run: set(title, &agentv1.SetAccountRequest{Account: a.GetName(), Retry: true})},
				always(a.GetName(), called),
			}),
		}
		if a.GetActive() {
			o.marks = append(o.marks, mark{kit.T("Active"), style.Success})
		}
		if a.GetStatus() != "ready" && a.GetStatus() != "" {
			o.marks = append(o.marks, mark{kit.Humanize(a.GetStatus()), style.Warning})
		}
		items = append(items, o)
	}
	return slices.Concat(items, s.limits(p, held, set, changed))
}

// limits returns the policies for an account that has reached its limit.
func (s sight) limits(p *providerv1.Provider, held *agentv1.SetAccountResponse,
	set func(title string, request *agentv1.SetAccountRequest) func(ctx context.Context) error, changed func(title, said string)) []option {
	title := kit.T("When the account runs out")
	fresh := kit.Or(p.GetOnExhausted(), exhaustedFail)
	used := kit.Or(held.GetOnExhausted(), fresh)
	limit := func(policy, called, about string) option {
		o := option{
			id: "limit:" + policy, group: title, title: called, about: about, used: used == policy,
			actions: shown([]kit.Action{
				{Label: kit.T("Use here"), Key: "u", Primary: true, Hidden: !s.own(),
					Run: set(title, &agentv1.SetAccountRequest{OnExhausted: policy})},
				{Label: kit.T("Use for new sessions"), Key: "g", Primary: !s.own(), Run: func(ctx context.Context) error {
					_, err := providers(s.env).SetOnExhausted(ctx, &providerv1.SetOnExhaustedRequest{Provider: p.GetName(), Policy: policy})
					if err == nil {
						changed(title, kit.T("New sessions start with this setting."))
					}
					return err
				}},
			}),
		}
		if s.own() && fresh == policy {
			o.marks = append(o.marks, mark{kit.T("New sessions"), style.Neutral})
		}
		return o
	}
	return []option{
		limit(exhaustedFail, kit.T("Stop"), kit.T("The reply stops with a message, and you decide what to do next.")),
		limit(exhaustedRotate, kit.T("Switch accounts"), kit.T("The provider's next account takes over.")),
	}
}
