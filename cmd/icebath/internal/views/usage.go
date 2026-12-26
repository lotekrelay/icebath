package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// usageView reports the tokens and the money the shown session used, the context it fills, and the account limits each provider
// reports.
func usageView() View {
	return View{
		Target: "usage", Title: "Usage", About: "Tokens and cost of this session, the context it fills, and your account limits",
		Group: GroupModels, Words: "tokens cost spend money limits quota rate account billing context plan",
		Render: func(open Open) m.Node { return usagePage(open) },
	}
}

// usageAccount is the usage one provider reports for its active account.
type usageAccount struct {
	// provider is the provider
	provider *providerv1.Provider
	// usage is its reading, and problem why it could not be read
	usage   *providerv1.AccountUsage
	problem string
}

// usagePage draws the usage of the shown session as it runs: its tokens, its cost, its helpers and the context it fills, then what each
// provider reports of its account's limits.
var usagePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	shown := m.UseStore(c, app.Shown)
	ready := m.UseStore(c, app.Ready)
	busy := shown.Busy()
	stored := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.Session, error) {
		if shown.ID == "" {
			return nil, nil
		}
		answer, err := sessionsv1connect.NewSessionServiceClient(conn).Get(ctx, &sessionsv1.GetRequest{Id: shown.ID})
		return answer.GetSession(), err
	}, nil, shown.ID, busy)
	accounts := kit.UseLoad(c, usageAccounts, nil)

	var state *agentv1.State
	if shown.T != nil {
		state = shown.T.State()
	}
	provider := cmp.Or(state.GetProvider(), stored.Value.GetProvider(), ready.GetProvider())
	model := cmp.Or(state.GetModel(), stored.Value.GetModel(), ready.GetModel())
	session := shown.ID
	report := func() {
		run.Do(w.T("Usage"), func(ctx context.Context, _ core.Conn) error {
			answer, err := app.Run(ctx, "/usage")
			if err != nil {
				return err
			}
			if answer.GetOutcome() != "ran" {
				return errors.New(answer.GetOutput())
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Usage"), Prose: answer.GetOutput(), Close: close})
			})
			return nil
		})
	}
	noSession := off(session == "", w.T("This window does not show a session yet."))
	actions := []kit.Action{
		{Key: "o", Title: w.T("full report"), Off: noSession, Run: report},
		{Key: "m", Title: w.T("model"), Run: func() { nav.Open("model", "") }},
		{Key: "R", Title: w.T("refresh"), Quiet: true, Run: func() {
			stored.Reload()
			accounts.Reload()
		}},
		{Title: w.T("use a banked reset"), Quiet: true, Off: noSession, Run: func() {
			nav.Ask(func(close func()) m.Node { return usageReset(usageResetProps{close: close, done: accounts.Reload}) })
		}},
		{Title: w.T("insights"), Run: func() { nav.Open("insights", "") }},
	}
	// The note says what the session runs on, so the heading under it does not say it again.
	runsOn := state.GetProviderTitle()
	if runsOn == "" && ready.GetProvider() == provider {
		runsOn = ready.GetProviderTitle()
	}
	runsOn = cmp.Or(runsOn, provider)
	if model != "" && runsOn != "" {
		runsOn = w.T("%s, %s", runsOn, model)
	}
	page := kit.PageProps{Title: w.T("Usage"), Note: cmp.Or(runsOn, model), Close: open.Close, Actions: actions,
		Busy: run.Busy || stored.Loading && stored.Ready || accounts.Loading && accounts.Ready}

	// The page's sheets share one name column, so their values start in one column.
	parts := []m.Node{}
	used := stored.Value.GetUsage()
	tokens, helpers := usageTokens(w, used, state), usageHelpers(w, stored.Value.GetHelpers())
	width := kit.FactsWidth(tokens, helpers)
	switch {
	case session == "":
		parts = append(parts, kit.Heading(th, w.T("No session yet"),
			w.T("The tokens and the cost of the session this window shows appear here once it sent its first message.")))
	case stored.Problem != "" && !stored.Ready:
		parts = append(parts, kit.Heading(th, w.T("This session"), ""), m.Text(stored.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	default:
		parts = append(parts, kit.Heading(th, w.T("This session"), ""), kit.FactsWide(tokens, width))
	}
	if fill := usageContext(th, w, state, width); fill != nil {
		parts = append(parts, kit.Part(th, w.T("Context"), fill...))
	}
	if len(helpers) > 0 {
		parts = append(parts, kit.Part(th, w.T("Helper models"), kit.FactsWide(helpers, width)))
	}
	parts = append(parts, kit.Buttons("usage-act", actions...))
	held := slices.Clone(accounts.Value)
	slices.SortStableFunc(held, func(a, b usageAccount) int { return usageFirst(a, provider) - usageFirst(b, provider) })
	for _, account := range held {
		parts = append(parts, usageAccountPart(usageAccountProps{account: account, done: accounts.Reload}).Key(account.provider.GetName()))
	}
	switch {
	case !accounts.Ready && accounts.Problem == "":
		parts = append(parts, kit.Part(th, w.T("Accounts"), m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})))
	case accounts.Problem != "":
		parts = append(parts, kit.Part(th, w.T("Accounts"), m.Text(accounts.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))))
	case len(held) == 0:
		parts = append(parts, kit.Part(th, w.T("Accounts"), kit.Quiet(th, w.T("None of this profile's providers reports account limits."))))
	}
	return kit.Page(page, kit.Scroll("usage", parts...))
})

