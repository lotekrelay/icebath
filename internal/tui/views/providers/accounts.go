package providers

import (
	"context"
	"errors"
	"maps"
	"slices"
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

// UseAccount values that choose among a provider's accounts.
const (
	waySequential = "@sequential"
	wayRotate     = "@rotate"
	wayRoundRobin = "@round_robin"
	wayRandom     = "@random"
)

// SetOnExhausted policies. They decide what happens when a provider's picked account reaches its limit.
const (
	exhaustedFail   = "fail"
	exhaustedRotate = "rotate"
)

// accounts shows a provider's accounts in a table. A line above the table explains how a request's account is chosen.
var accounts = component.New(func(c *state.Ctx, props oneProps) element.Node {
	d, p := props.desk, props.provider
	all := p.GetAccounts()
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Connect an account"), Key: "c", Primary: len(all) == 0, Do: func() { d.connectProvider(p) }},
		{Label: kit.T("Enter the fields by hand"), Key: "m", Do: func() { d.enterFields(p, nil) }},
		{Label: kit.T("Choose how accounts are used"), Key: "w", Hidden: len(all) == 0, Do: func() { d.chooseAccount(p) }},
		{Label: kit.T("Choose what happens at the limit"), Key: "l", Hidden: len(all) == 0, Do: func() { d.chooseExhausted(p) }},
		{Label: kit.T("Clear all limits"), Key: "x", Hidden: len(all) == 0, Run: func(ctx context.Context) error {
			return d.clearLimits(ctx, p, "")
		}},
	}},
		usedAccounts(p),
		component.Responsive(component.Props{Key: "accounts", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*providerv1.Account]{
				{Title: kit.T("Account"), Width: style.Fr(2), Text: (*providerv1.Account).GetTitle},
				{Title: kit.T("State"), Width: style.Fr(3), Text: (*providerv1.Account).GetState, Tone: accountTone},
				{Title: kit.T("Signed in as"), Width: style.Fr(2), Text: func(a *providerv1.Account) string {
					return kit.Or(a.GetIdentity(), a.GetFingerprint(), "-")
				}},
			}
			if size.W >= 90 {
				columns = append(columns,
					kit.Column[*providerv1.Account]{Title: kit.T("In rotation"), Width: 12, Text: func(a *providerv1.Account) string {
						return kit.Or(yes(a.GetRotate()), "-")
					}},
					kit.Column[*providerv1.Account]{Title: kit.T("Expires"), Width: 15, Quiet: true, Text: func(a *providerv1.Account) string {
						if a.GetExpires() == nil {
							return "-"
						}
						return kit.Short(a.GetExpires().AsTime())
					}})
			}
			return kit.Table(kit.TableProps[*providerv1.Account]{
				Label: kit.T("Accounts"), Items: all, Key: (*providerv1.Account).GetName, NoSort: true, Columns: columns,
				Empty: kit.T("The provider has no account. Use a key or a sign-in to connect an account."),
				OnOpen: func(a *providerv1.Account) {
					d.env.Push(a.GetTitle(), accountPage(accountProps{desk: d, provider: p.GetName(), account: a.GetName()}))
				},
				Actions: func(a *providerv1.Account) []kit.Action { return d.accountActions(p, a, false, nil, nil) },
			})
		}),
	)
})

// accountTone returns the tone for an account's state.
func accountTone(a *providerv1.Account) style.Tone {
	switch a.GetStatus() {
	case "ready":
		return style.Success
	case "limited":
		return style.Warning
	case "needs_sign_in", "dead":
		return style.Danger
	}
	return style.Neutral
}

// usedAccounts explains how a request's account is chosen and what happens when that account is used up.
func usedAccounts(p *providerv1.Provider) element.Node {
	if len(p.GetAccounts()) == 0 {
		return nil
	}
	if !p.GetPinned() {
		return kit.Quiet(wayText(p))
	}
	title := p.GetAccount()
	for _, a := range p.GetAccounts() {
		if a.GetName() == p.GetAccount() {
			title = a.GetTitle()
		}
	}
	after := kit.T("Requests fail when it is used up.")
	if p.GetOnExhausted() == exhaustedRotate {
		after = kit.T("Another account takes over when it is used up.")
	}
	return kit.Quiet(kit.T("Every request goes through %s. %s", title, after))
}

