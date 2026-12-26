package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/views"
	"github.com/lotekrelay/icebath/v2/pkg/clipimage"
	"github.com/lotekrelay/icebath/v2/pkg/filedrop"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath/v2/pkg/pasted"
)

// composerProps are the inputs for the message field.
type composerProps struct {
	app    *core.App
	router *router
	shown  core.Shown
	// draft is text to put into the field, and draftSeq changes with each one
	draft    string
	draftSeq uint64
	// add is text to put into the field where the caret is, and addSeq changes with each one
	add    string
	addSeq uint64
	// covered says a view or a dialog lies over the conversation
	covered bool
	// canBrowse reports whether a transcript is mounted to receive focus on Tab
	canBrowse bool
	// page focuses and scrolls the transcript by one page (-1 up, +1 down)
	page func(dir int) bool
	// edit holds the earlier message being edited (nil when composing a new message), and endEdit exits edit mode
	edit    *sessionsv1.Message
	endEdit func()
	// leave asks to close the window
	leave func()
}

// draftState pairs the composer text, any folded long pastes, and a change generation counter.
type draftState struct {
	text  string
	folds []pasted.Folded
	gen   uint64
}

// historyCap matches core's persisted recall history limit.
const historyCap = 500

// offer is one completion of what the user types.
type offer struct {
	// text replaces the typed text from the offset the completion starts at
	text string
	// shown is what the user reads, about says what it is, and group heads the offers that belong together
	shown, about, group string
}

// offers are the completions for what the user types right now.
type offers struct {
	// list are the completions, the best first
	list []offer
	// from is the byte offset in the field's text the completions replace from, and to the offset they replace up to
	from, to int
	// slash says the completions are slash commands, which a bare Enter sends
	slash bool
}

// offersShown is how many completions show at once.
const offersShown = 8

// A paste at least this long is folded into a label, so the message stays readable while the user writes it.
const (
	foldLines = 8
	foldChars = 1200
)

