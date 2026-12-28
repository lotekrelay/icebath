package extensions

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The tabs in the tools view.
const (
	tabTools       = "tools"
	tabSets        = "sets"
	tabPlaces      = "places"
	tabSearch      = "search"
	tabRecorded    = "recorded"
	tabSaved       = "saved"
	tabEnvironment = "environment"
)

// toolsAim is the target that the /tools argument selects.
type toolsAim struct {
	tab  string // Tab to start on
	ref  string // Name of a group, a tool or a place, or a search text
	find bool   // ref is the name of a group or a tool
}

// parseTools reads the /tools argument: a verb and its arguments, or the name of a group or a tool.
func parseTools(arg string) toolsAim {
	verb, rest, _ := strings.Cut(strings.TrimSpace(arg), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(verb) {
	case "", "enable", "disable":
		return toolsAim{tab: tabTools}
	case "list":
		return toolsAim{tab: tabSets}
	case "search":
		return toolsAim{tab: tabSearch, ref: rest}
	case "place":
		name, _, _ := strings.Cut(rest, " ")
		return toolsAim{tab: tabPlaces, ref: name}
	}
	return toolsAim{tab: tabTools, ref: strings.TrimSpace(arg), find: true}
}

// useTools fetches a profile's tools and keeps the server's answer.
func useTools(c *state.Ctx, d desk) kit.Query[*toolsv1.ListResponse] {
	return kit.UseQuery(c, func(ctx context.Context) (*toolsv1.ListResponse, error) {
		return d.tools().List(ctx, &toolsv1.ListRequest{Profile: d.profile})
	}, d.profile)
}

// useChanged returns a function that records a change on this page. The list on the page below reloads when this page closes
// instead of after each change, because the server takes a moment to check every tool.
func useChanged(c *state.Ctx, below func()) func() {
	changed := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		return func() {
			if changed.Current {
				changed.Current = false
				below()
			}
		}
	}, state.OnMount)
	return func() { changed.Current = true }
}

// toolsRoot is the tools view.
var toolsRoot = component.New(func(c *state.Ctx, arg string) element.Node {
	profile, rest := splitProfile(arg)
	d := desk{env: kit.Use(c), profile: profile}
	listed := useTools(c, d)
	return kit.Body(kit.BodyProps{About: d.about(kit.T("The agent works with these tools. Turn off any that it should not use."))},
		kit.Load(listed, func(r *toolsv1.ListResponse) element.Node {
			return toolsParts(toolsProps{desk: d, listed: r, reload: listed.Reload, arg: rest})
		}))
})

type toolsProps struct {
	desk
	listed *toolsv1.ListResponse
	reload func()
	arg    string // The view's argument
}

// toolsParts shows the view's tabs. It mounts after the tools have loaded, so that it can look up its argument in them.
var toolsParts = component.New(func(c *state.Ctx, props toolsProps) element.Node {
	d, r := props.desk, props.listed
	aim := state.UseMemo(c, func() toolsAim { return parseTools(props.arg) }, state.OnMount)
	aimed := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		// The view is shown again after the page it opened closes, and must not open that page a second time.
		if aimed.Current {
			return nil
		}
		aimed.Current = true
		switch {
		case aim.find:
			if g := groupOf(r, aim.ref); g != nil {
				d.env.Push(g.GetTitle(), groupPage(groupProps{desk: d, title: g.GetTitle(), reload: props.reload}))
			} else if t := toolOf(r, aim.ref); t != nil {
				d.env.Push(t.GetTitle(), toolPage(toolProps{desk: d, name: t.GetName(), reload: props.reload}))
			} else {
				d.env.Notify(style.Warning, kit.T("Tool not found"),
					kit.T("No tool or tool group is named \"%s\".", aim.ref))
			}
		case aim.tab == tabPlaces && aim.ref != "":
			for _, p := range r.GetPlaces() {
				if strings.EqualFold(p.GetName(), aim.ref) || strings.EqualFold(p.GetTitle(), aim.ref) {
					d.env.Push(p.GetTitle(), placePage(placeProps{desk: d, name: p.GetName(), reload: props.reload}))
				}
			}
		}
		return nil
	}, state.OnMount)
	words := ""
	if aim.tab == tabSearch {
		words = aim.ref
	}
	return kit.Tabs(aim.tab,
		kit.Tab{ID: tabTools, Label: kit.T("Tools"), Badge: count(len(r.GetTools())), Content: groupsTab(props)},
		kit.Tab{ID: tabSets, Label: kit.T("Toolsets"), Content: setsTab(props)},
		kit.Tab{ID: tabPlaces, Label: kit.T("Places"), Content: placesTab(props)},
		kit.Tab{ID: tabSearch, Label: kit.T("Search"), Content: searchTab(searchProps{desk: d, searching: r.GetSearching(), words: words,
			reload: props.reload})},
		kit.Tab{ID: tabRecorded, Label: kit.T("Recorded"), Content: recordedTab(props)},
		kit.Tab{ID: tabSaved, Label: kit.T("Saved output"), Content: savedTab(d)},
		kit.Tab{ID: tabEnvironment, Label: kit.T("Environment"), Content: environmentTab(d)},
	)
})

