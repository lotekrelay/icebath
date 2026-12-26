package ui

import (
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
)

// focusTranscript is the transcript's focus ID.
const focusTranscript = "transcript"

// itemKind says what one transcript row shows.
type itemKind uint8

const (
	// itemUser is a message the user sent
	itemUser itemKind = iota
	// itemReply is what the model wrote: its text and its reasoning
	itemReply
	// itemCall is one tool call with its result
	itemCall
	// itemResult is a tool result no call in the transcript asked for
	itemResult
	// itemNotice is something the session told between its messages
	itemNotice
	// itemAnswer is what a slash command said
	itemAnswer
	// itemSummary is the summary that stands for older messages
	itemSummary
	// itemPosted is a message an extension shows
	itemPosted
	// itemTurn is the line that sums a finished turn up
	itemTurn
	// itemDraft is the reply the model writes right now
	itemDraft
	// itemUnsent is a message on its way to the server
	itemUnsent
	// itemTrouble is why the last reply failed and what the user can do
	itemTrouble
	// itemLine is a shell command the user ran beside the conversation
	itemLine
)

// item is one transcript row.
type item struct {
	key  string
	kind itemKind
	// gap is how many empty rows lie over the item
	gap int
	// message is the message the item shows, or the message that holds the call it shows
	message *sessionsv1.Message
	// call and result are the tool call the item shows and its result, nil while the call runs
	call   *sessionsv1.ToolCall
	result *sessionsv1.Message
	// progress is the newest progress report from a running call, and risk a finding on its output
	progress *agentv1.Progress
	risk     *agentv1.ToolRisk
	// stale says a newer call to the same tool replaced this result
	stale bool
	// running says the call or the reply still runs
	running bool
	// notice is the typed notice the item shows, and stopped the stop it tells
	notice  *agentv1.Notice
	stopped *agentv1.TurnStopped
	// posted is the extension message the item shows
	posted *icebath.Posted
	// text is the words in a notice, a turn summary, a draft or an unsent message, and more the draft's reasoning
	text, more string
	// trouble is the failed reply the item tells
	trouble trouble
	// line is the shell command the item shows
	line core.Line
}

// trouble is why a reply failed, in the words the server gave, and what the user can do about it.
type trouble struct {
	words    string
	remedies []*agentv1.Remedy
}

// same reports whether two items draw the same.
func (a item) same(b item) bool {
	return a.key == b.key && a.kind == b.kind && a.gap == b.gap && a.message == b.message && a.call == b.call && a.result == b.result &&
		a.progress == b.progress && a.risk == b.risk && a.stale == b.stale && a.running == b.running && a.notice == b.notice &&
		a.stopped == b.stopped && a.posted == b.posted && a.text == b.text && a.more == b.more && a.trouble.words == b.trouble.words &&
		len(a.trouble.remedies) == len(b.trouble.remedies) && a.line == b.line
}

// hidden reports whether a message is one no client shows.
func hidden(message *sessionsv1.Message) bool {
	return message.GetRemoved() || message.GetModelOnly() || message.GetDisplay() == "hidden"
}

