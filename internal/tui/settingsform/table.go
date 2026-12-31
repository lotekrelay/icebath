package settingsform

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// table lists the entries of a table. An entry opens as a form of its own fields.
var table = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	adding, add := state.UseState(c, false)
	at, choose := state.UseState(c, "")
	added, land := state.UseState(c, 0)
	names := entries(x)
	if value, going := p.n.saving(x.GetKey()); going && value == nil {
		names = nil
	}
	noun := cmp.Or(x.GetEntry().GetNoun(), "entry")
	show := func(name string) { p.here.Open(openEntry+icebath.EntryKey(x.GetKey(), name), name) }
	keys := func(ev *event.KeyEvent) {
		if ev.Matches("delete") && slices.Contains(names, at) {
			ev.PreventDefault()
			ev.StopPropagation()
			p.remove(x, at)
		}
	}
	if !slices.Contains(names, at) && len(names) > 0 {
		at = names[0]
	}
	var held element.Node = ui.Quiet(cmp.Or(x.GetZero(), "No entries"))
	if len(names) > 0 {
		held = component.Col(component.Props{}, rowsOf(rowsProps{desk: p.desk, table: x, names: names, at: state.Bind(at, choose), show: show, keys: keys, landed: added > 0}).Key(strconv.Itoa(added)), ui.Quiet("Enter opens the "+noun+", Delete removes it.", ui.Prose))
	}
	more := ui.Can("New "+noun, "n", func() { add(true) })
	ui.UseCommands(c, more)
	var form element.Node
	if adding {
		form = newEntry(newEntryProps{desk: p.desk, table: x, done: func(name string) {
			if add(false); name != "" {
				// The row of the new entry gets the keyboard once the dialog is gone.
				if p.here.Heir != nil {
					p.here.Heir()
				}
				land(added + 1)
				choose(name)
				p.reload()
			}
		}})
	}
	return component.Col(component.Props{Gap: 1}, held, ui.Buttons(false, more), form)
})

type rowsProps struct {
	desk
	table *configv1.Setting
	names []string
	at    state.Binding[string]
	show  func(name string)
	keys  func(*event.KeyEvent)
	// landed is set once a dialog added an entry.
	landed bool
}

// rowsOf lists the entries of a table, one line each.
var rowsOf = component.New(func(c *state.Ctx, p rowsProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	var land element.Node
	if p.landed {
		land = arrive(list)
	}
	return element.Fragment(component.List(component.ListProps[string]{Ref: list, Label: p.table.GetTitle() + " entries", Items: p.names, MaxHeight: 10, OnKeyDown: p.keys,
		ItemKey: func(name string) string { return name }, Selected: p.at, OnActivate: func(e component.Entry[string]) { p.show(e.Item) },
		Render: func(e component.Entry[string]) element.Node {
			return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero}, component.Text(e.Item, ui.Line, style.Style{MinWidth: 14, MaxWidth: style.Full / 2, FlexShrink: style.Off}),
				ui.Quiet(p.summary(p.table, e.Item), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
		}}), land)
})

// arrive gives the keyboard to a list that a dialog left it to. It stands beside the list only then, so a table that merely comes into view
// never takes what belongs to the page's own list.
var arrive = component.New(func(c *state.Ctx, list *state.RefObject[component.ListHandle]) element.Node {
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return nil
})

// summary says what an entry holds in a few words: the fields that are set, a secret by its title alone.
func (d desk) summary(table *configv1.Setting, name string) string {
	var said []string
	for _, x := range d.fields(table, name) {
		switch {
		case icebath.ValueText(x.GetValue()) == "" && icebath.ValueList(x.GetValue()) == nil, x.GetValue() == "[]", x.GetValue() == x.GetDefaultValue() && !x.GetNeed():
		case x.GetSecret():
			said = append(said, x.GetTitle()+" set")
		default:
			said = append(said, shown(x))
		}
	}
	return strings.Join(said, ", ")
}

