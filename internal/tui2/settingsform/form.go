package settingsform

import (
	"cmp"
	"context"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// beside is the width from which a setting stands beside the list. A narrower window opens it as a page of its own.
const beside = 96

// typing is how long a form waits for more typing before it asks the server.
const typing = 200 * time.Millisecond

// What a form has open in the page's history starts with one of these, so a form never takes an item of another tab for its own.
const (
	openEntry   = "entry "   // The fields of an entry of a table.
	openSetting = "setting " // One setting, in a narrow window.
)

// where splits what is open into the key it is about, and that key again when it is one setting. Both are empty for the page itself.
func where(item string) (at, single string) {
	if key, ok := strings.CutPrefix(item, openSetting); ok {
		return key, key
	}
	key, _ := strings.CutPrefix(item, openEntry)
	if key == item {
		return "", ""
	}
	return key, ""
}

type formProps struct {
	page   string
	visit  shell.Visit
	beyond bool // The search also finds the settings of other pages.
}

// listing is every setting of the profile, with the declared fields of each table entry.
type listing struct {
	*configv1.ListResponse
	saves int // How many saves the server had taken when it was asked, so an older listing never hides a newer save.
}

// useSchema is a hook that reads the settings and keeps them current: it reads them again after each save and each time anyone changes one
// of those that belong. It returns what the server listed with what the saves since read back.
func useSchema(c *state.Ctx, belongs func(*configv1.Setting) bool) (link.Data[listing], *schema, book, error) {
	store := useNotes(c)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (listing, error) {
		saves := store.Get().saves
		all, err := configv1connect.NewConfigServiceClient(conn).List(ctx, &configv1.ListRequest{Entries: true})
		return listing{all, saves}, err
	})
	b := useBook(c, store, list.Reload)
	value, has := list.Value()
	fresh := state.Use(c, state.Select(b.Store, func(n notes) map[string]*configv1.Setting { return n.fresh }))
	s := state.UseMemo(c, func() *schema {
		if !has {
			return nil
		}
		return read(renewed(value.ListResponse, fresh))
	}, state.On(value.ListResponse, has, mark(fresh)))
	state.UseEffect(c, func() state.Cleanup {
		b.Update(func(n notes) notes {
			if n.saves == value.saves {
				n.fresh = nil
			}
			return n
		})
		return nil
	}, state.On(value.ListResponse))

	keys := state.UseMemo(c, func() []string {
		var keys []string
		for _, x := range value.GetSettings() {
			if x.GetEntryOf() == "" && !x.GetInternal() && belongs(x) {
				keys = append(keys, x.GetKey())
			}
		}
		return keys
	}, state.On(value.ListResponse))
	watched := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		told := 0
		return w.FollowSettings(ctx, "", keys, func([]icebath.Change) {
			told++
			emit(told)
		}, opts)
	}, digest(keys))
	told, _ := watched.Value()
	state.UseEffect(c, func() state.Cleanup {
		if told > 0 {
			list.Reload()
		}
		return nil
	}, state.On(told))
	var stale error
	if watched.Phase() == link.Broken || watched.Phase() == link.Ended && len(keys) > 0 {
		stale = watched.Err()
	}
	return list, s, b, stale
}

// renewed returns the listing with the settings of fresh in place of its own.
func renewed(list *configv1.ListResponse, fresh map[string]*configv1.Setting) *configv1.ListResponse {
	if len(fresh) == 0 {
		return list
	}
	next := &configv1.ListResponse{Sections: list.GetSections(), Profile: list.GetProfile(), Groups: list.GetGroups(), Mask: list.GetMask(), Scopes: list.GetScopes()}
	for _, x := range list.GetSettings() {
		if newer := fresh[x.GetKey()]; newer != nil {
			x = newer
		}
		next.Settings = append(next.Settings, x)
	}
	return next
}

// mark tells two states of what the saves read back apart.
func mark(fresh map[string]*configv1.Setting) string {
	var all []string
	for key, x := range fresh {
		all = append(all, key+"="+x.GetValue())
	}
	slices.Sort(all)
	return strings.Join(all, "\n")
}

func digest(keys []string) uint64 {
	sum := fnv.New64a()
	for _, key := range keys {
		_, _ = sum.Write([]byte(key + "\n"))
	}
	return sum.Sum64()
}