// itemsOf lays the shown session out as transcript rows.
func itemsOf(shown core.Shown) []item {
	var items []item
	// times records when each row happened, or the zero time when a row has no time and so happened with the row before it
	var times []time.Time
	t := shown.T
	var turn *agentv1.TurnBoundary
	add := func(next item) {
		if len(items) > 0 {
			prev := items[len(items)-1].kind
			next.gap = 1
			if next.kind == itemCall && (prev == itemCall || prev == itemResult) {
				next.gap = 0
			}
			if next.kind == itemTurn {
				next.gap = 0
			}
		}
		items = append(items, next)
		var at time.Time
		if stamp := next.message.GetTime(); stamp != nil && next.kind != itemCall {
			at = stamp.AsTime()
		}
		times = append(times, at)
	}
	flush := func() {
		if summary := strings.TrimSpace(turn.GetSummary()); summary != "" {
			add(item{key: "turn:" + turn.GetTurnId() + ":" + strconv.Itoa(len(items)), kind: itemTurn, text: summary})
		}
		turn = nil
	}
	if t != nil {
		entries := t.Entries()
		progress := t.Progress()
		for at, entry := range entries {
			message := entry.Message
			switch {
			case entry.Posted != nil:
				add(item{key: "posted:" + entry.Posted.Extension + ":" + entry.Posted.ID + ":" + strconv.Itoa(at), kind: itemPosted, posted: entry.Posted})
			case message == nil:
				kind := itemNotice
				if entry.Noted.GetKind() == agentv1.NoticeKind_NOTICE_KIND_ANSWERED {
					kind = itemAnswer
				}
				add(item{key: "notice:" + strconv.Itoa(at), kind: kind, notice: entry.Noted, stopped: entry.Stopped, text: entry.Notice})
			case hidden(message):
			case message.GetRole() == sessionsv1.Role_ROLE_USER:
				flush()
				turn = entry.Turn
				add(item{key: messageKey(message, at), kind: itemUser, message: message})
			case message.GetRole() == sessionsv1.Role_ROLE_ASSISTANT:
				if strings.TrimSpace(message.GetText()) != "" || strings.TrimSpace(reasoningOf(message)) != "" {
					add(item{key: messageKey(message, at), kind: itemReply, message: message})
				}
				for n, call := range message.GetToolCalls() {
					row := item{key: messageKey(message, at) + ":call:" + strconv.Itoa(n), kind: itemCall, message: message, call: call}
					if n < len(entry.Results) && entry.Results[n] >= 0 && entry.Results[n] < len(entries) {
						row.result = entries[entry.Results[n]].Message
						row.stale = latestOnly(call) && !t.Latest(at, n) && !row.result.GetFailed()
					} else {
						row.running = t.Busy()
						row.progress = progress[call.GetId()]
					}
					row.risk = t.Risk(call.GetId())
					add(row)
				}
			case message.GetRole() == sessionsv1.Role_ROLE_TOOL:
				if !entry.Answered {
					add(item{key: messageKey(message, at), kind: itemResult, message: message, result: message})
				}
			case message.GetSummary() || message.GetCompacted():
				add(item{key: messageKey(message, at), kind: itemSummary, message: message})
			}
		}
		if !t.Busy() {
			flush()
		}
	}
	items = withLines(items, times, shown.Lines)
	if t != nil {
		if text, reasoning := t.Draft(); strings.TrimSpace(text) != "" || strings.TrimSpace(reasoning) != "" {
			add(item{key: "draft", kind: itemDraft, text: text, more: reasoning, running: true})
		}
	}
	for _, unsent := range shown.Unsent {
		add(item{key: "unsent:" + unsent.ID, kind: itemUnsent, text: unsent.Text})
	}
	if t != nil {
		switch {
		case t.SignIn() != nil:
			add(item{key: "trouble", kind: itemTrouble, trouble: trouble{words: said(t.SignIn().GetWords(), t.SignIn().GetWhy()), remedies: t.SignIn().GetRemedies()}})
		case t.Exhausted() != nil:
			add(item{key: "trouble", kind: itemTrouble, trouble: trouble{words: said(t.Exhausted().GetWords(), t.Exhausted().GetReason()), remedies: t.Exhausted().GetRemedies()}})
		case t.Failure() != nil:
			add(item{key: "trouble", kind: itemTrouble, trouble: trouble{words: t.Failure().GetMessage(), remedies: t.Failure().GetRemedies()}})
		}
	}
	return items
}

// withLines puts the shell commands the user ran between the transcript rows, each where it happened.
func withLines(items []item, times []time.Time, lines []core.Line) []item {
	if len(lines) == 0 {
		return items
	}
	merged := make([]item, 0, len(items)+len(lines))
	next := 0
	put := func(before time.Time, all bool) {
		for next < len(lines) && (all || lines[next].At.Before(before)) {
			merged = append(merged, item{key: "line:" + lines[next].ID, kind: itemLine, gap: min(1, len(merged)), line: lines[next]})
			next++
		}
	}
	for n, row := range items {
		// A row without its own time belongs to the row before it, so nothing comes between the two.
		if n < len(times) && !times[n].IsZero() {
			put(times[n], false)
		}
		if len(merged) > 0 && merged[len(merged)-1].kind == itemLine {
			row.gap = 1
		}
		merged = append(merged, row)
	}
	put(time.Time{}, true)
	return merged
}

