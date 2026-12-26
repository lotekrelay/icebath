package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	toolsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/pictures"
)

// toolsView lists the agent's tools by group, the toolsets and the places, and turns, arranges and searches them.
func toolsView() View {
	return View{
		Target: "tools", Title: "Tools", About: "Turn the agent's tools on and off, arrange toolsets for each place, and search the tools",
		Group: GroupExtend, Words: "toolsets places functions capabilities tool search",
		Render: func(open Open) m.Node { return toolsPage(open) },
	}
}

// The tools view's tabs.
const (
	toolsTools  = "tools"
	toolsSets   = "sets"
	toolsPlaces = "places"
	toolsSearch = "search"
)

// toolsAsked is what the argument the view opened with asks for.
type toolsAsked struct {
	// profile is the profile an "@profile" prefix gives, and empty means the window's profile
	profile string
	// tab is the first tab to show, choose is the item to choose there, and query is the search text
	tab, choose, query string
}

// toolsAsk reads the /tools argument for the view: list shows the toolsets, search shows search results, place shows the places, and a
// tool or group name chooses that tool or group.
func toolsAsk(argument string) toolsAsked {
	words := strings.Fields(argument)
	asked := toolsAsked{tab: toolsTools}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") && len(words[0]) > 1 {
		asked.profile, words = words[0][1:], words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	rest := strings.Join(words[1:], " ")
	switch strings.ToLower(words[0]) {
	case "list":
		asked.tab = toolsSets
	case "search":
		asked.tab, asked.query = toolsSearch, rest
	case "enable", "disable":
		asked.choose = rest
	case "place":
		asked.tab = toolsPlaces
		if len(words) > 1 {
			asked.choose = words[1]
		}
	default:
		asked.choose = strings.Join(words, " ")
	}
	return asked
}

// toolsAt is the tab the view shows and the item to choose in it.
type toolsAt struct {
	// tab is the tab that shows
	tab string
	// choose is the key to choose, or a name that finds it
	choose string
	// query is what the search tab searches for
	query string
	// from is where the user was before an action sent them here, and where the way back goes. A switch of tab leaves it nil
	from *toolsAt
}

// toolsTab is the input every tools tab draws from.
type toolsTab struct {
	// frame is the frame every tab shares: the title, the tabs and the way back
	frame kit.PageProps
	// listed is what the server lists
	listed kit.Load[*toolsv1.ListResponse]
	// profile is the profile the view manages, and empty means the window's profile
	profile string
	// at is where the view is
	at toolsAt
	// move switches to another tab and chooses an item there
	move func(at toolsAt)
}

// toolsPage draws the tools view: it reads the tools, groups, toolsets and places once for every tab, and shows the tab the user is on.
var toolsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	asked := toolsAsk(open.Argument)
	at, setAt := m.UseState(c, toolsAt{tab: asked.tab, choose: asked.choose, query: asked.query})
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*toolsv1.ListResponse, error) {
		return toolsv1connect.NewToolServiceClient(conn).List(ctx, &toolsv1.ListRequest{Profile: asked.profile})
	}, []string{"extensions", "skills"}, asked.profile)
	title := w.T("Tools")
	if asked.profile != "" {
		title = w.T("Tools in %s", asked.profile)
	}
	// An action that sends the user to another tab keeps where they were, and the way back goes there. A move within one tab, such
	// as a new search, keeps the way back it had.
	move := func(next toolsAt) {
		next.from = &at
		if next.tab == at.tab {
			next.from = at.from
		}
		setAt(next)
	}
	back := open.Close
	if at.from != nil {
		back = func() { setAt(*at.from) }
	}
	tab := toolsTab{
		frame: kit.PageProps{Title: title, Tab: at.tab, Close: back, Busy: listed.Loading && listed.Ready,
			Tabs: []kit.Tab{
				{ID: toolsTools, Title: w.T("Tools"), Count: len(listed.Value.GetTools())},
				{ID: toolsSets, Title: w.T("Toolsets"), Count: len(listed.Value.GetSets())},
				{ID: toolsPlaces, Title: w.T("Places"), Count: len(listed.Value.GetPlaces())},
				{ID: toolsSearch, Title: w.As("noun", "Search")},
			},
			OnTab: func(id string) { setAt(toolsAt{tab: id, query: at.query}) }},
		listed: listed, profile: asked.profile, at: at, move: move,
	}
	var body m.Node
	switch at.tab {
	case toolsSets:
		body = toolsSetsTab(tab)
	case toolsPlaces:
		body = toolsPlacesTab(tab)
	case toolsSearch:
		body = toolsSearchTab(tab)
	default:
		body = toolsToolsTab(tab)
	}
	ready := "wait"
	if listed.Ready {
		ready = "ready"
	}
	return m.Box(m.Props{Key: at.tab + "\x00" + at.choose + "\x00" + ready, Style: kit.Fill()}, body)
})