// usageFirst orders the accounts: the provider the session runs on first.
func usageFirst(account usageAccount, provider string) int {
	if account.provider.GetName() == provider {
		return 0
	}
	return 1
}

// usageTokens lists the tokens a session used by kind, its model calls and its cost.
func usageTokens(w *lang.Language, used *sessionsv1.Usage, state *agentv1.State) []kit.Fact {
	total := used.GetInput() + used.GetCacheRead() + used.GetCacheWrite() + used.GetOutput()
	cost := usageCost(w, used)
	if cost == "" && state.GetCost() > 0 {
		cost = kit.Cost(state.GetCost())
	}
	tokens := func(n int64) string {
		if n <= 0 {
			return ""
		}
		return w.Number(n)
	}
	speed := ""
	if state.GetTokensPerSecond() > 0 {
		speed = w.T("%s tokens a second, answers after %s", w.Number(float64(int64(state.GetTokensPerSecond()*10))/10),
			kit.Took(time.Duration(state.GetLatency()*float64(time.Second))))
	}
	cached := ""
	if hit := state.GetCacheHit(); hit > 0 {
		cached = w.T("%d%% of the prompt", hit)
	}
	return []kit.Fact{
		{Name: w.T("Input tokens"), Value: tokens(used.GetInput())},
		{Name: w.T("Cache read"), Value: tokens(used.GetCacheRead())},
		{Name: w.T("Cache write"), Value: tokens(used.GetCacheWrite())},
		{Name: w.T("Output tokens"), Value: tokens(used.GetOutput())},
		{Name: w.T("Reasoning tokens"), Value: tokens(used.GetReasoning())},
		{Name: w.T("All tokens"), Value: tokens(total)},
		{Name: w.T("Model calls"), Value: tokens(used.GetApiCalls())},
		{Name: w.T("Cost"), Value: cost},
		{Name: w.T("Served from cache"), Value: cached},
		{Name: w.T("Pace"), Value: speed},
		{Name: w.T("Speed tier"), Value: cmp.Or(used.GetTier(), state.GetSpeed())},
		{Name: w.T("Billing"), Value: used.GetMode()},
	}
}

// usageCost says what tokens cost: included in a plan, what the provider billed, or what icebath reckons.
func usageCost(w *lang.Language, used *sessionsv1.Usage) string {
	switch {
	case used.GetCostStatus() == "included" && used.GetEstimatedCost() == 0:
		return w.T("Included in your plan")
	case used.GetActualCost() > 0:
		return kit.Cost(used.GetActualCost())
	case used.GetBilled():
		return w.T("Nothing billed")
	case used.GetEstimatedCost() > 0:
		return w.T("About %s", kit.Cost(used.GetEstimatedCost()))
	}
	return ""
}