// said returns the first text that says something.
func said(texts ...string) string {
	for _, text := range texts {
		if strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// messageKey returns what tells a message's row from every other row.
func messageKey(message *sessionsv1.Message, at int) string {
	switch {
	case message.GetUid() != "":
		return "m:" + message.GetUid()
	case message.GetId() != 0:
		return "m:" + strconv.FormatInt(message.GetId(), 10)
	}
	return "m@" + strconv.Itoa(at)
}

// reasoningOf returns the reasoning a client shows for a reply: its shown reasoning when set, and its raw reasoning otherwise.
func reasoningOf(message *sessionsv1.Message) string {
	if shown := message.GetShownReasoning(); shown != "" {
		return shown
	}
	return message.GetReasoning()
}

// label returns a tool call's label, which says what the call does in the user's words.
func label(call *sessionsv1.ToolCall) *sessionsv1.ToolLabel {
	if labels := call.GetLabels(); len(labels) > 0 {
		return labels[0]
	}
	return nil
}

// latestOnly reports whether only the newest result of the call's tool counts.
func latestOnly(call *sessionsv1.ToolCall) bool {
	return label(call).GetLatestOnly()
}

// transcriptProps configure the transcript.
type transcriptProps struct {
	app    *core.App
	router *router
	shown  core.Shown
	// reasoning shows the model's reasoning expanded by default
	reasoning bool
	// pageRef receives a callback that focuses and scrolls the transcript by one page
	pageRef *m.Ref[func(int) bool]
	// edit starts editing an earlier user message
	edit func(*sessionsv1.Message)
	// chose reports the selected item kind, whether it can expand or collapse, and whether a row is selected
	chose func(kind itemKind, canFold, has bool)
}

// transcript draws the session's messages, newest at the bottom, and follows the reply while it streams.
var transcript = m.Component(func(c *m.Ctx, p transcriptProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	clipboard := m.UseClipboard(c)
	items := m.UseMemo(c, func() []item { return itemsOf(p.shown) }, p.shown.Seq, p.shown.ID)
	view := m.UseRef[*m.ViewportHandle](c, nil)
	visible := m.UseRef(c, [2]int{-1, -1})
	bottom, setBottom := m.UseState(c, true)
	focused, setFocused := m.UseState(c, false)
	chosen, setChosen := m.UseState(c, "")
	opened, setOpened := m.UseUpdater(c, map[string]bool{})
	reasoningRef := m.UseRef(c, p.reasoning)
	reasoningRef.Current = p.reasoning

	// A new session starts at its newest message with nothing chosen.
	m.UseEffect(c, func() m.Cleanup {
		setChosen("")
		setOpened(func(map[string]bool) map[string]bool { return map[string]bool{} })
		visible.Current = [2]int{-1, -1}
		if view.Current != nil {
			view.Current.ScrollToEnd()
		}
		return nil
	}, p.shown.ID)

	at := -1
	for i := range items {
		if items[i].key == chosen {
			at = i
		}
	}
	// The parent learns of selection changes so footer hints stay updated.
	kind, canFold, has := itemUser, false, false
	if focused && at >= 0 {
		kind, canFold, has = items[at].kind, foldable(items[at]), true
	}
	m.UseEffect(c, func() m.Cleanup {
		if p.chose != nil {
			p.chose(kind, canFold, has)
		}
		return nil
	}, kind, canFold, has)

	setFold := func(it item, open bool) {
		setOpened(func(cur map[string]bool) map[string]bool {
			next := make(map[string]bool, len(cur)+1)
			for k, v := range cur {
				next[k] = v
			}
			next[it.key] = open
			return next
		})
	}
	toggle := func(it item) {
		setOpened(func(cur map[string]bool) map[string]bool {
			next := make(map[string]bool, len(cur)+1)
			for k, v := range cur {
				next[k] = v
			}
			next[it.key] = !isOpen(cur, it, reasoningRef.Current)
			return next
		})
	}
	choose := func(to int) {
		if len(items) == 0 {
			return
		}
		to = max(0, min(to, len(items)-1))
		setChosen(items[to].key)
		if view.Current != nil {
			view.Current.ScrollToIndex(to, m.ScrollAlignAuto)
		}
	}
	if p.pageRef != nil {
		p.pageRef.Current = func(dir int) bool {
			if len(items) == 0 || view.Current == nil {
				return false
			}
			handle.SetFocus(focusTranscript)
			start, end := visible.Current[0], visible.Current[1]
			if dir < 0 {
				target := max(0, len(items)-1)
				if start > 0 {
					target = max(0, start-1)
				} else if start == 0 {
					target = 0
				} else if at > 0 {
					target = max(0, at-5)
				}
				setChosen(items[target].key)
				view.Current.ScrollToIndex(target, m.ScrollAlignEnd)
				return true
			}
			if bottom || end < 0 || end >= len(items) {
				setChosen(items[len(items)-1].key)
				view.Current.ScrollToEnd()
				return true
			}
			target := min(len(items)-1, end)
			setChosen(items[target].key)
			view.Current.ScrollToIndex(target, m.ScrollAlignStart)
			return true
		}
	}
	m.UseEffect(c, func() m.Cleanup {
		return func() {
			if p.pageRef != nil {
				p.pageRef.Current = nil
			}
		}
	}, m.OnMount)
	keys := func(ev *m.KeyEvent) {
		if ev.Mod&(m.ModCtrl|m.ModAlt|m.ModSuper) != 0 {
			return
		}
		took := true
		switch {
		case ev.Key == m.KeyEscape || ev.Key == m.KeyTab:
			handle.SetFocus(focusComposer)
		case ev.Key == m.KeyUp || ev.Matches("k"):
			if at < 0 {
				choose(len(items) - 1)
			} else {
				choose(at - 1)
			}
		case ev.Key == m.KeyDown || ev.Matches("j"):
			if at >= 0 {
				choose(at + 1)
			}
		case ev.Matches("g"):
			choose(0)
		case ev.Matches("G"):
			choose(len(items) - 1)
			if view.Current != nil {
				view.Current.ScrollToEnd()
			}
		case ev.Key == m.KeyEnter || ev.Key == m.KeySpace:
			if at >= 0 && foldable(items[at]) {
				toggle(items[at])
			} else {
				took = false
			}
		case ev.Key == m.KeyLeft:
			if at >= 0 && foldable(items[at]) {
				setFold(items[at], false)
			} else {
				took = false
			}
		case ev.Key == m.KeyRight:
			if at >= 0 && foldable(items[at]) {
				setFold(items[at], true)
			} else {
				took = false
			}
		case ev.Matches("c") && at >= 0:
			if text := strings.TrimSpace(copied(items[at])); text != "" {
				clipboard.Copy(text)
				p.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Key: "copied"})
			}
		case ev.Matches("o") && at >= 0 && len(items[at].result.GetResult().GetSaved()) > 0:
			openSaved(p.app, p.router, items[at], items[at].result.GetResult().GetSaved()[0].GetPath())
		case ev.Matches("e") && at >= 0 && items[at].kind == itemUser && items[at].message.GetId() != 0 && p.edit != nil:
			p.edit(items[at].message)
			handle.SetFocus(focusComposer)
		case ev.Matches("b") && at >= 0 && items[at].kind == itemUser && items[at].message.GetId() != 0:
			before := items[at].message.GetId()
			go func() {
				ctx := p.app.Context()
				stored, err := p.app.Stored(ctx, p.shown.ID)
				if err == nil {
					err = p.app.Branch(ctx, stored, before)
				}
				if err != nil {
					p.app.Fail(w.As("verb", "Branch"), err)
				}
			}()
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	if len(items) == 0 {
		if p.shown.Opening {
			return m.Col(m.Props{Style: kit.Fill().Justify(m.JustifyCenter).Align(m.AlignCenter)},
				m.Spinner(m.SpinnerProps{Label: w.T("Opening session..."), Role: m.RolePrimary}))
		}
		return m.Col(m.Props{Style: kit.Fill().Justify(m.JustifyCenter).Align(m.AlignCenter)},
			m.Text(w.T("No messages yet"), m.NewStyle().FGColor(th.FGSecondary)))
	}

	var jump m.Node
	if !bottom {
		jump = m.Row(m.Props{Style: m.NewStyle().Absolute().BottomOffset(0).WPct(100).H(1).Justify(m.JustifyCenter).IgnorePointer()},
			m.Button(m.ButtonProps{ID: "transcript-end", Label: w.As("messages", "Newest") + " ↓", Variant: m.ButtonFilled, Compact: true, Rounded: m.RadiusPill,
				OnClick: func() {
					if view.Current != nil {
						view.Current.ScrollToEnd()
					}
				}}))
	}
	return m.Col(m.Props{
		Style:            kit.Fill(),
		OnKeyDownCapture: keys,
		OnFocus: func(*m.FocusEvent) {
			setFocused(true)
			if at < 0 && len(items) > 0 {
				setChosen(items[len(items)-1].key)
			}
		},
		OnBlur: func(*m.FocusEvent) { setFocused(false) },
	},
		// Dragging over the transcript marks text, and releasing the mouse button copies it.
		m.Selectable(m.SelectableProps{ID: "transcript-marked", CopyOnRelease: true, Style: kit.Fill(),
			OnCopy: func(string) { p.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Key: "copied"}) }},
			m.VirtualViewport(m.VirtualViewportProps[item]{
				ID:        focusTranscript,
				Items:     items,
				ItemKey:   func(it item) string { return it.key },
				FollowEnd: true,
				Overscan:  4,
				EstimateHeight: func(it item, width int) int {
					return estimate(it, min(width, measure))
				},
				RenderItem: func(it item, _ int) m.Node {
					return entry(entryProps{app: p.app, router: p.router, it: it, open: isOpen(opened, it, p.reasoning), chosen: focused && it.key == chosen,
						toggle: toggle})
				},
				OnRangeChange: func(start, end int) {
					visible.Current = [2]int{start, end}
				},
				HandleRef:  view,
				OnAtBottom: setBottom,
				Style:      kit.Fill(),
			})),
		jump,
	)
})

