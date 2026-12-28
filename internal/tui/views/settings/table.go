package settings

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type tableProps struct {
	desk
	key  string // The table, which can be inside another table's entry
	done func() // Called after a change
}

// entry is a row in a table setting.
type entry struct {
	name  string
	value any
	said  string
}

// The pages for tables and entries open each other, because an entry can contain a table. The init function sets them to avoid an
// initialization cycle.
var (
	tablePage func(tableProps, ...element.Node) *element.Element // Shows a table setting's entries
	entryPage func(entryProps, ...element.Node) *element.Element // Shows an entry's fields
)

func init() {
	tablePage, entryPage = component.New(renderTable), component.New(renderEntry)
}

func renderTable(c *state.Ctx, props tableProps) element.Node {
	all, listed := useCatalog(c, props.desk, true)
	return kit.Load(listed, func(*configv1.ListResponse) element.Node {
		s := all.find(props.key)
		if s == nil {
			return kit.Empty(kit.T("This is no longer in the settings."))
		}
		return tableView(tableViewProps{tableProps: props, all: all, setting: s, reload: func() {
			listed.Reload()
			if props.done != nil {
				props.done()
			}
		}})
	})
}

type tableViewProps struct {
	tableProps
	all     *catalog
	setting *configv1.Setting
	reload  func()
}

var tableView = component.New(func(c *state.Ctx, props tableViewProps) element.Node {
	s, all := props.setting, props.all
	fixed := s.GetCustom() || s.GetLocked() != ""
	noun := nounOf(s)
	entries := entriesOf(s)
	var rows []entry
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		rows = append(rows, entry{name: name, value: entries[name], said: all.summary(s, name, entries[name])})
	}
	selected, setSelected := state.UseState(c, "")
	open := func(e entry) { props.openEntry(all, s, e, props.reload) }
	reset := props.resetAction(s, all, props.reload)
	reset.Label, reset.Key = kit.T("Remove all"), "x"
	return kit.Body(kit.BodyProps{
		About: joined(s.GetDescription(), s.GetHelp()),
		Actions: []kit.Action{
			{Label: kit.T("Add"), Key: "a", Primary: true, Hidden: fixed, Do: func() {
				props.add(all, s, func(name string) {
					setSelected(name)
					props.reload()
				})
			}},
			props.feature(s.GetDomain(), s.GetSlash()),
			{Label: kit.T("Edit as YAML"), Key: "y", Hidden: fixed, Do: func() { props.edit(all, s, true, props.reload) }},
			reset,
		},
	},
		standing(s),
		kit.Table(kit.TableProps[entry]{
			Label: s.GetTitle(), Items: rows, Key: func(e entry) string { return e.name }, Filter: len(rows) > 10,
			Selected: state.Bind(selected, setSelected),
			Empty:    kit.Or(s.GetZero(), kit.T("There are no entries yet.")),
			Columns: []kit.Column[entry]{
				{Title: kit.Or(s.GetEntry().GetName(), kit.T("Name")), Width: style.Fr(1), Text: func(e entry) string {
					return kit.Or(optionTitle(s.GetEntry().GetNames(), e.name), e.name)
				}},
				{Title: kit.T("Value"), Width: style.Fr(2), Quiet: true, Text: func(e entry) string { return e.said }},
			},
			OnOpen: open,
			Actions: func(e entry) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Open"), Key: "e", Primary: true, Do: func() { open(e) }},
					{Label: kit.T("Rename"), Key: "n", Hidden: fixed, Do: func() {
						props.rename(s, e.name, func(to string) {
							setSelected(to)
							props.reload()
						})
					}},
					{
						Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: fixed,
						Confirm: kit.T("Remove the %s %s from %s? Its contents will be lost.", noun, e.name, s.GetTitle()),
						Run: func(ctx context.Context) error {
							return props.unset(ctx, s.GetTitle(), icebath.EntryKey(s.GetKey(), e.name), props.reload)
						},
					},
					{Label: kit.T("Value in use"), Key: "u", Do: func() { props.showValue(icebath.EntryKey(s.GetKey(), e.name)) }},
				}
			},
		}),
	)
})

// nounOf returns a table's word for one of its entries.
func nounOf(s *configv1.Setting) string {
	return kit.Or(s.GetEntry().GetNoun(), kit.T("entry"))
}

func optionTitle(options []*configv1.Option, value string) string {
	for _, o := range options {
		if o.GetValue() == value {
			return o.GetTitle()
		}
	}
	return ""
}

// summary describes an entry in one line: its value, or the fields that are set.
func (all *catalog) summary(table *configv1.Setting, name string, value any) string {
	if !hasFields(table) {
		return said(value)
	}
	var parts []string
	for _, f := range all.fieldsOf(table, name) {
		if f.GetChanged() {
			parts = append(parts, f.GetTitle()+": "+f.GetShown())
		}
	}
	return strings.Join(parts, ", ")
}

