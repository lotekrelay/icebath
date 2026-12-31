package models

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const off = style.Off

var fill = ui.Fill

// providers is the first page of Models.
var providers = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "accounts")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
			return
		}
		switch v.Target {
		case "model":
			show("route")
		case "models":
			show("overrides")
		case "codex":
			show("codex")
		default:
			show("accounts")
		}
	})
	return ui.Parts("Providers", state.Bind(at, show),
		ui.Part{ID: "accounts", Label: "Providers", Content: accounts(v)},
		ui.Part{ID: "route", Label: "Default and fallbacks", Content: route()},
		ui.Part{ID: "codex", Label: "Codex", Content: codex()},
		ui.Part{ID: "overrides", Label: "Model overrides", Content: overrides()},
		settingsform.Part("providers", v))
})

// row is a provider, or one account of a provider that has several.
type row struct {
	*providerv1.Provider
	account *providerv1.Account
}

func (r row) key() string {
	if r.account != nil {
		return r.GetName() + "/" + r.account.GetName()
	}
	return r.GetName()
}

// own returns the account whose actions stand on the row: the account itself, or the only account of a provider.
func (r row) own() *providerv1.Account {
	if r.account == nil && len(r.GetAccounts()) == 1 {
		return r.GetAccounts()[0]
	}
	return r.account
}

// named names an account for an action.
type named struct{ provider, account string }

func (r row) name() named {
	return named{r.GetName(), r.own().GetName()}
}

// rows lists the providers in the server's order, each account of a provider with several under it.
func rows(all []*providerv1.Provider) []row {
	var out []row
	for _, p := range all {
		out = append(out, row{Provider: p})
		if len(p.GetAccounts()) > 1 {
			for _, a := range p.GetAccounts() {
				out = append(out, row{p, a})
			}
		}
	}
	return out
}

// trouble returns what is wrong with an account the provider has, empty when nothing is.
func trouble(p *providerv1.Provider) string {
	for _, a := range p.GetAccounts() {
		if a.GetTrouble() != "" {
			return a.GetTrouble()
		}
	}
	return ""
}

// stateOf says how an account does from the status the server gives it.
func stateOf(a *providerv1.Account) ui.State {
	switch a.GetStatus() {
	case "ready":
		return ui.Good
	case "limited":
		return ui.Attention
	}
	return ui.Failed
}

func (r row) row() ui.Row {
	if a := r.account; a != nil {
		about := "Account of " + r.GetDisplayName()
		if a.GetIdentity() != "" {
			about += ", " + a.GetIdentity()
		}
		return ui.Row{State: stateOf(a), Name: a.GetTitle(), About: about, Status: a.GetState()}
	}
	out := ui.Row{State: ui.Off, Name: r.GetDisplayName(), About: r.GetDescription(), Status: r.Provider.GetState()}
	switch {
	case r.GetDisabled():
	case r.GetReady() && trouble(r.Provider) != "":
		out.State = ui.Attention
	case r.GetReady():
		out.State = ui.Good
	case len(r.GetAccounts()) > 0 || r.GetGroup() == providerv1.ProviderGroup_PROVIDER_GROUP_UNAVAILABLE:
		out.State = ui.Failed
	}
	return out
}

// opened is the dialog that is open on the page.
type opened struct {
	what     string // "connect", "sign in", "key", "model" or "address", empty for none.
	provider *providerv1.Provider
	account  *providerv1.Account
}

var keyKinds = []signinv1.MethodKind{signinv1.MethodKind_METHOD_KIND_API_KEY, signinv1.MethodKind_METHOD_KIND_KEY_ENV}