// usageContext draws how full the session's context window is, and how the server counts it. Its facts' names take at least width
// cells.
func usageContext(th m.Theme, w *lang.Language, state *agentv1.State, width int) []m.Node {
	most := state.GetContextMax()
	if most <= 0 {
		return nil
	}
	held := min(state.GetContextUsed(), most)
	share := float64(held) / float64(most)
	words := w.T("%s tokens out of %s, %d%% full", w.Number(held), w.Number(most), int(share*100+0.5))
	if state.GetContextEstimated() {
		words = w.T("About %s tokens out of %s, %d%% full", w.Number(held), w.Number(most), int(share*100+0.5))
	}
	marker := ""
	switch state.GetContextMarker() {
	case "pinned":
		marker = w.T("Your settings pin the window.")
	case "fallback":
		marker = w.T("The model's window is not published, so icebath assumes this size.")
	}
	summaries := ""
	if n := state.GetCompressions(); n > 0 {
		summaries = w.Number(n)
	}
	return []m.Node{
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
			kit.Meter(th, share, 24),
			m.Text(words, kit.Line().FGColor(th.FG).Flex(1).MinW(0)),
		),
		kit.FactsWide([]kit.Fact{
			{Name: w.T("Window"), Value: marker},
			{Name: w.T("Summaries so far"), Value: summaries},
			{Name: w.T("This reply wrote"), Value: voiceIf(state.GetReplyOutput() > 0, w.T("%s tokens", w.Number(state.GetReplyOutput())))},
		}, width),
	}
}

// usageHelpers lists what each helper task in a session used, such as titling or summaries, and the sum.
func usageHelpers(w *lang.Language, helpers map[string]*sessionsv1.Usage) []kit.Fact {
	if len(helpers) == 0 {
		return nil
	}
	var facts []kit.Fact
	var calls, tokens int64
	for _, name := range slices.Sorted(maps.Keys(helpers)) {
		used := helpers[name]
		count := used.GetInput() + used.GetCacheRead() + used.GetCacheWrite() + used.GetOutput()
		value := w.T("%s, %s tokens", w.N(used.GetApiCalls(), "%d call", "%d calls", used.GetApiCalls()), w.Number(count))
		if cost := usageCost(w, used); cost != "" {
			value = w.T("%s, %s", value, cost)
		}
		facts = append(facts, kit.Fact{Name: usageHelper(name), Value: value})
		calls, tokens = calls+used.GetApiCalls(), tokens+count
	}
	return append(facts, kit.Fact{Name: w.T("All helpers"), Value: w.T("%s tokens in %s", w.Number(tokens),
		w.N(calls, "%d model call", "%d model calls", calls))})
}

// usageHelper returns a helper task's name as words, such as "Goal judge" for the server's goal_judge.
func usageHelper(name string) string {
	words := strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(name))
	if words == "" {
		return name
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

// usageAccounts reads the current account usage from every provider that reports it.
func usageAccounts(ctx context.Context, conn core.Conn) ([]usageAccount, error) {
	service := providerv1connect.NewProviderServiceClient(conn)
	listed, err := service.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return nil, err
	}
	var accounts []usageAccount
	for _, provider := range listed.GetProviders() {
		if provider.GetUsage() && !provider.GetDisabled() {
			accounts = append(accounts, usageAccount{provider: provider, usage: provider.GetAccountUsage()})
		}
	}
	var wait sync.WaitGroup
	for n := range accounts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			answer, err := service.Usage(ctx, &providerv1.UsageRequest{Provider: accounts[n].provider.GetName()})
			switch {
			case err != nil:
				accounts[n].problem = core.Said(err)
			case answer.GetUsage() != nil:
				accounts[n].usage = answer.GetUsage()
			}
		}()
	}
	wait.Wait()
	return accounts, nil
}

// usageAccountProps configure the part about one provider's account.
type usageAccountProps struct {
	// account is the provider and its reading
	account usageAccount
	// done hears that its limits were cleared
	done func()
}