// The views of a form.
const (
	viewMain    = ""
	viewAll     = "all"
	viewChanged = "changed"
	viewFix     = "fix"
)

// item is a line of a form: a setting, or a setting or a section that another page has, which leads there.
type item struct {
	row
	hit   *configv1.Hit
	other string // The title of the page that has the hit.
	found bool   // The search of the other pages found it, for the words as they were when it last answered.
	rank  int    // How well a search fits it, as ConfigService.Find ranks: 0 for an exact title, up to 3.
}

// rank says how well words fit a title and a description, as the server ranks the hits of ConfigService.Find.
func rank(words, title, description string) int {
	title, description = strings.ToLower(title), strings.ToLower(description)
	in := func(text string) bool {
		return !slices.ContainsFunc(strings.Fields(words), func(word string) bool { return !strings.Contains(text, word) })
	}
	switch {
	case title == words:
		return 0
	case in(title):
		return 1
	case in(description):
		return 2
	}
	return 3
}

// away returns the line that leads to a setting or a section on another page.
func away(hit *configv1.Hit, page *shell.Page, heading, area string) item {
	return item{hit: hit, other: page.Title, row: row{heading: heading, area: area}}
}

// placed returns the lines of a page in order: its own settings, and in their places the settings and the sections under its own that
// another page has, so nothing the server lists there seems to be missing. A section that is elsewhere as a whole is one line, and a
// search looks into it.
func (s *schema) placed(page string, owner func(key string) (*shell.Page, bool), shows func(row) bool, search bool) []item {
	mine := func(key string) bool {
		at, ok := owner(key)
		return ok && at.ID == page
	}
	// around returns the section a section stands in: the one it joins, or the one above it.
	around := func(x *configv1.Section) *configv1.Section { return s.sections[cmp.Or(x.GetInto(), x.GetParent())] }
	var all []item
	told := map[string]bool{}
	for _, r := range s.rows {
		at, ok := owner(r.GetKey())
		if !ok {
			continue
		}
		if at.ID == page {
			if shows(r) {
				all = append(all, item{row: r})
			}
			continue
		}
		// The outermost section that is elsewhere, up to the one of this page it stands in.
		inside := s.sections[r.GetSection()]
		var whole *configv1.Section
		for inside != nil && !mine(inside.GetKey()) {
			whole, inside = inside, around(inside)
		}
		switch {
		case inside == nil || !r.GetCustom() && !ordinary(r.Setting):
		case whole == nil || search:
			if shows(r) {
				all = append(all, away(&configv1.Hit{Key: r.GetKey(), Title: r.GetTitle(), Description: r.GetDescription()}, at, r.heading, s.areaOf(inside)))
			}
		case !told[whole.GetKey()]:
			told[whole.GetKey()] = true
			if there, ok := owner(whole.GetKey()); ok {
				all = append(all, away(&configv1.Hit{Key: whole.GetKey(), Title: whole.GetTitle(), Description: whole.GetDescription()}, there,
					strings.Join(append(slices.Clone(inside.GetTrail()), inside.GetTitle()), " / "), s.areaOf(inside)))
			}
		}
	}
	return all
}

// areaOf returns the key of the area a section belongs to.
func (s *schema) areaOf(x *configv1.Section) string { return cmp.Or(x.GetAreaOf(), x.GetKey()) }

func (i item) key() string {
	if i.hit != nil {
		return "hit " + i.hit.GetKey()
	}
	return i.GetKey()
}

// wrong reports whether the setting has something to fix: a value the server cannot use, or one that names a variable nothing sets.
func wrong(x *configv1.Setting) bool {
	return x.GetInvalid() || x.GetVariable() != "" && x.GetSource() != configv1.Source_SOURCE_ENVIRONMENT
}

