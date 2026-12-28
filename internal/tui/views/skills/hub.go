package skills

import (
	"context"
	"slices"
	"strings"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// search is the user's hub search.
type search struct {
	Query  string // Words to search for. If empty, the hub is listed page by page.
	Source string // Registry or provider to search, or empty for all
	Page   int    // Page number in the list, starting at 1
	Sample bool   // Lists only part of each registry, which is faster
	Asked  bool   // Whether the user has started a search or a listing. Registries are not called before that.
}

// pageSize is the number of hub skills on a page.
const pageSize = 50

// searchMost is the maximum number of results for a hub search.
const searchMost = 100

// registries returns the hub's registries as choices. The user can also type a provider, such as openai.
func registries() []kit.Choice {
	return []kit.Choice{
		{Value: "official", Label: kit.T("icebath")}, {Value: "github", Label: "GitHub"}, {Value: "skills-sh", Label: "skills.sh"},
		{Value: "clawhub", Label: "ClawHub"}, {Value: "lobehub", Label: "LobeHub"}, {Value: "browse-sh", Label: "browse.sh"},
		{Value: "well-known", Label: kit.T("Websites")},
	}
}

// hubProps are the props of hubTab.
type hubProps struct {
	search search
	set    func(search)
}

// hubTab searches and lists the skills that can be installed.
var hubTab = component.New(func(c *state.Ctx, props hubProps) element.Node {
	env := kit.Use(c)
	now := props.search
	typed, setTyped := state.UseState(c, now.Query)
	ask := func(query string) {
		next := now
		next.Query, next.Page, next.Asked = strings.TrimSpace(query), 1, true
		props.set(next)
	}
	sources := []component.Choice[string]{{Item: component.Item{ID: "all", Label: kit.T("All registries")}}}
	known := now.Source == ""
	for _, r := range registries() {
		known = known || r.Value == now.Source
		sources = append(sources, component.Choice[string]{Item: component.Item{ID: r.Value, Label: kit.Or(r.Label, r.Value)}, Value: r.Value})
	}
	if !known {
		sources = append(sources, component.Choice[string]{Item: component.Item{Label: now.Source}, Value: now.Source})
	}
	setSource := func(source string) {
		next := now
		next.Source, next.Page = source, 1
		props.set(next)
	}
	var found element.Node
	switch {
	case !now.Asked:
		found = kit.Empty(kit.T("Type what you need and press Enter, or choose \"List all\". The search contacts the registries over the internet."))
	case now.Query != "":
		found = foundSkills(now)
	default:
		found = listedSkills(props)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("List all"), Key: "l", Do: func() {
			setTyped("")
			ask("")
		}},
		{Label: kit.T("Install by name or address"), Key: "a", Do: func() { installFrom(env, &skillsv1.StageRequest{}) }},
	}},
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Search the hub"), Style: kit.Fill}, Value: state.Bind(typed, setTyped),
				},
				OnSubmit: ask,
			}}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Registry"), Style: style.Style{Width: 20, FlexShrink: style.Off}},
					Value: state.Bind(now.Source, setSource),
				},
				Choices: component.Choices[string]{Options: sources, Filter: component.Filter{Show: true}, OnCustom: setSource},
			}),
			component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{Label: kit.T("Quick list"), Tooltip: kit.T("Lists only part of each registry, which is faster.")},
				Value: state.Bind(now.Sample, func(on bool) {
					next := now
					next.Sample, next.Page = on, 1
					props.set(next)
				}),
			}}),
		),
		component.Col(component.Props{Key: "found", Style: kit.Fill}, found),
	)
})

// foundSkills shows the search results.
var foundSkills = component.New(func(c *state.Ctx, now search) element.Node {
	env := kit.Use(c)
	found := useAsk(c, func(ctx context.Context) (*skillsv1.SearchResponse, error) {
		return service(env).Search(ctx, &skillsv1.SearchRequest{Scope: scopeOf(env), Query: now.Query, Source: now.Source, Limit: searchMost})
	}, now.Query, now.Source)
	if found.Pending && !found.Loaded {
		return kit.Loading(kit.T("Searching the registries"))
	}
	return kit.Load(found, func(r *skillsv1.SearchResponse) element.Node {
		return hubTable(r.GetSkills(), kit.T("Nothing in the hub matches \"%s\".", now.Query))
	})
})

// shelf is a hub listing's progress: the registries that have answered, and the page once it has loaded.
type shelf struct {
	answered []*skillsv1.SourceCount
	page     *skillsv1.BrowsePage
}