// toolsItem is one tools tab row: the tool search status, a group, a group's tool, or a tool a transport runs itself.
type toolsItem struct {
	// searching is the tool search status, set only on its own row
	searching *toolsv1.Searching
	// group is the group a group row stands for, and the group of a tool row
	group *toolsv1.Group
	// tool is a tool row's tool
	tool *toolsv1.Tool
	// recorded says the tool runs inside a transport and is never offered to a model
	recorded bool
}

// toolsToolsTab lists the tools under their groups, each group with its standing and where it is managed, and turns them on and off.
var toolsToolsTab = m.Component(func(c *m.Ctx, p toolsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	app := kit.UseApp(c)
	clip := m.UseClipboard(c)
	chosen, setChosen := m.UseState(c, "")
	listed := p.listed.Value
	groups := map[string]*toolsv1.Group{}
	for _, group := range listed.GetGroups() {
		groups[group.GetTitle()] = group
	}
	items := []toolsItem{}
	if listed.GetSearching() != nil {
		items = append(items, toolsItem{searching: listed.GetSearching()})
	}
	placed := map[string]bool{}
	for _, group := range listed.GetGroups() {
		items = append(items, toolsItem{group: group})
		for _, tool := range listed.GetTools() {
			if tool.GetGroup() == group.GetTitle() {
				items = append(items, toolsItem{group: group, tool: tool})
				placed[tool.GetName()] = true
			}
		}
	}
	for _, tool := range listed.GetTools() {
		if !placed[tool.GetName()] {
			items = append(items, toolsItem{tool: tool})
		}
	}
	for _, tool := range listed.GetRecorded() {
		items = append(items, toolsItem{tool: tool, recorded: true})
	}
	choose := toolsFind(listed, p.at.choose)
	on := 0
	for _, tool := range listed.GetTools() {
		if !tool.GetDisabled() {
			on++
		}
	}
	turn := func(words []string, enable bool) {
		var said string
		run.Do(w.T("Tools"), func(ctx context.Context, conn core.Conn) error {
			answer, err := toolsv1connect.NewToolServiceClient(conn).Turn(ctx, &toolsv1.TurnRequest{Profile: p.profile, Words: words, On: enable})
			said = answer.GetSaid()
			return err
		}, p.listed.Reload, func() {
			if said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Tools"), Text: said, Key: "tools:turn"})
			}
		})
	}
	page := p.frame
	page.Busy = page.Busy || run.Busy
	page.Note = w.T("%s of %s on", w.Number(on), w.Number(len(listed.GetTools())))
	search := func() { p.move(toolsAt{tab: toolsSearch, query: p.at.query}) }
	// The tool search row has the search on enter as well, so there the page leaves its own key for it to the row.
	page.Actions = nil
	if chosen != "searching" {
		page.Actions = append(page.Actions, kit.Action{Key: "f", Title: w.T("search"), Run: search})
	}
	page.Actions = append(page.Actions,
		kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools") }},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: p.listed.Reload})
	return kit.Browse(kit.BrowseProps[toolsItem]{
		Page:   page,
		ID:     "tools-tools",
		Items:  items,
		Choose: choose,
		Chosen: func(x toolsItem) { setChosen(toolsKey(x)) },
		Wide:   true,
		Empty: kit.EmptyProps{Loading: !p.listed.Ready && p.listed.Problem == "", Problem: p.listed.Problem, Title: w.T("No tools"),
			About: w.T("The agent's tools come with icebath, its extensions and its MCP servers.")},
		Row: func(x toolsItem) kit.Row {
			switch {
			case x.searching != nil:
				state := w.T("off for a new session")
				if x.searching.GetOn() {
					state = w.T("on for a new session")
				}
				return kit.Row{Key: "searching", Title: w.T("Tool search"), Note: state, Badge: toolsMode(w, x.searching.GetWhen()), Tone: core.ToneGood,
					Plain: !x.searching.GetOn()}
			case x.tool == nil:
				g := x.group
				row := kit.Row{Key: "group:" + g.GetTitle(), Title: g.GetTitle(), Note: strings.TrimSpace(g.GetState() + "  " + g.GetNote()),
					Badge: g.GetManagedState(), Tone: core.ToneGood, Dim: g.GetOn() == 0}
				switch {
				case len(g.GetBlocked()) > 0:
					row.Tone = core.ToneWarn
				case g.GetOn() == 0:
					row.Tone = core.ToneInfo
				}
				return row
			}
			t := x.tool
			row := kit.Row{Key: "tool:" + t.GetName(), Title: cmp.Or(t.GetTitle(), t.GetName()), Note: kit.OneLine(t.GetAbout()), Depth: 1,
				Badge: t.GetDisplay().GetBadge(), Tone: core.ToneGood, Find: t.GetName() + " " + t.GetGroup() + " " + t.GetToolset()}
			switch {
			case x.recorded:
				row.Depth, row.Group, row.Tone, row.Dim = 0, w.T("Run by the program that drives a session"), core.ToneInfo, true
			case x.group == nil:
				row.Depth, row.Group = 0, cmp.Or(t.GetGroup(), w.T("Other"))
			}
			switch {
			case x.recorded:
			case t.GetDisabled():
				row.Tone, row.Dim, row.Badge = core.ToneInfo, true, w.T("off")
			case t.GetLacks() != "":
				row.Tone, row.Badge = core.ToneWarn, w.T("cannot run")
			case t.GetSearch() != "":
				row.Badge = w.T("on demand")
			}
			return row
		},
		Detail: func(x toolsItem) m.Node {
			switch {
			case x.searching != nil:
				return toolsSearching(th, w, x.searching)
			case x.tool == nil:
				return toolsGroupDetail(th, w, x.group)
			}
			return toolsToolDetail(th, w, x.tool, x.recorded)
		},
		Actions: func(x toolsItem) []kit.Action {
			switch {
			case x.searching != nil:
				return []kit.Action{
					{Key: "enter", Also: []string{"f"}, Title: w.T("search"), Main: true, Run: search},
					{Key: "e", Title: w.T("tool search settings"), Run: func() { nav.Setting("tools.tool_search") }},
				}
			case x.recorded:
				return nil
			case x.tool == nil:
				return toolsGroupActions(w, nav, x.group, turn)
			}
			t := x.tool
			external := groups[t.GetGroup()].GetManagement() == toolsv1.GroupManagement_GROUP_MANAGEMENT_EXTERNAL
			title := w.T("turn off")
			if t.GetDisabled() {
				title = w.T("turn on")
			}
			acts := []kit.Action{}
			if external {
				group := groups[t.GetGroup()]
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("manage"), Main: true, Run: func() { toolsManage(nav, group) }})
			}
			acts = append(acts,
				kit.Action{Key: "space", Title: title, Off: off(external, groups[t.GetGroup()].GetManagedNote()),
					Run: func() { turn([]string{t.GetName()}, t.GetDisabled()) }},
				kit.Action{Key: "c", Title: w.T("copy name"), Run: func() {
					clip.Copy(t.GetName())
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Tools"), Text: w.T("Copied %s.", t.GetName()), Key: "tools-copy"})
				}},
			)
			return acts
		},
	})
})

