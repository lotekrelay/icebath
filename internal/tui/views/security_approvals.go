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

// renderSessionApproval renders the open session's own approval mode (ApprovalsService.Skip).
func renderSessionApproval(t style.Theme, p SecurityViewProps, sess *approvalsv1.ListResponse, reload func()) element.Node {
	svcs := p.Runtime.Services()
	sid := p.Runtime.ActiveSessionID()
	if svcs == nil || svcs.Approvals == nil || sid == "" || sess == nil || len(sess.GetSessionChoices()) == 0 {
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
	desc := "Overrides the approval mode for the open session."
	if title := strings.TrimSpace(p.Runtime.SessionStore.Get().Title); title != "" {
		desc = "Overrides the approval mode for " + title + "."
	}
	control := kit.MarkTall(component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{ID: "appr-session-mode", Width: style.Cells(26)},
			Value: state.Bind(sess.GetSessionMode(), func(mode string) {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Approvals.Skip(bg, &approvalsv1.SkipRequest{Session: sid, Mode: mode})
					if p.OnNotice != nil {
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else {
							p.OnNotice(resp.GetNote())
						}
					}
					reload()
				}()
			}),
		},
		Choices: component.Choices[string]{Options: opts},
	}))
	return kit.SettingRow(t, "Current session", "", desc, control, false)
}

// renderApprovalSuggestions renders allowlist proposals mined from approval history (ApprovalsService.Suggest).
func renderApprovalSuggestions(t style.Theme, resp *approvalsv1.SuggestResponse, kinds []*approvalsv1.Kind, onAllow func(string), onDismiss func()) element.Node {
	if resp == nil {
		return nil
	}
	var rows []element.Node
	for i, pr := range resp.GetProposals() {
		pattern := pr.GetPattern()
		title := pattern
		for _, k := range kinds {
			if k.GetValue() == pattern && k.GetTitle() != "" {
				title = k.GetTitle()
			}
		}
		rows = append(rows, kit.ListRow(t, title, fmt.Sprintf("approved %d times", pr.GetCount()), strings.Join(pr.GetExamples(), " · "),
			kit.SecondaryBtn(fmt.Sprintf("appr-sug-allow-%d", i), "Allow", style.Primary, func() { onAllow(pattern) }),
		))
	}
	if len(rows) == 0 {
		rows = append(rows, component.Text(
			fmt.Sprintf("No suggestions from the last %d days", resp.GetDays()),
			style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord},
		))
	}
	return kit.GroupCard(t, "Suggestions", "", kit.SecondaryBtn("appr-sug-dismiss", "Dismiss", style.ToneAuto, onDismiss), rows...)
}

// approvalEditProps configures the allowlist pattern editor.
type approvalEditProps struct {
	Runtime  *rt.Runtime
	Pattern  string
	OnClose  func()
	OnSaved  func()
	OnNotice func(string)
}

// approvalEditDialog replaces one allowlist entry (ApprovalsService.Change).
var approvalEditDialog = component.New(func(c *state.Ctx, p approvalEditProps) element.Node {
	t := state.Use(c, app.Theme)
	pattern, setPattern := state.UseState(c, p.Pattern)
	errText, setErrText := state.UseState(c, "")

	submit := func() {
		svcs := p.Runtime.Services()
		next := strings.TrimSpace(pattern)
		if svcs == nil || svcs.Approvals == nil {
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
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			if _, err := svcs.Approvals.Change(bg, &approvalsv1.ChangeRequest{Old: p.Pattern, New: next}); err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
			if p.OnNotice != nil {
				p.OnNotice("Allowlisted " + next)
			}
			p.OnSaved()
		}()
	}

	body := []element.Node{
		secInput(t, secInputProps{ID: "appr-edit-input", Label: "Command or pattern", Focus: true, Value: pattern, Set: setPattern, Submit: submit}),
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "appr-edit-dialog",
		Title:    "Edit pattern",
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("appr-edit-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("appr-edit-save", "Save", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, append(body, secErrorPanel(t, errText))...))
})