// remove takes an entry out of a table once the person confirmed it.
func (d desk) remove(table *configv1.Setting, name string) {
	d.book.remove(&change{key: table.GetKey(), title: table.GetTitle(), values: []icebath.SettingValue{{Key: icebath.EntryKey(table.GetKey(), name)}},
		touches: []touch{{table, tableWith(table, name, nil)}}}, link.Question{Title: "Remove " + name + "?", Yes: "Remove", Danger: true,
		Text: cmp.Or(d.summary(table, name), name) + "\nEverything this " + cmp.Or(table.GetEntry().GetNoun(), "entry") + " holds goes with it, its secrets included."})
}

type entryProps struct {
	desk
	table *configv1.Setting
	name  string
}

// entryBar names the entry whose fields show, and renames or removes it.
var entryBar = component.New(func(c *state.Ctx, p entryProps) element.Node {
	renaming, rename := state.UseState(c, false)
	noun := cmp.Or(p.table.GetEntry().GetNoun(), "entry")
	if !editable(p.table) {
		return ui.Quiet(p.table.GetTitle()+" / "+p.name, ui.Line)
	}
	commands := []ui.Command{ui.Can("Rename", "e", func() { rename(true) }), ui.Can("Remove this "+noun, "x", func() { p.remove(p.table, p.name) })}
	ui.UseCommands(c, commands...)
	var form element.Node
	if renaming {
		form = renameEntry(renameProps{entryProps: p, done: func(renamed bool) {
			if rename(false); renamed {
				p.reload()
				p.here.Back()
			}
		}})
	}
	return component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off, AlignItems: style.Center},
		ui.Quiet(p.table.GetTitle()+" / "+p.name, ui.Line), ui.Buttons(false, commands...), form)
})

// box is a dialog with a form in it.
func box(title string, done func(), body element.Node) element.Node {
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-6, 72), Open: state.Bind(true, func(bool) { done() })}, body)
}

type renameProps struct {
	entryProps
	done func(renamed bool)
}

// renameEntry gives an entry another name and keeps everything it holds.
var renameEntry = component.New(func(c *state.Ctx, p renameProps) element.Node {
	call := link.Do(c, link.Act[string]{Name: "Rename", Inline: true, Done: func(string, link.Outcome) { p.done(true) },
		Call: func(ctx context.Context, conn link.Conn, to string) (link.Outcome, error) {
			settings := configv1connect.NewConfigServiceClient(conn)
			said, err := settings.Validate(ctx, &configv1.ValidateRequest{Profile: p.book.profile, Key: p.table.GetKey(), From: p.name, Input: &configv1.ValidateRequest_Name{Name: to}})
			if err != nil {
				return link.Outcome{}, err
			}
			needs := said.GetRefusal() == icebath.DetailConfigConsent
			if !link.Consented(ctx) && (needs || said.GetProblem() == "") {
				value, _ := icebath.DecodeValue(p.table.GetValue())
				all, _ := value.(map[string]any)
				next := tableWith(p.table, p.name, nil)
				next[to] = all[p.name]
				q := p.book.page(&change{touches: []touch{{p.table, next}}})
				if needs {
					q = &link.Question{Title: "Rename " + p.name + "?", Text: said.GetProblem(), Yes: "Rename", Danger: true}
				}
				if q != nil {
					return link.Outcome{Ask: q}, nil
				}
			}
			done, err := settings.Rename(ctx, &configv1.RenameRequest{Profile: p.book.profile,
				Key: icebath.EntryKey(p.table.GetKey(), p.name), To: to, Consented: needs && link.Consented(ctx), RequestId: rand.Text()})
			if err == nil {
				p.book.Update(func(n notes) notes { return n.took(done.GetSetting()) })
			}
			return link.Outcome{}, err
		}})
	return box("Rename "+p.name, func() { p.done(false) }, component.Form(component.FormProps[string]{Action: call.Submit, Field: component.Field[string]{Value: state.Default(p.name)},
		Render: func(name state.Binding[string]) element.Node {
			return component.Col(component.Props{Gap: 1}, component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: cmp.Or(p.table.GetEntry().GetName(), "Name"), AutoFocus: true}, Required: true, Value: name}}}),
				component.Row(component.Props{Gap: 1}, component.Button(component.ButtonProps{Label: "Rename", Submit: true})))
		}}))
})

