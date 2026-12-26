package ui

import (
	"context"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// sideRow is one row in the session list: a heading over a group of sessions, or a session.
type sideRow struct {
	key string
	// heading is the heading text, empty when the row is a session
	heading string
	session *sessionsv1.Session
}

// sideRows lays the sessions out under headings: pinned sessions first, then the rest by the day each was last active.
func sideRows(w *lang.Language, sessions []*sessionsv1.Session, filter string) []sideRow {
	filter = strings.ToLower(strings.TrimSpace(filter))
	var rows []sideRow
	heading := ""
	for _, session := range sessions {
		title := said(session.GetTitle(), session.GetPreview())
		if filter != "" && !strings.Contains(strings.ToLower(title+" "+session.GetDirectory()+" "+session.GetGitBranch()), filter) {
			continue
		}
		group := kit.Day(w, kit.At(session.GetUpdated()))
		switch {
		case session.GetPinned():
			group = w.T("Pinned")
		case session.GetArchived():
			group = w.T("Archived")
		}
		if session.GetDepth() == 0 && group != heading {
			heading = group
			rows = append(rows, sideRow{key: "heading:" + strconv.Itoa(len(rows)) + ":" + group, heading: group})
		}
		rows = append(rows, sideRow{key: session.GetId(), session: session})
	}
	return rows
}

// sidebarProps are the session list's inputs.
type sidebarProps struct {
	app    *core.App
	router *router
}

// sidebar draws the session list beside the conversation: every session in the profile under the day it was last active, with a mark on
// those that run or wait for the user, and where the window works at its foot.
var sidebar = m.Component(func(c *m.Ctx, p sidebarProps) m.Node {
	app := p.app
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	handle := m.UseApp(c)
	sessions := m.UseStore(c, app.Sessions)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	link := m.UseStore(c, app.Link)
	filter, setFilter := m.UseState(c, "")
	chosen, setChosen := m.UseState(c, "")
	focused, setFocused := m.UseState(c, false)
	view := m.UseRef[*m.ViewportHandle](c, nil)

	rows := m.UseMemo(c, func() []sideRow { return sideRows(w, sessions.Rows, filter) }, sessions.Rows, filter, w)
	at := -1
	for n := range rows {
		if rows[n].session != nil && rows[n].session.GetId() == chosen {
			at = n
		}
	}
	step := func(from, by int) {
		for n := from + by; n >= 0 && n < len(rows); n += by {
			if rows[n].session != nil {
				setChosen(rows[n].session.GetId())
				if view.Current != nil {
					view.Current.ScrollToIndex(n, m.ScrollAlignAuto)
				}
				return
			}
		}
	}
	act := func(run func(ctx context.Context, session *sessionsv1.Session) error) {
		if at < 0 {
			return
		}
		session := rows[at].session
		go func() { app.Fail(w.T("Sessions"), run(app.Context(), session)) }()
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
		case ev.Key == m.KeyEnter && at >= 0:
			p.router.session(rows[at].session.GetId())
		case ev.Key == m.KeyEscape:
			handle.SetFocus(focusComposer)
		case ev.Matches("/"):
			handle.SetFocus(focusSessions + "-filter")
		case ev.Matches("p"):
			act(func(ctx context.Context, session *sessionsv1.Session) error {
				pinned := !session.GetPinned()
				return app.Mark(ctx, session, &pinned, nil)
			})
		case ev.Matches("a"):
			act(func(ctx context.Context, session *sessionsv1.Session) error {
				archived := !session.GetArchived()
				return app.Mark(ctx, session, nil, &archived)
			})
		case ev.Matches("r") && at >= 0:
			renameSession(nav, w, app, rows[at].session)
		case (ev.Matches("d") || ev.Key == m.KeyDelete) && at >= 0:
			deleteSession(nav, w, app, rows[at].session)
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	var list m.Node
	switch {
	case !sessions.Loaded && sessions.Problem == "":
		list = m.Box(m.Props{Style: m.NewStyle().PadXY(2, 1)}, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot}))
	case sessions.Problem != "" && len(rows) == 0:
		list = m.Text(sessions.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord).PadXY(2, 1))
	case len(rows) == 0 && filter != "":
		list = m.Text(w.T("No matching sessions"), m.NewStyle().FGColor(th.FGSecondary).PadXY(2, 1))
	case len(rows) == 0:
		list = m.Text(w.T("Your sessions will appear here."), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord).PadXY(2, 1))
	default:
		list = m.VirtualViewport(m.VirtualViewportProps[sideRow]{
			ID:         focusSessions,
			Items:      rows,
			ItemKey:    func(row sideRow) string { return row.key },
			ItemHeight: func(sideRow) int { return 1 },
			HandleRef:  view,
			Style:      kit.Fill(),
			RenderItem: func(row sideRow, _ int) m.Node {
				if row.session == nil {
					return m.Text(row.heading, kit.Line().FGColor(kit.Faint(th)).PadTRBL(0, 2, 0, 2))
				}
				busy, waiting, failed := sessions.State(row.session.GetId())
				return sessionRow(sessionRowProps{session: row.session, current: row.session.GetId() == shown,
					chosen: focused && row.session.GetId() == chosen, busy: busy, waiting: waiting, failed: failed,
					open: func() { p.router.session(row.session.GetId()) }})
			},
		})
	}

	where := link.Reach.Profile
	place := w.T("embedded")
	switch {
	case link.Reach.Server != "" && link.Reach.Local:
		place = w.T("local")
	case link.Reach.Server != "":
		place = strings.TrimPrefix(strings.TrimPrefix(link.Reach.Server, "http://"), "https://")
	}
	mark := th.Success
	if link.Phase != core.Connected || link.Restarting {
		mark = th.Warning
	} else if link.Reach.Fell != "" {
		mark = th.Warning
	}
	return m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusNone,
		Style: m.NewStyle().W(sideWidth).Fixed().HPct(100).Col()},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(1, 0, 1, 0).PadXY(2, 0).GapAll(1)},
			m.Text("icebath", kit.Line().Bold().FGColor(th.Primary)),
			m.Spacer(),
			m.Button(m.ButtonProps{ID: "sessions-new", Label: "+ " + w.T("New"), Variant: m.ButtonText, OnClick: func() { p.router.home(); app.New() }}),
		),
		m.Box(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0).MarginTRBL(0, 0, 1, 0).Fixed()},
			m.Input(m.InputProps{ID: focusSessions + "-filter", Value: &filter, Placeholder: w.T("Search sessions"), OnChange: setFilter,
				OnKeyDown: func(ev *m.KeyEvent) {
					switch ev.Key {
					case m.KeyEscape:
						ev.StopPropagation()
						ev.PreventDefault()
						if filter != "" {
							setFilter("")
						} else {
							handle.SetFocus(focusComposer)
						}
					case m.KeyDown, m.KeyEnter:
						ev.StopPropagation()
						ev.PreventDefault()
						handle.SetFocus(focusSessions)
						step(-1, 1)
					}
				},
				Style: m.NewStyle().WPct(100)})),
		m.Col(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0), OnKeyDownCapture: keys,
			OnFocus: func(*m.FocusEvent) { setFocused(true) }, OnBlur: func(*m.FocusEvent) { setFocused(false) }}, list),
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(1, 0, 0, 0).PadXY(2, 0).GapAll(2)},
			kit.Press(w.T("Browse"), kit.Line().FGColor(th.FGSecondary), p.router.openHub),
			kit.Press(w.T("Settings"), kit.Line().FGColor(th.FGSecondary), func() { p.router.open("settings", "") }),
		),
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(0, 0, 1, 0).PadXY(2, 0).GapAll(1).CursorShape(m.MouseShapePointer),
			OnClick: func(*m.MouseEvent) { p.router.open("profiles", "") }},
			m.Text("●", m.NewStyle().FGColor(mark).W(1).Fixed()),
			m.Text(where, kit.Line().FGColor(th.FG).Shrink(1).MinW(0)),
			m.Text(place, kit.Line().FGColor(th.FGSecondary).Shrink(2).MinW(0)),
		),
	)
})

