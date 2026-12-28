package secrets

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Field keys that every item has.
const (
	labelKey  = "label"
	originKey = "origin"
)

// openItem opens an item's page. The fields argument lists the fields that every item has.
func (d desk) openItem(i *vaultv1.Item, fields []*vaultv1.Field) {
	d.push(i.GetLabel(), itemPage(itemProps{desk: d, handle: i.GetHandle(), fields: fields, leave: func() { d.env.Back() }}))
}

// removeItem returns the action that removes an item from the profile's own vault and then calls leave.
func (d desk) removeItem(i *vaultv1.Item, leave func()) kit.Action {
	return kit.Action{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !i.GetLocal(),
		Confirm: kit.T("Permanently remove %s from the vault? This deletes its password and everything else in it, and the agent can no longer fill it in.",
			i.GetLabel()),
		Run: func(ctx context.Context) error {
			answer, err := d.vault().Remove(ctx, &vaultv1.RemoveRequest{Profile: d.profile, Handle: i.GetHandle(), RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			tone := style.Success
			if !answer.GetRemoved() {
				tone = style.Warning
			}
			d.env.Notify(tone, i.GetLabel(), answer.GetNote())
			d.changed()
			if leave != nil {
				leave()
			}
			return nil
		}}
}

// itemProps are the props of itemPage.
type itemProps struct {
	desk
	handle string
	fields []*vaultv1.Field // Fields that every item has
	leave  func()
}

// itemPage is the page about one item. A secret field only shows whether it has a value.
var itemPage = component.New(func(c *state.Ctx, props itemProps) element.Node {
	found := kit.UseQuery(c, func(ctx context.Context) (*vaultv1.ItemResponse, error) {
		return props.vault().Item(ctx, &vaultv1.ItemRequest{Profile: props.profile, Handle: props.handle})
	}, props.handle, props.profile)
	below := props.changed
	d := props.desk.also(found.Reload)
	return kit.Load(found, func(r *vaultv1.ItemResponse) element.Node {
		i := r.GetItem()
		// A removed item cannot be loaded again, so only the page below this page reloads.
		remove := desk{env: d.env, profile: d.profile, changed: below}
		codes := ""
		if i.GetOtp() {
			codes = kit.T("Also filled in")
		}
		rows := itemRows(i, r.GetValues(), props.fields)
		var fields element.Node
		if i.GetLocal() {
			fields = fieldsTable(fieldsProps{desk: d, item: i, rows: rows})
		} else {
			fields = kit.Quiet(kit.T("This item is stored in %s and can only be changed there.", i.GetSource()))
		}
		return column(
			toolbar([]kit.Action{remove.removeItem(i, props.leave), {Label: kit.T("Close"), Do: props.leave}}),
			kit.Facts(
				kit.Fact{Label: kit.T("Name"), Value: i.GetLabel()},
				kit.Fact{Label: kit.T("Kind"), Value: kindTitle(nil, i.GetKind())},
				kit.Fact{Label: kit.T("Site"), Value: i.GetOrigin()},
				kit.Fact{Label: kit.T("Signs in as"), Value: i.GetIdentifier()},
				kit.Fact{Label: kit.T("One-time codes"), Value: codes},
				kit.Fact{Label: kit.T("Stored in"), Value: i.GetSource()},
				kit.Fact{Label: kit.T("Handle"), Value: i.GetHandle(), Hint: kit.T("The agent uses this handle to refer to the item.")},
			),
			fields,
		)
	})
})

// itemRows returns an item's fields with their values: the name and the site first, then the fields for its kind.
func itemRows(i *vaultv1.Item, values []*vaultv1.Value, fields []*vaultv1.Field) []*vaultv1.Value {
	var out []*vaultv1.Value
	for _, f := range fields {
		value := ""
		switch f.GetKey() {
		case labelKey:
			value = i.GetLabel()
		case originKey:
			value = i.GetOrigin()
		}
		out = append(out, &vaultv1.Value{Field: f, Value: value, Set: value != ""})
	}
	return append(out, values...)
}

// valueWords returns a field's value as display text. For a secret it only says whether a value is set.
func valueWords(v *vaultv1.Value) string {
	switch {
	case !v.GetSet():
		return kit.T("Not set")
	case v.GetField().GetSecret():
		return kit.T("Set, never shown")
	}
	return choiceTitle(v.GetField(), v.GetValue())
}

// choiceTitle returns the title for a field's value, or the value itself if it is not one of the field's choices.
func choiceTitle(f *vaultv1.Field, value string) string {
	for _, o := range f.GetChoices() {
		if o.GetValue() == value {
			return o.GetTitle()
		}
	}
	return value
}

// fieldsProps are the props of fieldsTable.
type fieldsProps struct {
	desk
	item *vaultv1.Item
	rows []*vaultv1.Value
}

// fieldsTable shows an item's fields in a table and lets the user change them one at a time.
var fieldsTable = component.New(func(c *state.Ctx, props fieldsProps) element.Node {
	key := func(v *vaultv1.Value) string { return v.GetField().GetKey() }
	return lead(kit.Table(kit.TableProps[*vaultv1.Value]{
		Label: kit.T("Fields"), Items: props.rows, Key: key, Selected: useRow(c, props.rows, key), NoSort: true,
		Columns: []kit.Column[*vaultv1.Value]{
			{Title: kit.T("Field"), Width: style.Fr(2), Text: func(v *vaultv1.Value) string { return v.GetField().GetTitle() }},
			{Title: kit.T("Value"), Width: style.Fr(3), Text: valueWords},
		},
		OnOpen: func(v *vaultv1.Value) { props.edit(props.item, v) },
		Actions: func(v *vaultv1.Value) []kit.Action {
			f := v.GetField()
			return []kit.Action{
				{Label: kit.T("Change"), Key: "e", Do: func() { props.edit(props.item, v) }},
				{Label: kit.T("Clear"), Key: "x", Tone: style.Danger, Hidden: f.GetRequired() || !v.GetSet(),
					Confirm: kit.T("Delete the \"%s\" value from %s?", f.GetTitle(), props.item.GetLabel()),
					Run:     func(ctx context.Context) error { return props.change(ctx, props.item, f, "") }},
			}
		},
	}))
})

// change saves a new value for an item's field.
func (d desk) change(ctx context.Context, i *vaultv1.Item, f *vaultv1.Field, value string) error {
	answer, err := d.vault().Change(ctx, &vaultv1.ChangeRequest{Profile: d.profile, Handle: i.GetHandle(), Field: f.GetKey(), Value: value})
	if err == nil {
		d.done(answer.GetItem().GetLabel(), answer.GetNote())
	}
	return err
}

// edit asks for a new value for an item's field.
func (d desk) edit(i *vaultv1.Item, v *vaultv1.Value) {
	f := v.GetField()
	save := func(ctx context.Context, value string) error { return d.change(ctx, i, f, value) }
	if len(f.GetChoices()) > 0 {
		options := make([]kit.Choice, len(f.GetChoices()))
		for n, o := range f.GetChoices() {
			options[n] = kit.Choice{Value: o.GetValue(), Label: o.GetTitle()}
			if o.GetValue() == v.GetValue() {
				options[n].Badge = kit.T("Current")
			}
		}
		d.env.Choose(kit.Choosing{Title: f.GetTitle(), Options: options, Pick: save})
		return
	}
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Change %s", i.GetLabel()), Label: f.GetTitle(), Hint: f.GetAbout(), Value: v.GetValue(), Secret: f.GetSecret(),
		Yes: kit.T("Save"), Submit: save,
	})
}

