// Package compose is the message field with all that belongs to writing: completion, attachments, pastes, the messages sent earlier, the
// queue and the lines run with "!".
//
// [Composer] is one component with its state in hooks, one file for each: the draft with its folded pastes (draft.go), the messages sent
// earlier (recall.go), completion (complete.go), attachments (attach.go), shell lines (run.go) and the preview of a link (preview.go).
package compose

import (
	"context"
	"slices"
	"strings"

	"github.com/lotekrelay/icebath-server/v2/pkg/clipimage"
	"github.com/lotekrelay/icebath-server/v2/pkg/filedrop"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// everyChip stands for all attachments when they are taken off.
const everyChip = "all"

// Composer is the message field, with what is attached and what waits above it. It is always mounted, and first-run setup gives it the
// keyboard (thread.Page).
func Composer() element.Node { return composerView() }

var composerView = component.View(func(c *state.Ctx) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	l := state.Use(c, link.Current)
	w := useWriting(c, chat)
	past := useRecall(c, w)
	attach := useAttach(c, w)
	keep, saving := useKeep(c, w), state.UseRef(c, false) // Set from the key that starts a save until the window has drawn that it runs.
	state.UseLayoutEffect(c, func() state.Cleanup { saving.Current = false; return nil }, state.OnCommit)
	clone, holder := useClone(c, w), thread.UseHolder(c)
	run := useLine(c)
	detach := link.Do(c, link.Act[string]{Name: "Take the attachment off", Inline: true, Call: func(ctx context.Context, conn link.Conn, ids string) (link.Outcome, error) {
		agent := agentv1connect.NewAgentServiceClient(conn)
		if ids == everyChip {
			_, err := agent.Detach(ctx, &agentv1.DetachRequest{SessionId: chat.ID, Profile: chat.Profile, All: true})
			return link.Outcome{}, err
		}
		for _, id := range strings.Fields(ids) {
			if _, err := agent.Detach(ctx, &agentv1.DetachRequest{SessionId: chat.ID, Profile: chat.Profile, Id: id}); err != nil {
				return link.Outcome{}, err
			}
		}
		return link.Outcome{}, nil
	}})

	draft := chat.Draft.Get()
	at, setAt := state.UseState(c, component.TextCaret{})
	caret := min(at.Offset, len(draft.Text))
	commands := useSlash(c, chat)
	quiet := past.on()
	m := useMenu(c, chat, commands, draft.Text, caret, quiet || at.Offset != at.Anchor)
	ghost := useGhost(c, chat, draft.Text, caret, quiet)

	var staged []*agentv1.Staged
	if now, has := chat.Now(); has {
		staged = now.Attached().GetStaged()
	}
	chips := chipsOf(words.Size, staged)
	held, hold := state.UseState(c, heldSend{})
	wish, begin := state.UseState(c, wished{})
	runLine := state.UseEffectEvent(c, func() {
		if wish.text == "" {
			return
		}
		begin(wished{})
		run.Run(wish.shellLine)
		if d := w.get(); d.Full() == wish.draft {
			past.add(d)
			w.set(thread.Draft{})
		}
	})
	state.UseEffect(c, func() state.Cleanup { runLine(); return nil }, state.On(wish))

	// send gives the draft to the server the way it asks for. A shell line and a command that lacks its argument stay in the field.
	send := func(way thread.Way) {
		d := w.get()
		text := strings.TrimSpace(d.Full())
		busy := attach.busy || attach.fresh.Current
		if text == "" && (len(staged) == 0 && !busy || !plain(d)) {
			return
		}
		if keeps := keep.Pending() || saving.Current; busy || keeps {
			hold(heldSend{on: true, way: way, attaches: busy, keeps: keeps})
			return
		}
		d.Folds = slices.DeleteFunc(slices.Clone(d.Folds), func(f thread.Fold) bool { return !strings.Contains(d.Text, f.Label) })
		s := thread.Sending{Text: d.Full(), Way: way}
		if len(d.Folds) > 0 {
			s.Shown = d.Text
		}
		switch {
		case !plain(d):
			s.Way, s.Edits, s.Queued = thread.Rewrite, d.Edits, d.Queued
			if d.Queued != "" {
				s.Way = thread.Requeue
			}
		case way == thread.Side, way == thread.Background:
		case strings.HasPrefix(text, "!"):
			line := strings.TrimSpace(text[1:])
			if line == "" || run.Pending() {
				return
			}
			chat.Begin(func(id string) { begin(wished{shellLine{id, chat.Profile, line}, d.Full()}) })
			return
		case strings.HasPrefix(text, "/"):
			if bare(commands, text) {
				if !strings.HasSuffix(d.Text, " ") {
					chat.Field.Current.Replace(len(d.Text), len(d.Text), " ")
				}
				return
			}
			s.Way = thread.Plain
		default:
			s.Text = carry(s.Text, staged)
			if s.Shown != "" {
				s.Shown = carry(s.Shown, staged)
			}
			switch {
			case way != otherWay:
			case len(staged) > 0: // Only a plain message carries attachments, and it waits its turn.
				s.Way = thread.Plain
			case chat.Handling() == "interrupt":
				s.Text, s.Shown, s.Way = "/queue add "+s.Text, "", thread.Plain
			default:
				s.Way = thread.Redirect
			}
		}
		if text != "" {
			past.add(d)
		}
		attach.Clear()
		detach.Clear()
		keep.Clear()
		run.Clear()
		w.set(thread.Draft{})
		chat.Send(s)
	}
	sendLate := state.UseEffectEvent(c, func() {
		if !held.on || attach.busy || keep.Pending() {
			return
		}
		hold(heldSend{})
		if (!held.attaches || worked(attach.Doing)) && (!held.keeps || worked(keep)) {
			send(held.way)
		}
	})
	state.UseEffect(c, func() state.Cleanup { sendLate(); return nil }, state.On(held, attach.busy, keep.Pending()))

	paste := func(text string) {
		switch trimmed := strings.TrimSpace(text); {
		case clipimage.DataURL(trimmed):
			attach.add(attaching{from: picture, text: trimmed})
		case !clipimage.Usable(text):
			attach.add(attaching{from: clipboard})
		default:
			before := w.get().Text
			w.put(text)
			if filedrop.Looks(trimmed) && !long(text) && !strings.HasPrefix(before, "!") {
				attach.add(attaching{from: dropped, text: trimmed})
			}
		}
	}

	accept := func(i int) (whole bool) {
		whole = m.take(chat.Field.Current, w.get().Text, i)
		chat.Field.Current.Focus()
		return whole
	}
	// answered acts on Enter or Tab with the list of the text as it is: the chosen offer goes in, and a line that is complete with it runs.
	answered := func(key string) {
		switch {
		case !m.open():
			if key == "enter" {
				send(thread.Plain)
			}
		case key == "tab":
			accept(max(m.at, 0))
		case m.at < 0:
			send(thread.Plain)
		case accept(m.at) && complete(commands, w.get().Text):
			send(thread.Plain)
		}
	}
	// A key that comes before the server answered waits for the answer, so it never acts on a list for other text.
	late, wait := state.UseState(c, early{})
	catchUp := state.UseEffectEvent(c, func() {
		if late.key == "" || m.asking && late.text == draft.Text {
			return
		}
		if wait(early{}); late.text == draft.Text {
			answered(late.key)
		}
	})
	state.UseEffect(c, func() state.Cleanup { catchUp(); return nil }, state.On(late, m.asking, draft.Text))
	label, folded := under(draft, caret)
	atHand, big, keepsOne := keepable(chat.State(), draft, caret)
	keepIt := func() {
		if !keep.Pending() {
			saving.Current = true
			keep.Run(filing{talk: talk(chat), Fold: atHand.Fold})
		}
	}
	low := chat.Low
	keys := func(ev *event.KeyEvent) {
		if ev.Release {
			return
		}
		d, field := w.get(), chat.Field.Current
		now := field.Caret()
		took := func() bool {
			listed := m.open()
			switch {
			case ev.Matches("up") && listed:
				m.choose(m.step(-1))
			case ev.Matches("down") && listed:
				m.choose(m.step(1))
			case ev.Matches("tab") && listed:
				if m.asking {
					wait(early{"tab", d.Text})
				} else {
					answered("tab")
				}
			case ev.Matches("enter") && (listed || m.asking) && (m.fresh && m.at >= 0 || !named(commands, d.Text)):
				switch {
				case ev.Repeat:
				case m.asking:
					wait(early{"enter", d.Text})
				default:
					answered("enter")
				}
			case ev.Matches("tab") && folded:
				w.replace(label.from, label.to, label.Text)
			case ev.Matches(keepKey) && keepsOne:
				keepIt()
			case (ev.Matches("right") || ev.Matches("end")) && ghost != "" && now.Offset == len(d.Text) && now.Anchor == now.Offset:
				field.Insert(ghost)
			case ev.Matches(cloneKey) && !chat.Mine():
				if !ev.Repeat {
					clone()
				}
			case ev.Matches("alt+enter") && chat.Busy():
				send(otherWay)
			case ev.Matches("ctrl+v"):
				attach.add(attaching{from: pasting})
			case ev.Matches("up") && first(field, now) && (d.Text == "" || past.on()):
				if d.Text == "" && (chat.ID == "" || !past.some()) {
					chat.Enter()
					break
				}
				return past.move(1)
			case ev.Matches("down") && past.on() && now.Line == strings.Count(d.Text, "\n"):
				return last(field, now) && past.move(-1)
			case ev.Matches("ctrl+up"):
				past.move(1)
			case ev.Matches("ctrl+down"):
				past.move(-1)
			case ev.Matches("backspace") && d.Text == "" && len(chips) > 0 && !ev.Repeat:
				detach.Run(strings.Join(chips[len(chips)-1].ids, " "))
			case ev.Matches("pgup"), ev.Matches("pageup"):
				chat.Scroll(-1)
			case ev.Matches("pgdown"), ev.Matches("pagedown"):
				chat.Scroll(1)
			case ev.Matches("ctrl+home"):
				chat.Scroll(-farthest)
			case ev.Matches("ctrl+end"):
				chat.End()
			case ev.Matches("esc") && held.on:
				hold(heldSend{})
				attach.Clear()
			case ev.Matches("esc") && run.Pending():
				run.Cancel()
			case ev.Matches("esc") && !plain(d):
				w.set(thread.Draft{})
			case ev.Matches("esc") && over(run):
				run.Clear()
			case ev.Matches("esc") && (said(attach.Doing) || said(detach) || said(keep)):
				attach.Clear()
				keep.Clear()
				detach.Clear()
			default:
				return false
			}
			return true
		}
		if took() {
			ev.PreventDefault()
			ev.StopPropagation()
		}
	}

	side := func(name string, way thread.Way) func() {
		return func() {
			if w.get().Empty() {
				chat.Write(thread.Draft{Text: "/" + name + " "})
				return
			}
			send(way)
		}
	}
	global := func(label, key string, run func()) ui.Command {
		k := ui.Can(label, key, run)
		k.Global = true
		return k
	}
	all := []ui.Command{
		global("Queue", "alt+q", func() {
			if waits(chat) {
				w.takeBack()
				return
			}
			if chat.Panel == thread.Queue {
				chat.Hide()
				return
			}
			chat.Show(thread.Queue, "")
		}),
		global("Attach the image on the clipboard", "alt+i", func() { attach.add(attaching{from: clipboard}) }),
		global("Ask it beside the conversation", "alt+x", side("btw", thread.Side)),
		global("Have it done in the background", "alt+z", side("background", thread.Background)),
		ui.Can("Shell lines", "", func() { chat.Show(thread.Lines, "") }),
	}
	if !chat.Mine() {
		all = append(all, ui.Can("Clone the conversation and go on here", "", clone))
	}
	if len(chips) > 1 {
		all = append(all, ui.Can("Take every attachment off", "", func() { detach.Run(everyChip) }))
	}
	ui.UseCommands(c, all...)

	rows, output := 8, 8
	if low {
		rows, output = 4, 3
	}
	most := 3
	if low {
		most = 1
	}
	queue, why := waiting(chat)
	if chat.Panel == thread.Queue { // The panel shows them all.
		queue = nil
	}
	var shown element.Node
	if o := run.State(); o.id == chat.ID && o.id != "" && (run.Pending() || over(run)) {
		shown = lineView(lineProps{run: run, rows: output, shut: run.Clear})
	}
	var attached element.Node
	if len(chips) > 0 || attach.busy {
		attached = chipsView(chipsProps{chat, chips, attach, detach})
	}
	var kept element.Node
	if keepsOne {
		kept = keepView(keep, func() { keepIt(); chat.Field.Current.Focus() })
	}
	box := state.UseRef[*element.Host](c, nil)
	// A field draws its label in a row above it. The placeholder says the same, so the box cuts that row off and the name stays.
	field := component.TextArea(component.TextAreaProps{SubmitOnEnter: true, Rows: 1, MaxRows: rows, ExternalEditor: true,
		OnEditorError: func(err error) {
			l.Tell(link.Notice{ID: "editor", Tone: link.Broke, Title: "The editor did not open", Body: err.Error()})
		},
		TextField: component.TextField{Ref: chat.Field, Placeholder: placeholder(chat), OnSubmit: func(string) { send(thread.Plain) }, OnCaretMove: setAt,
			Field: component.Field[string]{Value: state.Bind(draft.Text, w.typed), Props: component.Props{Label: "Message", Margin: style.Edges{Top: -1}, Listeners: event.Listeners{Handlers: event.Handlers{
				OnKeyDown: keys,
				OnPaste: func(ev *event.ClipboardEvent) {
					ev.PreventDefault()
					ev.StopPropagation()
					paste(ev.Text)
				}}}}}}})
	return component.Col(component.Props{FlexShrink: style.Off, OnDrop: func(ev *event.DragEvent) {
		if len(ev.Files) == 0 {
			return
		}
		ev.PreventDefault()
		var paths []string
		for _, f := range ev.Files {
			paths = append(paths, quoted(f.Path))
		}
		chat.Field.Current.Focus()
		paste(strings.Join(paths, " "))
	}},
		strip(stripProps{queue, why, most}), waitsForModel(chat), shown, trouble(chat, holder, draft, low),
		preview(previewProps{w, linkIn(draft.Text), low}), attached, ui.Outcome(attach.Doing), ui.Outcome(detach), kept, ui.Outcome(keep),
		ui.Popover(component.PopoverProps{NonModal: true, Side: style.Top, Open: state.Bind(m.open(), func(open bool) {
			if !open {
				m.close()
			}
		}), Props: component.Props{Label: "Completions", MaxWidth: 88}, Content: menuView(menuProps{m, low, func(i int) { accept(i) }})},
			component.Box(component.Props{Ref: box, FlexShrink: style.Off, Overflow: style.OverflowHidden}, field, ghostView(ghostProps{box, at.Screen, ghost}))),
		hint(hintProps{chat: chat, draft: draft, menu: m, command: m.command, held: held, folded: folded, size: sizeOf(words.Size, atHand, big), chips: len(chips) > 0, blind: blind(chat, staged), past: past.some(), line: run.Pending()}))
})