// usageAccountPart draws a provider's report on its account: the plan, a bar for each limit window with its reset time, and the
// further lines in the report.
var usageAccountPart = m.Component(func(c *m.Ctx, p usageAccountProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	provider, usage := p.account.provider, p.account.usage
	name := provider.GetName()
	rows := []m.Node{kit.Facts([]kit.Fact{
		{Name: w.As("subscription", "Plan"), Value: usage.GetPlan()},
		{Name: w.T("Read"), Value: usageWhen(w, kit.At(usage.GetFetched()), usage.GetFetched() != nil)},
		{Name: w.T("Not read"), Value: cmp.Or(p.account.problem, usage.GetUnavailable()), Tone: core.ToneWarn},
	})}
	for n, window := range usage.GetWindows() {
		rows = append(rows, usageWindowLine(usageWindowProps{window: window, bar: usage.GetBars()}).Key(w.Number(n)))
	}
	if items := kit.Items(th, core.ToneInfo, usage.GetDetails()...); items != nil {
		rows = append(rows, items)
	}
	rows = append(rows, kit.Buttons("usage-account-"+name,
		kit.Action{Title: w.T("clear limits"), Run: func() {
			run.Do(w.T("Usage"), func(ctx context.Context, conn core.Conn) error {
				answer, err := providerv1connect.NewProviderServiceClient(conn).Reset(ctx, &providerv1.ResetRequest{Provider: name})
				if err == nil {
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Usage"), Text: w.N(answer.GetCleared(),
						"icebath forgot the limits of %d account.", "icebath forgot the limits of %d accounts.", answer.GetCleared())})
				}
				return err
			}, p.done)
		}},
		kit.Action{Title: w.T("provider"), Run: func() { nav.Open("providers", name) }},
	))
	return kit.Part(th, kit.OneLine(cmp.Or(usage.GetTitle(), provider.GetDisplayName(), name)), rows...)
})

// usageWhen says how long ago a reading was taken, and nothing when set is false.
func usageWhen(w *lang.Language, at time.Time, set bool) string {
	if !set {
		return ""
	}
	return kit.Since(w, at)
}

// usageWindowProps configure the line for one limit window in an account.
type usageWindowProps struct {
	// window is the window
	window *providerv1.UsageWindow
	// bar draws how much of it is used as a bar
	bar bool
}

// usageWindowLine draws one limit window in an account: its name, how much of it is used, and when it resets.
var usageWindowLine = m.Component(func(c *m.Ctx, p usageWindowProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	window := p.window
	reported := window.ProtoReflect().Has(window.ProtoReflect().Descriptor().Fields().ByName("used"))
	var words []string
	if reported {
		words = append(words, w.T("%d%% used", int(window.GetUsed()+0.5)))
	}
	if resets := window.GetResets(); resets != nil {
		if left := time.Until(kit.At(resets)); left > 0 {
			words = append(words, w.T("resets in %s", kit.Took(left)))
		} else {
			words = append(words, w.As("state", "reset"))
		}
	}
	if window.GetModel() {
		words = append(words, w.T("for some models"))
	}
	label := m.Text(kit.OneLine(window.GetLabel()), kit.Line().FGColor(th.FG).W(20).Fixed())
	cells := []m.Node{label}
	if p.bar && reported {
		cells = append(cells, kit.Meter(th, window.GetUsed()/100, 20))
	}
	cells = append(cells, m.Text(strings.Join(words, ", "), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)))
	rows := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, cells...)}
	if detail := kit.Quiet(th, window.GetDetail()); detail != nil {
		rows = append(rows, detail)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
})

// usageResetProps configure the form that spends a banked reset.
type usageResetProps struct {
	// done hears that the reset was spent, and close closes the form
	done, close func()
}

// usageReset asks whether to spend one of the usage resets the session's plan banks, and spends it with /usage reset, the only way the
// server offers it.
var usageReset = m.Component(func(c *m.Ctx, p usageResetProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	return kit.Form(kit.FormProps{
		Title: w.T("Use a banked reset?"), Action: w.T("Reset"), Close: p.close,
		About: w.T("Some plans bank usage limit resets. This spends one on the account the session runs on, " +
			"and refuses when the limits are not spent unless you say otherwise."),
		Fields: []kit.Field{{Key: "force", Label: w.T("Reset even when the limits are not spent"), Kind: kit.FieldToggle, Value: "false"}},
		Submit: func(ctx context.Context, values map[string]string) error {
			line := "/usage reset"
			if values["force"] == "true" {
				line += " --force"
			}
			answer, err := app.Run(ctx, line)
			if err != nil {
				return err
			}
			if answer.GetOutcome() != "ran" {
				return errors.New(answer.GetOutput())
			}
			p.done()
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Banked reset"), Prose: answer.GetOutput(), Close: close})
			})
			return nil
		},
	})
})