// composer draws the message field: where the user types, with completions of slash commands and references over it, the messages
// that wait in the queue, and the files staged for the next message.
var composer = m.Component(func(c *m.Ctx, p composerProps) m.Node {
	app := p.app
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	commands := m.UseStore(c, app.Commands)
	voice := m.UseStore(c, app.Voice)
	draft, setDraft := m.UseUpdater(c, draftState{})
	draftGen := m.UseRef(c, &atomic.Uint64{})
	text := draft.text
	setText := func(next string) {
		setDraft(func(cur draftState) draftState {
			if cur.text == next {
				return cur
			}
			cur.text = next
			cur.gen++
			draftGen.Current.Store(cur.gen)
			return cur
		})
	}
	clearDraft := func() {
		setDraft(func(cur draftState) draftState {
			cur.text = ""
			cur.folds = nil
			cur.gen++
			draftGen.Current.Store(cur.gen)
			return cur
		})
	}
	mountCtx := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		mountCtx.Current = ctx
		return cancel
	}, m.OnMount)
	activeCtx := func() context.Context {
		if mountCtx.Current != nil {
			return mountCtx.Current
		}
		return app.Context()
	}
	caret, setCaret := m.UseState(c, m.TextCaret{})
	area := m.UseRef[*m.TextAreaHandle](c, nil)
	measured, rect := m.UseMeasure(c)

	// Text another part of the window sends replaces the field's contents.
	m.UseEffect(c, func() m.Cleanup {
		if p.draftSeq > 0 {
			setText(p.draft)
			handle.SetFocus(focusComposer)
		}
		return nil
	}, p.draftSeq)
	// Text another part of the window adds goes in where the caret is.
	m.UseEffect(c, func() m.Cleanup {
		if p.addSeq > 0 && p.add != "" {
			if area.Current != nil {
				area.Current.Insert(p.add)
			} else {
				setText(text + p.add)
			}
			handle.SetFocus(focusComposer)
		}
		return nil
	}, p.addSeq)
	// A message the user writes again fills the field with its original text.
	editing := p.edit.GetId()
	m.UseEffect(c, func() m.Cleanup {
		if p.edit != nil {
			setText(userText(p.edit))
			handle.SetFocus(focusComposer)
		}
		return nil
	}, editing)
	// A rewind gives the message it dropped back to the user.
	m.UseEffect(c, func() m.Cleanup {
		if p.shown.TakenSeq > 0 && p.shown.Taken != "" && strings.TrimSpace(text) == "" {
			setText(p.shown.Taken)
		}
		return nil
	}, p.shown.TakenSeq)

	// Earlier messages come back with the arrow keys.
	history := m.UseRef(c, []string(nil))
	recalled, setRecalled := m.UseState(c, -1)
	stash := m.UseRef(c, "")
	m.UseEffect(c, func() m.Cleanup {
		history.Current = app.History()
		return nil
	}, m.OnMount)

	// Completions follow what the user types, a moment behind.
	found, setFound := m.UseState(c, offers{})
	picked, setPicked := m.UseState(c, 0)
	closed, setClosed := m.UseState(c, "")
	before := text[:min(caret.ByteOffset, len(text))]
	typed := m.UseDebounce(c, before, 60*time.Millisecond)
	m.UseEffect(c, func() m.Cleanup {
		slash := strings.HasPrefix(typed, "/") && !strings.Contains(typed, "\n")
		word, at := reference(typed)
		if !slash && word == "" {
			setFound(offers{})
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			var next offers
			if slash {
				answer, err := app.Complete(ctx, typed)
				if err != nil {
					return
				}
				next = offers{from: int(answer.GetFrom()), to: len(typed), slash: true}
				for _, o := range answer.GetOffers() {
					next.list = append(next.list, offer{text: o.GetText(), shown: o.GetShown(), about: o.GetAbout(), group: o.GetGroup()})
				}
				// The views only the client has complete beside the server's commands, while the user still types the name.
				if word, named := strings.CutPrefix(typed, "/"); named && !strings.ContainsAny(word, " \t") && next.from <= 1 {
					for _, view := range views.All() {
						if served(commands, view.Target) || !strings.HasPrefix(view.Target, strings.ToLower(word)) {
							continue
						}
						next.list = append(next.list, offer{text: ("/" + view.Target + " ")[next.from:], shown: "/" + view.Target,
							about: w.Copy("", view.About)})
					}
				}
			} else {
				answer, err := app.Refer(ctx, word)
				if err != nil {
					return
				}
				next = offers{from: at, to: len(typed)}
				for _, o := range answer.GetOffers() {
					next.list = append(next.list, offer{text: o.GetText(), shown: o.GetDisplay(), about: o.GetMeta()})
				}
			}
			if ctx.Err() == nil {
				setFound(next)
				setPicked(0)
			}
		}()
		return cancel
	}, typed)
	offered := found.list
	if closed == before || p.covered || before != typed && !strings.HasPrefix(before, typed) {
		offered = nil
	}
	choice := min(picked, max(0, len(offered)-1))

	accept := func(o offer) (string, bool) {
		if o.text == "" {
			return text, false
		}
		from := max(0, min(found.from, len(text)))
		to := max(from, min(max(found.to, caret.ByteOffset), len(text)))
		next := text[:from] + o.text + text[to:]
		setText(next)
		if area.Current != nil {
			area.Current.SetCaret(from + len(o.text))
		}
		return next, true
	}

	var queued []*agentv1.Pending
	var staged []*agentv1.Staged
	mine := true
	if p.shown.T != nil {
		queued = p.shown.T.Queue().GetMessages()
		staged = p.shown.T.Attached().GetStaged()
		if state := p.shown.T.State(); state != nil && p.shown.T.Settled() {
			mine = state.GetMine() || state.GetHolder() == ""
		}
	}

	rememberHistory := func(value string) {
		app.Recall(value)
		lines := slices.DeleteFunc(history.Current, func(line string) bool { return line == value })
		lines = append(lines, value)
		if len(lines) > historyCap {
			lines = lines[len(lines)-historyCap:]
		}
		history.Current = lines
	}
	send := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" && len(staged) > 0 && p.edit == nil {
			value = app.AttachedText(staged)
		}
		if value == "" {
			return
		}
		held := slices.Clone(draft.folds)
		sentSession := p.shown.ID
		ctx := activeCtx()
		reset := func() {
			setRecalled(-1)
			clearDraft()
			setFound(offers{})
		}
		// Client-only views open locally because the server does not expose a slash command for them.
		if target, argument, own := ownView(commands, value); own && p.edit == nil {
			rememberHistory(value)
			reset()
			p.router.open(target, argument)
			return
		}
		if line, shell := strings.CutPrefix(value, "!"); shell && p.edit == nil {
			if strings.TrimSpace(line) == "" {
				return
			}
			rememberHistory(value)
			reset()
			app.Shell(line)
			return
		}
		out := core.Outgoing{Text: value}
		if strings.HasPrefix(value, "/") {
			out.Known = ownViews(commands)
		}
		var kept []pasted.Folded
		for _, fold := range held {
			if strings.Contains(value, fold.Label) {
				kept = append(kept, fold)
			}
		}
		if len(kept) > 0 {
			out.Text, out.Shown = pasted.Expand(value, kept), value
		}
		rememberHistory(value)
		reset()
		back := func(err error) {
			app.Fail(w.T("Send"), err)
			if ctx.Err() != nil {
				return
			}
			if sentSession != "" && app.Shown.Get().ID != sentSession {
				return
			}
			setDraft(func(cur draftState) draftState {
				if strings.TrimSpace(cur.text) != "" {
					return cur
				}
				cur.text = value
				cur.folds = held
				cur.gen++
				draftGen.Current.Store(cur.gen)
				return cur
			})
		}
		if rewrite := p.edit; rewrite != nil {
			p.endEdit()
			go func() {
				if err := app.Edit(ctx, rewrite.GetId(), out.Text); err != nil {
					back(err)
				}
			}()
			return
		}
		app.Send(out, func(err error) {
			if err != nil {
				back(err)
			}
		})
	}

	// attach stages a file or image for the next message and inserts a file reference when applicable.
	attach := func(fn func(context.Context) (*agentv1.AttachResponse, error)) {
		ctx := activeCtx()
		wantSession := p.shown.ID
		go func() {
			answer, err := fn(ctx)
			if ctx.Err() != nil {
				return
			}
			switch {
			case errors.Is(err, clipimage.ErrNone):
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Paste"), Text: w.T("No image on clipboard."), Key: "paste"})
			case err != nil:
				app.Fail(w.T("Attach"), err)
			default:
				sameSession := wantSession == "" || app.Shown.Get().ID == wantSession
				if sameSession {
					for _, item := range answer.GetStaged() {
						if item.GetKind() != "image" && answer.GetText() != "" && area.Current != nil {
							area.Current.Insert(answer.GetText() + " ")
							break
						}
					}
				}
				if note := answer.GetNote(); note != "" {
					app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Attach"), Text: note, Key: "attach"})
				}
			}
		}()
	}
	paste := func(ev *m.PasteEvent) {
		pasting := ev.Text
		trimmed := strings.TrimSpace(pasting)
		take := func() {
			ev.StopPropagation()
			ev.PreventDefault()
		}
		insert := func(what string) {
			if area.Current != nil {
				area.Current.Insert(what)
			}
		}
		switch {
		case clipimage.DataURL(trimmed):
			take()
			attach(func(ctx context.Context) (*agentv1.AttachResponse, error) { return app.AttachImage(ctx, trimmed) })
		case !clipimage.Usable(pasting):
			take()
			attach(app.PasteImage)
		case strings.TrimSpace(text) == "" && !strings.Contains(trimmed, "\n") && filedrop.Looks(trimmed):
			take()
			ctx := activeCtx()
			wantSession := p.shown.ID
			wantGen := draft.gen
			go func() {
				dropped, err := app.Drop(ctx, trimmed)
				if ctx.Err() != nil {
					return
				}
				if (wantSession != "" && app.Shown.Get().ID != wantSession) || draftGen.Current.Load() != wantGen {
					return
				}
				if err != nil || !dropped.GetMatched() {
					insert(pasting)
					return
				}
				insert(dropped.GetText())
				for _, refusal := range dropped.GetRefused() {
					app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Attach"), Text: refusal.GetReason()})
				}
			}()
		case strings.Count(pasting, "\n") >= foldLines || len(pasting) > foldChars:
			take()
			label := pasted.Label(pasting, 1)
			for n := 2; ; n++ {
				taken := false
				for _, fold := range draft.folds {
					taken = taken || (fold.Label == label && fold.Text != pasting)
				}
				if !taken {
					break
				}
				label = pasted.Label(pasting, n)
			}
			setDraft(func(cur draftState) draftState {
				cur.folds = append(slices.Clone(cur.folds), pasted.Folded{Label: label, Text: pasting})
				return cur
			})
			insert(label)
		}
	}

	recall := func(step int) bool {
		lines := history.Current
		if len(lines) == 0 {
			return false
		}
		at := recalled
		if at < 0 {
			if step > 0 {
				return false
			}
			stash.Current = text
			at = len(lines)
		}
		at += step
		switch {
		case at < 0:
			return true
		case at >= len(lines):
			setRecalled(-1)
			setText(stash.Current)
			return true
		}
		setRecalled(at)
		setText(lines[at])
		return true
	}

	// A terminal that reports key releases lets the user hold space to talk. Otherwise space toggles listening on and off.
	releases := handle.Capabilities().KittyKeyboard
	talking := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if voice.Mode != core.VoicePush || (voice.Stage != speechv1.VoiceStage_VOICE_STAGE_LISTENING && voice.Stage != speechv1.VoiceStage_VOICE_STAGE_HEARING) {
			talking.Current = false
		}
		return nil
	}, voice.Mode, voice.Stage)
	m.UseKeyUp(c, func(ev *m.KeyEvent) {
		if releases && voice.Mode == core.VoicePush && ev.Key == m.KeySpace {
			app.Release()
		}
	})
	// Keys the field itself does not handle bubble up here: ctrl+c copies a selection first, then clears, stops, or quits.
	bubbled := func(ev *m.KeyEvent) {
		if !ev.Matches("ctrl+c") {
			return
		}
		ev.StopPropagation()
		ev.PreventDefault()
		switch {
		case text != "":
			clearDraft()
			if p.edit != nil {
				p.endEdit()
			}
		case p.shown.Shelling():
			app.StopShell()
		case p.shown.Busy():
			app.Stop()
		default:
			p.leave()
		}
	}

	stopping := m.UseRef(c, time.Time{})
	keys := func(ev *m.KeyEvent) {
		took := true
		switch {
		case len(offered) > 0 && (ev.Key == m.KeyDown || ev.Matches("ctrl+n")):
			setPicked((choice + 1) % len(offered))
		case len(offered) > 0 && (ev.Key == m.KeyUp || ev.Matches("ctrl+p")):
			setPicked((choice - 1 + len(offered)) % len(offered))
		case len(offered) > 0 && ev.Key == m.KeyTab:
			accept(offered[choice])
		case len(offered) > 0 && ev.Key == m.KeyEnter && ev.Mod == 0:
			next, changed := accept(offered[choice])
			if found.slash && (!changed || complete(commands, next)) {
				send(next)
			}
		case len(offered) > 0 && ev.Key == m.KeyEscape:
			setClosed(before)
		case ev.Matches("ctrl+v"):
			attach(app.PasteImage)
		case ev.Matches("ctrl+d") && text == "":
			p.leave()
		case voice.Mode == core.VoicePush && ev.Key == m.KeySpace && ev.Mod == 0 && text == "":
			if !ev.Repeat {
				switch {
				case releases:
					app.Press()
				case talking.Current:
					talking.Current = false
					app.Release()
				default:
					talking.Current = true
					app.Press()
				}
			}
		case ev.Key == m.KeyEscape && voice.On() && text == "" && !p.shown.Busy():
			app.StopVoice()
		case ev.Key == m.KeyEscape:
			switch {
			case p.shown.Shelling():
				app.StopShell()
			case p.shown.Busy():
				app.Stop()
			case p.edit != nil:
				p.endEdit()
				clearDraft()
			case text != "":
				if time.Since(stopping.Current) < 600*time.Millisecond {
					clearDraft()
				}
				stopping.Current = time.Now()
			default:
				took = false
			}
		case ev.Key == m.KeyTab && ev.Mod == 0 && strings.TrimSpace(text) == "":
			if p.canBrowse {
				handle.SetFocus(focusTranscript)
			} else {
				took = false
			}
		case ev.Key == m.KeyUp && ev.Mod == 0 && caret.Row == 0 && (text == "" || recalled >= 0):
			took = recall(-1)
		case ev.Key == m.KeyDown && ev.Mod == 0 && recalled >= 0 && caret.Row == strings.Count(text, "\n"):
			took = recall(1)
		case (ev.Key == m.KeyPageUp || ev.Key == m.KeyPageDown) && ev.Mod == 0:
			dir := 1
			if ev.Key == m.KeyPageUp {
				dir = -1
			}
			if p.page == nil || !p.page(dir) {
				took = false
			}
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	shell := strings.HasPrefix(text, "!") && p.edit == nil
	hint := w.T("Ask anything")
	switch {
	case p.edit != nil:
		hint = w.T("Edit message")
	case !mine:
		hint = w.T("Another window is active in this session. Sending here will take control.")
	case p.shown.Busy():
		hint = w.T("Send a message to steer or queue it")
	case p.shown.ID == "":
		hint = w.T("Ask anything, type / for commands, or @ to mention a file")
	}

	rows := make([]m.Node, 0, 5)
	if len(queued) > 0 {
		rows = append(rows, queueRow(queueProps{app: app, queued: queued}))
	}
	if len(staged) > 0 {
		rows = append(rows, stagedRow(stagedProps{app: app, staged: staged}))
	}
	switch {
	case p.edit != nil:
		rows = append(rows, modeRow(th, w.T("Editing an earlier message. Submitting discards everything after it."), w.T("cancel"), "esc"))
	case shell:
		rows = append(rows, modeRow(th, w.T("Runs in your local shell. The model will not see the output."), "", ""))
	}
	role := m.RoleDefault
	if shell {
		role = m.RoleWarning
	}
	rows = append(rows, m.Box(m.Props{Ref: measured, Style: m.NewStyle().WPct(100), OnKeyDown: bubbled},
		m.TextArea(m.TextAreaProps{
			Role:          role,
			OnPaste:       paste,
			ID:            focusComposer,
			AutoFocus:     true,
			Value:         &text,
			Placeholder:   hint,
			MinRows:       1,
			MaxRows:       12,
			SoftWrap:      true,
			SubmitOnEnter: true,
			HandleRef:     area,
			OnChange: func(next string) {
				setText(next)
				setRecalled(-1)
			},
			OnSubmit:      send,
			OnKeyDown:     keys,
			OnCaretChange: setCaret,
			Style:         m.NewStyle().WPct(100).PadXY(2, 0).Rounded(m.RadiusLG),
		}),
	))
	var over m.Node
	if len(offered) > 0 && !rect.Empty() {
		over = completions(completionsProps{offers: offered, choice: choice, anchor: rect,
			pick: func(n int) {
				setPicked(n)
				next, changed := accept(offered[n])
				if found.slash && (!changed || complete(commands, next)) {
					send(next)
				}
				handle.SetFocus(focusComposer)
			}})
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(0).MarginTRBL(1, 0, 0, 0)}, m.Fragment(rows...), over)
})

