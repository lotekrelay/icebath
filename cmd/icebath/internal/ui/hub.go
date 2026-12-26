package ui

import (
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/views"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// hubRow is one row in the navigation rail: a spacer, a group heading, a view link, or the expand toggle.
type hubRow struct {
	key     string
	heading string
	view    *views.View
	spacer  bool
	toggle  bool
}

// interactive reports whether keyboard navigation can select r.
func (r hubRow) interactive() bool {
	return r.view != nil || r.toggle
}

// hubList holds the computed rail rows and the total non-dialog view count.
type hubList struct {
	rows  []hubRow
	total int
}

// hubMatch reports whether every word in needle matches the view's searchable text.
func hubMatch(w *lang.Language, view views.View, needle string) bool {
	if needle == "" {
		return true
	}
	haystack := strings.ToLower(strings.Join([]string{
		w.Copy("", view.Title), view.Title,
		view.Target,
		strings.Join(view.Also, " "),
		view.Words,
		w.Copy("", view.Group), view.Group,
		w.Copy("", view.About), view.About,
	}, " "))
	for _, part := range strings.Fields(needle) {
		if !strings.Contains(haystack, part) {
			return false
		}
	}
	return true
}

// hubRows builds the grouped navigation rows for the rail and returns the total non-dialog view count.
func hubRows(w *lang.Language, filter, active string, showAll bool) hubList {
	needle := strings.ToLower(strings.TrimSpace(filter))
	all := views.All()
	var rows []hubRow
	group := ""
	total := 0
	primary := 0
	for n := range all {
		view := all[n]
		if view.Dialog {
			continue
		}
		total++
		if view.Primary {
			primary++
		}
		if needle != "" {
			if !hubMatch(w, view, needle) {
				continue
			}
		} else if !showAll && !view.Primary && view.Target != active {
			continue
		}
		if view.Group != group {
			if len(rows) > 0 {
				rows = append(rows, hubRow{key: "gap:" + strconv.Itoa(len(rows)), spacer: true})
			}
			group = view.Group
			rows = append(rows, hubRow{key: "heading:" + group, heading: w.Copy("", group)})
		}
		copyView := view
		rows = append(rows, hubRow{key: view.Target, view: &copyView})
	}
	if needle == "" && total > primary {
		if len(rows) > 0 {
			rows = append(rows, hubRow{key: "gap:toggle", spacer: true})
		}
		rows = append(rows, hubRow{key: "toggle", toggle: true})
	}
	return hubList{rows: rows, total: total}
}

// hubProps configure the navigation rail beside a full-page view.
type hubProps struct {
	router      *router
	active      string
	focusFilter bool
	covered     bool
}

// hubRail draws the left navigation rail beside full-page views.
var hubRail = m.Component(func(c *m.Ctx, p hubProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	filter, setFilter := m.UseState(c, "")
	showAll, setShowAll := m.UseState(c, false)
	showAllRef := m.UseRef(c, showAll)
	showAllRef.Current = showAll
	chosen, setChosen := m.UseState(c, p.active)
	focused, setFocused := m.UseState(c, false)
	view := m.UseRef[*m.ViewportHandle](c, nil)

	listed := m.UseMemo(c, func() hubList {
		return hubRows(w, filter, p.active, showAll)
	}, w, filter, p.active, showAll)
	rows, total := listed.rows, listed.total

	m.UseEffect(c, func() m.Cleanup {
		if p.focusFilter && !p.covered {
			p.router.clearHubFocus()
			handle.SetFocus(focusHubFilter)
		}
		return nil
	}, p.focusFilter, p.covered)

	m.UseEffect(c, func() m.Cleanup {
		if p.active == "" {
			return nil
		}
		setChosen(p.active)
		for n := range rows {
			if rows[n].view != nil && rows[n].view.Target == p.active {
				if view.Current != nil {
					view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
				}
				break
			}
		}
		return nil
	}, p.active)

	at := -1
	for n := range rows {
		if rows[n].interactive() && rows[n].key == chosen {
			at = n
			break
		}
	}
	step := func(from, by int) {
		for n := from + by; n >= 0 && n < len(rows); n += by {
			if rows[n].interactive() {
				setChosen(rows[n].key)
				if view.Current != nil {
					view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
				}
				return
			}
		}
	}
	jump := func(target, dir int) {
		if len(rows) == 0 {
			return
		}
		target = max(0, min(len(rows)-1, target))
		for n := target; n >= 0 && n < len(rows); n += dir {
			if rows[n].interactive() {
				setChosen(rows[n].key)
				if view.Current != nil {
					view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
				}
				return
			}
		}
		for n := target - dir; n >= 0 && n < len(rows); n -= dir {
			if rows[n].interactive() {
				setChosen(rows[n].key)
				if view.Current != nil {
					view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
				}
				return
			}
		}
	}
	toggleAll := func() {
		setShowAll(!showAllRef.Current)
	}
	activate := func(row hubRow) {
		switch {
		case row.view != nil:
			p.router.switchView(row.view.Target)
		case row.toggle:
			toggleAll()
		}
	}
	keys := func(ev *m.KeyEvent) {
		if ev.Mod&(m.ModCtrl|m.ModAlt|m.ModSuper) != 0 {
			return
		}
		took := true
		switch {
		case ev.Key == m.KeyUp || ev.Matches("k"):
			if at < 0 {
				step(len(rows), -1)
			} else {
				step(at, -1)
			}
		case ev.Key == m.KeyDown || ev.Matches("j"):
			step(at, 1)
		case ev.Key == m.KeyHome || ev.Matches("g"):
			step(-1, 1)
		case ev.Key == m.KeyEnd || ev.Matches("G"):
			step(len(rows), -1)
		case ev.Key == m.KeyPageUp:
			jump(at-10, -1)
		case ev.Key == m.KeyPageDown:
			jump(at+10, 1)
		case ev.Key == m.KeyEnter && at >= 0:
			activate(rows[at])
		case ev.Key == m.KeyRight:
			handle.MoveFocus(m.FocusRight)
		case ev.Matches("/"):
			handle.SetFocus(focusHubFilter)
		case ev.Key == m.KeyEscape:
			if filter != "" {
				setFilter("")
			} else {
				p.router.home()
			}
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	var list m.Node
	if len(rows) == 0 {
		list = m.Text(w.T("No matching views"), m.NewStyle().FGColor(th.FGSecondary).PadXY(2, 1))
	} else {
		list = m.VirtualViewport(m.VirtualViewportProps[hubRow]{
			ID:         focusHubList,
			Items:      rows,
			ItemKey:    func(row hubRow) string { return row.key },
			ItemHeight: func(hubRow) int { return 1 },
			HandleRef:  view,
			Style:      kit.Fill(),
			RenderItem: func(row hubRow, _ int) m.Node {
				if row.spacer {
					return m.Box(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed()})
				}
				if row.heading != "" {
					return m.Text(row.heading, kit.Line().FGColor(kit.Faint(th)).PadTRBL(0, 2, 0, 2))
				}
				if row.toggle {
					label := w.T("Show all (%d)", total)
					if showAll {
						label = w.T("Show fewer")
					}
					return hubItemRow(hubItemRowProps{
						title:  label,
						chosen: focused && chosen == row.key,
						quiet:  true,
						open:   toggleAll,
					})
				}
				target := row.view.Target
				return hubItemRow(hubItemRowProps{
					title:   w.Copy("", row.view.Title),
					current: target == p.active,
					chosen:  focused && chosen == row.key,
					open:    func() { p.router.switchView(target) },
				})
			},
		})
	}

	return m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusNone,
		Style: m.NewStyle().W(hubWidth).Fixed().HPct(100).Col()},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(1, 0, 1, 0).PadXY(2, 0).GapAll(1)},
			m.Row(m.Props{Style: m.NewStyle().H(1).GapAll(1).Flex(1).MinW(0).CursorShape(m.MouseShapePointer),
				OnClick: func(*m.MouseEvent) { p.router.home() }},
				m.Text("‹", kit.Line().FGColor(th.FGSecondary)),
				m.Text(w.T("Chat"), kit.Line().Bold().FGColor(th.Primary).Flex(1).MinW(0)),
			),
			m.Box(m.Props{Style: m.NewStyle().H(1).Fixed().CursorShape(m.MouseShapePointer),
				OnClick: func(*m.MouseEvent) { p.router.home() }},
				m.Text("×", kit.Line().FGColor(kit.Faint(th)))),
		),
		m.Box(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0).MarginTRBL(0, 0, 1, 0).Fixed()},
			m.Input(m.InputProps{ID: focusHubFilter, Value: &filter, Placeholder: w.T("Filter views"), OnChange: setFilter,
				OnKeyDown: func(ev *m.KeyEvent) {
					switch ev.Key {
					case m.KeyEscape:
						ev.StopPropagation()
						ev.PreventDefault()
						if filter != "" {
							setFilter("")
						} else if !handle.MoveFocus(m.FocusRight) {
							handle.Blur()
						}
					case m.KeyDown, m.KeyEnter:
						ev.StopPropagation()
						ev.PreventDefault()
						if len(rows) > 0 {
							handle.SetFocus(focusHubList)
							step(-1, 1)
						}
					}
				},
				Style: m.NewStyle().WPct(100)})),
		m.Col(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0).MarginTRBL(0, 0, 1, 0), OnKeyDownCapture: keys,
			OnFocus: func(*m.FocusEvent) { setFocused(true) }, OnBlur: func(*m.FocusEvent) { setFocused(false) }}, list),
	)
})