// addProps are the props of addPage.
type addProps struct {
	desk
	kinds  []*vaultv1.Kind
	fields []*vaultv1.Field // Fields that every item has
	start  string           // Details already entered: a kind, a name, a site and fields as field=value
	added  func(*vaultv1.Item)
	leave  func()
}

// started reads the details already entered for a new item. It leaves out secret values, so that the user types them into a masked field.
func started(kinds []*vaultv1.Kind, start string) (*vaultv1.Kind, map[string]string) {
	values, words := map[string]string{}, split(start)
	if len(words) == 0 {
		return nil, values
	}
	at := slices.IndexFunc(kinds, func(k *vaultv1.Kind) bool {
		return strings.EqualFold(k.GetKind(), words[0]) || strings.EqualFold(k.GetNoun(), words[0])
	})
	if at < 0 {
		return nil, values
	}
	for n, word := range words[1:] {
		name, value, pair := strings.Cut(word, "=")
		switch {
		case n == 0:
			values[labelKey] = word
		case n == 1:
			values[originKey] = word
		case pair && slices.ContainsFunc(kinds[at].GetFields(), func(f *vaultv1.Field) bool { return f.GetKey() == name && !f.GetSecret() }):
			values[name] = value
		}
	}
	return kinds[at], values
}

// addPage asks for a new item's kind and then for its details, in the steps that the server defines.
var addPage = component.New(func(c *state.Ctx, props addProps) element.Node {
	d := props.desk
	kind0, values0 := started(props.kinds, props.start)
	kind, setKind := state.UseState(c, kind0)
	values, setValues := state.UseState(c, values0)
	at, setAt := state.UseState(c, 0)
	if kind == nil {
		return column(
			kit.Quiet(kit.T("What should the agent be able to fill in?")),
			component.List(component.ListProps[*vaultv1.Kind]{
				Collection: component.Collection[*vaultv1.Kind]{
					Props: component.Props{Label: kit.T("Kind of item"), AutoFocus: true, Style: kit.Fill},
					Items: props.kinds, ItemKey: (*vaultv1.Kind).GetKind, ItemText: (*vaultv1.Kind).GetTitle,
					OnActivate: func(e component.Entry[*vaultv1.Kind]) { setKind(e.Item) },
				},
				Render: func(e component.Entry[*vaultv1.Kind]) element.Node {
					return component.Row(component.Props{Gap: 2},
						component.Text(e.Item.GetTitle(), style.Style{Width: 12, FlexShrink: style.Off}), kit.Quiet(e.Item.GetAbout()))
				},
			}),
			toolbar([]kit.Action{{Label: kit.T("Cancel"), Do: props.leave}}),
		)
	}

	steps := kind.GetSteps()
	at = min(at, len(steps)-1)
	last := at == len(steps)-1
	fields := stepFields(slices.Concat(props.fields, kind.GetFields()), steps[at], values)
	next := func(ctx context.Context) error {
		if err := incomplete(fields, values); err != nil {
			return err
		}
		if !last {
			setAt(at + 1)
			return nil
		}
		held := maps.Clone(values)
		delete(held, labelKey)
		delete(held, originKey)
		answer, err := d.vault().Add(ctx, &vaultv1.AddRequest{
			Profile: d.profile, Kind: kind.GetKind(), Label: values[labelKey], Origin: values[originKey], Values: held, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		// The typed values are cleared once they are saved.
		setValues(map[string]string{})
		d.done(answer.GetItem().GetLabel(), answer.GetNote())
		props.added(answer.GetItem())
		return nil
	}
	content := make([]element.Node, len(fields))
	for i, f := range fields {
		value := state.Bind(values[f.GetKey()], func(text string) {
			all := maps.Clone(values)
			all[f.GetKey()] = text
			setValues(all)
		})
		if len(f.GetChoices()) == 0 {
			content[i] = entry(entryProps{
				label: f.GetTitle(), hint: f.GetAbout(), secret: f.GetSecret(), required: f.GetRequired(), first: i == 0, value: value,
			}).Key(f.GetKey())
			continue
		}
		options := make([]component.Choice[string], len(f.GetChoices()))
		for n, o := range f.GetChoices() {
			options[n] = component.Choice[string]{Item: component.Item{Label: o.GetTitle()}, Value: o.GetValue()}
		}
		content[i] = component.RadioGroup(component.RadioGroupProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Key: f.GetKey(), Label: f.GetTitle(), AutoFocus: i == 0}, Hint: f.GetAbout(),
				Required: f.GetRequired(), Value: value,
			},
			Choices: component.Choices[string]{Options: options},
		})
	}
	yes := ""
	if last {
		yes = kit.T("Save")
	}
	return stepper(stepProps{
		at: at, of: len(steps), title: stepTitle(kind, at), intro: steps[at].GetIntro(), content: content, yes: yes,
		next: next, back: func() { setAt(at - 1) }, leave: props.leave,
	})
})