// reference returns the reference the user types at the end of typed, from its "@" on, and where it starts.
func reference(typed string) (string, int) {
	at := strings.LastIndexByte(typed, '@')
	if at < 0 {
		return "", 0
	}
	if at > 0 {
		if before := rune(typed[at-1]); !unicode.IsSpace(before) && before != '(' && before != '"' {
			return "", 0
		}
	}
	word := typed[at:]
	if strings.ContainsFunc(word, unicode.IsSpace) {
		return "", 0
	}
	return word, at
}

// complete reports whether line is a slash command ready to send: one with an argument, a known server command without a required
// argument, or a client-only view command.
func complete(commands []*slashv1.Command, line string) bool {
	name, rest, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "/"), " ")
	if strings.TrimSpace(rest) != "" {
		return true
	}
	for _, command := range commands {
		if strings.EqualFold(command.GetName(), name) {
			return !command.GetArgumentRequired()
		}
		for _, alias := range command.GetAliases() {
			if strings.EqualFold(alias, name) {
				return !command.GetArgumentRequired()
			}
		}
	}
	_, _, own := ownView(commands, line)
	return own
}

// completionsProps are the inputs for the list of completions.
type completionsProps struct {
	offers []offer
	choice int
	// anchor is where the message field lies, over which the list opens
	anchor m.Rect
	pick   func(int)
}

