package kit

import (
	"slices"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Action is one thing a user can do in a view. A view lists its actions once, and the page draws their keys in its footer, runs them
// by those keys, and a list offers the ones that belong to a row for that row.
type Action struct {
	// Key runs the action, such as "n", "enter" or "ctrl+s". Empty leaves the action to its button
	Key string
	// Also are more keys that run the action, for one thing that has two keys, such as enter and a letter
	Also []string
	// Title says what the action does, in the window's language
	Title string
	// Run does it
	Run func()
	// Danger marks an action that destroys something
	Danger bool
	// Main marks the action a view most wants taken, which its button shows
	Main bool
	// Quiet keeps the action off the footer while its key still runs it
	Quiet bool
	// Off says why the action cannot run right now, in the window's language. Empty lets it run
	Off string
}

// Tab is one part of a view a user switches to.
type Tab struct {
	// ID identifies the tab
	ID string
	// Title is what the tab is called, in the window's language
	Title string
	// Count shows beside the title when it is above zero
	Count int
}

// PageProps describe the frame around a view.
type PageProps struct {
	// Title is the view's name, in the window's language
	Title string
	// Note is one quiet line beside the title, such as a count or a state
	Note string
	// Tabs are the parts of the view, Tab the one that shows, and OnTab switches to another
	Tabs  []Tab
	Tab   string
	OnTab func(id string)
	// Actions are what a user can do in the view as a whole
	Actions []Action
	// Close leaves the view
	Close func()
	// Busy shows that the view works on something
	Busy bool
}

// Page draws the frame every view shares: a heading with the way back, the view's parts, its body, and a footer with the keys that
// work in it. It runs the view's actions by their keys.
var Page = m.Component(func(c *m.Ctx, p PageProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	nav := UseNav(c)
	win := m.UseWindowSize(c)
	id := m.UseID(c)
	typing := m.UseTyping(c)
	children := c.Children()
	// more lists everything the view can do right now, for the actions the footer has no room to name.
	more := func() { Menu(nav, p.Title, p.Actions) }
	keys := func(ev *m.KeyEvent) {
		if ev.PropagationStopped() || ev.DefaultPrevented() {
			return
		}
		if ev.Key == m.KeyEscape && p.Close != nil {
			ev.StopPropagation()
			ev.PreventDefault()
			p.Close()
			return
		}
		for n, tab := range p.Tabs {
			if n < 9 && ev.Mod == m.ModAlt && ev.Key == m.KeyRune && ev.Rune == rune('1'+n) && p.OnTab != nil {
				ev.StopPropagation()
				ev.PreventDefault()
				p.OnTab(tab.ID)
				return
			}
		}
		if (ev.Matches("]") || ev.Matches("[")) && len(p.Tabs) > 1 && p.OnTab != nil {
			at := 0
			for n, tab := range p.Tabs {
				if tab.ID == p.Tab {
					at = n
				}
			}
			step := 1
			if ev.Matches("[") {
				step = len(p.Tabs) - 1
			}
			ev.StopPropagation()
			ev.PreventDefault()
			p.OnTab(p.Tabs[(at+step)%len(p.Tabs)].ID)
			return
		}
		if runKey(ev, p.Actions, func(action Action) { Why(app, w, action) }) {
			return
		}
		// The list of everything the view can do opens with its own key whenever the view has not bound that key itself.
		if ev.Matches(MoreKey) && slices.ContainsFunc(p.Actions, func(action Action) bool { return action.Run != nil }) {
			ev.StopPropagation()
			ev.PreventDefault()
			more()
		}
	}

	head := []m.Node{
		m.Text("‹", Line().FGColor(th.FGSecondary).CursorShape(m.MouseShapePointer)),
		m.Text(p.Title, Line().Bold().FGColor(th.FGHighlight)),
	}
	if p.Busy {
		head = append(head, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}
	if p.Note != "" {
		head = append(head, m.Text(p.Note, Line().FGColor(th.FGSecondary).Shrink(1).MinW(0)))
	}
	head = append(head, m.Spacer())
	// Tabs that do not fit beside the title give way to the current one and its place among them, which the keys still step through.
	least := min(m.StringWidth(p.Title), titleLeast) + 3
	tabs, at := 0, 0
	named := make([]string, len(p.Tabs))
	for n, tab := range p.Tabs {
		named[n] = tab.Title
		if tab.Count > 0 {
			named[n] += " " + strconv.Itoa(tab.Count)
		}
		tabs += m.StringWidth(named[n]) + 4
		if tab.ID == p.Tab {
			at = n
		}
	}
	folded := len(p.Tabs) > 1 && tabs > win.W-4-least-2
	for n, tab := range p.Tabs {
		id := tab.ID
		if folded && n != at {
			continue
		}
		style := Line().PadXY(1, 0).FGColor(th.FGSecondary).CursorShape(m.MouseShapePointer)
		if id == p.Tab {
			style = style.FGColor(th.Primary).Bold().BGColor(th.FGHighlightBG)
		}
		pick := func(*m.MouseEvent) {
			if p.OnTab == nil {
				return
			}
			if folded {
				// A click on the one tab shown goes to the next one.
				p.OnTab(p.Tabs[(at+1)%len(p.Tabs)].ID)
				return
			}
			p.OnTab(id)
		}
		head = append(head, m.Box(m.Props{Key: "tab:" + id, Style: m.NewStyle().H(1).Fixed(), OnClick: pick}, m.Text(named[n], style)))
		if folded {
			head = append(head, m.Text(w.T("%d of %d", at+1, len(p.Tabs)), Line().FGColor(Faint(th)).Fixed()))
		}
	}

	hints := footer(w, p, win.W-4, typing, more)

	// The page takes focus when nothing inside it can, so its keys keep working in a view without a list. A short title keeps its
	// full width and a long one shrinks down to titleLeast cells, so the note beside it shrinks first.
	return m.Col(m.Props{ID: id, Focusable: true, TabIndex: -1, Style: Fill().BGColor(th.BG).PadXY(2, 0), OnKeyDown: keys},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(1, 0, 1, 0).GapAll(2)},
			m.Row(m.Props{Style: m.NewStyle().H(1).GapAll(2).Shrink(1).MinW(least), OnClick: func(*m.MouseEvent) {
				if p.Close != nil {
					p.Close()
				}
			}}, head[:2]...),
			m.Fragment(head[2:]...),
		),
		m.Col(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0)}, children...),
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(1, 0, 1, 0)}, Hints(th, hints...)),
	)
})

