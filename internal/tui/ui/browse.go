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

// stood is what a browser showed last.
type stood[T any] struct {
	key, name string // The row whose detail and commands were there.
	at        int
	query     string
	settled   string // The choice of the person that was followed, while a later one still waits for its row to arrive.
	among     []T
}

func renderPanes[T any](c *state.Ctx, b panes[T]) element.Node {
	here, program, name := state.Use(c, Here), state.Use(c, app.Current), state.UseID(c)
	list, inside := state.UseRef(c, component.ListHandle{}), state.UseRef(c, element.FragmentHandle{})
	selected, choose := state.UseState(c, here.Item)
	query, ask := state.UseState(c, "")
	last, paneHeld := state.UseRef(c, stood[T]{}), state.UseRef(c, false)
	all, total := b.Items, len(b.Items)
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
			} else if here.Take() {
				arrive(here, list.Current)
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

	at, left := b.standing(last.Current, all, selected, query)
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
	state.UseLayoutEffect(c, func() state.Cleanup {
		if at >= 0 {
			now := stood[T]{key: key, name: b.Row(b.Items[at]).Name, at: at, query: query, settled: last.Current.settled, among: all}
			if find(selected) >= 0 {
				now.settled = selected
			}
			last.Current = now
		}
		return nil
	}, state.OnCommit)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if left && paneHeld.Current && list.Current != (component.ListHandle{}) {
			arrive(here, list.Current) // The button that had the keyboard went with the row.
		}
		return nil
	}, state.On(left))
	// Without a chosen row matrix starts at the first one, and Enter would run its command. The arrows go on from where the row was.
	onward := func(ev *event.KeyEvent) {
		up := ev.Matches("up") || ev.Matches("pgup")
		down := ev.Matches("down") || ev.Matches("pgdown")
		if field := program.Find(name + "-filter"); field == nil || program.Read(app.ActiveElement) != field {
			up, down = up || ev.Matches("k"), down || ev.Matches("j")
		}
		if !left || !up && !down && !ev.Matches("enter") {
			return
		}
		take(ev)
		if to := last.Current.at; up {
			choose(b.Key(b.Items[max(min(to, len(b.Items))-1, 0)]))
		} else if down {
			choose(b.Key(b.Items[min(to, len(b.Items)-1)]))
		}
	}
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
		detail = component.Col(Filling(component.Props{Key: key, Gap: 1, FlexGrow: 2, OnFocus: func(*event.FocusEvent) { paneHeld.Current = true }}),
			component.Col(component.Props{FlexShrink: style.Off}, Title(b.Row(item).Name), status(b.Row(item))),
			element.FragmentWithRef(inside, Buttons(false, shown...),
				component.ScrollView(component.ScrollViewProps{Label: b.Row(item).Name, Style: Fill}, b.Detail(item))))
	}
	if left {
		word := Quiet("It is no longer in this list. Move to another row to go on.", Prose)
		if b.wide {
			detail = component.Col(Filling(component.Props{Key: "left", FlexGrow: 2, Role: "status"}), Title(last.Current.name), word)
		} else {
			under = component.Col(component.Props{Role: "status", FlexShrink: style.Off}, component.Text(last.Current.name, Line), word)
		}
	}
	pressed := func(ev *event.KeyEvent) {
		if leave(ev); !ev.DefaultPrevented() {
			onward(ev)
		}
	}
	return component.Row(Filling(component.Props{Gap: 3, AlignItems: style.Stretch}),
		element.Activity(!open, component.Col(Filling(component.Props{FlexGrow: 3, Listeners: event.Listeners{
			Handlers: event.Handlers{OnFocus: func(*event.FocusEvent) { paneHeld.Current = false }}, Capture: event.Handlers{OnKeyDown: pressed}}}), component.List(props), under)), detail)
}

// standing returns the row that shows, and whether the one that did has left. A row stays while others arrive, leave or move around it, also
// before the person chose any. When it leaves by itself nothing takes its place, so a key pressed at that moment does not work on another
// item. A filter the person types is a move of their own, and items that share none with those before are another list, which starts at its
// first row.
func (b Browser[T]) standing(last stood[T], all []T, selected, query string) (at int, left bool) {
	find := func(items []T, key string) int {
		return slices.IndexFunc(items, func(item T) bool { return b.Key(item) == key })
	}
	if len(b.Items) == 0 {
		return -1, false
	}
	if selected != last.settled || query != last.query {
		if at = find(b.Items, selected); at >= 0 {
			return at, false
		}
	}
	if at = find(b.Items, last.key); at >= 0 {
		return at, false
	}
	if last.key != "" && query == last.query && slices.ContainsFunc(last.among, func(item T) bool { return find(all, b.Key(item)) >= 0 }) {
		return -1, true
	}
	return 0, false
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
