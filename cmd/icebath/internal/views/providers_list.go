package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// providersSection is the settings section for a profile's providers.
const providersSection = "providers"

// The values UseAccountRequest takes for how a provider chooses among its accounts.
const (
	// providersInOrder tries the accounts in their order, the next one when one is limited
	providersInOrder = "@sequential"
	// providersTurns spreads sessions over the accounts in rotation
	providersTurns = "@rotate"
	// providersRoundRobin uses the accounts one after another
	providersRoundRobin = "@round_robin"
	// providersRandom picks an account at random
	providersRandom = "@random"
)

// The values SetOnExhaustedRequest takes for what a provider pinned to one account does when that account reaches its limit.
const (
	// providersStop stops with the limit
	providersStop = "fail"
	// providersSwitch continues with another account
	providersSwitch = "rotate"
)

// providersItem is one row in the provider list: a provider, or one of its accounts under it.
type providersItem struct {
	// provider is the provider, and account one of its accounts, nil on the provider's own row
	provider *providerv1.Provider
	account  *providerv1.Account
}

// providersItemKey returns the key for item's row.
func providersItemKey(item providersItem) string {
	if item.account != nil {
		return providersAccountKey(item.provider.GetName(), item.account.GetName())
	}
	return providersProviderKey(item.provider.GetName())
}

// providersRead is what the view read about one provider, with the provider it is about, so a provider's detail never shows what was
// read about the one chosen before it.
type providersRead[T any] struct {
	// name is the provider, answer what was read about it, and problem why it could not be read
	name    string
	answer  T
	problem string
}