// isOpen reports whether it renders expanded: user overrides take precedence over reasoning and item defaults.
func isOpen(opened map[string]bool, it item, reasoning bool) bool {
	if open, set := opened[it.key]; set {
		return open
	}
	if it.kind == itemReply {
		return reasoning
	}
	return opensByDefault(it)
}

// estimate guesses how many rows an item takes at width cells, before it is measured.
func estimate(it item, width int) int {
	width = max(20, width)
	rows := it.gap
	lines := func(text string) int {
		n := 0
		for _, line := range strings.Split(text, "\n") {
			n += 1 + len(line)/width
		}
		return n
	}
	switch it.kind {
	case itemUser:
		rows += lines(userText(it.message)) + 2
	case itemReply:
		rows += lines(it.message.GetText())
	case itemDraft, itemUnsent:
		rows += lines(it.text) + 1
	case itemNotice:
		rows += lines(said(it.notice.GetText(), it.text))
	case itemAnswer:
		rows += lines(said(it.notice.GetText(), it.text)) + 3
	case itemSummary:
		rows += lines(it.message.GetText()) + 3
	case itemPosted:
		if it.posted != nil {
			rows += lines(it.posted.Text) + 3
		} else {
			rows += 3
		}
	case itemTrouble:
		rows += lines(it.trouble.words) + 3
	case itemTurn:
		rows += lines(it.text)
	case itemLine:
		rows += 1 + min(lineRows, lines(it.line.Output)) + 2
	default:
		rows++
	}
	return max(1, rows)
}

// copied returns the text the user copies from a row: a message's words, or the output of a tool call or a shell command.
func copied(it item) string {
	switch it.kind {
	case itemUser:
		return userText(it.message)
	case itemReply:
		return it.message.GetText()
	case itemCall, itemResult:
		if text := readable(it.result); strings.TrimSpace(text) != "" {
			return text
		}
		return label(it.call).GetPreview()
	case itemSummary:
		return it.message.GetText()
	case itemNotice, itemAnswer:
		return said(it.notice.GetText(), it.text)
	case itemLine:
		return said(it.line.Output, it.line.Command)
	case itemPosted:
		if it.posted != nil {
			return it.posted.Text
		}
	}
	return it.text
}
