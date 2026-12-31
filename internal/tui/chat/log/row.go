package log

import (
	"cmp"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const (
	longQuestion = 14 // How many lines of a message of the person show before it folds.
	shortened    = 6  // How many lines of a folded one show.
	longThought  = 4  // How many lines of what the model reasons right now show.
	longAnswer   = 20 // From how many lines on the reader is worth opening for a message.
	fewTasks     = 8  // How many items of a to-do list show at once.
)

// hands are what a row does when it is clicked. They stay the same, so a row is drawn again only when what it shows changed.
type hands struct {
	flip func(key string)
	read func(r *row) // Nil where there is no reader.
	link func(profile, id string)
}

var reach = state.NewContext(hands{flip: func(string) {}, read: func(*row) {}, link: func(string, string) {}})

type rowProps struct {
	row
	at bool // The arrows are on it.
}

// rowView draws a row: a bar when the arrows are on it, a glyph, and what it says.
var rowView = component.Memo(component.New(func(c *state.Ctx, p rowProps) element.Node {
	t, r := state.Use(c, app.Theme), &p.row
	glyph, body, look := element.Node(nil), element.Node(nil), style.Style{}
	ink := func(mark string, color style.Color) element.Node {
		return component.Text(mark, style.Style{FG: color, Width: 1, FlexShrink: style.Off, Ornament: style.On})
	}
	switch r.kind {
	case headRow:
		return headView(r)
	case askedRow:
		look.BG = t.BGSecondary
		glyph, body = ink("›", t.Primary), questionView(*r)
	case sentRow:
		look.BG = t.BGSecondary
		glyph, body = ui.Mark(ui.Working), sentView(*r)
	case steerRow:
		glyph, body = ink("↳", t.Primary), told(r, "Read while it worked")
	case heardRow:
		glyph, body = ink("·", t.FGSecondary), component.Text(r.text, ui.Prose)
	case eventRow:
		glyph, body = ink("◆", t.FGSecondary), eventView(*r)
	case cardRow:
		glyph, body = ink("▣", t.Primary), cardView(*r)
	case postRow:
		glyph, body = ink("▣", t.Primary), postView(*r)
	case noticeRow:
		glyph, body = noticeView(t, r)
	case summaryRow:
		glyph, body = ink("≡", t.FGSecondary), summaryView(*r)
	case workRow:
		glyph, body = fold(t, r), ui.Quiet(cmp.Or(r.text, "Work"), ui.Line)
	case thoughtRow:
		glyph, body = ink("∴", t.FGSecondary), thoughtView(*r)
	case saidRow:
		glyph, body = ink("·", t.FGSecondary), prose(proseProps{text: r.text})
	case callRow:
		return framed(t, p, look, nil, callView(*r))
	case agentRow:
		return framed(t, p, look, nil, agentView(*r))
	case answerRow:
		body = answerView(*r)
	case sideRow:
		glyph, body = ink("◇", t.Primary), sideView(*r)
	case closeRow:
		body = ui.Quiet(r.text, ui.Line)
	case tasksRow:
		glyph, body = ink("☰", t.FGSecondary), tasksView(*r)
	case mixtureRow:
		glyph, body = ui.Mark(ui.Working), mixtureView(*r)
	case liveRow:
		glyph, body = ui.Mark(ui.Working), goingView(*r)
		if r.marked {
			glyph = ui.Mark(ui.Attention)
		}
	case moreRow:
		glyph, body = ink("↕", t.Primary), component.Text(r.text, ui.Line, style.Style{FG: t.Primary})
	}
	if glyph == nil {
		glyph = component.Text(" ", style.Style{Width: 1, FlexShrink: style.Off, Ornament: style.On})
	}
	return framed(t, p, look, glyph, body)
}))

// framed puts a row's glyph beside what it says.
func framed(t style.Theme, p rowProps, look style.Style, glyph, body element.Node) element.Node {
	edge := style.Border{Frame: style.FrameHidden, Sides: style.Left}
	if p.at || p.marked && p.kind != liveRow {
		edge.Frame, edge.Color = style.FrameBar, t.Primary
		if !p.at {
			edge.Color = t.Warning
		}
	}
	top := 0
	if p.first {
		top = 1
	}
	inner := component.Props{Gap: 1, MinWidth: style.Zero, Border: edge, AlignItems: style.Start, Padding: style.Edges{Right: 1}}
	inner.BG = look.BG
	return component.Col(component.Props{Padding: style.Edges{Top: style.Cells(top)}, MinWidth: style.Zero, FlexGrow: 1},
		component.Row(inner, glyph, component.Col(component.Props{Style: ui.Fill}, body)))
}

// fold is the arrow of something that opens.
func fold(t style.Theme, r *row) element.Node {
	mark := "▸"
	if r.open {
		mark = "▾"
	}
	return component.Text(mark, style.Style{FG: t.FGSecondary, Width: 1, FlexShrink: style.Off, Ornament: style.On})
}

var headView = component.New(func(c *state.Ctx, r *row) element.Node {
	words := link.Words(c)
	var parts []string
	if !r.since.IsZero() {
		parts = append(parts, "Started "+moment(words, r.since))
	}
	if r.text != "" {
		parts = append(parts, r.text)
	}
	if r.folds {
		parts = append(parts, "enter reads what came before the summary")
	}
	return ui.Quiet(strings.Join(parts, " · "), ui.Line, style.Style{Padding: style.Edges{Left: 3}})
})

// moment writes when something happened: the time today, and the day before that.
func moment(words interface {
	Clock(time.Time) string
	DayMonth(time.Time) string
}, at time.Time) string {
	at = at.Local()
	now := time.Now()
	if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
		return words.Clock(at)
	}
	return words.DayMonth(at) + ", " + words.Clock(at)
}

