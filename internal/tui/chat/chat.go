package chat

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Conversation shows the session's transcript, and below it the session's current activity and the agent's task list.
func Conversation(ctrl *Controller) element.Node {
	return conversation(ctrl)
}

var conversation = component.New(func(c *state.Ctx, ctrl *Controller) element.Node {
	state.Use(c, ctrl.rev)
	id, _ := ctrl.Session()
	size, setSize := state.UseState(c, style.Size{})
	// The server gets the space available for command output after the size has settled for a moment, and again for each session
	// that the window opens.
	settled := state.UseDebounce(c, size, 400*time.Millisecond)
	state.UseEffect(c, func() state.Cleanup {
		// A result has a margin around it and a line on its left.
		ctrl.Resize(settled.W-6, settled.H)
		return nil
	}, state.On(settled, id))
	return component.Col(component.Props{Style: kit.Fill, OnLayout: func(l element.Layout) {
		if got := l.Content.Size; got != size && got.W > 0 && got.H > 0 {
			setSize(got)
		}
	}},
		transcript(transcriptProps{ctrl: ctrl}),
		working(ctrl),
	)
})

// Composer is the message field.
func Composer(ctrl *Controller) element.Node {
	return composer(composerProps{ctrl: ctrl})
}

// Status is a line about the session: its model, context usage, cost and working folder.
func Status(ctrl *Controller) element.Node {
	return status(ctrl)
}

// working shows the session's current activity: a reply, a summary, subagents, queued messages, and the agent's task list.
var working = component.New(func(c *state.Ctx, ctrl *Controller) element.Node {
	theme := state.Use(c, app.Theme)
	state.Use(c, ctrl.rev)
	sending := state.Use(c, ctrl.sending)
	t := ctrl.Transcript()
	var rows []element.Node
	if todos := t.Todos().GetTodos(); len(todos) > 0 && unfinished(todos) {
		rows = append(rows, tasks(theme, todos))
	}
	var doing []string
	switch {
	case t.Activity() != "":
		doing = append(doing, t.Activity())
	case t.Busy():
		doing = append(doing, kit.T("The agent is replying"))
	case sending > 0:
		doing = append(doing, kit.T("Sending"))
	}
	if step := t.Mixture(); step != nil && step.GetLabel() != "" {
		doing = append(doing, step.GetLabel())
	}
	running := 0
	for _, sub := range t.Subagents() {
		if sub.GetStatus() == "running" || sub.GetStatus() == "queued" {
			running++
		}
	}
	if running > 0 {
		doing = append(doing, kit.N(running, "%d subagent running", "%d subagents running", running))
	}
	if n := len(t.Queue().GetMessages()); n > 0 {
		doing = append(doing, kit.N(n, "%d message waiting", "%d messages waiting", n))
	}
	if len(doing) > 0 {
		line := component.Spinner(component.SpinnerProps{Props: component.Props{Label: strings.Join(doing, "  ·  ")}})
		if !t.Busy() && sending == 0 && t.Activity() == "" {
			line = component.Text(strings.Join(doing, "  ·  "), style.Style{Ink: style.Ink{FG: theme.FGSecondary}})
		}
		rows = append(rows, component.Row(component.Props{Padding: style.XY(2, 0), Gap: 2, FlexShrink: style.Off},
			line, component.Spacer(), hint(theme, t.Busy())))
	}
	if len(rows) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, rows...)
})

// hint shows how to stop the reply.
func hint(theme style.Theme, busy bool) element.Node {
	if !busy {
		return nil
	}
	return component.Text(kit.T("Ctrl+C stops"), style.Style{Ink: style.Ink{FG: theme.FGDisabled}, FlexShrink: style.Off})
}

// unfinished reports whether a task list has unfinished tasks.
func unfinished(todos []*agentv1.Todo) bool {
	for _, todo := range todos {
		if todo.GetStatus() != "completed" && todo.GetStatus() != "cancelled" {
			return true
		}
	}
	return false
}

