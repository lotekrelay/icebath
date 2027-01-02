package views

import (
	"context"
	"fmt"
	"strings"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// secConfirmAction configures a reusable confirmation modal in SecurityView.
type secConfirmAction struct {
	ID      string
	Title   string
	Message string
	Detail  string
	Label   string
	Tone    style.Tone
	Run     func()
}

func secApprovalModeLabel(mode string, resp *approvalsv1.ListResponse) string {
	for _, ch := range resp.GetSessionChoices() {
		if ch.GetValue() == mode && strings.TrimSpace(ch.GetTitle()) != "" {
			return strings.TrimSpace(ch.GetTitle())
		}
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "manual", "always":
		return "Always"
	case "smart":
		return "Smart"
	case "off", "never":
		return "Never"
	default:
		return mode
	}
}

// renderSessionApproval renders the open session's own approval mode (ApprovalsService.Skip).
func renderSessionApproval(
	t style.Theme,
	p SecurityViewProps,
	sess *approvalsv1.ListResponse,
	launched bool,
	onConfirm func(*secConfirmAction),
	reload func(),
) element.Node {
	svcs := p.Runtime.Services()
	sid := p.Runtime.ActiveSessionID()
	if svcs == nil || svcs.Approvals == nil || sid == "" || sess == nil {
		return nil
	}
	if launched || len(sess.GetSessionChoices()) == 0 {
		if launched {
			return kit.SettingRow(t, "Current session", "bypassed", "ICEBATH_YOLO_MODE bypasses session approval modes.", nil, false)
		}
		return nil
	}
	var opts []component.Choice[string]
	for _, ch := range sess.GetSessionChoices() {
		lbl := ch.GetTitle()
		if lbl == "" {
			lbl = ch.GetValue()
		}
		opts = append(opts, component.Choice[string]{Item: component.Item{ID: "appr-session-" + ch.GetValue(), Label: lbl}, Value: ch.GetValue()})
	}
	meta := ""
	if sess.GetSkipped() {
		meta = "prompts skipped"
	}
	desc := "Overrides the approval mode for the open session."
	if title := strings.TrimSpace(p.Runtime.SessionStore.Get().Title); title != "" {
		desc = "Overrides the approval mode for " + title + "."
	}
	applySkip := func(mode string) {
		modeLbl := secApprovalModeLabel(mode, sess)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			_, err := svcs.Approvals.Skip(bg, &approvalsv1.SkipRequest{Session: sid, Mode: mode})
			if p.OnNotice != nil {
				if err != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else {
					p.OnNotice("Session approval mode: " + modeLbl)
				}
			}
			reload()
		}()
	}
	control := kit.MarkTall(component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{ID: "appr-session-mode", Width: style.Cells(26)},
			Value: state.Bind(sess.GetSessionMode(), func(mode string) {
				if mode == "off" && onConfirm != nil {
					onConfirm(&secConfirmAction{
						ID:      "appr-session-off-confirm",
						Title:   "Disable approvals for this session?",
						Message: "Commands in this session will run without asking for confirmation.",
						Label:   "Disable approvals",
						Tone:    style.Danger,
						Run:     func() { applySkip(mode) },
					})
					return
				}
				applySkip(mode)
			}),
		},
		Choices: component.Choices[string]{Options: opts},
	}))
	return kit.SettingRow(t, "Current session", meta, desc, control, false)
}