// folded returns the text of something long, cut while it is closed, with a line that says how much is left.
func folded(r *row, text string) (string, element.Node) {
	all := strings.Split(text, "\n")
	if !r.folds || r.open {
		return text, nil
	}
	if len(all) <= shortened {
		short := []rune(text)
		return string(short[:min(len(short), shortened*proseWidth)]) + "...", ui.Quiet("Enter shows all of it", ui.Line)
	}
	return strings.Join(all[:shortened], "\n"), ui.Quiet("Enter shows "+plural(len(all)-shortened, "more line"), ui.Line)
}

// questionView draws a message of the person with what came along.
var questionView = component.New(func(c *state.Ctx, r row) element.Node {
	t, words := state.Use(c, app.Theme), link.Words(c)
	text, rest := folded(&r, r.text)
	var when element.Node
	if stamp := r.message.GetTime(); stamp != nil {
		when = ui.Quiet(moment(words, stamp.AsTime()), ui.Line, style.Style{FlexShrink: style.Off, Ornament: style.On})
	}
	return component.Row(component.Props{Gap: 2, MinWidth: style.Zero},
		component.Col(component.Props{Style: ui.Fill}, component.Text(text, ui.Prose, style.Style{FG: t.FGHighlight}), rest, along(r.message), warned(r.message), reactions(r.message)), when)
})

// along shows what a message carried: its attachments, each with why it failed, and its images.
func along(m *sessionsv1.Message) element.Node {
	var all []element.Node
	for _, a := range m.GetAttachments() {
		if a.GetFailure() != "" {
			all = append(all, ui.Status(ui.Failed, a.GetReference()+"  "+a.GetFailure()))
			continue
		}
		line := a.GetReference()
		if a.GetTokens() > 0 {
			line += " · " + brief(a.GetTokens()) + " tokens"
		}
		all = append(all, ui.Quiet("+ "+line, ui.Line))
	}
	images, videos := 0, 0
	for _, media := range m.GetMedia() {
		if strings.HasPrefix(media.GetMimeType(), "video/") {
			videos++
		} else {
			images++
		}
	}
	if images > 0 {
		all = append(all, ui.Quiet("+ "+plural(images, "image")+", o shows", ui.Line))
	}
	if videos > 0 {
		all = append(all, ui.Quiet("+ "+plural(videos, "video"), ui.Line))
	}
	if all == nil {
		return nil
	}
	return component.Col(component.Props{MinWidth: style.Zero}, all...)
}

