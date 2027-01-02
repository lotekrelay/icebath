package chat

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/filedrop"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// ComposeProps carries the shell callbacks for completion, attachments, and the message queue.
type ComposeProps struct {
	EditingID    string // queued message loaded in the composer
	OnComplete   func(ctx context.Context, ask CompletionAsk) (Completion, error)
	OnDropText   func(pasted string)
	OnLongPaste  func(pasted string, insert func(string)) bool // true when it takes the paste
	OnEditStart  func(id, text string)
	OnEditSave   func(id, text string)
	OnEditCancel func()
	OnMoveQueued func(id string, to int)
	OnSendHeld   func()
	OnClearQueue func()
	OnDetach     func(ids []string)
	OnDetachAll  func()
	History      []string // previously sent prompts (oldest first) for Up/Down recall
}

// CompletionKind identifies what the text before the caret asks for.
type CompletionKind int

const (
	CompletionNone CompletionKind = iota
	CompletionSlash
	CompletionReference
	CompletionPreview
	CompletionHistory
)

// CompletionAsk is the typed word to complete. Start is its byte offset in the composer text.
type CompletionAsk struct {
	Kind  CompletionKind
	Word  string
	Start int
}

// CompletionOffer is one row of the completion popover. A Hint row only names the expected argument.
type CompletionOffer struct {
	Text   string
	Label  string
	Detail string
	Hint   bool
}

// ReferencePreview describes the pull request or issue a link points to.
type ReferencePreview struct {
	Name      string
	State     string
	Tone      style.Tone
	Title     string
	Detail    string
	Excerpt   string
	Reference string
}

// Completion answers a CompletionAsk. From is the byte offset inside the asked word where offers are inserted.
type Completion struct {
	From    int
	Offers  []CompletionOffer
	Preview *ReferencePreview
}

var quotedReference = regexp.MustCompile("(?:^|\\s)(@[a-z-]+:(?:`[^`\\n]*|\"[^\"\\n]*|'[^'\\n]*))$")

// completionAsk reads the word that ends at the caret.
func completionAsk(value string, caret int) CompletionAsk {
	caret = max(0, min(caret, len(value)))
	before := value[:caret]
	if strings.HasPrefix(before, "/") && !strings.Contains(before, "\n") {
		return CompletionAsk{Kind: CompletionSlash, Word: before}
	}
	if m := quotedReference.FindStringSubmatchIndex(before); m != nil {
		return CompletionAsk{Kind: CompletionReference, Word: before[m[2]:], Start: m[2]}
	}
	start := strings.LastIndexAny(before, " \t\n") + 1
	word := before[start:]
	switch {
	case strings.HasPrefix(word, "https://"), strings.HasPrefix(word, "http://"),
		strings.HasPrefix(word, "@pr:") && len(word) > len("@pr:"),
		strings.HasPrefix(word, "@linear:") && len(word) > len("@linear:"):
		return CompletionAsk{Kind: CompletionPreview, Word: word, Start: start}
	case strings.HasPrefix(word, "@"):
		return CompletionAsk{Kind: CompletionReference, Word: word, Start: start}
	case caret == len(value) && len(strings.TrimSpace(before)) >= 3:
		return CompletionAsk{Kind: CompletionHistory, Word: before}
	}
	return CompletionAsk{}
}

// startsLike reports whether an offer continues the typed text, so Enter can take it without a move.
func startsLike(offer CompletionOffer, typed string) bool {
	typed = strings.ToLower(strings.TrimLeft(typed, "/@"))
	if typed == "" || offer.Hint {
		return false
	}
	full := strings.ToLower(strings.TrimLeft(offer.Text, "/@"))
	if strings.HasPrefix(full, typed) {
		return true
	}
	if _, value, ok := strings.Cut(full, ":"); ok {
		value = strings.TrimLeft(value, "`\"'")
		return strings.HasPrefix(value, typed) || strings.HasPrefix(value[strings.LastIndex(value, "/")+1:], typed)
	}
	return false
}

// submitText adds the references of attached files to a message, which the server expects in its text.
func submitText(value string, staged []*agentv1.Staged) string {
	txt := strings.TrimSpace(value)
	if strings.HasPrefix(txt, "/") || len(staged) == 0 {
		return value
	}
	var images, refs []string
	for _, s := range staged {
		if ref := s.GetReference(); ref != "" {
			if !strings.Contains(txt, ref) {
				refs = append(refs, ref)
			}
		} else {
			images = append(images, s.GetName())
		}
	}
	if txt == "" && len(images) > 0 {
		txt = "[User attached image: " + strings.Join(images, ", ") + "]"
	}
	if len(refs) > 0 {
		txt = strings.TrimSpace(txt + "\n" + strings.Join(refs, "\n"))
	}
	return txt
}