// renderApprovalSuggestions renders allowlist proposals mined from approval history (ApprovalsService.Suggest).
func renderApprovalSuggestions(
	t style.Theme,
	resp *approvalsv1.SuggestResponse,
	kinds []*approvalsv1.Kind,
	daysInput, minCountInput string,
	setDays, setMinCount func(string),
	onRefresh func(),
	onAllow func(string),
	onDismiss func(),
) element.Node {
	if resp == nil {
		return nil
	}
	var rows []element.Node
	rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off},
		component.Text("Days:", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "appr-sug-days", Width: style.Cells(8)},
					Value: state.Bind(daysInput, setDays),
				},
				Placeholder: "90",
				OnSubmit:    func(string) { onRefresh() },
			},
		}),
		component.Text("Minimum approvals:", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "appr-sug-min", Width: style.Cells(8)},
					Value: state.Bind(minCountInput, setMinCount),
				},
				Placeholder: "2",
				OnSubmit:    func(string) { onRefresh() },
			},
		}),
		kit.SecondaryBtn("appr-sug-refresh", "Refresh", style.ToneAuto, onRefresh),
	))
	for i, pr := range resp.GetProposals() {
		pattern := pr.GetPattern()
		title := pattern
		for _, k := range kinds {
			if k.GetValue() == pattern && k.GetTitle() != "" {
				title = k.GetTitle()
			}
		}
		approvedTxt := "approved once"
		if pr.GetCount() != 1 {
			approvedTxt = fmt.Sprintf("approved %d times", pr.GetCount())
		}
		metaParts := []string{approvedTxt}
		if k := strings.TrimSpace(pr.GetKind()); k != "" {
			metaParts = append(metaParts, k)
		}
		if cls := pr.GetClasses(); len(cls) > 0 {
			metaParts = append(metaParts, strings.Join(cls, ", "))
		}
		rows = append(rows, kit.ListRow(t, title, strings.Join(metaParts, " · "), strings.Join(pr.GetExamples(), " · "),
			kit.SecondaryBtn(fmt.Sprintf("appr-sug-allow-%d", i), "Allow", style.Primary, func() { onAllow(pattern) }),
		))
	}
	if len(resp.GetProposals()) == 0 {
		rows = append(rows, component.Text("No suggested rules yet.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	return kit.GroupCard(t, "Suggestions", "", kit.SecondaryBtn("appr-sug-dismiss", "Dismiss", style.ToneAuto, onDismiss), rows...)
}

// approvalEditProps configures the allowlist pattern editor.
type approvalEditProps struct {
	Runtime   *rt.Runtime
	Pattern   string
	OnConfirm func(*secConfirmAction)
	OnClose   func()
	OnSaved   func()
	OnNotice  func(string)
}

// approvalEditDialog replaces one allowlist entry (ApprovalsService.Change).
var approvalEditDialog = component.New(func(c *state.Ctx, p approvalEditProps) element.Node {
	t := state.Use(c, app.Theme)
	pattern, setPattern := state.UseState(c, p.Pattern)
	busy, setBusy := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		setPattern(p.Pattern)
		setErrText("")
		setBusy(false)
		return nil
	}, state.On(p.Pattern))

	applyChange := func(next string) {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Approvals == nil {
			return
		}
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			if _, err := svcs.Approvals.Change(bg, &approvalsv1.ChangeRequest{Old: p.Pattern, New: next}); err != nil {
				setBusy(false)
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setBusy(false)
			p.OnClose()
			if p.OnNotice != nil {
				p.OnNotice("Allowlisted " + next)
			}
			p.OnSaved()
		}()
	}

	submit := func() {
		svcs := p.Runtime.Services()
		next := strings.TrimSpace(pattern)
		if busy || svcs == nil || svcs.Approvals == nil {
			return
		}
		if next == "" {
			setErrText("Pattern is required.")
			return
		}
		if next == p.Pattern {
			p.OnClose()
			return
		}
		setErrText("")
		if p.OnConfirm != nil {
			// Keep the edit dialog mounted beneath the confirmation so Cancel returns to the user's draft.
			p.OnConfirm(&secConfirmAction{
				ID:      "appr-change-confirm",
				Title:   "Update allowlist rule?",
				Message: fmt.Sprintf("Commands matching %q will run without asking for confirmation in this profile.", next),
				Label:   "Update rule",
				Tone:    style.Danger,
				Run: func() {
					p.OnClose()
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						if _, err := svcs.Approvals.Change(bg, &approvalsv1.ChangeRequest{Old: p.Pattern, New: next}); err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						if p.OnNotice != nil {
							p.OnNotice("Allowlisted " + next)
						}
						p.OnSaved()
					}()
				},
			})
			return
		}
		applyChange(next)
	}

	body := []element.Node{
		secTextArea(t, secInputProps{
			ID: "appr-edit-input", Label: "Command or pattern", Focus: true, Value: pattern,
			Set: func(v string) { setErrText(""); setPattern(v) }, Submit: submit,
		}, 4),
	}
	saveLbl := "Save"
	if busy {
		saveLbl = "Saving..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "appr-edit-dialog",
		Key:      "appr-edit-" + p.Pattern,
		Title:    "Edit pattern",
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("appr-edit-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("appr-edit-save", saveLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, append(body, secErrorPanel(t, errText))...))
})

// approvalDenyEditProps configures the blocked-command rule editor (approvals.deny).
type approvalDenyEditProps struct {
	Pattern string
	OnSave  func(oldPat, newPat string)
	OnClose func()
}

var approvalDenyEditDialog = component.New(func(c *state.Ctx, p approvalDenyEditProps) element.Node {
	t := state.Use(c, app.Theme)
	pattern, setPattern := state.UseState(c, p.Pattern)
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		setPattern(p.Pattern)
		setErrText("")
		return nil
	}, state.On(p.Pattern))

	submit := func() {
		next := strings.TrimSpace(pattern)
		if next == "" {
			setErrText("Pattern is required.")
			return
		}
		if next == p.Pattern {
			p.OnClose()
			return
		}
		if p.OnSave != nil {
			p.OnSave(p.Pattern, next)
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "appr-deny-edit-dialog",
		Key:      "appr-deny-edit-" + p.Pattern,
		Title:    "Edit blocked command",
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("appr-deny-edit-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("appr-deny-edit-save", "Save", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1},
		secTextArea(t, secInputProps{
			ID: "appr-deny-edit-input", Label: "Blocked command or pattern", Focus: true, Value: pattern,
			Set: func(v string) { setErrText(""); setPattern(v) }, Submit: submit,
		}, 4),
		secErrorPanel(t, errText),
	))
})
