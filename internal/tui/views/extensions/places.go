package extensions

import (
	"context"
	"slices"
	"strings"
	"time"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// problems shows what is wrong with the toolset configuration, or returns nil if it is fine.
func problems(all []string) element.Node {
	return banner(style.Warning, strings.Join(all[:min(len(all), 3)], "\n"))
}

// setsTab lists the toolsets, which make up the places.
var setsTab = component.New(func(c *state.Ctx, props toolsProps) element.Node {
	d, r := props.desk, props.listed
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Toolsets"),
		About: kit.T("A toolset is a named group of tools. Each place sets which toolsets its sessions have."),
		Actions: []kit.Action{
			{Label: kit.T("Your toolsets"), Key: "s", Do: func() { d.open(kit.SettingsView, "tools.toolsets") }},
			{Label: kit.T("Reload"), Key: "r", Do: props.reload},
		},
	}, problems(r.GetProblems()), kit.Table(kit.TableProps[*toolsv1.Set]{
		Label: kit.T("Toolsets"), Items: r.GetSets(), Key: (*toolsv1.Set).GetName, Filter: true, Empty: kit.T("There are no toolsets."),
		Columns: []kit.Column[*toolsv1.Set]{
			{Title: kit.T("Toolset"), Width: style.Fr(2), Text: (*toolsv1.Set).GetName},
			{Title: kit.T("Kind"), Width: 12, Text: setKind},
			{Title: kit.T("Tools"), Width: 8, Align: style.End, Text: func(s *toolsv1.Set) string { return kit.Number(len(s.GetTools())) }},
			{Title: kit.T("Off"), Width: 6, Align: style.End, Text: func(s *toolsv1.Set) string { return count(len(s.GetDisabled())) },
				Tone: func(*toolsv1.Set) style.Tone { return style.Warning }},
			{Title: kit.T("Tokens"), Width: 9, Align: style.End, Text: func(s *toolsv1.Set) string { return kit.Number(s.GetTokens()) }},
			{Title: kit.T("Contents"), Width: style.Fr(4), Quiet: true,
				Text: func(s *toolsv1.Set) string { return kit.Or(s.GetAbout(), s.GetTitle()) }},
		},
		OnOpen: func(s *toolsv1.Set) {
			d.env.Show(kit.Or(s.GetTitle(), s.GetName()), component.Col(component.Props{Gap: 1},
				problems(s.GetProblems()), component.Text(s.GetAbout()),
				kit.Facts(
					kit.Fact{Label: kit.T("Name"), Value: s.GetName()},
					kit.Fact{Label: kit.T("Kind"), Value: setKind(s)},
					kit.Fact{Label: kit.T("Includes"), Value: list(s.GetMembers())},
					kit.Fact{Label: kit.T("Tools"), Value: list(s.GetTools())},
					kit.Fact{Label: kit.T("Tools turned off"), Value: list(s.GetDisabled()), Tone: style.Warning},
					kit.Fact{Label: kit.T("Tokens per request"), Value: kit.Number(s.GetTokens())},
				)))
		},
		Actions: func(s *toolsv1.Set) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Turn its tools on"), Key: "n", Hidden: len(s.GetDisabled()) == 0,
					Run: turnTools(d, true, props.reload, s.GetName())},
				{Label: kit.T("Turn its tools off"), Key: "f", Hidden: len(s.GetDisabled()) >= len(s.GetTools()),
					Confirm: kit.T("Turn off every tool in %s? The agent cannot use them anywhere until you turn them on again.",
						s.GetName()),
					Run: turnTools(d, false, props.reload, s.GetName())},
			}
		},
	}))
})

// setKind returns a toolset's origin, and whether places include it automatically.
func setKind(s *toolsv1.Set) string {
	switch {
	case s.GetOwn():
		return kit.T("Custom")
	case s.GetOff():
		return kit.T("On request")
	case s.GetLoose():
		return kit.T("Added")
	}
	return kit.T("Built in")
}