// sessionRowProps are the inputs for drawing one session in the list.
type sessionRowProps struct {
	session *sessionsv1.Session
	// current marks the session the window shows, and chosen the session picked with the keys
	current, chosen bool
	// busy says a reply runs in the session, waiting that it waits for the user, and failed that its last reply failed
	busy, waiting, failed bool
	open                  func()
}

// sessionRow draws one session in the list: how it is doing and what it is called.
var sessionRow = m.Memo(func(c *m.Ctx, p sessionRowProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	session := p.session
	title := kit.OneLine(said(session.GetTitle(), session.GetPreview(), w.T("Untitled")))
	style := m.NewStyle().WPct(100).H(1).Fixed().PadTRBL(0, 1, 0, 1+2*int(min(session.GetDepth(), 4))).GapAll(1).CursorShape(m.MouseShapePointer)
	ink := th.FGSecondary
	switch {
	case p.chosen:
		style, ink = style.BGColor(th.FGHighlightBG), th.FGHighlight
	case p.current:
		style, ink = style.BGColor(th.BGHover), th.FGHighlight
	}
	var mark m.Node
	switch {
	case p.waiting:
		mark = m.Text("●", m.NewStyle().FGColor(th.Warning).W(1).Fixed())
	case p.busy:
		mark = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Style: m.NewStyle().W(1).Fixed()})
	case p.failed:
		mark = m.Text("●", m.NewStyle().FGColor(th.Error).W(1).Fixed())
	case session.GetUnread():
		mark = m.Text("●", m.NewStyle().FGColor(th.Primary).W(1).Fixed())
	default:
		mark = m.Text(" ", m.NewStyle().W(1).Fixed())
	}
	return m.Row(m.Props{Style: style, OnClick: func(*m.MouseEvent) { p.open() }},
		mark,
		m.Text(title, kit.Line().FGColor(ink).Flex(1).MinW(0)),
	)
}, func(a, b sessionRowProps) bool {
	return a.session == b.session && a.current == b.current && a.chosen == b.chosen && a.busy == b.busy && a.waiting == b.waiting &&
		a.failed == b.failed
})

