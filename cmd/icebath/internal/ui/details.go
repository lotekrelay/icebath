package ui

import (
	"cmp"
	"fmt"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// detailsProps are the inputs for drawing the session's details.
type detailsProps struct {
	app    *core.App
	router *router
	shown  core.Shown
	// facts shows the session's tasks, agents and numbers under the widgets, which a window that only shows widgets leaves out
	facts bool
}

// details draws what happens in the session beside its conversation: the widgets the window shows, the agent's task list, the
// agents it started, its goal, its background work, and the session's numbers.
var details = m.Component(func(c *m.Ctx, p detailsProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	widgets := m.UseStore(c, p.app.Widgets)
	parts := make([]m.Node, 0, 8)
	for _, shown := range widgets.Open {
		if !shown.Modal() {
			parts = append(parts, ambient(ambientProps{app: p.app, shown: shown, cols: detailsWidth - 4}).Key("widget:"+widgetID(shown.Key)))
		}
	}
	if t := p.shown.T; t != nil && p.facts {
		if todos := t.Todos().GetTodos(); len(todos) > 0 {
			parts = append(parts, section(th, w.T("Tasks"), nil, todoRows(th, todos)...))
		}
		if agents := t.Subagents(); len(agents) > 0 {
			parts = append(parts, section(th, w.T("Agents"), func() { p.router.open("agents", "") }, agentRows(th, w, agents)...))
		}
		if goal := t.Control().GetGoal(); goal.GetText() != "" {
			note := goal.GetStatus()
			if limit := goal.GetMaxTurns(); limit > 0 {
				note = strings.TrimSpace(note + "  " + w.T("%d of %d turns", goal.GetTurnsUsed(), limit))
			}
			parts = append(parts, section(th, w.T("Goal"), func() { p.router.open("goals", "") },
				m.Text(kit.Clean(goal.GetText()), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
				m.Text(note, kit.Line().FGColor(th.FGSecondary))))
		}
		state := t.State()
		if count := int(state.GetBackground()); count > 0 {
			parts = append(parts, section(th, w.T("Background"), func() { p.router.open("processes", "") },
				m.Text(w.N(count, "%d process running", "%d processes running", count), kit.Line().FGColor(th.FG))))
		}
		if facts := sessionFacts(w, state); len(facts) > 0 {
			parts = append(parts, section(th, w.T("Session"), nil, kit.Facts(facts)))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, m.Text(w.T("Session tasks, agents, and background processes appear here."),
			m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	return m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusNone,
		Style: m.NewStyle().W(detailsWidth).Fixed().HPct(100).Col()},
		m.ScrollView(m.ScrollViewProps{ID: "details", Style: kit.Fill()},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).PadXY(2, 1).GapAll(1)}, parts...)))
})

// section draws one part of the session's details under its heading. A part that opens a view shows a mark after its heading, and
// opens the view with a click.
func section(th m.Theme, title string, open func(), rows ...m.Node) m.Node {
	head := []m.Node{m.Text(title, kit.Line().FGColor(kit.Faint(th)).Flex(1).MinW(0))}
	props := m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed()}
	if open != nil {
		head = append(head, m.Text("›", m.NewStyle().FGColor(kit.Faint(th)).W(1).Fixed()))
		props.Style = props.Style.CursorShape(m.MouseShapePointer)
		props.OnClick = func(*m.MouseEvent) { open() }
	}
	return m.Col(m.Props{Key: title, Style: m.NewStyle().WPct(100)}, append([]m.Node{m.Row(props, head...)}, rows...)...)
}

// todoRows draws the agent's task list, each task under the one it belongs to.
func todoRows(th m.Theme, todos []*agentv1.Todo) []m.Node {
	depth := map[string]int{}
	for _, todo := range todos {
		if parent, ok := depth[todo.GetParent()]; ok && todo.GetParent() != "" {
			depth[todo.GetId()] = min(parent+1, 4)
		} else {
			depth[todo.GetId()] = 0
		}
	}
	rows := make([]m.Node, 0, len(todos))
	for n, todo := range todos {
		mark, ink, text := "○", th.FGSecondary, th.FG
		switch todo.GetStatus() {
		case "in_progress":
			mark, ink, text = "◐", th.Primary, th.FGHighlight
		case "completed":
			mark, ink, text = "●", th.Success, th.FGSecondary
		case "cancelled":
			mark, ink, text = "×", kit.Faint(th), kit.Faint(th)
		}
		rows = append(rows, m.Row(m.Props{Key: fmt.Sprint(todo.GetId(), n), Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 0, 0, 2*depth[todo.GetId()])},
			m.Text(mark, m.NewStyle().FGColor(ink).W(1).Fixed()),
			m.Text(kit.Clean(todo.GetContent()), m.NewStyle().FGColor(text).WrapMode(m.WrapWord).Flex(1).MinW(0)),
		))
	}
	return rows
}

// agentRows draws the agents the session started, each with a line that says what it does right now.
func agentRows(th m.Theme, w *lang.Language, agents []*agentv1.Subagent) []m.Node {
	rows := make([]m.Node, 0, len(agents))
	for n, agent := range agents {
		does := kit.OneLine(cmp.Or(agent.GetPreview(), agent.GetTool(), agent.GetSummary(), agent.GetStatus()))
		var mark m.Node
		switch agent.GetStatus() {
		case "running", "queued", "":
			mark = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Style: m.NewStyle().W(1).Fixed()})
		case "failed", "error":
			mark = kit.Dot(th, core.ToneError)
		default:
			mark = kit.Dot(th, core.ToneGood)
		}
		rows = append(rows, m.Col(m.Props{Key: fmt.Sprint(agent.GetId(), n), Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2*min(int(agent.GetDepth()), 4))},
			m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
				mark, m.Text(kit.OneLine(cmp.Or(agent.GetGoal(), agent.GetRole(), w.T("Agent"))), kit.Line().FGColor(th.FG).Flex(1).MinW(0))),
			m.Text(does, kit.Line().FGColor(th.FGSecondary).PadTRBL(0, 0, 0, 2)),
		))
	}
	return rows
}

// sessionFacts returns the key stats for a session: model, context usage, cost, and approval mode.
func sessionFacts(w *lang.Language, state *agentv1.State) []kit.Fact {
	if state == nil {
		return nil
	}
	facts := []kit.Fact{
		{Name: w.T("Model"), Value: shortModel(state.GetModel())},
		{Name: w.T("Provider"), Value: cmp.Or(state.GetProviderTitle(), state.GetProvider())},
		{Name: w.T("Account"), Value: state.GetAccount()},
		{Name: w.T("Effort"), Value: state.GetReasoningEffort()},
		{Name: w.T("Speed"), Value: state.GetSpeed()},
	}
	if limit := state.GetContextMax(); limit > 0 {
		facts = append(facts, kit.Fact{Name: w.T("Context"), Value: w.T("%s of %s", kit.Short(state.GetContextUsed()), kit.Short(limit))})
	}
	if times := state.GetCompressions(); times > 0 {
		facts = append(facts, kit.Fact{Name: w.T("Summarized"), Value: w.N(int(times), "%d time", "%d times", times)})
	}
	facts = append(facts, kit.Fact{Name: w.T("Cost"), Value: kit.Cost(state.GetCost())})
	if state.GetYolo() {
		facts = append(facts, kit.Fact{Name: w.T("Approvals"), Value: w.T("off"), Tone: core.ToneWarn})
	} else {
		facts = append(facts, kit.Fact{Name: w.T("Approvals"), Value: state.GetApprovalMode()})
	}
	return facts
}