// runKey runs the first action bound to the event's key, calling refused if the action is disabled.
func runKey(ev *m.KeyEvent, actions []Action, refused func(Action)) bool {
	for _, action := range actions {
		if action.Run == nil || !action.takes(ev) {
			continue
		}
		ev.StopPropagation()
		ev.PreventDefault()
		switch {
		case action.Off == "":
			action.Run()
		case refused != nil:
			refused(action)
		}
		return true
	}
	return false
}

// takes reports whether ev is one of the action's keys.
func (a Action) takes(ev *m.KeyEvent) bool {
	if a.Key != "" && ev.Matches(a.Key) {
		return true
	}
	return slices.ContainsFunc(a.Also, func(key string) bool { return key != "" && ev.Matches(key) })
}

// Keys returns the action's keys in the form a hint shows, the main one first.
func (a Action) Keys() string {
	keys := a.Key
	for _, key := range a.Also {
		if key != "" {
			keys += "  " + key
		}
	}
	return strings.TrimSpace(keys)
}

// Why tells the user why action cannot run right now.
func Why(app *core.App, w *lang.Language, action Action) {
	app.Notify(core.Note{Tone: core.ToneInfo, Title: w.Capital(action.Title), Text: action.Off, Key: "off:" + action.Key})
}

// Buttons draws actions as a row of buttons, the main one first in the accent color.
func Buttons(id string, actions ...Action) m.Node {
	return buttonRow(buttonRowProps{id: id, actions: actions})
}

// buttonRowProps are the actions a row of buttons offers and the prefix of their focus IDs.
type buttonRowProps struct {
	id      string
	actions []Action
}

// buttonRow draws the row for Buttons. Quiet actions and actions that cannot run right now are left out. Pressing such an action's
// key shows the reason, and the list of everything the view does shows it too.
var buttonRow = m.Component(func(c *m.Ctx, p buttonRowProps) m.Node {
	w := UseWords(c)
	th := m.UseTheme(c)
	nodes := make([]m.Node, 0, len(p.actions))
	// why is the reason the main action cannot run right now. It is shown in place of that action's button.
	why := ""
	for n, action := range p.actions {
		if action.Run != nil && action.Main && action.Off != "" && why == "" {
			why = action.Off
		}
		if action.Run == nil || action.Off != "" || action.Quiet {
			continue
		}
		variant, role := m.ButtonFlat, m.RoleDefault
		switch {
		case action.Danger:
			role = m.RoleDanger
		case action.Main:
			variant, role = m.ButtonSolid, m.RolePrimary
		}
		title := w.Capital(action.Title)
		if keys := action.Keys(); keys != "" {
			title += "  " + keys
		}
		nodes = append(nodes, m.Button(m.ButtonProps{ID: p.id + "-" + strconv.Itoa(n), Label: title, Variant: variant, Role: role, Compact: true,
			OnClick: action.Run}))
	}
	var reason m.Node
	if why != "" {
		reason = m.Text(why, m.NewStyle().FGColor(Faint(th)).WrapMode(m.WrapWord))
	}
	if len(nodes) == 0 {
		return reason
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems()}, nodes...), reason)
})