// modelsView lists every provider's models, each with its context size, prices, abilities and reasoning efforts.
func modelsView() View {
	return View{
		Target: "models", Title: "All models", About: "Every provider's models, with context size, prices, abilities and reasoning efforts",
		Group: GroupModels, Words: "model catalog compare price context reasoning effort provider list",
		Render: func(open Open) m.Node { return modelsPage(open) },
	}
}

// modelsOffer is one model one provider offers.
type modelsOffer struct {
	// provider is the provider
	provider *providerv1.Provider
	// id is the model's ID, and model the provider's details, nil when the provider leaves the details out
	id    string
	model *providerv1.Model
}

// modelsListing gathers the models every provider in the profile lists.
type modelsListing struct {
	// offers are the models, by provider in the order the profile lists its providers
	offers []modelsOffer
	// unlisted says, by provider, why its live list could not be read, and failed why its list could not be read at all
	unlisted, failed map[string]string
	// primaryProvider and primaryModel are what new sessions start on
	primaryProvider, primaryModel string
	// providers is how many providers are turned on
	providers int
}

// modelsRead reads the model list from every provider that is turned on: the lists the server keeps, or fresh lists from each provider
// when fresh is set.
func modelsRead(ctx context.Context, conn core.Conn, fresh bool) (modelsListing, error) {
	service := providerv1connect.NewProviderServiceClient(conn)
	listed, err := service.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return modelsListing{}, err
	}
	providers := slices.DeleteFunc(slices.Clone(listed.GetProviders()), func(provider *providerv1.Provider) bool { return provider.GetDisabled() })
	answers := make([]*providerv1.ModelsResponse, len(providers))
	problems := make([]string, len(providers))
	var wait sync.WaitGroup
	for n, provider := range providers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			answer, err := service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName(), Cached: !fresh, Refresh: fresh})
			if err == nil && !fresh && (answer.GetFallback() || len(answer.GetModels()) == 0) {
				answer, err = service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName()})
			}
			if err != nil {
				problems[n] = core.Said(err)
				return
			}
			answers[n] = answer
		}()
	}
	wait.Wait()
	listing := modelsListing{unlisted: map[string]string{}, failed: map[string]string{}, primaryProvider: listed.GetPrimaryProvider(),
		primaryModel: listed.GetPrimaryModel(), providers: len(providers)}
	for n, provider := range providers {
		if problems[n] != "" {
			listing.failed[provider.GetName()] = problems[n]
			continue
		}
		if why := answers[n].GetUnlisted(); why != "" {
			listing.unlisted[provider.GetName()] = why
		}
		details := map[string]*providerv1.Model{}
		for _, detail := range answers[n].GetDetails() {
			details[detail.GetId()] = detail
		}
		for _, id := range answers[n].GetModels() {
			listing.offers = append(listing.offers, modelsOffer{provider: provider, id: id, model: details[id]})
		}
	}
	return listing, nil
}

// modelsKey tells one provider's model from every other.
func modelsKey(provider, model string) string {
	return provider + "\x00" + model
}