// wayText explains how a provider without a picked account chooses an account.
func wayText(p *providerv1.Provider) string {
	if p.GetRotate() {
		return kit.T("Requests are spread across the accounts in rotation.")
	}
	return kit.T("The accounts are used in order, each until it is used up.")
}

// chooseAccount asks which account a provider uses, or how it chooses among its accounts.
func (d desk) chooseAccount(p *providerv1.Provider) {
	turns := slices.ContainsFunc(p.GetAccounts(), (*providerv1.Account).GetRotate)
	rotation := kit.T("Spread sessions across the accounts in rotation")
	if !turns {
		rotation = kit.T("No account is in rotation yet")
	}
	ways := kit.T("Among all accounts")
	options := []kit.Choice{
		{Value: waySequential, Label: kit.T("In order"), About: kit.T("Use each account until it is used up"), Group: ways},
		{Value: wayRotate, Label: kit.T("Rotation"), About: rotation, Group: ways, Disabled: !turns},
		{Value: wayRoundRobin, Label: kit.T("One after the other"), About: kit.T("Use the next account each time"), Group: ways},
		{Value: wayRandom, Label: kit.T("At random"), About: kit.T("Use any account each time"), Group: ways},
	}
	for _, a := range p.GetAccounts() {
		badge := ""
		if p.GetPinned() && a.GetName() == p.GetAccount() {
			badge = kit.T("Current")
		}
		options = append(options, kit.Choice{Value: a.GetName(), Label: a.GetTitle(), About: a.GetState(), Badge: badge, Group: kit.T("One account")})
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Account for %s", p.GetDisplayName()), Options: options, Pick: func(ctx context.Context, account string) error {
		return d.useAccount(ctx, p, account)
	}})
}

// useAccount picks a provider's account, or a way to choose among its accounts.
func (d desk) useAccount(ctx context.Context, p *providerv1.Provider, account string) error {
	_, err := d.api().UseAccount(ctx, &providerv1.UseAccountRequest{Provider: p.GetName(), Account: account, Profile: d.profile})
	if err == nil {
		d.done(p.GetDisplayName(), kit.T("The account choice is saved."))
	}
	return err
}

// chooseExhausted asks what happens when the picked account is used up.
func (d desk) chooseExhausted(p *providerv1.Provider) {
	mark := func(policy string) string {
		if p.GetOnExhausted() == policy {
			return kit.T("Current")
		}
		return ""
	}
	d.env.Choose(kit.Choosing{Title: kit.T("When the picked account is used up"), Options: []kit.Choice{
		{Value: exhaustedFail, Label: kit.T("Stop"), About: kit.T("Requests fail until its limit ends"), Badge: mark(exhaustedFail)},
		{Value: exhaustedRotate, Label: kit.T("Switch"), About: kit.T("Continue with another account"), Badge: mark(exhaustedRotate)},
	}, Pick: func(ctx context.Context, policy string) error {
		_, err := d.api().SetOnExhausted(ctx, &providerv1.SetOnExhaustedRequest{Provider: p.GetName(), Policy: policy, Profile: d.profile})
		if err == nil {
			d.done(p.GetDisplayName(), kit.T("The choice is saved. It applies while a single account is picked."))
		}
		return err
	}})
}

// clearLimits clears the limits and failures that the provider reported for an account. An empty account means all accounts.
func (d desk) clearLimits(ctx context.Context, p *providerv1.Provider, account string) error {
	answer, err := d.api().Reset(ctx, &providerv1.ResetRequest{Provider: p.GetName(), Account: account, Profile: d.profile})
	if err != nil {
		return err
	}
	said := kit.T("No account had a limit.")
	if n := answer.GetCleared(); n > 0 {
		said = kit.N(n, "The limits of %d account are cleared.", "The limits of %d accounts are cleared.", n)
	}
	d.done(p.GetDisplayName(), said)
	return nil
}