var form = component.New(func(c *state.Ctx, p formProps) element.Node {
	l, program := state.Use(c, link.Current), state.Use(c, app.Current)
	nav, here := state.Use(c, shell.Current), state.Use(c, ui.Here)
	mine := func(key string) bool {
		page, ok := nav.Registry().Area(key)
		return ok && page.ID == p.page
	}
	list, s, b, stale := useSchema(c, func(x *configv1.Setting) bool { return mine(x.GetKey()) })
	view := link.Keep(c, "settings.view", viewMain)
	area, setArea := state.UseState(c, "")
	query, setQuery := state.UseState(c, "")
	cursors, setCursors := state.UseState(c, map[string]string{})
	pinned, pin := state.UseState(c, "")
	aim, setAim := state.UseState(c, "")
	wanted, want := state.UseState(c, "")
	shell.UseVisit(c, p.visit, func(v shell.Visit) {
		if Asked(v) {
			here.Come()
			want(v.Argument)
		}
	})

	words := strings.TrimSpace(strings.ToLower(query))
	asked := state.UseDebounce(c, words, typing)
	beyond := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*configv1.Hit, error) {
		if !p.beyond || asked == "" {
			return nil, nil
		}
		found, err := configv1connect.NewConfigServiceClient(conn).Find(ctx, &configv1.FindRequest{Query: asked})
		return found.GetHits(), err
	}, asked, p.beyond)
	hits, _ := beyond.Value()

	own := state.UseMemo(c, func() []row {
		if s == nil {
			return nil
		}
		return slices.DeleteFunc(slices.Clone(s.rows), func(r row) bool { return !mine(r.GetKey()) })
	}, state.On(s, p.page))
	items := state.UseMemo(c, func() []item {
		if s == nil {
			return nil
		}
		now := view.Get()
		all := s.placed(p.page, nav.Registry().Area, func(r row) bool { return fits(r, now, area, words, pinned) }, words != "")
		if words == "" && (now == viewChanged || now == viewFix || area != "") {
			// A view of what is changed or broken here, or of one section, leaves out the sections that are elsewhere as a whole.
			all = slices.DeleteFunc(all, func(i item) bool {
				return i.hit != nil && s.sections[i.hit.GetKey()] != nil && (area == "" || i.area != area)
			})
		}
		listed := map[string]bool{}
		for _, i := range all {
			listed[i.hit.GetKey()] = i.hit != nil
		}
		for _, hit := range hits {
			if words == "" || mine(hit.GetKey()) || listed[hit.GetKey()] {
				continue
			}
			if page, ok := nav.Registry().Area(hit.GetKey()); ok {
				line := away(hit, page, "On other pages", "")
				line.found, line.rank = true, int(hit.GetRank())
				all = append(all, line)
			}
		}
		if words != "" {
			// The best match comes first, whichever page has it, and one of this page before an equal one of another.
			for i := range all {
				if !all[i].found {
					all[i].rank = rank(words, cmp.Or(all[i].GetTitle(), all[i].hit.GetTitle()), cmp.Or(all[i].GetDescription(), all[i].hit.GetDescription()))
				}
				if all[i].GetKey() == words || all[i].hit.GetKey() == words {
					all[i].rank = 0
				}
			}
			slices.SortStableFunc(all, func(a, b item) int { return cmp.Compare(a.rank, b.rank) })
		}
		return all
	}, state.On(s, p.page, view.Get(), area, words, pinned, asked, beyond.Phase(), len(hits)))

	// A visit for a setting opens it once the settings are there.
	state.UseEffect(c, func() state.Cleanup {
		if wanted == "" || s == nil {
			return nil
		}
		want("")
		key, scope := s.find(wanted, mine)
		if key == "" {
			l.Tell(link.Notice{ID: "setting", Tone: link.Warned, Title: "There is no such setting", Body: "The server lists nothing under " + wanted + "."})
			return nil
		}
		setQuery("")
		setArea("")
		pin(key)
		next := with(cursors, scope, key)
		setCursors(next)
		if here.Take(); s.sections[wanted] == nil && !writing(program) {
			setAim(key)
		}
		return nil
	}, state.On(wanted, s))

	return ui.Show(list, func(listing) element.Node {
		d := desk{schema: s, book: b, nav: nav, here: here, aim: aim, page: p.page,
			settle: func() { setAim("") }, reload: list.Reload}
		var search element.Node
		if beyond.Err() != nil {
			search = ui.Status(ui.Failed, "The other pages could not be searched. "+link.Sentence(beyond.Err()))
		}
		var late element.Node
		if stale != nil {
			late = ui.Status(ui.Failed, "Changes made elsewhere do not arrive. "+link.Sentence(stale))
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}),
			late, search,
			component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
				return panes(panesProps{desk: d.at(size.W >= beside), items: items, own: own, view: view, area: state.Bind(area, setArea),
					query: state.Bind(query, func(q string) { setQuery(q); pin("") }), cursors: state.Bind(cursors, setCursors),
					focus: setAim, aimed: aim, beyond: p.beyond,
					busy: p.beyond && (words != asked || words != "" && (beyond.Phase() == link.Loading || beyond.Refreshing()))})
			}))
	})
})