// modelsPage lists every provider's models in one searchable list, under each provider's heading, and moves the session to the model
// the user picks, with an effort, for the next reply only, or for new sessions.
var modelsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStore(c, app.Shown)
	ready := m.UseStore(c, app.Ready)
	fresh, setFresh := m.UseUpdater(c, 0)
	listing := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (modelsListing, error) {
		return modelsRead(ctx, conn, fresh > 0)
	}, nil, fresh)
	chosen, setChosen := m.UseState(c, "")
	asked := m.UseDebounce(c, chosen, 300*time.Millisecond)
	guard := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.GuardResponse, error) {
		provider, model, ok := strings.Cut(asked, "\x00")
		if !ok {
			return nil, nil
		}
		return providerv1connect.NewProviderServiceClient(conn).Guard(ctx, &providerv1.GuardRequest{Provider: provider, Model: model})
	}, nil, asked)

	currentProvider, currentModel := ready.GetProvider(), ready.GetModel()
	if shown.T != nil && shown.T.State().GetModel() != "" {
		currentProvider, currentModel = shown.T.State().GetProvider(), shown.T.State().GetModel()
	}
	held := listing.Value
	choose := modelsKey(currentProvider, currentModel)
	if argument := strings.TrimSpace(open.Argument); argument != "" {
		for _, offer := range held.offers {
			if offer.id == argument || offer.provider.GetName()+"/"+offer.id == argument {
				choose = modelsKey(offer.provider.GetName(), offer.id)
				break
			}
		}
	}
	var notes []string
	for _, name := range slices.Sorted(maps.Keys(held.failed)) {
		notes = append(notes, w.T("%s: %s", name, held.failed[name]))
	}
	count, failed := w.N(len(held.offers), "%d model", "%d models", len(held.offers)), w.N(len(notes), "%d provider", "%d providers", len(notes))
	note := ""
	switch {
	case len(held.offers) > 0 && len(notes) > 0:
		note = w.T("%s, %s could not be read", count, failed)
	case len(held.offers) > 0:
		note = count
	case len(notes) > 0:
		note = w.T("%s could not be read", failed)
	}
	// An empty list says why: no provider is turned on, or the providers answered with nothing, and then what each one said.
	empty := kit.EmptyProps{Title: w.T("No providers"), About: w.T("Each provider in the profile lists its models here. Connect a provider first."),
		Action: &kit.Action{Title: w.T("Open Providers"), Run: func() { nav.Open("providers", "") }}}
	if held.providers > 0 {
		reasons := slices.Clone(notes)
		for _, name := range slices.Sorted(maps.Keys(held.unlisted)) {
			reasons = append(reasons, held.unlisted[name])
		}
		empty = kit.EmptyProps{Title: w.T("No provider lists any models"),
			About:  cmp.Or(strings.Join(reasons, " "), w.T("The providers in the profile answered with no models. Refresh, or check them in Providers.")),
			Action: &kit.Action{Title: w.T("Refresh"), Run: func() { setFresh(func(n int) int { return n + 1 }) }}}
	}
	set := func(provider, model, reach, effort string) {
		run.Do(w.T("Models"), func(ctx context.Context, conn core.Conn) error {
			if reach == "" && effort == "" {
				said, err := app.SetModel(ctx, provider, model, "")
				usageSaid(app, said)
				return err
			}
			answer, err := agentv1connect.NewAgentServiceClient(conn).SetModel(ctx, &agentv1.SetModelRequest{SessionId: app.Shown.Get().ID,
				Provider: provider, Model: model, Reach: reach, Effort: effort})
			usageSaid(app, answer.GetSaid())
			return err
		})
	}
	page := kit.PageProps{Title: w.T("All models"), Note: note, Close: open.Close, Busy: run.Busy || listing.Loading && listing.Ready,
		Actions: []kit.Action{
			{Key: "R", Title: w.T("refresh"), Run: func() { setFresh(func(n int) int { return n + 1 }) }},
			{Key: "f", Title: w.T("failures"), Off: off(len(notes) == 0, w.T("Every provider's list was read.")), Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Lists that could not be read"), Text: strings.Join(notes, "\n"), Close: close})
				})
			}},
		}}
	if !listing.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listing.Problem == "", Problem: listing.Problem}))
	}

	return kit.Browse(kit.BrowseProps[modelsOffer]{
		Page:   page,
		ID:     "models",
		Items:  held.offers,
		Wide:   true,
		Choose: choose,
		Chosen: func(offer modelsOffer) { setChosen(modelsKey(offer.provider.GetName(), offer.id)) },
		Empty:  empty,
		Row: func(offer modelsOffer) kit.Row {
			model := offer.model
			var parts []string
			if size := model.GetContext(); size > 0 {
				parts = append(parts, w.T("%s context", kit.Short(size)))
			}
			if price := modelsPrice(w, model); price != "" {
				parts = append(parts, price)
			}
			row := kit.Row{Key: modelsKey(offer.provider.GetName(), offer.id), Title: kit.OneLine(cmp.Or(model.GetTitle(), offer.id)),
				Note: strings.Join(parts, "  "), Group: kit.OneLine(cmp.Or(offer.provider.GetDisplayName(), offer.provider.GetName())), Plain: true,
				Dim:  !offer.provider.GetReady() || offer.provider.GetHidden(),
				Find: strings.Join([]string{offer.id, model.GetCanonical(), model.GetAbilities(), model.GetDescription(), offer.provider.GetName()}, " ")}
			switch {
			case offer.provider.GetName() == currentProvider && offer.id == currentModel:
				row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("in use")
			case model.GetDeprecated():
				row.Badge = w.T("retiring")
			case model.GetLimitedUntil() != nil && time.Until(kit.At(model.GetLimitedUntil())) > 0:
				row.Badge = w.T("limited")
			case model.GetNote() != "":
				row.Badge = kit.OneLine(model.GetNote())
			}
			return row
		},
		Detail: func(offer modelsOffer) m.Node {
			key := modelsKey(offer.provider.GetName(), offer.id)
			nodes := []m.Node{
				kit.Heading(th, kit.OneLine(cmp.Or(offer.model.GetTitle(), offer.id)), offer.model.GetDescription()),
				kit.Facts(modelsFacts(w, offer, held, currentProvider, currentModel)),
			}
			if guard.Ready && asked == key && len(guard.Value.GetWarnings()) > 0 {
				var warned []kit.Fact
				for _, warning := range guard.Value.GetWarnings() {
					warned = append(warned, kit.Fact{Name: kit.OneLine(cmp.Or(warning.GetTitle(), warning.GetKind())), Value: warning.GetText(),
						Tone: core.ToneWarn})
				}
				about := w.T("icebath asks before a session switches to this model.")
				if guard.Value.GetNever() {
					about = w.T("Your settings keep sessions from using this model.")
				}
				nodes = append(nodes, kit.Part(th, w.T("Safeguards"), kit.Quiet(th, about), kit.Facts(warned)))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(offer modelsOffer) []kit.Action {
			provider, id := offer.provider.GetName(), offer.id
			key := modelsKey(provider, id)
			unready := off(!offer.provider.GetReady(), cmp.Or(offer.provider.GetWhy(), w.T("This provider is not ready yet.")))
			efforts := offer.model.GetEfforts()
			lasting := guard.Ready && asked == key && guard.Value.GetLasting() && len(guard.Value.GetWarnings()) > 0 && !guard.Value.GetNever()
			return []kit.Action{
				{Key: "enter", Title: w.T("use in this session"), Main: true, Off: unready, Run: func() { set(provider, id, "", "") }},
				{Key: "e", Title: w.T("with an effort"), Off: cmp.Or(unready, off(len(efforts) == 0, w.T("This model does not offer a choice of reasoning effort."))),
					Run: func() {
						nav.Ask(func(close func()) m.Node {
							options := make([]kit.Option, 0, len(efforts))
							for _, effort := range efforts {
								options = append(options, kit.Option{Value: effort, Title: effort})
							}
							return kit.Pick(kit.PickProps{Title: w.T("Reasoning effort for %s", kit.OneLine(cmp.Or(offer.model.GetTitle(), id))),
								Options: options, Close: close,
								Submit: func(_ context.Context, effort string) error {
									set(provider, id, "session", effort)
									return nil
								}})
						})
					}},
				{Title: w.T("next reply only"), Off: unready, Run: func() { set(provider, id, "once", "") }},
				{Title: w.T("default for new sessions"), Off: cmp.Or(unready, off(provider == held.primaryProvider && id == held.primaryModel,
					w.T("New sessions start on this model already."))), Run: func() { set(provider, id, "global", "") }},
				{Key: "a", Title: w.T("stop asking"), Off: off(!lasting, w.T("No safeguard asks about this model.")), Run: func() {
					run.Do(w.T("Models"), func(ctx context.Context, conn core.Conn) error {
						answer, err := providerv1connect.NewProviderServiceClient(conn).Allow(ctx, &providerv1.AllowRequest{Provider: provider, Model: id})
						usageSaid(app, answer.GetSaid())
						return err
					}, guard.Reload)
				}},
				{Key: "c", Title: w.T("copy ID"), Run: func() {
					clip.Copy(id)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied %s.", id)})
				}},
				{Key: "p", Title: w.T("provider"), Run: func() { nav.Open("providers", provider) }},
			}
		},
	})
})