// placesTab lists the places where sessions run, each with its own tools.
var placesTab = component.New(func(c *state.Ctx, props toolsProps) element.Node {
	d := props.desk
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Places"),
		About: kit.T("Sessions in a chat app or a scheduled job can have different tools than sessions here.")},
		kit.Table(kit.TableProps[*toolsv1.Place]{
			Label: kit.T("Places"), Items: props.listed.GetPlaces(), Key: (*toolsv1.Place).GetName,
			Filter: len(props.listed.GetPlaces()) > 8,
			Columns: []kit.Column[*toolsv1.Place]{
				{Title: kit.T("Place"), Width: style.Fr(2), Text: (*toolsv1.Place).GetTitle},
				{Title: kit.T("Starts from"), Width: style.Fr(2), Text: func(p *toolsv1.Place) string {
					return kit.Or(p.GetBase(),
						kit.T("All toolsets"))
				}},
				{Title: kit.T("Tools"), Width: 8, Align: style.End,
					Text: func(p *toolsv1.Place) string { return kit.Number(len(p.GetTools())) }},
				{Title: kit.T("Tokens"), Width: 9, Align: style.End,
					Text: func(p *toolsv1.Place) string { return kit.Number(p.GetTokens()) }},
				{Title: kit.T("Your changes"), Width: style.Fr(3), Quiet: true, Text: placeChanges},
			},
			OnOpen: func(p *toolsv1.Place) {
				d.env.Push(p.GetTitle(), placePage(placeProps{desk: d, name: p.GetName(), reload: props.reload}))
			},
			Actions: func(p *toolsv1.Place) []kit.Action { return placeActions(d, props.listed, p, props.reload) },
		}))
})

// placeChanges summarizes the user's changes to a place in one line.
func placeChanges(p *toolsv1.Place) string {
	var all []string
	if len(p.GetOn()) > 0 {
		all = append(all, kit.T("On: %s", list(p.GetOn())))
	}
	if len(p.GetOff()) > 0 {
		all = append(all, kit.T("Off: %s", list(p.GetOff())))
	}
	return strings.Join(all, "  ")
}

// placeActions returns the actions that change a place.
func placeActions(d desk, r *toolsv1.ListResponse, p *toolsv1.Place, reload func()) []kit.Action {
	arrange := func(ctx context.Context, request *toolsv1.ArrangeRequest) error {
		request.Profile, request.Place = d.profile, p.GetName()
		answer, err := d.tools().Arrange(ctx, request)
		if err == nil {
			d.env.Notify(style.Success, p.GetTitle(), answer.GetSaid())
			reload()
		}
		return err
	}
	// The toolsets come before the individual tools because most of a place comes from toolsets.
	sets := make([]kit.Choice, 0, len(r.GetSets()))
	for _, s := range r.GetSets() {
		sets = append(sets, kit.Choice{Value: s.GetName(), About: kit.Or(s.GetTitle(), s.GetAbout()), Group: kit.T("Toolsets")})
	}
	both := slices.Clone(sets)
	for _, t := range r.GetTools() {
		if slices.ContainsFunc(sets, func(s kit.Choice) bool { return s.Value == t.GetName() }) {
			// The server treats a name that is both a toolset and a tool as the toolset.
			continue
		}
		both = append(both, kit.Choice{Value: t.GetName(), About: t.GetTitle(), Group: kit.T("Tools")})
	}
	turn := func(on bool, title string) func() {
		return func() {
			d.env.Choose(kit.Choosing{Title: title, Options: both, Pick: func(ctx context.Context, name string) error {
				return arrange(ctx, &toolsv1.ArrangeRequest{Turn: []string{name}, On: on})
			}})
		}
	}
	return []kit.Action{
		{Label: kit.T("Turn on"), Key: "n", Do: turn(true, kit.T("Turn on in %s", p.GetTitle()))},
		{Label: kit.T("Turn off"), Key: "f", Do: turn(false, kit.T("Turn off in %s", p.GetTitle()))},
		{Label: kit.T("Start from"), Key: "e", Do: func() {
			options := append([]kit.Choice{{Value: "", Label: kit.T("The default"), About: p.GetBundle()}}, sets...)
			d.env.Choose(kit.Choosing{Title: kit.T("Starting toolset for %s", p.GetTitle()), Options: options,
				Pick: func(ctx context.Context, name string) error {
					return arrange(ctx, &toolsv1.ArrangeRequest{Base: &name})
				}})
		}},
		{Label: kit.T("Reset to default"), Key: "d", Tone: style.Danger,
			Hidden:  p.GetBase() == p.GetBundle() && len(p.GetOn())+len(p.GetOff()) == 0,
			Confirm: kit.T("Reset %s to its default tools? All your changes to it are lost.", p.GetTitle()),
			Run:     func(ctx context.Context) error { return arrange(ctx, &toolsv1.ArrangeRequest{Reset_: true}) }},
	}
}