// warned says what kept a message from the model.
func warned(m *sessionsv1.Message) element.Node {
	var all []element.Node
	if words := m.GetWithheld(); words != "" {
		all = append(all, ui.Status(ui.Attention, "A hook kept this from the model. "+words))
	}
	if words := m.GetRefused(); words != "" {
		all = append(all, ui.Status(ui.Attention, words))
	}
	if all == nil {
		return nil
	}
	return component.Col(component.Props{MinWidth: style.Zero}, all...)
}

func reactions(m *sessionsv1.Message) element.Node {
	var all []string
	for _, r := range m.GetReactions() {
		who := r.GetAuthor()
		switch who {
		case "user", "":
			who = "you"
		case "agent":
			who = "the agent"
		}
		all = append(all, r.GetEmoji()+" "+who)
	}
	if all == nil {
		return nil
	}
	return ui.Quiet(strings.Join(all, "  "), ui.Line)
}

// sentView draws a message the server has not taken yet.
var sentView = component.New(func(c *state.Ctx, r row) element.Node {
	doing := map[thread.Way]string{thread.Steer: "Sending to the running reply", thread.Redirect: "Correcting the running reply", thread.Side: "Asking beside the conversation",
		thread.Background: "Starting in the background", thread.Rewrite: "Sending again from there", thread.Requeue: "Changing the queued message"}[r.sending.Way]
	text := r.text
	if all := strings.Split(text, "\n"); len(all) > longQuestion {
		text = strings.Join(all[:shortened], "\n") + "\n..."
	}
	return component.Row(component.Props{Gap: 2, MinWidth: style.Zero},
		component.Col(component.Props{Style: ui.Fill}, component.Text(text, ui.Prose)),
		ui.Quiet(cmp.Or(doing, "Sending"), ui.Line, style.Style{FlexShrink: style.Off}))
})

// told shows a line that says what a message is above the message.
func told(r *row, what string) element.Node {
	return component.Col(component.Props{MinWidth: style.Zero}, ui.Quiet(what, ui.Line), component.Text(r.text, ui.Prose), along(r.message), warned(r.message), reactions(r.message))
}

// eventView draws a message icebath put into the conversation by itself.
var eventView = component.New(func(c *state.Ctx, r row) element.Node {
	first, rest, more := strings.Cut(r.text, "\n")
	what := "Told the agent"
	switch once := r.message.GetOnce(); {
	case strings.HasPrefix(once, "delegation:"):
		what = "A subagent reported"
	case strings.HasPrefix(once, "completion:"):
		what = "Something finished in the background"
	}
	if !r.open {
		return component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, component.Text(what, ui.Line, style.Style{FlexShrink: style.Off}), ui.Quiet(oneLine(first), ui.Line, ui.Fill))
	}
	if !more {
		rest = ""
	}
	return component.Col(component.Props{MinWidth: style.Zero}, component.Text(what), prose(proseProps{text: strings.TrimSpace(first + "\n" + rest)}))
})

// cardView draws a card an extension stored in the session.
var cardView = component.New(func(c *state.Ctx, r row) element.Node {
	var card struct {
		Extension, Title, Text string
		Attrs                  map[string]string
	}
	text := r.text
	title := "Extension"
	if json.Unmarshal([]byte(r.message.GetShown()), &card) == nil {
		title, text = cmp.Or(card.Title, card.Extension, title), cmp.Or(card.Text, text)
	}
	return component.Col(component.Props{MinWidth: style.Zero}, component.Row(component.Props{Gap: 2}, ui.Title(title, ui.Line), from(card.Extension, title)), prose(proseProps{text: text}))
})