// toolsKey returns the key a row has on the tools tab: the tool search status, a group, or a tool.
func toolsKey(x toolsItem) string {
	switch {
	case x.searching != nil:
		return "searching"
	case x.tool == nil:
		return "group:" + x.group.GetTitle()
	}
	return "tool:" + x.tool.GetName()
}

// toolsFind returns the item key that text gives: a tool by its name or title, a group by its title, a toolset's first tool by the
// toolset's name, or the text itself as a key.
func toolsFind(listed *toolsv1.ListResponse, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	for _, tool := range listed.GetTools() {
		if strings.EqualFold(tool.GetName(), text) || strings.EqualFold(tool.GetTitle(), text) {
			return "tool:" + tool.GetName()
		}
	}
	for _, group := range listed.GetGroups() {
		if strings.EqualFold(group.GetTitle(), text) {
			return "group:" + group.GetTitle()
		}
	}
	for _, tool := range listed.GetTools() {
		if strings.EqualFold(tool.GetToolset(), text) {
			return "tool:" + tool.GetName()
		}
	}
	return text
}

// toolsSearching draws the status of tool search for the sessions the profile starts.
func toolsSearching(th m.Theme, w *lang.Language, s *toolsv1.Searching) m.Node {
	active := w.T("No")
	if s.GetOn() {
		active = w.T("Yes")
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, w.T("Tool search"), s.GetAbout()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Mode"), Value: toolsMode(w, s.GetWhen())},
			{Name: w.T("On for a new session"), Value: active},
			{Name: w.T("Tools it finds"), Value: w.Number(s.GetFound())},
			{Name: w.T("Their size"), Value: toolsExact(w, s.GetTokens())},
			{Name: w.T("Turns on above"), Value: toolsExact(w, s.GetThreshold())},
			{Name: w.T("Listing of names"), Value: toolsMode(w, s.GetListing())},
		}),
		kit.Quiet(th, w.T("With tool search on, the model sees the tools it finds only when it asks for them, which keeps every request smaller.")),
	)
}

