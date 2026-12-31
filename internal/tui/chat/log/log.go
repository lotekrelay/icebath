// Package log draws the transcript as a logbook with one live edge, and the reader of long output.
//
// The transcript is a list of rows ([row]) made from the entries of the followed session ([book]): for each turn what the person asked, the
// work, and the answer. The work of a finished turn folds to one line. [Reader] shows one result from start to end, and [Messages] draws
// stored messages the same way.
package log

import (
	"cmp"
	"maps"
	"slices"
	"strconv"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pasted"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Log shows the transcript of the conversation.
func Log() element.Node { return logView() }

var logView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	// Each conversation that is opened starts at its end with nothing opened, while one that goes on under another ID stays as it is.
	return transcript().Key(strconv.Itoa(chat.At.Seq))
})

// step is how many lines an arrow key scrolls through a row that is taller than the view.
const step = 3

var transcript = component.View(func(c *state.Ctx) element.Node {
	chat, program := state.Use(c, thread.Current), state.Use(c, app.Current)
	l, theme := state.Use(c, link.Current), state.Use(c, app.Theme)
	now, has := chat.Now()
	list, inner := state.UseRef(c, component.ListHandle{}), state.UseRef[*element.Host](c, nil)
	at, choose := state.UseState(c, "") // The row the arrows are on.
	flips, setFlips := state.UseState(c, map[string]bool(nil))
	held, hold := state.UseState(c, map[string]bool(nil))
	reacting, react := state.UseState(c, int64(0))
	pages := state.UseMemo(c, func() *book { return &book{} }, state.OnMount)
	back := state.UseRef(c, false) // The reader was opened from here, so closing it comes back here.
	aloud := speak.UseAloud(c)

	past := usePast(c, chat)
	marked := past.marked
	atEnd := state.Use(c, state.Select(element.WatchLayout(list), func(l element.Layout) bool { return l.Bounds.Empty() || l.AtEnd() }))
	inside := state.Use(c, state.Select(element.WatchState(list), func(s style.State) bool { return s.Has(style.FocusWithin) }))
	reportSize(c, chat, list)

	rows := state.UseMemo(c, func() []*row {
		var v view
		switch {
		case past.shown():
			t := replay(past.messages)
			v.entries, v.latest, v.risk = t.Entries(), t.Latest, t.Risk
		case has:
			v = followed(now)
			v.older = past.earlier
		}
		v.flips, v.held, v.marked, v.dir = flips, held, marked, chat.State().GetDirectory()
		if past.shown() {
			return past.around(pages.rows(v))
		}
		v.out = chat.Out
		return pages.rows(v)
	}, state.On(now.Transcript, flips, held, marked, chat.Out, past.seq, past.earlier))

	// A turn that ends while the person reads further up stays open, since folding it would move what they read.
	running := ""
	if n := len(rows); has && now.Busy() && !past.shown() && n > 0 {
		for _, r := range slices.Backward(rows) {
			if r.kind == liveRow {
				running = r.turn
				break
			}
		}
	}
	state.UseLayoutEffect(c, func() state.Cleanup {
		switch {
		case running != "" && !held[running]:
			next := maps.Clone(held)
			if next == nil {
				next = map[string]bool{}
			}
			next[running] = true
			if atEnd {
				next = map[string]bool{running: true}
			}
			hold(next)
		case running == "" && atEnd && len(held) > 0:
			hold(nil)
		}
		return nil
	}, state.On(running, atEnd))

	// What is new counts from the last row that was in view as the person left the end.
	left := state.UseRef(c, "")
	last := ""
	for _, r := range slices.Backward(rows) {
		if r.kind != liveRow && r.kind != tasksRow {
			last = r.key
			break
		}
	}
	wrote := state.UseRef(c, false) // A reply went on meanwhile.
	state.UseLayoutEffect(c, func() state.Cleanup {
		if left.Current, wrote.Current = "", false; !atEnd {
			left.Current = last
		}
		return nil
	}, state.On(atEnd))
	fresh := 0
	wrote.Current = wrote.Current || !atEnd && running != ""
	if !atEnd && left.Current != "" {
		if from := slices.IndexFunc(rows, func(r *row) bool { return r.key == left.Current }); from >= 0 {
			for _, r := range rows[from+1:] {
				if r.kind != liveRow && r.kind != tasksRow {
					fresh++
				}
			}
		}
	}

	find := func(key string) int { return slices.IndexFunc(rows, func(r *row) bool { return r.key == key }) }
	chosen := find(at)
	var on *row
	if chosen >= 0 {
		on = rows[chosen]
	}
	settle := state.UseRef(c, "")
	flip := state.UseEffectEvent(c, func(key string) {
		next := maps.Clone(flips)
		if next == nil {
			next = map[string]bool{}
		}
		if next[key] = !next[key]; !next[key] {
			delete(next, key)
		}
		settle.Current = key
		setFlips(next)
	})
	// What was opened or folded stays in sight instead of the end.
	state.UseLayoutEffect(c, func() state.Cleanup {
		if key := settle.Current; key != "" {
			settle.Current = ""
			if find(key) < 0 {
				key += "/work"
			}
			list.Current.ScrollToItem(key, style.AlignAuto)
		}
		return nil
	}, state.On(flips))
	end := state.UseEffectEvent(c, func() {
		past.leave()
		left.Current = ""
		list.Current.ScrollTo(style.Point{Y: 1 << 30})
	})
	read := state.UseEffectEvent(c, func(r *row) {
		if about := aboutOf(r); about != "" {
			back.Current = inside
			chat.Show(thread.Reader, about)
		}
	})
	visit := state.UseEffectEvent(c, func(profile, id string) { chat.Open(cmp.Or(profile, chat.Profile), id) })
	act := state.UseMemo(c, func() hands { return hands{flip, read, visit} }, state.OnMount)

	state.UseLayoutEffect(c, func() state.Cleanup {
		if chat.Panel == thread.NoPanel && back.Current {
			back.Current = false
			list.Current.Focus()
		}
		return nil
	}, state.On(chat.Panel))

	// The row a search led to comes into view once it is there.
	target := ""
	if marked != 0 {
		for _, r := range rows {
			if r.marked && r.kind != liveRow {
				target = r.key
				break
			}
		}
	}
	state.UseLayoutEffect(c, func() state.Cleanup {
		if target != "" {
			choose(target)
			list.Current.ScrollToItem(target, style.Center)
		}
		return nil
	}, state.On(target, past.asked))
	state.UseLayoutEffect(c, func() state.Cleanup {
		if key := past.place(rows); key != "" {
			list.Current.ScrollToItem(key, past.align)
		}
		return nil
	}, state.On(past.seq))

	activate := func(r *row) {
		switch {
		case r == nil:
		case r.kind == headRow && r.folds:
			past.older()
		case r.kind == moreRow:
			past.further(r)
		case r.kind == workRow:
			flip(r.turn)
		case r.kind == agentRow:
			back.Current = inside
			chat.Show(thread.Agents, r.agent.GetId())
		case r.kind == sideRow && r.side.GetSessionId() != "":
			visit(chat.Profile, r.side.GetSessionId())
		case r.folds:
			flip(r.key)
		case r.kind == noticeRow || r.kind == saidRow || r.kind == answerRow || r.kind == askedRow:
			if work := r.turn + "/work"; find(work) >= 0 {
				choose(work)
				flip(r.turn)
			}
		}
	}
	walk := func(to int, align style.Align) {
		if to < 0 || to >= len(rows) {
			return
		}
		choose(rows[to].key)
		list.Current.ScrollToItem(rows[to].key, align)
	}
	move := func(by int) {
		box, view := inner.Current.Layout().Bounds, list.Current.Layout()
		switch {
		case chosen < 0:
			walk(len(rows)-1, style.AlignAuto)
		case by > 0 && !box.Empty() && box.Bottom() > view.Content.Bottom():
			list.Current.ScrollTo(style.Point{Y: view.Scroll.Y + min(step, box.Bottom()-view.Content.Bottom())})
		case by < 0 && !box.Empty() && box.Y < view.Content.Y:
			list.Current.ScrollTo(style.Point{Y: view.Scroll.Y - min(step, view.Content.Y-box.Y)})
		case chosen+by >= len(rows):
			end()
		case by < 0:
			align := style.AlignAuto
			if rows[max(chosen-1, 0)].height(view.Content.W) >= view.Content.H {
				align = style.End
			}
			walk(chosen+by, align)
		default:
			walk(chosen+by, style.AlignAuto)
		}
	}
	paging := state.UseRef(c, 0)
	page := func(pages int) {
		view := list.Current.Layout()
		to := view.Scroll.Y + min(max(pages, -1<<20), 1<<20)*max(view.Content.H-2, 1)
		list.Current.ScrollTo(style.Point{Y: min(max(to, 0), view.ScrollMax.Y)})
	}
	question := func(by int) {
		from := chosen
		if from < 0 {
			from = len(rows)
		}
		for i := from + by; i >= 0 && i < len(rows); i += by {
			if rows[i].kind == askedRow {
				walk(i, style.Start)
				return
			}
		}
	}
	leave := func() {
		choose("")
		chat.Field.Current.Focus()
	}
	enter := state.UseEffectEvent(c, func() {
		to := len(rows) - 1
		for i, r := range slices.Backward(rows) {
			if r.kind == answerRow || r.kind == askedRow || r.kind == noticeRow || r.kind == callRow {
				to = i
				break
			}
		}
		if to >= 0 {
			choose(rows[to].key)
		}
		list.Current.Focus()
	})
	scroll := state.UseEffectEvent(c, page)
	state.UseImperativeHandle(c, chat.Log, func() thread.Transcript { return thread.Transcript{Scroll: scroll, End: end, Enter: enter} }, state.OnMount)
	enters := ui.Can("Go into the transcript", "alt+j", enter)
	enters.Global = true
	ui.UseCommands(c, enters)

	commands := useDeeds(c, deeds{chat: chat, now: now, has: has, past: past.shown(), rows: rows, on: on, read: read, react: react, aloud: aloud, activate: func() { activate(on) },
		copy: func(text string) {
			if err := program.Clipboard().Write(text); err != nil {
				l.Tell(link.Notice{ID: "copy", Tone: link.Broke, Title: "Nothing was copied", Body: err.Error()})
				return
			}
			l.Tell(link.Notice{ID: "copy", Tone: link.Good, Title: "Copied", Body: plural(lineCount(text), "line")})
		}})
	said := state.UseMemo(c, func() string { return saidBy(on) }, state.On(on))
	open, links := useLinks(c, said)
	commands = append(commands, open...)
	if inside {
		commands = append(commands, ui.Can("Previous question", "[", func() { question(-1) }), ui.Can("Next question", "]", func() { question(1) }))
		if chat.Wide || chat.Panel == thread.NoPanel {
			ui.UseCommands(c, commands...)
		}
	} else {
		ui.UseCommands(c)
	}

	if !has && !past.shown() {
		if chat.ID == "" {
			return waiting(c, rows, act)
		}
		return component.Col(ui.Filling(component.Props{Padding: style.XY(1, 0)}), ui.Show(chat.Talk, func(link.Talk) element.Node { return nil }))
	}
	props := component.ListProps[*row]{Render: func(e component.Entry[*row]) element.Node {
		on := e.Item.key == at
		props := component.Props{MinWidth: style.Zero, FlexGrow: 1}
		if on {
			props.Ref = inner
		}
		if len(rows) > 0 && e.Item.key == rows[0].key {
			// The list lights its first row while it has the keyboard and none of its rows is selected. The bar says where the arrows are.
			props.BG, props.Margin, props.Padding = theme.BG, style.Edges{Left: -1, Right: -2}, style.Edges{Left: 1, Right: 2}
		}
		return component.Col(props, rowView(rowProps{*e.Item, on && (inside || at != "")}))
	}}
	props.Ref, props.Label, props.Items, props.Style = list, "Transcript", rows, ui.Fill
	props.ItemKey = func(r *row) string { return r.key }
	props.ItemText = func(r *row) string { return cmp.Or(r.text, label(r.call).GetText()) }
	props.RowHeight = func(r *row, width int) int { return r.height(width) }
	props.Selected = state.Bind("", func(string) {}) // The bar in the row says where the arrows are.
	props.FollowEnd, props.Overscan = !past.shown(), 2
	props.OnMouseDown = func(ev *event.MouseEvent) { ev.PreventDefault() } // The mouse leaves the keyboard with the message field.
	props.OnActivate = func(e component.Entry[*row]) {
		if e.Item.kind == answerRow || e.Item.kind == askedRow && !e.Item.folds || e.Item.kind == saidRow || e.Item.kind == noticeRow {
			choose(e.Item.key) // A click on text picks it, for the buttons under the transcript.
			return
		}
		activate(e.Item)
	}
	props.OnRange = func(from, to int) {
		if by := paging.Current; by != 0 && to > 0 {
			paging.Current = 0
			if i := from + 1; by < 0 && i < len(rows) {
				choose(rows[i].key)
			} else if i := min(to, len(rows)) - 1; by > 0 && i >= 0 {
				choose(rows[i].key)
			}
		}
	}
	props.OnKeyDown = func(ev *event.KeyEvent) {
		switch {
		case ev.Matches("down"), ev.Matches("j"):
			move(1)
		case ev.Matches("up"), ev.Matches("k"):
			move(-1)
		case ev.Matches("pagedown"), ev.Matches("space"):
			paging.Current = 1
			page(1)
		case ev.Matches("pageup"):
			paging.Current = -1
			page(-1)
		case ev.Matches("home"):
			walk(0, style.Start)
		case ev.Matches("end"), ev.Matches("ctrl+end"):
			walk(len(rows)-1, style.AlignAuto)
			end()
		case ev.Matches("enter"):
			activate(on)
		case ev.Matches("escape"):
			leave()
		default:
			return
		}
		ev.PreventDefault()
		ev.StopPropagation()
	}
	foot := footProps{fresh: fresh, atEnd: atEnd, writing: running != "", wrote: wrote.Current, past: past.shown(), trouble: trouble(chat), chosen: at != "" && on != nil}
	return element.Provide(reach, act, component.Col(component.Props{Style: ui.Fill},
		component.Selectable(component.SelectableProps{Props: component.Props{Style: ui.Fill}}, component.List(props)),
		footLine(foot, end, commands, past.busy), reactDialog(reactProps{chat, reacting, func() { react(0) }}), links))
})