// completions draws the completions for what the user types in a list over the message field, with the chosen one marked.
var completions = m.Component(func(c *m.Ctx, p completionsProps) m.Node {
	th := m.UseTheme(c)
	first := 0
	if p.choice >= offersShown {
		first = p.choice - offersShown + 1
	}
	last := min(len(p.offers), first+offersShown)
	width := 0
	for _, o := range p.offers[first:last] {
		width = max(width, m.StringWidth(o.shown))
	}
	width = min(width, 36)
	rows := make([]m.Node, 0, last-first)
	for n := first; n < last; n++ {
		o := p.offers[n]
		style := m.NewStyle().WPct(100).H(1).Fixed().PadXY(1, 0).GapAll(2).CursorShape(m.MouseShapePointer)
		name := kit.Line().W(width).FGColor(th.FG)
		if n == p.choice {
			style = style.BGColor(th.FGHighlightBG)
			name = name.FGColor(th.Primary).Bold()
		}
		rows = append(rows, m.Row(m.Props{Key: o.shown + o.text, Style: style, OnClick: func(*m.MouseEvent) { p.pick(n) }},
			m.Text(o.shown, name),
			m.Text(kit.OneLine(o.about), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		))
	}
	height := len(rows)
	return m.Portal(40,
		m.Surface(m.SurfaceProps{Elevation: 3, Rounded: m.RadiusMD, Shadow: true,
			Style: m.NewStyle().Absolute().LeftOffset(p.anchor.X).TopOffset(max(0, p.anchor.Y-height-2)).W(p.anchor.W).Col().PadXY(0, 0)},
			rows...))
})

// queueProps are the inputs for the row of queued messages.
type queueProps struct {
	app    *core.App
	queued []*agentv1.Pending
}

// queueRow draws the messages that wait for the running reply to end, each with a way to send it now or take it back.
var queueRow = m.Component(func(c *m.Ctx, p queueProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	rows := make([]m.Node, 0, len(p.queued))
	for _, waiting := range p.queued {
		id := waiting.GetId()
		state := w.T("queued")
		var action m.Node = m.Button(m.ButtonProps{ID: "queue-steer-" + id, Label: w.T("Send now"), Variant: m.ButtonText, OnClick: func() { p.app.Steer(id) }})
		switch waiting.GetState() {
		case agentv1.PendingState_PENDING_STATE_STEERING:
			state = w.T("steering")
			action = nil
		case agentv1.PendingState_PENDING_STATE_HELD:
			state = w.T("held")
			action = m.Button(m.ButtonProps{ID: "queue-release-" + id, Label: w.T("Release"), Variant: m.ButtonText, OnClick: p.app.Unhold})
		}
		rows = append(rows, m.Row(m.Props{Key: id, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2).PadXY(2, 0)},
			m.Text(state, kit.Line().FGColor(th.FGSecondary)),
			m.Text(kit.OneLine(waiting.GetText()), kit.Line().FGColor(th.FG).Flex(1).MinW(0)),
			action,
			m.Button(m.ButtonProps{ID: "queue-drop-" + id, Label: w.T("Remove"), Variant: m.ButtonText, OnClick: func() { p.app.Unqueue(id) }}),
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).MarginTRBL(0, 0, 1, 0)}, rows...)
})