// toolsGroupDetail draws a group: its standing, how many of its tools are on, where it is managed, and the tools that cannot run.
func toolsGroupDetail(th m.Theme, w *lang.Language, g *toolsv1.Group) m.Node {
	var refs []string
	for _, ref := range g.GetSectionRefs() {
		refs = append(refs, cmp.Or(ref.GetTitle(), ref.GetKey()))
	}
	var blocked []string
	for _, b := range g.GetBlocked() {
		blocked = append(blocked, b.GetTool()+": "+b.GetWhy())
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, g.GetTitle(), cmp.Or(g.GetManagedNote(), g.GetNote())),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: g.GetState()},
			{Name: w.T("Turned on"), Value: w.T("%s of %s", w.Number(g.GetOn()), w.Number(g.GetTotal()))},
			{Name: w.T("Managed"), Value: g.GetManagedState()},
			{Name: w.T("Where"), Value: g.GetLink().GetGuidance()},
			{Name: w.T("Command"), Value: toolsSlash(g.GetLink().GetSlashCommand()), Code: true},
			{Name: w.T("Settings"), Value: strings.Join(refs, ", ")},
		}),
		kit.Part(th, w.T("Cannot run"), kit.Items(th, core.ToneWarn, blocked...)),
	)
}

// toolsGroupActions returns what the user can do with the group g: turn its tools on or off, or go where it is managed, and open the
// settings that hold its options.
func toolsGroupActions(w *lang.Language, nav kit.Nav, g *toolsv1.Group, turn func(words []string, on bool)) []kit.Action {
	external := g.GetManagement() == toolsv1.GroupManagement_GROUP_MANAGEMENT_EXTERNAL
	link := g.GetLink()
	hasLink := link.GetConfigSection() != "" || link.GetSlashCommand() != ""
	title := w.T("turn off")
	if g.GetOn() < g.GetTotal() {
		title = w.T("turn on")
	}
	acts := []kit.Action{}
	if hasLink {
		acts = append(acts, kit.Action{Key: "enter", Title: cmp.Or(link.GetLabel(), w.T("manage")), Main: external,
			Run: func() { toolsManage(nav, g) }})
	}
	acts = append(acts, kit.Action{Key: "space", Title: title, Main: !external, Off: off(external, cmp.Or(g.GetManagedNote(), link.GetGuidance())),
		Run: func() { turn([]string{g.GetTitle()}, g.GetOn() < g.GetTotal()) }})
	switch refs := g.GetSectionRefs(); len(refs) {
	case 0:
	case 1:
		acts = append(acts, kit.Action{Key: "e", Title: w.T("group settings"), Run: func() { nav.Setting(refs[0].GetKey()) }})
	default:
		acts = append(acts, kit.Action{Key: "e", Title: w.T("group settings"), Run: func() {
			options := make([]kit.Option, 0, len(refs))
			for _, ref := range refs {
				options = append(options, kit.Option{Value: ref.GetKey(), Title: cmp.Or(ref.GetTitle(), ref.GetKey())})
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Pick(kit.PickProps{Title: w.T("%s settings", g.GetTitle()), Options: options, Close: close,
					Submit: func(_ context.Context, key string) error {
						nav.Setting(key)
						return nil
					}})
			})
		}})
	}
	return acts
}

// toolsManage opens the place that manages the group g: its slash command's view when the client has that view, otherwise its
// settings section, and otherwise the command itself.
func toolsManage(nav kit.Nav, g *toolsv1.Group) {
	link := g.GetLink()
	command := strings.TrimPrefix(strings.TrimSpace(link.GetSlashCommand()), "/")
	name, argument, _ := strings.Cut(command, " ")
	switch {
	case name != "" && nav.Open(name, strings.TrimSpace(argument)):
	case link.GetConfigSection() != "":
		nav.Setting(link.GetConfigSection())
	case command != "":
		nav.Command("/" + command)
	}
}

// toolsToolDetail draws one tool: whether it can run, where it belongs, its size in every request, and what the model reads about it.
func toolsToolDetail(th m.Theme, w *lang.Language, t *toolsv1.Tool, recorded bool) m.Node {
	state := w.T("Ready")
	tone := core.ToneGood
	switch {
	case recorded:
		state, tone = w.T("Run by the program that drives a session, never offered to a model"), core.ToneInfo
	case t.GetDisabled():
		state, tone = w.T("Off"), core.ToneInfo
	case t.GetLacks() != "":
		state, tone = t.GetLacks(), core.ToneWarn
	case !t.GetAvailable():
		state, tone = w.T("Cannot run"), core.ToneWarn
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(t.GetTitle(), t.GetName()), t.GetAbout()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: tone},
			{Name: w.T("Name"), Value: t.GetName(), Code: true},
			{Name: w.T("Group"), Value: t.GetGroup()},
			{Name: w.T("Toolset"), Value: t.GetToolset(), Code: true},
			{Name: w.T("Kind"), Value: t.GetDisplay().GetBadge()},
			{Name: w.T("Size"), Value: toolsTokens(w, t.GetTokens())},
			{Name: w.T("Loaded"), Value: t.GetSearch()},
		}),
		kit.Part(th, w.T("Description for the model"), kit.Quiet(th, t.GetDescription())),
	)
}