// providersList lists the profile's providers, grouped the way the server groups them, each with its accounts under it, and offers
// every action on a provider or an account.
var providersList = m.Component(func(c *m.Ctx, s providersShared) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	chosen, setChosen := m.UseState(c, providersKeyName(s.choice.list))
	looked := m.UseDebounce(c, chosen, 200*time.Millisecond)
	models := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (providersRead[*providerv1.ModelsResponse], error) {
		if looked == "" {
			return providersRead[*providerv1.ModelsResponse]{}, nil
		}
		answer, err := providersFetchModels(ctx, conn, s.profile, looked, false)
		read := providersRead[*providerv1.ModelsResponse]{name: looked, answer: answer}
		if err != nil {
			read.problem = app.Say(err)
		}
		return read, nil
	}, []string{"readiness"}, s.profile, looked)
	usageProvider := providersNamed(s.listed.Value, looked)
	canUsage := usageProvider != nil && usageProvider.GetUsage() && !usageProvider.GetDisabled()
	usage := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (providersRead[*providerv1.AccountUsage], error) {
		read := providersRead[*providerv1.AccountUsage]{name: looked}
		if !canUsage {
			return read, nil
		}
		answer, err := providerv1connect.NewProviderServiceClient(conn).Usage(ctx, &providerv1.UsageRequest{Profile: s.profile, Provider: looked})
		read.answer = answer.GetUsage()
		if err != nil {
			read.problem = app.Say(err)
		}
		return read, nil
	}, []string{"readiness"}, s.profile, looked, canUsage)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (providersRead[*providerv1.StatusResponse], error) {
		read := providersRead[*providerv1.StatusResponse]{name: looked}
		if looked == "" {
			return read, nil
		}
		answer, err := providerv1connect.NewProviderServiceClient(conn).Status(ctx, &providerv1.StatusRequest{Profile: s.profile, Provider: looked})
		read.answer = answer
		if err != nil {
			read.problem = app.Say(err)
		}
		return read, nil
	}, []string{"readiness"}, s.profile, looked)
	lastRev := m.UseRef(c, s.rev)
	m.UseEffect(c, func() m.Cleanup {
		if lastRev.Current != s.rev {
			lastRev.Current = s.rev
			models.Reload()
			usage.Reload()
			status.Reload()
		}
		return nil
	}, s.rev)
	d := providersDo{app: app, w: w, nav: nav, run: run, s: s}

	listed := s.listed.Value
	primary, primaryModel := listed.GetPrimaryProvider(), listed.GetPrimaryModel()
	items := make([]providersItem, 0, len(listed.GetProviders())*2)
	for _, provider := range listed.GetProviders() {
		items = append(items, providersItem{provider: provider})
		for _, account := range provider.GetAccounts() {
			items = append(items, providersItem{provider: provider, account: account})
		}
	}

	page := s.page
	page.Busy = run.Busy || (s.listed.Loading && s.listed.Ready)
	if primaryModel != "" {
		page.Note = strings.TrimSpace(page.Note + "  " + w.T("New sessions start on %s", primaryModel))
	}
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("add provider"), Run: func() { s.show(providersTabAdd, "") }},
		{Key: "R", Title: w.T("refresh"), Quiet: true, Run: s.reload},
		{Key: "s", Title: w.T("settings"), Quiet: true, Run: func() { nav.Setting(providersSection) }},
	}

	providerActs := func(provider *providerv1.Provider) []kit.Action {
		name, label := provider.GetName(), providersLabel(provider)
		accounts := provider.GetAccounts()
		target := d.target(provider, nil)
		var fix *providerv1.Account
		for _, account := range accounts {
			actions := account.GetActions()
			if account.GetTrouble() != "" && (slices.Contains(actions, providerv1.AccountAction_ACCOUNT_ACTION_SIGN_IN) ||
				slices.Contains(actions, providerv1.AccountAction_ACCOUNT_ACTION_EDIT_KEY)) {
				fix = account
				break
			}
		}
		// Enter does what the provider needs first, and when that is also one of its other actions, that action takes enter as well, so
		// one thing never shows twice.
		var acts []kit.Action
		modeled, connecting, addressing := false, false, false
		switch {
		case provider.GetDisabled() || provider.GetReady():
			modeled = true
		case provider.GetOwn() && strings.TrimSpace(provider.GetBaseUrl()) == "":
			addressing = true
			acts = append(acts, kit.Action{Key: "enter", Also: []string{"e"}, Title: w.T("set address"), Main: true, Run: func() { d.address(provider) }})
		case fix != nil:
			acts = append(acts, kit.Action{Key: "enter", Title: w.T("connect again"), Main: true, Run: func() { d.again(provider, fix) }})
		case len(accounts) == 0:
			connecting = true
			acts = append(acts, kit.Action{Key: "enter", Also: []string{"a"}, Title: w.T("connect account"), Main: true,
				Run: func() { providersConnect(nav, target) }})
		default:
			modeled = true
		}
		if modeled {
			acts = append(acts, kit.Action{Key: "enter", Also: []string{"m"}, Title: w.T("models"), Main: true, Run: func() { s.models(name) }})
		}
		toggle := kit.Action{Key: "space", Title: w.T("turn off"), Run: func() { d.enable(provider, false) }}
		if provider.GetDisabled() {
			toggle = kit.Action{Key: "space", Title: w.T("turn on"), Run: func() { d.enable(provider, true) }}
		}
		picker := kit.Action{Key: "h", Title: w.T("hide from model picker"), Quiet: true, Run: func() { d.offered(provider, false) }}
		if provider.GetHidden() {
			picker = kit.Action{Key: "h", Title: w.T("show in model picker"), Quiet: true, Run: func() { d.offered(provider, true) }}
		}
		// A provider that does not need an account still accepts an account, so the action that connects it stays in the list of all
		// actions, without a button.
		unneeded := provider.GetCredentialOrigin() == providerv1.Origin_ORIGIN_UNNEEDED && len(accounts) == 0
		makePrimary := w.T("make primary")
		if name == primary {
			makePrimary = w.T("change the primary model")
		}
		if !modeled {
			acts = append(acts, kit.Action{Key: "m", Title: w.T("models"), Run: func() { s.models(name) }})
		}
		if !connecting {
			acts = append(acts, kit.Action{Key: "a", Title: w.T("connect account"), Quiet: unneeded, Run: func() { providersConnect(nav, target) }})
		}
		acts = append(acts,
			kit.Action{Key: "p", Title: makePrimary, Run: func() { d.pickPrimary(provider) },
				Off: off(provider.GetDisabled(), w.T("Turn the provider on first."))},
			toggle,
			kit.Action{Key: "r", Title: w.T("rename"), Run: func() { d.rename(provider) }},
		)
		if !addressing {
			acts = append(acts, kit.Action{Key: "e", Title: w.T("edit address"), Quiet: true, Run: func() { d.address(provider) }})
		}
		acts = append(acts,
			kit.Action{Key: "t", Title: w.T("check"), Quiet: true, Run: func() { d.check(provider) }},
			kit.Action{Key: "l", Title: w.T("limits"), Quiet: true, Run: func() { d.limits(provider, "") }, Off: d.limitsOff()},
			picker,
			kit.Action{Title: w.T("default model"), Quiet: true, Run: func() { d.pickDefault(provider) }},
		)
		if len(accounts) > 0 {
			acts = append(acts,
				kit.Action{Key: "w", Title: w.T("account order"), Quiet: true, Run: func() { d.order(provider) }},
				kit.Action{Key: "b", Title: w.T("on account limit"), Quiet: true, Run: func() { d.exhausted(provider) }},
				kit.Action{Title: w.T("clear every account's limits"), Quiet: true, Run: func() { d.reset(provider, nil) }},
			)
		}
		if provider.GetOutsideSource() != "" || len(provider.GetIgnored()) > 0 {
			acts = append(acts, kit.Action{Key: "f", Title: w.T("found credentials"), Quiet: true, Run: func() { d.outside(provider) }})
		}
		if signup := provider.GetSignupUrl(); signup != "" {
			acts = append(acts, kit.Action{Key: "o", Title: w.T("get a key"), Quiet: true, Run: func() { nav.Link(signup) }})
		}
		raw := provider.GetAccountUsage().GetRawJson()
		if usage.Value.name == name && usage.Value.answer != nil {
			raw = cmp.Or(usage.Value.answer.GetRawJson(), raw)
		}
		if raw != "" {
			acts = append(acts, kit.Action{Title: w.T("raw usage report"), Quiet: true, Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Usage for %s", label), Text: raw, Close: close})
				})
			}})
		}
		if providersLimitOf(s.limits.Value, name, "") != nil {
			acts = append(acts, kit.Action{Title: w.T("clear every model's overrides"), Danger: true, Quiet: true,
				Run: func() { d.clearOverrides(provider, "", true, false) }})
		}
		if instead := provider.GetInsteadOf(); instead != "" {
			acts = append(acts, kit.Action{Title: w.T("set up instead"), Quiet: true, Run: func() { nav.Setting(instead) }})
		}
		if len(accounts) > 0 || provider.GetOutsideUsed() {
			acts = append(acts, kit.Action{Title: w.T("sign out"), Danger: true, Quiet: true, Run: func() { d.signOut(provider, true) }})
		}
		if len(accounts) > 1 && !provider.GetRotate() && provider.GetUsing() != "" {
			acts = append(acts, kit.Action{Title: w.T("sign out of the account in use"), Danger: true, Quiet: true,
				Run: func() { d.signOut(provider, false) }})
		}
		acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { d.remove(provider) }})
		if section := provider.GetSection(); section != "" {
			acts = append(acts, kit.Action{Key: "s", Title: w.T("provider settings"), Quiet: true, Run: func() { nav.Setting(section) }})
		}
		acts = append(acts, kit.Action{Key: "c", Title: w.T("copy name"), Quiet: true, Run: func() { providersCopied(app, clip, w, name, name) }})
		return acts
	}

	accountActs := func(provider *providerv1.Provider, account *providerv1.Account) []kit.Action {
		name := account.GetName()
		pinned := provider.GetPinned() && provider.GetAccount() == name
		acts := []kit.Action{{Key: "enter", Title: w.T("use only this"), Main: true, Run: func() { d.use(provider, name) },
			Off: off(pinned, w.T("The provider uses only this account already."))}}
		for _, action := range account.GetActions() {
			switch action {
			case providerv1.AccountAction_ACCOUNT_ACTION_SIGN_IN:
				acts = append(acts, kit.Action{Key: "a", Title: w.T("sign in again"), Run: func() { d.again(provider, account) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_EDIT_KEY:
				acts = append(acts, kit.Action{Key: "e", Title: w.T("replace key"), Run: func() { d.again(provider, account) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_RENEW:
				acts = append(acts, kit.Action{Key: "u", Title: w.T("renew"), Quiet: true, Run: func() { d.renew(provider, account) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_CLEAR_LIMIT:
				acts = append(acts, kit.Action{Title: w.T("clear limit"), Quiet: true, Run: func() { d.reset(provider, account) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_ROTATION:
				turn := kit.Action{Key: "space", Title: w.T("join rotation"), Run: func() { d.turns(provider, account, true) }}
				if account.GetRotate() {
					turn = kit.Action{Key: "space", Title: w.T("leave rotation"), Run: func() { d.turns(provider, account, false) }}
				}
				acts = append(acts, turn)
			case providerv1.AccountAction_ACCOUNT_ACTION_MOVE_UP:
				acts = append(acts, kit.Action{Key: "K", Title: w.T("move up"), Quiet: true, Run: func() { d.move(provider, account, account.GetPlace()-1) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_MOVE_DOWN:
				acts = append(acts, kit.Action{Key: "J", Title: w.T("move down"), Quiet: true, Run: func() { d.move(provider, account, account.GetPlace()+1) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_STORE_KEY:
				acts = append(acts, kit.Action{Title: w.T("store key"), Quiet: true, Run: func() { d.keep(provider, account) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_RENAME:
				acts = append(acts, kit.Action{Key: "r", Title: w.T("rename"), Run: func() { d.renameAccount(provider, account) }})
			case providerv1.AccountAction_ACCOUNT_ACTION_REMOVE:
				acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { d.removeAccount(provider, account) }})
			}
		}
		if section := account.GetSection(); section != "" {
			acts = append(acts, kit.Action{Key: "s", Title: w.T("account settings"), Quiet: true, Run: func() { nav.Setting(section) }})
		}
		acts = append(acts, kit.Action{Key: "c", Title: w.T("copy name"), Quiet: true, Run: func() { providersCopied(app, clip, w, name, name) }})
		return acts
	}

	return kit.Browse(kit.BrowseProps[providersItem]{
		Page: page, ID: "providers", Items: items, Choose: s.choice.list,
		Chosen: func(item providersItem) {
			setChosen(item.provider.GetName())
			// A provider the view just added or renamed is asked for before the list has it, so the list keeps asking for it until then.
			if waits := s.choice.waits; waits != "" && !slices.ContainsFunc(items, func(held providersItem) bool { return providersItemKey(held) == waits }) {
				return
			}
			s.chosen(providersTabList, providersItemKey(item))
		},
		Empty: kit.EmptyProps{Loading: !s.listed.Ready && s.listed.Problem == "", Problem: s.listed.Problem, Title: w.T("No providers yet"),
			About:  w.T("A provider serves the models icebath talks to. Add one and connect your account to start."),
			Action: &kit.Action{Title: w.T("Add a provider"), Run: func() { s.show(providersTabAdd, "") }}},
		Row: func(item providersItem) kit.Row {
			provider := item.provider
			if account := item.account; account != nil {
				row := kit.Row{Key: providersItemKey(item), Title: kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())),
					Note: kit.OneLine(account.GetState()), Group: provider.GetGroupTitle(), Depth: 1, Tone: providersAccountTone(account),
					Dim: provider.GetDisabled(), Find: provider.GetName() + " " + provider.GetDisplayName() + " " + account.GetIdentity()}
				switch {
				case account.GetFromProfile() != "":
					row.Badge = w.T("from %s", account.GetFromProfile())
				case account.GetActive():
					row.Badge = w.T("in use")
				}
				return row
			}
			row := kit.Row{Key: providersItemKey(item), Title: providersLabel(provider), Note: kit.OneLine(provider.GetState()),
				Group: provider.GetGroupTitle(), Tone: providersTone(provider), Dim: provider.GetDisabled(),
				Find: strings.Join(append([]string{provider.GetName(), provider.GetSpec()}, provider.GetAliases()...), " ")}
			switch {
			case provider.GetName() == primary:
				row.Badge = w.T("primary")
			case provider.GetHidden():
				row.Badge = w.T("hidden")
			}
			return row
		},
		Detail: func(item providersItem) m.Node {
			if item.account != nil {
				return providersAccountDetail(th, w, item.provider, item.account)
			}
			provider := item.provider
			read, problem := provider.GetAccountUsage(), ""
			if usage.Value.name == provider.GetName() {
				if usage.Value.answer != nil {
					read = usage.Value.answer
				}
				problem = usage.Value.problem
			}
			// The detail's sheets share one name column, so their values start in one column.
			var connection []kit.Fact
			if status.Value.name == provider.GetName() {
				connection = providersStatusFacts(w, status.Value.answer)
			}
			width := kit.FactsWidth(providersProviderFacts(w, provider, primary, primaryModel), connection,
				providersLimitFacts(w, s.limits.Value.GetFields(), providersLimitOf(s.limits.Value, provider.GetName(), "")),
				[]kit.Fact{{Name: w.As("subscription", "Plan"), Value: read.GetPlan()}})
			return providersColumn(
				providersProviderDetail(th, w, provider, primary, primaryModel, width),
				providersAccountsPart(th, w, provider),
				providersUsagePart(th, w, read, problem, width),
				providersModelsPart(th, w, provider, models.Value, models.Loading),
				providersLimitsPart(th, w, provider, s.limits.Value, width),
				providersTimeoutsPart(th, w, provider),
				providersStatusPart(th, w, provider, status.Value, width),
			)
		},
		Actions: func(item providersItem) []kit.Action {
			if item.account != nil {
				return accountActs(item.provider, item.account)
			}
			return providerActs(item.provider)
		},
	})
})

// providersTone returns how a provider is doing: well when it is ready, quiet when it is turned off, failing when it cannot serve
// requests at all, and in need of attention otherwise.
func providersTone(provider *providerv1.Provider) core.Tone {
	switch {
	case provider.GetDisabled():
		return core.ToneInfo
	case provider.GetReady():
		return core.ToneGood
	case provider.GetGroup() == providerv1.ProviderGroup_PROVIDER_GROUP_UNAVAILABLE:
		return core.ToneError
	}
	return core.ToneWarn
}

// providersAccountTone returns how an account is doing by the status the server gives it.
func providersAccountTone(account *providerv1.Account) core.Tone {
	switch account.GetStatus() {
	case "ready":
		return core.ToneGood
	case "limited", "needs_sign_in":
		return core.ToneWarn
	case "dead", "unavailable":
		return core.ToneError
	}
	if account.GetTrouble() != "" {
		return core.ToneWarn
	}
	return core.ToneInfo
}

// providersChoosing says how a provider chooses among its accounts. It says nothing when the provider is not pinned and has fewer
// than two accounts.
func providersChoosing(w *lang.Language, provider *providerv1.Provider) string {
	accounts := provider.GetAccounts()
	switch {
	case provider.GetPinned():
		for _, account := range accounts {
			if account.GetName() == provider.GetAccount() {
				return w.T("Only %s", kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())))
			}
		}
		return w.T("Only %s", provider.GetAccount())
	case len(accounts) < 2:
		return ""
	case provider.GetRotate():
		return w.T("Taking turns among the accounts in rotation")
	case provider.GetAccount() == providersRoundRobin:
		return w.T("One after another")
	case provider.GetAccount() == providersRandom:
		return w.T("At random")
	}
	return w.T("In their order")
}

// providersExhausted says what a provider pinned to one account does when the account reaches its limit, and nothing when the
// provider has no accounts.
func providersExhausted(w *lang.Language, provider *providerv1.Provider) string {
	if len(provider.GetAccounts()) == 0 {
		return ""
	}
	said := w.T("Stop with the limit")
	if provider.GetOnExhausted() == providersSwitch {
		said = w.T("Continue with another account")
	}
	if !provider.GetPinned() {
		return w.T("%s, when pinned to a single account", said)
	}
	return said
}

// providersPicker says which of its models a provider offers in the model picker.
func providersPicker(w *lang.Language, provider *providerv1.Provider) string {
	switch {
	case provider.GetHidden():
		return w.T("None of them")
	case len(provider.GetModels()) > 0:
		return w.N(len(provider.GetModels()), "%d chosen model", "%d chosen models", len(provider.GetModels()))
	}
	return w.T("Every model it lists")
}

// providersProviderDetail draws what a provider is and how it is doing, with the names of its facts width cells wide.
func providersProviderDetail(th m.Theme, w *lang.Language, provider *providerv1.Provider, primary, primaryModel string, width int) m.Node {
	return providersColumn(
		kit.Heading(th, providersLabel(provider), provider.GetStanding()),
		kit.FactsWide(providersProviderFacts(w, provider, primary, primaryModel), width),
		kit.Quiet(th, provider.GetDescription()),
	)
}

// providersProviderFacts returns the facts about a provider: what it is, how it connects, and how it chooses its accounts and models.
func providersProviderFacts(w *lang.Language, provider *providerv1.Provider, primary, primaryModel string) []kit.Fact {
	outside := ""
	if source := provider.GetOutsideSource(); source != "" {
		outside = providersOrigin(w, provider.GetOutsideOrigin(), source)
		if provider.GetOutsideUsed() {
			outside = w.T("%s, in use", outside)
		}
	}
	runs, serves, starts := "", "", ""
	if provider.GetLocal() {
		runs = w.T("Your own hardware")
	}
	if provider.GetAggregator() {
		serves = w.T("Models from many vendors")
	}
	if provider.GetName() == primary && primaryModel != "" {
		starts = w.T("Start on %s", primaryModel)
	}
	state := core.ToneInfo
	if !provider.GetDisabled() {
		state = providersTone(provider)
	}
	return []kit.Fact{
		{Name: w.T("State"), Value: provider.GetState(), Tone: state},
		{Name: w.T("Problem"), Value: provider.GetWhy(), Tone: core.ToneWarn},
		{Name: w.T("Instead"), Value: provider.GetInstead()},
		{Name: w.T("Name"), Value: provider.GetName(), Code: true},
		{Name: w.T("Kind"), Value: provider.GetSpec(), Code: true},
		{Name: w.T("Address"), Value: provider.GetBaseUrl(), Code: true},
		{Name: w.T("Request format"), Value: provider.GetApiMode()},
		{Name: w.T("Default model"), Value: provider.GetDefaultModel(), Code: true},
		{Name: w.T("New sessions"), Value: starts, Tone: core.ToneGood},
		{Name: w.T("Credential"), Value: providersOrigin(w, provider.GetCredentialOrigin(), provider.GetCredentialSource())},
		{Name: w.T("Found credential"), Value: outside},
		{Name: w.T("Left out"), Value: strings.Join(provider.GetIgnored(), ", ")},
		{Name: w.T("Accounts"), Value: providersChoosing(w, provider)},
		{Name: w.T("On account limit"), Value: providersExhausted(w, provider)},
		{Name: w.T("Model picker"), Value: providersPicker(w, provider)},
		{Name: w.T("Runs on"), Value: runs},
		{Name: w.T("Serves"), Value: serves},
		{Name: w.T("Key variables"), Value: strings.Join(provider.GetKeyEnv(), ", "), Code: true},
		{Name: w.T("Also known as"), Value: strings.Join(provider.GetAliases(), ", ")},
	}
}

// providersAccountsPart draws a provider's accounts, each with how it is doing.
func providersAccountsPart(th m.Theme, w *lang.Language, provider *providerv1.Provider) m.Node {
	accounts := provider.GetAccounts()
	rows := make([]m.Node, 0, len(accounts))
	for _, account := range accounts {
		var when []string
		if resets := providersTime(account.GetResets()); resets.After(time.Now()) {
			when = append(when, w.T("limited until %s", providersAt(w, resets)))
		}
		if expires := providersTime(account.GetExpires()); !expires.IsZero() {
			when = append(when, w.T("expires %s", providersAt(w, expires)))
		}
		var trouble m.Node
		if text := account.GetTrouble(); text != "" {
			trouble = m.Text(kit.Clean(text), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord))
		}
		rows = append(rows, m.Col(m.Props{Key: account.GetName(), Style: m.NewStyle().WPct(100)}, providersNodes(
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Dot(th, providersAccountTone(account)),
				m.Text(kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())), kit.Line().FGColor(th.FG).Shrink(1).MinW(4)),
				m.Text(kit.OneLine(account.GetState()), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			),
			m.Col(m.Props{Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)}, providersNodes(
				kit.Quiet(th, account.GetStanding()),
				trouble,
				kit.Quiet(th, strings.Join(when, ", ")),
			)...),
		)...))
	}
	return kit.Part(th, w.T("Accounts"), rows...)
}

// providersAccountDetail draws what one of a provider's accounts is and how it is doing.
func providersAccountDetail(th m.Theme, w *lang.Language, provider *providerv1.Provider, account *providerv1.Account) m.Node {
	count := len(provider.GetAccounts())
	yes := func(on bool) string {
		if on {
			return w.T("Yes")
		}
		return ""
	}
	connects := w.T("A key")
	if account.GetSignsIn() {
		connects = w.T("A sign-in")
	}
	borrowed, limited, rotation, order := "", "", "", ""
	if from := account.GetFromProfile(); from != "" {
		borrowed = w.T("Profile %s", from)
	}
	if resets := providersTime(account.GetResets()); resets.After(time.Now()) {
		limited = providersAt(w, resets)
	}
	if count > 1 {
		rotation = w.OnOff(account.GetRotate())
		order = w.T("%d of %d", account.GetPlace()+1, count)
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: account.GetState(), Tone: providersAccountTone(account)},
		{Name: w.T("Problem"), Value: account.GetTrouble(), Tone: core.ToneWarn},
		{Name: w.T("Last refusal"), Value: account.GetReason(), Tone: core.ToneError},
		{Name: w.T("Missing"), Value: account.GetMissing(), Tone: core.ToneWarn},
		{Name: w.T("Signed in as"), Value: account.GetIdentity()},
		{Name: w.T("Provider"), Value: providersLabel(provider)},
		{Name: w.T("Name"), Value: account.GetName(), Code: true},
		{Name: w.T("Connects with"), Value: connects},
		{Name: w.T("Credential"), Value: providersOrigin(w, account.GetCredentialOrigin(), account.GetCredentialSource())},
		{Name: w.T("Key variable"), Value: account.GetKeyEnv(), Code: true},
		{Name: w.T("Key command"), Value: account.GetKeyCmd(), Code: true},
		{Name: w.T("Program"), Value: account.GetProgram(), Code: true},
		{Name: w.T("Borrowed from"), Value: borrowed},
		{Name: w.T("Fingerprint"), Value: account.GetFingerprint(), Code: true},
		{Name: w.T("Limited until"), Value: limited, Tone: core.ToneWarn},
		{Name: w.T("Expires"), Value: providersAt(w, providersTime(account.GetExpires()))},
		{Name: w.T("Renews itself"), Value: yes(account.GetRenewable())},
		{Name: w.T("In use"), Value: yes(account.GetActive())},
		{Name: w.T("Rotation"), Value: rotation},
		{Name: w.T("Order"), Value: order},
	}
	fields := account.GetFields()
	held := make([]kit.Fact, 0, len(fields))
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		held = append(held, kit.Fact{Name: key, Value: fields[key], Code: true})
	}
	// The account's facts and its fields share one name column, so their values start in one column.
	width := kit.FactsWidth(facts, held)
	var more m.Node
	if len(held) > 0 {
		more = kit.Part(th, w.T("Fields"), kit.FactsWide(held, width))
	}
	return providersColumn(
		kit.Heading(th, kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())), account.GetStanding()),
		kit.FactsWide(facts, width),
		more,
	)
}

// providersUsagePart draws how much of its quota the account in use used, according to its provider, with problem on top when reading
// the usage again failed.
func providersUsagePart(th m.Theme, w *lang.Language, usage *providerv1.AccountUsage, problem string, width int) m.Node {
	if usage == nil && problem == "" {
		return nil
	}
	rows := make([]m.Node, 0, len(usage.GetWindows())+5)
	if problem != "" {
		rows = append(rows, m.Text(kit.Clean(problem), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	if plan := usage.GetPlan(); plan != "" {
		rows = append(rows, kit.FactsWide([]kit.Fact{{Name: w.As("subscription", "Plan"), Value: plan}}, width))
	}
	for n, window := range usage.GetWindows() {
		cells := []m.Node{m.Text(kit.OneLine(window.GetLabel()), kit.Line().FGColor(th.FG).W(22))}
		if providersHas(window, "used") {
			used := window.GetUsed()
			if usage.GetBars() {
				cells = append(cells, kit.Meter(th, used/100, 16))
			}
			cells = append(cells, m.Text(w.T("%s%% used", w.Number(math.Round(used))), kit.Line().FGColor(th.FGSecondary)))
		}
		if resets := providersTime(window.GetResets()); !resets.IsZero() {
			cells = append(cells, m.Text(w.T("resets %s", providersAt(w, resets)), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)))
		}
		rows = append(rows, m.Col(m.Props{Key: "window-" + strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, providersNodes(
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, cells...),
			kit.Quiet(th, window.GetDetail()),
		)...))
	}
	rows = append(rows, providersNodes(kit.Items(th, core.ToneInfo, usage.GetDetails()...))...)
	if unavailable := usage.GetUnavailable(); unavailable != "" {
		rows = append(rows, m.Text(kit.Clean(unavailable), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	if fetched := providersTime(usage.GetFetched()); !fetched.IsZero() {
		rows = append(rows, kit.Quiet(th, w.T("Read %s", kit.Since(w, fetched))))
	}
	return kit.Part(th, cmp.Or(kit.OneLine(usage.GetTitle()), w.T("Usage")), rows...)
}

// providersModelsPart draws how many models a provider lists and the ones it offers in the model picker.
func providersModelsPart(th m.Theme, w *lang.Language, provider *providerv1.Provider, read providersRead[*providerv1.ModelsResponse],
	loading bool) m.Node {
	if read.name != provider.GetName() {
		if loading {
			return kit.Part(th, w.T("Models"), m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
		}
		return nil
	}
	if read.problem != "" {
		return kit.Part(th, w.T("Models"), m.Text(kit.Clean(read.problem), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	answer := read.answer
	ids := answer.GetModels()
	details := providersDetails(answer)
	var shown []string
	picked := 0
	for _, id := range ids {
		if !providersOffers(provider, id) {
			continue
		}
		picked++
		if len(shown) < 8 {
			shown = append(shown, providersModelTitle(id, details[id]))
		}
	}
	summary := w.N(len(ids), "%d model", "%d models", len(ids))
	switch {
	case provider.GetHidden():
		summary = w.T("%s, none in the model picker", summary)
	case len(provider.GetModels()) > 0:
		summary = w.T("%s, %d in the model picker", summary, picked)
	}
	var more, unlisted, limited m.Node
	if picked > len(shown) {
		more = kit.Quiet(th, w.T("and %d more", picked-len(shown)))
	}
	if text := answer.GetUnlisted(); text != "" {
		unlisted = m.Text(kit.Clean(text), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord))
	}
	if until := providersTime(answer.GetAccountLimitedUntil()); until.After(time.Now()) {
		limited = m.Text(w.T("Every account is limited until %s.", providersAt(w, until)), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord))
	}
	return kit.Part(th, w.T("Models"), kit.Quiet(th, summary), kit.Items(th, core.ToneInfo, shown...), more, unlisted, limited)
}

// providersLimitsPart draws the overrides the profile keeps for a provider and its models, with the names of the overrides for every
// model width cells wide.
func providersLimitsPart(th m.Theme, w *lang.Language, provider *providerv1.Provider, limits *providerv1.LimitsResponse, width int) m.Node {
	name, fields := provider.GetName(), limits.GetFields()
	var rows []m.Node
	if all := providersLimitOf(limits, name, ""); all != nil {
		rows = append(rows, kit.Quiet(th, w.T("For every model")), kit.FactsWide(providersLimitFacts(w, fields, all), width))
	}
	var models []string
	for _, limit := range limits.GetLimits() {
		if limit.GetProvider() == name && limit.GetModel() != "" {
			models = append(models, w.T("%s: %s", limit.GetModel(), providersLimitSummary(w, fields, limit)))
		}
	}
	rows = append(rows, providersNodes(kit.Items(th, core.ToneInfo, models...))...)
	return kit.Part(th, w.T("Overrides"), rows...)
}

// providersTimeoutsPart draws the timeouts the profile keeps for a provider's models.
func providersTimeoutsPart(th m.Theme, w *lang.Language, provider *providerv1.Provider) m.Node {
	held := provider.GetModelTimeouts()
	lines := make([]string, 0, len(held))
	for _, model := range slices.Sorted(maps.Keys(held)) {
		var parts []string
		if text := providersSeconds(held[model].GetTimeoutSeconds()); text != "" {
			parts = append(parts, w.T("request %s", text))
		}
		if text := providersSeconds(held[model].GetStaleTimeoutSeconds()); text != "" {
			parts = append(parts, w.T("silence %s", text))
		}
		lines = append(lines, w.T("%s: %s", model, strings.Join(parts, ", ")))
	}
	return kit.Part(th, w.T("Model timeouts"), kit.Items(th, core.ToneInfo, lines...))
}

// providersStatusPart draws how a provider connects, from what the server knows without asking the provider, with the names of its
// facts width cells wide.
func providersStatusPart(th m.Theme, w *lang.Language, provider *providerv1.Provider, read providersRead[*providerv1.StatusResponse],
	width int) m.Node {
	if read.name != provider.GetName() {
		return nil
	}
	if read.problem != "" {
		return kit.Part(th, w.T("Connection"), m.Text(kit.Clean(read.problem), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	facts := providersStatusFacts(w, read.answer)
	if len(facts) == 0 {
		return nil
	}
	return kit.Part(th, w.T("Connection"), kit.FactsWide(facts, width))
}

// providersStatusFacts returns how a provider connects as named facts, the reason it cannot send requests first, and nothing when
// the server says nothing about it.
func providersStatusFacts(w *lang.Language, answer *providerv1.StatusResponse) []kit.Fact {
	facts := make([]kit.Fact, 0, len(answer.GetDetails())+1)
	if !answer.GetLoggedIn() && answer.GetError() != "" {
		facts = append(facts, kit.Fact{Name: w.T("Cannot send"), Value: answer.GetError(), Tone: core.ToneError})
	}
	for _, detail := range answer.GetDetails() {
		facts = append(facts, kit.Fact{Name: kit.OneLine(detail.GetName()), Value: detail.GetValue()})
	}
	return facts
}

// providersCheckProps are the inputs for drawing the dialog that checks a provider's sign-in with the provider.
type providersCheckProps struct {
	// profile is the provider's profile, provider its name and label what the user calls it
	profile, provider, label string
	// close closes the dialog
	close func()
}

// providersCheck checks with a provider that its sign-in works and shows what the check found.
var providersCheck = m.Component(func(c *m.Ctx, p providersCheckProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.StatusResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).Status(ctx, &providerv1.StatusRequest{Profile: p.profile, Provider: p.provider,
			Check: true})
	}, nil)
	var body m.Node
	switch {
	case !read.Ready && read.Problem == "":
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Checking with the provider")})
	case read.Problem != "":
		body = m.Text(kit.Clean(read.Problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	default:
		verdict := m.Text(w.T("%s can send requests.", p.label), m.NewStyle().FGColor(th.Success).WrapMode(m.WrapWord))
		if !read.Value.GetLoggedIn() {
			verdict = m.Text(w.T("%s cannot send requests.", p.label), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
		}
		var facts m.Node
		if found := providersStatusFacts(w, read.Value); len(found) > 0 {
			facts = kit.Facts(found)
		}
		body = providersColumn(verdict, facts)
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Check %s", p.label), Width: kit.DialogWidth(win.W, 84), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "check-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true, OnClick: p.close})),
	}, m.ScrollView(m.ScrollViewProps{ID: "check-said", Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))}, body))
})

// target returns where a connection to provider saves its account, narrowed to account when account is not nil.
func (d providersDo) target(provider *providerv1.Provider, account *providerv1.Account) providersTarget {
	return providersTarget{profile: d.s.profile, provider: provider.GetName(), kind: provider.GetSpec(), label: providersLabel(provider),
		account: account.GetName(), accountTitle: kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())), keyEnv: provider.GetKeyEnv(),
		signup: provider.GetSignupUrl(), done: func(string) { d.s.reload() }}
}

// again connects account of provider again, the way it connects: a new sign-in for an account that signs in, and a new key for an
// account that uses a key.
func (d providersDo) again(provider *providerv1.Provider, account *providerv1.Account) {
	providersConnect(d.nav, d.target(provider, account))
}

// enable turns provider on for requests and model discovery, or off.
func (d providersDo) enable(provider *providerv1.Provider, on bool) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		answer, err := providerv1connect.NewProviderServiceClient(conn).SetEnabled(ctx, &providerv1.SetEnabledRequest{Profile: d.s.profile,
			Provider: provider.GetName(), On: on})
		if err == nil {
			providersTell(d.app, answer.GetSaid())
		}
		return err
	}, d.s.reload)
}

// offered shows the models of provider in the model picker, or hides them all.
func (d providersDo) offered(provider *providerv1.Provider, on bool) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		answer, err := providerv1connect.NewProviderServiceClient(conn).SetOffered(ctx, &providerv1.SetOfferedRequest{Profile: d.s.profile,
			Provider: provider.GetName(), On: on})
		if err == nil {
			providersTell(d.app, answer.GetSaid())
		}
		return err
	}, d.s.reload)
}

// check opens the dialog that checks provider's sign-in with the provider.
func (d providersDo) check(provider *providerv1.Provider) {
	d.nav.Ask(func(close func()) m.Node {
		return providersCheck(providersCheckProps{profile: d.s.profile, provider: provider.GetName(), label: providersLabel(provider), close: close})
	})
}

// rename gives provider another title, and its configuration key with it, then chooses it under its key.
func (d providersDo) rename(provider *providerv1.Provider) {
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{
			Title: d.w.T("Rename %s", providersLabel(provider)), Value: provider.GetDisplayName(), Action: d.w.T("Rename"), Close: close,
			About: d.w.T("Settings, sessions, scheduled jobs and tasks that use the provider follow the rename. Without a name, the provider takes its kind's name."),
			Submit: func(_ context.Context, title string) error {
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RenameResponse, error) {
					return service.Rename(ctx, &providerv1.RenameRequest{Profile: d.s.profile, Provider: provider.GetName(),
						Title: strings.TrimSpace(title), RequestId: uuid.NewString()})
				})
				if err == nil {
					d.s.reload()
					d.s.show(providersTabList, providersProviderKey(cmp.Or(answer.GetProvider().GetName(), provider.GetName())))
				}
				return err
			},
		})
	})
}