func from(extension, title string) element.Node {
	if extension == "" || extension == title {
		return nil
	}
	return ui.Quiet("from "+extension, ui.Line)
}

// postView draws a message an extension shows and may still change.
var postView = component.New(func(c *state.Ctx, r row) element.Node {
	words := link.Words(c)
	about := ""
	if !r.posted.At.IsZero() {
		about = moment(words, r.posted.At)
	}
	if r.posted.Edited {
		about = strings.TrimSpace("changed " + about)
	}
	return component.Col(component.Props{MinWidth: style.Zero},
		component.Row(component.Props{Gap: 2}, ui.Title(cmp.Or(r.posted.Extension, "Extension"), ui.Line), ui.Quiet(about, ui.Line)), prose(proseProps{text: r.text}))
})

// noticeView returns the glyph and the words of what the session told.
func noticeView(t style.Theme, r *row) (glyph, body element.Node) {
	text := strings.TrimSpace(r.text)
	mark := func(s ui.State) element.Node { return ui.Mark(s) }
	quiet := func(sign string) element.Node {
		return component.Text(sign, style.Style{FG: t.FGSecondary, Width: 1, FlexShrink: style.Off, Ornament: style.On})
	}
	kind := r.noted.GetKind()
	command := r.noted.GetCommand()
	if command == "" && strings.HasPrefix(text, "`/") { // A notice of a snapshot keeps no kind, and the answer to a command starts with it.
		if first, _, _ := strings.Cut(text, "\n"); strings.HasSuffix(strings.TrimSpace(first), "`") {
			kind, command = agentv1.NoticeKind_NOTICE_KIND_ANSWERED, strings.Trim(strings.TrimSpace(first), "`")
		}
	}
	switch {
	case r.stopped != nil:
		return quiet("■"), prose(proseProps{text: text})
	case kind == agentv1.NoticeKind_NOTICE_KIND_ANSWERED:
		text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "`"+command+"`"), command))
		return quiet("/"), answered(answer{command, text, r.key})
	case kind == agentv1.NoticeKind_NOTICE_KIND_FAILED:
		return mark(ui.Failed), prose(proseProps{text: text})
	case kind == agentv1.NoticeKind_NOTICE_KIND_WARNING:
		return mark(ui.Attention), prose(proseProps{text: text})
	case kind == agentv1.NoticeKind_NOTICE_KIND_REFUSED:
		return mark(ui.Attention), prose(proseProps{text: text})
	case kind == agentv1.NoticeKind_NOTICE_KIND_STEERED:
		return quiet("↳"), component.Col(component.Props{MinWidth: style.Zero}, ui.Quiet(text, ui.Prose), component.Text(r.noted.GetSteered(), ui.Prose))
	case kind == agentv1.NoticeKind_NOTICE_KIND_QUEUED, kind == agentv1.NoticeKind_NOTICE_KIND_STOPPING, kind == agentv1.NoticeKind_NOTICE_KIND_REDIRECTED:
		return quiet("↳"), ui.Quiet(text, ui.Prose)
	}
	return quiet("·"), prose(proseProps{text: text})
}

type answer struct{ command, text, key string }

