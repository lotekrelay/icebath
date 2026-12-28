package secrets

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// onePassword is the 1Password store's name. The server has a picker for its accounts.
const onePassword = "onepassword"

// mapped is the shape for stores that fill each variable from its own reference.
const mapped = "mapped"

// storesPlace is the user's place in the secret stores view.
type storesPlace struct {
	Profile string
	Page    string // storesList, or one of the pages about a store
	Ref     string // The store's name or label, and any text after it
	Search  string // Search text that filters the list
}

// Pages in the view.
const (
	storesList   = ""
	storeDetail  = "store"
	storeSetup   = "setup"
	storePreview = "preview"
)

// parseStores reads the argument for /secrets: a verb and its arguments, a store's name, or search text.
func parseStores(arg string) storesPlace {
	profile, rest := profiled(arg)
	at := storesPlace{Profile: profile}
	verb, after, _ := strings.Cut(rest, " ")
	after = strings.TrimSpace(after)
	page := storesList
	switch strings.ToLower(verb) {
	case "", "list", "reload", "order":
		return at
	case "status", "on", "off", "set", "rename", "remove", "forget", "check", "token":
		page = storeDetail
	case "sync", "preview":
		page = storePreview
	case "setup":
		page = storeSetup
	default:
		at.Search = rest
		return at
	}
	if after != "" {
		at.Page, at.Ref = page, after
	}
	return at
}

// namedStore returns the store with its name or label at the start of text, ignoring case, or nil.
func namedStore(sources []*secretsv1.Source, text string) *secretsv1.Source {
	words := split(text)
	for n := len(words); n > 0; n-- {
		ref := strings.Join(words[:n], " ")
		for _, s := range sources {
			if strings.EqualFold(s.GetName(), ref) || strings.EqualFold(s.GetLabel(), ref) {
				return s
			}
		}
	}
	return nil
}

// useSources fetches the stores with their state. The returned function makes the server reload every store and fetches them again.
func useSources(c *state.Ctx, d desk) (kit.Query[*secretsv1.SourcesResponse], func()) {
	again := state.UseMemo(c, func() *atomic.Bool { return &atomic.Bool{} }, state.OnMount)
	listed := kit.UseQuery(c, func(ctx context.Context) (*secretsv1.SourcesResponse, error) {
		if again.Swap(false) {
			return d.stores().Reload(ctx, &secretsv1.ReloadRequest{Profile: d.profile})
		}
		return d.stores().Sources(ctx, &secretsv1.SourcesRequest{Profile: d.profile})
	}, d.profile)
	return listed, func() {
		again.Store(true)
		listed.Reload()
	}
}

// storesRoot is the secret stores view. It shows the list, or the store page requested in its argument.
var storesRoot = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parseStores(arg))
	d := desk{env: env, profile: at.Profile, changed: func() {}}
	// The names load right away. A store's state can take longer because the store's program has to report it.
	names := kit.UseQuery(c, func(ctx context.Context) (*secretsv1.SourcesResponse, error) {
		return d.stores().Sources(ctx, &secretsv1.SourcesRequest{Profile: d.profile, Bare: true})
	}, d.profile)

	home := func() { goTo(storesPlace{Profile: at.Profile}) }
	return kit.Body(kit.BodyProps{},
		d.about(),
		kit.Load(names, func(r *secretsv1.SourcesResponse) element.Node {
			store := namedStore(r.GetSources(), kit.Or(at.Ref, at.Search))
			page := at.Page
			if page == storesList && store != nil {
				page = storeDetail
			}
			switch {
			case page == storesList:
				return storesPage(storesProps{desk: d, names: r, search: at.Search}).Key("list")
			case store == nil:
				return kit.Empty(kit.T("There is no secret store called \"%s\".", at.Ref),
					kit.Action{Label: kit.T("Show all stores"), Do: home})
			case page == storeSetup:
				return setupPage(setupProps{desk: d, store: store, leave: home}).Key("setup")
			case page == storePreview:
				return previewPage(previewProps{desk: d, store: store, leave: home}).Key("preview")
			}
			return storePage(storeProps{desk: d, store: store, leave: home}).Key("store")
		}),
	)
})

// storesProps are the props of storesPage.
type storesProps struct {
	desk
	names  *secretsv1.SourcesResponse // The stores without their state
	search string
}