type newEntryProps struct {
	desk
	table *configv1.Setting
	done  func(name string)
}

// fresh is what a new entry gets: its name, and the text typed for each field the server needs.
type fresh struct {
	name   string
	fields map[string]string
}

// needed returns the fields a new entry cannot do without: those the server requires, or its one value.
func needed(table *configv1.Setting) []*configv1.Setting {
	var all []*configv1.Setting
	for _, x := range table.GetEntry().GetFields() {
		if x.GetNeed() || x.GetKey() == "" {
			all = append(all, x)
		}
	}
	return all
}

// valueOf reads the text typed for a field as the value it stands for.
func valueOf(x *configv1.Setting, text string) any {
	switch x.GetKind() {
	case configv1.Kind_KIND_LIST:
		items := []string{}
		for _, one := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' }) {
			if one = strings.TrimSpace(one); one != "" {
				items = append(items, one)
			}
		}
		return items
	case configv1.Kind_KIND_TOGGLE:
		return text == "true"
	case configv1.Kind_KIND_TABLE:
		return icebath.Encoded(cmp.Or(text, "{}"))
	}
	return text
}

// value returns the entry as the server takes it.
func (f fresh) value(table *configv1.Setting) any {
	fields := map[string]any{}
	for _, x := range needed(table) {
		value := valueOf(x, f.fields[x.GetKey()])
		if x.GetKey() == "" {
			return value
		}
		at := fields
		parts := icebath.KeySegments(x.GetKey())
		for _, part := range parts[:len(parts)-1] {
			inner, _ := at[part].(map[string]any)
			if inner == nil {
				inner = map[string]any{}
				at[part] = inner
			}
			at = inner
		}
		at[parts[len(parts)-1]] = value
	}
	return fields
}

// newEntry asks for the name of an entry and the fields it needs. The rest is set in the entry once it is there.
var newEntry = component.New(func(c *state.Ctx, p newEntryProps) element.Node {
	made, make := state.UseState(c, fresh{})
	call := link.Do(c, link.Act[string]{Name: "Add", Inline: true, Done: func(name string, _ link.Outcome) { p.done(name) },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			settings := configv1connect.NewConfigServiceClient(conn)
			// Set would write over an entry that has the name already.
			said, err := settings.Validate(ctx, &configv1.ValidateRequest{Profile: p.book.profile, Key: p.table.GetKey(), Input: &configv1.ValidateRequest_Name{Name: name}})
			if err != nil {
				return link.Outcome{}, err
			}
			if said.GetProblem() != "" {
				return link.Outcome{Tone: link.Broke, Said: said.GetProblem(), Field: "name"}, nil
			}
			value, err := icebath.EncodeValue(made.value(p.table))
			if err != nil {
				return link.Outcome{}, err
			}
			for _, x := range needed(p.table) {
				if x.GetKey() == "" {
					continue
				}
				field, err := icebath.EncodeValue(valueOf(x, made.fields[x.GetKey()]))
				if err != nil {
					return link.Outcome{}, err
				}
				said, err := settings.Validate(ctx, &configv1.ValidateRequest{Profile: p.book.profile, Key: icebath.EntryKey(p.table.GetKey(), name, x.GetKey()),
					Input: &configv1.ValidateRequest_Value{Value: field}})
				if err != nil {
					return link.Outcome{}, err
				}
				if said.GetProblem() != "" {
					return link.Outcome{Tone: link.Broke, Said: said.GetProblem(), Field: x.GetKey()}, nil
				}
			}
			key := icebath.EntryKey(p.table.GetKey(), name)
			entry := made.value(p.table)
			ch := &change{profile: p.book.profile, title: p.table.GetTitle(), values: []icebath.SettingValue{{Key: key, Value: entry}},
				touches: []touch{{p.table, tableWith(p.table, name, entry)}}}
			if q := (&asking{page: p.book.page(ch), ch: ch}).settle(ctx, conn); q != nil && !link.Consented(ctx) {
				return link.Outcome{Ask: q}, nil
			}
			saved, err := settings.Set(ctx, &configv1.SetRequest{Profile: p.book.profile, Key: key, Value: value, Consented: ch.agreed})
			if err == nil {
				p.book.Update(func(n notes) notes { return n.took(saved.GetSettings()...) })
			}
			return link.Outcome{}, err
		}})
	entry := p.table.GetEntry()
	out, _ := call.Outcome()
	// problem is why the server refused what is in a field.
	problem := func(field string) error {
		if out.Field != field || call.Pending() {
			return nil
		}
		return wrongWith(out.Said)
	}
	name := state.Bind(made.name, func(next string) { made.name = next; make(made) })
	return box("New "+cmp.Or(entry.GetNoun(), "entry"), func() { p.done("") }, component.Form(component.FormProps[struct{}]{
		Action: func(ctx context.Context, _ struct{}) error {
			err := call.Submit(ctx, strings.TrimSpace(made.name))
			if refused, ok := errors.AsType[link.Outcome](err); ok && refused.Field != "" {
				return nil // The field says it.
			}
			return err
		},
		Render: func(state.Binding[struct{}]) element.Node {
			field := component.Field[string]{Props: component.Props{Label: cmp.Or(entry.GetName(), "Name"), AutoFocus: true}, Required: true, Value: name, Err: problem("name")}
			var first element.Node = component.Input(component.InputProps{TextField: component.TextField{Field: field}})
			if len(entry.GetNames()) > 0 {
				names := []component.Choice[string]{}
				for _, o := range entry.GetNames() {
					if !slices.Contains(entries(p.table), o.GetValue()) {
						names = append(names, optionOf(o))
					}
				}
				first = ui.Select(component.SelectProps[string]{Field: field, Choices: component.Choices[string]{Options: names, Filter: component.Filter{Show: len(names) > 8}}})
			}
			body := []element.Node{first}
			for _, x := range needed(p.table) {
				body = append(body, need(needProps{table: p.table, x: x, problem: problem(x.GetKey()), value: state.Bind(made.fields[x.GetKey()], func(next string) {
					made.fields = maps.Clone(made.fields)
					if made.fields == nil {
						made.fields = map[string]string{}
					}
					made.fields[x.GetKey()] = next
					make(made)
				})}).Key(x.GetKey()))
			}
			return component.Col(component.Props{Gap: 1}, append(body, component.Row(component.Props{Gap: 1}, component.Button(component.ButtonProps{Label: "Add", Submit: true})))...)
		}}))
})