func findSlashCommand(cmds []*slashv1.Command, name string) *slashv1.Command {
	for _, cmd := range cmds {
		if cmd.GetName() == name {
			return cmd
		}
		for _, a := range cmd.GetAliases() {
			if a == name {
				return cmd
			}
		}
	}
	return nil
}

type composerFieldProps struct {
	Value    state.Binding[string]
	DockRef  *state.RefObject[*element.Host]
	Area     component.TextAreaProps
	Commands []*slashv1.Command
	Compose  ComposeProps
	OnSubmit func(string)
}

// composerField is the composer's text area with its completion popover, which opens above the well while typing.
var composerField = component.New(func(c *state.Ctx, p composerFieldProps) element.Node {
	type answered struct {
		ask CompletionAsk
		got Completion
	}
	type choice struct {
		word string
		idx  int
	}
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	handle := state.UseRef(c, component.TextHandle{})
	reqSeq := state.UseRef[uint64](c, 0)
	caret, setCaret := state.UseState(c, 0)
	answer, setAnswer := state.UseState(c, answered{})
	chosen, setChosen := state.UseState(c, choice{idx: -1})
	dismissed, setDismissed := state.UseState(c, CompletionAsk{})
	histIdx, setHistIdx := state.UseState(c, -1)
	savedDraft, setSavedDraft := state.UseState(c, "")

	value := p.Value.Get()
	if value == "" && histIdx >= 0 && len(p.Compose.History) > 0 && histIdx < len(p.Compose.History) && p.Compose.History[histIdx] != "" {
		// Composer was cleared externally (e.g. after submit or session switch).
		histIdx = -1
	}
	ask := completionAsk(value, caret)
	if p.Compose.OnComplete == nil || p.Compose.EditingID != "" && ask.Kind == CompletionHistory {
		ask = CompletionAsk{}
	}

	state.UseEffect(c, func() state.Cleanup {
		reqSeq.Current++
		seq := reqSeq.Current
		if ask.Kind != dismissed.Kind || ask.Start != dismissed.Start {
			setDismissed(CompletionAsk{})
		}
		if ask.Kind == CompletionNone {
			setAnswer(answered{})
			return nil
		}
		wait := 90 * time.Millisecond
		if ask.Kind == CompletionPreview || ask.Kind == CompletionHistory {
			wait = 350 * time.Millisecond
		}
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(wait, func() {
			got, err := p.Compose.OnComplete(ctx, ask)
			if ctx.Err() != nil || reqSeq.Current != seq {
				return
			}
			if err != nil {
				got = Completion{}
			}
			setAnswer(answered{ask: ask, got: got})
		})
		return func() {
			timer.Stop()
			cancel()
		}
	}, state.On(ask))

	// The previous answer stays up while the next one loads, as far as it still fits the typed word.
	fresh := answer.ask == ask
	var offers []CompletionOffer
	var preview *ReferencePreview
	from := ask.Start
	typed := ""
	if ask.Kind != CompletionNone && answer.ask.Kind == ask.Kind && answer.ask.Start == ask.Start &&
		answer.got.From <= len(ask.Word) && (fresh || strings.HasPrefix(ask.Word, answer.ask.Word)) {
		from = ask.Start + answer.got.From
		typed = ask.Word[answer.got.From:]
		if fresh {
			preview = answer.got.Preview
		}
		for _, o := range answer.got.Offers {
			if !fresh && (o.Hint || !startsLike(o, typed)) {
				continue
			}
			offers = append(offers, o)
		}
		if len(offers) == 1 && strings.TrimSpace(offers[0].Text) == strings.TrimSpace(typed) {
			offers = nil
		}
	}
	if dismissed.Kind != CompletionNone && dismissed.Kind == ask.Kind && dismissed.Start == ask.Start {
		offers, preview = nil, nil
	}
	open := len(offers) > 0 || preview != nil

	active := -1
	if chosen.word == ask.Word && chosen.idx < len(offers) {
		active = chosen.idx
	} else if len(offers) > 0 && ask.Kind != CompletionHistory && startsLike(offers[0], typed) {
		active = 0
	}
	picks := 0
	for _, o := range offers {
		if !o.Hint {
			picks++
		}
	}

	move := func(by int) {
		if picks == 0 {
			return
		}
		next := active
		if next < 0 && by < 0 {
			next = 0
		}
		for {
			next = (next + by + len(offers)) % len(offers)
			if !offers[next].Hint {
				break
			}
		}
		setChosen(choice{word: ask.Word, idx: next})
	}
	accept := func(idx int, run bool) {
		if idx < 0 || idx >= len(offers) || offers[idx].Hint {
			return
		}
		put := offers[idx].Text
		end := ask.Start + len(ask.Word)
		if ask.Kind == CompletionReference && !strings.HasSuffix(put, "/") && !strings.HasSuffix(put, ":") {
			put += " "
		}
		// A command that needs no argument runs at once, as it does from the command palette.
		if run && ask.Kind == CompletionSlash && from == 0 && end == len(value) {
			if cmd := findSlashCommand(p.Commands, strings.Trim(put, "/ ")); cmd != nil && !cmd.GetArgumentRequired() {
				p.OnSubmit(strings.TrimSpace(put))
				return
			}
		}
		handle.Current.Replace(from, end, put)
	}
	attachPreview := func() {
		if preview != nil && preview.Reference != "" && preview.Reference != ask.Word {
			handle.Current.Replace(ask.Start, ask.Start+len(ask.Word), preview.Reference+" ")
		}
	}

	area := p.Area
	area.Ref = handle
	area.OnCaretMove = func(at component.TextCaret) { setCaret(at.Offset) }
	area.OnPaste = func(ev *event.ClipboardEvent) {
		if p.Compose.OnDropText != nil && handle.Current.Caret().Offset == 0 && filedrop.Looks(ev.Text) {
			p.Compose.OnDropText(ev.Text)
		} else if p.Compose.OnLongPaste != nil && p.Compose.OnLongPaste(ev.Text, handle.Current.Insert) {
			ev.PreventDefault()
			ev.StopPropagation()
		}
	}
	area.OnKeyDown = func(ev *event.KeyEvent) {
		if ev.Mod != 0 {
			return
		}
		used := true
		hist := p.Compose.History
		atFirstLine := !strings.Contains(value[:min(max(caret, 0), len(value))], "\n")
		atLastLine := !strings.Contains(value[min(max(caret, 0), len(value)):], "\n")
		switch {
		case ev.Key == event.KeyEscape && open:
			setDismissed(ask)
		case ev.Key == event.KeyEscape && !open && p.Compose.EditingID != "" && p.Compose.OnEditCancel != nil:
			p.Compose.OnEditCancel()
		case ev.Key == event.KeyDown && picks > 0 && ask.Kind != CompletionHistory:
			move(1)
		case ev.Key == event.KeyUp && picks > 0 && ask.Kind != CompletionHistory:
			move(-1)
		case ev.Key == event.KeyUp && !open && len(hist) > 0 && atFirstLine:
			if histIdx < 0 {
				setSavedDraft(value)
				next := len(hist) - 1
				setHistIdx(next)
				p.Value.Set(hist[next])
			} else if histIdx > 0 {
				next := histIdx - 1
				setHistIdx(next)
				p.Value.Set(hist[next])
			}
		case ev.Key == event.KeyDown && !open && histIdx >= 0 && atLastLine:
			if histIdx+1 < len(hist) {
				next := histIdx + 1
				setHistIdx(next)
				p.Value.Set(hist[next])
			} else {
				setHistIdx(-1)
				p.Value.Set(savedDraft)
			}
		case ev.Key == event.KeyTab && picks > 0:
			if active < 0 {
				active = 0
				for offers[active].Hint {
					active++
				}
			}
			accept(active, false)
		case ev.Key == event.KeyTab && preview != nil:
			attachPreview()
		case ev.Key == event.KeyEnter && !ev.Repeat && active >= 0 && (from == 0 || strings.TrimSpace(offers[active].Text) != typed):
			accept(active, true)
		default:
			used = false
		}
		if used {
			ev.PreventDefault()
			ev.StopPropagation()
		}
	}

	// Anchor above the full dock (queued messages + staged attachments + composer well) so completions never cover the queue strip.
	box := state.Use(c, element.WatchLayout(handle)).Bounds
	fallbackDock := state.UseRef[*element.Host](c, nil)
	dockRef := p.DockRef
	if dockRef == nil {
		dockRef = fallbackDock
	}
	dockBox := state.Use(c, element.WatchLayout(dockRef)).Bounds
	var anchor style.Rect
	if dockBox.W > 0 {
		anchor = dockBox
	} else if box.W > 0 {
		anchor = style.Rect{Point: style.Point{X: box.X - 2, Y: box.Y - 1}, Size: style.Size{W: box.W, H: box.H + 2}}
	}
	var content element.Node
	width := 0
	if open {
		maxW := max(32, min(116, vp.W-4))
		if preview != nil {
			width = min(maxW, 76)
			content = renderReferencePreview(t, preview, preview.Reference != ask.Word, attachPreview)
		} else {
			content, width = renderCompletionRows(t, offers, active, maxW, func(idx int) { accept(idx, false) }, func(delta int) {
				if picks == 0 {
					return
				}
				step, count := 1, delta
				if delta < 0 {
					step, count = -1, -delta
				}
				next := active
				if next < 0 {
					next = 0
				}
				for remaining := max(1, count); remaining > 0; remaining-- {
					cand := next + step
					if cand < 0 || cand >= len(offers) {
						break
					}
					next = cand
				}
				for next >= 0 && next < len(offers) && offers[next].Hint {
					next += step
				}
				if next >= 0 && next < len(offers) && !offers[next].Hint {
					setChosen(choice{word: ask.Word, idx: next})
				}
			})
		}
	}
	return component.Popover(component.PopoverProps{
		Props: component.Props{
			ID:        "composer-complete",
			Label:     "Completions",
			Material:  style.Panel,
			Elevation: 1,
			Border:    style.Border{Frame: style.FramePad},
			Padding:   style.Edges{Left: style.Zero, Right: style.Zero, Top: style.Zero, Bottom: style.Zero},
			Width:     style.Cells(width),
		},
		Side:     style.Top | style.Left,
		Anchor:   anchor,
		NonModal: true,
		Open: state.Bind(open, func(next bool) {
			if !next {
				setDismissed(ask)
			}
		}),
		Content: content,
	}, component.TextArea(area))
})