// storesPage lists the stores in the order icebath asks them.
var storesPage = component.New(func(c *state.Ctx, props storesProps) element.Node {
	listed, loadAgain := useSources(c, props.desk)
	search, setSearch := state.UseState(c, props.search)
	d := props.desk
	d.changed = listed.Reload
	all := props.names.GetSources()
	if listed.Loaded {
		all = listed.Value.GetSources()
	}
	shown := all
	if search != "" {
		shown = slices.DeleteFunc(slices.Clone(all), func(s *secretsv1.Source) bool {
			return !matches(search, s.GetName(), s.GetLabel(), s.GetNeeds(), s.GetTokenEnv())
		})
	}
	selected := useRow(c, shown, (*secretsv1.Source).GetName)

	var failed, waiting, narrowed element.Node
	if listed.Err != nil {
		failed = kit.Banner(style.Danger, kit.Said(listed.Err))
	}
	if listed.Pending {
		waiting = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Checking the stores")}})
	}
	if search != "" {
		narrowed = kit.Quiet(kit.T("Showing only stores that match \"%s\".", search))
	}
	return column(
		kit.Quiet(kit.T("Secret stores load API keys and other variables into this profile when icebath starts. If several stores have a value for the same variable, the first store wins.")),
		toolbar([]kit.Action{
			{Label: kit.T("Reload all stores"), Key: "r", Disabled: listed.Pending, Do: loadAgain},
			{Label: kit.T("Show all stores"), Key: "x", Hidden: search == "", Do: func() { setSearch("") }},
		}),
		failed, narrowed,
		banners(style.Warning, listed.Value.GetConflicts()...),
		component.Responsive(component.Props{Key: "stores", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*secretsv1.Source]{
				{Title: kit.T("Order"), Width: 6, Quiet: true, Text: func(s *secretsv1.Source) string { return strconv.Itoa(slices.Index(all, s) + 1) }},
				{Title: kit.T("Store"), Width: style.Fr(3), Text: (*secretsv1.Source).GetLabel},
				{Title: kit.T("State"), Width: style.Fr(3), Text: func(s *secretsv1.Source) string { return stateWords(s, listed.Loaded) },
					Tone: stateTone},
				{Title: kit.T("Token"), Width: 9, Text: tokenWords},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*secretsv1.Source]{Title: kit.T("Loads"), Width: style.Fr(3), Quiet: true, Text: shapeWords})
			}
			return lead(kit.Table(kit.TableProps[*secretsv1.Source]{
				Label: kit.T("Secret stores"), Items: shown, Key: (*secretsv1.Source).GetName, Selected: selected, NoSort: true,
				Empty: kit.T("There is no such secret store."), Columns: columns,
				OnOpen: func(s *secretsv1.Source) {
					d.push(s.GetLabel(), storePage(storeProps{desk: d, store: s, leave: func() { d.env.Back() }}))
				},
				Actions: func(s *secretsv1.Source) []kit.Action {
					if !listed.Loaded {
						return nil
					}
					return []kit.Action{d.setUp(s), d.turn(s), d.preview(s), d.move(all, s, -1), d.move(all, s, 1)}
				},
			}))
		}),
		waiting,
	)
})

// stateWords says in a few words whether a store is on and what it fills or needs. It returns a dash until the state is known.
func stateWords(s *secretsv1.Source, known bool) string {
	switch {
	case !known:
		return "-"
	case !s.GetEnabled():
		return kit.T("Off")
	case s.GetNeeds() != "":
		return s.GetNeeds()
	}
	return kit.N(s.GetFills(), "Fills %d variable", "Fills %d variables", s.GetFills())
}

// stateTone returns the tone for a store's state.
func stateTone(s *secretsv1.Source) style.Tone {
	switch {
	case !s.GetEnabled():
		return style.Neutral
	case s.GetError() != "":
		return style.Danger
	case s.GetNeeds() != "":
		return style.Warning
	}
	return style.Success
}

// tokenWords says whether a store's token is set.
func tokenWords(s *secretsv1.Source) string {
	switch {
	case s.GetTokenEnv() == "":
		return "-"
	case s.GetTokenSet():
		return kit.T("Set")
	}
	return kit.T("Not set")
}

// shapeWords says which secrets a store loads.
func shapeWords(s *secretsv1.Source) string {
	if s.GetShape() == mapped {
		return kit.T("The variables you map")
	}
	return kit.T("Every secret in the store")
}