// toolsSetsTab lists the toolsets with their tools and size, and turns their tools on and off.
var toolsSetsTab = m.Component(func(c *m.Ctx, p toolsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	app := kit.UseApp(c)
	listed := p.listed.Value
	// row is one tab row: a toolset, or a toolset settings problem
	type row struct {
		// set is the toolset, and nil means a problem
		set *toolsv1.Set
		// problem is the problem sentence, and empty means a toolset
		problem string
	}
	items := make([]row, 0, len(listed.GetProblems())+len(listed.GetSets()))
	for _, problem := range listed.GetProblems() {
		items = append(items, row{problem: problem})
	}
	// The toolsets come grouped, the user's own first, so each group shows under one heading.
	sets := slices.Clone(listed.GetSets())
	slices.SortStableFunc(sets, func(a, b *toolsv1.Set) int { return toolsSetRank(a) - toolsSetRank(b) })
	for _, set := range sets {
		items = append(items, row{set: set})
	}
	page := p.frame
	page.Busy = page.Busy || run.Busy
	page.Note = w.N(len(listed.GetSets()), "%d toolset", "%d toolsets", len(listed.GetSets()))
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("new"), Run: func() { nav.Setting("tools.toolsets") }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools") }},
		{Key: "R", Title: w.T("refresh"), Run: p.listed.Reload},
	}
	return kit.Browse(kit.BrowseProps[row]{
		Page:   page,
		ID:     "tools-sets",
		Items:  items,
		Choose: p.at.choose,
		Empty: kit.EmptyProps{Loading: !p.listed.Ready && p.listed.Problem == "", Problem: p.listed.Problem, Title: w.T("No toolsets"),
			About: w.T("A toolset is a named set of tools. A place starts with some toolsets and adds others.")},
		Row: func(x row) kit.Row {
			if x.set == nil {
				return kit.Row{Key: "problem:" + x.problem, Title: kit.OneLine(x.problem), Tone: core.ToneError, Group: w.T("Problems")}
			}
			s := x.set
			group := w.T("Built in")
			switch {
			case s.GetOwn():
				group = w.T("Your toolsets")
			case s.GetLoose():
				group = w.T("From extensions and servers")
			}
			r := kit.Row{Key: s.GetName(), Title: cmp.Or(s.GetTitle(), s.GetName()), Note: kit.OneLine(s.GetAbout()), Badge: toolsTokens(w, s.GetTokens()),
				Tone: core.ToneGood, Group: group, Find: s.GetName() + " " + strings.Join(s.GetTools(), " ")}
			switch {
			case len(s.GetProblems()) > 0:
				r.Tone = core.ToneError
			case s.GetOff():
				r.Tone, r.Dim = core.ToneInfo, true
			case len(s.GetDisabled()) > 0:
				r.Tone = core.ToneWarn
			}
			return r
		},
		Detail: func(x row) m.Node {
			if x.set == nil {
				return kit.Heading(th, w.T("Problem"), x.problem)
			}
			s := x.set
			offNote := ""
			if s.GetOff() {
				offNote = w.T("Off on every place until you turn it on for one")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(s.GetTitle(), s.GetName()), s.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: s.GetName(), Code: true},
					{Name: w.T("Size"), Value: toolsTokens(w, s.GetTokens())},
					{Name: w.T("State"), Value: offNote},
					{Name: w.T("Includes"), Value: strings.Join(s.GetMembers(), ", ")},
					{Name: w.T("Turned off"), Value: strings.Join(s.GetDisabled(), ", "), Tone: core.ToneWarn},
				}),
				kit.Part(th, w.T("Problems"), kit.Items(th, core.ToneError, s.GetProblems()...)),
				kit.Part(th, w.T("Tools"), kit.Items(th, core.ToneInfo, s.GetTools()...)),
			)
		},
		Actions: func(x row) []kit.Action {
			if x.set == nil {
				return nil
			}
			s := x.set
			enable := len(s.GetDisabled()) > 0
			title := w.T("turn off")
			if enable {
				title = w.T("turn on")
			}
			return []kit.Action{
				{Key: "space", Title: title, Main: true, Run: func() {
					var said string
					run.Do(w.T("Tools"), func(ctx context.Context, conn core.Conn) error {
						answer, err := toolsv1connect.NewToolServiceClient(conn).Turn(ctx, &toolsv1.TurnRequest{Profile: p.profile,
							Words: []string{s.GetName()}, On: enable})
						said = answer.GetSaid()
						return err
					}, p.listed.Reload, func() {
						if said != "" {
							app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Tools"), Text: said, Key: "tools:turn"})
						}
					})
				}},
				{Key: "e", Title: w.T("edit"), Off: off(!s.GetOwn(), w.T("Only your own toolsets are edited.")),
					Run: func() { nav.Setting("tools.toolsets") }},
				{Key: "t", Title: w.T("show tools"), Run: func() {
					if len(s.GetTools()) > 0 {
						p.move(toolsAt{tab: toolsTools, choose: "tool:" + s.GetTools()[0]})
					}
				}},
			}
		},
	})
})

