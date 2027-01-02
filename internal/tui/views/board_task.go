package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// taskDialogTarget names the task dialog to open. Tab "bulk" opens the bulk edit dialog.
type taskDialogTarget struct {
	Board     string
	Task      string
	Tab       string
	Workspace string
}

var taskDialogTabs = []kit.SegmentOption{
	{Label: "Setup", Value: "setup"},
	{Label: "Links", Value: "links"},
	{Label: "Files", Value: "files"},
	{Label: "Worker", Value: "worker"},
	{Label: "Log", Value: "log"},
	{Label: "Context", Value: "context"},
	{Label: "Plan", Value: "plan"},
}

type taskDialogData struct {
	Rev         uint64
	Detail      *kanbanv1.TaskResponse
	Assignees   []*kanbanv1.Assignee
	Models      []component.Choice[string]
	Estimate    *kanbanv1.EstimateResponse
	Plan        *kanbanv1.PlanResponse
	Busy        string
	Note        string
	Err         string
	DetailError string
}

type taskConfirm struct {
	Title      string
	Message    string
	Label      string
	AsksReason bool
	Run        func(reason string)
}

type taskWorkspace struct {
	Kind   string
	Path   string
	Branch string
}

type boardTaskDetailsDraft struct {
	Title    string
	Body     string
	Priority string
	Writable string
	Result   string
	Summary  string
	Metadata string
}

// taskRunner runs one change to the task, shows its outcome in the dialog, and reloads the task.
type taskRunner func(busy string, limit time.Duration, fn func(context.Context, *rt.Services) (string, error))

// KanbanTaskDialogProps configures the task dialog opened from the Kanban inspector.
type KanbanTaskDialogProps struct {
	Runtime          *rt.Runtime
	Viewport         style.Size
	Board            string
	Task             string
	Tab              string
	InitialWorkspace string
	Tasks            []*kanbanv1.Row
	OnChange         func(*kanbanv1.TaskResponse)
	OnNavigate       func(nav.Route)
	OnClose          func()
}