// fits reports whether a row shows in a view. A search looks through everything the page has, however it is folded.
func fits(r row, view, area, words, pinned string) bool {
	if r.GetKey() == pinned {
		return true
	}
	if words != "" {
		text := r.words()
		return !slices.ContainsFunc(strings.Fields(words), func(word string) bool { return !strings.Contains(text, word) })
	}
	if !ordinary(r.Setting) || area != "" && r.area != area {
		return false
	}
	switch view {
	case viewChanged:
		return r.GetChanged()
	case viewFix:
		return wrong(r.Setting)
	case viewAll:
		return true
	}
	return !r.GetAdvanced() || r.GetChanged() || wrong(r.Setting)
}

// find returns the setting to show for the key of a setting, a table entry, a field or a section, with the scope it is listed in: the key
// of an entry, or empty for the page itself. A setting that another one's choice sets leads to that one.
func (s *schema) find(key string, mine func(string) bool) (found, scope string) {
	if s.sections[key] != nil {
		for _, r := range s.rows {
			if at := cmp.Or(r.GetPlace(), r.GetSection()); ordinary(r.Setting) && mine(r.GetKey()) && (r.area == key || at == key || strings.HasPrefix(at, key+".")) {
				return r.GetKey(), ""
			}
		}
	}
	if x := s.kept(key); x != nil && !x.GetInternal() {
		if table, name, _ := s.inside(x.GetKey()); table != nil {
			return x.GetKey(), icebath.EntryKey(table.GetKey(), name)
		}
		return cmp.Or(x.GetCoveredBy(), x.GetKey()), ""
	}
	if table, name, _ := s.inside(key); table != nil && slices.Contains(entries(table), name) {
		if fields := s.fields(table, name); len(fields) > 0 {
			return fields[0].GetKey(), icebath.EntryKey(table.GetKey(), name)
		}
	}
	return "", ""
}

type panesProps struct {
	desk
	items   []item
	own     []row
	view    state.Binding[string]
	area    state.Binding[string]
	query   state.Binding[string]
	cursors state.Binding[map[string]string]
	focus   func(string)
	aimed   string
	beyond  bool
	busy    bool // The search still looks through the other pages.
}

