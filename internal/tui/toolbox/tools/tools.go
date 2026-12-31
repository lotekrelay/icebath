// Package tools is the Tools page of the Toolbox: which tools the agent has in this profile, why one is missing, what each costs, where each
// place gets its tools, and what the agent's own tool search finds.
package tools

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often the page reads the tools again. No stream sends them, and a server that connects brings its own.
const readEvery = 5 * time.Second

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "tools", Title: "Tools", Aliases: []string{"toolsets", "capabilities", "tool search"},
		Targets: []string{"tools.places"},
		Areas:   []string{"tools", "auxiliary.vision", "auxiliary.video"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

// wanted reads what the page was opened for, the settings of the places or the words of /tools: the part they lead to, and what they name there.
func wanted(v shell.Visit) (part, name string) {
	argument := v.Argument
	if v.Target == "tools.places" {
		return "places", strings.TrimSpace(argument)
	}
	verb, rest, _ := strings.Cut(strings.TrimSpace(argument), " ")
	switch verb {
	case "place":
		name, _, _ = strings.Cut(strings.TrimSpace(rest), " ")
		return "places", name
	case "search":
		return "search", strings.TrimSpace(rest)
	case "list", "enable", "disable":
		return "tools", ""
	}
	return "tools", strings.TrimSpace(argument)
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at := kit.UseTabs(c, v, "tools", func(v shell.Visit) string { part, _ := wanted(v); return part })
	to := func(part string) shell.Visit {
		if here, name := wanted(v); here == part {
			v.Argument = name
		} else {
			v.Argument = ""
		}
		return v
	}
	here := state.Use(c, ui.Here)
	found, find := state.UseState(c, shell.Visit{})
	first := to("tools")
	if found.Seq > v.Seq {
		first = found
	}
	return ui.Parts("Tools", at,
		ui.Part{ID: "tools", Label: "Tools", Content: kit.Tab("tools", toolList(first))},
		ui.Part{ID: "sets", Label: "Toolsets", Content: kit.Tab("sets", setList())},
		ui.Part{ID: "places", Label: "Places", Content: kit.Tab("places", placeList(to("places")))},
		ui.Part{ID: "search", Label: "Search", Content: kit.Tab("search", searching(searchProps{visit: to("search"), open: func(tool string) {
			here.Come()
			find(shell.Visit{Argument: tool, Seq: max(found.Seq, v.Seq) + 1})
			at.Set("tools")
		}}))},
		settingsform.Part("tools", v))
})

// useTools is a hook that reads the tools, toolsets and places of the profile and keeps them up to date.
func useTools(c *state.Ctx) link.Data[*toolsv1.ListResponse] {
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (*toolsv1.ListResponse, error) {
		return toolsv1connect.NewToolServiceClient(conn).List(ctx, &toolsv1.ListRequest{})
	})
	state.UseInterval(c, readEvery, all.Reload)
	return all
}

// turning turns a tool, a group or a toolset on or off.
type turning struct {
	word string
	on   bool
}

func useTurn(c *state.Ctx, done func()) link.Doing[turning, struct{}] {
	return link.Do(c, link.Act[turning]{Name: "Turn tools on or off", Done: func(turning, link.Outcome) { done() },
		Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
			turned, err := toolsv1connect.NewToolServiceClient(conn).Turn(ctx, &toolsv1.TurnRequest{Words: []string{t.word}, On: t.on})
			out := link.Outcome{Said: kit.Plain(turned.GetSaid())}
			if len(turned.GetTurned()) == 0 {
				out.Tone, out.Said = link.Broke, cmp.Or(out.Said, "Nothing changed. The server knows no tool named "+kit.Plain(t.word)+".")
			}
			return out, err
		}})
}

// entry is a row of the tools: a tool, or a group that has none to show.
type entry struct {
	tool  *toolsv1.Tool
	group *toolsv1.Group
}

func (e entry) key() string {
	if e.tool != nil {
		return "tool:" + e.tool.GetName()
	}
	return "group:" + e.group.GetTitle()
}

func (e entry) name() string {
	if e.tool != nil {
		return cmp.Or(e.tool.GetTitle(), e.tool.GetName())
	}
	return e.group.GetTitle()
}

const (
	unready = "On, needs setting up"
	bare    = "Groups with no tool to show"
)

// waits reports whether a tool is on and lacks something it needs to run.
func (e entry) waits() bool { return e.tool != nil && !e.tool.GetDisabled() && !e.tool.GetAvailable() }

