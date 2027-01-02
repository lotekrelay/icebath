package prompts

import (
	"cmp"
	"fmt"
	"maps"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// Handlers defines the server/local callbacks invoked when the user answers any of the 7 prompt kinds.
type Handlers struct {
	OnApprove    func(sessionID, approvalID string, scope agentv1.ApprovalScope)
	OnDeny       func(sessionID, approvalID, reason string)
	OnDevice     func(id uint64, decision icebath.DeviceDecision)
	OnAnswerQ    func(sessionID, batchID, qID string, values []string)
	OnDismissQ   func(sessionID, batchID string)
	OnAnswerSudo func(id, password string)
	OnAnswerCode func(id, code string)
	OnAnswerSec  func(id, value string)
	OnRespondMCP func(req *mcpv1.RespondRequest, done func())
	OnPrev       func()
	OnNext       func()

	// Sign-ins of an MCP connection prompt. OnFollowSignIn returns what stops following.
	OnFollowSignIn func(step *signinv1.Step, opts icebath.SignInOptions) (stop func())
	OnCancelSignIn func(id string)
	OnOpenLink     func(link string)
}

// DockProps configures the unified 7-kind interactive prompt deck.
type DockProps struct {
	Theme    style.Theme
	Viewport style.Size
	Snap     rt.PromptSnapshot
	ReadOnly bool
	H        Handlers
}

// Dock renders the unified 7-kind interactive prompt deck cleanly docked above the composer.
// Strictly bounded in height so even on 80x24 compact terminals BOTH prompt controls and composer stay crisp.
var Dock = component.New(func(c *state.Ctx, p DockProps) element.Node {
	secretVal, setSecretVal := state.UseState(c, "")
	denyReason, setDenyReason := state.UseState(c, "")
	denyReasonOpen, setDenyReasonOpen := state.UseState(c, false)
	qStep, setQStep := state.UseState(c, 0)
	qAnswer, setQAnswer := state.UseState(c, "")
	qMulti, setQMulti := state.UseState(c, map[string]bool{})
	qOther, setQOther := state.UseState(c, "")
	_, setClockTick := state.UseState(c, 0)
	clockRef := state.UseRef(c, 0)

	activeKey := ""
	hasDeadline := false
	idx := p.Snap.Index
	var activeItem rt.PromptItem
	if len(p.Snap.Items) > 0 {
		if idx < 0 || idx >= len(p.Snap.Items) {
			idx = 0
		}
		activeItem = p.Snap.Items[idx]
		activeKey = activeItem.Key
		if activeItem.Kind == rt.PromptApproval && activeItem.Approval != nil && activeItem.Approval.GetDeadline() != nil {
			hasDeadline = true
		}
	}

	// Keep approval countdown ticking live even when the session is not streaming.
	var tickDur time.Duration
	if hasDeadline {
		tickDur = time.Second
	}
	state.UseInterval(c, tickDur, func() {
		clockRef.Current++
		setClockTick(clockRef.Current)
	})

	// Reset ephemeral form state cleanly whenever the active prompt changes so secrets/answers never leak across prompts.
	state.UseEffect(c, func() state.Cleanup {
		setSecretVal("")
		setDenyReason("")
		setDenyReasonOpen(false)
		setQAnswer("")
		setQMulti(map[string]bool{})
		setQOther("")
		if activeItem.Kind == rt.PromptQuestions && activeItem.Questions != nil {
			start := firstUnansweredQuestion(activeItem.Questions)
			setQStep(start)
			seedQuestionInputs(activeItem.Questions, start, setQAnswer, setQMulti, setQOther)
		} else {
			setQStep(0)
		}
		return nil
	}, state.On(activeKey))

	if len(p.Snap.Items) == 0 {
		return nil
	}
	item := activeItem
	compact := p.Viewport.H <= 26
	t := p.Theme

	var pager element.Node
	if len(p.Snap.Items) > 1 {
		var pNodes []element.Node
		if idx > 0 {
			pNodes = append(pNodes, kit.PlainBtn("prompt-prev", "◂ Prev", t.Primary, true, p.H.OnPrev))
		}
		pNodes = append(pNodes, component.Text(fmt.Sprintf("%d of %d", idx+1, len(p.Snap.Items)), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}))
		if idx+1 < len(p.Snap.Items) {
			pNodes = append(pNodes, kit.PlainBtn("prompt-next", "Next ▸", t.Primary, true, p.H.OnNext))
		}
		pager = component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, pNodes...)
	}

	makeBtn := func(id, label string, tone style.Tone, solid, disabled bool, fn func()) element.Node {
		onClick := func(*event.MouseEvent) {
			if !disabled && fn != nil {
				fn()
			}
		}
		if compact {
			// Keyboard-focusable 1-row native Matrix Button so 80x24 compact viewports stay fully accessible.
			mat := style.Tint
			if solid {
				mat = style.Solid
			}
			var fg style.Color
			if !solid && tone == style.Danger {
				mat = style.Panel
				fg = theme.Crimson(t)
			}
			return component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         id,
					Label:      label,
					Height:     style.Cells(1),
					Material:   mat,
					Tone:       tone,
					Elevation:  1,
					FG:         fg,
					Disabled:   disabled,
					FlexShrink: style.Off,
					OnClick:    onClick,
				},
			})
		}
		if solid {
			return component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         id,
					Label:      label,
					Material:   style.Solid,
					Tone:       tone,
					Disabled:   disabled,
					FlexShrink: style.Off,
					OnClick:    onClick,
				},
			})
		}
		if tone == style.Danger {
			return component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         id,
					Label:      label,
					Material:   style.Panel,
					Elevation:  1,
					FG:         theme.Crimson(t),
					Disabled:   disabled,
					FlexShrink: style.Off,
					OnClick:    onClick,
				},
			})
		}
		return component.Button(component.ButtonProps{
			Props: component.Props{
				ID:         id,
				Label:      label,
				Material:   style.Tint,
				Tone:       tone,
				Disabled:   disabled,
				FlexShrink: style.Off,
				OnClick:    onClick,
			},
		})
	}
	btn := func(id, label string, tone style.Tone, solid bool, fn func()) element.Node {
		return makeBtn(id, label, tone, solid, false, fn)
	}

	btnGap := style.Cells(1)

	switch item.Kind {
	case rt.PromptDevice:
		d := item.Device
		head := "This computer · " + d.Ask.Tool
		if d.Ask.Hidden {
			head += " (hidden characters revealed)"
		}
		topBlock := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
				component.Text(head, style.Style{FG: theme.Crimson(t), Attrs: style.Bold, TextWrap: style.WrapTruncate}),
				pager,
			),
			kit.TextOrNil(d.Ask.Summary, style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
		)
		return kit.TintPanel(t, style.Danger, 2, 0,
			topBlock,
			component.CodeBlock(component.CodeBlockProps{
				Props: component.Props{Width: style.Full, MaxHeight: style.Cells(5)},
				Code:  d.Ask.Detail,
			}),
			component.Row(component.Props{Gap: btnGap, AlignItems: style.Center, FlexWrap: style.On},
				btn("dev-once", "Allow once (2m)", style.Primary, true, func() { p.H.OnDevice(d.ID, icebath.DeviceAllowOnce) }),
				btn("dev-sess", "Session (12h)", style.Neutral, false, func() { p.H.OnDevice(d.ID, icebath.DeviceAllowSession) }),
				btn("dev-deny", "Deny", style.Danger, false, func() { p.H.OnDevice(d.ID, icebath.DeviceDeny) }),
			),
		)

	case rt.PromptApproval:
		ap := item.Approval
		rawTitle := strings.TrimSpace(ap.GetTitle())
		rawReason := strings.TrimSpace(ap.GetReason())
		rawCmd := ap.GetCommand()

		hiddenFound := hasHiddenChars(rawTitle, rawReason, rawCmd)
		for _, k := range ap.GetKeys() {
			if hasHiddenChars(k) {
				hiddenFound = true
				break
			}
		}
		for _, ed := range ap.GetEdits() {
			if hasHiddenChars(ed.GetPath(), ed.GetBefore(), ed.GetAfter()) {
				hiddenFound = true
				break
			}
		}

		title := safetext.Reveal(rawTitle)
		reason := safetext.Reveal(rawReason)
		if title == "" {
			title = reason
			reason = ""
		}
		if title == "" {
			title = "Action approval"
		}
		if reason == title {
			reason = ""
		}

		head := "Approval · " + title
		if ap.GetSmartDenied() {
			head = "Flagged · " + title
		}
		if hiddenFound {
			head += " (hidden characters revealed)"
		}
		meta := ""
		if dl := ap.GetDeadline(); dl != nil {
			if rem := time.Until(dl.AsTime()); rem > 0 {
				prefix := "Auto-denies in "
				if compact || p.Viewport.W < 100 {
					prefix = "Denies in "
				}
				meta = prefix + formatCountdown(rem)
			}
		}
		rightHead := component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
			kit.TextOrNil(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			pager,
		)

		var details []element.Node
		if reason != "" {
			details = append(details, component.Text(reason, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.Off}))
		}
		if keys := ap.GetKeys(); len(keys) > 0 {
			revealed := make([]string, 0, len(keys))
			for _, k := range keys {
				if rk := strings.TrimSpace(safetext.Reveal(k)); rk != "" {
					revealed = append(revealed, rk)
				}
			}
			if len(revealed) > 0 {
				lbl := "Rule: "
				if len(revealed) > 1 {
					lbl = "Rules: "
				}
				details = append(details, component.Text(lbl+strings.Join(revealed, ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.Off}))
			}
		}

		var preview element.Node
		diffH := 10
		if compact {
			diffH = 6
		}
		if edits := ap.GetEdits(); len(edits) == 1 {
			ed := edits[0]
			preview = component.DiffView(component.DiffViewProps{
				Props:        component.Props{Width: style.Full, MaxHeight: style.Cells(diffH)},
				FileName:     safetext.Reveal(ed.GetPath()),
				Old:          safetext.Reveal(ed.GetBefore()),
				New:          safetext.Reveal(ed.GetAfter()),
				WordDiff:     true,
				ContextLines: 1,
			})
		} else if len(edits) > 1 {
			var diffs []element.Node
			diffs = append(diffs, component.Text(
				fmt.Sprintf("%s modified", kit.Plural(len(edits), "file", "files")),
				style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off},
			))
			for i, ed := range edits {
				diffs = append(diffs, component.DiffView(component.DiffViewProps{
					Props:        component.Props{Key: fmt.Sprintf("edit-%d", i), Width: style.Full, MaxHeight: style.Cells(max(4, diffH-2)), FlexShrink: style.Off},
					FileName:     safetext.Reveal(ed.GetPath()),
					Old:          safetext.Reveal(ed.GetBefore()),
					New:          safetext.Reveal(ed.GetAfter()),
					WordDiff:     true,
					ContextLines: 1,
				}))
			}
			preview = component.ScrollView(component.ScrollViewProps{
				Props: component.Props{Width: style.Full, MaxHeight: style.Cells(diffH), FlexShrink: style.Off},
			}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, diffs...))
		} else if cmd := safetext.Reveal(rawCmd); cmd != "" {
			preview = component.CodeBlock(component.CodeBlockProps{
				Props: component.Props{Width: style.Full, MaxHeight: style.Cells(4)},
				Code:  cmd,
			})
		}

		sid, apID := item.SessionID, ap.GetId()
		ro := p.ReadOnly
		submitDeny := func(why string) {
			if ro || p.H.OnDeny == nil {
				return
			}
			p.H.OnDeny(sid, apID, strings.TrimSpace(why))
			setDenyReason("")
			setDenyReasonOpen(false)
		}

		choices := ap.GetChoices()
		if len(choices) == 0 {
			choices = []*agentv1.Choice{
				{Value: "once", Label: "Allow once"},
				{Value: "session", Label: "Session"},
				{Value: "always", Label: "Always"},
				{Value: "deny", Label: "Deny"},
			}
		}

		var actionBtns []element.Node
		hasDeny := false
		for i, ch := range choices {
			val := strings.ToLower(strings.TrimSpace(ch.GetValue()))
			lbl := strings.TrimSpace(safetext.Reveal(ch.GetLabel()))
			switch val {
			case "once":
				actionBtns = append(actionBtns, makeBtn("ap-once", cmp.Or(lbl, "Allow once"), style.Primary, true, ro, func() {
					if p.H.OnApprove != nil {
						p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE)
					}
				}))
			case "session":
				actionBtns = append(actionBtns, makeBtn("ap-session", cmp.Or(lbl, "Session"), style.Neutral, false, ro, func() {
					if p.H.OnApprove != nil {
						p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION)
					}
				}))
			case "always":
				actionBtns = append(actionBtns, makeBtn("ap-always", cmp.Or(lbl, "Always"), style.Neutral, false, ro, func() {
					if p.H.OnApprove != nil {
						p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS)
					}
				}))
			case "deny":
				hasDeny = true
				actionBtns = append(actionBtns, makeBtn("ap-deny", cmp.Or(lbl, "Deny"), style.Danger, false, ro, func() {
					submitDeny(denyReason)
				}))
			default:
				// Unknown custom choice value — still render a safe button if label present.
				if lbl != "" {
					choiceVal := val
					actionBtns = append(actionBtns, makeBtn(fmt.Sprintf("ap-choice-%d", i), lbl, style.Neutral, false, ro, func() {
						if choiceVal == "deny" {
							submitDeny(denyReason)
						} else if p.H.OnApprove != nil {
							p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE)
						}
					}))
				}
			}
		}
		if hasDeny && !ro {
			toggleLbl := "Deny with reason"
			if denyReasonOpen {
				toggleLbl = "Hide reason"
			}
			actionBtns = append(actionBtns, makeBtn("ap-deny-reason-toggle", toggleLbl, style.Neutral, false, false, func() {
				setDenyReasonOpen(!denyReasonOpen)
			}))
		}

		var denyRow element.Node
		if denyReasonOpen && !ro {
			denyRow = kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:            "ap-deny-reason",
				Value:         state.Bind(denyReason, setDenyReason),
				Placeholder:   "Reason for denying (press Enter to deny)...",
				MinRows:       1,
				MaxRows:       4,
				SubmitOnEnter: true,
				OnSubmit:      submitDeny,
			})
		}

		var roNote element.Node
		if ro {
			roNote = component.Text("Read-only session: only the owning window can respond.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.Off})
		}

		actions := component.Row(component.Props{Gap: btnGap, AlignItems: style.Center, FlexWrap: style.On}, actionBtns...)

		cardGap := 0
		if compact && preview == nil {
			cardGap = 1
		}
		var body []element.Node
		body = append(body, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.Text(head, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
			rightHead,
		))
		if len(details) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, details...))
		}
		if preview != nil {
			body = append(body, preview)
		}
		if denyRow != nil {
			body = append(body, denyRow)
		}
		if roNote != nil {
			body = append(body, roNote)
		}
		body = append(body, actions)
		return kit.TintPanel(t, style.Warning, 2, cardGap, body...)

	case rt.PromptQuestions:
		qb := item.Questions
		qs := qb.GetQuestions()
		if len(qs) == 0 {
			return nil
		}
		si := qStep
		if si < 0 || si >= len(qs) {
			si = 0
		}
		q := qs[si]
		ro := p.ReadOnly
		var mask rune
		if q.GetSecret() {
			mask = '•'
		}

		goStep := func(next int) {
			if next < 0 {
				next = 0
			}
			if next >= len(qs) {
				next = 0
			}
			setQStep(next)
			seedQuestionInputs(qb, next, setQAnswer, setQMulti, setQOther)
		}

		submitValues := func(vals []string) {
			if ro {
				return
			}
			if p.H.OnAnswerQ != nil {
				p.H.OnAnswerQ(item.SessionID, qb.GetId(), q.GetId(), vals)
			}
			if si+1 < len(qs) {
				goStep(si + 1)
			} else {
				setQAnswer("")
				setQMulti(map[string]bool{})
				setQOther("")
				setQStep(0)
			}
		}

		var control element.Node
		selectedChoice := qAnswer
		choices := q.GetChoices()
		switch {
		case len(choices) > 0 && q.GetMultiSelect():
			var checks []element.Node
			for i, ch := range choices {
				choice := ch
				checks = append(checks, component.Checkbox(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{
							ID:       fmt.Sprintf("q-opt-%d", i),
							Label:    safetext.Reveal(choice),
							Disabled: ro,
						},
						Value: state.Bind(qMulti[choice], func(on bool) {
							next := maps.Clone(qMulti)
							if next == nil {
								next = map[string]bool{}
							}
							if on {
								next[choice] = true
							} else {
								delete(next, choice)
							}
							setQMulti(next)
						}),
					},
				}))
			}
			if !q.GetClosed() {
				submitMulti := func(string) {
					submitValues(collectMultiValues(choices, qMulti, qOther, !q.GetClosed()))
				}
				if q.GetSecret() {
					checks = append(checks, component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "q-other", Width: style.Full, Disabled: ro, FlexShrink: style.Off},
								Value: state.Bind(qOther, setQOther),
							},
							Placeholder: "Other (optional)...",
							OnSubmit:    submitMulti,
						},
						Mask: mask,
					}))
				} else {
					checks = append(checks, kit.AutoTextArea(kit.AutoTextAreaProps{
						ID:            "q-other",
						Value:         state.Bind(qOther, setQOther),
						Placeholder:   "Other (optional)...",
						MinRows:       1,
						MaxRows:       4,
						SubmitOnEnter: true,
						Disabled:      ro,
						OnSubmit:      submitMulti,
					}))
				}
			}
			control = component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, checks...)

		case len(choices) > 0:
			// Default visual selection to first choice so Submit matches a visibly selected radio option.
			if selectedChoice == "" {
				selectedChoice = choices[0]
			}
			var opts []component.Choice[string]
			for _, ch := range choices {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: safetext.Reveal(ch)},
					Value: ch,
				})
			}
			radio := component.RadioGroup(component.RadioGroupProps[string]{
				Field: component.Field[string]{
					Props: component.Props{Disabled: ro},
					Value: state.Bind(selectedChoice, setQAnswer),
				},
				Choices: component.Choices[string]{Options: opts},
			})
			if !q.GetClosed() {
				submitSingle := func(v string) {
					if trimmed := strings.TrimSpace(v); trimmed != "" {
						submitValues([]string{trimmed})
					} else {
						submitValues([]string{strings.TrimSpace(selectedChoice)})
					}
				}
				var otherInput element.Node
				if q.GetSecret() {
					otherInput = component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "q-other", Width: style.Full, Disabled: ro, FlexShrink: style.Off},
								Value: state.Bind(qOther, setQOther),
							},
							Placeholder: "Or type another answer...",
							OnSubmit:    submitSingle,
						},
						Mask: mask,
					})
				} else {
					otherInput = kit.AutoTextArea(kit.AutoTextAreaProps{
						ID:            "q-other",
						Value:         state.Bind(qOther, setQOther),
						Placeholder:   "Or type another answer...",
						MinRows:       1,
						MaxRows:       4,
						SubmitOnEnter: true,
						Disabled:      ro,
						OnSubmit:      submitSingle,
					})
				}
				control = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, radio, otherInput)
			} else {
				control = radio
			}

		default:
			submitFree := func(val string) {
				submitValues([]string{strings.TrimSpace(val)})
			}
			if q.GetSecret() {
				control = component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{Width: style.Full, Disabled: ro, FlexShrink: style.Off},
							Value: state.Bind(qAnswer, setQAnswer),
						},
						Placeholder: "Type your answer...",
						OnSubmit:    submitFree,
					},
					Mask: mask,
				})
			} else {
				control = kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:            "q-answer",
					Value:         state.Bind(qAnswer, setQAnswer),
					Placeholder:   "Type your answer...",
					MinRows:       1,
					MaxRows:       5,
					SubmitOnEnter: true,
					Disabled:      ro,
					OnSubmit:      submitFree,
				})
			}
		}

		qHead := "? Question"
		if len(qs) > 1 {
			qHead = fmt.Sprintf("? Question %d of %d", si+1, len(qs))
		}
		if from := strings.TrimSpace(qb.GetFrom()); from != "" {
			qHead += " · " + safetext.Reveal(from)
		}
		qHeadRow := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.Text(qHead, style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
			pager,
		)
		qText := component.Text(safetext.Reveal(q.GetText()), style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord})

		var qBtns []element.Node
		if si > 0 {
			qBtns = append(qBtns, makeBtn("q-back", "◂ Back", style.Neutral, false, ro, func() {
				goStep(si - 1)
			}))
		}
		qBtns = append(qBtns, makeBtn("q-submit", "Submit", style.Primary, true, ro, func() {
			var vals []string
			switch {
			case len(choices) > 0 && q.GetMultiSelect():
				vals = collectMultiValues(choices, qMulti, qOther, !q.GetClosed())
			case len(choices) > 0:
				if !q.GetClosed() && strings.TrimSpace(qOther) != "" {
					vals = []string{strings.TrimSpace(qOther)}
				} else {
					vals = []string{strings.TrimSpace(selectedChoice)}
				}
			default:
				vals = []string{strings.TrimSpace(qAnswer)}
			}
			submitValues(vals)
		}))
		qBtns = append(qBtns, makeBtn("q-dismiss", "Dismiss", style.Neutral, false, ro, func() {
			if p.H.OnDismissQ != nil {
				p.H.OnDismissQ(item.SessionID, qb.GetId())
			}
		}))
		qActions := component.Row(component.Props{Gap: btnGap, AlignItems: style.Center, FlexWrap: style.On}, qBtns...)

		var roNote element.Node
		if ro {
			roNote = component.Text("Read-only session: only the owning window can answer.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.Off})
		}

		if len(choices) > 0 {
			if compact {
				return kit.TintPanel(t, style.Primary, 2, 1, qHeadRow, qText, control, roNote, qActions)
			}
			return kit.TintPanel(t, style.Primary, 2, 0,
				component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, qHeadRow, qText, control, roNote),
				qActions,
			)
		}
		return kit.TintPanel(t, style.Primary, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, qHeadRow, qText, roNote),
			control,
			qActions,
		)

	case rt.PromptSudo:
		s := item.Sudo
		head := "Sudo password"
		if s.GetAgain() {
			head = "Sudo password (previous password rejected)"
		}
		return kit.TintPanel(t, style.Warning, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
					component.Text(head, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
					pager,
				),
				kit.TextOrNil(s.GetCommand(), style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
			),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field:       component.Field[string]{Props: component.Props{Width: style.Full, FlexShrink: style.Off}, Value: state.Bind(secretVal, setSecretVal)},
					Placeholder: "Password...",
					OnSubmit: func(v string) {
						if p.H.OnAnswerSudo != nil {
							p.H.OnAnswerSudo(s.GetId(), v)
						}
						setSecretVal("")
					},
				},
				Mask: '•',
			}),
			component.Row(component.Props{Gap: btnGap, FlexWrap: style.On},
				btn("sudo-ok", "Submit", style.Primary, true, func() {
					if p.H.OnAnswerSudo != nil {
						p.H.OnAnswerSudo(s.GetId(), secretVal)
					}
					setSecretVal("")
				}),
				btn("sudo-decline", "Decline", style.Danger, false, func() {
					if p.H.OnAnswerSudo != nil {
						p.H.OnAnswerSudo(s.GetId(), "")
					}
					setSecretVal("")
				}),
			),
		)

	case rt.PromptCode:
		cd := item.Code
		return kit.TintPanel(t, style.Primary, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
					component.Text("One-time code · "+cd.GetSite(), style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
					pager,
				),
				kit.TextOrNil(cd.GetHint(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field:       component.Field[string]{Props: component.Props{Width: style.Cells(28), FlexShrink: style.Off}, Value: state.Bind(secretVal, setSecretVal)},
					Placeholder: "Verification code...",
					OnSubmit: func(v string) {
						if p.H.OnAnswerCode != nil {
							p.H.OnAnswerCode(cd.GetId(), v)
						}
						setSecretVal("")
					},
				},
				Mask: '•',
			}),
			component.Row(component.Props{Gap: btnGap, FlexWrap: style.On},
				btn("code-ok", "Submit code", style.Primary, true, func() {
					if p.H.OnAnswerCode != nil {
						p.H.OnAnswerCode(cd.GetId(), secretVal)
					}
					setSecretVal("")
				}),
				btn("code-skip", "Cancel", style.Neutral, false, func() {
					if p.H.OnAnswerCode != nil {
						p.H.OnAnswerCode(cd.GetId(), "")
					}
					setSecretVal("")
				}),
			),
		)

	case rt.PromptSecret:
		sc := item.Secret
		return kit.TintPanel(t, style.Warning, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
					component.Text("Secret · "+sc.GetSkill()+" ("+sc.GetVariable()+")", style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
					pager,
				),
				kit.TextOrNil(sc.GetPrompt(), style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
			),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field:       component.Field[string]{Props: component.Props{Width: style.Full, FlexShrink: style.Off}, Value: state.Bind(secretVal, setSecretVal)},
					Placeholder: "Secret value...",
					OnSubmit: func(v string) {
						if p.H.OnAnswerSec != nil {
							p.H.OnAnswerSec(sc.GetId(), v)
						}
						setSecretVal("")
					},
				},
				Mask: '•',
			}),
			component.Row(component.Props{Gap: btnGap, FlexWrap: style.On},
				btn("sec-save", "Save", style.Primary, true, func() {
					if p.H.OnAnswerSec != nil {
						p.H.OnAnswerSec(sc.GetId(), secretVal)
					}
					setSecretVal("")
				}),
				btn("sec-skip", "Skip", style.Neutral, false, func() {
					if p.H.OnAnswerSec != nil {
						p.H.OnAnswerSec(sc.GetId(), "")
					}
					setSecretVal("")
				}),
			),
		)

	case rt.PromptConnection:
		return connectionPrompt(connectionProps{
			Theme:   t,
			Compact: compact,
			Op:      item.Connection,
			Pager:   pager,
			H:       p.H,
			Btn:     btn,
			BtnGap:  btnGap,
		}).Key(item.Key)
	}
	return nil
})