// followed returns what the rows show of a followed session.
func followed(now link.Talk) view {
	v := view{entries: now.Entries(), busy: now.Busy(), latest: now.Latest, risk: now.Risk, progress: now.Progress(), agents: now.Subagents(), sides: now.Sides(),
		tasks: now.Todos(), mixture: now.Mixture(), activity: now.Activity(), asking: len(now.Approvals()) > 0 || now.Questions() != nil, output: now.State().GetReplyOutput()}
	v.draft, v.thinking = now.Draft()
	return v
}

// waiting shows the first message of a conversation on its way.
func waiting(_ *state.Ctx, rows []*row, act hands) element.Node {
	return element.Provide(reach, act, component.Col(component.Props{Style: ui.Fill}, element.Each(rows, func(r *row) string { return r.key }, func(_ int, r *row) element.Node {
		if r.kind != sentRow {
			return nil
		}
		return rowView(rowProps{row: *r})
	})))
}

// trouble says why the transcript stands still, empty while it follows the conversation.
func trouble(chat thread.Chat) string {
	switch err := chat.Talk.Err(); chat.Talk.Phase() {
	case link.Broken:
		return "The connection to this conversation broke and is opened again. " + link.Sentence(err)
	case link.Ended:
		if err != nil {
			return "This window no longer follows the conversation. " + link.Sentence(err)
		}
		return "This conversation is over."
	}
	return ""
}