// panes is the list with the setting under the cursor beside it. In a narrow window the setting opens as a page.
var panes = component.New(func(c *state.Ctx, p panesProps) element.Node {
	program := state.Use(c, app.Current)
	list := state.UseRef(c, component.ListHandle{})
	n := state.Use(c, p.book.Store)

	// What is open is an entry of a table, or in a narrow window one setting, which may be a field of an entry.
	at, single := where(p.here.Item)
	table, name, _ := p.inside(at)
	scope := ""
	if table != nil {
		scope = icebath.EntryKey(table.GetKey(), name)
	}
	items := p.items
	if table != nil {
		items = nil
		for _, x := range p.fields(table, name) {
			items = append(items, item{row: row{Setting: x, heading: heading(table, name, x)}})
		}
	}
	gone := p.here.Item != "" && (at == "" || table == nil && single == "" || table != nil && !slices.Contains(entries(table), name) || single != "" && p.wide)
	state.UseEffect(c, func() state.Cleanup {
		if gone {
			p.here.Back()
		}
		return nil
	}, state.On(gone, p.here.Item))

	cursor := p.cursors.Get()[scope]
	index := slices.IndexFunc(items, func(i item) bool { return i.key() == cursor })
	if index < 0 && len(items) > 0 {
		index = 0
	}
	if single != "" && !p.wide {
		if i := slices.IndexFunc(items, func(i item) bool { return i.key() == single }); i >= 0 {
			index = i
		}
	}
	choose := func(key string) { p.cursors.Set(with(p.cursors.Get(), scope, key)) }

	names, seeking := p.page+"-list", state.UseRef(c, false)
	filter := func() {
		if at := program.Find(names + "-filter"); at != nil {
			p.here.Claim() // The list may have appeared behind a dialog and still wait for the keyboard.
			at.Focus()
		}
	}
	// Coming back from what was open puts the keyboard on the list, and so does opening an entry.
	was := state.UseRef(c, p.here.Item)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if was.Current != p.here.Item && single == "" {
			if p.here.Take(); seeking.Current {
				filter()
			} else {
				list.Current.Focus()
			}
		}
		was.Current, seeking.Current = p.here.Item, false
		return nil
	}, state.On(p.here.Item))
	ui.UseArrival(c, func() ui.Target { return list.Current })
	// A visit from elsewhere opens its setting as a page when the window is narrow.
	state.UseEffect(c, func() state.Cleanup {
		if p.aimed == "" || p.aimed == single {
			return nil
		}
		in, entry, _ := p.inside(p.aimed)
		switch {
		case in != nil && scope != icebath.EntryKey(in.GetKey(), entry):
			p.here.Open(openEntry+icebath.EntryKey(in.GetKey(), entry), entry)
		case !p.wide:
			if x := p.kept(p.aimed); x != nil {
				p.here.Open(openSetting+p.aimed, x.GetTitle())
			}
		}
		return nil
	}, state.On(p.aimed, scope, p.wide))

	var now *item
	if index >= 0 {
		now = &items[index]
	}
	enter := func(i item) {
		if i.hit != nil {
			p.nav.Setting(i.hit.GetKey())
			return
		}
		choose(i.key())
		p.focus(i.key())
	}
	// Enter in the search opens the line under the cursor, which is the first match unless the person moved it. Unless that
	// is an exact match of this page, it waits until the other pages were searched for the words as they are.
	going, setGoing := state.UseState(c, false)
	settled := !p.busy || now != nil && !now.found && now.rank == 0
	state.UseEffect(c, func() state.Cleanup {
		if going && settled {
			if setGoing(false); now != nil {
				enter(*now)
			}
		}
		return nil
	}, state.On(going, settled))
	search := func(ev *event.KeyEvent) {
		if at := program.Read(app.ActiveElement); at == nil || at.Role() != "searchbox" {
			return
		}
		if setGoing(false); ev.Matches("enter") && !ev.Repeat && strings.TrimSpace(p.query.Get()) != "" {
			ev.PreventDefault()
			ev.StopPropagation()
			setGoing(true)
		} else if ev.Matches("down") && now != nil {
			ev.PreventDefault()
			ev.StopPropagation()
			list.Current.Focus() // On the first match, where Space turns a switch.
		}
	}
	// The browser opens on the setting under the cursor, with the search and what is typed and not saved. A secret stays here.
	shell.UseCarry(c, func() shell.Carry {
		var carry shell.Carry
		if now != nil && now.Setting != nil {
			carry.Argument = now.key()
			if !now.GetSecret() {
				carry.Draft = n.drafts[now.key()].text
			}
		}
		if words := strings.TrimSpace(p.query.Get()); words != "" && table == nil {
			carry.More = map[string]string{"filter": words}
		}
		return carry
	})
	var commands []ui.Command
	if now != nil && now.Setting != nil {
		commands = p.commands(now.Setting)
	}
	// What a search found is there to be opened. Its keys change nothing from the list, and the buttons beside it still do.
	found := table == nil && single == "" && strings.TrimSpace(p.query.Get()) != ""
	if found {
		for i := range commands {
			if slices.Contains(commands[i].Keys, "r") {
				commands[i].Keys = nil
			}
		}
	}
	page := []ui.Command{ui.Can("Show", "v", func() { press(program, p.page+"-view") })}
	if table == nil && len(areasOf(p.own)) > 1 {
		page = append(page, ui.Can("Section", "s", func() { press(program, p.page+"-area") }))
	}
	if p.page != "" {
		// The list takes / by itself while it has the keyboard. From an editor beside it, or from nowhere, the letters that follow would
		// run commands. A setting that is open in a narrow window, and an entry of a table, hide the search, so the page goes on to its
		// list, and Esc comes back.
		page = append(page, ui.Can("Search", "/", func() {
			if single == "" && table == nil {
				filter()
				return
			}
			seeking.Current = true
			p.here.Open("", "")
		}))
	}
	ui.UseCommands(c, append(slices.Clone(commands), page...)...)

	flip := func(ev *event.KeyEvent) {
		if ev.Matches("space") && now != nil && now.Setting != nil && editable(now.Setting) && now.GetKind() == configv1.Kind_KIND_TOGGLE {
			ev.PreventDefault()
			ev.StopPropagation()
			if found {
				enter(*now)
				return
			}
			p.turn(now.Setting, !p.on(n, now.Setting))
		}
	}
	props := component.ListProps[item]{Ref: list, Label: cmp.Or(name, "Settings"), Items: items, ItemKey: item.key, ScrollMargin: 1,
		ItemText:   func(i item) string { return cmp.Or(i.GetTitle(), i.hit.GetTitle()) },
		Group:      func(i item) string { return i.heading },
		OnActivate: func(e component.Entry[item]) { enter(e.Item) },
		Render:     func(e component.Entry[item]) element.Node { return line(lineProps{e.Item, n.standing(e.Item.key())}) },
	}
	key := ""
	if now != nil {
		key = now.key()
	}
	props.Selected = state.Bind(key, choose)
	props.OnKeyDown, props.ID = flip, names
	if table == nil {
		props.Filter = component.Filter{Show: true, Placeholder: "Filter " + strconv.Itoa(len(p.own)) + " settings", Query: p.query, Manual: true, Loading: p.busy,
			Empty: nothing(p.view.Get(), p.query.Get(), p.beyond, p.busy)}
	}
	props.Style = ui.Fill
	var bar element.Node
	if table == nil {
		bar = tools(toolsProps{panesProps: p, shown: len(items)})
	} else {
		bar = entryBar(entryProps{desk: p.desk, table: table, name: name})
	}
	left := component.Col(ui.Filling(component.Props{FlexGrow: 6, Gap: 1, Listeners: event.Listeners{Capture: event.Handlers{OnKeyDown: search}}}), bar, component.List(props))
	showing := !p.wide && single != ""
	var right element.Node
	if now != nil && (p.wide || showing) {
		right = detail(detailProps{desk: p.desk, item: *now, commands: commands, back: list.Current.Focus})
	}
	return component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}),
		element.Activity(!showing, left), right)
})

