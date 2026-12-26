package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	webv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/web/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The two ways the agent picks its web services on its own, and the plan that follows the key, as WebService.Choose values.
const (
	// webAuto picks the best service that is set up, or for a plan, the free plan without a key and the paid plan with one
	webAuto = "auto"
	// webFree uses the free services that work without a key, or for a plan, the free plan
	webFree = "free"
)

// webSection is the settings section of web search.
const webSection = "web"

// webView lists the services the agent searches the web and reads websites with, and chooses and sets them up.
func webView() View {
	return View{
		Target: "web", Title: "Web search", About: "The services the agent searches the web and reads websites with", Group: GroupWorkspace,
		Words:  "search extract read pages backend api key internet",
		Render: func(open Open) m.Node { return webPage(open) },
	}
}

// webPage lists every web service with how it does and what it serves the agent, chooses which serves searches and which reads
// websites, picks a plan, and saves the key or address a plan needs.
var webPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	profile, rest := desktopSplit(open.Argument)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*webv1.ListResponse, error) {
		return webv1connect.NewWebServiceClient(conn).List(ctx, &webv1.ListRequest{Profile: profile})
	}, nil, profile)
	all := listed.Value

	told := func(said string) {
		if said != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Web search"), Text: said, Key: "web"})
		}
	}
	choose := func(ctx context.Context, request *webv1.ChooseRequest) error {
		request.Profile = profile
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*webv1.ChooseResponse, error) {
			return webv1connect.NewWebServiceClient(conn).Choose(ctx, request)
		})
		if err != nil {
			return err
		}
		listed.Reload()
		told(answer.GetNote())
		return nil
	}
	// fill asks for what plan needs before it works: a key, an address, or a sign-in in the providers view.
	fill := func(backend *webv1.Backend, plan *webv1.Plan) {
		switch plan.GetNeeds() {
		case webv1.Needs_NEEDS_SIGN_IN:
			nav.Open("providers", plan.GetSignIn())
			return
		case webv1.Needs_NEEDS_API_KEY, webv1.Needs_NEEDS_ADDRESS:
		default:
			return
		}
		named := cmp.Or(backend.GetTitle(), backend.GetName())
		secret := plan.GetNeeds() == webv1.Needs_NEEDS_API_KEY
		title := w.T("Address for %s", named)
		if secret {
			title = w.T("API key for %s", named)
		}
		about := strings.TrimSpace(plan.GetDescription())
		if link := plan.GetLink(); link != "" {
			more := w.T("Read more at %s.", link)
			if secret {
				more = w.T("Get a key at %s.", link)
			}
			about = strings.TrimSpace(about + "\n" + more)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: title, About: about, Hint: plan.GetPrompt(), Secret: secret, Action: w.T("Save"), Close: close,
				Submit: func(ctx context.Context, value string) error {
					value = strings.TrimSpace(value)
					if value == "" && secret {
						return lang.Errorf("Type or paste the API key first.")
					}
					if value == "" {
						return lang.Errorf("Type your server's address first.")
					}
					encoded, err := icebath.EncodeValue(value)
					if err != nil {
						return err
					}
					saved, err := core.Call(app, func(_ context.Context, conn core.Conn) (*configv1.SetResponse, error) {
						return configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: plan.GetKey(), Value: encoded,
							Profile: profile})
					})
					if err != nil {
						return err
					}
					listed.Reload()
					told(saved.GetNote())
					return nil
				}})
		})
	}
	// needy returns the plans of backend that need something from the user: a key or an address they type, or a sign-in.
	needy := func(backend *webv1.Backend) []*webv1.Plan {
		var plans []*webv1.Plan
		for _, plan := range backend.GetPlans() {
			switch plan.GetNeeds() {
			case webv1.Needs_NEEDS_API_KEY, webv1.Needs_NEEDS_ADDRESS:
				if plan.GetKey() != "" {
					plans = append(plans, plan)
				}
			case webv1.Needs_NEEDS_SIGN_IN:
				if plan.GetSignIn() != "" {
					plans = append(plans, plan)
				}
			}
		}
		return plans
	}
	// setUp offers the plans of backend that need something, and asks for what the chosen plan needs.
	setUp := func(backend *webv1.Backend) {
		plans := needy(backend)
		switch len(plans) {
		case 0:
			return
		case 1:
			fill(backend, plans[0])
			return
		}
		options := make([]kit.Option, 0, len(plans))
		for n, plan := range plans {
			options = append(options, kit.Option{Value: strconv.Itoa(n), Title: cmp.Or(plan.GetTitle(), plan.GetPrompt()),
				About: kit.OneLine(plan.GetDescription()), Badge: plan.GetBadge()})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Set up %s", cmp.Or(backend.GetTitle(), backend.GetName())), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					if n, err := strconv.Atoi(value); err == nil && n >= 0 && n < len(plans) {
						fill(backend, plans[n])
					}
					return nil
				}})
		})
	}
	// scope returns the use a backend serves when it is chosen for everything it can do.
	scope := func(backend *webv1.Backend) webv1.Use {
		switch {
		case backend.GetSearch() && !backend.GetExtract():
			return webv1.Use_USE_SEARCH
		case backend.GetExtract() && !backend.GetSearch():
			return webv1.Use_USE_PAGES
		}
		return webv1.Use_USE_BOTH
	}
	// serves reports whether backend serves the agent everything it can do.
	serves := func(backend *webv1.Backend) bool {
		return (!backend.GetSearch() || backend.GetSearching()) && (!backend.GetExtract() || backend.GetReading())
	}
	useFor := func(backend *webv1.Backend) {
		options := []kit.Option{
			{Value: "both", Title: w.T("Searches and reading websites"), Off: !backend.GetSearch() || !backend.GetExtract()},
			{Value: "search", Title: w.T("Searches only"), Off: !backend.GetSearch()},
			{Value: "pages", Title: w.T("Reading websites only"), Off: !backend.GetExtract()},
		}
		current := ""
		switch {
		case backend.GetSearching() && backend.GetReading():
			current = "both"
		case backend.GetSearching():
			current = "search"
		case backend.GetReading():
			current = "pages"
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("What should %s do for the agent?", cmp.Or(backend.GetTitle(), backend.GetName())),
				Options: options, Current: current, Close: close,
				Submit: func(ctx context.Context, value string) error {
					use := webv1.Use_USE_BOTH
					switch value {
					case "search":
						use = webv1.Use_USE_SEARCH
					case "pages":
						use = webv1.Use_USE_PAGES
					}
					return choose(ctx, &webv1.ChooseRequest{Backend: backend.GetName(), Use: use})
				}})
		})
	}
	plan := func(backend *webv1.Backend) {
		options := []kit.Option{{Value: webAuto, Title: w.T("Automatic"), About: w.T("The free plan without an API key, and the paid plan with one")}}
		plans := map[string]*webv1.Plan{}
		for _, each := range backend.GetPlans() {
			if each.GetTier() == "" {
				continue
			}
			plans[each.GetTier()] = each
			options = append(options, kit.Option{Value: each.GetTier(), Title: cmp.Or(each.GetTitle(), each.GetTier()),
				About: kit.OneLine(each.GetDescription()), Badge: each.GetBadge(), Off: each.GetTier() == webFree && !all.GetFree()})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Plan for %s", cmp.Or(backend.GetTitle(), backend.GetName())), Options: options,
				Current: cmp.Or(backend.GetTier(), webAuto), Close: close,
				Submit: func(ctx context.Context, value string) error {
					if err := choose(ctx, &webv1.ChooseRequest{Backend: backend.GetName(), Plan: value}); err != nil {
						return err
					}
					if picked := plans[value]; picked != nil && !backend.GetReady() {
						fill(backend, picked)
					}
					return nil
				}})
		})
	}
	automatic := func() {
		options := []kit.Option{
			{Value: webAuto, Title: w.T("Automatic"), About: w.T("The best service that is set up, for searches and for reading websites")},
			{Value: webFree, Title: w.T("Free"), About: w.T("The free services that work without a key"), Off: !all.GetFree()},
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Let the agent pick its web services"), Options: options, Current: all.GetBackend(),
				Close: close,
				Submit: func(ctx context.Context, value string) error {
					return choose(ctx, &webv1.ChooseRequest{Backend: value, Use: webv1.Use_USE_BOTH})
				}})
		})
	}

	// The list keeps the server's order within three groups: what serves the agent now, what is ready, and what needs setting up.
	var serving, ready, waiting []*webv1.Backend
	for _, backend := range all.GetBackends() {
		switch {
		case backend.GetSearching() || backend.GetReading():
			serving = append(serving, backend)
		case backend.GetUsable():
			ready = append(ready, backend)
		default:
			waiting = append(waiting, backend)
		}
	}
	items := append(append(append([]*webv1.Backend(nil), serving...), ready...), waiting...)
	word, _, _ := strings.Cut(rest, " ")
	note := kit.OneLine(all.GetServing())
	if profile != "" {
		note = strings.TrimSpace(w.T("profile %s", profile) + "  " + note)
	}
	return kit.Browse(kit.BrowseProps[*webv1.Backend]{
		Page: kit.PageProps{
			Title: w.T("Web search"), Note: note, Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready),
			Actions: []kit.Action{
				{Key: "m", Title: w.T("let the agent pick"), Run: automatic},
				{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
			},
		},
		ID:     "web",
		Items:  items,
		Choose: strings.ToLower(strings.TrimSpace(word)),
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No web services"),
			About: w.T("This server has no web search service. Extensions and plugins add them.")},
		Row: func(backend *webv1.Backend) kit.Row {
			row := kit.Row{Key: backend.GetName(), Title: cmp.Or(backend.GetTitle(), backend.GetName()), Note: kit.OneLine(backend.GetState()),
				Tone: core.ToneGood, Dim: !backend.GetUsable(), Find: backend.GetName() + " " + backend.GetDescription()}
			switch {
			case backend.GetSearching() || backend.GetReading():
				row.Group = w.T("Serving the agent")
			case backend.GetUsable():
				row.Group = w.T("Ready")
			default:
				row.Group, row.Tone = w.T("Needs setting up"), core.ToneWarn
			}
			// The group says a service serves the agent, so a badge marks only a service that serves part of what it can do.
			switch {
			case backend.GetSearching() && backend.GetReading():
			case backend.GetSearching() && backend.GetExtract():
				row.Badge = w.T("searches only")
			case backend.GetReading() && backend.GetSearch():
				row.Badge = w.T("reads websites only")
			}
			return row
		},
		Detail: func(backend *webv1.Backend) m.Node {
			tone := core.ToneGood
			if !backend.GetUsable() {
				tone = core.ToneWarn
			}
			can := w.T("Searches and reading websites")
			switch {
			case backend.GetSearch() && !backend.GetExtract():
				can = w.T("Searches")
			case backend.GetExtract() && !backend.GetSearch():
				can = w.T("Reading websites")
			}
			now := w.T("Nothing yet")
			switch {
			case backend.GetSearching() && backend.GetReading():
				now = w.T("Searches and reading websites")
			case backend.GetSearching():
				now = w.T("Searches")
			case backend.GetReading():
				now = w.T("Reading websites")
			}
			tier := backend.GetTier()
			switch tier {
			case webFree:
				tier = w.T("Free")
			case webAuto, "":
				tier = w.T("Automatic")
			}
			facts := []kit.Fact{
				{Name: w.T("State"), Value: backend.GetState(), Tone: tone},
				{Name: w.T("Name"), Value: backend.GetName(), Code: true},
				{Name: w.T("Can do"), Value: can},
				{Name: w.T("Serves now"), Value: now},
				{Name: w.As("subscription", "Plan"), Value: tier},
			}
			if backend.GetRotating() {
				facts = append(facts, kit.Fact{Name: w.T("Rotation"), Value: w.T("Takes turns with the other free services")})
			}
			if backend.GetExplicit() {
				facts = append(facts, kit.Fact{Name: w.T("Chosen by name"), Value: w.T("Only serves the agent once you choose it")})
			}
			// The plans share one sheet, so their descriptions line up: each plan's name, then what it offers and what it needs.
			plans := make([]kit.Fact, 0, len(backend.GetPlans()))
			hasFree, link := false, ""
			for _, each := range backend.GetPlans() {
				hasFree = hasFree || each.GetTier() == webFree
				link = cmp.Or(link, each.GetLink())
				needs := ""
				switch each.GetNeeds() {
				case webv1.Needs_NEEDS_API_KEY:
					needs = w.T("Needs an API key.")
				case webv1.Needs_NEEDS_ADDRESS:
					needs = w.T("Needs your own server's address.")
				case webv1.Needs_NEEDS_SIGN_IN:
					needs = w.T("Needs a sign-in.")
				}
				about := strings.TrimSpace(each.GetDescription())
				// The server's description says what a plan offers and mostly what it needs, and an empty one gives way to the need.
				switch {
				case about == "" && needs != "":
					about = needs
				case about == "":
					about = w.Capital(each.GetBadge())
				}
				plans = append(plans, kit.Fact{Name: cmp.Or(each.GetTitle(), each.GetTier()), Value: about})
			}
			facts = append(facts, kit.Fact{Name: w.T("Get a key at"), Value: link, Code: true})
			var free m.Node
			if hasFree && !all.GetFree() {
				free = kit.Quiet(th, w.T("Free plans are turned off in this profile."))
			}
			// The service's sheet and its plans share one name column, so their values start in one place.
			wide := kit.FactsWidth(facts, plans)
			var sheet m.Node
			if len(plans) > 0 {
				sheet = kit.FactsWide(plans, wide)
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(backend.GetTitle(), backend.GetName()), backend.GetDescription()),
				kit.FactsWide(facts, wide),
				kit.Part(th, w.T("Plans"), sheet, free),
				kit.Part(th, w.T("Settings it reads"), kit.Items(th, core.ToneInfo, backend.GetSettings()...)),
			)
		},
		Actions: func(backend *webv1.Backend) []kit.Action {
			name := backend.GetName()
			waits := !backend.GetUsable() && len(needy(backend)) > 0
			tiers, link := 0, ""
			for _, each := range backend.GetPlans() {
				if each.GetTier() != "" {
					tiers++
				}
				link = cmp.Or(link, each.GetLink())
			}
			// A plan with a sign-in signs in with a, like in every view, and enter does it for a service that needs nothing but that sign-in.
			signIn := ""
			for _, each := range needy(backend) {
				if each.GetNeeds() == webv1.Needs_NEEDS_SIGN_IN && signIn == "" {
					signIn = each.GetSignIn()
				}
			}
			alone := signIn != "" && len(needy(backend)) == 1
			var acts []kit.Action
			switch {
			case waits && alone:
				acts = append(acts, kit.Action{Key: "enter", Also: []string{"a"}, Title: w.T("sign in"), Main: true, Run: func() { setUp(backend) }})
			case waits:
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("set up"), Main: true, Run: func() { setUp(backend) }})
			default:
				// A service that both searches and reads websites asks what to serve the agent, and any other serves all it can at once.
				both := backend.GetSearch() && backend.GetExtract()
				acts = append(acts,
					kit.Action{Key: "enter", Title: w.T("use"), Main: true,
						Off: off(!both && serves(backend), w.T("It serves the agent everything it can do already.")),
						Run: func() {
							if both {
								useFor(backend)
								return
							}
							run.Do(w.T("Web search"), func(ctx context.Context, _ core.Conn) error {
								return choose(ctx, &webv1.ChooseRequest{Backend: name, Use: scope(backend)})
							})
						}},
					kit.Action{Key: "e", Title: w.T("set up"), Run: func() { setUp(backend) },
						Off: off(len(needy(backend)) == 0, w.T("This service works without a key, an address or a sign-in."))})
				if alone {
					acts[1].Key, acts[1].Also, acts[1].Title = "a", []string{"e"}, w.T("sign in")
				}
			}
			if signIn != "" && !alone {
				acts = append(acts, kit.Action{Key: "a", Title: w.T("sign in"), Run: func() { nav.Open("providers", signIn) }})
			}
			return append(acts,
				kit.Action{Key: "p", Title: w.T("plan"), Run: func() { plan(backend) }, Off: off(tiers == 0, w.T("This service has one plan."))},
				kit.Action{Key: "o", Title: w.T("get a key"), Run: func() { nav.Link(link) },
					Off: off(link == "", w.T("This service does not say where to get a key."))},
				kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(cmp.Or(backend.GetSection(), webSection)) }},
			)
		},
	})
})