// groupOf returns the group with the given title, or nil.
func groupOf(r *toolsv1.ListResponse, title string) *toolsv1.Group {
	for _, g := range r.GetGroups() {
		if strings.EqualFold(g.GetTitle(), title) {
			return g
		}
	}
	return nil
}

// toolOf returns the tool with the given name or title, or nil.
func toolOf(r *toolsv1.ListResponse, name string) *toolsv1.Tool {
	for _, t := range slices.Concat(r.GetTools(), r.GetRecorded()) {
		if strings.EqualFold(t.GetName(), name) || strings.EqualFold(t.GetTitle(), name) {
			return t
		}
	}
	return nil
}

// external reports whether a group is managed somewhere else.
func external(g *toolsv1.Group) bool {
	return g.GetManagement() == toolsv1.GroupManagement_GROUP_MANAGEMENT_EXTERNAL
}

// turnTools turns the tools with the given names on or off, and shows the server's answer in a toast.
func turnTools(d desk, on bool, reload func(), words ...string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		answer, err := d.tools().Turn(ctx, &toolsv1.TurnRequest{Profile: d.profile, Words: words, On: on})
		if err != nil {
			return err
		}
		tone, said := style.Success, answer.GetSaid()
		if len(answer.GetUnknown()) > 0 {
			tone, said = style.Warning, strings.TrimSpace(said+" "+kit.T("Unknown: %s.", list(answer.GetUnknown())))
		}
		title := kit.T("Tools turned on")
		if !on {
			title = kit.T("Tools turned off")
		}
		d.env.Notify(tone, title, said)
		reload()
		return nil
	}
}

// groupLinks returns the actions that open a tool group's management pages: its settings, its slash command's view, and its
// options.
func groupLinks(d desk, g *toolsv1.Group) []kit.Action {
	var out []kit.Action
	link := g.GetLink()
	if link.GetConfigSection() != "" {
		out = append(out, kit.Action{Label: kit.T("Settings: %s", kit.Or(link.GetLabel(), link.GetConfigSection())), Key: "s",
			Do: func() { d.open(kit.SettingsView, link.GetConfigSection()) }})
	}
	if command := link.GetSlashCommand(); command != "" {
		view, rest, _ := strings.Cut(command, " ")
		if _, _, ok := d.env.Find(view, ""); ok && view != kit.SettingsView {
			out = append(out, kit.Action{Label: kit.T("Manage"), Key: "m", Primary: external(g),
				Do: func() { d.open(view, kit.Or(rest, link.GetResourceId())) }})
		} else if !ok {
			out = append(out, kit.Action{Label: kit.T("Run /%s", command), Key: "m", Primary: external(g),
				Do: func() { d.env.RunCommand("/" + command) }})
		}
	}
	for _, s := range g.GetSectionRefs() {
		if s.GetKey() != link.GetConfigSection() {
			out = append(out, kit.Action{Label: kit.T("Settings: %s", kit.Or(s.GetTitle(), s.GetKey())),
				Do: func() { d.open(kit.SettingsView, s.GetKey()) }})
		}
	}
	return out
}

