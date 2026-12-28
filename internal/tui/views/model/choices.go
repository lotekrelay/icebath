package model

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// mark is a short label on an option, for example to show that the session uses it.
type mark struct {
	said string
	tone style.Tone
}

// option is a value the user can choose, with its actions.
type option struct {
	id      string       // Unique ID in the list
	group   string       // Heading in the list
	title   string       // Display name
	about   string       // Short description
	used    bool         // Whether it is in use
	marks   []mark       // Labels that describe its state
	actions []kit.Action // Available actions. Enter runs the first action.
}

// optionsProps are the props of optionList.
type optionsProps struct {
	label string   // Name for the list
	items []option // The options, with each group's options together
	start string   // Option ID to select first. Without a match, the first option in use is selected.
	empty string   // Text to show when the list is empty
}

// optionList lists options, marks the ones in use and shows the selected option's actions.
var optionList = component.New(func(c *state.Ctx, props optionsProps) element.Node {
	env, theme := kit.Use(c), state.Use(c, app.Theme)
	chosen, choose := state.UseState(c, props.start)
	var current *option
	wide := 0
	for i := range props.items {
		o := &props.items[i]
		wide = max(wide, text.Width(o.title))
		if o.id == chosen {
			current = o
		}
	}
	for i := range props.items {
		if current == nil && props.items[i].used {
			current = &props.items[i]
		}
	}
	if current == nil && len(props.items) > 0 {
		current = &props.items[0]
	}
	var actions []kit.Action
	selected := ""
	if current != nil {
		actions, selected = current.actions, current.id
	}
	kit.UseActions(c, props.label, actions...)
	if len(props.items) == 0 {
		return kit.Empty(props.empty)
	}
	wide = min(wide, 32)
	return component.Col(component.Props{Style: kit.Fill},
		focused(component.List(component.ListProps[option]{
			Collection: component.Collection[option]{
				Props: component.Props{Label: props.label, Style: kit.Fill},
				Items: props.items, ItemKey: func(o option) string { return o.id },
				ItemText: func(o option) string { return o.title + " " + o.about },
				Selected: state.Bind(selected, choose), ScrollMargin: 1,
				OnActivate: func(e component.Entry[option]) {
					if len(e.Item.actions) > 0 {
						env.Run(e.Item.actions[0])
					}
				},
			},
			Group: func(o option) string { return o.group },
			Render: func(e component.Entry[option]) element.Node {
				sign, tone := "○", style.Neutral
				if e.Item.used {
					sign, tone = "●", style.Primary
				}
				row := []element.Node{
					kit.Toned(sign, tone),
					component.Text(e.Item.title, style.Style{Width: style.Cells(wide), FlexShrink: style.Off, TextWrap: style.WrapTruncate}),
				}
				if e.Item.about != "" {
					row = append(row, component.Text(e.Item.about, style.Style{
						Ink: style.Ink{FG: theme.FGSecondary}, MinWidth: style.Zero, TextWrap: style.WrapTruncate,
					}))
				}
				for _, m := range e.Item.marks {
					row = append(row, kit.Badge(m.said, m.tone))
				}
				return component.Row(component.Props{Gap: 1}, row...)
			},
		})),
		kit.Buttons(actions...),
	)
})

// inUse returns the mark for an option that is in use.
func inUse(s sight, own bool) mark {
	switch {
	case !s.own():
		return mark{kit.T("New sessions"), style.Primary}
	case own:
		return mark{kit.T("This session"), style.Primary}
	}
	return mark{kit.T("In use"), style.Primary}
}
