package settings

import (
	"context"
	"errors"
	"maps"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// add asks for a new table entry and calls done with its name after saving it.
func (d desk) add(all *catalog, table *configv1.Setting, done func(name string)) {
	d.env.Dialog(kit.Dialog{Title: kit.T("Add to %s", table.GetTitle()), Width: 84, Body: func(shut func()) element.Node {
		return fenced(nil, addForm(addProps{desk: d, all: all, table: table, shut: shut, done: done}))
	}})
}

type addProps struct {
	desk
	all   *catalog
	table *configv1.Setting
	shut  func()
	done  func(name string)
}

// addForm asks for a new entry's name and required fields, and shows the other fields on request. The server accepts only a whole
// entry, so the entry is checked and saved as one value.
var addForm = component.New(func(c *state.Ctx, props addProps) element.Node {
	table := props.table
	name, setName := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	more, setMore := state.UseState(c, false)
	send := useSending(c)
	problem := useName(c, props.desk, table, name, "")
	set := func(key, value string) {
		next := maps.Clone(values)
		next[key] = value
		setValues(next)
	}

	value, wrong := entryValue(table, values)
	encoded := ""
	if wrong == nil {
		encoded, wrong = icebath.EncodeValue(value)
	}
	verdict := useCheck(c, props.desk, icebath.EntryKey(table.GetKey(), name), draft{value: encoded},
		name != "" && len(values) > 0 && wrong == nil)

	save := func() {
		if name == "" || wrong != nil {
			return
		}
		send.run(func(ctx context.Context) error {
			// Saving over an entry with the same name would replace its contents, so the name is checked once more.
			free, err := props.api().Validate(ctx, &configv1.ValidateRequest{
				Profile: props.profile, Key: table.GetKey(), Input: &configv1.ValidateRequest_Name{Name: name},
			})
			if err != nil {
				return err
			}
			if free.GetProblem() != "" {
				return errors.New(free.GetProblem())
			}
			values := []icebath.SettingValue{{Key: icebath.EntryKey(table.GetKey(), name), Value: icebath.Encoded(encoded)}}
			return props.save(ctx, table.GetTitle(), consentOf(table, value), values, func() {
				props.shut()
				props.done(name)
				if hasFields(table) {
					props.env.Push(name, entryPage(entryProps{desk: props.desk, table: table.GetKey(), name: name, done: func() { props.done(name) }}))
				}
			})
		})
	}

	fields := []element.Node{nameField(table, kit.Or(table.GetEntry().GetName(), kit.T("Name")), name, setName, save), problem}
	declared, hidden := table.GetEntry().GetFields(), 0
	for _, f := range declared {
		if f.GetCustom() || f.GetInternal() {
			continue
		}
		if f.GetKey() != "" && !f.GetNeed() && !more {
			hidden++
			continue
		}
		fields = append(fields, element.Fragment(addField(addFieldProps{
			desk: props.desk, table: table, name: name, field: f, values: values, set: set, all: setValues,
		})).Key(f.GetKey()))
	}
	if len(declared) == 0 {
		fields = append(fields, component.TextArea(component.TextAreaProps{
			TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Value")}, Hint: kit.T("Text, a number, or YAML on as many lines as you need."),
				Value: state.Bind(values[""], func(next string) { set("", next) }),
			}},
			Rows: 2, MaxRows: 10, ExternalEditor: true,
		}))
	}
	said := checked(verdict)
	if wrong != nil {
		said = kit.Toned(kit.Said(wrong), style.Danger)
	}
	return component.Col(component.Props{Style: style.Style{Gap: 1, MinHeight: style.Zero}, Listeners: savesWith(save)}, append(fields,
		kit.Buttons(kit.Action{
			Label: kit.N(hidden, "Show %d more field", "Show %d more fields", hidden), Hidden: hidden == 0, Do: func() { setMore(true) },
		}),
		said,
		props.refused(send.err, table, props.shut),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off}, busyMark(send.busy), kit.Buttons(
			kit.Action{Label: kit.T("Close"), Do: props.shut},
			kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Primary: true, Tone: style.Primary, Disabled: send.busy || name == "" || wrong != nil, Do: save},
		)),
	)...)
})

// entryValue builds a new entry's value from the text typed for its fields. It omits empty fields.
func entryValue(table *configv1.Setting, values map[string]string) (any, error) {
	if len(table.GetEntry().GetFields()) == 0 {
		return readYAML("", values[""])
	}
	if field := single(table); field != nil {
		return fieldValue(field, values[""])
	}
	whole := map[string]any{}
	for _, f := range table.GetEntry().GetFields() {
		typed := values[f.GetKey()]
		if typed == "" {
			continue
		}
		value, err := fieldValue(f, typed)
		if err != nil {
			return nil, err
		}
		// A group's fields are inside a mapping with the group's name.
		at, parts := whole, icebath.KeySegments(f.GetKey())
		for _, group := range parts[:len(parts)-1] {
			next, ok := at[group].(map[string]any)
			if !ok {
				next = map[string]any{}
				at[group] = next
			}
			at = next
		}
		at[parts[len(parts)-1]] = value
	}
	return whole, nil
}

