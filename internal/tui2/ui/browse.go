package ui

import (
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// beside is the width from which the detail of a [Browser] stands beside its list.
const beside = 96

// Row is how an item of a [Browser] looks in the list, on one line.
type Row struct {
	State  State
	Name   string
	About  string // What it is, which gives way when room is short.
	Status string // The word for State.
}

// Browser is a list with a detail pane beside it. In a narrow window the detail opens as a page of its own, and Esc comes back.
type Browser[T any] struct {
	Label    string // What the list holds, such as "Providers".
	Items    []T
	Key      func(T) string
	Row      func(T) Row
	Text     func(T) string       // More words the filter finds an item by.
	Group    func(T) string       // The heading an item stands under. Items of one group are next to each other.
	Detail   func(T) element.Node // What the pane shows under the item's name and its buttons.
	Commands func(T) []Command    // What can be done with an item. The first one also runs for Enter on its row.
	Page     []Command            // What can be done here without an item.
	Empty    element.Node         // Shown in place of an empty list, usually made with [Empty].
}

// Browse shows a [Browser].
func Browse[T any](b Browser[T]) element.Node {
	return element.New(renderBrowse[T], b)
}

func renderBrowse[T any](c *state.Ctx, b Browser[T]) element.Node {
	return component.Responsive(component.Props{Style: Fill}, func(size style.Size) element.Node {
		return element.New(renderPanes[T], panes[T]{b, size.W >= beside})
	})
}

type panes[T any] struct {
	Browser[T]
	wide bool
}

func renderPanes[T any](c *state.Ctx, b panes[T]) element.Node {
	here, program, name := state.Use(c, Here), state.Use(c, app.Current), state.UseID(c)
	list, inside := state.UseRef(c, component.ListHandle{}), state.UseRef(c, element.FragmentHandle{})
	selected, choose := state.UseState(c, here.Item)
	query, ask := state.UseState(c, "")
	total := len(b.Items)
	gone := here.Item != "" && !b.wide && !slices.ContainsFunc(b.Items, func(item T) bool { return b.Key(item) == here.Item })
	b.Items = b.holding(query)
	find := func(key string) int {
		return slices.IndexFunc(b.Items, func(item T) bool { return b.Key(item) == key })
	}

	// The filter is a / away from anywhere on the page, also while there is nothing to filter. A list takes the key by itself while it has
	// the keyboard. From a button, or from nowhere, the letters typed after it would run the commands they are the keys of. An item that is
	// open in a narrow window hides the filter, so the page goes on to its list, and Esc comes back to the item.
	bare := total == 0 && b.Empty != nil
	searching, search := state.UseState(c, false)
	seeking := state.UseRef(c, false)
	filter := func() {
		if field := program.Find(name + "-filter"); field != nil {
			here.Claim()
			field.Focus()
		}
	}
	seek := Can("Filter "+b.Label, "/", func() {
		switch {
		case bare && !searching:
			seeking.Current = true
			search(true)
		case b.wide || here.Item == "":
			filter()
		default:
			seeking.Current = true
			here.Open("", "")
		}
	})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if searching && seeking.Current {
			here.Take() // The button of the empty state had the keyboard, and what stands under the filter must not get it back.
			filter()
			seeking.Current = false
		}
		return nil
	}, state.On(searching))
	// Esc puts the filter of an empty page away, and what the empty state offers has the keyboard again.
	leave := func(ev *event.KeyEvent) {
		if !bare || !searching || !ev.Matches("esc") {
			return
		}
		ev.PreventDefault()
		ev.StopPropagation()
		ask("")
		search(false)
		if here.Heir != nil {
			here.Heir()
		}
	}

	// An item the page was opened on is selected and gets the focus, and coming back from it puts the focus on its row.
	was := state.UseRef(c, here.Item)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if here.Item != "" {
			if choose(here.Item); !b.wide {
				inside.Current.Focus()
			}
		} else if was.Current != "" && seeking.Current {
			filter()
			seeking.Current = false
		} else if was.Current != "" {
			list.Current.Focus()
		}
		was.Current = here.Item
		return nil
	}, state.On(here.Item, b.wide))

	useArrival(c, func() Target { return list.Current }, state.On(total == 0 && b.Empty != nil)) // The empty state stands in the list's place.
	shows := state.Use(c, Beyond).Shows
	state.UseEffect(c, func() state.Cleanup {
		if selected != "" {
			shows(selected)
		}
		return nil
	}, state.On(selected))
	state.UseEffect(c, func() state.Cleanup {
		if gone && total > 0 {
			here.Back() // What was open is no longer in the list.
		}
		return nil
	}, state.On(gone))

	at := find(selected)
	if at < 0 && len(b.Items) > 0 {
		at = 0
	}
	open := !b.wide && here.Item != "" && find(here.Item) >= 0
	if open {
		at = find(here.Item)
	}
	var commands []Command
	key := ""
	if at >= 0 {
		key = b.Key(b.Items[at])
		if b.Commands != nil {
			commands = b.Commands(b.Items[at])
		}
	}
	UseCommands(c, append(slices.Concat(commands, b.Page), seek)...)
	if bare && !searching {
		return b.Empty
	}

	activate := func(e component.Entry[T]) {
		if !b.wide {
			here.Open(e.Key, b.Row(e.Item).Name)
		} else if b.Commands != nil {
			if all := b.Commands(e.Item); len(all) > 0 && !all[0].Off() && all[0].Run != nil {
				all[0].Run()
			}
		}
	}
	props := component.ListProps[T]{
		Ref: list, Label: b.Label, Items: b.Items, ItemKey: b.Key, ScrollMargin: 1,
		ItemText: func(item T) string { return b.Row(item).Name },
		Selected: state.Bind(key, choose), OnActivate: activate, Group: b.Group,
		Filter: component.Filter{Show: true, Placeholder: "Filter " + b.Label, Query: state.Bind(query, ask), Manual: true},
		Render: func(e component.Entry[T]) element.Node { return line(b.Row(e.Item)) },
	}
	props.Style, props.ID = Fill, name
	var under element.Node // The empty state, which stays under its filter.
	if bare {
		props.Style, props.Filter.Empty, under = style.Style{FlexShrink: style.Off}, component.Col(component.Props{}), b.Empty
	}
	var detail element.Node
	if at >= 0 && (b.wide || open) {
		item := b.Items[at]
		shown := slices.Clone(commands)
		if b.wide && len(shown) > 0 && len(shown[0].Keys) == 0 {
			shown[0].Keys = keys("enter")
		}
		detail = component.Col(Filling(component.Props{Key: key, Gap: 1, FlexGrow: 2}),
			component.Col(component.Props{FlexShrink: style.Off}, Title(b.Row(item).Name), status(b.Row(item))),
			element.FragmentWithRef(inside, Buttons(false, shown...),
				component.ScrollView(component.ScrollViewProps{Label: b.Row(item).Name, Style: Fill}, b.Detail(item))))
	}
	return component.Row(Filling(component.Props{Gap: 3, AlignItems: style.Stretch}),
		element.Activity(!open, component.Col(Filling(component.Props{FlexGrow: 3, Listeners: event.Listeners{Capture: event.Handlers{OnKeyDown: leave}}}), component.List(props), under)), detail)
}

// holding returns the items that hold every word of the query. The browser filters by itself, so the pane beside the list always shows an
// item that is in it.
func (b Browser[T]) holding(query string) []T {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return b.Items
	}
	var kept []T
	for _, item := range b.Items {
		row := b.Row(item)
		text := row.Name + " " + row.About + " " + row.Status
		if b.Text != nil {
			text += " " + b.Text(item)
		}
		text = strings.ToLower(text)
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			kept = append(kept, item)
		}
	}
	return kept
}

// line draws a row: what it is on the left, and how it is doing at the end. A name without a description takes all the room there is.
func line(r Row) element.Node {
	name := style.Style{MinWidth: 22, MaxWidth: style.Full / 2, FlexShrink: style.Off}
	if r.About == "" {
		name = Fill
	}
	var about, end element.Node
	if r.About != "" {
		about = Quiet(r.About, Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero})
	}
	if r.Status != "" {
		end = Quiet(r.Status, Line, style.Style{FlexShrink: style.Off, MaxWidth: style.Full / 3})
	}
	return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, Mark(r.State), component.Text(r.Name, Line, name), about, end)
}

func status(r Row) element.Node {
	if r.Status == "" {
		return nil
	}
	return Status(r.State, r.Status)
}
