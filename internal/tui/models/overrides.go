package models

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// automatic is what a field without an override shows.
const automatic = "Automatic"

// target is what overrides apply to: a model, or every model of a provider when model is empty.
type target struct{ provider, model string }

func targetOf(l *providerv1.Limit) target { return target{l.GetProvider(), l.GetModel()} }

// overrides lists where the person corrected what the server knows about a model, such as its context window.
var overrides = component.View(func(c *state.Ctx) element.Node {
	editing, edit := state.UseState[*providerv1.Limit](c, nil)
	adding, add := state.UseState(c, false)
	providers := useProviders(c)
	limits := link.Load(c, func(ctx context.Context, conn link.Conn) (*providerv1.LimitsResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).Limits(ctx, &providerv1.LimitsRequest{})
	})
	remove := link.Do(c, link.Act[target]{Name: "Remove the overrides", Done: func(target, link.Outcome) { limits.Reload() },
		Ask: func(t target) *link.Question {
			return &link.Question{Title: "Remove the overrides of " + cmp.Or(t.model, "every model of "+t.provider) + "?", Text: "The server goes by what it finds out about the model again.", Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
			_, err := providerv1connect.NewProviderServiceClient(conn).RemoveLimit(ctx, &providerv1.RemoveLimitRequest{Provider: t.provider, Model: t.model})
			return link.Outcome{}, err
		}})
	return signin.Steady("limits", limits, func(all *providerv1.LimitsResponse) element.Node {
		more := ui.Can("Correct a model", "a", func() { add(true) })
		var dialog element.Node
		switch {
		case editing != nil:
			dialog = signin.Frame("Overrides of "+cmp.Or(editing.GetModel(), "every model"), func() { edit(nil) }, limitFields(limitProps{limit: editing, fields: all.GetFields(), saved: limits.Reload}))
		case adding:
			known, _ := providers.Value()
			dialog = signin.Frame("Which model?", func() { add(false) }, choosingModel(choosingModelProps{all: known, pick: func(t target) {
				add(false)
				for _, l := range all.GetLimits() {
					if targetOf(l) == t {
						edit(l)
						return
					}
				}
				edit(&providerv1.Limit{Provider: t.provider, Model: t.model})
			}}))
		}
		return ui.Page(nil, ui.Browse(ui.Browser[*providerv1.Limit]{Label: "Model overrides", Items: all.GetLimits(), Page: []ui.Command{more},
			Key: func(l *providerv1.Limit) string { return l.GetProvider() + ":" + l.GetModel() },
			Row: func(l *providerv1.Limit) ui.Row {
				return ui.Row{Name: cmp.Or(l.GetModel(), "Every model"), About: "through " + cmp.Or(l.GetProviderTitle(), l.GetProvider()), Status: strconv.Itoa(len(set(l, all.GetFields()))) + " set"}
			},
			Commands: func(l *providerv1.Limit) []ui.Command {
				return []ui.Command{ui.Can("Change them", "e", func() { edit(l) }), ui.Do("Remove", "d", remove, targetOf(l))}
			},
			Detail: func(l *providerv1.Limit) element.Node {
				var facts []ui.Fact
				for _, f := range set(l, all.GetFields()) {
					facts = append(facts, ui.Fact{Label: f.GetTitle(), Value: held(l, f), Notes: some(f.GetAbout())})
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("No overrides", "The server finds out by itself what a model can do. When it is wrong, such as about the context window, correct it here.", more)}), dialog)
	})
})

// fieldOf returns the message field a LimitField describes, nil for one this client's protocol does not have.
func fieldOf(l *providerv1.Limit, f *providerv1.LimitField) protoreflect.FieldDescriptor {
	return l.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(f.GetName()))
}

// set returns the fields that hold an override.
func set(l *providerv1.Limit, fields []*providerv1.LimitField) []*providerv1.LimitField {
	return slices.DeleteFunc(slices.Clone(fields), func(f *providerv1.LimitField) bool {
		d := fieldOf(l, f)
		return d == nil || !l.ProtoReflect().Has(d)
	})
}

// held returns the value of a field in words.
func held(l *providerv1.Limit, f *providerv1.LimitField) string {
	d, m := fieldOf(l, f), l.ProtoReflect()
	if d == nil || !m.Has(d) {
		return automatic
	}
	switch f.GetKind() {
	case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
		return map[bool]string{true: "On", false: "Off"}[m.Get(d).Bool()]
	case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
		return strings.Join(names(m.Get(d).List()), ", ")
	}
	return m.Get(d).String()
}

func names(l protoreflect.List) []string {
	all := make([]string, l.Len())
	for i := range all {
		all[i] = l.Get(i).String()
	}
	return all
}

// with returns l with a field set to what text says, or automatic when text is empty.
func with(l *providerv1.Limit, f *providerv1.LimitField, text string) (*providerv1.Limit, error) {
	next := proto.CloneOf(l)
	d, m := fieldOf(next, f), next.ProtoReflect()
	m.Clear(d)
	if text = strings.TrimSpace(text); text == "" || text == automatic {
		return next, nil
	}
	switch f.GetKind() {
	case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
		m.Set(d, protoreflect.ValueOfBool(text == "On"))
	case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, link.Outcome{Tone: link.Broke, Said: f.GetTitle() + " is a whole number of tokens, or empty for automatic."}
		}
		m.Set(d, protoreflect.ValueOfInt64(n))
	case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
		list := m.Mutable(d).List()
		for name := range strings.FieldsFuncSeq(text, func(r rune) bool { return r == ',' || r == ' ' }) {
			list.Append(protoreflect.ValueOfString(name))
		}
	default:
		m.Set(d, protoreflect.ValueOfString(text))
	}
	return next, nil
}