// toolsSetRank returns where a toolset's group comes in the toolsets tab: toolsets the user made, then built-in ones, then ones that
// extensions and servers bring.
func toolsSetRank(set *toolsv1.Set) int {
	switch {
	case set.GetOwn():
		return 0
	case set.GetLoose():
		return 2
	}
	return 1
}

// toolsPlacesTab lists the places where sessions start, such as a chat app or a scheduled job, with each place's tools, and arranges
// each place's toolsets.
var toolsPlacesTab = m.Component(func(c *m.Ctx, p toolsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	app := kit.UseApp(c)
	run := kit.UseRun(c)
	listed := p.listed.Value
	arrange := func(ctx context.Context, request *toolsv1.ArrangeRequest) error {
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*toolsv1.ArrangeResponse, error) {
			request.Profile = p.profile
			return toolsv1connect.NewToolServiceClient(conn).Arrange(ctx, request)
		})
		if err != nil {
			return err
		}
		if answer.GetSaid() != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Tools"), Text: answer.GetSaid(), Key: "tools:arrange"})
		}
		p.listed.Reload()
		return nil
	}
	page := p.frame
	page.Busy = page.Busy || run.Busy
	page.Note = w.N(len(listed.GetPlaces()), "%d place", "%d places", len(listed.GetPlaces()))
	page.Actions = []kit.Action{
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools") }},
		{Key: "R", Title: w.T("refresh"), Run: p.listed.Reload},
	}
	return kit.Browse(kit.BrowseProps[*toolsv1.Place]{
		Page:   page,
		ID:     "tools-places",
		Items:  listed.GetPlaces(),
		Choose: p.at.choose,
		Empty: kit.EmptyProps{Loading: !p.listed.Ready && p.listed.Problem == "", Problem: p.listed.Problem, Title: w.T("No places"),
			About: w.T("A place is where sessions start, such as a chat app or a scheduled job, and each has its own toolsets.")},
		Row: func(place *toolsv1.Place) kit.Row {
			row := kit.Row{Key: place.GetName(), Title: cmp.Or(place.GetTitle(), place.GetName()), Note: kit.OneLine(place.GetAbout()),
				Badge: toolsTokens(w, place.GetTokens()), Tone: core.ToneGood}
			if len(place.GetProblems()) > 0 {
				row.Tone = core.ToneError
			}
			return row
		},
		Detail: func(place *toolsv1.Place) m.Node {
			base := place.GetBase()
			if place.GetBundle() != "" && place.GetBundle() != base {
				base = w.T("%s, it ships with %s", base, place.GetBundle())
			}
			open := ""
			if place.GetOpen() {
				open = w.T("Extension and server toolsets are included automatically")
			}
			tools := make([]string, 0, len(place.GetTools()))
			for _, reached := range place.GetTools() {
				tools = append(tools, strings.TrimSpace(reached.GetTool()+"  "+reached.GetFrom()))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(place.GetTitle(), place.GetName()), place.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: place.GetName(), Code: true},
					{Name: w.T("Starts from"), Value: base},
					{Name: w.T("Joins"), Value: open},
					{Name: w.T("Added"), Value: strings.Join(place.GetAdds(), ", ")},
					{Name: w.T("Excluded"), Value: strings.Join(place.GetLeaves(), ", ")},
					{Name: w.T("Turned on"), Value: strings.Join(place.GetOn(), ", ")},
					{Name: w.T("Turned off"), Value: strings.Join(place.GetOff(), ", ")},
					{Name: w.T("Size"), Value: toolsTokens(w, place.GetTokens())},
				}),
				kit.Part(th, w.T("Problems"), kit.Items(th, core.ToneError, place.GetProblems()...)),
				kit.Part(th, w.N(len(tools), "%d tool", "%d tools", len(tools)), kit.Items(th, core.ToneInfo, tools...)),
			)
		},
		Actions: func(place *toolsv1.Place) []kit.Action {
			name, title := place.GetName(), cmp.Or(place.GetTitle(), place.GetName())
			reached := map[string]bool{}
			for _, tool := range place.GetTools() {
				reached[tool.GetTool()] = true
			}
			options := make([]kit.Option, 0, len(listed.GetSets()))
			var chosen []string
			for _, set := range listed.GetSets() {
				options = append(options, kit.Option{Value: set.GetName(), Title: cmp.Or(set.GetTitle(), set.GetName()), About: set.GetAbout(),
					Badge: toolsTokens(w, set.GetTokens())})
				in := slices.Contains(place.GetOn(), set.GetName()) || slices.Contains(place.GetAdds(), set.GetName()) ||
					set.GetName() == place.GetBase()
				if !in && len(set.GetTools()) > 0 && !slices.Contains(place.GetOff(), set.GetName()) &&
					!slices.Contains(place.GetLeaves(), set.GetName()) {
					in = true
					for _, tool := range set.GetTools() {
						in = in && reached[tool]
					}
				}
				if in {
					chosen = append(chosen, set.GetName())
				}
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("arrange"), Main: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Many(kit.ManyProps{Title: w.T("%s toolsets", title), Options: options, Chosen: chosen, Action: w.T("Save"),
							About: w.T("Choose which toolsets this place offers."), Close: close,
							Submit: func(ctx context.Context, values []string) error {
								var added, dropped []string
								for _, value := range values {
									if !slices.Contains(chosen, value) {
										added = append(added, value)
									}
								}
								for _, value := range chosen {
									if !slices.Contains(values, value) {
										dropped = append(dropped, value)
									}
								}
								if len(added) > 0 {
									if err := arrange(ctx, &toolsv1.ArrangeRequest{Place: name, Turn: added, On: true}); err != nil {
										return err
									}
								}
								if len(dropped) > 0 {
									return arrange(ctx, &toolsv1.ArrangeRequest{Place: name, Turn: dropped, On: false})
								}
								return nil
							}})
					})
				}},
				{Key: "b", Title: w.T("base"), Run: func() {
					bases := append([]kit.Option{{Value: "", Title: w.T("As it ships"), About: place.GetBundle()}}, options...)
					nav.Ask(func(close func()) m.Node {
						return kit.Pick(kit.PickProps{Title: w.T("What %s starts from", title), Options: bases, Current: place.GetBase(), Close: close,
							Submit: func(ctx context.Context, value string) error {
								return arrange(ctx, &toolsv1.ArrangeRequest{Place: name, Base: &value})
							}})
					})
				}},
				{Key: "d", Title: w.T("reset"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Reset %s?", title), Danger: true, Action: w.T("Reset"), Close: close,
							About: w.T("The toolsets you added, excluded, turned on, and turned off for this place are reset to defaults."),
							Run: func(ctx context.Context) error {
								return arrange(ctx, &toolsv1.ArrangeRequest{Place: name, Reset_: true})
							}})
					})
				}},
			}
		},
	})
})

