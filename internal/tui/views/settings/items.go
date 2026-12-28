package settings

import (
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type itemsProps struct {
	desk
	setting *configv1.Setting
	items   []any
	set     func([]any)
	choices bool // The items come from a list of choices
}

// itemList edits a list setting's items. It adds, changes and removes them, and moves them if their order matters.
var itemList = component.New(func(c *state.Ctx, props itemsProps) element.Node {
	s, items := props.setting, props.items
	selected, setSelected := state.UseState(c, "0")
	text, setText := state.UseState(c, "")
	editing, setEditing := state.UseState(c, -1)
	field := state.UseRef(c, component.TextHandle{})

	at, err := strconv.Atoi(selected)
	if err != nil || at >= len(items) {
		at = len(items) - 1
	}
	remove := func() {
		if at >= 0 {
			props.set(slices.Delete(slices.Clone(items), at, at+1))
			setEditing(-1)
			setSelected(strconv.Itoa(max(min(at, len(items)-2), 0)))
		}
	}
	move := func(by int) {
		to := at + by
		if at < 0 || to < 0 || to >= len(items) {
			return
		}
		next := slices.Clone(items)
		next[at], next[to] = next[to], next[at]
		props.set(next)
		setSelected(strconv.Itoa(to))
	}
	change := func() {
		if at >= 0 && !props.choices {
			setEditing(at)
			setText(said(items[at]))
			field.Current.Focus()
		}
	}
	take := func(typed string) {
		if typed = strings.TrimSpace(typed); typed == "" {
			return
		}
		item := itemOf(s, typed)
		if editing >= 0 && editing < len(items) {
			next := slices.Clone(items)
			next[editing] = item
			props.set(next)
		} else {
			props.set(append(slices.Clone(items), item))
			setSelected(strconv.Itoa(len(items)))
		}
		setEditing(-1)
		setText("")
	}

	var rows element.Node = kit.Quiet(kit.Or(s.GetZero(), kit.T("This list is empty.")))
	if len(items) > 0 {
		rows = component.Col(component.Props{FlexShrink: style.Off, Listeners: event.Listeners{Handlers: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
			switch {
			case ev.DefaultPrevented():
				return
			case ev.Matches("d"), ev.Matches("delete"):
				remove()
			case ev.Matches("e"):
				change()
			case s.GetOrdered() && ev.Matches("alt+up"):
				move(-1)
			case s.GetOrdered() && ev.Matches("alt+down"):
				move(1)
			default:
				return
			}
			ev.PreventDefault()
			ev.StopPropagation()
		}}}},
			component.List(component.ListProps[any]{
				Collection: component.Collection[any]{
					Props: component.Props{Label: s.GetTitle(), Style: style.Style{Height: style.Cells(min(len(items), 6))}},
					Items: items, ItemText: said, Selected: state.Bind(strconv.Itoa(at), setSelected),
					OnActivate: func(component.Entry[any]) { change() },
				},
				Render: func(e component.Entry[any]) element.Node {
					return component.Text(kit.Number(e.Index+1)+". "+titleIn(s, said(e.Item)), style.Style{TextWrap: style.WrapTruncate})
				},
			}),
			kit.Buttons(
				kit.Action{Label: kit.T("Remove"), Key: "d", Do: remove},
				kit.Action{Label: kit.T("Change"), Key: "e", Hidden: props.choices, Do: change},
				kit.Action{Label: kit.T("Move up"), Key: "alt+up", Hidden: !s.GetOrdered(), Disabled: at <= 0, Do: func() { move(-1) }},
				kit.Action{Label: kit.T("Move down"), Key: "alt+down", Hidden: !s.GetOrdered(), Disabled: at >= len(items)-1, Do: func() { move(1) }},
			),
		)
	}

	noun := kit.Or(s.GetEntry().GetNoun(), kit.T("item"))
	var add element.Node
	if props.choices {
		var current []string
		for _, item := range items {
			current = append(current, said(item))
		}
		add = component.Col(component.Props{},
			kit.Quiet(kit.T("Press Enter to add a choice to the list or to remove it.")),
			choose(chooseProps{desk: props.desk, setting: s, current: current, keep: true, pick: func(o *configv1.Option) {
				if i := slices.Index(current, o.GetValue()); i >= 0 {
					props.set(slices.Delete(slices.Clone(items), i, i+1))
					return
				}
				props.set(append(slices.Clone(items), o.GetValue()))
			}}),
		)
	} else {
		label := kit.T("Add: %s", noun)
		if editing >= 0 {
			label = kit.T("Change: %s", noun)
		}
		add = component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: label, AutoFocus: true}, Hint: joined(rules(s), kit.T("Press Enter to put it in the list.")),
				Value: state.Bind(text, setText),
			},
			Ref: field, OnSubmit: take,
		}})
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, rows, add)
})

// itemOf reads the text typed for a list item. It returns a record if the list has records and the text is a YAML record, and the text
// itself otherwise.
func itemOf(s *configv1.Setting, typed string) any {
	if len(s.GetEntry().GetFields()) > 0 {
		if decoded, err := icebath.DecodeValue(typed); err == nil {
			if record, ok := decoded.(map[string]any); ok {
				return record
			}
		}
	}
	return typed
}

// titleIn returns the title that a setting gives an option, or the value itself if the option has no title.
func titleIn(s *configv1.Setting, value string) string {
	for _, o := range slices.Concat(s.GetOptions(), s.GetNames()) {
		if o.GetValue() == value && o.GetTitle() != "" {
			return o.GetTitle()
		}
	}
	return value
}