// answered draws what a command said.
var answered = component.New(func(c *state.Ctx, a answer) element.Node {
	t := state.Use(c, app.Theme)
	return component.Col(component.Props{MinWidth: style.Zero}, component.Text(strings.TrimPrefix(a.command, "/"), ui.Line, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
		prose(proseProps{text: a.text}))
})

// summaryView draws the summary that took the place of older messages.
var summaryView = component.New(func(c *state.Ctx, r row) element.Node {
	line := "Older messages summarized for the agent"
	if r.count > 0 {
		line = plural(r.count, "older message") + " summarized for the agent"
	}
	if !r.open {
		return ui.Quiet(line+" · enter reads it", ui.Line)
	}
	return component.Col(component.Props{MinWidth: style.Zero, Gap: 1}, ui.Quiet(line, ui.Line), prose(proseProps{text: r.text}))
})

// thoughtView draws what the model reasoned: its length in words while it is folded, and its last lines while it reasons.
var thoughtView = component.New(func(c *state.Ctx, r row) element.Node {
	what := "Reasoned"
	if r.live {
		what = "Reasoning"
	}
	line := ui.Quiet(what+" · "+plural(r.count, "word"), ui.Line)
	if !r.open {
		return line
	}
	if !r.live {
		return component.Col(component.Props{MinWidth: style.Zero}, line, ui.Quiet(r.text, ui.Prose, style.Style{Attrs: style.Italic}))
	}
	text := r.text
	if runes := []rune(text); len(runes) > longThought*proseWidth {
		text = string(runes[len(runes)-longThought*proseWidth:])
	}
	return component.Col(component.Props{MinWidth: style.Zero}, line,
		component.Col(component.Props{MaxHeight: longThought, Overflow: style.OverflowHidden, JustifyContent: style.End, MinWidth: style.Zero},
			ui.Quiet(text, ui.Prose, style.Style{Attrs: style.Italic, FlexShrink: style.Off})))
})

// answerView draws the answer, also while it is written.
var answerView = component.New(func(c *state.Ctx, r row) element.Node {
	return component.Col(component.Props{MinWidth: style.Zero}, prose(proseProps{text: r.text, live: r.live}), images(r.message), reactions(r.message))
})

func images(m *sessionsv1.Message) element.Node {
	if len(m.GetMedia()) == 0 {
		return nil
	}
	return along(&sessionsv1.Message{Media: m.GetMedia()})
}

// sideView draws an answer that came beside the conversation.
var sideView = component.New(func(c *state.Ctx, r row) element.Node {
	t, act := state.Use(c, app.Theme), state.Use(c, reach)
	if r.side == nil {
		return prose(proseProps{text: r.text})
	}
	what := "Asked on the side"
	if r.side.GetKind() == "background" {
		what = "Done in the background"
		if r.side.GetFailed() {
			what = "Failed in the background"
		}
	}
	var words, open element.Node
	if words = prose(proseProps{text: r.side.GetText()}); r.side.GetFailed() {
		words = component.Text(r.side.GetText(), ui.Prose, style.Style{FG: t.Danger})
	}
	if id := r.side.GetSessionId(); id != "" {
		open = clickable("Enter opens the conversation it ran in", func() { act.link("", id) })
	}
	return component.Col(component.Props{MinWidth: style.Zero}, component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, ui.Quiet(what, ui.Line, style.Style{FlexShrink: style.Off}),
		component.Text(r.side.GetQuestion(), ui.Line, ui.Fill, style.Style{FG: t.FGHighlight})), words, open)
})

// clickable is a line that does something when it is clicked. The keyboard has a key for the same.
func clickable(words string, do func()) element.Node {
	return component.Row(component.Props{MinWidth: style.Zero, AlignSelf: style.Start, MouseShape: style.MouseShapePointer, OnClick: func(ev *event.MouseEvent) {
		ev.StopPropagation()
		do()
	}}, ui.Quiet(words, ui.Line))
}

// tasksView draws the to-do list, with what is under way in sight.
var tasksView = component.New(func(c *state.Ctx, r row) element.Node {
	head := component.Row(component.Props{Gap: 2}, component.Text("To do"), ui.Quiet(doneOf(r.tasks.GetTodos()), ui.Line))
	if !r.open {
		return head
	}
	return component.Col(component.Props{MinWidth: style.Zero}, head, todoLines(r.tasks.GetTodos(), fewTasks))
})