// renderCompletionRows renders up to 8 offers around the active one, with details aligned in a second column.
func renderCompletionRows(t style.Theme, offers []CompletionOffer, active, maxW int, onPick func(int), onWheel func(int)) (element.Node, int) {
	const maxVisible = 8
	panelBG, _, _ := t.Paint(style.Surface{Material: style.Panel, Elevation: 1}, 0)
	selBG := style.Mix(panelBG, t.Primary, 0.22)
	hoverBG := style.Mix(panelBG, t.Primary, 0.12)

	labelW, detailW := 0, 0
	for _, o := range offers {
		labelW = max(labelW, text.Width(o.Label))
		detailW = max(detailW, text.Width(o.Detail))
	}
	width := labelW + 6
	if detailW > 0 {
		labelW = min(labelW, max(16, maxW/3))
		width = labelW + 2 + detailW + 6
	}
	width = max(32, min(width, maxW))

	start := 0
	if active >= maxVisible {
		start = active - maxVisible + 1
	}
	end := min(len(offers), start+maxVisible)
	rows := make([]element.Node, 0, end-start)
	for i := start; i < end; i++ {
		idx := i
		o := offers[i]
		labelStyle := style.Style{FG: t.FG, TextWrap: style.WrapTruncate, FlexShrink: style.Off}
		if detailW > 0 {
			labelStyle.Width = style.Cells(labelW)
		} else {
			labelStyle.FlexShrink = style.On
		}
		row := component.Props{
			ID:         "composer-offer-" + o.Label,
			Label:      o.Label,
			Role:       "option",
			Width:      style.Full,
			Padding:    style.XY(1, 0),
			Gap:        2,
			FlexShrink: style.Off,
		}
		if o.Hint {
			labelStyle.FG = t.FGDisabled
		} else {
			row.MouseShape = style.MouseShapePointer
			row.When = style.When{style.Hovered: {BG: hoverBG}}
			row.OnClick = func(*event.MouseEvent) { onPick(idx) }
		}
		if i == active {
			row.BG = selBG
			row.When = style.When{style.Hovered: {BG: selBG}}
			labelStyle.FG = t.FGHighlight
			labelStyle.Attrs = style.Bold
		}
		rows = append(rows, component.Row(row,
			component.Text(o.Label, labelStyle),
			kit.TextOrNil(o.Detail, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
		))
	}
	return component.Col(component.Props{
		Width:      style.Full,
		Gap:        0,
		FlexShrink: style.Off,
		OnWheel: func(ev *event.WheelEvent) {
			if ev == nil || ev.Delta.Y == 0 || onWheel == nil {
				return
			}
			onWheel(ev.Delta.Y)
			ev.PreventDefault()
			ev.StopPropagation()
		},
	}, rows...), width
}

// renderReferencePreview renders what a pull request or issue link points to.
func renderReferencePreview(t style.Theme, p *ReferencePreview, canAttach bool, onAttach func()) element.Node {
	dot := t.FGSecondary
	switch p.Tone {
	case style.Success:
		dot = t.Success
	case style.Primary:
		dot = t.Primary
	case style.Danger:
		dot = t.Danger
	}
	var attach element.Node
	if canAttach && p.Reference != "" {
		attach = kit.PlainBtn("composer-preview-attach", "Attach", t.Primary, true, onAttach)
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, Padding: style.XY(1, 0), FlexShrink: style.Off},
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, Gap: 2},
			component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate},
				text.Span{Text: "● ", Ink: style.Ink{FG: dot}},
				text.Span{Text: p.Name, Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
				text.Span{Text: "  " + p.State, Ink: style.Ink{FG: t.FGSecondary}},
			),
			attach,
		),
		kit.TextOrNil(p.Title, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
		kit.TextOrNil(p.Detail, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		kit.TextOrNil(p.Excerpt, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}),
	)
}
