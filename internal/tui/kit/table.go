package kit

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Column is a column in a Table.
type Column[R any] struct {
	Title string                    // Heading
	Width style.Dimension           // Width in cells, or a share such as style.Fr(2). If it is not set, the column gets a share of 1.
	Align style.Align               // Alignment for the heading and the cells
	Text  func(item R) string       // Returns the cell's text, which is also used for sorting
	Tone  func(item R) style.Tone   // Returns the text's tone, which sets its color. Optional.
	Cell  func(item R) element.Node // Draws the cell instead of Text
	Quiet bool                      // Shows the text in a less prominent color
}

// TableProps are the props for Table.
type TableProps[R any] struct {
	Label    string                // Describes the rows, such as "Scheduled jobs"
	Items    []R                   // The rows in order
	Key      func(item R) string   // Returns a row's identity. If it is nil, the row's index is used.
	Columns  []Column[R]           // Columns from left to right
	Filter   bool                  // Shows a search field
	Empty    string                // Text to show when there are no rows
	Selected state.Prop[string]    // The selected row's key
	OnSelect func(item R)          // Called after the user moves to another row
	OnOpen   func(item R)          // Called when the user presses Enter on a row or clicks it
	Actions  func(item R) []Action // Returns the selected row's actions, which are available by their keys and as buttons below the table
	Group    string                // Heading for those actions in the command list. Empty means the label.
	Focus    bool                  // Takes the focus when the table mounts, so that the arrow keys and Enter work right away
	Rows     int                   // Maximum number of visible rows. If it is set, the table is as high as its rows instead of filling the remaining room.
	Style    style.Style           // Additional style for the table, which overrides its default style
	NoSort   bool                  // Turns off sorting by column
}

// Table shows a row for each item, with keys and buttons for the selected row's actions.
func Table[R any](props TableProps[R]) *element.Element {
	return element.New(renderTable[R], props)
}

func renderTable[R any](c *state.Ctx, props TableProps[R]) element.Node {
	theme := state.Use(c, app.Theme)
	keyOf := func(i int, item R) string {
		if props.Key != nil {
			return props.Key(item)
		}
		return strconv.Itoa(i)
	}
	selected := state.UseBinding(c, props.Selected)
	var current *R
	for i := range props.Items {
		if keyOf(i, props.Items[i]) == selected.Get() {
			current = &props.Items[i]
			break
		}
	}
	if current == nil && len(props.Items) > 0 {
		// Nothing is selected yet, or the selected row is gone, so the keys act on the first row.
		current = &props.Items[0]
	}
	// The first row is selected until the user selects another row, so that Enter opens it right away.
	first := ""
	if len(props.Items) > 0 {
		first = keyOf(0, props.Items[0])
	}
	state.UseEffect(c, func() state.Cleanup {
		// A view that keeps the selection in its own state selects the row itself.
		if props.Selected == nil && first != "" && selected.Get() == "" {
			selected.Set(first)
		}
		return nil
	}, state.On(first))
	var actions []Action
	if current != nil && props.Actions != nil {
		actions = props.Actions(*current)
	}
	UseActions(c, or(props.Group, props.Label), actions...)

	if len(props.Items) == 0 {
		return Empty(or(props.Empty, T("Nothing here yet.")))
	}
	columns := make([]component.Column[R], len(props.Columns))
	for i, col := range props.Columns {
		columns[i] = component.Column[R]{Title: col.Title, Width: col.Width, Align: col.Align}
		switch {
		case col.Cell != nil:
			columns[i].Cell = func(e component.Entry[R]) element.Node { return col.Cell(e.Item) }
		case col.Text != nil:
			columns[i].Cell = func(e component.Entry[R]) element.Node {
				ink := style.Ink{}
				if col.Quiet {
					ink.FG = theme.FGSecondary
				}
				if col.Tone != nil {
					if tone := col.Tone(e.Item); tone != style.ToneAuto && tone != style.Neutral {
						ink.FG = theme.Tone(tone)
					}
				}
				return component.Text(oneLine(col.Text(e.Item)), style.Style{Ink: ink, TextWrap: style.WrapTruncate})
			}
			if !props.NoSort {
				columns[i].Compare = component.CompareOrdered(func(item R) string { return strings.ToLower(col.Text(item)) })
			}
		}
	}
	// A table with a row limit is as high as its visible rows, plus a row for the headings and a row for the search field.
	inner, outer := Fill, style.Merge(Fill, props.Style)
	if props.Rows > 0 {
		high := min(len(props.Items), props.Rows) + 1
		if props.Filter {
			high++
		}
		inner = style.Style{Height: style.Cells(high), FlexShrink: style.Off}
		outer = style.Merge(style.Style{FlexShrink: style.Off}, props.Style)
	}
	open := func(e component.Entry[R]) {
		if props.OnOpen != nil {
			props.OnOpen(e.Item)
		}
	}
	table := component.TableProps[R]{
		Collection: component.Collection[R]{
			Props: component.Props{Label: props.Label, AutoFocus: props.Focus, Style: inner},
			Items: props.Items,
			ItemText: func(item R) string {
				var all []string
				for _, col := range props.Columns {
					if col.Text != nil {
						all = append(all, col.Text(item))
					}
				}
				return strings.Join(all, " ")
			},
			Selected:     selected,
			Filter:       component.Filter{Show: props.Filter},
			ScrollMargin: 1,
			OnSelect: func(e component.Entry[R]) {
				if props.OnSelect != nil {
					props.OnSelect(e.Item)
				}
			},
			OnActivate: open,
		},
		Columns: columns,
	}
	if props.Key != nil {
		table.ItemKey = props.Key
	}
	// The keys j and k move through a table's rows, like the arrow keys. If a visible action uses one of the two letters, the
	// letter runs the action instead.
	mounted := state.Use(c, component.Commands)
	letters := func(ev *event.KeyEvent) {
		if ev.Mod != 0 || !(ev.Matches("j") || ev.Matches("k")) {
			return
		}
		for _, command := range mounted {
			if !command.Disabled && command.Run != nil && slices.ContainsFunc(command.Keys, ev.Matches) {
				ev.StopPropagation()
				ev.PreventDefault()
				command.Run()
				return
			}
		}
	}
	return component.Col(component.Props{Style: outer, Listeners: event.Listeners{Capture: event.Handlers{OnKeyDown: letters}}},
		component.Table(table),
		Buttons(actions...),
	)
}

// oneLine returns text as a single line, for a table cell.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n\t") {
		return s
	}
	return strings.Join(strings.Fields(s), " ")
}

// listen returns listeners that call fn on a click.
func listen(fn func()) event.Listeners {
	return event.Listeners{Handlers: event.Handlers{OnClick: func(*event.MouseEvent) { fn() }}}
}

// OnClick returns listeners that call fn when an element is clicked, or when Enter or Space is pressed on it.
func OnClick(fn func()) event.Listeners {
	return listen(fn)
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