type needProps struct {
	table   *configv1.Setting
	x       *configv1.Setting
	problem error
	value   state.Binding[string]
}

// need asks for one field of a new entry.
var need = component.New(func(c *state.Ctx, p needProps) element.Node {
	x := p.x
	listed := chosen(x)
	options := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.OptionsResponse, error) {
		if !listed {
			return nil, nil
		}
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: icebath.EntryKey(p.table.GetKey(), "new", some(x.GetKey())...)})
	}, p.table.GetKey(), x.GetKey(), listed)
	field := component.Field[string]{Props: component.Props{Label: cmp.Or(x.GetTitle(), "Value")}, Required: true, Value: p.value, Hint: cmp.Or(x.GetDescription(), x.GetBounds()), Err: p.problem}
	if x.GetKind() == configv1.Kind_KIND_LIST {
		field.Hint = strings.TrimSpace(field.Hint + " Put a comma between two of them.")
	}
	if all, _ := options.Value(); all != nil && x.GetKind() != configv1.Kind_KIND_LIST {
		choices := component.Choices[string]{Filter: component.Filter{Show: len(all.GetOptions()) > 8 || all.GetAllowCustom()}}
		for _, o := range all.GetOptions() {
			choices.Options = append(choices.Options, optionOf(o))
		}
		if all.GetAllowCustom() {
			choices.OnCustom, choices.Filter.Placeholder = p.value.Set, "Filter, or type a value"
		}
		return ui.Select(component.SelectProps[string]{Field: field, Choices: choices, Placeholder: p.value.Get()})
	}
	input := component.InputProps{TextField: component.TextField{Field: field, Placeholder: x.GetZero()}}
	if x.GetSecret() {
		input.Mask = '•'
	}
	return component.Input(input)
})