// tasks draws the agent's task list with finished, current and remaining tasks, limited to a few rows.
func tasks(theme style.Theme, todos []*agentv1.Todo) element.Node {
	const most = 6
	first := 0
	for i, todo := range todos {
		if todo.GetStatus() == "in_progress" {
			first = max(0, min(i-1, len(todos)-most))
			break
		}
	}
	rows := make([]element.Node, 0, most+1)
	for i := first; i < len(todos) && i < first+most; i++ {
		todo := todos[i]
		mark, ink := "☐", style.Ink{}
		switch todo.GetStatus() {
		case "completed":
			mark, ink = "✓", style.Ink{FG: theme.FGDisabled, Attrs: style.Strikethrough}
		case "in_progress":
			mark, ink = "▶", style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}
		case "cancelled":
			mark, ink = "✗", style.Ink{FG: theme.FGDisabled}
		}
		indent := ""
		if todo.GetParent() != "" {
			indent = "  "
		}
		rows = append(rows, component.RichText(component.Props{TextWrap: style.WrapTruncate},
			text.Span{Text: indent + mark + " ", Ink: style.Ink{FG: theme.Primary}},
			text.Span{Text: todo.GetContent(), Ink: ink}))
	}
	if rest := len(todos) - first - most; rest > 0 {
		rows = append(rows, component.Text(kit.N(rest, "+%d more task", "+%d more tasks", rest),
			style.Style{Ink: style.Ink{FG: theme.FGDisabled}}))
	}
	return component.Col(component.Props{Padding: style.XY(2, 0), FlexShrink: style.Off}, rows...)
}

// status draws the line about the session.
var status = component.New(func(c *state.Ctx, ctrl *Controller) element.Node {
	theme := state.Use(c, app.Theme)
	state.Use(c, ctrl.rev)
	t := ctrl.Transcript()
	now := t.State()
	quiet, strong, faint := style.Ink{FG: theme.FGSecondary}, style.Ink{FG: theme.FGHighlight}, style.Ink{FG: theme.Border}
	var spans []text.Span
	add := func(ink style.Ink, said string) {
		if said == "" {
			return
		}
		if len(spans) > 0 {
			spans = append(spans, text.Span{Text: "  ·  ", Ink: faint})
		}
		spans = append(spans, text.Span{Text: said, Ink: ink})
	}
	id, _ := ctrl.Session()
	if kit.UseYolo(c) {
		add(style.Ink{FG: theme.Danger}, kit.T("new sessions: approvals off"))
	}
	if id == "" {
		add(quiet, kit.T("No session yet"))
		if now := state.Use(c, ctrl.standing); now.Known && now.Ready {
			add(quiet, now.Model)
		} else if now.Known {
			add(style.Ink{FG: theme.Warning}, kit.T("No model is ready"))
		}
		add(quiet, short(ctrl.env.Folder))
		return component.RichText(component.Props{Padding: style.XY(2, 0), TextWrap: style.WrapTruncate, FlexShrink: style.Off}, spans...)
	}
	model := now.GetModel()
	if title := now.GetProviderTitle(); title != "" && model != "" {
		model = title + " " + model
	}
	add(strong, kit.Or(model, kit.T("No model")))
	add(quiet, now.GetReasoningEffort())
	if now.GetSpeed() != "" && now.GetSpeed() != "normal" {
		add(quiet, now.GetSpeed())
	}
	if most := now.GetContextMax(); most > 0 {
		share := 100 * float64(now.GetContextUsed()) / float64(most)
		ink := quiet
		switch {
		case share >= 90:
			ink = style.Ink{FG: theme.Danger}
		case share >= 70:
			ink = style.Ink{FG: theme.Warning}
		}
		add(ink, kit.T("context %s%%", fmt.Sprintf("%.0f", share)))
	}
	if cost := now.GetCost(); cost > 0 {
		add(quiet, fmt.Sprintf("$%.2f", cost))
	}
	switch {
	case now.GetYolo():
		add(style.Ink{FG: theme.Warning}, kit.T("approvals off"))
	case now.GetApprovalMode() != "":
		add(quiet, kit.T("approvals %s", now.GetApprovalMode()))
	}
	if goal := now.GetGoal(); goal != nil && goal.GetText() != "" {
		add(style.Ink{FG: theme.Primary}, kit.T("goal %s", goal.GetStatus()))
	}
	if n := now.GetBackground(); n > 0 {
		add(quiet, kit.N(n, "%d background command", "%d background commands", n))
	}
	if !now.GetMine() && now.GetHolder() != "" {
		add(style.Ink{FG: theme.Warning}, kit.T("held by %s", now.GetHolder()))
	}
	add(quiet, short(kit.Or(now.GetDirectory(), ctrl.env.Folder)))
	return component.RichText(component.Props{Padding: style.XY(2, 0), TextWrap: style.WrapTruncate, FlexShrink: style.Off}, spans...)
})

// short shortens a folder path to its last two names.
func short(folder string) string {
	if folder == "" {
		return ""
	}
	parent, name := filepath.Split(filepath.Clean(folder))
	if above := filepath.Base(filepath.Clean(parent)); above != "" && above != "." && above != string(filepath.Separator) {
		return above + string(filepath.Separator) + name
	}
	return folder
}