var accounts = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words := link.Words(c)
	listed := useProviders(c)
	open, show := state.UseState(c, opened{})
	shut := func() { show(opened{}) }
	shell.UseVisit(c, v, func(v shell.Visit) {
		if v.Target == "login" {
			show(opened{what: "connect"})
		}
	})
	do := useActions(c, listed.Reload)
	state.UseInterval(c, readEvery, listed.Reload)
	return signin.Steady("providers", listed, func(all *providerv1.ListResponse) element.Node {
		connect := ui.Can("Connect a provider", "a", func() { show(opened{what: "connect"}) })
		head := ui.Status(ui.Attention, "No model answers new chats yet.")
		if all.GetPrimaryModel() != "" {
			head = ui.Status(ui.Good, "New chats use "+all.GetPrimaryModel()+" through "+titleOf(all, all.GetPrimaryProvider()))
		}
		return ui.Page([]element.Node{head, ui.Buttons(false, connect)},
			ui.Outcome(do.renew),
			ui.Browse(ui.Browser[row]{Label: "Providers", Items: rows(all.GetProviders()), Key: row.key, Row: row.row,
				Group:    func(r row) string { return r.GetGroupTitle() },
				Text:     func(r row) string { return strings.Join(r.GetAliases(), " ") },
				Detail:   func(r row) element.Node { return providerDetail(words, all, r) },
				Commands: func(r row) []ui.Command { return do.commands(all, r, show) },
				Page:     []ui.Command{connect},
				Empty:    ui.Empty("No providers", "Connect a model provider, or run a model on the icebath computer, and the agent can answer.", connect)}),
			ui.InBrowser("Names, offered models and waiting times", "b", "providers", ""),
			dialogs(dialogProps{opened: open, all: all, shut: shut, done: func() { shut(); listed.Reload() }}))
	})
})

func titleOf(all *providerv1.ListResponse, name string) string {
	for _, p := range all.GetProviders() {
		if p.GetName() == name {
			return p.GetDisplayName()
		}
	}
	return name
}

type dialogProps struct {
	opened
	all        *providerv1.ListResponse
	shut, done func()
}

// dialogs draws what is open over the page.
var dialogs = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	subject := icebath.SignInSubject{Kind: icebath.SignInProvider, Name: p.provider.GetName(), Account: p.account.GetName()}
	switch p.what {
	case "connect":
		return signin.Frame("Connect a provider", p.shut, setup.Model(setup.ModelProps{Fresh: true, Done: p.done}))
	case "sign in":
		return signin.Dialog(signin.DialogProps{Title: "Connect " + p.provider.GetDisplayName(), Close: p.shut,
			Props: signin.Props{Subject: subject, Done: func(*icebath.SignedIn) { p.done() }}})
	case "key":
		return signin.Dialog(signin.DialogProps{Title: "Replace the key of " + p.provider.GetDisplayName(), Close: p.shut,
			Props: signin.Props{Subject: subject, Kinds: keyKinds, Done: func(*icebath.SignedIn) { p.done() }}})
	case "model":
		return signin.Frame("Default model", p.shut, setup.Models(setup.ModelsProps{Provider: p.provider.GetName(), Now: p.all, Own: p.provider.GetOwn(),
			Picked: func(string) { p.done() }}))
	case "address":
		return signin.Frame("Address of "+p.provider.GetDisplayName(), p.shut, signin.Address(signin.AddressProps{Provider: p.provider.GetName(), Now: p.provider.GetBaseUrl(), Done: p.done, Back: p.shut}))
	}
	return nil
})

// actions are the changes the page makes to a provider and its accounts.
type actions struct {
	enable, rotate, outside, exhausted, signOut, remove link.Doing[turn, struct{}]
	use, renew, clear, store, drop, check               link.Doing[named, struct{}]
	move                                                link.Doing[place, struct{}]
}

// turn is a switch of a provider or an account, or a word for one of its settings.
type turn struct {
	named
	on   bool
	word string
}

// place is a new place for an account in the order accounts are tried in.
type place struct {
	named
	to int32
}