type placeProps struct {
	desk
	name   string
	reload func() // Reloads the list in the view below
}

// placePage shows a place's tools, where each tool comes from, and which tools a new session there gets.
var placePage = component.New(func(c *state.Ctx, props placeProps) element.Node {
	d := props.desk
	listed := kit.UseQuery(c, func(ctx context.Context) (*toolsv1.ListResponse, error) {
		return d.tools().List(ctx, &toolsv1.ListRequest{Profile: d.profile, Place: &props.name})
	}, d.profile, props.name)
	changed := useChanged(c, props.reload)
	return kit.Load(listed, func(r *toolsv1.ListResponse) element.Node {
		var p *toolsv1.Place
		for _, one := range r.GetPlaces() {
			if one.GetName() == props.name {
				p = one
			}
		}
		if p == nil {
			return kit.Empty(kit.T("This place no longer exists."))
		}
		return kit.Body(kit.BodyProps{About: p.GetAbout(), Group: kit.T("This place"), Actions: placeActions(d, r, p, func() {
			listed.Reload()
			changed()
		})},
			problems(p.GetProblems()),
			kit.Facts(
				kit.Fact{Label: kit.T("Starts from"), Value: kit.Or(p.GetBase(), kit.T("All toolsets"))},
				kit.Fact{Label: kit.T("Default toolset"), Value: p.GetBundle()},
				kit.Fact{Label: kit.T("Accepts added toolsets"), Value: yes(p.GetOpen()),
					Hint: kit.T("Toolsets from extensions, plugins and MCP servers are added automatically.")},
				kit.Fact{Label: kit.T("Added"), Value: list(p.GetAdds())},
				kit.Fact{Label: kit.T("Left out"), Value: list(p.GetLeaves())},
				kit.Fact{Label: kit.T("You turned on"), Value: list(p.GetOn())},
				kit.Fact{Label: kit.T("You turned off"), Value: list(p.GetOff())},
				kit.Fact{Label: kit.T("Offered"), Value: kit.T("%s of its %s tools, about %s tokens per request",
					kit.Number(len(r.GetOffered())), kit.Number(len(p.GetTools())), kit.Number(p.GetTokens()))},
			),
			kit.Table(kit.TableProps[*toolsv1.Reached]{
				Label: kit.T("Tools in this place"), Items: p.GetTools(), Key: (*toolsv1.Reached).GetTool, Filter: true,
				Empty: kit.T("Sessions do not have any tools here."),
				Columns: []kit.Column[*toolsv1.Reached]{
					{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*toolsv1.Reached).GetTool},
					{Title: kit.T("Offered"), Width: 9, Text: func(t *toolsv1.Reached) string {
						if slices.Contains(r.GetOffered(), t.GetTool()) {
							return kit.T("Yes")
						}
						return kit.T("No")
					}, Tone: func(t *toolsv1.Reached) style.Tone {
						if slices.Contains(r.GetOffered(), t.GetTool()) {
							return style.Success
						}
						return style.Warning
					}},
					{Title: kit.T("Origin"), Width: style.Fr(3), Quiet: true, Text: (*toolsv1.Reached).GetFrom},
				},
				OnOpen: func(t *toolsv1.Reached) {
					d.env.Push(t.GetTool(), toolPage(toolProps{desk: d, name: t.GetTool(), reload: listed.Reload}))
				},
			}))
	})
})

type searchProps struct {
	desk
	searching *toolsv1.Searching
	words     string // Initial search text
	reload    func()
}