// toolsFound is one tool a search found, under its search words.
type toolsFound struct {
	// query is the words searched for
	query string
	// found is the tool
	found *toolsv1.Found
}

// toolsSearchTab searches the profile's tools the same way the agent's tool search works, for one or more capabilities at once.
var toolsSearchTab = m.Component(func(c *m.Ctx, p toolsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	query := strings.TrimSpace(p.at.query)
	found := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*toolsv1.SearchResponse, error) {
		if query == "" {
			return nil, nil
		}
		var queries []string
		for _, part := range strings.Split(query, ",") {
			if part = strings.TrimSpace(part); part != "" {
				queries = append(queries, part)
			}
		}
		return toolsv1connect.NewToolServiceClient(conn).Search(ctx, &toolsv1.SearchRequest{Profile: p.profile, Queries: queries})
	}, nil, query)
	var items []toolsFound
	for _, answer := range found.Value.GetAnswers() {
		for _, tool := range answer.GetTools() {
			items = append(items, toolsFound{query: answer.GetQuery(), found: tool})
		}
	}
	ask := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Search the tools"), Value: query, Hint: w.T("read a website, send an email"),
				About: w.T("Say what a tool should do. Separate several capabilities with commas."), Action: w.T("Search"), Close: close,
				Submit: func(_ context.Context, value string) error {
					p.move(toolsAt{tab: toolsSearch, query: strings.TrimSpace(value)})
					return nil
				}})
		})
	}
	page := p.frame
	page.Busy = page.Busy || (found.Loading && found.Ready)
	page.Note = query
	if found.Value.GetTotal() > 0 {
		page.Note = w.T("%s in %s searchable tools", cmp.Or(query, w.T("Nothing searched")), w.Number(found.Value.GetTotal()))
	}
	page.Actions = []kit.Action{{Key: "f", Title: w.T("search"), Run: ask}}
	empty := kit.EmptyProps{Title: w.T("Search the tools"), About: w.T("Find tools by what they do, the way the agent's tool search finds them."),
		Action: &kit.Action{Title: w.T("Search"), Run: ask}}
	if query != "" {
		empty = kit.EmptyProps{Loading: found.Loading && !found.Ready, Problem: found.Problem, Title: w.T("No tool matches"),
			About: w.T("Try other words for what the tool should do."), Action: &kit.Action{Title: w.T("Search again"), Run: ask}}
	}
	return kit.Browse(kit.BrowseProps[toolsFound]{
		Page:  page,
		ID:    "tools-search",
		Items: items,
		Empty: empty,
		Row: func(x toolsFound) kit.Row {
			return kit.Row{Key: x.query + "\x00" + x.found.GetName(), Title: cmp.Or(x.found.GetTitle(), x.found.GetName()), Note: x.found.GetGroup(),
				Plain: true, Group: x.query}
		},
		Detail: func(x toolsFound) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(x.found.GetTitle(), x.found.GetName()), x.found.GetGroup()),
				kit.Facts([]kit.Fact{{Name: w.T("Name"), Value: x.found.GetName(), Code: true}, {Name: w.T("Found by"), Value: x.query}}),
				kit.Part(th, w.T("Description for the model"), kit.Quiet(th, x.found.GetDescription())),
			)
		},
		Actions: func(x toolsFound) []kit.Action {
			return []kit.Action{{Key: "enter", Title: w.T("show"), Main: true,
				Run: func() { p.move(toolsAt{tab: toolsTools, choose: "tool:" + x.found.GetName(), query: query}) }}}
		},
	})
})

