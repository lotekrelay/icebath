package engines

import (
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// ActivityDialogProps configures the unified live Activity dialog consolidating
// running sessions, subagents, interactive processes, quick shell execution, and background jobs.
type ActivityDialogProps struct {
	Runtime       *rt.Runtime
	InitialTab    string // "running", "processes", "jobs"
	OnClose       func()
	OnNotice      func(string)
	OnOpenSession func(id string)
	OnOpenShell   func()
	OnOpenTrees   func()
	OnOpenAgents  func()
}

// ActivityDialog presents all live execution surfaces in one tabbed operational drawer/modal.
var ActivityDialog = component.New(func(c *state.Ctx, p ActivityDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)

	initTab := p.InitialTab
	if initTab == "" {
		initTab = "running"
	}
	tab, setTab := state.UseState(c, initTab)

	state.UseEffect(c, func() state.Cleanup {
		go p.Runtime.RefreshRoster()
		return nil
	}, state.On(p.Runtime, tab))

	rows := runningRows(shell.Live, shell.Roster)

	subHeader := kit.SegmentedBar("activity-tab", []kit.SegmentOption{
		{Label: "Running", Value: "running"},
		{Label: "Processes", Value: "processes"},
		{Label: "Jobs", Value: "jobs"},
	}, tab, setTab)

	var body element.Node
	switch tab {
	case "processes":
		body = ProcessesPanel(ProcessesPanelProps{
			Runtime:  p.Runtime,
			OnNotice: p.OnNotice,
		})
	case "jobs":
		body = JobsPanel(JobsPanelProps{
			Runtime:    p.Runtime,
			Title:      "Background jobs",
			EmptyTitle: "No background jobs",
			EmptyHint:  "Downloads, batches, and dataset jobs run here.",
			OnNotice:   p.OnNotice,
		})
	default:
		var nodes []element.Node
		for _, r := range rows {
			row := r
			var meta []string
			dot := t.Primary
			switch {
			case row.Live.GetWaiting():
				dot = t.Warning
				meta = append(meta, waitingLabel(row.Live.GetWaitingOn()))
			case row.Live.GetBusy():
				meta = append(meta, "replying")
				if act := strings.TrimSpace(row.Live.GetActivity()); act != "" {
					meta = append(meta, act)
				}
			}
			if row.Subagents > 0 {
				meta = append(meta, kit.Plural(int(row.Subagents), "subagent", "subagents"))
			}
			if row.Background > 0 {
				meta = append(meta, kit.Plural(int(row.Background), "process", "processes"))
			}
			var goals []string
			for _, task := range row.Tasks {
				if g := strings.TrimSpace(task.GetGoal()); g != "" {
					goals = append(goals, g)
				}
			}
			var right []element.Node
			if row.ID == sess.SessionID {
				right = append(right, component.Text("Open now", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}))
			} else {
				right = append(right, kit.SecondaryBtn("running-open-"+row.ID, "Open", style.Primary, func() {
					if p.OnClose != nil {
						p.OnClose()
					}
					if p.OnOpenSession != nil {
						p.OnOpenSession(row.ID)
					}
				}))
			}
			nodes = append(nodes, kit.DotListRow(t, dot, row.Title, strings.Join(meta, " · "), strings.Join(goals, " · "), right...))
		}
		if len(nodes) == 0 {
			body = kit.EmptyState(t, "Nothing running right now", "Active chats, subagents, and background tasks show up here.", nil)
		} else {
			body = kit.GroupCard(t, "", "", nil, nodes...)
		}
	}

	var leftActions []element.Node
	if p.OnOpenAgents != nil && sess.SessionID != "" {
		leftActions = append(leftActions, kit.SecondaryBtn("act-subagents", "Subagents", style.ToneAuto, func() {
			if p.OnClose != nil {
				p.OnClose()
			}
			p.OnOpenAgents()
		}))
	}
	if p.OnOpenTrees != nil {
		leftActions = append(leftActions, kit.SecondaryBtn("act-trees", "Compare runs", style.ToneAuto, func() {
			if p.OnClose != nil {
				p.OnClose()
			}
			p.OnOpenTrees()
		}))
	}
	if p.OnOpenShell != nil {
		leftActions = append(leftActions, kit.SecondaryBtn("act-shell", "Run shell (!)", style.ToneAuto, func() {
			if p.OnClose != nil {
				p.OnClose()
			}
			p.OnOpenShell()
		}))
	}
	var footLeft element.Node
	if len(leftActions) > 0 {
		footLeft = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexWrap: style.On}, leftActions...)
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "activity-dialog",
		Title:      "Activity",
		SubHeader:  subHeader,
		MaxWidth:   88,
		OnClose:    p.OnClose,
		FooterLeft: footLeft,
		Actions:    []element.Node{kit.SecondaryBtn("activity-close", "Close", style.ToneAuto, p.OnClose)},
	}, body)
})