func firstUnansweredQuestion(qb *agentv1.Questions) int {
	if qb == nil {
		return 0
	}
	ans := qb.GetAnswers()
	for i, q := range qb.GetQuestions() {
		a, ok := ans[q.GetId()]
		if !ok || len(a.GetValues()) == 0 {
			return i
		}
	}
	return 0
}

func seedQuestionInputs(
	qb *agentv1.Questions,
	step int,
	setAnswer func(string),
	setMulti func(map[string]bool),
	setOther func(string),
) {
	setAnswer("")
	setMulti(map[string]bool{})
	setOther("")
	if qb == nil {
		return
	}
	qs := qb.GetQuestions()
	if step < 0 || step >= len(qs) {
		return
	}
	q := qs[step]
	ans, ok := qb.GetAnswers()[q.GetId()]
	if !ok || len(ans.GetValues()) == 0 {
		return
	}
	vals := ans.GetValues()
	choices := q.GetChoices()
	if len(choices) == 0 {
		setAnswer(strings.Join(vals, ", "))
		return
	}
	inChoices := map[string]bool{}
	for _, ch := range choices {
		inChoices[ch] = true
	}
	if q.GetMultiSelect() {
		selected := map[string]bool{}
		var extras []string
		for _, v := range vals {
			if inChoices[v] {
				selected[v] = true
			} else if strings.TrimSpace(v) != "" {
				extras = append(extras, v)
			}
		}
		setMulti(selected)
		setOther(strings.Join(extras, ", "))
		return
	}
	if inChoices[vals[0]] {
		setAnswer(vals[0])
	} else {
		setOther(vals[0])
	}
}

func collectMultiValues(choices []string, selected map[string]bool, other string, allowOther bool) []string {
	var out []string
	for _, ch := range choices {
		if selected[ch] {
			out = append(out, ch)
		}
	}
	if allowOther {
		if extra := strings.TrimSpace(other); extra != "" {
			out = append(out, extra)
		}
	}
	return out
}

func hasHiddenChars(vals ...string) bool {
	for _, v := range vals {
		if v != "" && safetext.Reveal(v) != v {
			return true
		}
	}
	return false
}

func formatCountdown(d time.Duration) string {
	totalSec := int(d.Seconds())
	if totalSec < 0 {
		totalSec = 0
	}
	if totalSec >= 3600 {
		h := totalSec / 3600
		m := (totalSec % 3600) / 60
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	return fmt.Sprintf("%dm%02ds", totalSec/60, totalSec%60)
}