// address moves provider to another server address, asking for the key that address needs when it is another server.
func (d providersDo) address(provider *providerv1.Provider) {
	label := providersLabel(provider)
	fields := []kit.Field{{Key: "address", Label: d.w.T("Address"), Value: provider.GetBaseUrl(), Hint: d.w.T("The default for its kind")}}
	if provider.GetKeyed() {
		fields = append(fields,
			kit.Field{Key: "key", Label: d.w.T("API key for this address"), Kind: kit.FieldSecret,
				Help: d.w.T("Needed when the address is on another server. Without one, the provider keeps its current key.")},
			kit.Field{Key: "forget", Label: d.w.T("Forget the provider's current key"), Kind: kit.FieldToggle, Value: "false"})
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: d.w.T("Address for %s", label), Fields: fields, Action: d.w.T("Save"), Close: close,
			About: d.w.T("The server address where the provider sends its requests. Without one, the provider goes back to the default address for its kind."),
			Submit: func(_ context.Context, values map[string]string) error {
				request := &providerv1.SetAddressRequest{Profile: d.s.profile, Provider: provider.GetName(),
					Address: strings.TrimSpace(values["address"]), RequestId: uuid.NewString()}
				if key := strings.TrimSpace(values["key"]); key != "" {
					request.Key = &key
				} else if values["forget"] == "true" {
					forgotten := ""
					request.Key = &forgotten
				}
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetAddressResponse, error) {
					return service.SetAddress(ctx, request)
				})
				switch {
				case err != nil:
					return err
				case answer.GetNeedsKey():
					return errors.New(d.w.T("Moving %s from %s to %s needs the API key for that address. Type it above, or turn on forgetting the key.",
						label, answer.GetFrom(), answer.GetTo()))
				}
				providersTell(d.app, answer.GetSaid())
				d.s.reload()
				return nil
			},
		})
	})
}