// KanbanTaskDialog edits one task: setup & details, links, files, worker, log, context, and planning.
var KanbanTaskDialog = component.New(func(c *state.Ctx, p KanbanTaskDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(taskDialogData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	runMuRef := state.UseRef(c, &sync.Mutex{})
	runCancelRef := state.UseRef[context.CancelFunc](c, nil)
	aliveRef := state.UseRef(c, true)
	data := state.Use(c, storeRef.Current)

	state.UseEffect(c, func() state.Cleanup {
		aliveRef.Current = true
		return func() {
			aliveRef.Current = false
			if runCancelRef.Current != nil {
				runCancelRef.Current()
				runCancelRef.Current = nil
			}
		}
	}, state.OnMount)

	tab, setTab := state.UseState(c, cmp.Or(p.Tab, "setup"))
	confirm, setConfirm := state.UseState[*taskConfirm](c, nil)
	confirmReason, setConfirmReason := state.UseState(c, "")
	workspace, setWorkspace := state.UseState[*taskWorkspace](c, nil)
	detailsDraft, setDetailsDraft := state.UseState[*boardTaskDetailsDraft](c, nil)
	linkKind, setLinkKind := state.UseState(c, "parent")
	linkTask, setLinkTask := state.UseState(c, "")
	planTenant, setPlanTenant := state.UseState(c, "")
	planBg, setPlanBg := state.UseState(c, true)

	updateData := func(fn func(*taskDialogData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	loadDetail := func(ctx context.Context, svcs *rt.Services) {
		resp, err := svcs.Kanban.Task(ctx, &kanbanv1.TaskRequest{Board: p.Board, Id: p.Task})
		if ctx.Err() == context.Canceled || !aliveRef.Current {
			return
		}
		if err != nil {
			updateData(func(d *taskDialogData) { d.DetailError = rt.DescribeError(err).Message })
			return
		}
		updateData(func(d *taskDialogData) { d.Detail = resp; d.DetailError = "" })
		if p.OnChange != nil {
			p.OnChange(resp)
		}
	}

	var row *kanbanv1.Row
	for _, tk := range p.Tasks {
		if tk.GetId() == p.Task {
			row = tk
			break
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		setWorkspace(nil)
		setDetailsDraft(nil)
		return nil
	}, state.On(p.Board, p.Task))

	state.UseEffect(c, func() state.Cleanup {
		if p.InitialWorkspace != "" && data.Detail != nil && workspace == nil {
			tk := data.Detail.GetTask()
			setWorkspace(&taskWorkspace{
				Kind:   p.InitialWorkspace,
				Path:   tk.GetWorkspacePath(),
				Branch: tk.GetBranch(),
			})
		}
		return nil
	}, state.On(p.InitialWorkspace, data.Detail != nil))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Task(bg, &kanbanv1.TaskRequest{Board: p.Board, Id: p.Task})
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *taskDialogData) {
				if err != nil {
					d.DetailError = rt.DescribeError(err).Message
					return
				}
				d.Detail = resp
				d.DetailError = ""
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Task, row.GetStatus(), row.GetRun(), row.GetAssignee(), row.GetParents(), row.GetChildren()))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			assignees, err := svcs.Kanban.Assignees(bg, &kanbanv1.AssigneesRequest{Board: p.Board})
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *taskDialogData) {
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Assignees = assignees.GetAssignees()
			})
		}()
		go func() {
			models := loadTaskModels(bg, svcs)
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *taskDialogData) { d.Models = models })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board))

	var run taskRunner = func(busy string, limit time.Duration, fn func(context.Context, *rt.Services) (string, error)) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			updateData(func(d *taskDialogData) { d.Err = "Disconnected from server" })
			return
		}
		if storeRef.Current.Get().Busy == busy {
			return
		}
		begin := func(d *taskDialogData) { d.Busy = busy; d.Note = ""; d.Err = "" }
		updateData(begin)
		go func() {
			// Changes run one at a time.
			runMuRef.Current.Lock()
			defer runMuRef.Current.Unlock()
			if !aliveRef.Current {
				return
			}
			updateData(begin)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), limit)
			runCancelRef.Current = cancel
			defer cancel()
			note, err := fn(bg, svcs)
			if bg.Err() == context.Canceled || !aliveRef.Current {
				return
			}
			updateData(func(d *taskDialogData) {
				d.Busy = ""
				d.Note = strings.TrimSpace(note)
				if err != nil {
					d.Note = ""
					d.Err = rt.DescribeError(err).Message
				}
			})
			read, stop := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			runCancelRef.Current = stop
			defer stop()
			loadDetail(read, svcs)
		}()
	}

	ask := func(next *taskConfirm) {
		setConfirmReason("")
		setConfirm(next)
	}

	selectTab := func(next string) {
		setTab(next)
		updateData(func(d *taskDialogData) { d.Note = ""; d.Err = "" })
	}

	detail := data.Detail
	tk := detail.GetTask()

	var body []element.Node
	switch {
	case detail == nil && data.DetailError != "":
		body = append(body, kit.EmptyState(t, "Task unavailable", data.DetailError, nil))

	case detail == nil:
		body = append(body, kit.LoadingRow(t, "Loading task..."))

	case tab == "links":
		body = append(body, renderTaskLinks(t, p, detail, linkKind, setLinkKind, linkTask, setLinkTask, run)...)

	case tab == "files":
		body = append(body, KanbanTaskFiles(KanbanTaskPanelProps{Runtime: p.Runtime, Viewport: p.Viewport, Board: p.Board, Detail: detail, Run: run, Ask: ask}))

	case tab == "worker":
		body = append(body, KanbanTaskWorker(KanbanTaskPanelProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			Board:      p.Board,
			Detail:     detail,
			Run:        run,
			Ask:        ask,
			OnNavigate: p.OnNavigate,
			OnClose:    p.OnClose,
		}))

	case tab == "log", tab == "context":
		body = append(body, KanbanTaskText(KanbanTaskPanelProps{Runtime: p.Runtime, Viewport: p.Viewport, Board: p.Board, Detail: detail, Kind: tab}))

	case tab == "plan":
		plan := func(split, all bool) {
			busy := "Specifying..."
			if split {
				busy = "Decomposing..."
			}
			req := &kanbanv1.PlanRequest{
				Board:     p.Board,
				Id:        p.Task,
				Session:   p.Runtime.ActiveSessionID(),
				RequestId: rand.Text(),
			}
			if all {
				req = &kanbanv1.PlanRequest{
					Board:      p.Board,
					All:        true,
					Tenant:     strings.TrimSpace(planTenant),
					Background: planBg,
					Session:    p.Runtime.ActiveSessionID(),
					RequestId:  rand.Text(),
				}
			}
			updateData(func(d *taskDialogData) { d.Plan = nil })
			run(busy, 5*time.Minute, func(ctx context.Context, svcs *rt.Services) (string, error) {
				call := svcs.Kanban.Specify
				if split {
					call = svcs.Kanban.Decompose
				}
				resp, err := call(ctx, req)
				if err != nil {
					return "", err
				}
				updateData(func(d *taskDialogData) { d.Plan = resp })
				if len(resp.GetOutcomes()) > 0 || len(resp.GetPending()) > 0 || len(resp.GetParked()) > 0 {
					return "", nil
				}
				return resp.GetMessage(), nil
			})
		}
		estimate := func() {
			updateData(func(d *taskDialogData) { d.Estimate = nil })
			run("Estimating...", 3*time.Minute, func(ctx context.Context, svcs *rt.Services) (string, error) {
				resp, err := svcs.Kanban.Estimate(ctx, &kanbanv1.EstimateRequest{
					Board:     p.Board,
					Id:        p.Task,
					RequestId: rand.Text(),
				})
				if err == nil {
					updateData(func(d *taskDialogData) { d.Estimate = resp })
				}
				return "", err
			})
		}
		triage := 0
		for _, other := range p.Tasks {
			if other.GetStatus() == "triage" {
				triage++
			}
		}
		planBtns := func(id string, split bool) element.Node {
			var btns []element.Node
			if tk.GetStatus() == "triage" {
				btns = append(btns, kit.SecondaryBtn(id, "This task", style.Primary, func() { plan(split, false) }))
			}
			btns = append(btns, kit.SecondaryBtn(id+"-all", fmt.Sprintf("All triage (%d)", triage), style.ToneAuto, func() { plan(split, true) }))
			return kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, btns...))
		}

		estDesc := "Estimated token usage and complexity."
		estMeta := ""
		estActs := []element.Node{kit.SecondaryBtn("tkd-estimate", "Estimate", style.ToneAuto, estimate)}
		if est := data.Estimate; est != nil {
			if est.GetOk() {
				estMeta = strings.TrimSpace(est.GetComplexity() + " · " + fmt.Sprintf("%d tokens", est.GetTokens()))
				estMeta = strings.TrimPrefix(estMeta, "· ")
				estDesc = cmp.Or(est.GetRationale(), estDesc)
			} else {
				estMeta = "no estimate"
				estDesc = cmp.Or(boardSanitizeCLIHint(est.GetReason()), estDesc)
				if p.OnNavigate != nil {
					estActs = append(estActs,
						kit.SecondaryBtn("tkd-est-providers", "Providers", style.ToneAuto, func() {
							if p.OnClose != nil {
								p.OnClose()
							}
							p.OnNavigate(nav.Route{View: nav.ViewModels, Section: "providers"})
						}),
						kit.SecondaryBtn("tkd-est-settings", "Settings", style.ToneAuto, func() {
							if p.OnClose != nil {
								p.OnClose()
							}
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "auxiliary"})
						}),
					)
				}
			}
		}
		planRows := []element.Node{
			kit.ListRow(t, "Estimate", estMeta, estDesc, estActs...),
		}
		if triage > 0 || tk.GetStatus() == "triage" {
			planRows = append(planRows,
				kit.SettingRow(t, "Write spec", "", "Adds details and moves to Todo.", planBtns("tkd-specify", false), false),
				kit.SettingRow(t, "Split subtasks", "", "Breaks the task into subtasks.", planBtns("tkd-decompose", true), false),
				kit.SettingRow(t, "Run batch in background", "", "Reports outcomes to the active session", boardSwitch("tkd-plan-bg", planBg, setPlanBg), false),
				taskField(t, "Tenant filter for batch (optional)", taskInput("tkd-plan-tenant", planTenant, setPlanTenant, "All tenants", func() {})),
			)
		}
		body = append(body, kit.GroupCard(t, "Planning", "", nil, planRows...))
		body = append(body, boardPlanResultNodes(t, data.Plan)...)

	default:
		body = append(body, renderTaskSetup(t, p, detail, data, workspace, setWorkspace, detailsDraft, setDetailsDraft, run, ask, func(msg string) {
			updateData(func(d *taskDialogData) { d.Err = msg; d.Note = "" })
		})...)
	}

	var tabs element.Node
	if p.Viewport.W < kit.WideFrom {
		choices := make([]component.Choice[string], 0, len(taskDialogTabs))
		for _, o := range taskDialogTabs {
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: o.Label}, Value: o.Value})
		}
		tabs = boardSelect("tkd-tab-compact", tab, selectTab, choices, style.Full)
	} else {
		tabs = kit.SegmentedBar("tkd-tab", taskDialogTabs, tab, selectTab)
	}
	var top []element.Node
	switch {
	case data.Busy != "":
		top = append(top, kit.LoadingRow(t, data.Busy))
	case data.Err != "":
		top = append(top, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case data.Note != "":
		top = append(top, kit.TintPanel(t, style.Success, 2, 0,
			component.Text(data.Note, style.Style{FG: t.Success, TextWrap: style.WrapWord}),
		))
	}

	title := cmp.Or(tk.GetTitle(), row.GetTitle(), p.Task)
	subtitle := p.Task
	if status := cmp.Or(tk.GetStatus(), row.GetStatus()); status != "" {
		subtitle += " · " + status
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "tkd-dialog",
		Title:     title,
		Subtitle:  subtitle,
		SubHeader: tabs,
		MaxWidth:  84,
		Height:    boardModalHeight(p.Viewport, 36),
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("tkd-done", "Done", style.ToneAuto, p.OnClose),
		},
	}, boardPinnedBody("tkd-"+tab, top, body...))}

	if confirm != nil {
		cf := confirm
		closeConfirm := func() { setConfirm(nil) }
		accept := func() {
			setConfirm(nil)
			cf.Run(strings.TrimSpace(confirmReason))
		}
		if cf.AsksReason {
			nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
				ID:       "tkd-confirm",
				Title:    cf.Title,
				MaxWidth: 56,
				OnClose:  closeConfirm,
				Actions: []element.Node{
					kit.SecondaryBtn("tkd-confirm-cancel", "Cancel", style.ToneAuto, closeConfirm),
					kit.PrimaryBtn("tkd-confirm-confirm", cf.Label, style.Danger, accept),
				},
			}, component.Col(component.Props{Width: style.Full, Gap: 1},
				component.Text(cf.Message, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				taskField(t, "Reason", boardAutoTextArea("tkd-confirm-reason", confirmReason, setConfirmReason, "Optional", 1, 5, true, false, true, true, accept)),
			)))
		} else {
			nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "tkd-confirm",
				Title:        cf.Title,
				Message:      cf.Message,
				ConfirmLabel: cf.Label,
				ConfirmTone:  style.Danger,
				OnCancel:     closeConfirm,
				OnConfirm:    accept,
			}))
		}
	}
	return element.Fragment(nodes...)
})