// otherWay asks for the other way to send while a reply runs than Enter does.
const otherWay thread.Way = "other"

// early is a key that waits for the list of completions, with the text it was pressed on.
type early struct{ key, text string }

// farthest is more pages than a transcript has.
const farthest = 1 << 20

// heldSend is a message that waits for its attachments, or for a paste of it that is kept in a file, to reach the server.
type heldSend struct {
	on              bool
	way             thread.Way
	attaches, keeps bool // What it waits for.
}

// wished is a shell line whose session is there, with the draft it comes from.
type wished struct {
	shellLine
	draft string
}

func over[P, S any](d link.Doing[P, S]) bool { _, is := d.Outcome(); return is }

func worked[P, S any](d link.Doing[P, S]) bool { out, over := d.Outcome(); return over && out.OK() }

func said[P, S any](d link.Doing[P, S]) bool { out, _ := d.Outcome(); return out.Text() != "" }

// first reports whether the caret is on the first row of the field as it is drawn, and last whether it is on the last one.
func first(field component.TextHandle, at component.TextCaret) bool {
	return at.Line == 0 && at.Column <= field.Layout().Content.W && (at.Screen.Empty() || at.Screen.Y <= field.Layout().Content.Y)
}

func last(field component.TextHandle, at component.TextCaret) bool {
	return at.Screen.Empty() || at.Screen.Y >= field.Layout().Content.Bottom()-1
}