// remove deletes provider with its accounts, after the user confirms it.
func (d providersDo) remove(provider *providerv1.Provider) {
	d.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{
			Title: d.w.T("Remove %s?", providersLabel(provider)), Danger: true, Action: d.w.T("Remove"), Close: close,
			About: d.w.T("Its accounts and their keys are deleted. Settings, sessions, scheduled jobs and tasks that use it are cleared."),
			Run: func(context.Context) error {
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RemoveResponse, error) {
					return service.Remove(ctx, &providerv1.RemoveRequest{Profile: d.s.profile, Provider: provider.GetName(), RequestId: uuid.NewString()})
				})
				if err == nil {
					providersTell(d.app, answer.GetSaid())
					d.s.reload()
				}
				return err
			},
		})
	})
}

// signOut signs out of provider after the user confirms it. With all it removes all the provider's accounts, stops using the
// credentials found for it outside icebath, and clears the settings that start sessions on it. Without all it removes the account the
// provider uses, and the provider keeps its other accounts.
func (d providersDo) signOut(provider *providerv1.Provider, all bool) {
	label := providersLabel(provider)
	title := d.w.T("Sign out of %s?", label)
	about := d.w.T("Its accounts are removed with the keys their sign-ins kept, credentials found outside icebath are left out, and settings that start sessions on it are cleared.")
	if !all {
		using := provider.GetUsing()
		for _, account := range provider.GetAccounts() {
			if account.GetName() == using {
				using = kit.OneLine(cmp.Or(account.GetTitle(), account.GetName()))
			}
		}
		title = d.w.T("Sign out of %s on %s?", using, label)
		about = d.w.T("The account is removed with the keys its sign-ins kept, and %s continues with its other accounts.", label)
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{
			Title: title, Danger: true, Action: d.w.T("Sign out"), Close: close, About: about,
			Run: func(context.Context) error {
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SignOutResponse, error) {
					return service.SignOut(ctx, &providerv1.SignOutRequest{Profile: d.s.profile, Provider: provider.GetName(), All: all,
						RequestId: uuid.NewString()})
				})
				if err == nil {
					providersTell(d.app, answer.GetSaid())
					d.s.reload()
				}
				return err
			},
		})
	})
}