func useActions(c *state.Ctx, reload func()) actions {
	act := func(name string, call func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error)) link.Act[named] {
		return link.Act[named]{Name: name, Done: func(named, link.Outcome) { reload() },
			Call: func(ctx context.Context, conn link.Conn, n named) (link.Outcome, error) {
				return call(ctx, providerv1connect.NewProviderServiceClient(conn), n)
			}}
	}
	switched := func(name string, call func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error)) link.Act[turn] {
		return link.Act[turn]{Name: name, Done: func(turn, link.Outcome) { reload() },
			Call: func(ctx context.Context, conn link.Conn, t turn) (link.Outcome, error) {
				return call(ctx, providerv1connect.NewProviderServiceClient(conn), t)
			}}
	}
	signOut := switched("Sign out", func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error) {
		done, err := s.SignOut(ctx, &providerv1.SignOutRequest{Provider: t.provider, All: true})
		return link.Outcome{Said: done.GetSaid(), Detail: cleared(done.GetReset_())}, err
	})
	signOut.Ask = func(t turn) *link.Question {
		return &link.Question{Title: "Sign out of " + t.word + "?", Text: "The server removes its accounts and their keys, and clears it as the default. The provider stays in the list.", Yes: "Sign out", Danger: true}
	}
	remove := switched("Remove the provider", func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error) {
		done, err := s.Remove(ctx, &providerv1.RemoveRequest{Provider: t.provider})
		return link.Did(done.GetSaid()), err
	})
	remove.Ask = func(t turn) *link.Question {
		return &link.Question{Title: "Remove " + t.word + "?", Text: "Its accounts go with it, and every setting, chat, schedule and task that names it loses it.", Yes: "Remove", Danger: true}
	}
	drop := act("Remove the account", func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error) {
		done, err := s.RemoveAccount(ctx, &providerv1.RemoveAccountRequest{Provider: n.provider, Account: n.account})
		return link.Did(done.GetSaid()), err
	})
	drop.Ask = func(n named) *link.Question {
		return &link.Question{Title: "Remove the account " + n.account + "?", Text: "Its key or sign-in is deleted, and settings and chats that name it lose it.", Yes: "Remove", Danger: true}
	}
	return actions{
		enable: link.Do(c, switched("Turn the provider on or off", func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error) {
			done, err := s.SetEnabled(ctx, &providerv1.SetEnabledRequest{Provider: t.provider, On: t.on})
			return link.Did(done.GetSaid()), err
		})),
		rotate: link.Do(c, switched("Take turns", func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error) {
			done, err := s.SetTurns(ctx, &providerv1.SetTurnsRequest{Provider: t.provider, Account: t.account, On: t.on})
			return link.Did(done.GetSaid()), err
		})),
		outside: link.Do(c, switched("Use what was found", func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error) {
			done, err := s.SetOutside(ctx, &providerv1.SetOutsideRequest{Provider: t.provider, Source: t.word, On: t.on})
			return link.Did(done.GetSaid()), err
		})),
		exhausted: link.Do(c, switched("At a limit", func(ctx context.Context, s providerv1connect.ProviderServiceClient, t turn) (link.Outcome, error) {
			_, err := s.SetOnExhausted(ctx, &providerv1.SetOnExhaustedRequest{Provider: t.provider, Policy: t.word})
			return link.Outcome{}, err
		})),
		signOut: link.Do(c, signOut), remove: link.Do(c, remove), drop: link.Do(c, drop),
		use: link.Do(c, act("Switch account", func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error) {
			_, err := s.UseAccount(ctx, &providerv1.UseAccountRequest{Provider: n.provider, Account: n.account})
			return link.Outcome{}, err
		})),
		renew: link.Do(c, act("Renew the sign-in", func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error) {
			done, err := s.Renew(ctx, &providerv1.RenewRequest{Provider: n.provider, Account: n.account})
			if done.GetAccount().GetTrouble() != "" {
				return link.Outcome{Tone: link.Warned, Said: done.GetAccount().GetTrouble()}, err
			}
			return link.Did(done.GetAccount().GetStanding()), err
		})),
		clear: link.Do(c, act("Clear the limit", func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error) {
			_, err := s.Reset(ctx, &providerv1.ResetRequest{Provider: n.provider, Account: n.account})
			return link.Outcome{}, err
		})),
		store: link.Do(c, act("Store the key", func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error) {
			done, err := s.KeepKey(ctx, &providerv1.KeepKeyRequest{Provider: n.provider, Account: n.account})
			return link.Did(done.GetAccount().GetStanding()), err
		})),
		check: link.Do(c, act("Check the sign-in", func(ctx context.Context, s providerv1connect.ProviderServiceClient, n named) (link.Outcome, error) {
			done, err := s.Status(ctx, &providerv1.StatusRequest{Provider: n.provider, Check: true})
			if err != nil {
				return link.Outcome{}, err
			}
			facts := make([]string, len(done.GetDetails()))
			for i, d := range done.GetDetails() {
				facts[i] = d.GetName() + ": " + d.GetValue()
			}
			out := link.Judge(done.GetLoggedIn(), "The provider accepts the account.", "")
			if !done.GetLoggedIn() {
				out = link.Judge(false, done.GetError(), "")
			}
			out.Detail = strings.Join(facts, "\n")
			return out, nil
		})),
		move: link.Do(c, link.Act[place]{Name: "Move the account", Done: func(place, link.Outcome) { reload() },
			Call: func(ctx context.Context, conn link.Conn, p place) (link.Outcome, error) {
				_, err := providerv1connect.NewProviderServiceClient(conn).MoveAccount(ctx, &providerv1.MoveAccountRequest{Provider: p.provider, Account: p.account, Priority: p.to})
				return link.Outcome{}, err
			}}),
	}
}