// fieldValue reads the text typed for a field according to the field's kind. A number stays text, and the server reads its unit.
func fieldValue(f *configv1.Setting, typed string) (any, error) {
	switch f.GetKind() {
	case configv1.Kind_KIND_TOGGLE:
		return typed == "true", nil
	case configv1.Kind_KIND_LIST:
		items := []any{}
		for _, line := range strings.Split(typed, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				items = append(items, itemOf(f, line))
			}
		}
		return items, nil
	case configv1.Kind_KIND_TABLE:
		value, err := readYAML(f.GetTitle(), typed)
		if value == nil {
			value = map[string]any{}
		}
		return value, err
	}
	return typed, nil
}

// readYAML reads a value of any kind from YAML.
func readYAML(title, typed string) (any, error) {
	encoded, err := onOneLine(typed)
	if err != nil {
		if title != "" {
			err = errors.New(title + ": " + err.Error())
		}
		return nil, err
	}
	return icebath.DecodeValue(encoded)
}

// consentOf returns the consent text for the first toggle that a new entry turns on.
func consentOf(table *configv1.Setting, value any) string {
	whole, _ := value.(map[string]any)
	for _, f := range table.GetEntry().GetFields() {
		if on, _ := whole[f.GetKey()].(bool); on && f.GetConsent() != "" {
			return f.GetConsent()
		}
	}
	return ""
}

type addFieldProps struct {
	desk
	table  *configv1.Setting
	name   string // Entry name as typed so far
	field  *configv1.Setting
	values map[string]string
	set    func(key, value string)
	all    func(map[string]string)
}

// addField returns the input for a new entry's field.
func addField(props addFieldProps) element.Node {
	f := props.field
	key := f.GetKey()
	value := state.Bind(props.values[key], func(next string) { props.set(key, next) })
	label := kit.Or(f.GetTitle(), kit.T("Value"))
	field := component.Field[string]{
		Props: component.Props{Label: label}, Hint: joined(kit.Or(f.GetDescription(), f.GetHelp()), rules(f)), Value: value, Required: f.GetNeed(),
	}
	text := component.TextField{Field: field, Placeholder: f.GetZero()}
	options := f.GetOptions()
	if len(options) == 0 {
		options = f.GetNames()
	}
	switch kind := f.GetKind(); {
	case kind == configv1.Kind_KIND_TOGGLE:
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: label}, Hint: field.Hint,
			Value: state.Bind(kit.Or(props.values[key], icebath.ValueText(f.GetDefaultValue())) == "true", func(on bool) {
				props.set(key, either(on, "true", "false"))
			}),
		}})
	case kind == configv1.Kind_KIND_LIST && len(options) > 0:
		var chosen []string
		if props.values[key] != "" {
			chosen = strings.Split(props.values[key], "\n")
		}
		return component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: label, Style: style.Style{MaxHeight: 10}}, Hint: field.Hint, Required: f.GetNeed(),
				Value: state.Bind(chosen, func(next []string) { props.set(key, strings.Join(next, "\n")) }),
			},
			Choices: component.Choices[string]{Options: choicesOf(options, ""), Filter: component.Filter{Show: len(options) > 8}},
		})
	case kind == configv1.Kind_KIND_LIST || kind == configv1.Kind_KIND_TABLE:
		text.Placeholder = either(kind == configv1.Kind_KIND_LIST, kit.T("One per line"), kit.T("name: value, one per line"))
		area := component.TextArea(component.TextAreaProps{TextField: text, Rows: 2, MaxRows: 8, ExternalEditor: true})
		if f.GetPicks() == "" {
			return area
		}
		return component.Col(component.Props{}, area, props.picker(label, func(o *configv1.Option) string {
			return strings.TrimPrefix(props.values[key]+"\n"+o.GetValue(), "\n")
		}))
	case f.GetPicks() != "":
		return component.Col(component.Props{}, component.Input(component.InputProps{TextField: text}),
			props.picker(label, (*configv1.Option).GetValue))
	case len(options) > 0:
		return component.Select(component.SelectProps[string]{
			Field: field,
			Choices: component.Choices[string]{
				Options: choicesOf(options, kit.Or(f.GetDefaultShown(), f.GetZero(), kit.T("Not set"))), Filter: component.Filter{Show: len(options) > 8},
				OnCustom: customFor(f, value.Set),
			},
		})
	}
	in := component.InputProps{TextField: text, Suggestions: f.GetStarts()}
	if f.GetSecret() || props.table.GetSecret() {
		in.Mask = '•'
	}
	return component.Input(in)
}

// customFor returns the function that accepts typed text instead of an option, or nil if the field allows only its options.
func customFor(f *configv1.Setting, take func(string)) func(string) {
	if len(f.GetOptions()) > 0 {
		return nil
	}
	return take
}

// picker returns the button that opens a field's choices. A choice also fills in the other fields that it sets.
func (p addFieldProps) picker(label string, taken func(*configv1.Option) string) element.Node {
	entry := icebath.EntryKey(p.table.GetKey(), kit.Or(p.name, "new"))
	return kit.Buttons(kit.Action{Label: kit.T("Choose"), Do: func() {
		p.env.PickOption(kit.OptionPick{
			Title: label, Picks: p.field.GetPicks(), Key: entry + "." + p.field.GetKey(),
			Pick: func(_ context.Context, o *configv1.Option) error {
				next := maps.Clone(p.values)
				next[p.field.GetKey()] = taken(o)
				for key, value := range o.GetSets() {
					if field, ok := strings.CutPrefix(key, entry+"."); ok {
						next[field] = icebath.ValueText(value)
					}
				}
				p.all(next)
				return nil
			},
		})
	}})
}