// accountActions returns an account's actions: the actions that the server offers, picking the account, and editing its fields. The
// table shows only the common actions, and the account's page shows all of them.
func (d desk) accountActions(p *providerv1.Provider, a *providerv1.Account, all bool, renamed func(name string), leave func()) []kit.Action {
	provider, name, title := p.GetName(), a.GetName(), a.GetTitle()
	move := func(to int32) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := d.api().MoveAccount(ctx, &providerv1.MoveAccountRequest{Provider: provider, Account: name, Priority: to, Profile: d.profile})
			if err == nil {
				d.done(title, kit.T("The account is number %d in the order.", answer.GetPriority()+1))
			}
			return err
		}
	}
	actions := []kit.Action{{
		Label: kit.T("Use this account"), Key: "u", Hidden: p.GetPinned() && p.GetAccount() == name,
		Run: func(ctx context.Context) error { return d.useAccount(ctx, p, name) },
	}}
	for _, action := range a.GetActions() {
		switch action {
		case providerv1.AccountAction_ACCOUNT_ACTION_SIGN_IN:
			actions = append(actions, kit.Action{Label: kit.T("Sign in again"), Key: "s", Do: func() { d.connectAccount(p, a) }})
		case providerv1.AccountAction_ACCOUNT_ACTION_EDIT_KEY:
			actions = append(actions, kit.Action{Label: kit.T("Replace the key"), Key: "e", Do: func() { d.connectAccount(p, a) }})
		case providerv1.AccountAction_ACCOUNT_ACTION_RENEW:
			actions = append(actions, kit.Action{Label: kit.T("Renew the sign-in"), Key: "y", Run: func(ctx context.Context) error {
				answer, err := d.api().Renew(ctx, &providerv1.RenewRequest{Provider: provider, Account: name, Profile: d.profile, RequestId: uuid.NewString()})
				if err == nil {
					d.done(answer.GetAccount().GetTitle(), kit.Or(answer.GetAccount().GetStanding(), kit.T("The sign-in is renewed.")))
				}
				return err
			}})
		case providerv1.AccountAction_ACCOUNT_ACTION_CLEAR_LIMIT:
			actions = append(actions, kit.Action{Label: kit.T("Clear the limit"), Key: "z", Run: func(ctx context.Context) error {
				return d.clearLimits(ctx, p, name)
			}})
		case providerv1.AccountAction_ACCOUNT_ACTION_ROTATION:
			label := kit.T("Add to rotation")
			if a.GetRotate() {
				label = kit.T("Take out of rotation")
			}
			actions = append(actions, kit.Action{Label: label, Key: "t", Run: func(ctx context.Context) error {
				answer, err := d.api().SetTurns(ctx, &providerv1.SetTurnsRequest{Provider: provider, Account: name, On: !a.GetRotate(), Profile: d.profile})
				if err == nil {
					d.done(title, answer.GetSaid())
				}
				return err
			}})
		case providerv1.AccountAction_ACCOUNT_ACTION_MOVE_UP:
			actions = append(actions, kit.Action{Label: kit.T("Move up"), Key: "[", Run: move(a.GetPlace() - 1)})
		case providerv1.AccountAction_ACCOUNT_ACTION_MOVE_DOWN:
			actions = append(actions, kit.Action{Label: kit.T("Move down"), Key: "]", Run: move(a.GetPlace() + 1)})
		case providerv1.AccountAction_ACCOUNT_ACTION_STORE_KEY:
			actions = append(actions, kit.Action{Label: kit.T("Store the key"), Key: "k", Hidden: !all,
				Confirm: kit.T("Copy the key from %s into the profile? The account then stops reading the variable.", a.GetKeyEnv()),
				Run: func(ctx context.Context) error {
					answer, err := d.api().KeepKey(ctx, &providerv1.KeepKeyRequest{Provider: provider, Account: name, Profile: d.profile, RequestId: uuid.NewString()})
					if err == nil {
						d.done(title, answer.GetAccount().GetStanding())
					}
					return err
				}})
		case providerv1.AccountAction_ACCOUNT_ACTION_RENAME:
			actions = append(actions, kit.Action{Label: kit.T("Rename"), Key: "n", Do: func() {
				d.env.Prompt(kit.Prompt{Title: kit.T("Rename %s", title), Label: kit.T("Name"), Value: title, Yes: kit.T("Rename"),
					Submit: func(ctx context.Context, next string) error {
						answer, err := d.api().RenameAccount(ctx, &providerv1.RenameAccountRequest{
							Provider: provider, Account: name, Name: next, Profile: d.profile, RequestId: uuid.NewString(),
						})
						if err != nil {
							return err
						}
						if renamed != nil {
							renamed(answer.GetAccount().GetName())
						}
						d.done(answer.GetAccount().GetTitle(), kit.T("The account is renamed."))
						return nil
					}})
			}})
		case providerv1.AccountAction_ACCOUNT_ACTION_REMOVE:
			actions = append(actions, kit.Action{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
				Confirm: kit.T("Remove the account %s? Its saved key or sign-in is deleted, and settings and sessions stop using it.", title),
				Run: func(ctx context.Context) error {
					answer, err := d.api().RemoveAccount(ctx, &providerv1.RemoveAccountRequest{
						Provider: provider, Account: name, Profile: d.profile, RequestId: uuid.NewString(),
					})
					if err != nil {
						return err
					}
					if leave != nil {
						leave()
					}
					d.done(kit.T("%s is removed", title), answer.GetSaid())
					return nil
				}})
		}
	}
	if all {
		actions = append(actions, kit.Action{Label: kit.T("Edit the fields"), Key: "m", Do: func() { d.enterFields(p, a) }})
	}
	return actions
}