// order lets the user pick how provider chooses among its accounts: one way for all of them, or one account alone.
func (d providersDo) order(provider *providerv1.Provider) {
	current := providersInOrder
	switch {
	case provider.GetPinned():
		current = provider.GetAccount()
	case provider.GetRotate():
		current = providersTurns
	case strings.HasPrefix(provider.GetAccount(), "@"):
		current = provider.GetAccount()
	}
	every := d.w.T("Every account")
	options := []kit.Option{
		{Value: providersInOrder, Title: d.w.T("In their order"), About: d.w.T("Try the accounts in order, the next one when one is limited"), Group: every},
		{Value: providersTurns, Title: d.w.T("Take turns"), About: d.w.T("Spread sessions over the accounts in rotation"), Group: every},
		{Value: providersRoundRobin, Title: d.w.T("One after another"), About: d.w.T("Use each account in turn, request by request"), Group: every},
		{Value: providersRandom, Title: d.w.T("At random"), About: d.w.T("Pick an account at random"), Group: every},
	}
	for _, account := range provider.GetAccounts() {
		options = append(options, kit.Option{Value: account.GetName(), Title: kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())),
			About: kit.OneLine(account.GetState()), Group: d.w.T("Only one account")})
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: d.w.T("How %s chooses an account", providersLabel(provider)), Options: options, Current: current,
			Close: close,
			Submit: func(_ context.Context, value string) error {
				_, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.UseAccountResponse, error) {
					return service.UseAccount(ctx, &providerv1.UseAccountRequest{Profile: d.s.profile, Provider: provider.GetName(), Account: value})
				})
				if err == nil {
					d.s.reload()
				}
				return err
			}})
	})
}