// toolsMode says what a tool search mode means, by its value.
func toolsMode(w *lang.Language, mode string) string {
	switch mode {
	case "auto":
		return w.As("state", "automatic")
	case "on":
		return w.T("on")
	case "off":
		return w.T("off")
	}
	return mode
}

// toolsTokens says how many tokens something adds to every request, and returns an empty string for zero.
func toolsTokens(w *lang.Language, tokens int32) string {
	if tokens <= 0 {
		return ""
	}
	return w.T("%s tokens", kit.Short(int64(tokens)))
}

// toolsExact says a number of tokens in full, for a limit the user compares other sizes with, and returns an empty string for zero.
func toolsExact(w *lang.Language, tokens int32) string {
	if tokens <= 0 {
		return ""
	}
	return w.N(tokens, "%s token", "%s tokens", w.Number(tokens))
}

// toolsSlash returns a slash command with its leading slash, and an empty string when command is blank.
func toolsSlash(command string) string {
	if command = strings.TrimSpace(command); command == "" {
		return ""
	}
	return "/" + strings.TrimPrefix(command, "/")
}

// toolsSavedMost is the most bytes of a saved file the reader takes from the server at once.
const toolsSavedMost = 4 << 20

// toolsSavedPixels is the pixel limit for a saved picture the reader decodes.
const toolsSavedPixels = 40_000_000

// toolsSavedProps configure the reader for a file a tool result saved on the server.
type toolsSavedProps struct {
	// session and message are the session and the tool result message (Message.id) that name the file
	session string
	message int64
	// path is the file path, spelled exactly like ToolResult.saved
	path string
	// close closes the dialog
	close func()
}

// toolsFile is the part of a saved file the reader read.
type toolsFile struct {
	// data are the bytes read, from the start of the file
	data []byte
	// size is the size of the whole file, and mime its type
	size int64
	mime string
	// expired says why the file no longer exists, empty while it does
	expired string
}

// toolsSaved reads a file a tool result saved on the server, such as the whole output of a long command or a picture a tool made,
// and shows it: a picture as a picture, and anything else as text.
var toolsSaved = m.Component(func(c *m.Ctx, p toolsSavedProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	file := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (toolsFile, error) {
		stream, err := toolsv1connect.NewToolServiceClient(conn).Saved(ctx, &toolsv1.SavedRequest{SessionId: p.session, Message: p.message,
			Path: p.path, Limit: toolsSavedMost})
		if err != nil {
			return toolsFile{}, err
		}
		defer stream.Close()
		var held toolsFile
		for {
			part, err := stream.Receive()
			if errors.Is(err, io.EOF) {
				return held, nil
			}
			if err != nil {
				return held, err
			}
			if part.GetExpired() != "" {
				held.expired = part.GetExpired()
				return held, nil
			}
			held.data = append(held.data, part.GetData()...)
			held.size, held.mime = part.GetSize(), cmp.Or(held.mime, part.GetMimeType())
			if part.GetDone() {
				return held, nil
			}
		}
	}, nil, p.session, p.message, p.path)
	held := file.Value
	var body m.Node
	switch {
	case !file.Ready && file.Problem == "":
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Reading the file")})
	case file.Problem != "":
		body = m.Text(file.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case held.expired != "":
		body = m.Text(held.expired, m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord))
	case strings.HasPrefix(held.mime, "image/"):
		picture, _, err := pictures.Read(held.data, toolsSavedPixels)
		if err != nil {
			body = m.Text(app.Say(err), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			break
		}
		body = m.ImageView(m.ImageViewProps{Framebuffer: m.FramebufferFromImage(picture), Fit: m.FitContain,
			Style: m.NewStyle().WPct(100).H(max(6, win.H-12))})
	default:
		parts := []m.Node{m.Text(kit.Clean(string(held.data)), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapChar))}
		if held.size > int64(len(held.data)) {
			parts = append(parts, kit.Quiet(th, w.T("This shows the first %s of %s.", w.Size(float64(len(held.data))), w.Size(float64(held.size)))))
		}
		body = m.ScrollView(m.ScrollViewProps{ID: "saved", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-10))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: kit.Tilde(p.path), Width: kit.DialogWidth(win.W, 110), OnClose: p.close}, body)
})