// entries puts the tools of the agent first, by group and with those that are off among them, then the tools that wait for something to be set
// up, then the groups without a tool, such as an MCP server that is not connected.
func entries(all *toolsv1.ListResponse) []entry {
	groups := map[string]*toolsv1.Group{}
	for _, g := range all.GetGroups() {
		groups[g.GetTitle()] = g
	}
	var stuck, rest []entry
	shown := map[string]bool{}
	for _, t := range all.GetTools() {
		shown[t.GetGroup()] = true
		if e := (entry{t, groups[t.GetGroup()]}); e.waits() {
			stuck = append(stuck, e)
		} else {
			rest = append(rest, e)
		}
	}
	rest = append(rest, stuck...)
	for _, g := range all.GetGroups() {
		if !shown[g.GetTitle()] {
			rest = append(rest, entry{group: g})
		}
	}
	return rest
}

func stands(e entry) ui.State {
	if e.tool == nil || e.tool.GetDisabled() || !e.tool.GetAvailable() {
		return ui.Off
	}
	return ui.Good
}

func row(words *lang.Language, e entry) ui.Row {
	r := ui.Row{State: stands(e), Name: kit.Plain(e.name())}
	switch {
	case e.tool == nil:
		r.About, r.Status = kit.Plain(cmp.Or(e.group.GetManagedNote(), e.group.GetNote())), cmp.Or(e.group.GetManagedState(), e.group.GetState())
	case e.tool.GetDisabled():
		r.About, r.Status = kit.Plain(e.tool.GetAbout()), "Off"
	case !e.tool.GetAvailable():
		r.About, r.Status = kit.Plain(e.tool.GetLacks()), "Not set up"
	default:
		r.About, r.Status = kit.Plain(e.tool.GetAbout()), "On"
		if cost := tokens(words, e.tool.GetTokens()); cost != "" {
			r.Status += ", " + cost
		}
	}
	return r
}

// tokens writes a count of tokens.
func tokens(words *lang.Language, n int32) string {
	if n == 0 {
		return ""
	}
	return "~" + words.Number(n) + " tokens"
}

// outside returns the command that leads to where a group is managed, and false for a group whose tools are turned on and off here.
func outside(nav shell.Nav, g *toolsv1.Group) (ui.Command, bool) {
	to := g.GetLink()
	if to == nil {
		return ui.Command{}, false
	}
	target, _, _ := strings.Cut(to.GetSlashCommand(), " ")
	_, page := nav.Registry().Target(target)
	_, area := nav.Registry().Area(to.GetConfigSection())
	if !(page && target != "") && !area {
		return ui.Command{}, false
	}
	label := "Open its settings"
	if page && target != "" {
		label = "Open its page"
	}
	return ui.Can(label, "m", func() {
		if page && target != "" {
			nav.Open(target, to.GetResourceId())
			return
		}
		nav.Setting(to.GetConfigSection())
	}), true
}

var toolList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	all := useTools(c)
	turn := useTurn(c, all.Reload)
	reload := all.Reload
	now, ready := all.Value()
	items := entries(now)
	kit.UseAim(c, v, ready, func(words string) (string, string) {
		words = strings.ToLower(words)
		for _, same := range []func(e entry) string{func(e entry) string { return e.tool.GetName() }, entry.name, func(e entry) string { return e.group.GetTitle() }} {
			if at := slices.IndexFunc(items, func(e entry) bool { return strings.ToLower(same(e)) == words }); at >= 0 {
				return items[at].key(), kit.Plain(items[at].name())
			}
		}
		return "", ""
	})
	return ui.Show(all, func(all *toolsv1.ListResponse) element.Node {
		return ui.Page([]element.Node{total(words, all)}, problems(all.GetProblems()), ui.Browse(ui.Browser[entry]{Label: "Tools", Items: items, Key: entry.key,
			Row:  func(e entry) ui.Row { return row(words, e) },
			Text: func(e entry) string { return e.tool.GetName() + " " + e.tool.GetToolset() + " " + e.group.GetTitle() },
			Group: func(e entry) string {
				switch {
				case e.tool == nil:
					return bare
				case e.waits():
					return unready
				}
				return kit.Plain(cmp.Or(e.tool.GetGroup(), "Other")) + ", " + strings.ToLower(e.group.GetState())
			},
			Commands: func(e entry) []ui.Command { return commands(nav, turn, e) },
			Detail:   func(e entry) element.Node { return toolDetail(words, e) },
			Empty:    ui.Empty("No tools", "The server lists no tool for this profile.", ui.Can("Read them again", "r", reload))}))
	})
})