type footProps struct {
	fresh   int
	atEnd   bool
	writing bool
	wrote   bool
	past    bool
	trouble string
	chosen  bool
}

// footLine is the line under the transcript: what stands in the way of new lines, how much is new below, and what can be done with the row
// the arrows are on.
func footLine(p footProps, end func(), commands []ui.Command, loading bool) element.Node {
	var all []element.Node
	if p.trouble != "" {
		all = append(all, ui.Status(ui.Failed, p.trouble))
	}
	switch {
	case loading:
		all = append(all, ui.Status(ui.Working, "Looking further back"))
	case p.past:
		all = append(all, clickable("An earlier part of the conversation. Ctrl+End goes back to the newest line", end))
	case p.atEnd:
	case p.fresh > 0 && p.writing:
		all = append(all, clickable("↓ "+plural(p.fresh, "new part")+" below, and the reply goes on. Ctrl+End returns", end))
	case p.fresh > 0:
		all = append(all, clickable("↓ "+plural(p.fresh, "new part")+" below. Ctrl+End returns", end))
	case p.writing:
		all = append(all, clickable("↓ The reply goes on below. Ctrl+End returns", end))
	case p.wrote:
		all = append(all, clickable("↓ The rest of the reply is below. Ctrl+End returns", end))
	default:
		all = append(all, clickable("↓ Ctrl+End returns to the newest line", end))
	}
	if p.chosen && len(commands) > 0 {
		all = append(all, keyLine(commands, false))
	}
	if all == nil {
		return nil
	}
	return component.Col(component.Props{Key: "foot", FlexShrink: style.Off, Padding: style.Edges{Left: 1}}, all...)
}