// taskSetupLine is the inspector line with the assignee, model and workspace of a task.
func taskSetupLine(tk *kanbanv1.Row) string {
	parts := []string{cmp.Or(tk.GetAssignee(), "unassigned")}
	if tk.GetModel() != "" {
		parts = append(parts, tk.GetModel())
	}
	if tk.GetWorkspaceKind() != "" {
		parts = append(parts, tk.GetWorkspaceKind())
	}
	return strings.Join(parts, " · ")
}

func renderTaskSetup(
	t style.Theme,
	p KanbanTaskDialogProps,
	detail *kanbanv1.TaskResponse,
	data taskDialogData,
	workspace *taskWorkspace,
	setWorkspace func(*taskWorkspace),
	detailsDraft *boardTaskDetailsDraft,
	setDetailsDraft func(*boardTaskDetailsDraft),
	run taskRunner,
	ask func(*taskConfirm),
	setFormErr func(string),
) []element.Node {
	tk := detail.GetTask()

	assign := func(name string) {
		if name == tk.GetAssignee() {
			return
		}
		send := func(reclaim bool, reason string) {
			run("Assigning...", 20*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
				resp, err := svcs.Kanban.Assign(ctx, &kanbanv1.AssignRequest{
					Board:     p.Board,
					Id:        p.Task,
					Assignee:  name,
					Reclaim:   reclaim,
					Reason:    reason,
					RequestId: rand.Text(),
				})
				return boardSanitizeCLIHint(resp.GetMessage()), err
			})
		}
		if tk.GetLive() || tk.GetStatus() == "running" {
			msg := "This stops the current attempt and assigns the task to " + name + "."
			if name == "" {
				msg = "This stops the current attempt and unassigns the task."
			}
			ask(&taskConfirm{
				Title:      "Reassign running task?",
				Message:    msg,
				Label:      "Stop and assign",
				AsksReason: true,
				Run:        func(reason string) { send(true, reason) },
			})
			return
		}
		send(false, "")
	}

	setModel := func(value string) {
		provider, model, _ := strings.Cut(value, taskModelSep)
		run("Saving model...", 20*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.SetModel(ctx, &kanbanv1.SetModelRequest{
				Board:     p.Board,
				Id:        p.Task,
				Model:     &model,
				Provider:  &provider,
				RequestId: rand.Text(),
			})
			return boardSanitizeCLIHint(resp.GetMessage()), err
		})
	}
	setEffort := func(value string) {
		run("Saving effort...", 20*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.SetModel(ctx, &kanbanv1.SetModelRequest{
				Board:     p.Board,
				Id:        p.Task,
				Effort:    &value,
				RequestId: rand.Text(),
			})
			return boardSanitizeCLIHint(resp.GetMessage()), err
		})
	}

	curModel := ""
	if tk.GetModel() != "" {
		curModel = tk.GetProvider() + taskModelSep + tk.GetModel()
	}
	assigneeOpts := append([]component.Choice[string]{{Item: component.Item{Label: "Unassigned"}}}, taskAssigneeChoices(data.Assignees, tk.GetAssignee())...)
	modelOpts := append([]component.Choice[string]{{Item: component.Item{Label: "Profile default"}}}, taskModelChoices(data.Models, curModel)...)
	effortOpts := append([]component.Choice[string]{{Item: component.Item{Label: "Profile default"}}}, taskEffortChoices()...)

	ws := taskWorkspace{Kind: cmp.Or(tk.GetWorkspaceKind(), "scratch"), Path: tk.GetWorkspacePath(), Branch: tk.GetBranch()}
	if workspace != nil {
		ws = *workspace
	}
	editWorkspace := func(fn func(*taskWorkspace)) {
		next := ws
		fn(&next)
		setWorkspace(&next)
	}
	saveWorkspace := func() {
		spec := ws.Kind
		if path := strings.TrimSpace(ws.Path); path != "" && ws.Kind != "scratch" {
			spec += ":" + path
		}
		branch := ""
		if ws.Kind == "worktree" {
			branch = strings.TrimSpace(ws.Branch)
		}
		run("Saving workspace...", 20*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.SetWorkspace(ctx, &kanbanv1.SetWorkspaceRequest{Board: p.Board, Id: p.Task, Workspace: spec, Branch: branch})
			if err == nil {
				setWorkspace(nil)
			}
			return boardSanitizeCLIHint(resp.GetMessage()), err
		})
	}

	wsRows := []element.Node{
		kit.SettingRow(t, "Type", "", "", taskSelect("tkd-ws-kind", ws.Kind, func(kind string) {
			editWorkspace(func(w *taskWorkspace) {
				w.Kind = kind
				w.Path = ""
				if kind == tk.GetWorkspaceKind() {
					w.Path = tk.GetWorkspacePath()
				}
			})
		}, []component.Choice[string]{
			{Item: component.Item{Label: "Scratch folder"}, Value: "scratch"},
			{Item: component.Item{Label: "Git worktree"}, Value: "worktree"},
			{Item: component.Item{Label: "Existing folder"}, Value: "dir"},
		}, nil), false),
	}
	if ws.Kind != "scratch" {
		wsRows = append(wsRows, taskField(t, "Folder on server", taskInput("tkd-ws-path", ws.Path, func(v string) {
			editWorkspace(func(w *taskWorkspace) { w.Path = v })
		}, "Project default", saveWorkspace)))
	}
	if ws.Kind == "worktree" {
		wsRows = append(wsRows, taskField(t, "Branch", taskInput("tkd-ws-branch", ws.Branch, func(v string) {
			editWorkspace(func(w *taskWorkspace) { w.Branch = v })
		}, "Auto-generated from task", saveWorkspace)))
	}
	var wsSave element.Node
	if workspace != nil {
		wsSave = kit.PrimaryBtn("tkd-ws-save", "Save", style.Primary, saveWorkspace)
	}

	// Task details & completion record editor (SaveRequest with Id).
	var lastDone *kanbanv1.Run
	for _, r := range detail.GetRuns() {
		if r.GetOutcome() == "completed" {
			lastDone = r
		}
	}
	baseDetails := boardTaskDetailsDraft{
		Title:    tk.GetTitle(),
		Body:     tk.GetBody(),
		Priority: strconv.Itoa(int(tk.GetPriority())),
		Writable: strings.Join(tk.GetWritable(), "\n"),
		Result:   tk.GetResult(),
		Summary:  lastDone.GetSummary(),
		Metadata: lastDone.GetMetadata(),
	}
	curDetails := baseDetails
	if detailsDraft != nil {
		curDetails = *detailsDraft
	}
	editDetails := func(fn func(*boardTaskDetailsDraft)) {
		if data.Err != "" {
			setFormErr("")
		}
		next := curDetails
		fn(&next)
		setDetailsDraft(&next)
	}
	isDone := strings.EqualFold(tk.GetStatus(), "done")
	saveDetails := func() {
		req := &kanbanv1.SaveRequest{
			Board:     p.Board,
			Id:        p.Task,
			RequestId: rand.Text(),
		}
		changed := false
		if tVal := strings.TrimSpace(curDetails.Title); tVal != baseDetails.Title {
			if tVal == "" {
				setFormErr("Title is required")
				return
			}
			req.Title = &tVal
			changed = true
		}
		if curDetails.Body != baseDetails.Body {
			bVal := curDetails.Body
			req.Body = &bVal
			changed = true
		}
		if pTxt := strings.TrimSpace(curDetails.Priority); pTxt != baseDetails.Priority {
			n, err := strconv.ParseInt(pTxt, 10, 32)
			if err != nil {
				setFormErr("Priority must be a whole number")
				return
			}
			v := int32(n)
			req.Priority = &v
			changed = true
		}
		if strings.TrimSpace(curDetails.Writable) != strings.TrimSpace(baseDetails.Writable) {
			req.Writable = &kanbanv1.Folders{}
			for _, ln := range strings.Split(curDetails.Writable, "\n") {
				if ln = strings.TrimSpace(ln); ln != "" {
					req.Writable.Folders = append(req.Writable.Folders, ln)
				}
			}
			changed = true
		}
		if isDone && (curDetails.Result != baseDetails.Result || curDetails.Summary != baseDetails.Summary || curDetails.Metadata != baseDetails.Metadata) {
			rVal := curDetails.Result
			sVal := curDetails.Summary
			req.Result = &rVal
			req.Summary = &sVal
			if mTxt := strings.TrimSpace(curDetails.Metadata); mTxt != "" {
				var obj map[string]any
				if json.Unmarshal([]byte(mTxt), &obj) != nil || obj == nil {
					setFormErr("Metadata must be a JSON object")
					return
				}
				req.Metadata = &mTxt
			} else if baseDetails.Metadata != "" {
				empty := ""
				req.Metadata = &empty
			}
			changed = true
		}
		if !changed {
			setDetailsDraft(nil)
			return
		}
		run("Saving details...", 20*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.Save(ctx, req)
			if err == nil {
				setDetailsDraft(nil)
			}
			return cmp.Or(resp.GetMessage(), "Task updated"), err
		})
	}

	detailRows := []element.Node{
		taskField(t, "Title", taskInput("tkd-title", curDetails.Title, func(v string) {
			editDetails(func(d *boardTaskDetailsDraft) { d.Title = v })
		}, "Task title", saveDetails)),
		taskField(t, "Details", boardAutoTextArea("tkd-body", curDetails.Body, func(v string) {
			editDetails(func(d *boardTaskDetailsDraft) { d.Body = v })
		}, "Task description and instructions...", 3, 6, false, false, true, false, nil)),
		taskField(t, "Priority", taskInput("tkd-priority", curDetails.Priority, func(v string) {
			editDetails(func(d *boardTaskDetailsDraft) { d.Priority = v })
		}, "0", saveDetails)),
		taskField(t, "Writable folders (one per line)", boardAutoTextArea("tkd-writable", curDetails.Writable, func(v string) {
			editDetails(func(d *boardTaskDetailsDraft) { d.Writable = v })
		}, "/path/on/server", 2, 6, false, false, true, false, nil)),
	}
	if isDone {
		detailRows = append(detailRows,
			taskField(t, "Result", boardAutoTextArea("tkd-result", curDetails.Result, func(v string) {
				editDetails(func(d *boardTaskDetailsDraft) { d.Result = v })
			}, "Output or outcome...", 2, 8, false, false, true, false, nil)),
			taskField(t, "Summary", boardAutoTextArea("tkd-summary", curDetails.Summary, func(v string) {
				editDetails(func(d *boardTaskDetailsDraft) { d.Summary = v })
			}, "Optional", 1, 5, false, false, true, false, nil)),
			taskField(t, "Metadata (JSON object)", boardAutoTextArea("tkd-metadata", curDetails.Metadata, func(v string) {
				editDetails(func(d *boardTaskDetailsDraft) { d.Metadata = v })
			}, `{"tests": 12}`, 2, 6, false, false, true, false, nil)),
		)
	}
	var detailsSave element.Node
	if detailsDraft != nil {
		detailsSave = kit.PrimaryBtn("tkd-details-save", "Save details", style.Primary, saveDetails)
	}

	return []element.Node{
		kit.GroupCard(t, "Assignment", "", nil,
			kit.SettingRow(t, "Assignee", "", "", taskSelect("tkd-assignee", tk.GetAssignee(), assign, assigneeOpts, nil), false),
			kit.SettingRow(t, "Model", "", "", taskSelect("tkd-model", curModel, setModel, modelOpts, func(q string) {
				if q = strings.TrimSpace(q); q != "" {
					setModel(taskModelSep + q)
				}
			}), false),
			kit.SettingRow(t, "Reasoning effort", "", "", taskSelect("tkd-effort", tk.GetEffort(), setEffort, effortOpts, nil), false),
		),
		kit.GroupCard(t, "Workspace", "", wsSave, wsRows...),
		kit.GroupCard(t, "Details", "", detailsSave, detailRows...),
	}
}