// commands returns what can be done with a tool and its group.
func commands(nav shell.Nav, turn link.Doing[turning, struct{}], e entry) []ui.Command {
	manage, elsewhere := outside(nav, e.group)
	if e.group.GetManagement() == toolsv1.GroupManagement_GROUP_MANAGEMENT_EXTERNAL {
		if elsewhere {
			return []ui.Command{manage}
		}
		return nil
	}
	var all []ui.Command
	if e.tool != nil {
		if e.tool.GetDisabled() {
			all = append(all, ui.Do("Turn on", "o", turn, turning{e.tool.GetName(), true}))
		} else {
			all = append(all, ui.Do("Turn off", "o", turn, turning{e.tool.GetName(), false}))
		}
	}
	if g := e.group; g.GetTotal() > 1 || e.tool == nil && g.GetTotal() > 0 {
		title := kit.Plain(g.GetTitle())
		if g.GetOn() < g.GetTotal() {
			all = append(all, ui.Do("All of "+title+" on", "g", turn, turning{g.GetTitle(), true}))
		}
		if g.GetOn() > 0 {
			all = append(all, ui.Do("All of "+title+" off", "shift+g", turn, turning{g.GetTitle(), false}))
		}
	}
	if elsewhere {
		all = append(all, manage)
	}
	return all
}

// total says how many tools are on and what they add to every request.
func total(words *lang.Language, all *toolsv1.ListResponse) element.Node {
	on, cost := 0, int32(0)
	for _, t := range all.GetTools() {
		if t.GetAvailable() && !t.GetDisabled() {
			if on++; t.GetSearch() == "" || !all.GetSearching().GetOn() {
				cost += t.GetTokens()
			}
		}
	}
	return ui.Quiet(words.Number(on) + " of " + words.Number(len(all.GetTools())) + " tools can run, about " + words.Number(cost) + " tokens in a request")
}

// problems shows what is wrong with the toolsets.
func problems(all []string) element.Node {
	if len(all) == 0 {
		return nil
	}
	return ui.Status(ui.Failed, strings.Join(kit.Plains(all), "\n"))
}

func toolDetail(words *lang.Language, e entry) element.Node {
	var facts kit.Facts
	if t := e.tool; t != nil {
		if !t.GetAvailable() && !t.GetDisabled() {
			facts.Mark(ui.Off, "What it needs", t.GetLacks())
		}
		facts.Add("What it does", kit.Plain(t.GetAbout()))
		if t.GetDisabled() {
			facts.Mark(ui.Off, "Once it is on, it needs", t.GetLacks())
		}
		facts.Add("Cost", tokens(words, t.GetTokens()), "Added to every request that has the tool.")
		facts.Add("Found by tool search", kit.Plain(t.GetSearch()))
		facts.Add("Name", kit.Plain(t.GetName()))
		facts.Add("Toolset", kit.Plain(t.GetToolset()))
	}
	if g := e.group; g != nil {
		part := g.GetManagedState()
		if e.tool == nil || g.GetOn() > 0 && g.GetOn() < g.GetTotal() {
			part = cmp.Or(part, g.GetState()) // All of it on or off is what the tool says already.
		}
		facts.Add("Group", g.GetTitle(), part, g.GetNote())
		facts.Add("Managed elsewhere", kit.Plain(g.GetManagedNote()), kit.Plain(g.GetLink().GetGuidance()))
		for _, b := range g.GetBlocked() {
			if e.tool == nil {
				facts.Mark(ui.Attention, kit.Plain(b.GetTool()), kit.Plain(b.GetWhy()))
			}
		}
	}
	var told element.Node
	if text := e.tool.GetDescription(); text != "" {
		told = kit.Section("What the model is told", component.Text(kit.Plain(text), ui.Prose))
	}
	var set element.Node
	if e.waits() {
		set = kit.Named(e.tool.GetLacks(), "s")
	}
	return kit.Stack(set, ui.Sheet(facts...), told)
}