// modelsPrice says what a model costs for a million tokens in and out, and nothing when the provider does not say.
func modelsPrice(w *lang.Language, model *providerv1.Model) string {
	in, out := model.GetInputPrice(), model.GetOutputPrice()
	switch {
	case in == "" && out == "":
		return ""
	case in == "0" && out == "0":
		return w.T("free")
	}
	return w.T("$%s in, $%s out", cmp.Or(in, "?"), cmp.Or(out, "?"))
}

// modelsFacts lists the provider's details on one model: its limits, prices, abilities and reasoning.
func modelsFacts(w *lang.Language, offer modelsOffer, held modelsListing, currentProvider, currentModel string) []kit.Fact {
	model := offer.model
	perMillion := func(price string) string {
		if price == "" {
			return ""
		}
		return w.T("$%s a million tokens", price)
	}
	tokens := func(n int64) string {
		if n <= 0 {
			return ""
		}
		return w.T("%s tokens", w.Number(n))
	}
	reasoning := ""
	switch {
	case len(model.GetEfforts()) > 0 && model.GetMandatoryReasoning():
		reasoning = w.T("Always reasons, at %s", w.Either(model.GetEfforts()...))
	case len(model.GetEfforts()) > 0:
		reasoning = w.T("Reasons at %s", w.Either(model.GetEfforts()...))
	case model.GetMandatoryReasoning():
		reasoning = w.T("Always reasons")
	case model != nil && model.ProtoReflect().Has(model.ProtoReflect().Descriptor().Fields().ByName("reasoning")) && !model.GetReasoning():
		reasoning = w.T("Does not reason")
	}
	limited := ""
	if until := kit.At(model.GetLimitedUntil()); !until.IsZero() && time.Until(until) > 0 {
		limited = w.T("Every account is limited for %s.", kit.Took(time.Until(until)))
	}
	provider := kit.OneLine(cmp.Or(offer.provider.GetDisplayName(), offer.provider.GetName()))
	return []kit.Fact{
		{Name: w.T("In use"), Value: voiceIf(offer.provider.GetName() == currentProvider && offer.id == currentModel, w.T("This session runs on it.")),
			Tone: core.ToneGood},
		{Name: w.T("Retiring"), Value: voiceIf(model.GetDeprecated(), w.T("The provider retires this model.")), Tone: core.ToneWarn},
		{Name: w.T("Limited"), Value: limited, Tone: core.ToneWarn},
		{Name: w.T("Trains"), Value: voiceIf(model.GetTrains(), w.T("The vendor may train on what you send this model.")), Tone: core.ToneWarn},
		{Name: w.T("ID"), Value: offer.id, Code: true},
		{Name: w.T("Provider"), Value: provider},
		{Name: w.T("Provider state"), Value: voiceIf(!offer.provider.GetReady(), cmp.Or(offer.provider.GetWhy(), offer.provider.GetState())),
			Tone: core.ToneWarn},
		{Name: w.T("Same model as"), Value: model.GetCanonical(), Code: true},
		{Name: w.T("Context window"), Value: tokens(model.GetContext())},
		{Name: w.T("Longest answer"), Value: tokens(model.GetMaxOutput())},
		{Name: w.T("Input"), Value: perMillion(model.GetInputPrice())},
		{Name: w.T("Output"), Value: perMillion(model.GetOutputPrice())},
		{Name: w.T("Cached input"), Value: perMillion(model.GetCacheReadPrice())},
		{Name: w.T("Can"), Value: model.GetAbilities()},
		{Name: w.T("Reasoning"), Value: reasoning},
		{Name: w.T("Faster speeds"), Value: w.List(model.GetSpeeds()...)},
		{Name: w.As("remark", "Note"), Value: model.GetNote()},
		{Name: w.T("Provider's default"), Value: voiceIf(offer.provider.GetDefaultModel() == offer.id, w.T("yes"))},
		{Name: w.T("New sessions"), Value: voiceIf(offer.provider.GetName() == held.primaryProvider && offer.id == held.primaryModel,
			w.T("New sessions start on it."))},
		{Name: w.T("List"), Value: held.unlisted[offer.provider.GetName()], Tone: core.ToneWarn},
	}
}

// usageSaid tells the user what a change of model said it did.
func usageSaid(app *core.App, said string) {
	if strings.TrimSpace(said) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Model"), Text: said, Key: "model"})
	}
}