// groupsTab lists the tool groups with their state.
var groupsTab = component.New(func(c *state.Ctx, props toolsProps) element.Node {
	d, r := props.desk, props.listed
	inside := map[string][]string{}
	for _, t := range r.GetTools() {
		inside[t.GetGroup()] = append(inside[t.GetGroup()], t.GetTitle())
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Tools"), Actions: []kit.Action{
		{Label: kit.T("All tools"), Key: "l", Do: func() {
			d.env.Push(kit.T("All tools"),
				groupPage(groupProps{desk: d, reload: props.reload}))
		}},
		{Label: kit.T("Reload"), Key: "r", Do: props.reload},
	}}, kit.Table(kit.TableProps[*toolsv1.Group]{
		Label: kit.T("Tool groups"), Items: r.GetGroups(), Key: (*toolsv1.Group).GetTitle, Filter: true,
		Empty: kit.T("There are no tools."),
		Columns: []kit.Column[*toolsv1.Group]{
			{Title: kit.T("Group"), Width: style.Fr(2), Text: (*toolsv1.Group).GetTitle},
			{Title: kit.T("State"), Width: 14, Text: groupState, Tone: groupTone},
			{Title: kit.T("Note"), Width: style.Fr(2), Text: func(g *toolsv1.Group) string {
				return kit.Or(g.GetNote(),
					g.GetManagedNote())
			}},
			{Title: kit.T("Tools"), Width: style.Fr(3), Quiet: true,
				Text: func(g *toolsv1.Group) string { return list(inside[g.GetTitle()]) }},
		},
		OnOpen: func(g *toolsv1.Group) {
			d.env.Push(g.GetTitle(), groupPage(groupProps{desk: d, title: g.GetTitle(), reload: props.reload}))
		},
		Actions: func(g *toolsv1.Group) []kit.Action {
			return append(groupTurns(d, g, props.reload), groupLinks(d, g)...)
		},
	}))
})

// groupState returns a group's state in the server's words.
func groupState(g *toolsv1.Group) string {
	if external(g) {
		return kit.Or(g.GetManagedState(), g.GetState())
	}
	return g.GetState()
}

// groupTone returns the tone for a group's state.
func groupTone(g *toolsv1.Group) style.Tone {
	switch {
	case len(g.GetBlocked()) > 0:
		return style.Warning
	case g.GetOn() > 0:
		return style.Success
	}
	return style.Neutral
}

// groupTurns returns the actions that turn a whole group on and off. They are hidden for a group that is managed elsewhere.
func groupTurns(d desk, g *toolsv1.Group, reload func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Turn all on"), Key: "n", Hidden: external(g) || g.GetOn() >= g.GetTotal(),
			Run: turnTools(d, true, reload, g.GetTitle())},
		{Label: kit.T("Turn all off"), Key: "f", Hidden: external(g) || g.GetOn() == 0, Run: turnTools(d, false, reload, g.GetTitle())},
	}
}

type groupProps struct {
	desk
	title  string // Group title. Empty means the tools in all groups.
	reload func() // Reloads the list in the view below
}