// setList shows the toolsets: what each holds, and whether the profile has all of it.
var setList = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	all := useTools(c)
	turn := useTurn(c, all.Reload)
	return ui.Show(all, func(all *toolsv1.ListResponse) element.Node {
		sets := slices.Clone(all.GetSets())
		slices.SortStableFunc(sets, func(a, b *toolsv1.Set) int {
			return cmp.Compare(min(len(b.GetProblems()), 1), min(len(a.GetProblems()), 1))
		})
		titles, runs, lacks := titled(all), map[string]bool{}, map[string]string{}
		for _, t := range all.GetTools() {
			runs[t.GetName()], lacks[t.GetName()] = t.GetAvailable() && !t.GetDisabled(), t.GetLacks()
		}
		same := map[string]int{}
		for _, s := range sets {
			same[s.GetTitle()]++
		}
		return ui.Browse(ui.Browser[*toolsv1.Set]{Label: "Toolsets", Items: sets, Key: (*toolsv1.Set).GetName,
			Row: func(s *toolsv1.Set) ui.Row {
				at, word := setStands(words, s, runs)
				name := cmp.Or(s.GetTitle(), s.GetName())
				if same[s.GetTitle()] > 1 && name != s.GetName() {
					name += " (" + s.GetName() + ")"
				}
				return ui.Row{State: at, Name: kit.Plain(name), About: kit.Plain(s.GetAbout()), Status: word}
			},
			Text: func(s *toolsv1.Set) string { return s.GetName() + " " + strings.Join(s.GetTools(), " ") },
			Commands: func(s *toolsv1.Set) []ui.Command {
				var turns []ui.Command
				if len(s.GetDisabled()) > 0 {
					turns = append(turns, ui.Do("Turn on", "o", turn, turning{s.GetName(), true}))
				}
				if len(s.GetDisabled()) < len(s.GetTools()) {
					turns = append(turns, ui.Do("Turn off", "f", turn, turning{s.GetName(), false}))
				}
				return turns
			},
			Detail: func(s *toolsv1.Set) element.Node {
				var facts kit.Facts
				facts.Add("What it holds", kit.Plain(s.GetAbout()))
				facts.Add("Name", kit.Plain(s.GetName()))
				facts.Add("Cost", tokens(words, s.GetTokens()))
				if s.GetOff() {
					facts.Mark(ui.Off, "In a chat", "Left out until you turn it on for a place")
				}
				if s.GetOwn() {
					facts.Add("Made by", "You, in the settings")
				}
				if s.GetLoose() {
					facts.Add("Reaches", "Every place that takes the tools of extensions and MCP servers")
				}
				facts.Add("Holds the sets", strings.Join(kit.Plains(s.GetMembers()), ", "))
				var in []string
				for _, p := range all.GetPlaces() {
					if len(s.GetTools()) > 0 && slices.ContainsFunc(p.GetTools(), func(r *toolsv1.Reached) bool { return slices.Contains(s.GetTools(), r.GetTool()) }) {
						in = append(in, kit.Plain(p.GetTitle()))
					}
				}
				facts.Add("Places with tools of it", strings.Join(in, ", "))
				rows := make([]ui.Fact, 0, len(s.GetTools()))
				for _, name := range s.GetTools() {
					f := ui.Fact{Label: kit.Plain(name), Value: kit.Plain(titles[name]), State: ui.Good}
					if slices.Contains(s.GetDisabled(), name) {
						f.State, f.Value = ui.Off, f.Value+", off"
					} else if !runs[name] {
						f.State, f.Notes = ui.Off, []string{kit.Plain(lacks[name])}
					}
					rows = append(rows, f)
				}
				return kit.Stack(problems(s.GetProblems()), ui.Sheet(facts...), kit.Section("Tools", ui.Sheet(rows...)))
			}})
	})
})

// setStands says whether the profile has the tools of a toolset turned on, and whether they can run.
func setStands(words *lang.Language, s *toolsv1.Set, runs map[string]bool) (ui.State, string) {
	off, all, can := len(s.GetDisabled()), len(s.GetTools()), 0
	for _, name := range s.GetTools() {
		if runs[name] {
			can++
		}
	}
	switch {
	case len(s.GetProblems()) > 0:
		return ui.Failed, "Has a problem"
	case all == 0:
		return ui.Off, "No tools"
	case off == all:
		return ui.Off, "Off"
	case off > 0:
		return ui.Good, words.Number(all-off) + " of " + words.Number(all) + " on"
	case can == 0:
		return ui.Off, "Not set up"
	case can < all:
		return ui.Good, words.Number(can) + " of " + words.Number(all) + " can run"
	}
	return ui.Good, "On"
}