// listedSkills lists the hub's skills page by page. While a page loads, it shows which registries have answered.
var listedSkills = component.New(func(c *state.Ctx, props hubProps) element.Node {
	env := kit.Use(c)
	now := props.search
	// During a reload, the current page stays visible, so the registries' answers are not reported.
	shows := state.UseRef(c, search{})
	listed := kit.UseStream(c, func(ctx context.Context, emit func(*shelf)) error {
		stream, err := service(env).Browse(ctx, &skillsv1.BrowseRequest{
			Scope: scopeOf(env), Page: int32(now.Page), Size: pageSize, Source: now.Source, Sample: now.Sample,
		})
		if err != nil {
			return err
		}
		var got shelf
		return kit.Each(stream, func(r *skillsv1.BrowseResponse) {
			next := shelf{answered: slices.Clone(got.answered), page: r.GetPage()}
			if r.GetAnswered() != nil {
				next.answered = append(next.answered, r.GetAnswered())
			}
			got = next
			if next.page != nil || shows.Current != now {
				emit(&next)
			}
			if next.page != nil {
				shows.Current = now
			}
		})
	}, now.Page, now.Source, now.Sample)
	useTouched(c, listed.Reload)
	page := (*skillsv1.BrowsePage)(nil)
	if listed.Value != nil {
		page = listed.Value.page
	}
	turn := func(by int) func() {
		return func() {
			next := now
			next.Page = max(1, now.Page+by)
			props.set(next)
		}
	}
	said := ""
	switch {
	case page != nil && page.GetTotal() > 0:
		said = kit.T("Skills %s to %s (%s in total), page %s/%s.", kit.Number(page.GetStart()),
			kit.Number(int(page.GetStart())+len(page.GetSkills())-1), kit.Number(page.GetTotal()), kit.Number(page.GetPage()),
			kit.Number(page.GetPages()))
		if len(page.GetTimedOut()) > 0 {
			said += " " + kit.T("Some registries did not answer in time: %s.", names(page.GetTimedOut()))
		}
	case page == nil && listed.Value != nil:
		answered := make([]string, len(listed.Value.answered))
		for i, a := range listed.Value.answered {
			answered[i] = a.GetSource() + " " + kit.Number(a.GetCount())
		}
		said = kit.T("Answers so far: %s.", names(answered))
	}
	var content element.Node
	switch {
	case page != nil:
		content = hubTable(page.GetSkills(), kit.T("There are no skills in this registry."))
	case listed.Err != nil:
		content = kit.Failed(listed.Err, listed.Reload)
	default:
		content = kit.Loading(kit.T("Contacting the registries"))
	}
	return kit.Body(kit.BodyProps{Plain: true, About: said, Actions: []kit.Action{
		{Label: kit.T("Next page"), Key: "n", Disabled: page.GetPage() >= page.GetPages(), Do: turn(1)},
		{Label: kit.T("Previous page"), Key: "p", Disabled: now.Page <= 1, Do: turn(-1)},
	}}, component.Col(component.Props{Key: "page", Style: kit.Fill}, content))
})

// hubTable shows hub skills. Enter opens a skill's page without installing the skill.
func hubTable(skills []*skillsv1.HubSkill, empty string) element.Node {
	return hubList(hubListProps{skills: skills, empty: empty})
}

// hubListProps are the props of hubList.
type hubListProps struct {
	skills []*skillsv1.HubSkill
	empty  string
}

var hubList = component.New(func(c *state.Ctx, props hubListProps) element.Node {
	env := kit.Use(c)
	open := func(s *skillsv1.HubSkill) { env.Push(s.GetName(), inspectPage(s.GetIdentifier())) }
	return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
		columns := []kit.Column[*skillsv1.HubSkill]{
			{Title: kit.T("Skill"), Width: style.Fr(2), Text: (*skillsv1.HubSkill).GetName},
			{Title: kit.T("From"), Width: style.Fr(2), Quiet: true, Text: func(s *skillsv1.HubSkill) string { return kit.Or(s.GetRepo(), s.GetLabel()) }},
			{Title: kit.T("Trust"), Width: 10, Text: func(s *skillsv1.HubSkill) string { return first(trustWords(s.GetTrust())) },
				Tone: func(s *skillsv1.HubSkill) style.Tone { return second(trustWords(s.GetTrust())) }},
			{Title: kit.T("Here"), Width: 7, Text: func(s *skillsv1.HubSkill) string { return yes(s.GetInstalled()) },
				Tone: func(*skillsv1.HubSkill) style.Tone { return style.Success }},
		}
		if size.W >= 70 {
			columns = append(columns, kit.Column[*skillsv1.HubSkill]{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true,
				Text: (*skillsv1.HubSkill).GetDescription})
		}
		return kit.Table(kit.TableProps[*skillsv1.HubSkill]{
			Label: kit.T("Hub skills"), Items: props.skills, Key: (*skillsv1.HubSkill).GetIdentifier, Empty: props.empty,
			Columns: columns, OnOpen: open,
			Actions: func(s *skillsv1.HubSkill) []kit.Action {
				return []kit.Action{
					{Label: kit.T("View"), Key: "v", Do: func() { open(s) }},
					{Label: kit.T("Install"), Key: "i", Primary: true, Do: func() { stage(env, &skillsv1.StageRequest{Identifier: s.GetIdentifier()}) }},
				}
			},
		})
	})
})