// choicesOf returns the values a field goes through, empty for one the person types.
func choicesOf(f *providerv1.LimitField) []string {
	switch {
	case f.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
		return []string{automatic, "On", "Off"}
	case len(f.GetChoices()) > 0:
		return append([]string{automatic}, f.GetChoices()...)
	}
	return nil
}

// entered is a new value for a field.
type entered struct{ field, text string }

type limitProps struct {
	limit  *providerv1.Limit
	fields []*providerv1.LimitField
	saved  func()
}

// limitFields edits the overrides of a model. Enter turns a field with fixed values to the next one, and opens the others to type in.
var limitFields = component.New(func(c *state.Ctx, p limitProps) element.Node {
	now, keep := state.UseState(c, p.limit)
	typing, open := state.UseState(c, "")
	text, write := state.UseState(c, "")
	list := state.UseRef(c, component.ListHandle{})
	fields := slices.DeleteFunc(slices.Clone(p.fields), func(f *providerv1.LimitField) bool { return fieldOf(now, f) == nil })
	named := func(name string) *providerv1.LimitField {
		return fields[slices.IndexFunc(fields, func(f *providerv1.LimitField) bool { return f.GetName() == name })]
	}
	save := link.Do(c, link.Act[entered]{Name: "Save the override", Inline: true, Done: func(entered, link.Outcome) { open(""); p.saved() },
		Call: func(ctx context.Context, conn link.Conn, e entered) (link.Outcome, error) {
			next, err := with(now, named(e.field), e.text)
			if err != nil {
				return link.Outcome{}, err
			}
			done, err := providerv1connect.NewProviderServiceClient(conn).SetLimit(ctx, &providerv1.SetLimitRequest{Limit: next})
			if err == nil {
				keep(done.GetLimit())
			}
			return link.Outcome{}, err
		}})
	if typing != "" {
		f := named(typing)
		send := func() { save.Run(entered{typing, text}) }
		hint := f.GetAbout()
		if f.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST {
			hint += " Put commas between them."
		}
		return component.Col(component.Props{Gap: 1}, arrivingInput(component.TextField{Field: component.Field[string]{Props: component.Props{Label: f.GetTitle()}, Hint: hint, Value: state.Bind(text, write), ReadOnly: save.Pending()},
			Placeholder: automatic, OnSubmit: func(string) { send() }}), ui.Outcome(save), ui.Buttons(true, ui.Can("Save", "enter", send), ui.Can("Back", "", func() { save.Clear(); open("") })))
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Outcome(save), signin.ArrivingList(list, component.ListProps[*providerv1.LimitField]{
		Collection: component.Collection[*providerv1.LimitField]{Props: component.Props{Label: "Overrides", MinHeight: style.Cells(min(len(fields), 12))}, Ref: list, Items: fields,
			ItemKey: (*providerv1.LimitField).GetName, ItemText: (*providerv1.LimitField).GetTitle,
			OnActivate: func(e component.Entry[*providerv1.LimitField]) {
				choices := choicesOf(e.Item)
				if len(choices) == 0 {
					write("")
					if held(now, e.Item) != automatic {
						write(held(now, e.Item))
					}
					save.Clear()
					open(e.Key)
					return
				}
				save.Run(entered{e.Key, choices[(slices.Index(choices, held(now, e.Item))+1)%len(choices)]})
			}},
		Render: func(e component.Entry[*providerv1.LimitField]) element.Node {
			mark := ui.Plain
			if on, going := save.On(); going && on.field == e.Key {
				mark = ui.Working
			}
			value := element.Node(ui.Quiet(automatic, width(12)))
			if v := held(now, e.Item); v != automatic {
				value = component.Text(v, ui.Line, width(12))
			}
			return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(mark), component.Text(e.Item.GetTitle(), ui.Line, width(28)), value, ui.Quiet(e.Item.GetAbout(), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
		}}), ui.Quiet("Enter changes a value, and each change saves at once.", ui.Line))
})

type choosingModelProps struct {
	all  *providerv1.ListResponse
	pick func(target)
}

// choosingModel picks a model to correct, or every model of a provider.
var choosingModel = component.New(func(c *state.Ctx, p choosingModelProps) element.Node {
	words, list := link.Words(c), state.UseRef(c, component.ListHandle{})
	return signin.Steady("models", setup.LoadModels(c, "", p.all.GetProviders()), func(all setup.Offered) element.Node {
		var rows []setup.Listed
		last := ""
		for _, m := range all.Models {
			if m.Provider != last {
				last = m.Provider
				rows = append(rows, setup.Listed{Model: &providerv1.Model{Title: "Every model of " + m.ProviderTitle}, Provider: m.Provider, ProviderTitle: m.ProviderTitle})
			}
			rows = append(rows, m)
		}
		if len(rows) == 0 {
			return ui.Status(ui.Attention, strings.TrimSpace("No connected provider lists a model. "+strings.Join(all.Notes, " ")))
		}
		return signin.ArrivingList(list, component.ListProps[setup.Listed]{Collection: component.Collection[setup.Listed]{
			Props: component.Props{Label: "Models", MinHeight: style.Cells(min(len(rows)+1, 12))}, Ref: list, Items: rows, ItemKey: setup.Listed.Key, Selected: state.Default(rows[0].Key()),
			ItemText: func(m setup.Listed) string { return m.GetId() + " " + m.GetTitle() + " " + m.ProviderTitle }, Filter: component.Filter{Show: len(rows) > 8, Placeholder: "Press / to search"},
			OnActivate: func(e component.Entry[setup.Listed]) { p.pick(target{e.Item.Provider, e.Item.GetId()}) }},
			Group:  func(m setup.Listed) string { return m.ProviderTitle },
			Render: func(e component.Entry[setup.Listed]) element.Node { return setup.ModelRow(words, ui.Plain, e.Item) }})
	})
})