func renderTaskLinks(
	t style.Theme,
	p KanbanTaskDialogProps,
	detail *kanbanv1.TaskResponse,
	linkKind string,
	setLinkKind func(string),
	linkTask string,
	setLinkTask func(string),
	run taskRunner,
) []element.Node {
	unlink := func(parent, child string) {
		run("Removing link...", 15*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.Unlink(ctx, &kanbanv1.LinkRequest{
				Board:     p.Board,
				Parent:    parent,
				Child:     child,
				RequestId: rand.Text(),
			})
			return boardSanitizeCLIHint(resp.GetMessage()), err
		})
	}
	link := func() {
		if linkTask == "" {
			return
		}
		parent, child := linkTask, p.Task
		if linkKind == "child" {
			parent, child = p.Task, linkTask
		}
		run("Adding link...", 15*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.Link(ctx, &kanbanv1.LinkRequest{
				Board:     p.Board,
				Parent:    parent,
				Child:     child,
				RequestId: rand.Text(),
			})
			if err == nil {
				setLinkTask("")
			}
			return boardSanitizeCLIHint(resp.GetMessage()), err
		})
	}

	linked := map[string]bool{p.Task: true}
	rowsOf := func(prefix string, tasks []*kanbanv1.Row, remove func(id string)) []element.Node {
		var out []element.Node
		for _, other := range tasks {
			id := other.GetId()
			linked[id] = true
			dot := t.FGDisabled
			switch other.GetStatus() {
			case "done":
				dot = t.Success
			case "running", "review":
				dot = t.Primary
			case "blocked":
				dot = t.Warning
			}
			out = append(out, kit.DotListRow(t, dot, other.GetTitle(), id+" · "+other.GetStatus(), "",
				kit.SecondaryBtn(prefix+id, "Remove", style.Danger, func() { remove(id) })))
		}
		return out
	}
	parents := rowsOf("tkd-unlink-parent-", detail.GetParents(), func(id string) { unlink(id, p.Task) })
	children := rowsOf("tkd-unlink-child-", detail.GetChildren(), func(id string) { unlink(p.Task, id) })

	var nodes []element.Node
	if len(parents) > 0 {
		nodes = append(nodes, kit.GroupCard(t, "Depends on", "", nil, parents...))
	}
	if len(children) > 0 {
		nodes = append(nodes, kit.GroupCard(t, "Blocks", "", nil, children...))
	}
	if len(nodes) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No linked tasks", "A linked task starts after its dependency finishes.", nil))
	}

	var others []component.Choice[string]
	for _, other := range p.Tasks {
		if !linked[other.GetId()] {
			others = append(others, component.Choice[string]{
				Item:  component.Item{Label: other.GetTitle(), Description: other.GetId() + " · " + other.GetStatus(), Keywords: []string{other.GetId()}},
				Value: other.GetId(),
			})
		}
	}
	if len(others) > 0 {
		nodes = append(nodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "tkd-link-kind", Width: style.Cells(17), FlexShrink: style.Off},
					Value: state.Bind(linkKind, setLinkKind),
				},
				Choices: component.Choices[string]{Options: []component.Choice[string]{
					{Item: component.Item{Label: "Depends on"}, Value: "parent"},
					{Item: component.Item{Label: "Blocks"}, Value: "child"},
				}},
			}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "tkd-link-task", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					Value: state.Bind(linkTask, setLinkTask),
				},
				Choices:     component.Choices[string]{Options: others, Filter: component.Filter{Show: len(others) > 8, Placeholder: "Search tasks..."}},
				Placeholder: "Select task...",
			}),
			kit.PrimaryBtn("tkd-link-add", "Add", style.Primary, link),
		))
	}
	return nodes
}