// todoLines draws at most most items of a to-do list around the first that is not done, and all of them when most is 0.
func todoLines(all []*agentv1.Todo, most int) element.Node {
	items := nested(all)
	from, to := 0, len(items)
	if most > 0 && to > most {
		for from < len(items) && (items[from].GetStatus() == "completed" || items[from].GetStatus() == "cancelled") {
			from++
		}
		from = max(min(from-1, len(items)-most), 0)
		to = from + most
	}
	var nodes []element.Node
	if from > 0 {
		nodes = append(nodes, ui.Quiet(plural(from, "item")+" above", ui.Line))
	}
	for i, item := range items[from:to] {
		nodes = append(nodes, todoLine(item).Key(strconv.Itoa(from+i)))
	}
	if to < len(items) {
		nodes = append(nodes, ui.Quiet(plural(len(items)-to, "item")+" below", ui.Line))
	}
	return component.Col(component.Props{MinWidth: style.Zero}, nodes...)
}

var todoLine = component.New(func(c *state.Ctx, item todo) element.Node {
	t := state.Use(c, app.Theme)
	mark, ink := "○", style.Ink{FG: t.FG}
	switch item.GetStatus() {
	case "completed":
		mark, ink = "✓", style.Ink{FG: t.FGSecondary}
	case "in_progress":
		mark, ink = "●", style.Ink{FG: t.Primary, Attrs: style.Bold}
	case "cancelled":
		mark, ink = "–", style.Ink{FG: t.FGSecondary, Attrs: style.Strikethrough}
	}
	return component.Row(component.Props{Gap: 1, MinWidth: style.Zero, Padding: style.Edges{Left: style.Cells(2 * item.depth)}},
		component.Text(mark, style.Style{FG: ink.FG, FlexShrink: style.Off}), component.Text(item.GetContent(), ui.Prose, style.Style{Ink: ink}))
})

// mixtureView says how far a mixture of agents is.
var mixtureView = component.New(func(c *state.Ctx, r row) element.Node {
	m := r.mixture
	line := cmp.Or(m.GetPreset(), "Mixture") + " · "
	switch m.GetKind() {
	case "acting":
		line += m.GetLabel() + " answers with the advice of " + plural(int(m.GetCount()), "model")
	case "reference":
		line += strconv.Itoa(int(m.GetDone())) + " of " + strconv.Itoa(int(m.GetCount())) + " advised"
	case "progress":
		line += strconv.Itoa(int(m.GetDone())) + " of " + strconv.Itoa(int(m.GetCount())) + " advised"
	default:
		line += "asks " + plural(int(m.GetCount()), "model") + " for advice"
	}
	var said element.Node
	if m.GetKind() == "reference" && m.GetText() != "" {
		text := oneLine(m.GetText())
		said = ui.Quiet(m.GetLabel()+": "+text, ui.Line)
		if m.GetFailed() {
			said = ui.Status(ui.Failed, m.GetLabel()+": "+text)
		}
	}
	return component.Col(component.Props{MinWidth: style.Zero}, component.Text(line, ui.Line), said)
})

// goingView says what goes on right now and since when.
var goingView = component.New(func(c *state.Ctx, r row) element.Node {
	words := cmp.Or(r.text, "Working")
	if r.marked {
		words = "Waits for you"
	}
	var made element.Node
	if r.count > 0 {
		made = ui.Quiet(brief(int64(r.count))+" tokens written", ui.Line)
	}
	return component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, component.Text(words, ui.Line), elapsed(r.since), made)
})

// elapsed counts the time since a moment.
var elapsed = component.New(func(c *state.Ctx, since time.Time) element.Node {
	_, tick := state.UseState(c, 0)
	n := state.UseRef(c, 0)
	state.UseInterval(c, time.Second, func() { n.Current++; tick(n.Current) })
	if since.IsZero() {
		return nil
	}
	took := time.Since(since)
	if took < time.Second {
		return nil
	}
	return ui.Quiet(span(took.Truncate(time.Second)), ui.Line, style.Style{FlexShrink: style.Off})
})