// exhausted lets the user pick what provider does when the one account it is pinned to reaches its limit.
func (d providersDo) exhausted(provider *providerv1.Provider) {
	current := cmp.Or(provider.GetOnExhausted(), providersStop)
	d.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{
			Title: d.w.T("When the %s account reaches its limit", providersLabel(provider)), Current: current, Close: close,
			Options: []kit.Option{
				{Value: providersStop, Title: d.w.T("Stop"), About: d.w.T("Stop and say the account reached its limit")},
				{Value: providersSwitch, Title: d.w.T("Switch accounts"), About: d.w.T("Continue with another account")},
			},
			Submit: func(_ context.Context, value string) error {
				_, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetOnExhaustedResponse, error) {
					return service.SetOnExhausted(ctx, &providerv1.SetOnExhaustedRequest{Profile: d.s.profile, Provider: provider.GetName(), Policy: value})
				})
				if err == nil {
					d.s.reload()
				}
				return err
			}})
	})
}

// outside lets the user stop using the credential found for provider outside icebath, or go back to using a credential that was left
// out.
func (d providersDo) outside(provider *providerv1.Provider) {
	ignored := provider.GetIgnored()
	var options []kit.Option
	if source := provider.GetOutsideSource(); source != "" && !slices.Contains(ignored, source) {
		badge := d.w.T("found")
		if provider.GetOutsideUsed() {
			badge = d.w.T("in use")
		}
		options = append(options, kit.Option{Value: "off\x00" + source, Title: d.w.T("Leave out %s", source), Badge: badge,
			About: providersOrigin(d.w, provider.GetOutsideOrigin(), "")})
	}
	for _, source := range ignored {
		options = append(options, kit.Option{Value: "on\x00" + source, Title: d.w.T("Use %s again", source), Badge: d.w.T("left out")})
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: d.w.T("Credentials found for %s", providersLabel(provider)), Options: options, Close: close,
			Submit: func(_ context.Context, value string) error {
				turn, source, _ := strings.Cut(value, "\x00")
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetOutsideResponse, error) {
					return service.SetOutside(ctx, &providerv1.SetOutsideRequest{Profile: d.s.profile, Provider: provider.GetName(), Source: source,
						On: turn == "on"})
				})
				if err == nil {
					providersTell(d.app, answer.GetSaid())
					d.s.reload()
				}
				return err
			}})
	})
}