func cleared(settings []string) string {
	if len(settings) == 0 {
		return ""
	}
	return "Cleared: " + strings.Join(settings, ", ") + "."
}

// commands lists what can be done with a row, what it needs most first.
func (a actions) commands(all *providerv1.ListResponse, r row, show func(opened)) []ui.Command {
	var out []ui.Command
	provider, account := r.Provider, r.own()
	sign := ui.Can("Sign in or add a key", "s", func() { show(opened{what: "sign in", provider: provider}) })
	if r.account == nil {
		model := ui.Can("Choose its model for new chats", "m", func() { show(opened{what: "model", provider: provider}) })
		switch {
		case provider.GetDisabled():
			out = append(out, ui.Do("Turn on", "t", a.enable, turn{named: named{provider: provider.GetName()}, on: true}))
		case provider.GetReady():
			out = append(out, model)
		default:
			out = append(out, sign)
		}
		if provider.GetReady() {
			if len(provider.GetAccounts()) > 0 {
				sign.Label = "Add an account"
			}
			out = append(out, sign)
		}
	} else if provider.GetAccount() != account.GetName() || !provider.GetPinned() {
		out = append(out, ui.Do("Use this account", "u", a.use, r.name()))
	}
	// What repairs an account in trouble comes first.
	var repairs []ui.Command
	for _, action := range account.GetActions() {
		command, ok := a.action(action, r, show)
		switch {
		case !ok:
		case account.GetTrouble() != "" && (action == providerv1.AccountAction_ACCOUNT_ACTION_SIGN_IN || action == providerv1.AccountAction_ACCOUNT_ACTION_EDIT_KEY):
			repairs = append(repairs, command)
		default:
			out = append(out, command)
		}
	}
	out = append(repairs, out...)
	if r.account != nil {
		return out
	}
	if len(provider.GetAccounts()) > 1 && provider.GetPinned() {
		out = append(out, ui.Do("Use every account in order", "u", a.use, named{provider.GetName(), "@sequential"}))
		word, label := "rotate", "At a limit, use another account"
		if provider.GetOnExhausted() == "rotate" {
			word, label = "fail", "At a limit, stop"
		}
		out = append(out, ui.Do(label, "l", a.exhausted, turn{named: named{provider: provider.GetName()}, word: word}))
	}
	for _, source := range provider.GetIgnored() {
		out = append(out, ui.Do("Use "+source+" again", "", a.outside, turn{named: named{provider: provider.GetName()}, on: true, word: source}))
	}
	if provider.GetOutsideUsed() && provider.GetOutsideSource() != "" {
		out = append(out, ui.Do("Stop using "+provider.GetOutsideSource(), "", a.outside, turn{named: named{provider: provider.GetName()}, word: provider.GetOutsideSource()}))
	}
	if provider.GetReady() {
		out = append(out, ui.Do("Check it now", "c", a.check, named{provider: provider.GetName()}))
	}
	if provider.GetOwn() {
		out = append(out, ui.Can("Change the address", "e", func() { show(opened{what: "address", provider: provider}) }))
	}
	if !provider.GetDisabled() {
		out = append(out, ui.Do("Turn off", "t", a.enable, turn{named: named{provider: provider.GetName()}}))
	}
	if len(provider.GetAccounts()) > 0 {
		out = append(out, ui.Do("Sign out", "o", a.signOut, turn{named: named{provider: provider.GetName()}, word: provider.GetDisplayName()}))
	}
	return append(out, ui.Do("Remove", "shift+d", a.remove, turn{named: named{provider: provider.GetName()}, word: provider.GetDisplayName()}))
}