// titled returns the title of each tool by its name.
func titled(all *toolsv1.ListResponse) map[string]string {
	titles := make(map[string]string, len(all.GetTools()))
	for _, t := range all.GetTools() {
		titles[t.GetName()] = t.GetTitle()
	}
	return titles
}

// arranging is a change of where a place gets its tools.
type arranging struct {
	place, title string
	does         string // One of the verbs below.
	what         string
}

const (
	give    = "give"
	take    = "take"
	base    = "base"
	restore = "restore"
)

func (a arranging) request() *toolsv1.ArrangeRequest {
	r := &toolsv1.ArrangeRequest{Place: a.place}
	switch a.does {
	case give, take:
		r.Turn, r.On = []string{a.what}, a.does == give
	case base:
		r.Base = proto.String(a.what)
	case restore:
		r.Reset_ = true
	}
	return r
}

// placeList shows where a session gets its tools in each place, such as a chat app or a schedule.
var placeList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words := link.Words(c)
	all := useTools(c)
	form, open := state.UseState(c, arranging{})
	arrange := link.Do(c, link.Act[arranging]{Name: "Change the tools of a place", Done: func(arranging, link.Outcome) { all.Reload() },
		Ask: func(a arranging) *link.Question {
			if a.does != restore {
				return nil
			}
			return &link.Question{Title: "Put " + a.title + " back to its default toolsets?", Text: "What you turned on and off for this place, and the toolset you chose for it, are forgotten.", Yes: "Put back", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, a arranging) (link.Outcome, error) {
			done, err := toolsv1connect.NewToolServiceClient(conn).Arrange(ctx, a.request())
			return link.Did(kit.Plain(done.GetSaid())), err
		}})
	tell := kit.UseTell(c)
	now, ready := all.Value()
	kit.UseAim(c, v, ready, func(words string) (string, string) {
		for _, p := range now.GetPlaces() {
			if strings.EqualFold(p.GetName(), words) || strings.EqualFold(p.GetTitle(), words) {
				return p.GetName(), kit.Plain(p.GetTitle())
			}
		}
		return "", ""
	})
	var dialog element.Node
	if form.does != "" {
		dialog = kit.Ask(kit.AskProps[string]{Title: map[string]string{give: "Give " + form.title + " more tools", take: "Take tools from " + form.title, base: "Where " + form.title + " starts from"}[form.does],
			About: map[string]string{give: "A toolset or a single tool that sessions in this place get as well.", take: "A toolset or a single tool that sessions in this place go without.",
				base: "The toolset that sessions in this place start with. What you turned on and off for the place stays."}[form.does],
			Yes: map[string]string{give: "Give", take: "Take away", base: "Use it"}[form.does], Shut: func() { open(arranging{}) },
			Send: func(ctx context.Context, what string) error {
				a := form
				a.what = what
				err := arrange.Submit(ctx, a)
				if err == nil {
					tell("Tools of "+form.title, link.Did(form.title+" changed. New sessions there have it."))
				}
				return err
			},
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Choose("Tools", "", value, nil, choices(now, form)...)
			}})
	}
	return element.Fragment(ui.Show(all, func(all *toolsv1.ListResponse) element.Node {
		places := slices.Clone(all.GetPlaces())
		slices.SortStableFunc(places, func(a, b *toolsv1.Place) int {
			return cmp.Compare(min(len(b.GetProblems()), 1), min(len(a.GetProblems()), 1))
		})
		return ui.Browse(ui.Browser[*toolsv1.Place]{Label: "Places", Items: places, Key: (*toolsv1.Place).GetName,
			Row: func(p *toolsv1.Place) ui.Row {
				r := ui.Row{State: ui.Good, Name: kit.Plain(p.GetTitle()), About: kit.Plain(p.GetAbout()), Status: words.Number(len(p.GetTools())) + " tools, " + tokens(words, p.GetTokens())}
				if len(p.GetProblems()) > 0 {
					r.State, r.Status = ui.Failed, "Has a problem"
				} else if len(p.GetTools()) == 0 {
					r.State, r.Status = ui.Off, "No tools"
				}
				return r
			},
			Text: (*toolsv1.Place).GetName,
			Commands: func(p *toolsv1.Place) []ui.Command {
				at := arranging{place: p.GetName(), title: kit.Plain(p.GetTitle())}
				does := func(what string) func() { return func() { a := at; a.does = what; open(a) } }
				all := []ui.Command{ui.Can("Give it tools", "g", does(give)), ui.Can("Take tools away", "t", does(take)), ui.Can("Start from another set", "b", does(base))}
				if changed(p) {
					a := at
					a.does = restore
					all = append(all, ui.Do("Back to the default", "r", arrange, a))
				}
				return all
			},
			Detail: func(p *toolsv1.Place) element.Node { return placeDetail(placeProps{place: p, titles: titled(all)}) }})
	}), dialog)
})