// taskModelSep separates provider and model in a Select value.
const taskModelSep = "\x00"

// loadTaskModels lists the cached models of every enabled provider as Select choices.
func loadTaskModels(ctx context.Context, svcs *rt.Services) []component.Choice[string] {
	if svcs.Providers == nil {
		return nil
	}
	provs, err := svcs.Providers.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return nil
	}
	lists := make([][]component.Choice[string], len(provs.GetProviders()))
	var wg sync.WaitGroup
	for i, pr := range provs.GetProviders() {
		if pr.GetDisabled() || pr.GetName() == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := svcs.Providers.Models(ctx, &providerv1.ModelsRequest{Provider: pr.GetName(), Cached: true})
			if err != nil {
				return
			}
			for _, id := range resp.GetModels() {
				lists[i] = append(lists[i], component.Choice[string]{
					Item:  component.Item{ID: pr.GetName() + "/" + id, Label: id, Group: cmp.Or(pr.GetDisplayName(), pr.GetName()), Keywords: []string{pr.GetName()}},
					Value: pr.GetName() + taskModelSep + id,
				})
			}
		}()
	}
	wg.Wait()
	var out []component.Choice[string]
	for _, list := range lists {
		out = append(out, list...)
	}
	return out
}

// taskModelChoices adds the current model when no provider lists it.
func taskModelChoices(models []component.Choice[string], current string) []component.Choice[string] {
	if current == "" {
		return models
	}
	for _, m := range models {
		if m.Value == current {
			return models
		}
	}
	provider, model, _ := strings.Cut(current, taskModelSep)
	return append([]component.Choice[string]{{Item: component.Item{ID: "current", Label: model, Description: provider}, Value: current}}, models...)
}