// stepTitle returns the title for a step. The first step asks for the name and the site, and the others ask for the kind's own fields.
func stepTitle(kind *vaultv1.Kind, at int) string {
	if at == 0 {
		return kit.T("Name and site")
	}
	return kind.GetTitle()
}

// stepFields returns a step's fields. An account's identifier field takes the title of the chosen identifier type.
func stepFields(all []*vaultv1.Field, step *vaultv1.Step, values map[string]string) []*vaultv1.Field {
	var out []*vaultv1.Field
	for _, key := range step.GetKeys() {
		at := slices.IndexFunc(all, func(f *vaultv1.Field) bool { return f.GetKey() == key })
		if at < 0 {
			continue
		}
		f := all[at]
		if kinds := slices.IndexFunc(all, func(f *vaultv1.Field) bool { return f.GetKey() == "identifier_type" }); key == "identifier" && kinds >= 0 {
			if chosen := values["identifier_type"]; chosen != "" {
				f = &vaultv1.Field{Key: key, Required: f.GetRequired(), Secret: f.GetSecret(), Title: choiceTitle(all[kinds], chosen), About: f.GetAbout()}
			}
		}
		out = append(out, f)
	}
	return out
}

// incomplete returns an error if a required field is empty or the site is not a web address. Otherwise it returns nil.
func incomplete(fields []*vaultv1.Field, values map[string]string) error {
	for _, f := range fields {
		value := strings.TrimSpace(values[f.GetKey()])
		if f.GetRequired() && value == "" {
			return errors.New(kit.T("Enter a value for \"%s\".", f.GetTitle()))
		}
		if f.GetKey() == originKey && !strings.HasPrefix(strings.ToLower(value), "https://") && !strings.HasPrefix(strings.ToLower(value), "http://") {
			return errors.New(f.GetAbout())
		}
	}
	return nil
}