// action returns the command for an action the server says applies to an account.
func (a actions) action(action providerv1.AccountAction, r row, show func(opened)) (ui.Command, bool) {
	account := r.own()
	switch action {
	case providerv1.AccountAction_ACCOUNT_ACTION_SIGN_IN:
		return ui.Can("Sign in again", "i", func() { show(opened{"sign in", r.Provider, account}) }), true
	case providerv1.AccountAction_ACCOUNT_ACTION_EDIT_KEY:
		return ui.Can("Replace the key", "k", func() { show(opened{"key", r.Provider, account}) }), true
	case providerv1.AccountAction_ACCOUNT_ACTION_RENEW:
		return ui.Do("Renew the sign-in", "r", a.renew, r.name()), true
	case providerv1.AccountAction_ACCOUNT_ACTION_CLEAR_LIMIT:
		return ui.Do("Clear the limit", "x", a.clear, r.name()), true
	case providerv1.AccountAction_ACCOUNT_ACTION_ROTATION:
		label := "Take turns with the others"
		if account.GetRotate() {
			label = "Leave it out of the turns"
		}
		return ui.Do(label, "w", a.rotate, turn{named: r.name(), on: !account.GetRotate()}), true
	case providerv1.AccountAction_ACCOUNT_ACTION_MOVE_UP:
		return ui.Do("Try it earlier", "shift+k", a.move, place{r.name(), account.GetPlace() - 1}), true
	case providerv1.AccountAction_ACCOUNT_ACTION_MOVE_DOWN:
		return ui.Do("Try it later", "shift+j", a.move, place{r.name(), account.GetPlace() + 1}), true
	case providerv1.AccountAction_ACCOUNT_ACTION_STORE_KEY:
		return ui.Do("Store the key in icebath", "p", a.store, r.name()), true
	case providerv1.AccountAction_ACCOUNT_ACTION_REMOVE:
		if r.account == nil {
			return ui.Command{}, false // The provider's own commands sign it out and remove it.
		}
		return ui.Do("Remove the account", "d", a.drop, r.name()), true
	}
	return ui.Command{}, false
}

// providerDetail says how a provider or an account stands, in the server's words.
func providerDetail(words *lang.Language, all *providerv1.ListResponse, r row) element.Node {
	var facts []ui.Fact
	add := func(label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, Notes: slices.DeleteFunc(notes, func(s string) bool { return s == "" })})
		}
	}
	account := r.own()
	why := cmp.Or(account.GetTrouble(), r.GetWhy())
	if r.account != nil {
		why = account.GetTrouble()
	}
	var top element.Node
	if why != "" {
		top = ui.Status(ui.Attention, why)
	}
	if r.account == nil {
		add("Standing", r.GetStanding())
		if r.GetName() == all.GetPrimaryProvider() {
			add("Model for new chats", all.GetPrimaryModel())
		}
		add("Address", r.GetBaseUrl())
		add("If this does not suit", r.GetInstead())
		if len(r.GetAccounts()) > 1 {
			how := "Every account in order"
			if r.GetPinned() {
				how = "One account alone"
			} else if r.GetRotate() {
				how = "The accounts take turns"
			}
			add("Accounts", how)
		}
	}
	if account != nil {
		if r.account != nil {
			add("Standing", account.GetStanding())
		}
		add("Signed in as", account.GetIdentity())
		add("Credential from", cmp.Or(account.GetProgram(), account.GetCredentialSource()))
		add("From the profile", account.GetFromProfile())
		if account.GetFingerprint() != "" {
			add("Key ends in", account.GetFingerprint())
		}
		if account.GetResets() != nil {
			add("At its limit until", words.When(account.GetResets().AsTime().Local()), account.GetReason())
		} else {
			add("The provider said", account.GetReason())
		}
		if account.GetExpires() != nil {
			note := ""
			if account.GetRenewable() {
				note = "The server renews it by itself."
			}
			add("Runs out", words.When(account.GetExpires().AsTime().Local()), note)
		}
	}
	var spent element.Node
	if r.account == nil && r.GetAccountUsage() != nil {
		spent = windows(words, r.GetAccountUsage())
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: off}, top, ui.Sheet(facts...), spent)
}
