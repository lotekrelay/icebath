package kit

import (
	"context"
	"slices"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
)

// Row is how one list item reads.
type Row struct {
	// Key tells the item from every other item in the list
	Key string
	// Title is the item's name
	Title string
	// Note is quiet text after the title: a state, a time, a count
	Note string
	// Badge is a short tag at the end of the row
	Badge string
	// Tone colors the mark in front of the title
	Tone core.Tone
	// Busy draws the mark as something that runs, and Plain leaves the mark out
	Busy, Plain bool
	// Group heads the items that belong together. A row starts a group when its group differs from the row before it
	Group string
	// Depth indents an item under the one it belongs to
	Depth int
	// Find holds more words the list's filter finds the item by
	Find string
	// Dim draws the item as one that is off
	Dim bool
}

// BrowseProps are the inputs to a view that lists things. Its texts are in the window's language already.
type BrowseProps[T any] struct {
	// Page is the frame around the view. Its actions are the ones that do not need an item
	Page PageProps
	// ID is the list's name among the views
	ID string
	// Items are the things to list, in order, and Row says how each reads
	Items []T
	Row   func(T) Row
	// Detail draws the item the user chose beside the list. Nil draws the list alone
	Detail func(T) m.Node
	// Actions are what a user can do with the chosen item. The first one with the key "enter" runs when the user opens the item
	Actions func(T) []Action
	// Empty is drawn when the view has nothing to list
	Empty EmptyProps
	// Choose is the item to choose when the view opens, by its key, and Chosen hears which item the user chose
	Choose string
	Chosen func(T)
	// Wide gives the list more of the width than the detail gets
	Wide bool
}

// line is one list row as drawn: a heading, or an item.
type line struct {
	heading string
	row     Row
	at      int
}

