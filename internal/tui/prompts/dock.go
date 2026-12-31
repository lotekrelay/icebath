package prompts

import (
	"fmt"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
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
	OnRespondMCP func(opID, sessionID string, settle bool)
	OnPrev       func()
	OnNext       func()
}

// Dock renders the unified 7-kind interactive prompt deck cleanly docked above the composer.
// Strictly bounded in height so even on 80x24 compact terminals BOTH prompt controls and composer stay crisp.
var Dock = component.New(func(c *state.Ctx, p struct {
	Theme    style.Theme
	Viewport style.Size
	Snap     rt.PromptSnapshot
	H        Handlers
}) element.Node {
	secretVal, setSecretVal := state.UseState(c, "")
	qStep, setQStep := state.UseState(c, 0)
	qAnswer, setQAnswer := state.UseState(c, "")
	_, setClockTick := state.UseState(c, 0)
	clockRef := state.UseRef(c, 0)

	activeKey := ""
	hasDeadline := false
	idx := p.Snap.Index
	if len(p.Snap.Items) > 0 {
		if idx < 0 || idx >= len(p.Snap.Items) {
			idx = 0
		}
		activeKey = p.Snap.Items[idx].Key
		if it := p.Snap.Items[idx]; it.Kind == rt.PromptApproval && it.Approval != nil && it.Approval.GetDeadline() != nil {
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
		setQStep(0)
		setQAnswer("")
		return nil
	}, state.On(activeKey))

	if len(p.Snap.Items) == 0 {
		return nil
	}
	item := p.Snap.Items[idx]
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

	btn := func(id, label string, tone style.Tone, solid bool, fn func()) element.Node {
		if compact {
			// Clean spaced interactive action text on 80x24 compact viewports (clearly separated, never glued).
			fg := toneColor(t, tone)
			textLbl := "[ " + label + " ]"
			var attrs style.Attr
			if solid {
				attrs = style.Bold
			}
			return component.Box(component.Props{
				ID:         id,
				Label:      label,
				Role:       "button",
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				OnClick: func(*event.MouseEvent) {
					if fn != nil {
						fn()
					}
				},
			}, component.Text(textLbl, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone}))
		}
		if solid {
			return kit.PrimaryBtn(id, label, tone, fn)
		}
		if tone == style.Danger {
			// High-contrast danger action button on dark amber/olive surfaces (readable crimson text on clean Panel).
			return component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         id,
					Label:      label,
					Material:   style.Panel,
					Elevation:  1,
					FG:         theme.Crimson(t),
					FlexShrink: style.Off,
					OnClick: func(*event.MouseEvent) {
						if fn != nil {
							fn()
						}
					},
				},
			})
		}
		return kit.SecondaryBtn(id, label, tone, fn)
	}

	btnGap := style.Cells(1)
	if compact {
		btnGap = style.Cells(2)
	}

	switch item.Kind {
	case rt.PromptDevice:
		d := item.Device
		head := "▲ THIS COMPUTER · " + d.Ask.Tool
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
			component.Row(component.Props{Gap: btnGap, AlignItems: style.Center},
				btn("dev-once", "Allow once (2m)", style.Primary, true, func() { p.H.OnDevice(d.ID, icebath.DeviceAllowOnce) }),
				btn("dev-sess", "Session (12h)", style.Neutral, false, func() { p.H.OnDevice(d.ID, icebath.DeviceAllowSession) }),
				btn("dev-deny", "Deny", style.Danger, false, func() { p.H.OnDevice(d.ID, icebath.DeviceDeny) }),
			),
		)

	case rt.PromptApproval:
		ap := item.Approval
		title := ap.GetTitle()
		if title == "" {
			title = ap.GetReason()
		}
		if title == "" {
			title = "Action approval"
		}
		head := "▲ APPROVAL · " + title
		if ap.GetSmartDenied() {
			head = "▲ FLAGGED · " + title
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

		var preview element.Node
		diffH := 10
		if compact {
			diffH = 6
		}
		if edits := ap.GetEdits(); len(edits) > 0 {
			ed := edits[0]
			preview = component.DiffView(component.DiffViewProps{
				Props:        component.Props{Width: style.Full, MaxHeight: style.Cells(diffH)},
				FileName:     ed.GetPath(),
				Old:          ed.GetBefore(),
				New:          ed.GetAfter(),
				WordDiff:     true,
				ContextLines: 1,
			})
		} else if cmd := ap.GetCommand(); cmd != "" {
			preview = component.CodeBlock(component.CodeBlockProps{
				Props: component.Props{Width: style.Full, MaxHeight: style.Cells(4)},
				Code:  cmd,
			})
		}

		sid, apID := item.SessionID, ap.GetId()
		actions := component.Row(component.Props{Gap: btnGap, AlignItems: style.Center},
			btn("ap-once", "Allow once", style.Primary, true, func() {
				if p.H.OnApprove != nil {
					p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE)
				}
			}),
			btn("ap-session", "Session", style.Neutral, false, func() {
				if p.H.OnApprove != nil {
					p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION)
				}
			}),
			btn("ap-always", "Always", style.Neutral, false, func() {
				if p.H.OnApprove != nil {
					p.H.OnApprove(sid, apID, agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS)
				}
			}),
			btn("ap-deny", "Deny", style.Danger, false, func() {
				if p.H.OnDeny != nil {
					p.H.OnDeny(sid, apID, "")
				}
			}),
		)

		// FramePad children (DiffView/CodeBlock and 3-row Buttons) already carry half-row outer margins;
		// gap=0 prevents double/triple vertical voids and matches bottom padding cleanly.
		cardGap := 0
		if compact && preview == nil {
			cardGap = 1
		}
		return kit.TintPanel(t, style.Warning, 2, cardGap,
			component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
				component.Text(head, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
				rightHead,
			),
			preview,
			actions,
		)

	case rt.PromptQuestions:
		qb := item.Questions
		qs := qb.GetQuestions()
		if len(qs) == 0 {
			return nil
		}
		si := qStep
		if si >= len(qs) {
			si = 0
		}
		q := qs[si]
		var mask rune
		if q.GetSecret() {
			mask = '•'
		}
		var control element.Node
		selectedChoice := qAnswer
		if len(q.GetChoices()) > 0 {
			// Default visual selection to first choice so Submit matches a visibly selected radio option.
			if selectedChoice == "" {
				selectedChoice = q.GetChoices()[0]
			}
			var opts []component.Choice[string]
			for _, ch := range q.GetChoices() {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: ch},
					Value: ch,
				})
			}
			control = component.RadioGroup(component.RadioGroupProps[string]{
				Field:   component.Field[string]{Value: state.Bind(selectedChoice, setQAnswer)},
				Choices: component.Choices[string]{Options: opts},
			})
		} else {
			submitQ := func(val string) {
				if p.H.OnAnswerQ != nil {
					p.H.OnAnswerQ(item.SessionID, qb.GetId(), q.GetId(), []string{strings.TrimSpace(val)})
				}
				setQAnswer("")
				if si+1 < len(qs) {
					setQStep(si + 1)
				} else {
					setQStep(0)
				}
			}
			control = component.Input(component.InputProps{
				TextField: component.TextField{
					Field:       component.Field[string]{Props: component.Props{Width: style.Full}, Value: state.Bind(qAnswer, setQAnswer)},
					Placeholder: "Type your answer...",
					OnSubmit:    submitQ,
				},
				Mask: mask,
			})
		}
		qHead := "? Question"
		if len(qs) > 1 {
			qHead = fmt.Sprintf("? Question %d of %d", si+1, len(qs))
		}
		qHeadRow := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.Text(qHead, style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			pager,
		)
		qText := component.Text(q.GetText(), style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord})
		qActions := component.Row(component.Props{Gap: btnGap, AlignItems: style.Center},
			btn("q-submit", "Submit", style.Primary, true, func() {
				val := strings.TrimSpace(selectedChoice)
				if p.H.OnAnswerQ != nil {
					p.H.OnAnswerQ(item.SessionID, qb.GetId(), q.GetId(), []string{val})
				}
				setQAnswer("")
				if si+1 < len(qs) {
					setQStep(si + 1)
				} else {
					setQStep(0)
				}
			}),
			btn("q-dismiss", "Dismiss", style.Neutral, false, func() {
				if p.H.OnDismissQ != nil {
					p.H.OnDismissQ(item.SessionID, qb.GetId())
				}
			}),
		)
		if len(q.GetChoices()) > 0 {
			if compact {
				return kit.TintPanel(t, style.Primary, 2, 1, qHeadRow, qText, control, qActions)
			}
			return kit.TintPanel(t, style.Primary, 2, 0,
				component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, qHeadRow, qText, control),
				qActions,
			)
		}
		return kit.TintPanel(t, style.Primary, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, qHeadRow, qText),
			control,
			qActions,
		)

	case rt.PromptSudo:
		s := item.Sudo
		head := "▲ SUDO PASSWORD"
		if s.GetAgain() {
			head = "▲ SUDO PASSWORD (previous password rejected)"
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
					Field:       component.Field[string]{Props: component.Props{Width: style.Full}, Value: state.Bind(secretVal, setSecretVal)},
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
			component.Row(component.Props{Gap: btnGap},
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
					component.Text("▲ ONE-TIME CODE · "+cd.GetSite(), style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
					pager,
				),
				kit.TextOrNil(cd.GetHint(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field:       component.Field[string]{Props: component.Props{Width: style.Cells(28)}, Value: state.Bind(secretVal, setSecretVal)},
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
			component.Row(component.Props{Gap: btnGap},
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
					component.Text("▲ SECRET · "+sc.GetSkill()+" ("+sc.GetVariable()+")", style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
					pager,
				),
				kit.TextOrNil(sc.GetPrompt(), style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
			),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field:       component.Field[string]{Props: component.Props{Width: style.Full}, Value: state.Bind(secretVal, setSecretVal)},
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
			component.Row(component.Props{Gap: btnGap},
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
		op := item.Connection
		var rows []element.Node
		for _, tgt := range op.GetTargets() {
			rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, Gap: 2},
				component.Text(tgt.GetName(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
				component.Text(tgt.GetState(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			))
		}
		mcpHead := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.Text("▲ MCP CONNECTIONS · "+op.GetAction(), style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
			pager,
		)
		mcpTargets := component.Col(component.Props{Width: style.Full, Gap: 1}, rows...)
		mcpActions := component.Row(component.Props{Gap: btnGap},
			btn("mcp-approve", "Approve", style.Primary, true, func() {
				if p.H.OnRespondMCP != nil {
					p.H.OnRespondMCP(op.GetId(), op.GetSession(), true)
				}
			}),
			btn("mcp-cancel", "Cancel", style.Neutral, false, func() {
				if p.H.OnRespondMCP != nil {
					p.H.OnRespondMCP(op.GetId(), op.GetSession(), false)
				}
			}),
		)
		if compact {
			return kit.TintPanel(t, style.Primary, 2, 1, mcpHead, mcpTargets, mcpActions)
		}
		return kit.TintPanel(t, style.Primary, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, mcpHead, mcpTargets),
			mcpActions,
		)
	}
	return nil
})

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

func toneColor(t style.Theme, tone style.Tone) style.Color {
	switch tone {
	case style.Primary:
		return t.Primary
	case style.Danger:
		return theme.Crimson(t)
	case style.Warning:
		return t.Warning
	case style.Success:
		return t.Success
	default:
		return t.FG
	}
}