// inspected is a hub skill lookup's progress.
type inspected struct {
	log *kit.Log
	end *skillsv1.InspectResponse // Set when the lookup has finished, even if the skill was not found
}

// inspectPage shows a hub skill before it is installed.
var inspectPage = component.New(func(c *state.Ctx, identifier string) element.Node {
	env := kit.Use(c)
	// During a reload, the current content stays visible.
	shows := state.UseRef(c, false)
	looked := kit.UseStream(c, func(ctx context.Context, emit func(*inspected)) error {
		log := kit.NewLog()
		if !shows.Current {
			emit(&inspected{log: log})
		}
		stream, err := service(env).Inspect(ctx, &skillsv1.InspectRequest{Scope: scopeOf(env), Identifier: identifier})
		if err != nil {
			return err
		}
		return kit.Each(stream, func(r *skillsv1.InspectResponse) {
			say(log, r.GetLine())
			if r.GetDone() {
				shows.Current = true
				emit(&inspected{log: log, end: r})
			}
		})
	}, identifier)
	useTouched(c, looked.Reload)
	var end *skillsv1.InspectResponse
	if looked.Value != nil {
		end = looked.Value.end
	}
	s := end.GetSkill()
	var content element.Node
	switch {
	case s != nil:
		content = hubSkill(s, end.GetPreview())
	case looked.Err != nil:
		content = kit.Failed(looked.Err, looked.Reload)
	case end != nil:
		content = component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			kit.Banner(style.Warning, kit.T("There is no skill named \"%s\" in the hub.", identifier)),
			kit.LogView(kit.LogProps{Log: looked.Value.log}))
	case looked.Value != nil:
		content = component.Col(component.Props{Style: kit.Fill}, kit.Loading(kit.T("Looking up the skill")),
			kit.LogView(kit.LogProps{Log: looked.Value.log}))
	default:
		content = kit.Loading("")
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Install"), Key: "i", Primary: true, Disabled: s == nil, Do: func() {
			stage(env, &skillsv1.StageRequest{Identifier: s.GetIdentifier()})
		}},
		{Label: kit.T("Install with options"), Key: "a", Do: func() {
			installFrom(env, &skillsv1.StageRequest{Identifier: kit.Or(s.GetIdentifier(), identifier)})
		}},
		{Label: kit.T("Copy name"), Key: "y", Do: func() { env.Copy(kit.Or(s.GetIdentifier(), identifier)) }},
	}}, component.Col(component.Props{Key: "skill", Style: kit.Fill}, content))
})

// hubSkill shows the hub's information about a skill and the start of its text.
func hubSkill(s *skillsv1.HubSkill, preview string) element.Node {
	trust, tone := trustWords(s.GetTrust())
	var text element.Node = kit.Quiet(kit.T("The registry does not offer a preview of the text. If you install the skill, you see the scan results first."))
	if preview != "" {
		text = component.Selectable(component.SelectableProps{}, component.Markdown(component.MarkdownProps{Content: preview}))
	}
	return scroll(
		component.Text(s.GetDescription()),
		kit.Facts(
			kit.Fact{Label: kit.T("Installed"), Value: yes(s.GetInstalled()), Tone: style.Success},
			kit.Fact{Label: kit.T("Trust"), Value: trust, Tone: tone},
			kit.Fact{Label: kit.T("From"), Value: s.GetLabel()},
			kit.Fact{Label: kit.T("Repository"), Value: s.GetRepo()},
			kit.Fact{Label: kit.T("Category"), Value: s.GetCategory()},
			kit.Fact{Label: kit.T("Tags"), Value: names(s.GetTags())},
			kit.Fact{Label: kit.T("Full name"), Value: s.GetIdentifier()},
			kit.Fact{Label: kit.T("More"), Value: strings.Join(s.GetDetails(), "\n")},
		),
		kit.Section(kit.T("Text"), text),
	)
}