// Browse draws a view that lists things: a filter, the list with the chosen item marked, the chosen item's details beside it, and
// the keys that act on it. Every such view in the client is this one component, so they all work the same.
func Browse[T any](props BrowseProps[T]) m.Node {
	return m.Generic(props, func(c *m.Ctx, p BrowseProps[T]) m.Node {
		th := m.UseTheme(c)
		w := UseWords(c)
		handle := m.UseApp(c)
		win := m.UseWindowSize(c)
		app := UseApp(c)
		filter, setFilter := m.UseState(c, "")
		chosen, setChosen := m.UseState(c, p.Choose)
		// In a window too narrow for the list and the detail side by side, the detail takes the list's place while the user reads it.
		reading, setReading := m.UseState(c, false)
		view := m.UseRef[*m.ViewportHandle](c, nil)
		id := p.ID
		if id == "" {
			id = "list"
		}
		// A view that learns which item to choose after the list showed, such as the item it just made, chooses it by changing Choose.
		m.UseEffect(c, func() m.Cleanup {
			if p.Choose != "" {
				setChosen(p.Choose)
			}
			return nil
		}, p.Choose)

		lines := make([]line, 0, len(p.Items)+8)
		needle := strings.ToLower(strings.TrimSpace(filter))
		group := ""
		taken := map[string]bool{}
		// marked says some row has a mark, so the rows without one keep its room and every title starts in one column.
		marked := false
		for n, item := range p.Items {
			row := p.Row(item)
			if needle != "" && !strings.Contains(strings.ToLower(row.Title+" "+row.Note+" "+row.Badge+" "+row.Group+" "+row.Find), needle) {
				continue
			}
			if row.Group != group {
				group = row.Group
				if group != "" {
					lines = append(lines, line{heading: group, at: -1, row: Row{Key: "heading\x00" + strconv.Itoa(n)}})
				}
			}
			// Two items that share a key would look like one item to the list, so a later one gets its position added to its key.
			if taken[row.Key] {
				row.Key += "\x00" + strconv.Itoa(n)
			}
			taken[row.Key] = true
			marked = marked || !row.Plain
			lines = append(lines, line{row: row, at: n})
		}
		at := -1
		// Titles share a column, so the notes beside them line up. The column takes the room the notes and the badges leave, and
		// a title longer than that is cut: the detail shows it whole.
		column, notes, tags, noted := 0, 0, 0, false
		for n := range lines {
			if lines[n].at >= 0 && lines[n].row.Key == chosen {
				at = n
			}
			if row := lines[n].row; lines[n].at >= 0 {
				column = max(column, m.StringWidth(row.Title)+2*min(row.Depth, 6))
				notes = max(notes, m.StringWidth(row.Note))
				tags = max(tags, m.StringWidth(row.Badge))
				noted = noted || row.Note != ""
			}
		}
		narrow := p.Detail == nil || win.W < browseSplit
		share := 38
		if p.Wide {
			share = 56
		}
		room := win.W - 4
		if !narrow {
			room = max(28, room*share/100)
		}
		// A row's padding, its mark and the gaps between its parts leave less room for words.
		room -= 4
		if marked {
			room -= 2
		}
		if tags > 0 {
			room -= tags + 1
		}
		column = min(column, max(min(titleColumn, room/2), room-notes))
		if !noted {
			column = 0
		}
		if at < 0 {
			for n := range lines {
				if lines[n].at >= 0 {
					at = n
					break
				}
			}
		}
		var item T
		var acts []Action
		has := at >= 0
		if has {
			item = p.Items[lines[at].at]
			if p.Actions != nil {
				acts = p.Actions(item)
			}
		}
		// Enter does the main thing with the chosen item, also when the view gave that thing another key.
		enter := func() bool {
			for _, action := range acts {
				if action.Main && action.Run != nil && !slices.Contains(append([]string{action.Key}, action.Also...), "enter") {
					if action.Off == "" {
						action.Run()
					} else {
						Why(app, w, action)
					}
					return true
				}
			}
			return false
		}
		peek := narrow && p.Detail != nil && has
		m.UseEffect(c, func() m.Cleanup {
			if !peek && reading {
				setReading(false)
			}
			return nil
		}, peek, reading)
		readingNow := reading && peek
		// The view hears which item is chosen, also when the list itself chose the first one.
		key := ""
		if has {
			key = lines[at].row.Key
		}
		m.UseEffect(c, func() m.Cleanup {
			if has && p.Chosen != nil {
				p.Chosen(item)
			}
			return nil
		}, key)
		// The item a view asked for comes into view once the list holds it.
		asked := has && p.Choose != "" && key == p.Choose
		m.UseEffect(c, func() m.Cleanup {
			if asked && view.Current != nil {
				view.Current.ScrollToIndex(at, m.ScrollAlignAuto)
			}
			return nil
		}, p.Choose, asked)

		step := func(from, by int) {
			for n := from + by; n >= 0 && n < len(lines); n += by {
				if lines[n].at >= 0 {
					setChosen(lines[n].row.Key)
					if view.Current != nil {
						view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
					}
					return
				}
			}
		}
		jump := func(target, dir int) {
			if len(lines) == 0 {
				return
			}
			target = max(0, min(len(lines)-1, target))
			for n := target; n >= 0 && n < len(lines); n += dir {
				if lines[n].at >= 0 {
					setChosen(lines[n].row.Key)
					if view.Current != nil {
						view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
					}
					return
				}
			}
			for n := target - dir; n >= 0 && n < len(lines); n -= dir {
				if lines[n].at >= 0 {
					setChosen(lines[n].row.Key)
					if view.Current != nil {
						view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
					}
					return
				}
			}
		}
		keys := func(ev *m.KeyEvent) {
			if ev.Mod&(m.ModCtrl|m.ModAlt|m.ModSuper) != 0 {
				return
			}
			took := true
			switch {
			case ev.Key == m.KeyUp || ev.Matches("k"):
				step(at, -1)
			case ev.Key == m.KeyDown || ev.Matches("j"):
				step(at, 1)
			case ev.Key == m.KeyHome || ev.Matches("g"):
				step(-1, 1)
			case ev.Key == m.KeyEnd || ev.Matches("G"):
				step(len(lines), -1)
			case ev.Key == m.KeyPageUp:
				jump(at-10, -1)
			case ev.Key == m.KeyPageDown:
				jump(at+10, 1)
			case ev.Matches("/") && !readingNow:
				handle.SetFocus(id + "-filter")
			case peek && !readingNow && ev.Key == m.KeyRight:
				setReading(true)
			case readingNow && (ev.Key == m.KeyLeft || ev.Key == m.KeyEscape):
				setReading(false)
			default:
				took = runKey(ev, acts, func(action Action) { Why(app, w, action) })
				if !took && ev.Key == m.KeyEnter {
					took = enter()
				}
			}
			if took {
				ev.StopPropagation()
				ev.PreventDefault()
			}
		}

		page := p.Page
		// In a narrow window the way to the detail and back leads the hints, since nothing else on the view shows it.
		page.Actions = nil
		switch {
		case readingNow:
			page.Actions = append(page.Actions, Action{Key: "←", Title: w.T("list"), Run: func() { setReading(false) }})
		case peek:
			page.Actions = append(page.Actions, Action{Key: "→", Title: w.T("details"), Run: func() { setReading(true) }})
		}
		page.Actions = append(append(page.Actions, acts...), p.Page.Actions...)
		if len(p.Items) > 0 && !readingNow {
			page.Actions = append(page.Actions, Action{Key: "/", Title: w.T("filter"), Run: func() { handle.SetFocus(id + "-filter") }})
		}

		if len(p.Items) == 0 {
			return Page(page, Empty(p.Empty))
		}

		list := m.VirtualViewport(m.VirtualViewportProps[line]{
			ID:        id,
			AutoFocus: true,
			Items:     lines,
			ItemKey: func(l line) string {
				return l.row.Key
			},
			ItemHeight: func(line) int { return 1 },
			HandleRef:  view,
			Style:      Fill(),
			RenderItem: func(l line, n int) m.Node {
				if l.at < 0 {
					return m.Text(l.heading, Line().FGColor(Faint(th)).PadXY(1, 0))
				}
				return browseRow(browseRowProps{row: l.row, chosen: n == at, column: column, marked: marked,
					pick: func() { setChosen(l.row.Key); handle.SetFocus(id) }})
			},
		})
		var matched m.Node = list
		if at < 0 {
			matched = m.Text(w.T("No matches"), m.NewStyle().FGColor(th.FGSecondary).PadXY(1, 1))
		}
		left := m.Col(m.Props{Style: m.NewStyle().HPct(100).Flex(1).MinW(0)},
			m.Box(m.Props{Style: m.NewStyle().WPct(100).Fixed().MarginTRBL(0, 0, 1, 0)},
				m.Input(m.InputProps{ID: id + "-filter", Value: &filter, Placeholder: w.T("Filter"), OnChange: setFilter,
					OnKeyDown: func(ev *m.KeyEvent) {
						switch ev.Key {
						case m.KeyEscape:
							ev.StopPropagation()
							ev.PreventDefault()
							if filter != "" {
								setFilter("")
							}
							if at >= 0 {
								handle.SetFocus(id)
							}
						case m.KeyDown, m.KeyEnter:
							ev.StopPropagation()
							ev.PreventDefault()
							if at >= 0 {
								handle.SetFocus(id)
							}
						}
					},
					Style: m.NewStyle().WPct(100)})),
			m.Col(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0), OnKeyDownCapture: keys}, matched),
		)
		var right m.Node
		if has && p.Detail != nil && (!narrow || readingNow) {
			body := []m.Node{p.Detail(item), Buttons(id+"-act", acts...)}
			right = m.ScrollView(m.ScrollViewProps{ID: id + "-detail", Focusable: true, AutoFocus: readingNow, Style: Fill()},
				m.Col(m.Props{Key: key, Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 1, 0, 0)}, body...))
		}
		if readingNow {
			// In narrow windows the detail replaces the list while navigation and item keys keep working.
			page.Close = func() { setReading(false) }
			return Page(page, m.Col(m.Props{Style: Fill(), OnKeyDownCapture: keys},
				m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD, Style: Fill().PadXY(2, 1)}, right)))
		}
		if narrow {
			return Page(page, left)
		}
		return Page(page,
			m.Row(m.Props{Style: Fill().GapAll(2)},
				m.Box(m.Props{Style: m.NewStyle().HPct(100).WPct(float64(share)).MinW(28).Fixed()}, left),
				m.Col(m.Props{Style: m.NewStyle().HPct(100).Flex(1).MinW(0), OnKeyDownCapture: keys},
					m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD, Style: Fill().PadXY(2, 1)}, right)),
			))
	})
}