// groupPage lists the tools in a group or in all groups, and turns them on and off.
var groupPage = component.New(func(c *state.Ctx, props groupProps) element.Node {
	d := props.desk
	listed := useTools(c, d)
	changed := useChanged(c, props.reload)
	reload := func() {
		listed.Reload()
		changed()
	}
	return kit.Load(listed, func(r *toolsv1.ListResponse) element.Node {
		g := groupOf(r, props.title)
		tools := r.GetTools()
		var actions []kit.Action
		var state, blocked element.Node
		if props.title != "" {
			tools = slices.DeleteFunc(slices.Clone(tools), func(t *toolsv1.Tool) bool {
				return !strings.EqualFold(t.GetGroup(),
					props.title)
			})
			actions = append(groupTurns(d, g, reload), groupLinks(d, g)...)
			state = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(props.title),
				kit.Badge(groupState(g), groupTone(g)),
				kit.Quiet(g.GetNote()))
			if n := len(g.GetBlocked()); n > 0 {
				why := make([]string, 0, n)
				for _, b := range g.GetBlocked() {
					why = append(why, b.GetTool()+": "+b.GetWhy())
				}
				blocked = kit.Banner(style.Warning, strings.Join(why[:min(n, 3)], "\n"))
			}
		}
		managed := strings.TrimSpace(g.GetManagedNote())
		if managed == "" && external(g) {
			managed = g.GetLink().GetGuidance()
		}
		return kit.Body(kit.BodyProps{Group: kit.T("This group"), Actions: append(actions,
			kit.Action{Label: kit.T("Reload"), Key: "r", Do: listed.Reload})},
			state, banner(style.Primary, managed), blocked,
			kit.Table(kit.TableProps[*toolsv1.Tool]{
				Label: kit.T("Tools"), Items: tools, Key: (*toolsv1.Tool).GetName, Filter: len(tools) > 8,
				Empty: kit.T("This group does not have any tools right now."),
				Columns: []kit.Column[*toolsv1.Tool]{
					{Title: kit.T("State"), Width: 11, Text: func(t *toolsv1.Tool) string { words, _ := toolWords(t); return words },
						Tone: func(t *toolsv1.Tool) style.Tone { _, tone := toolWords(t); return tone }},
					{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*toolsv1.Tool).GetTitle},
					{Title: kit.T("Description"), Width: style.Fr(4), Quiet: true,
						Text: func(t *toolsv1.Tool) string { return kit.Or(t.GetLacks(), t.GetAbout()) }},
					{Title: kit.T("Tokens"), Width: 9, Align: style.End,
						Text: func(t *toolsv1.Tool) string { return kit.Number(t.GetTokens()) }},
				},
				OnOpen: func(t *toolsv1.Tool) {
					d.env.Push(t.GetTitle(), toolPage(toolProps{desk: d, name: t.GetName(), reload: reload}))
				},
				Actions: func(t *toolsv1.Tool) []kit.Action { return toolActions(d, r, t, reload) },
			}))
	})
})

// toolWords returns a tool's state in words, and its tone.
func toolWords(t *toolsv1.Tool) (string, style.Tone) {
	switch {
	case t.GetDisabled():
		return kit.T("Off"), style.Neutral
	case !t.GetAvailable():
		return kit.T("Cannot run"), style.Warning
	}
	return kit.T("On"), style.Success
}

// toolActions returns the actions that turn a tool on and off. They are hidden for a tool in a group that is managed elsewhere.
func toolActions(d desk, r *toolsv1.ListResponse, t *toolsv1.Tool, reload func()) []kit.Action {
	elsewhere := external(groupOf(r, t.GetGroup()))
	return []kit.Action{
		{Label: kit.T("Turn on"), Key: "t", Primary: true, Hidden: elsewhere || !t.GetDisabled(),
			Run: turnTools(d, true, reload, t.GetName())},
		{Label: kit.T("Turn off"), Key: "t", Hidden: elsewhere || t.GetDisabled(), Run: turnTools(d, false, reload, t.GetName())},
	}
}

type toolProps struct {
	desk
	name   string
	reload func() // Reloads the list in the view below
}