type accountProps struct {
	desk
	provider string
	account  string
}

// accountPage is an account's page.
var accountPage = component.New(func(c *state.Ctx, props accountProps) element.Node {
	d := props.desk
	name, follow := state.UseState(c, props.account)
	return kit.Load(useProviders(c, d), func(r *providerv1.ListResponse) element.Node {
		p := named(r.GetProviders(), props.provider)
		at := slices.IndexFunc(p.GetAccounts(), func(a *providerv1.Account) bool { return a.GetName() == name })
		if at < 0 {
			return kit.Empty(kit.T("This account no longer exists."))
		}
		a := p.GetAccounts()[at]
		var trouble element.Node
		if a.GetTrouble() != "" {
			trouble = kit.Banner(style.Warning, a.GetTrouble())
		}
		var fields []kit.Fact
		for _, key := range slices.Sorted(maps.Keys(a.GetFields())) {
			fields = append(fields, kit.Fact{Label: kit.Humanize(key), Value: a.GetFields()[key]})
		}
		var more element.Node
		if len(fields) > 0 {
			more = kit.Section(kit.T("Fields"), kit.Facts(fields...))
		}
		return kit.Body(kit.BodyProps{Actions: d.accountActions(p, a, true, follow, func() { d.env.Back() }), Group: kit.T("This account")},
			scroll(trouble, kit.Facts(accountFacts(p, a)...), more))
	})
})

// accountFacts returns the details on an account's page.
func accountFacts(p *providerv1.Provider, a *providerv1.Account) []kit.Fact {
	renews := ""
	if a.GetExpires() != nil && a.GetRenewable() {
		renews = kit.T("Yes, before it expires")
	}
	return []kit.Fact{
		{Label: kit.T("Provider"), Value: p.GetDisplayName()},
		{Label: kit.T("State"), Value: a.GetState(), Tone: accountTone(a)},
		{Label: kit.T("Details"), Value: a.GetStanding()},
		{Label: kit.T("Missing"), Value: a.GetMissing(), Tone: style.Warning},
		{Label: kit.T("Provider message"), Value: a.GetReason(), Tone: style.Warning},
		{Label: kit.T("Limit ends"), Value: when(a.GetResets())},
		{Label: kit.T("Signed in as"), Value: a.GetIdentity()},
		{Label: kit.T("Key source"), Value: origin(a.GetCredentialOrigin(), a.GetCredentialSource())},
		{Label: kit.T("Key variable"), Value: a.GetKeyEnv()},
		{Label: kit.T("Key command"), Value: a.GetKeyCmd()},
		{Label: kit.T("Fingerprint"), Value: a.GetFingerprint(), Hint: kit.T("Identifies a key without showing it.")},
		{Label: kit.T("Sign-in program"), Value: a.GetProgram()},
		{Label: kit.T("Borrowed from profile"), Value: a.GetFromProfile()},
		{Label: kit.T("Expires"), Value: when(a.GetExpires())},
		{Label: kit.T("Renews automatically"), Value: renews},
		{Label: kit.T("In rotation"), Value: kit.Or(yes(a.GetRotate()), kit.T("No"))},
		{Label: kit.T("Position in the order"), Value: kit.Number(a.GetPlace() + 1)},
		{Label: kit.T("Name in settings"), Value: a.GetSection()},
	}
}