// MoreKey is the key that lists everything a user can do with the chosen item.
const MoreKey = "."

// Menu lists actions in a picker, each with the keys that run it, and runs the action the user picks. An action that cannot run right
// now says why.
func Menu(nav Nav, title string, actions []Action) {
	nav.Ask(func(close func()) m.Node {
		return menu(menuProps{title: title, actions: actions, close: close})
	})
}

// menuProps are the actions a menu lists, its title, and what closes it.
type menuProps struct {
	title   string
	actions []Action
	close   func()
}

// menu draws Menu's picker.
var menu = m.Component(func(c *m.Ctx, p menuProps) m.Node {
	w := UseWords(c)
	options := make([]Option, 0, len(p.actions))
	for n, action := range p.actions {
		if action.Run == nil || action.Key == MoreKey {
			continue
		}
		options = append(options, Option{Value: strconv.Itoa(n), Title: w.Capital(action.Title), Badge: action.Keys(), About: action.Off,
			Off: action.Off != ""})
	}
	return Pick(PickProps{Title: p.title, Options: options, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			if n, err := strconv.Atoi(value); err == nil && n >= 0 && n < len(p.actions) && p.actions[n].Run != nil {
				p.actions[n].Run()
			}
			return nil
		}})
})

// titleColumn is the widest the column of titles in a list grows.
const titleColumn = 26