// stagedProps are the inputs for the row of staged files.
type stagedProps struct {
	app    *core.App
	staged []*agentv1.Staged
}

// stagedRow draws the files staged for the next message, each with a way to drop it.
var stagedRow = m.Component(func(c *m.Ctx, p stagedProps) m.Node {
	chips := make([]m.Node, 0, len(p.staged))
	for _, file := range p.staged {
		id := file.GetId()
		chips = append(chips, m.Button(m.ButtonProps{ID: "staged-" + id, Label: kit.OneLine(file.GetName()) + "  ×", Variant: m.ButtonFlat,
			Compact: true, Rounded: m.RadiusPill, OnClick: func() { p.app.Detach(id) }}))
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems().PadXY(1, 0).MarginTRBL(0, 0, 1, 0)}, chips...)
})

// modeRow draws the row over the message field that says what sending does right now, when it is not a new message to the model.
func modeRow(th m.Theme, says, does, key string) m.Node {
	cells := []m.Node{m.Text(says, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0))}
	if key != "" {
		cells = append(cells, kit.Hints(th, kit.Hint{Key: key, Does: does}))
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().PadXY(2, 0).GapAll(2)}, cells...)
}

// served reports whether the server offers a slash command called name, by its name or one of its other names.
func served(commands []*slashv1.Command, name string) bool {
	for _, command := range commands {
		if strings.EqualFold(command.GetName(), name) {
			return true
		}
		for _, alias := range command.GetAliases() {
			if strings.EqualFold(alias, name) {
				return true
			}
		}
	}
	return false
}

// ownView reads line as the slash command for a view that only the client has and the server does not offer. It returns the view's
// name and what follows it.
func ownView(commands []*slashv1.Command, line string) (target, argument string, own bool) {
	word, named := strings.CutPrefix(strings.TrimSpace(line), "/")
	if !named || strings.Contains(word, "\n") {
		return "", "", false
	}
	name, rest, _ := strings.Cut(word, " ")
	if name == "" || served(commands, name) {
		return "", "", false
	}
	view, found := views.Find(name)
	if !found {
		return "", "", false
	}
	return view.Target, strings.TrimSpace(rest), true
}

// ownViews returns the names of the views only the client has, which the server offers a user who mistyped a command.
func ownViews(commands []*slashv1.Command) []string {
	var names []string
	for _, view := range views.All() {
		if !served(commands, view.Target) {
			names = append(names, view.Target)
		}
	}
	return names
}