// foundRow is a search result for a query.
type foundRow struct {
	*toolsv1.Found
	query string
	rank  int
}

// searchTab searches for tools the same way the model does when a tool is not in every request.
var searchTab = component.New(func(c *state.Ctx, props searchProps) element.Node {
	d, s := props.desk, props.searching
	typed, setTyped := state.UseState(c, props.words)
	most, setMost := state.UseState(c, 0)
	words := state.UseDebounce(c, typed, 250*time.Millisecond)
	found := kit.UseQuery(c, func(ctx context.Context) (*toolsv1.SearchResponse, error) {
		var queries []string
		for _, q := range strings.Split(words, ",") {
			if q = strings.TrimSpace(q); q != "" {
				queries = append(queries, q)
			}
		}
		if len(queries) == 0 {
			return nil, nil
		}
		return d.tools().Search(ctx, &toolsv1.SearchRequest{Profile: d.profile, Queries: queries, Limit: int32(most)})
	}, d.profile, words, most)
	var rows []foundRow
	for _, a := range found.Value.GetAnswers() {
		for i, t := range a.GetTools() {
			rows = append(rows, foundRow{t, a.GetQuery(), i})
		}
	}
	limit := kit.T("From settings")
	if most > 0 {
		limit = kit.Number(most)
	}
	empty := kit.T("Describe what a tool should do, such as \"send a message\". Separate several searches with commas.")
	if found.Loaded {
		empty = kit.N(found.Value.GetTotal(), "No matches. The model can search %d tool.",
			"No matches. The model can search %d tools.", found.Value.GetTotal())
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Tool search"), About: s.GetAbout(),
		Actions: []kit.Action{
			{Label: kit.T("Results per search: %s", limit), Key: "m", Do: func() {
				d.env.Choose(kit.Choosing{Title: kit.T("Results per search"), Options: []kit.Choice{
					{Value: "0", Label: kit.T("From settings")}, {Value: "3"}, {Value: "5"}, {Value: "10"}, {Value: "20"},
				}, Pick: func(_ context.Context, value string) error {
					setMost(map[string]int{"3": 3, "5": 5, "10": 10, "20": 20}[value])
					return nil
				}})
			}},
			{Label: kit.T("Search settings"), Key: "s", Do: func() { d.open(kit.SettingsView, "tools.tool_search.enabled") }},
		},
	},
		kit.Quiet(kit.T("%s tools are available through search, %s tokens in total. Search turns on automatically above %s tokens.",
			kit.Number(s.GetFound()), kit.Number(s.GetTokens()), kit.Number(s.GetThreshold()))),
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{Props: component.Props{Label: kit.T("Search for tools"), AutoFocus: true},
				Value: state.Bind(typed, setTyped)},
			Placeholder: kit.T("read a file, send a message"),
		}}),
		component.Col(component.Props{Style: kit.Fill}, banner(style.Danger, kit.Said(found.Err)),
			kit.Table(kit.TableProps[foundRow]{
				Label: kit.T("Search results"), Items: rows, Empty: empty, NoSort: true,
				Key: func(f foundRow) string { return f.query + "\n" + f.GetName() },
				Columns: []kit.Column[foundRow]{
					{Title: kit.T("Search"), Width: style.Fr(1), Quiet: true, Text: func(f foundRow) string {
						if f.rank > 0 {
							return ""
						}
						return f.query
					}},
					{Title: kit.T("Tool"), Width: style.Fr(2), Text: func(f foundRow) string { return kit.Or(f.GetTitle(), f.GetName()) }},
					{Title: kit.T("Group"), Width: style.Fr(1), Text: func(f foundRow) string { return f.GetGroup() }},
					{Title: kit.T("Description for the model"), Width: style.Fr(3), Quiet: true,
						Text: func(f foundRow) string { return f.GetDescription() }},
				},
				OnOpen: func(f foundRow) {
					d.env.Push(kit.Or(f.GetTitle(), f.GetName()), toolPage(toolProps{desk: d, name: f.GetName(), reload: props.reload}))
				},
			})))
})