// keyLine shows commands with their keys. In one line, those that do not fit are left to the help dialog.
func keyLine(commands []ui.Command, wraps bool) element.Node {
	props := component.Props{ColumnGap: 3, RowGap: style.Zero, FlexShrink: style.Off, FlexWrap: style.On}
	if !wraps {
		props.Height, props.Overflow = 1, style.OverflowHidden
	}
	return component.Row(props, element.Each(commands, func(k ui.Command) string { return k.Label }, func(_ int, k ui.Command) element.Node { return small(k) }))
}

// small is a command as a word to click, with its key. It is no Tab stop, since the key does the same.
func small(k ui.Command) element.Node {
	key := ""
	if len(k.Keys) > 0 {
		key = event.KeyName(k.Keys[0])
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off, MouseShape: style.MouseShapePointer, OnMouseDown: func(ev *event.MouseEvent) { ev.PreventDefault() },
		OnClick: func(*event.MouseEvent) { k.Run() }}, component.Text(key, ui.Line, style.Style{Attrs: style.Bold}), ui.Quiet(k.Label, ui.Line))
}

// replay builds the transcript of stored messages.
func replay(all []*sessionsv1.Message) *icebath.Transcript {
	t := &icebath.Transcript{}
	for _, m := range all {
		t.Apply(&agentv1.WatchResponse{Event: &agentv1.WatchResponse_Message{Message: m}})
	}
	return t
}