// Field names in a ConnectRequest that are the same for every provider with keys.
const (
	fieldKey      = "api_key"
	fieldVariable = "key_env"
	fieldCommand  = "key_cmd"
)

// enterFields saves an account from fields that the user types. It covers the fields that a sign-in never asks for, such as a command
// that prints the key or a provider-specific field. When a is nil, it creates a new account.
func (d desk) enterFields(p *providerv1.Provider, a *providerv1.Account) {
	d.enter(p.GetDisplayName(), &providerv1.ConnectRequest{Provider: p.GetName(), Account: a.GetName()}, a, p.GetKeyed(), nil)
}

// enter asks for an account's fields and saves them with request. The server checks a key with the provider first.
func (d desk) enter(title string, request *providerv1.ConnectRequest, a *providerv1.Account, keyed bool, extra []field) {
	fields := slices.Clone(extra)
	heading := kit.T("Connect %s by hand", title)
	if a == nil {
		fields = append(fields, field{ID: "title", Label: kit.T("Account name"), Hint: kit.T("If you leave it empty, the account is named after its user.")})
	} else {
		heading = kit.T("Fields for %s", a.GetTitle())
	}
	if keyed {
		fields = append(fields,
			field{ID: fieldKey, Label: kit.T("API key"), Secret: true, Hint: kit.T("It is checked with the provider before it is saved.")},
			field{ID: fieldVariable, Label: kit.T("Environment variable"), Value: a.GetKeyEnv(), Hint: kit.T("A variable in the server's environment that contains the key.")},
			field{ID: fieldCommand, Label: kit.T("Key command"), Value: a.GetKeyCmd(), Hint: kit.T("A command on the server's computer that prints a key.")})
	}
	fields = append(fields,
		field{ID: "identity", Label: kit.T("Signed in as"), Value: a.GetIdentity(), Hint: kit.T("The account's owner, such as an email address.")},
		field{ID: "more", Label: kit.T("Other fields"), Value: fieldLines(a), Lines: true, Place: kit.T("name=value, one per line"),
			Hint: kit.T("Fields for this kind of provider, such as project_id. Enter null to clear a field.")})
	about := kit.T("Only the fields you fill in are saved.")
	if a != nil {
		about = kit.T("Fields you do not change keep their value. Enter the key again even if you only change another field.")
	}
	d.ask(sheet{
		Title: heading, Yes: kit.T("Check and save"), Fields: fields, About: about,
		Submit: func(ctx context.Context, values map[string]string) error {
			request := &providerv1.ConnectRequest{
				Provider: request.GetProvider(), Spec: request.GetSpec(), Account: request.GetAccount(), BaseUrl: strings.TrimSpace(values["base_url"]),
				Title: values["title"], Identity: values["identity"], Profile: d.profile, RequestId: uuid.NewString(), Fields: map[string]string{},
			}
			for key, before := range map[string]string{fieldKey: "", fieldVariable: a.GetKeyEnv(), fieldCommand: a.GetKeyCmd()} {
				typed := strings.TrimSpace(values[key])
				switch {
				case typed == before:
				case typed == "":
					request.Fields[key] = icebath.ResetValue
				default:
					encoded, err := icebath.EncodeValue(typed)
					if err != nil {
						return err
					}
					request.Fields[key] = encoded
				}
			}
			for _, line := range linesOf(values["more"]) {
				key, value, found := strings.Cut(line, "=")
				key, value = strings.TrimSpace(key), strings.TrimSpace(value)
				if !found || key == "" {
					return errors.New(kit.T("Enter each of the other fields as name=value."))
				}
				if had, ok := a.GetFields()[key]; !ok || had != value {
					request.Fields[key] = value
				}
			}
			answer, err := d.api().Connect(ctx, request)
			if err != nil {
				return err
			}
			d.done(answer.GetProvider().GetDisplayName(), kit.Or(answer.GetAccount().GetStanding(), kit.T("The account is saved.")))
			if answer.GetAdded() {
				d.open(answer.GetProvider(), tabOverview)
			}
			return nil
		},
	})
}

// fieldLines returns an account's non-secret fields, one per line.
func fieldLines(a *providerv1.Account) string {
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(a.GetFields())) {
		lines = append(lines, key+"="+a.GetFields()[key])
	}
	return strings.Join(lines, "\n")
}