// renameSession asks for a new title of session and saves it.
func renameSession(nav kit.Nav, w *lang.Language, app *core.App, session *sessionsv1.Session) {
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{
			Title: w.T("Rename session"), Value: session.GetTitle(), Action: w.T("Rename"), Close: close,
			Submit: func(ctx context.Context, title string) error {
				return app.Rename(ctx, session, strings.TrimSpace(title))
			},
		})
	})
}

// isDeleteBlocked reports whether err indicates active or unsettled work blocking session deletion.
func isDeleteBlocked(err error) bool {
	refusal, ok := icebath.RefusalOf(err)
	if !ok || refusal.Session == nil {
		return false
	}
	reason := refusal.Session.GetReason()
	return reason == "session_busy" || reason == "unknown_execution"
}

// deleteSession confirms deletion of session and offers to clear active blockers if the server refuses.
func deleteSession(nav kit.Nav, w *lang.Language, app *core.App, session *sessionsv1.Session) {
	detail := kit.OneLine(said(session.GetTitle(), session.GetPreview(), w.T("Untitled")))
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{
			Title:  w.T("Delete this session?"),
			Detail: detail,
			About:  w.T("Deletes this session along with its messages, continuations, and subagents."),
			Action: w.T("Delete"),
			Danger: true,
			Close:  close,
			Run: func(ctx context.Context) error {
				err := app.Delete(ctx, session, false)
				if !isDeleteBlocked(err) {
					return err
				}
				why := app.Say(err)
				nav.Ask(func(closeForce func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{
						Title:  w.T("Clear active work and delete?"),
						Detail: detail,
						About:  why,
						Action: w.T("Clear and delete"),
						Danger: true,
						Close:  closeForce,
						Run:    func(ctx context.Context) error { return app.Delete(ctx, session, true) },
					})
				})
				return nil
			},
		})
	})
}