type ghostProps struct {
	box  *state.RefObject[*element.Host]
	at   style.Rect
	text string
}

// ghostView writes the rest of the line behind the caret, in the quiet voice.
var ghostView = component.New(func(c *state.Ctx, p ghostProps) element.Node {
	in := state.Use(c, element.WatchLayout(p.box)).Content
	if p.text == "" || p.at.Empty() || in.Empty() {
		return nil
	}
	return component.Row(component.Props{Style: style.Style{Position: style.PositionAbsolute, Left: style.Cells(p.at.X - in.X), Top: style.Cells(p.at.Y - in.Y), Right: 1, PointerEvents: style.PointerNone}},
		ui.Quiet(p.text, ui.Line))
})

func placeholder(chat thread.Chat) string {
	if chat.Busy() {
		return "Write to the agent while it works"
	}
	return "Message, / for commands, @ for files and more, ! for a shell line"
}

// trouble says what stands in the way of the message: why it came back, who else holds the conversation, and that no model can answer.
func trouble(chat thread.Chat, holder string, draft thread.Draft, low bool) element.Node {
	lines := 4
	if low {
		lines = 2
	}
	say := func(at ui.State, words string) element.Node {
		return component.Row(component.Props{Role: "alert", Label: words, Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Mark(at),
			component.Text(words, style.Style{TextWrap: style.WrapWord, MaxHeight: style.Cells(lines), Overflow: style.OverflowHidden, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}))
	}
	switch knobs, known := chat.Knobs.Value(); {
	case !chat.Mine(): // Nothing goes out here whatever came back before, so the way on is what counts.
		way := " Alt+Enter clones it to go on here."
		if draft.Text != "" {
			way = " Alt+Enter clones it to go on here, with what you wrote."
		}
		return say(ui.Attention, chat.Held(holder)+way)
	case draft.Why != "":
		return say(ui.Failed, draft.Why)
	case known && !knobs.GetReady() && knobs.GetUnready() != "" && !opening(chat):
		return say(ui.Attention, knobs.GetUnready())
	}
	return nil
}

// opening reports whether the opening view of a new conversation is on screen, which says itself that no model can answer.
func opening(chat thread.Chat) bool {
	return chat.ID == "" && len(chat.Out) == 0 && (chat.Panel == thread.NoPanel || chat.Wide)
}

type hintProps struct {
	chat                             thread.Chat
	draft                            thread.Draft
	menu                             menu
	command                          *slashv1.Command
	held                             heldSend
	size                             string // How large the paste is that [keepKey] is about, empty for one that is not large.
	folded, chips, blind, past, line bool
}

// hint is the quiet line under the field: what the draft is, and the keys that matter now. What Enter does stands in the status row below.
func hint(p hintProps) element.Node {
	text := hintWords(p)
	return component.Row(component.Props{Height: 1, FlexShrink: style.Off, MinWidth: style.Zero, Padding: style.XY(2, 0)}, ui.Quiet(text, ui.Line))
}

func hintWords(p hintProps) string {
	chat, d := p.chat, p.draft
	knobs, known := chat.Knobs.Value()
	switch {
	case p.held.on && !p.held.attaches:
		return "It goes out once the paste is in its file. Esc keeps it here."
	case p.held.on:
		return "It goes out once the attachment is there. Esc keeps it here."
	case p.menu.trouble != "":
		return "No completion. " + p.menu.trouble
	case p.menu.open() && p.menu.refs:
		return p.menu.help()
	case d.Queued != "":
		return "A waiting message. Esc leaves it as it was."
	case d.Edits != 0:
		return "Sent again, it takes back " + after(chat, d.Edits) + "."
	case p.command == nil && p.menu.open():
		return p.menu.help()
	case p.command != nil:
		usage := strings.TrimSpace("/" + p.command.GetName() + " " + p.command.GetUsage())
		if chat.Busy() {
			switch p.command.GetBusy() {
			case "idle":
				return usage + "   Runs only once the reply is done."
			case "stop":
				return usage + "   Stops the reply first."
			}
		}
		if p.menu.open() {
			return usage + "   " + p.menu.help()
		}
		return usage + "   " + p.command.GetHelp()
	case strings.HasPrefix(d.Text, "!") && p.line:
		return "Another line still runs. Esc stops it."
	case strings.HasPrefix(d.Text, "!"):
		return "A shell line, out of the agent's sight."
	case p.size != "":
		return "The paste is " + p.size + ", much for the agent. Ctrl+S keeps it in a file."
	case p.folded:
		return "Tab unfolds the paste, Backspace takes it out."
	case known && !knobs.GetReady() && (chat.ID != "" || !chat.First.Due) && (d.Text != "" || p.chips): // Setup keeps the message otherwise.
		return "What you wrote stays while you connect a model."
	case !chat.Mine(): // What stands above the field says why nothing goes out here.
		return ""
	case p.blind:
		return "The model here takes no images. Alt+M picks another one."
	case chat.Busy() && p.chips:
		return "It goes after this reply, since it carries an attachment."
	case chat.Busy() && chat.Handling() == "interrupt":
		return "Alt+Enter queues it."
	case chat.Busy():
		return "Alt+Enter corrects the reply now."
	case d.Text != "":
		return "Shift+Enter breaks the line, Ctrl+G opens your editor."
	case p.chips:
		return "Backspace takes the last attachment off."
	case chat.ID == "" && p.past:
		return "Up goes to your conversations, Ctrl+Up recalls a message."
	case chat.ID == "":
		return "Up goes to your conversations."
	case p.past:
		return "Up recalls a message."
	}
	return "Up goes into the conversation."
}

func sizeOf(size func(float64) string, l labelled, big bool) string {
	if !big {
		return ""
	}
	return size(float64(len(l.Text)))
}

// blind reports whether an image is attached for a model that takes none.
func blind(chat thread.Chat, staged []*agentv1.Staged) bool {
	s := chat.State()
	return s.GetModel() != "" && !s.GetImages() && slices.ContainsFunc(staged, func(a *agentv1.Staged) bool { return a.GetKind() == "image" })
}

// after says how much goes with an earlier message when it is sent again.
func after(chat thread.Chat, message int64) string {
	now, has := chat.Now()
	if !has {
		return "everything after it"
	}
	n, found := 0, false
	for _, e := range now.Entries() {
		if e.Message.GetId() == message {
			found = true
		} else if found && e.Message.GetRole() == sessionsv1.Role_ROLE_USER {
			n++
		}
	}
	switch n {
	case 0:
		return "its reply"
	case 1:
		return "its reply and the message after it"
	}
	return "its reply and the " + count(n, "message") + " after it"
}