func changed(p *toolsv1.Place) bool {
	return len(p.GetOn()) > 0 || len(p.GetOff()) > 0 || p.GetBase() != p.GetBundle()
}

// choices returns what a place can get, lose or start from.
func choices(all *toolsv1.ListResponse, a arranging) []component.Choice[string] {
	var held map[string]bool
	for _, p := range all.GetPlaces() {
		if p.GetName() == a.place {
			held = map[string]bool{}
			for _, r := range p.GetTools() {
				held[r.GetTool()] = true
			}
		}
	}
	var options []component.Choice[string]
	known := map[string]bool{}
	add := func(group, name, title, about string, tools []string) {
		has := 0
		for _, t := range tools {
			if held[t] {
				has++
			}
		}
		if known[name] || a.does == give && len(tools) > 0 && has == len(tools) || a.does == take && has == 0 {
			return
		}
		known[name] = true
		o := kit.Option(name, kit.Plain(cmp.Or(title, name)), kit.Plain(about))
		o.Group, o.Keywords = group, []string{name}
		options = append(options, o)
	}
	for _, s := range all.GetSets() {
		add("Toolsets", s.GetName(), s.GetTitle(), s.GetAbout(), s.GetTools())
	}
	if a.does != base {
		for _, t := range all.GetTools() {
			add("Tools", t.GetName(), t.GetTitle(), t.GetAbout(), []string{t.GetName()})
		}
	}
	return options
}

type placeProps struct {
	place  *toolsv1.Place
	titles map[string]string
}

// placeDetail shows how a place comes to its tools, and which of them a new session there is offered.
var placeDetail = component.New(func(c *state.Ctx, p placeProps) element.Node {
	words, name := link.Words(c), p.place.GetName()
	offered := link.Load(c, func(ctx context.Context, conn link.Conn) (map[string]bool, error) {
		all, err := toolsv1connect.NewToolServiceClient(conn).List(ctx, &toolsv1.ListRequest{Place: &name})
		has := make(map[string]bool, len(all.GetOffered()))
		for _, tool := range all.GetOffered() {
			has[tool] = true
		}
		return has, err
	}, name)
	state.UseInterval(c, readEvery, offered.Reload)
	var facts kit.Facts
	facts.Add("Which sessions", kit.Plain(p.place.GetAbout()))
	from := ""
	if p.place.GetBase() != p.place.GetBundle() {
		from = "You chose it. The default is " + kit.Plain(p.place.GetBundle()) + "."
	}
	facts.Add("Starts from", kit.Plain(p.place.GetBase()), from)
	facts.Add("Always has", strings.Join(kit.Plains(p.place.GetAdds()), ", "))
	facts.Add("Never has", strings.Join(kit.Plains(p.place.GetLeaves()), ", "))
	facts.Mark(ui.Good, "You turned on", strings.Join(kit.Plains(p.place.GetOn()), ", "))
	facts.Mark(ui.Off, "You turned off", strings.Join(kit.Plains(p.place.GetOff()), ", "))
	if p.place.GetOpen() {
		facts.Add("Extensions and MCP servers", "Their tools come along by themselves")
	}
	facts.Add("Cost", tokens(words, p.place.GetTokens()), "Added to every request.")
	return kit.Stack(problems(p.place.GetProblems()), ui.Sheet(facts...), kit.Section("Tools a new session gets",
		ui.Show(offered, func(has map[string]bool) element.Node {
			rows := make([]ui.Fact, 0, len(p.place.GetTools()))
			for _, r := range p.place.GetTools() {
				f := ui.Fact{Label: kit.Plain(cmp.Or(p.titles[r.GetTool()], r.GetTool())), Value: kit.Plain(r.GetFrom()), State: ui.Good}
				if !has[r.GetTool()] {
					f.State, f.Notes = ui.Off, []string{"Not offered: it is off in this profile, or it cannot run."}
				}
				rows = append(rows, f)
			}
			slices.SortStableFunc(rows, func(a, b ui.Fact) int { return cmp.Compare(len(a.Notes), len(b.Notes)) }) // What it gets comes first.
			return ui.Sheet(rows...)
		})))
})
