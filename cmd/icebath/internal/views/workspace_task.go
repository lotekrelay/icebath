package views

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
)

// workspaceTaskLines is how many lines a task dialog keeps to show.
const workspaceTaskLines = 400

// workspaceTaskProps configure a task dialog that answers the shown session's approvals.
type workspaceTaskProps struct {
	// title says what the task does, in the window's language
	title string
	// run does the task. It passes each line the server sends to tell, and returns what the task said at its end
	run func(ctx context.Context, conn core.Conn, tell func(line string)) (string, error)
	// done hears that the task ended well, before the user closes the dialog
	done func()
	// close closes the dialog. Closing it while the task runs stops the task
	close func()
}

// workspaceTask runs a task on the server and shows each line it tells, then how it ended. While the task runs it also shows the
// approval prompts the shown session waits for, so a command the task runs through the session's approvals is allowed or denied right
// in the dialog, with the conversation and its prompts hidden behind the view.
var workspaceTask = m.Component(func(c *m.Ctx, p workspaceTaskProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	lines, setLines := m.UseUpdater(c, []string(nil))
	state, setState := m.UseState(c, 0)
	said, setSaid := m.UseState(c, "")
	approvals := m.UseStoreSelectWithEqual(c, app.Shown, func(s core.Shown) []*agentv1.Approval {
		if s.T == nil {
			return nil
		}
		return s.T.Approvals()
	}, workspaceSameApprovals)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			conn, err := app.Conn()
			end := ""
			if err == nil {
				end, err = p.run(ctx, conn, func(line string) {
					parts := strings.Split(strings.TrimRight(line, "\n"), "\n")
					setLines(func(held []string) []string {
						next := append(make([]string, 0, len(held)+len(parts)), held...)
						for _, part := range parts {
							next = append(next, strings.TrimRight(part, "\r"))
						}
						if len(next) > workspaceTaskLines {
							next = next[len(next)-workspaceTaskLines:]
						}
						return next
					})
				})
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setSaid(app.Say(err))
				setState(2)
				return
			}
			setSaid(end)
			setState(1)
			if p.done != nil {
				p.done()
			}
		}()
		return cancel
	}, m.OnMount)

	var foot m.Node
	switch state {
	case 0:
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Working")}),
			m.Spacer(),
			m.Button(m.ButtonProps{ID: "workspace-task-stop", Label: w.T("Stop"), Variant: m.ButtonFlat, Role: m.RoleDanger, Compact: true,
				OnClick: p.close}))
	default:
		ink := th.Success
		if state == 2 {
			ink = th.Error
		}
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Text(cmp.Or(said, w.As("state", "Done")), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "workspace-task-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
				OnClick: p.close}))
	}
	wide := kit.DialogWidth(win.W, 100)
	title, heading := kit.Headed(th, p.title, wide)
	body := []m.Node{heading}
	// A silent task has no rows for lines, and the rows grow as lines arrive.
	if len(lines) > 0 {
		body = append(body, m.Stream(m.StreamProps{ID: "workspace-task-lines", Lines: lines, ANSI: true, SoftWrap: true,
			Style: m.NewStyle().WPct(100).H(max(1, min(len(lines), win.H-24)))}))
	}
	if state == 0 && len(approvals) > 0 {
		body = append(body, workspaceApproval(workspaceApprovalProps{approval: approvals[0], waiting: len(approvals)}).
			Key("approval:"+approvals[0].GetId()))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: title, Width: wide, OnClose: p.close, HideClose: true, Footer: foot},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, body...))
})

// workspaceSameApprovals reports whether two lists hold the same approval prompts, by their IDs.
func workspaceSameApprovals(a, b []*agentv1.Approval) bool {
	if len(a) != len(b) {
		return false
	}
	for n := range a {
		if a[n].GetId() != b[n].GetId() {
			return false
		}
	}
	return true
}

// workspaceApprovalProps configure an approval prompt inside a task dialog.
type workspaceApprovalProps struct {
	// approval is the prompt
	approval *agentv1.Approval
	// waiting counts the prompts that wait, including this one
	waiting int
}

// workspaceApproval draws one approval prompt the shown session waits for: what is asked, the change it makes to files, why it needs
// approval, and one button per choice the server offers.
var workspaceApproval = m.Component(func(c *m.Ctx, p workspaceApprovalProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	approval := p.approval
	answer := func(value string) {
		switch value {
		case "deny":
			app.Deny(approval.GetId(), "", false)
		case "session":
			app.Approve(approval.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION, false)
		case "always":
			app.Approve(approval.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS, false)
		default:
			app.Approve(approval.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE, false)
		}
	}
	head := []m.Node{m.Text(cmp.Or(approval.GetTitle(), w.T("Allow this?")), kit.Line().Bold().FGColor(th.Warning).Flex(1).MinW(0))}
	if p.waiting > 1 {
		head = append(head, m.Text(w.T("%d more waiting", p.waiting-1), kit.Line().FGColor(th.FGSecondary)))
	}
	rows := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)}, head...)}
	if command := strings.TrimSpace(approval.GetCommand()); command != "" {
		rows = append(rows, kit.Block(th, command))
	}
	for _, edit := range approval.GetEdits() {
		rows = append(rows, m.DiffView(m.DiffViewProps{Old: edit.GetBefore(), New: edit.GetAfter(), FileName: filepath.Base(edit.GetPath()),
			WordDiff: true, Style: m.NewStyle().WPct(100).MaxH(12)}))
	}
	if why := strings.TrimSpace(approval.GetReason()); why != "" {
		ink := th.FGSecondary
		if approval.GetSmartDenied() {
			ink = th.Error
		}
		rows = append(rows, m.Text(kit.Clean(why), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)))
	}
	type choice struct{ value, label string }
	choices := make([]choice, 0, len(approval.GetChoices())+2)
	for _, offered := range approval.GetChoices() {
		choices = append(choices, choice{value: offered.GetValue(), label: cmp.Or(offered.GetLabel(), offered.GetValue())})
	}
	if len(choices) == 0 {
		choices = append(choices, choice{value: "once", label: w.T("Allow once")}, choice{value: "deny", label: w.T("Deny")})
	}
	first := choices[0].value
	if approval.GetSmartDenied() {
		first = "deny"
	}
	buttons := make([]m.Node, 0, len(choices))
	for _, one := range choices {
		value := one.value
		variant, role := m.ButtonFlat, m.RoleDefault
		switch {
		case value == "deny":
			role = m.RoleDanger
		case value == first:
			variant, role = m.ButtonSolid, m.RolePrimary
		}
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "workspace-approval-" + value, Label: one.label, Variant: variant, Role: role,
			Compact: true, AutoFocus: value == first, OnClick: func() { answer(value) }}))
	}
	rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems().Align(m.AlignCenter)}, buttons...))
	return m.Surface(m.SurfaceProps{Elevation: 2, Rounded: m.RadiusMD, Role: m.RoleWarning, Tinted: true,
		Style: m.NewStyle().WPct(100).PadXY(2, 1).Col().GapAll(1)}, rows...)
})