// use pins provider to its account named account.
func (d providersDo) use(provider *providerv1.Provider, account string) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		_, err := providerv1connect.NewProviderServiceClient(conn).UseAccount(ctx, &providerv1.UseAccountRequest{Profile: d.s.profile,
			Provider: provider.GetName(), Account: account})
		return err
	}, d.s.reload)
}

// reset forgets the limits and failures the provider reported for account, or for every account of provider when account is nil.
func (d providersDo) reset(provider *providerv1.Provider, account *providerv1.Account) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		answer, err := providerv1connect.NewProviderServiceClient(conn).Reset(ctx, &providerv1.ResetRequest{Profile: d.s.profile,
			Provider: provider.GetName(), Account: account.GetName()})
		if err == nil {
			cleared := int(answer.GetCleared())
			providersTell(d.app, d.w.N(cleared, "Cleared limits for %d account.", "Cleared limits for %d accounts.", cleared))
		}
		return err
	}, d.s.reload)
}

// renew refreshes the sign-in of account of provider at once.
func (d providersDo) renew(provider *providerv1.Provider, account *providerv1.Account) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		answer, err := providerv1connect.NewProviderServiceClient(conn).Renew(ctx, &providerv1.RenewRequest{Profile: d.s.profile,
			Provider: provider.GetName(), Account: account.GetName(), RequestId: uuid.NewString()})
		if err == nil {
			providersTell(d.app, cmp.Or(answer.GetAccount().GetStanding(), d.w.T("Renewed the sign-in for %s.",
				kit.OneLine(cmp.Or(account.GetTitle(), account.GetName())))))
		}
		return err
	}, d.s.reload)
}