// writing reports whether the keyboard is in a text field, which nothing that arrives may take it from.
func writing(program *app.App) bool {
	at := program.Read(app.ActiveElement)
	return at != nil && (at.Role() == "textbox" || at.Role() == "searchbox")
}

// press opens the choice with an ID, as a click on it does.
func press(program *app.App, id string) {
	if at := program.Find(id); at != nil {
		at.Focus()
		at.Click()
	}
}

func nothing(view, query string, beyond, busy bool) element.Node {
	text := "Nothing here fits."
	switch {
	case query != "" && busy:
		text = "Looking through the other pages."
	case query != "" && beyond:
		text = "No setting on any page holds these words."
	case query != "":
		text = "No setting holds these words."
	case view == viewChanged:
		text = "Every setting here is at its default."
	case view == viewFix:
		text = "Nothing here needs fixing."
	}
	return ui.Quiet(text, style.Style{Padding: style.XY(1, 0)})
}

// areasOf returns the keys of the areas the rows belong to, in order.
func areasOf(rows []row) []string {
	var all []string
	for _, r := range rows {
		if ordinary(r.Setting) && !slices.Contains(all, r.area) {
			all = append(all, r.area)
		}
	}
	return all
}

type toolsProps struct {
	panesProps
	shown int
}

// tools is the line over the list: which settings show, and of which section.
var tools = component.New(func(c *state.Ctx, p toolsProps) element.Node {
	counts := map[string]int{}
	per := map[string][2]int{}
	for _, r := range p.own {
		if !ordinary(r.Setting) {
			continue
		}
		in := per[r.area]
		in[0]++
		if r.GetChanged() {
			in[1]++
		}
		per[r.area] = in
		if a := p.area.Get(); a != "" && a != r.area {
			continue
		}
		for _, view := range []string{viewMain, viewAll, viewChanged, viewFix} {
			if fits(r, view, "", "", "") {
				counts[view]++
			}
		}
	}
	come := func(string) { p.here.Come() }
	choice := func(value, label string) component.Choice[string] {
		return component.Choice[string]{Item: component.Item{ID: "view:" + value, Label: label, Badge: strconv.Itoa(counts[value])}, Value: value}
	}
	views := []component.Choice[string]{choice(viewMain, "Main settings"), choice(viewAll, "Advanced settings too"), choice(viewChanged, "Changed"), choice(viewFix, "Needs fixing")}
	bar := []element.Node{ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: views},
		Field: component.Field[string]{Value: p.view.OnChange(come), Props: component.Props{ID: p.page + "-view", Tooltip: "Which settings show", Width: 25, FlexShrink: style.Off}}})}
	if all := areasOf(p.own); len(all) > 1 {
		areas := []component.Choice[string]{{Item: component.Item{ID: "every", Label: "Every section"}}}
		for _, key := range all {
			x := p.sections[key]
			badge := strconv.Itoa(per[key][0])
			if per[key][1] > 0 {
				badge = strconv.Itoa(per[key][1]) + " changed"
			}
			areas = append(areas, component.Choice[string]{Item: component.Item{ID: key, Label: cmp.Or(x.GetTitle(), key), Badge: badge, Group: p.group(x),
				Keywords: []string{x.GetDescription()}}, Value: key})
		}
		bar = append(bar, ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: areas, Filter: component.Filter{Show: true, Placeholder: "Section"}},
			Field: component.Field[string]{Value: p.area.OnChange(come), Props: component.Props{ID: p.page + "-area", Tooltip: "Which section shows", Width: 25, FlexShrink: style.Off}}}))
	}
	return component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off}, bar...)
})