// EmptyProps describe a view that has nothing to show. Its texts are in the window's language already.
type EmptyProps struct {
	// Title says what is missing, and About what the user can do about it
	Title, About string
	// Action offers the first thing to do
	Action *Action
	// Problem says what went wrong, in place of the title and the words about it
	Problem string
	// Loading shows that the view still reads its data
	Loading bool
}

// Empty draws a view that has nothing to show yet: that it loads, what went wrong, or what is missing and how to get it.
var Empty = m.Component(func(c *m.Ctx, p EmptyProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	var rows []m.Node
	switch {
	case p.Loading:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	case p.Problem != "":
		rows = append(rows, m.Text(p.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord).AlignText(m.TextCenter)))
	default:
		rows = append(rows, m.Text(p.Title, m.NewStyle().FGColor(th.FG).Bold().AlignText(m.TextCenter)))
		if p.About != "" {
			rows = append(rows, m.Text(p.About, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord).AlignText(m.TextCenter)))
		}
	}
	if p.Action != nil && p.Action.Run != nil && !p.Loading {
		// An action that cannot run right now stays visible and says why, so the user learns what to do first.
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().Justify(m.JustifyCenter)},
			m.Button(m.ButtonProps{ID: "empty-action", Label: w.Capital(p.Action.Title), Variant: m.ButtonSolid, Compact: true, Disabled: p.Action.Off != "",
				OnClick: p.Action.Run})))
		if p.Action.Off != "" {
			rows = append(rows, m.Text(p.Action.Off, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord).AlignText(m.TextCenter)))
		}
	}
	return m.Col(m.Props{Style: Fill().Justify(m.JustifyCenter).Align(m.AlignCenter)},
		m.Col(m.Props{Style: m.NewStyle().MaxW(64).GapAll(1).Align(m.AlignCenter)}, rows...))
})

// titleLeast is the room a long title keeps in a narrow header, in cells.
const titleLeast = 24

// footer returns a view's key hints that fit in room cells: its actions in their order, each key once, then the keys every view has.
// When not every action fits, or some stay off the footer on purpose, a hint says where the rest are.
func footer(w *lang.Language, p PageProps, room int, typing bool, more func()) []Hint {
	wide := func(hint Hint) int { return m.StringWidth(hint.Key) + 1 + m.StringWidth(hint.Does) + 3 }
	var last []Hint
	if len(p.Tabs) > 1 {
		last = append(last, Hint{Key: "[ ]", Does: w.T("switch tab")})
	}
	last = append(last, Hint{Key: "esc", Does: w.T("back"), Run: p.Close})
	used := 0
	for _, hint := range last {
		used += wide(hint)
	}
	rest := Hint{Key: MoreKey, Does: w.T("more"), Run: more}
	var named []Hint
	seen := map[string]bool{}
	hidden := false
	for _, action := range p.Actions {
		switch {
		case action.Key == MoreKey && action.Run != nil:
			// A list that keeps actions off its buttons brings its own list of them.
			rest.Run, hidden = action.Run, true
		case action.Quiet || action.Key == "":
			// Quiet actions and actions without a key are reached through the list of everything the view does.
			hidden = hidden || action.Run != nil
		case action.Off != "":
			// An action that cannot run right now is in the list of everything, with the reason.
			hidden = hidden || action.Run != nil
		case seen[action.Key] || typing && typed(action.Key):
			// One hint per key. While the user types in a field, a key that would only type is no way to act, so it is not hinted.
		default:
			seen[action.Key] = true
			named = append(named, Hint{Key: action.Key, Does: action.Title, Run: action.Run})
		}
	}
	total := used
	for _, hint := range named {
		total += wide(hint)
	}
	if hidden {
		total += wide(rest)
	}
	if total > room {
		hidden = true
		kept := named[:0:0]
		fits := used + wide(rest)
		for _, hint := range named {
			if fits+wide(hint) > room {
				break
			}
			fits += wide(hint)
			kept = append(kept, hint)
		}
		named = kept
	}
	if hidden && !typing {
		named = append(named, rest)
	}
	if typing && len(p.Tabs) > 1 {
		// The keys that switch tabs type into the field too.
		last = last[1:]
	}
	return append(named, last...)
}

// typed reports whether a key puts a character into a text field that has focus.
func typed(key string) bool {
	return key == "space" || len([]rune(key)) == 1
}