// turns puts account of provider into rotation, or takes it out.
func (d providersDo) turns(provider *providerv1.Provider, account *providerv1.Account, on bool) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		answer, err := providerv1connect.NewProviderServiceClient(conn).SetTurns(ctx, &providerv1.SetTurnsRequest{Profile: d.s.profile,
			Provider: provider.GetName(), Account: account.GetName(), On: on})
		if err == nil {
			providersTell(d.app, answer.GetSaid())
		}
		return err
	}, d.s.reload)
}

// move puts account of provider at place in the order the provider tries its accounts in.
func (d providersDo) move(provider *providerv1.Provider, account *providerv1.Account, place int32) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		_, err := providerv1connect.NewProviderServiceClient(conn).MoveAccount(ctx, &providerv1.MoveAccountRequest{Profile: d.s.profile,
			Provider: provider.GetName(), Account: account.GetName(), Priority: max(0, place)})
		return err
	}, d.s.reload)
}

// keep stores the key account of provider reads from an environment variable in the profile instead.
func (d providersDo) keep(provider *providerv1.Provider, account *providerv1.Account) {
	d.run.Do(d.w.T("Providers"), func(ctx context.Context, conn core.Conn) error {
		_, err := providerv1connect.NewProviderServiceClient(conn).KeepKey(ctx, &providerv1.KeepKeyRequest{Profile: d.s.profile,
			Provider: provider.GetName(), Account: account.GetName(), RequestId: uuid.NewString()})
		if err == nil {
			providersTell(d.app, d.w.T("The key for %s is stored in the profile.", kit.OneLine(cmp.Or(account.GetTitle(), account.GetName()))))
		}
		return err
	}, d.s.reload)
}

// renameAccount gives account of provider another title, and its storage key with it, then chooses it under its key.
func (d providersDo) renameAccount(provider *providerv1.Provider, account *providerv1.Account) {
	title := kit.OneLine(cmp.Or(account.GetTitle(), account.GetName()))
	d.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{
			Title: d.w.T("Rename %s", title), Value: account.GetTitle(), Action: d.w.T("Rename"), Close: close,
			About: d.w.T("Settings and sessions that use the account follow the rename."),
			Submit: func(_ context.Context, name string) error {
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RenameAccountResponse, error) {
					return service.RenameAccount(ctx, &providerv1.RenameAccountRequest{Profile: d.s.profile, Provider: provider.GetName(),
						Account: account.GetName(), Name: strings.TrimSpace(name), RequestId: uuid.NewString()})
				})
				if err == nil {
					d.s.reload()
					d.s.show(providersTabList, providersAccountKey(provider.GetName(), cmp.Or(answer.GetAccount().GetName(), account.GetName())))
				}
				return err
			},
		})
	})
}

// removeAccount deletes account of provider with the keys its sign-ins kept, after the user confirms it.
func (d providersDo) removeAccount(provider *providerv1.Provider, account *providerv1.Account) {
	d.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{
			Title:  d.w.T("Remove the account %s?", kit.OneLine(cmp.Or(account.GetTitle(), account.GetName()))),
			Detail: providersLabel(provider), Danger: true, Action: d.w.T("Remove"), Close: close,
			About: d.w.T("The account is deleted with the keys its sign-ins kept, and settings and sessions that use it are cleared."),
			Run: func(context.Context) error {
				answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RemoveAccountResponse, error) {
					return service.RemoveAccount(ctx, &providerv1.RemoveAccountRequest{Profile: d.s.profile, Provider: provider.GetName(),
						Account: account.GetName(), RequestId: uuid.NewString()})
				})
				if err == nil {
					providersTell(d.app, answer.GetSaid())
					d.s.reload()
				}
				return err
			},
		})
	})
}