// fieldsOf returns an entry's declared fields as settings.
func (all *catalog) fieldsOf(table *configv1.Setting, name string) []*configv1.Setting {
	at := len(icebath.KeySegments(table.GetKey()))
	var out []*configv1.Setting
	for _, f := range all.fields[table.GetKey()] {
		if segments := icebath.KeySegments(f.GetKey()); len(segments) > at && segments[at] == name {
			out = append(out, f)
		}
	}
	return out
}

// openEntry opens an entry: a page if it has fields, and an editor for its value otherwise.
func (d desk) openEntry(all *catalog, table *configv1.Setting, e entry, done func()) {
	if hasFields(table) {
		d.env.Push(e.name, entryPage(entryProps{desk: d, table: table.GetKey(), name: e.name, done: done}))
		return
	}
	d.openSetting(all, valueOf(table, e.name, e.value), done)
}

type entryProps struct {
	desk
	table string
	name  string
	open  string // Field key to open
	done  func()
}

func renderEntry(c *state.Ctx, props entryProps) element.Node {
	all, listed := useCatalog(c, props.desk, true)
	return kit.Load(listed, func(*configv1.ListResponse) element.Node {
		table := all.find(props.table)
		name, value, ok := "", any(nil), false
		if table != nil {
			name, value, ok = entryNamed(table, props.name)
		}
		if !ok {
			return kit.Empty(kit.T("%s is no longer in the settings.", props.name))
		}
		return entryView(entryViewProps{entryProps: props, all: all, setting: table, written: name, value: value, reload: func() {
			listed.Reload()
			if props.done != nil {
				props.done()
			}
		}})
	})
}

type entryViewProps struct {
	entryProps
	all     *catalog
	setting *configv1.Setting // The table
	written string            // Entry name exactly as written in the file
	value   any
	reload  func()
}

var entryView = component.New(func(c *state.Ctx, props entryViewProps) element.Node {
	s, all := props.setting, props.all
	selected := state.UseBinding(c, state.Default(""))
	fixed := s.GetCustom() || s.GetLocked() != ""
	key := icebath.EntryKey(s.GetKey(), props.written)

	var rows []row
	known := map[string]bool{}
	for _, f := range all.fieldsOf(s, props.written) {
		rest := strings.TrimPrefix(f.GetKey(), key+".")
		known[strings.ToLower(icebath.KeySegments(rest)[0])] = true
		if f.GetInternal() || f.GetCoveredBy() != "" {
			continue
		}
		rows = append(rows, row{key: f.GetKey(), heading: headingIn(s, rest), setting: f})
	}
	slices.SortStableFunc(rows, func(a, b row) int { return groupRank(s, a.heading) - groupRank(s, b.heading) })
	// The server keeps fields in the file that the table does not declare, so the user can change those as well.
	inside, _ := props.value.(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(inside)) {
		if !known[strings.ToLower(name)] {
			extra := loose(icebath.EntryKey(s.GetKey(), props.written, icebath.SettingKey(name)), name, inside[name], s)
			rows = append(rows, row{key: extra.GetKey(), heading: kit.T("Other fields in the file"), setting: extra})
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		if field := all.find(props.open); field != nil {
			props.openSetting(all, field, props.reload)
		}
		return nil
	}, state.OnMount)

	return kit.Body(kit.BodyProps{
		About: kit.T("The %s %s in %s.", nounOf(s), props.written, s.GetTitle()),
		Actions: []kit.Action{
			{Label: kit.T("Rename"), Key: "n", Hidden: fixed, Do: func() {
				props.rename(s, props.written, func(to string) {
					props.reload()
					props.env.Back()
					props.env.Push(to, entryPage(entryProps{desk: props.desk, table: props.table, name: to, done: props.done}))
				})
			}},
			{
				Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: fixed,
				Confirm: kit.T("Remove the %s %s from %s? Its contents will be lost.", nounOf(s), props.written, s.GetTitle()),
				Run: func(ctx context.Context) error {
					return props.unset(ctx, s.GetTitle(), key, func() {
						props.reload()
						props.env.Back()
					})
				},
			},
		},
	},
		standing(s),
		settingRows(rowsProps{
			desk: props.desk, all: all, label: props.written, rows: rows, selected: selected, reload: props.reload, focus: true,
		}),
	)
})

// groupsOf returns the innermost group that contains a field, or nil.
func groupsOf(table *configv1.Setting, field string) *configv1.Option {
	var in *configv1.Option
	for _, g := range table.GetEntry().GetGroups() {
		if strings.HasPrefix(strings.ToLower(field), strings.ToLower(g.GetValue())+".") && len(g.GetValue()) >= len(in.GetValue()) {
			in = g
		}
	}
	return in
}