// standing says how the last change of a setting goes: a draft that is not saved, a save under way, or one that failed.
type standing struct{ draft, saving, failed bool }

func (n notes) standing(key string) standing {
	_, typed := n.drafts[key]
	_, going := n.saving(key)
	return standing{typed, going, n.verdicts[key].bad}
}

type lineProps struct {
	item
	standing
}

// line draws a setting on one line: its title, its value, and what is special about it. A value that differs from the default stands out.
var line = component.New(func(c *state.Ctx, p lineProps) element.Node {
	t := state.Use(c, app.Theme)
	fixed := style.Style{Width: 27, FlexShrink: style.Off}
	if p.hit != nil && !p.found {
		return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(ui.Plain), component.Text(p.hit.GetTitle(), ui.Line, fixed), ui.Quiet("on "+p.other+" ›", ui.Line))
	}
	if p.hit != nil {
		return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(ui.Plain), component.Text(p.hit.GetTitle(), ui.Line, fixed),
			ui.Quiet(p.hit.GetDescription(), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}), ui.Quiet("on "+p.other+" ›", style.Style{FlexShrink: style.Off}))
	}
	at, word := ui.Plain, ""
	switch x := p.Setting; {
	case p.saving:
		at, word = ui.Working, "saving"
	case p.failed, p.draft:
		at, word = ui.Attention, "not saved"
	case x.GetInvalid():
		at, word = ui.Failed, "not valid"
	case wrong(x):
		at, word = ui.Attention, "incomplete"
	case x.GetLocked() != "":
		word = "locked"
	case x.GetCustom():
		word = x.GetDomain().GetLabel()
	case x.GetChanged():
		word = "changed"
	}
	value := style.Style{FlexGrow: 1, FlexBasis: style.Zero, FG: t.FGSecondary}
	if p.GetChanged() {
		value.FG = t.Primary
	}
	var end element.Node
	if word != "" {
		end = ui.Quiet(word, style.Style{FlexShrink: style.Off})
	}
	return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(at), component.Text(p.GetTitle(), ui.Line, fixed),
		component.Text(shown(p.Setting), ui.Line, value), end)
})

// shown returns the value in words. A secret says only whether it is set, never where it is kept or what it is.
func shown(x *configv1.Setting) string {
	if x.GetSecret() && set(x) {
		return "Set"
	}
	return strings.ReplaceAll(cmp.Or(x.GetShown(), x.GetZero()), "\n", " ")
}