// Messages draws stored messages outside the followed transcript, such as an earlier page or a conversation of another program.
func Messages(all []*sessionsv1.Message) element.Node { return messages(all) }

var messages = component.New(func(c *state.Ctx, all []*sessionsv1.Message) element.Node {
	flips, setFlips := state.UseState(c, map[string]bool(nil))
	pages := state.UseMemo(c, func() *book { return &book{} }, state.OnMount)
	rows := state.UseMemo(c, func() []*row {
		t := replay(all)
		return pages.rows(view{entries: t.Entries(), latest: t.Latest, risk: t.Risk, flips: flips})
	}, state.On(all, flips))
	flip := state.UseEffectEvent(c, func(keys ...string) {
		next := maps.Clone(flips)
		if next == nil {
			next = map[string]bool{}
		}
		for _, key := range keys {
			if next[key] = !next[key]; !next[key] {
				delete(next, key)
			}
		}
		setFlips(next)
	})
	// A long result opens in two steps, its first lines and then all of it, since the reader is for the conversation that shows.
	press := state.UseEffectEvent(c, func(r *row) {
		switch {
		case r.kind == workRow:
			flip(r.turn)
		case r.open && !r.whole && longer(r):
			flip(r.key + wholeKey)
		case r.whole:
			flip(r.key, r.key+wholeKey)
		case r.folds:
			flip(r.key)
		}
	})
	act := state.UseMemo(c, func() hands { return hands{flip: func(string) {}, link: func(string, string) {}} }, state.OnMount)
	return element.Provide(reach, act, component.Selectable(component.SelectableProps{Props: component.Props{MinWidth: style.Zero}},
		element.Each(rows, func(r *row) string { return r.key }, func(_ int, r *row) element.Node {
			if r.kind == headRow {
				return nil
			}
			return stored(storedProps{*r, press})
		})))
})

type storedProps struct {
	row
	press func(*row)
}

// stored draws a row of stored messages. One that opens is a Tab stop, and Enter opens it.
var stored = component.New(func(c *state.Ctx, p storedProps) element.Node {
	host := state.UseRef[*element.Host](c, nil)
	on := state.Use(c, state.Select(element.WatchState(host), func(s style.State) bool { return s.Has(style.FocusVisible) }))
	props := component.Props{Ref: host, MinWidth: style.Zero}
	if p.folds {
		props.Focusable, props.Role, props.Label = true, "button", cmp.Or(label(p.call).GetText(), p.text)
		props.OnClick = func(*event.MouseEvent) { p.press(&p.row) }
		props.OnKeyDown = func(ev *event.KeyEvent) {
			if ev.Matches("enter") || ev.Matches("space") {
				ev.PreventDefault()
				ev.StopPropagation()
				p.press(&p.row)
			}
		}
	}
	return component.Row(props, rowView(rowProps{p.row, on}))
})

// draftOf returns a message of the person as a draft that replaces it.
func draftOf(m *sessionsv1.Message) thread.Draft {
	d := thread.Draft{Text: m.GetText(), Edits: m.GetId()}
	if shown := m.GetShown(); shown != "" && m.GetDisplay() == "" {
		if folds, ok := pasted.Unfolded(shown, m.GetText()); ok {
			d.Text, d.Folds = shown, folds
		}
	}
	return d
}
