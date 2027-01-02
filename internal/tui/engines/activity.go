package engines

import (
	"fmt"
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
		{ID: "act-tab-running", Label: "Running", Value: "running"},
		{ID: "act-tab-processes", Label: "Processes", Value: "processes"},
		{ID: "act-tab-jobs", Label: "Jobs", Value: "jobs"},
		{ID: "act-tab-services", Label: "Services", Value: "services"},
		{ID: "act-tab-logs", Label: "Logs", Value: "logs"},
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
	case "services":
		body = ActivityServicesPanel(ActivityPanelProps{
			Runtime:  p.Runtime,
			OnNotice: p.OnNotice,
		})
	case "logs":
		body = ActivityLogsPanel(ActivityPanelProps{
			Runtime:  p.Runtime,
			OnNotice: p.OnNotice,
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

// ActivityOverviewPanelProps configures the inline Activity -> Overview canvas surface (TUI_SPEC.md Section 4).
type ActivityOverviewPanelProps struct {
	Runtime       *rt.Runtime
	OnNotice      func(string)
	OnOpenSession func(id string)
}

// ActivityOverviewPanel renders the 4 KPI tiles, live running sessions, background services, and jobs inline.
var ActivityOverviewPanel = component.New(func(c *state.Ctx, p ActivityOverviewPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	voice := state.Use(c, p.Runtime.Voice.Store)

	state.UseEffect(c, func() state.Cleanup {
		go p.Runtime.RefreshRoster()
		return nil
	}, state.On(p.Runtime, shell.Profile))

	rows := runningRows(shell.Live, shell.Roster)
	var subTotal, procTotal int32
	for _, r := range rows {
		subTotal += r.Subagents
		procTotal += r.Background
	}
	voiceStatus := "Idle"
	if voice.Active {
		voiceStatus = "Live"
	} else if voice.WakeArmed {
		voiceStatus = "Wake"
	}

	kpiTile := func(id, label, value string, accent style.Color) element.Node {
		return component.Col(component.Props{
			ID:        id,
			Material:  style.Panel,
			Elevation: 1,
			Border:    style.Border{Frame: style.FramePad},
			Padding:   style.XY(2, 0),
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Cells(16),
			Gap:       0,
		},
			component.Text(value, style.Style{FG: accent, Attrs: style.Bold, TextWrap: style.WrapNone}),
			component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}),
		)
	}

	kpiRow := component.Row(component.Props{
		ID:         "activity-kpis",
		Width:      style.Full,
		Gap:        1,
		FlexWrap:   style.On,
		FlexShrink: style.Off,
	},
		kpiTile("kpi-running", "Active sessions", fmt.Sprintf("%d", len(rows)), t.Primary),
		kpiTile("kpi-subagents", "Subagents", fmt.Sprintf("%d", subTotal), t.Primary),
		kpiTile("kpi-processes", "Processes", fmt.Sprintf("%d", procTotal), t.FGHighlight),
		kpiTile("kpi-voice", "Voice", voiceStatus, func() style.Color {
			if voice.Active {
				return t.Success
			}
			return t.FGSecondary
		}()),
	)

	var sessNodes []element.Node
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
		} else if p.OnOpenSession != nil {
			right = append(right, kit.SecondaryBtn("ov-open-"+row.ID, "Open", style.Primary, func() {
				p.OnOpenSession(row.ID)
			}))
		}
		sessNodes = append(sessNodes, kit.DotListRow(t, dot, row.Title, strings.Join(meta, " · "), strings.Join(goals, " · "), right...))
	}
	var runningCard element.Node
	if len(sessNodes) == 0 {
		runningCard = kit.EmptyState(t, "Nothing running right now", "Active chats, subagents, and background tasks show up here.", nil)
	} else {
		runningCard = kit.GroupCard(t, "Running sessions", fmt.Sprintf("%d active", len(sessNodes)), nil, sessNodes...)
	}

	return kit.KeyedScrollBody("activity-overview", false,
		component.Col(component.Props{Width: style.Full, Gap: 1, Padding: style.Edges{Left: 2, Right: 2, Top: 1, Bottom: 1}},
			kpiRow,
			runningCard,
			JobsPanel(JobsPanelProps{
				Runtime:    p.Runtime,
				Title:      "Background jobs",
				EmptyTitle: "No background jobs",
				EmptyHint:  "Downloads, batches, and dataset jobs run here.",
				OnNotice:   p.OnNotice,
			}),
			ActivityServicesPanel(ActivityPanelProps{
				Runtime:  p.Runtime,
				OnNotice: p.OnNotice,
			}),
		),
	)
})

// ActivitySubagentsPanelProps configures the inline Activity -> Subagents canvas surface (Live | Trees).
type ActivitySubagentsPanelProps struct {
	Runtime       *rt.Runtime
	OnNotice      func(string)
	OnOpenSession func(id string)
}

// ActivitySubagentsPanel renders Live subagents and saved spawn Trees inline inside the Activity canvas.
var ActivitySubagentsPanel = component.New(func(c *state.Ctx, p ActivitySubagentsPanelProps) element.Node {
	sess := state.Use(c, p.Runtime.SessionStore)
	tab, setTab := state.UseState(c, "live")

	tabs := kit.SegmentedBar("act-subagents-mode", []kit.SegmentOption{
		{ID: "act-sub-live", Label: "Live", Value: "live"},
		{ID: "act-sub-trees", Label: "Trees", Value: "trees"},
	}, tab, setTab)

	var body element.Node
	if tab == "trees" {
		body = TreesDialog(TreesDialogProps{
			Runtime:  p.Runtime,
			Embedded: true,
		})
	} else {
		body = SubagentsDialog(SubagentsDialogProps{
			Runtime:       p.Runtime,
			SessionID:     sess.SessionID,
			Embedded:      true,
			OnNotice:      p.OnNotice,
			OnOpenSession: p.OnOpenSession,
		})
	}

	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Gap:       1,
		Padding:   style.Edges{Left: 2, Right: 2, Top: 1},
	}, tabs, body)
})