// headingIn returns the title for a field's group.
func headingIn(table *configv1.Setting, field string) string {
	return groupsOf(table, field).GetTitle()
}

// groupRank returns a heading's position among an entry's groups. Fields without a group come first.
func groupRank(table *configv1.Setting, heading string) int {
	return 1 + slices.IndexFunc(table.GetEntry().GetGroups(), func(g *configv1.Option) bool { return g.GetTitle() == heading })
}

// rename asks for an entry's new name and calls done with it after renaming the entry.
func (d desk) rename(table *configv1.Setting, name string, done func(to string)) {
	d.env.Dialog(kit.Dialog{Title: kit.T("Rename %s", name), Width: 72, Body: func(shut func()) element.Node {
		return fenced(nil, renameForm(renameProps{desk: d, table: table, name: name, shut: shut, done: done}))
	}})
}

type renameProps struct {
	desk
	table *configv1.Setting
	name  string
	shut  func()
	done  func(to string)
}

var renameForm = component.New(func(c *state.Ctx, props renameProps) element.Node {
	to, setTo := state.UseState(c, props.name)
	send := useSending(c)
	problem := useName(c, props.desk, props.table, to, props.name)
	save := func() {
		if to == "" || to == props.name {
			return
		}
		send.run(func(ctx context.Context) error {
			answer, err := props.api().Rename(ctx, &configv1.RenameRequest{
				Profile: props.profile, Key: icebath.EntryKey(props.table.GetKey(), props.name), To: to, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			props.env.Notify(style.Success, props.table.GetTitle(), kit.Or(answer.GetNote(), kit.T("%s is now called %s.", props.name, to)))
			props.shut()
			props.done(to)
			return nil
		})
	}
	return component.Col(component.Props{Gap: 1},
		nameField(props.table, kit.T("New name"), to, setTo, save),
		problem,
		props.refused(send.err, props.table, props.shut),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End}, busyMark(send.busy), kit.Buttons(
			kit.Action{Label: kit.T("Close"), Do: props.shut},
			kit.Action{Label: kit.T("Rename"), Primary: true, Tone: style.Primary, Disabled: send.busy || to == "" || to == props.name, Do: save},
		)),
	)
})

// useName asks the server to check a table entry's name while the user types it, and shows any problem. When an entry is renamed, from
// is its current name. For a new entry, from is empty.
func useName(c *state.Ctx, d desk, table *configv1.Setting, name, from string) element.Node {
	rested := state.UseDebounce(c, name, typing)
	q := kit.UseQuery(c, func(ctx context.Context) (*configv1.ValidateResponse, error) {
		if rested == "" || rested == from {
			return nil, nil
		}
		return d.api().Validate(ctx, &configv1.ValidateRequest{
			Profile: d.profile, Key: table.GetKey(), From: from, Input: &configv1.ValidateRequest_Name{Name: rested},
		})
	}, table.GetKey(), rested, from, d.profile)
	if q.Value.GetProblem() == "" {
		return nil
	}
	return kit.Toned(q.Value.GetProblem(), style.Danger)
}

// nameField asks for an entry's name: one of the names that the table allows, or any text.
func nameField(table *configv1.Setting, label, value string, set func(string), submit func()) element.Node {
	hint := ""
	if table.GetEntry().GetIgnoreCase() {
		hint = kit.T("Uppercase and lowercase letters are treated the same.")
	}
	field := component.Field[string]{
		Props: component.Props{Label: label, AutoFocus: true}, Hint: hint, Value: state.Bind(value, set), Required: true,
	}
	names := table.GetEntry().GetNames()
	if len(names) == 0 {
		return component.Input(component.InputProps{TextField: component.TextField{Field: field, OnSubmit: func(string) { submit() }}})
	}
	return component.Select(component.SelectProps[string]{
		Field:   field,
		Choices: component.Choices[string]{Options: choicesOf(names, ""), Filter: component.Filter{Show: len(names) > 8}},
	})
}

// choicesOf returns options for a select. If none is not empty, the first option has that label and means that no value is set.
func choicesOf(options []*configv1.Option, none string) []component.Choice[string] {
	var out []component.Choice[string]
	if none != "" {
		out = append(out, component.Choice[string]{Item: component.Item{ID: "\x00none", Label: none}})
	}
	for _, o := range options {
		if o.GetValue() == "" && none != "" {
			continue
		}
		out = append(out, component.Choice[string]{Value: o.GetValue(), Item: component.Item{
			ID: "=" + o.GetValue(), Label: kit.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription(), Badge: o.GetBadge(),
			Group: o.GetGroup(), Disabled: o.GetUnavailable(),
		}})
	}
	return out
}