// hubItemRowProps configure one clickable row in the navigation rail.
type hubItemRowProps struct {
	title   string
	current bool
	chosen  bool
	quiet   bool
	open    func()
}

// hubItemRow draws one view or toggle row in the navigation rail.
var hubItemRow = m.Memo(func(c *m.Ctx, p hubItemRowProps) m.Node {
	th := m.UseTheme(c)
	style := m.NewStyle().WPct(100).H(1).Fixed().PadTRBL(0, 1, 0, 1).GapAll(1).CursorShape(m.MouseShapePointer)
	ink := th.FGSecondary
	if p.quiet {
		ink = kit.Faint(th)
	}
	switch {
	case p.chosen:
		style, ink = style.BGColor(th.FGHighlightBG), th.FGHighlight
	case p.current:
		style, ink = style.BGColor(th.BGHover), th.FGHighlight
	}
	mark := m.Text(" ", m.NewStyle().W(1).Fixed())
	if p.current {
		mark = m.Text("▎", m.NewStyle().FGColor(th.Primary).W(1).Fixed())
	}
	titleStyle := kit.Line().FGColor(ink).Flex(1).MinW(0)
	if p.current {
		titleStyle = titleStyle.Bold()
	}
	return m.Row(m.Props{Style: style, OnClick: func(*m.MouseEvent) { p.open() }},
		mark,
		m.Text(p.title, titleStyle),
	)
}, func(a, b hubItemRowProps) bool {
	return a.title == b.title && a.current == b.current && a.chosen == b.chosen && a.quiet == b.quiet
})