// browseSplit is the narrowest window that shows the list and the chosen item's detail side by side, in cells.
const browseSplit = 84

// browseRowProps are the inputs for drawing one list item.
type browseRowProps struct {
	row    Row
	chosen bool
	// marked says the list draws marks, so a row without one keeps the mark's room
	marked bool
	// column is how wide the titles of the list are drawn at least, so the notes beside them line up
	column int
	pick   func()
}

// browseRow draws one list item.
var browseRow = m.Memo(func(c *m.Ctx, p browseRowProps) m.Node {
	th := m.UseTheme(c)
	row := p.row
	style := m.NewStyle().WPct(100).H(1).Fixed().PadTRBL(0, 1, 0, 1+2*min(row.Depth, 6)).GapAll(1).CursorShape(m.MouseShapePointer)
	ink := th.FG
	if row.Dim {
		ink = th.FGSecondary
	}
	if p.chosen {
		style, ink = style.BGColor(th.FGHighlightBG), th.FGHighlight
	}
	nodes := make([]m.Node, 0, 4)
	switch {
	case row.Plain && p.marked:
		nodes = append(nodes, m.Box(m.Props{Style: m.NewStyle().W(1).Fixed()}))
	case row.Plain:
	case row.Busy:
		nodes = append(nodes, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Style: m.NewStyle().W(1).Fixed()}))
	default:
		nodes = append(nodes, m.Text("●", m.NewStyle().FGColor(Tone(th, row.Tone)).W(1).Fixed()))
	}
	// A row with a note keeps its title in the shared column, and the note starts two cells after it, so the user sees two
	// separate things. A row without a note has the whole row for its title.
	if p.column > 0 && row.Note != "" {
		nodes = append(nodes,
			m.Text(row.Title, Line().FGColor(ink).W(max(8, p.column-2*min(row.Depth, 6))).Fixed()),
			m.Text(row.Note, Line().FGColor(th.FGSecondary).Flex(1).MinW(0).PadTRBL(0, 0, 0, 1)))
	} else {
		nodes = append(nodes, m.Text(row.Title, Line().FGColor(ink).Flex(1).MinW(8)))
		if row.Note != "" {
			nodes = append(nodes, m.Text(row.Note, Line().FGColor(th.FGSecondary).Shrink(1).MinW(0)))
		}
	}
	if row.Badge != "" {
		nodes = append(nodes, m.Text(row.Badge, Line().FGColor(th.FGSecondary)))
	}
	return m.Row(m.Props{Style: style, OnClick: func(*m.MouseEvent) { p.pick() }}, nodes...)
}, func(a, b browseRowProps) bool {
	return a.row == b.row && a.chosen == b.chosen && a.column == b.column && a.marked == b.marked
})