// toolPage shows a tool's details: its purpose, the reason it cannot run, and its description for the model.
var toolPage = component.New(func(c *state.Ctx, props toolProps) element.Node {
	d := props.desk
	listed := useTools(c, d)
	changed := useChanged(c, props.reload)
	return kit.Load(listed, func(r *toolsv1.ListResponse) element.Node {
		t := toolOf(r, props.name)
		if t == nil {
			return kit.Empty(kit.T("This tool no longer exists."))
		}
		recorded := slices.ContainsFunc(r.GetRecorded(), func(one *toolsv1.Tool) bool { return one.GetName() == t.GetName() })
		words, tone := toolWords(t)
		var actions []kit.Action
		if recorded {
			words, tone = kit.T("Recorded"), style.Neutral
		} else {
			actions = toolActions(d, r, t, func() {
				listed.Reload()
				changed()
			})
		}
		show := t.GetDisplay()
		var says, returns element.Node
		if t.GetDescription() != "" {
			says = component.Markdown(component.MarkdownProps{Content: t.GetDescription()})
		}
		if show.GetReturns() != nil {
			returns = component.CodeBlock(component.CodeBlockProps{Code: indented(kit.JSON(show.GetReturns())), Language: "json"})
		}
		tokens := ""
		if t.GetTokens() > 0 {
			tokens = kit.N(t.GetTokens(), "About %s token per request", "About %s tokens per request", kit.Number(t.GetTokens()))
		}
		return kit.Body(kit.BodyProps{Group: kit.T("This tool"), Actions: actions},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(t.GetTitle()), kit.Badge(words, tone)),
			scroll(banner(style.Warning, t.GetLacks()), component.Text(t.GetAbout()),
				kit.Facts(
					kit.Fact{Label: kit.T("Name"), Value: t.GetName()},
					kit.Fact{Label: kit.T("Group"), Value: t.GetGroup()},
					kit.Fact{Label: kit.T("Toolset"), Value: t.GetToolset()},
					kit.Fact{Label: kit.T("Cost"), Value: tokens},
					kit.Fact{Label: kit.T("Loaded through search"), Value: t.GetSearch()},
					kit.Fact{Label: kit.T("Call icon"), Value: kit.Enum(show.GetIcon())},
					kit.Fact{Label: kit.T("Result view"), Value: kit.Enum(show.GetViewKind())},
					kit.Fact{Label: kit.T("Result format"), Value: show.GetViewHint()},
					kit.Fact{Label: kit.T("Main argument"), Value: show.GetSubjectArg()},
					kit.Fact{Label: kit.T("Line argument"), Value: show.GetLineArg()},
					kit.Fact{Label: kit.T("Only the latest result counts"), Value: yes(show.GetLatestOnly())},
					kit.Fact{Label: kit.T("Updates the task list"), Value: yes(show.GetCarriesTasks())},
				),
				sectionOf(kit.T("Description for the model"), says),
				sectionOf(kit.T("Return value"), returns)))
	})
})

// indented returns JSON indented over several lines, and any other text unchanged.
func indented(raw string) string {
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return raw
	}
	out, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return raw
	}
	return string(out)
}

// recordedTab lists the tools that agent programs run on their own.
var recordedTab = component.New(func(c *state.Ctx, props toolsProps) element.Node {
	d := props.desk
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("Agent programs that icebath runs use these tools on their own. They appear in a session's history, and icebath " +
			"does not offer them to models.")},
		kit.Table(kit.TableProps[*toolsv1.Tool]{
			Label: kit.T("Recorded tools"), Items: props.listed.GetRecorded(), Key: (*toolsv1.Tool).GetName,
			Filter: len(props.listed.GetRecorded()) > 8,
			Empty:  kit.T("No agent program has its own tools."),
			Columns: []kit.Column[*toolsv1.Tool]{
				{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*toolsv1.Tool).GetTitle},
				{Title: kit.T("Group"), Width: style.Fr(1), Text: (*toolsv1.Tool).GetGroup},
				{Title: kit.T("Description"), Width: style.Fr(4), Quiet: true, Text: (*toolsv1.Tool).GetAbout},
			},
			OnOpen: func(t *toolsv1.Tool) {
				d.env.Push(t.GetTitle(), toolPage(toolProps{desk: d, name: t.GetName(), reload: props.reload}))
			},
		}))
})