func taskAssigneeChoices(assignees []*kanbanv1.Assignee, current string) []component.Choice[string] {
	var out []component.Choice[string]
	found := current == ""
	for _, a := range assignees {
		found = found || a.GetName() == current
		open := int32(0)
		for status, n := range a.GetCounts() {
			if status != "done" {
				open += n
			}
		}
		desc := kit.Plural(int(open), "open task", "open tasks")
		if !a.GetOnDisk() {
			desc = "missing profile · " + desc
		}
		out = append(out, component.Choice[string]{Item: component.Item{Label: a.GetName(), Description: desc}, Value: a.GetName()})
	}
	if !found {
		out = append(out, component.Choice[string]{Item: component.Item{Label: current}, Value: current})
	}
	return out
}

func taskEffortChoices() []component.Choice[string] {
	var out []component.Choice[string]
	for _, level := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		out = append(out, component.Choice[string]{Item: component.Item{Label: level}, Value: level})
	}
	return out
}

func taskSelect(id, value string, set func(string), opts []component.Choice[string], onCustom func(string)) *element.Element {
	return kit.MarkTall(component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{ID: id, Width: style.Cells(32)},
			Value: state.Bind(value, set),
		},
		Choices: component.Choices[string]{
			Options:  opts,
			Filter:   component.Filter{Show: len(opts) > 8 || onCustom != nil, Placeholder: "Search..."},
			OnCustom: onCustom,
		},
	}))
}

func taskInput(id, value string, set func(string), placeholder string, submit func()) element.Node {
	return component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat},
				Value: state.Bind(value, set),
			},
			Placeholder: placeholder,
			OnSubmit:    func(string) { submit() },
		},
	})
}

func taskField(t style.Theme, label string, input element.Node) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		input,
	)
}
