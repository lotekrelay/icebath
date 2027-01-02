package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type boardTaskFilter struct {
	Query    string
	Archived bool
	Assignee string
	Project  string
	Tenant   string
	Sort     string
}

func (f boardTaskFilter) ActiveCount() int {
	n := 0
	if strings.TrimSpace(f.Query) != "" {
		n++
	}
	if f.Archived {
		n++
	}
	if f.Assignee != "" {
		n++
	}
	if f.Project != "" {
		n++
	}
	if strings.TrimSpace(f.Tenant) != "" {
		n++
	}
	if f.Sort != "" && f.Sort != "priority-desc" {
		n++
	}
	return n
}

func (f boardTaskFilter) ServerKey() string {
	return fmt.Sprintf("%t|%s|%s|%s|%s", f.Archived, f.Assignee, f.Project, strings.TrimSpace(f.Tenant), f.Sort)
}

type boardNewTaskData struct {
	Rev       uint64
	Assignees []*kanbanv1.Assignee
	Models    []component.Choice[string]
	Skills    []component.Choice[string]
	Estimate  *kanbanv1.EstimateResponse
	EstBusy   bool
	EstErr    string
}

type boardNewTaskProps struct {
	Runtime      *rt.Runtime
	Viewport     style.Size
	Board        string
	InitialTitle string
	Tasks        *kanbanv1.TasksResponse
	OnCreated    func(*kanbanv1.TaskResponse)
	OnClose      func()
	OnNavigate   func(nav.Route)
	OnNotice     func(string)
}

// boardNewTaskDialog creates a task with core fields, pre-create estimate, and collapsible advanced options.
var boardNewTaskDialog = component.New(func(c *state.Ctx, p boardNewTaskProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardNewTaskData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	title, setTitle := state.UseState(c, p.InitialTitle)
	body, setBody := state.UseState(c, "")
	assignee, setAssignee := state.UseState(c, "")
	priority, setPriority := state.UseState(c, "0")
	startIn, setStartIn := state.UseState(c, "ready")
	advanced, setAdvanced := state.UseState(c, false)

	parents, setParents := state.UseState[[]string](c, nil)
	skills, setSkills := state.UseState[[]string](c, nil)
	project, setProject := state.UseState(c, "")
	wsKind, setWsKind := state.UseState(c, "")
	wsPath, setWsPath := state.UseState(c, "")
	wsBranch, setWsBranch := state.UseState(c, "")
	modelVal, setModelVal := state.UseState(c, "")
	effort, setEffort := state.UseState(c, "")
	writable, setWritable := state.UseState(c, "")
	maxHours, setMaxHours := state.UseState(c, "")
	maxRetries, setMaxRetries := state.UseState(c, "")
	contract, setContract := state.UseState(c, "")
	goalLoop, setGoalLoop := state.UseState(c, false)
	goalTurns, setGoalTurns := state.UseState(c, "")
	tenant, setTenant := state.UseState(c, "")
	idemKey, setIdemKey := state.UseState(c, "")
	bodyPath, setBodyPath := state.UseState(c, "")
	sessionID, setSessionID := state.UseState(c, p.Runtime.ActiveSessionID())

	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	estCancelRef := state.UseRef[context.CancelFunc](c, nil)
	submitCancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelOps := func() {
		if estCancelRef.Current != nil {
			estCancelRef.Current()
			estCancelRef.Current = nil
		}
		if submitCancelRef.Current != nil {
			submitCancelRef.Current()
			submitCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelOps() }
	}, state.OnMount)
	closeNewTask := func() {
		cancelOps()
		p.OnClose()
	}
	clearErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			fn(v)
		}
	}

	updateData := func(fn func(*boardNewTaskData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			if resp, err := svcs.Kanban.Assignees(ctx, &kanbanv1.AssigneesRequest{Board: p.Board}); err == nil && ctx.Err() == nil {
				updateData(func(d *boardNewTaskData) { d.Assignees = resp.GetAssignees() })
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if !advanced || svcs == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			models := loadTaskModels(ctx, svcs)
			if ctx.Err() != nil {
				return
			}
			var skillOpts []component.Choice[string]
			if svcs.Skills != nil {
				if resp, err := svcs.Skills.List(ctx, &skillsv1.ListRequest{}); err == nil && ctx.Err() == nil {
					for _, sk := range resp.GetSkills() {
						if sk.GetEnabled() && !slices.Contains(sk.GetDisabledOn(), "kanban") {
							skillOpts = append(skillOpts, component.Choice[string]{
								Item:  component.Item{ID: sk.GetName(), Label: sk.GetName(), Description: sk.GetDescription()},
								Value: sk.GetName(),
							})
						}
					}
				}
			}
			updateData(func(d *boardNewTaskData) {
				d.Models = models
				d.Skills = skillOpts
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, advanced))

	estimate := func() {
		svcs := p.Runtime.Services()
		tVal := strings.TrimSpace(title)
		if tVal == "" || svcs == nil || svcs.Kanban == nil || data.EstBusy {
			return
		}
		updateData(func(d *boardNewTaskData) { d.EstBusy = true; d.EstErr = ""; d.Estimate = nil })
		if estCancelRef.Current != nil {
			estCancelRef.Current()
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 3*time.Minute)
		estCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Estimate(bg, &kanbanv1.EstimateRequest{
				Board:     p.Board,
				Title:     tVal,
				Body:      strings.TrimSpace(body),
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *boardNewTaskData) {
				d.EstBusy = false
				if err != nil {
					d.EstErr = rt.DescribeError(err).Message
					return
				}
				d.Estimate = resp
			})
		}()
	}

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Kanban == nil {
			return
		}
		tVal := strings.TrimSpace(title)
		if tVal == "" {
			setErrMsg("Title is required")
			return
		}
		req := &kanbanv1.SaveRequest{
			Board:     p.Board,
			Title:     &tVal,
			Assignee:  assignee,
			Triage:    startIn == "triage",
			Blocked:   startIn == "blocked",
			Parents:   parents,
			Skills:    skills,
			Project:   project,
			Effort:    effort,
			Contract:  strings.TrimSpace(contract),
			Goal:      goalLoop,
			Tenant:    strings.TrimSpace(tenant),
			Key:       strings.TrimSpace(idemKey),
			Session:   sessionID,
			RequestId: rand.Text(),
		}
		if bp := strings.TrimSpace(bodyPath); bp != "" {
			req.BodyPath = bp
		} else if bVal := strings.TrimSpace(body); bVal != "" {
			req.Body = &bVal
		}
		if pTxt := strings.TrimSpace(priority); pTxt != "" {
			n, err := strconv.ParseInt(pTxt, 10, 32)
			if err != nil {
				setErrMsg("Priority must be a whole number")
				return
			}
			v := int32(n)
			req.Priority = &v
		}
		if wsKind != "" {
			spec := wsKind
			if path := strings.TrimSpace(wsPath); path != "" && wsKind != "scratch" {
				spec += ":" + path
			}
			req.Workspace = spec
			if wsKind == "worktree" {
				req.Branch = strings.TrimSpace(wsBranch)
			}
		}
		if modelVal != "" {
			prov, mod, _ := strings.Cut(modelVal, taskModelSep)
			req.Provider = prov
			req.Model = mod
		}
		if wTxt := strings.TrimSpace(writable); wTxt != "" {
			req.Writable = &kanbanv1.Folders{}
			for _, ln := range strings.Split(wTxt, "\n") {
				if ln = strings.TrimSpace(ln); ln != "" {
					req.Writable.Folders = append(req.Writable.Folders, ln)
				}
			}
		}
		if hTxt := strings.TrimSpace(maxHours); hTxt != "" {
			hrs, err := strconv.ParseFloat(hTxt, 64)
			if err != nil || hrs < 0 {
				setErrMsg("Time limit must be a non-negative number of hours")
				return
			}
			req.MaxRuntimeSeconds = int64(hrs * 3600)
		}
		if rTxt := strings.TrimSpace(maxRetries); rTxt != "" {
			n, err := strconv.ParseInt(rTxt, 10, 32)
			if err != nil || n < 0 {
				setErrMsg("Failure limit must be 0 or more")
				return
			}
			req.MaxRetries = int32(n)
		}
		if goalLoop {
			if gTxt := strings.TrimSpace(goalTurns); gTxt != "" {
				n, err := strconv.ParseInt(gTxt, 10, 32)
				if err != nil || n < 0 {
					setErrMsg("Max goal turns must be 0 or more")
					return
				}
				req.GoalTurns = int32(n)
			}
		}
		setBusy(true)
		setErrMsg("")
		if submitCancelRef.Current != nil {
			submitCancelRef.Current()
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		submitCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Save(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(cmp.Or(resp.GetMessage(), "Created task "+resp.GetTask().GetId()))
			}
			if p.OnCreated != nil {
				p.OnCreated(resp)
			}
			p.OnClose()
		}()
	}

	assigneeOpts := append([]component.Choice[string]{{Item: component.Item{Label: "Unassigned"}}}, taskAssigneeChoices(data.Assignees, assignee)...)
	projectOpts := []component.Choice[string]{
		{Item: component.Item{ID: "default", Label: "Board default"}, Value: ""},
		{Item: component.Item{ID: "none", Label: "No project"}, Value: "none"},
	}
	for _, pr := range p.Tasks.GetProjects() {
		projectOpts = append(projectOpts, component.Choice[string]{
			Item:  component.Item{ID: pr.GetId(), Label: pr.GetName()},
			Value: pr.GetId(),
		})
	}
	half := func(nodes ...element.Node) element.Node {
		var cells []element.Node
		for _, n := range nodes {
			cells = append(cells, component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, n))
		}
		return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off}, cells...)
	}

	formNodes := []element.Node{
		boardField(t, "Title", boardInput("tkc-title", title, clearErr(setTitle), "What needs to be done?", true, submit)),
		boardField(t, "Details", boardAutoTextArea("tkc-body", body, clearErr(setBody), "Instructions and context for the worker...", 2, 8, false, busy, true, false, nil)),
		half(
			boardField(t, "Assignee", boardSelect("tkc-assignee", assignee, setAssignee, assigneeOpts, style.Full)),
			boardField(t, "Priority", boardInput("tkc-priority", priority, clearErr(setPriority), "0", false, nil)),
		),
		boardField(t, "Start in", kit.SegmentedBar("tkc-start", []kit.SegmentOption{
			{Label: "Ready", Value: "ready"},
			{Label: "Triage", Value: "triage"},
			{Label: "Blocked", Value: "blocked"},
		}, startIn, setStartIn)),
	}

	var estRow []element.Node
	estRow = append(estRow, kit.SecondaryBtn("tkc-estimate", "Estimate", style.ToneAuto, estimate))
	if data.EstBusy {
		estRow = append(estRow, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	} else if data.EstErr != "" {
		estRow = append(estRow, component.Text(data.EstErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	} else if est := data.Estimate; est != nil {
		if est.GetOk() {
			estTxt := strings.TrimPrefix(strings.TrimSpace(est.GetComplexity()+" · "+fmt.Sprintf("%d tokens", est.GetTokens())), "· ")
			if est.GetRationale() != "" {
				estTxt += " — " + est.GetRationale()
			}
			estRow = append(estRow, component.Text(estTxt, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		} else {
			estRow = append(estRow, component.Text(cmp.Or(boardSanitizeCLIHint(est.GetReason()), "No estimate available"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			if p.OnNavigate != nil {
				estRow = append(estRow,
					kit.SecondaryBtn("tkc-est-providers", "Providers", style.ToneAuto, func() {
						closeNewTask()
						p.OnNavigate(nav.Route{View: nav.ViewModels, Section: "providers"})
					}),
					kit.SecondaryBtn("tkc-est-settings", "Settings", style.ToneAuto, func() {
						closeNewTask()
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "auxiliary"})
					}),
				)
			}
		}
	}
	formNodes = append(formNodes,
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off}, estRow...),
		kit.SettingRow(t, "Advanced", "", "Dependencies, skills, workspace, model, limits, and goal loop", boardSwitch("tkc-advanced", advanced, setAdvanced), false),
	)

	if advanced {
		var parentOpts []component.Choice[string]
		parentOpts = append(parentOpts, component.Choice[string]{Item: component.Item{ID: "add", Label: "Add dependency..."}, Value: ""})
		titleByID := map[string]string{}
		for _, tk := range p.Tasks.GetTasks() {
			titleByID[tk.GetId()] = tk.GetTitle()
			if tk.GetStatus() == "archived" || slices.Contains(parents, tk.GetId()) {
				continue
			}
			parentOpts = append(parentOpts, component.Choice[string]{
				Item:  component.Item{ID: tk.GetId(), Label: tk.GetTitle(), Description: tk.GetId() + " · " + tk.GetStatus()},
				Value: tk.GetId(),
			})
		}
		var parentChips []element.Node
		for _, pid := range parents {
			id := pid
			parentChips = append(parentChips, kit.PlainBtn("tkc-parent-rm-"+id, cmp.Or(titleByID[id], id)+" ×", t.FGSecondary, true, func() {
				setParents(slices.DeleteFunc(slices.Clone(parents), func(s string) bool { return s == id }))
			}))
		}

		skillOpts := []component.Choice[string]{{Item: component.Item{ID: "add", Label: "Add skill..."}, Value: ""}}
		for _, sk := range data.Skills {
			if !slices.Contains(skills, sk.Value) {
				skillOpts = append(skillOpts, sk)
			}
		}
		var skillChips []element.Node
		for _, sk := range skills {
			name := sk
			skillChips = append(skillChips, kit.PlainBtn("tkc-skill-rm-"+name, name+" ×", t.FGSecondary, true, func() {
				setSkills(slices.DeleteFunc(slices.Clone(skills), func(s string) bool { return s == name }))
			}))
		}

		modelOpts := append([]component.Choice[string]{{Item: component.Item{Label: "Profile default"}}}, taskModelChoices(data.Models, modelVal)...)
		effortOpts := append([]component.Choice[string]{{Item: component.Item{Label: "Profile default"}}}, taskEffortChoices()...)
		sessionOpts := []component.Choice[string]{{Item: component.Item{ID: "none", Label: "None"}, Value: ""}}
		for _, s := range shellSnap.Sessions {
			sessionOpts = append(sessionOpts, component.Choice[string]{
				Item:  component.Item{ID: s.GetId(), Label: cmp.Or(s.GetTitle(), s.GetId())},
				Value: s.GetId(),
			})
		}

		formNodes = append(formNodes,
			half(
				boardField(t, "Depends on", boardSelect("tkc-parents", "", func(v string) {
					if v != "" && !slices.Contains(parents, v) {
						setParents(append(slices.Clone(parents), v))
					}
				}, parentOpts, style.Full)),
				boardField(t, "Skills", boardSelect("tkc-skills", "", func(v string) {
					if v != "" && !slices.Contains(skills, v) {
						setSkills(append(slices.Clone(skills), v))
					}
				}, skillOpts, style.Full)),
			),
		)
		if len(parentChips) > 0 {
			formNodes = append(formNodes, component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, FlexShrink: style.Off}, parentChips...))
		}
		if len(skillChips) > 0 {
			formNodes = append(formNodes, component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, FlexShrink: style.Off}, skillChips...))
		}
		formNodes = append(formNodes,
			half(
				boardField(t, "Project", boardSelect("tkc-project", project, setProject, projectOpts, style.Full)),
				boardField(t, "Workspace", boardSelect("tkc-ws-kind", wsKind, setWsKind, []component.Choice[string]{
					{Item: component.Item{ID: "default", Label: "Default"}, Value: ""},
					{Item: component.Item{ID: "scratch", Label: "Scratch folder"}, Value: "scratch"},
					{Item: component.Item{ID: "worktree", Label: "Git worktree"}, Value: "worktree"},
					{Item: component.Item{ID: "dir", Label: "Existing folder"}, Value: "dir"},
				}, style.Full)),
			),
		)
		if wsKind == "worktree" {
			formNodes = append(formNodes, half(
				boardField(t, "Folder on server", boardInput("tkc-ws-path", wsPath, setWsPath, "Board/project default", false, nil)),
				boardField(t, "Branch", boardInput("tkc-ws-branch", wsBranch, setWsBranch, "Auto-generated from task", false, nil)),
			))
		} else if wsKind == "dir" {
			formNodes = append(formNodes, boardField(t, "Folder on server", boardInput("tkc-ws-path", wsPath, setWsPath, "/path/on/server", false, nil)))
		}
		formNodes = append(formNodes,
			half(
				boardField(t, "Model", component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "tkc-model", Width: style.Full},
						Value: state.Bind(modelVal, setModelVal),
					},
					Choices: component.Choices[string]{
						Options: modelOpts,
						Filter:  component.Filter{Show: true, Placeholder: "Search or enter model..."},
						OnCustom: func(q string) {
							if q = strings.TrimSpace(q); q != "" {
								setModelVal(taskModelSep + q)
							}
						},
					},
				})),
				boardField(t, "Reasoning effort", boardSelect("tkc-effort", effort, setEffort, effortOpts, style.Full)),
			),
			boardField(t, "Writable folders (one per line)", boardAutoTextArea("tkc-writable", writable, clearErr(setWritable), "/path/on/server", 2, 6, false, busy, true, false, nil)),
			half(
				boardField(t, "Time limit (hours)", boardInput("tkc-max-hours", maxHours, clearErr(setMaxHours), "No limit", false, nil)),
				boardField(t, "Failure limit", boardInput("tkc-max-retries", maxRetries, clearErr(setMaxRetries), "Board default", false, nil)),
				boardField(t, "Repository scope", boardInput("tkc-contract", contract, clearErr(setContract), "local-only or OWNER/REPO", false, nil)),
			),
			kit.SettingRow(t, "Goal loop", "", "Runs turns until the goal judge verifies completion", boardSwitch("tkc-goal", goalLoop, setGoalLoop), false),
		)
		if goalLoop {
			formNodes = append(formNodes, boardField(t, "Max goal turns", boardInput("tkc-goal-turns", goalTurns, clearErr(setGoalTurns), "No limit", false, nil)))
		}
		formNodes = append(formNodes,
			half(
				boardField(t, "Tenant", boardInput("tkc-tenant", tenant, clearErr(setTenant), "Optional", false, nil)),
				boardField(t, "Idempotency key", boardInput("tkc-key", idemKey, clearErr(setIdemKey), "Optional", false, nil)),
			),
			half(
				boardField(t, "Details file on server", boardInput("tkc-body-path", bodyPath, clearErr(setBodyPath), "/path/to/spec.md", false, nil)),
				boardField(t, "Originating session", boardSelect("tkc-session", sessionID, setSessionID, sessionOpts, style.Full)),
			),
		)
	}

	if busy {
		formNodes = append(formNodes, kit.LoadingRow(t, "Creating task..."))
	}
	createLbl := "Create task"
	if busy {
		createLbl = "Creating..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "tkc-dialog",
		Title:      "New task",
		Subtitle:   p.Board,
		MaxWidth:   84,
		Height:     boardModalHeight(p.Viewport, 40),
		OnClose:    closeNewTask,
		FooterLeft: boardFormErr(t, errMsg),
		Actions: []element.Node{
			kit.SecondaryBtn("tkc-cancel", "Cancel", style.ToneAuto, closeNewTask),
			kit.PrimaryBtn("tkc-submit", createLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, formNodes...))
})

// boardMovePlaceholder returns a natural placeholder for a server-declared Move reason label.
func boardMovePlaceholder(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "why":
		return "Explain why..."
	case "answer":
		return "Write your answer..."
	case "summary":
		return "Summarize what was done..."
	case "changes":
		return "Describe the requested changes..."
	case "resolution":
		return "Describe the resolution..."
	default:
		return "Add a note..."
	}
}

// boardMoveNeedsDialog reports whether a move declares any input field or stops a live worker.
func boardMoveNeedsDialog(mv *kanbanv1.Move) bool {
	if mv == nil {
		return false
	}
	return mv.GetAsks() ||
		mv.GetReasonRequired() ||
		mv.GetUntil() ||
		len(mv.GetKinds()) > 0 ||
		mv.GetReviewer() ||
		mv.GetResult() ||
		mv.GetMetadata() ||
		mv.GetDryRun() ||
		mv.GetStops()
}

// boardParseUntil parses local "YYYY-MM-DD HH:MM" or RFC3339 wake times.
func boardParseUntil(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if layout == time.RFC3339 {
			if at, err := time.Parse(layout, raw); err == nil {
				return at, nil
			}
		} else {
			if at, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
				return at, nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("use YYYY-MM-DD HH:MM or RFC3339 format")
}

type kanbanMoveDialogProps struct {
	Runtime   *rt.Runtime
	Viewport  style.Size
	Board     string
	Task      *kanbanv1.Row
	Move      *kanbanv1.Move
	Assignees []string
	OnMoved   func(*kanbanv1.TaskResponse)
	OnClose   func()
	OnNotice  func(string)
}

// KanbanMoveDialog executes a server-declared task move exposing all fields the Move declares.
var KanbanMoveDialog = component.New(func(c *state.Ctx, p kanbanMoveDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	mv := p.Move
	tk := p.Task

	reason, setReason := state.UseState(c, "")
	until, setUntil := state.UseState(c, "")
	kind, setKind := state.UseState(c, "")
	reviewer, setReviewer := state.UseState(c, "")
	result, setResult := state.UseState(c, "")
	metadata, setMetadata := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	dryNote, setDryNote := state.UseState(c, "")
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelMove := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelMove() }
	}, state.OnMount)
	closeMove := func() {
		cancelMove()
		p.OnClose()
	}
	clearMoveErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			fn(v)
		}
	}

	reasonLabel := cmp.Or(strings.TrimSpace(mv.GetReason()), "Reason")
	title := cmp.Or(strings.TrimSpace(mv.GetTitle()), mv.GetVerb())

	buildReq := func(dryRun bool) (*kanbanv1.MoveRequest, string) {
		if mv.GetReasonRequired() && strings.TrimSpace(reason) == "" {
			return nil, reasonLabel + " is required"
		}
		req := &kanbanv1.MoveRequest{
			Board:     p.Board,
			Id:        tk.GetId(),
			Verb:      mv.GetVerb(),
			DryRun:    dryRun,
			RequestId: rand.Text(),
		}
		if mv.GetAsks() || mv.GetReasonRequired() {
			req.Reason = strings.TrimSpace(reason)
		}
		if mv.GetUntil() && strings.TrimSpace(until) != "" {
			at, err := boardParseUntil(until)
			if err != nil {
				return nil, "Invalid wake time: " + err.Error()
			}
			if !at.After(time.Now()) {
				return nil, "Wake time must be in the future"
			}
			req.Until = timestamppb.New(at)
		}
		if len(mv.GetKinds()) > 0 && kind != "" {
			req.Kind = kind
		}
		if mv.GetReviewer() && reviewer != "" {
			req.Reviewer = reviewer
		}
		if mv.GetResult() && strings.TrimSpace(result) != "" {
			req.Result = strings.TrimSpace(result)
		}
		if mv.GetMetadata() && strings.TrimSpace(metadata) != "" {
			var obj map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(metadata)), &obj) != nil || obj == nil {
				return nil, "Metadata must be a JSON object"
			}
			req.Metadata = strings.TrimSpace(metadata)
		}
		return req, ""
	}

	execute := func(dryRun bool) {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Kanban == nil {
			return
		}
		req, bad := buildReq(dryRun)
		if bad != "" {
			setErrMsg(bad)
			return
		}
		setBusy(true)
		setErrMsg("")
		if dryRun {
			setDryNote("")
		}
		cancelMove()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Move(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if dryRun {
				setDryNote(cmp.Or(resp.GetMessage(), title+" can proceed."))
				return
			}
			if p.OnNotice != nil && resp.GetMessage() != "" {
				p.OnNotice(resp.GetMessage())
			}
			if p.OnMoved != nil {
				p.OnMoved(resp)
			}
			p.OnClose()
		}()
	}

	var body []element.Node
	if mv.GetStops() {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text("A worker is currently running on this task. This move will stop it.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}
	if len(mv.GetKinds()) > 0 {
		kindOpts := []component.Choice[string]{{Item: component.Item{ID: "none", Label: "Not specified"}, Value: ""}}
		for _, k := range mv.GetKinds() {
			kindOpts = append(kindOpts, component.Choice[string]{
				Item:  component.Item{ID: k.GetValue(), Label: cmp.Or(k.GetTitle(), k.GetValue()), Description: k.GetAbout()},
				Value: k.GetValue(),
			})
		}
		body = append(body, boardField(t, "Block reason", boardSelect("kanban-move-kind", kind, setKind, kindOpts, style.Full)))
	}
	if mv.GetUntil() {
		preset := func(id, label string, at func() time.Time) element.Node {
			return kit.SecondaryBtn(id, label, style.ToneAuto, func() {
				setUntil(at().Format("2006-01-02 15:04"))
			})
		}
		tomorrow := func() time.Time {
			now := time.Now().AddDate(0, 0, 1)
			return time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.Local)
		}
		body = append(body,
			boardField(t, "Wake at (local time or RFC3339)", boardInput("kanban-move-until", until, clearMoveErr(setUntil), "YYYY-MM-DD HH:MM (empty waits for manual unblock)", true, func() { execute(false) })),
			component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, FlexShrink: style.Off},
				preset("kanban-move-1h", "In 1 hour", func() time.Time { return time.Now().Add(time.Hour) }),
				preset("kanban-move-tomorrow", "Tomorrow 09:00", tomorrow),
				preset("kanban-move-1w", "In 1 week", func() time.Time { return time.Now().AddDate(0, 0, 7) }),
			),
		)
	}
	if mv.GetAsks() || mv.GetReasonRequired() {
		body = append(body, boardField(t, reasonLabel, boardAutoTextArea("kanban-move-reason", reason, clearMoveErr(setReason), boardMovePlaceholder(reasonLabel), 1, 6, !mv.GetUntil(), busy, true, true, func() { execute(false) })))
	}
	if mv.GetReviewer() {
		revOpts := []component.Choice[string]{{Item: component.Item{ID: "prev", Label: "Previous reviewer"}, Value: ""}}
		for _, a := range p.Assignees {
			revOpts = append(revOpts, component.Choice[string]{Item: component.Item{ID: a, Label: a}, Value: a})
		}
		body = append(body, boardField(t, "Reviewer", boardSelect("kanban-move-reviewer", reviewer, setReviewer, revOpts, style.Full)))
	}
	if mv.GetResult() {
		body = append(body, boardField(t, "Result", boardAutoTextArea("kanban-move-result", result, clearMoveErr(setResult), "Output or outcome for dependent tasks...", 3, 8, false, busy, true, false, nil)))
	}
	if mv.GetMetadata() {
		body = append(body, boardField(t, "Metadata (JSON object)", boardAutoTextArea("kanban-move-metadata", metadata, clearMoveErr(setMetadata), `{"tests": 12}`, 2, 6, false, busy, true, false, nil)))
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Applying move..."))
	}
	if dryNote != "" {
		body = append(body, kit.TintPanel(t, style.Success, 2, 0,
			component.Text(dryNote, style.Style{FG: t.Success, TextWrap: style.WrapWord}),
		))
	}

	var actions []element.Node
	if mv.GetDryRun() {
		actions = append(actions, kit.SecondaryBtn("kanban-move-dryrun", "Check first", style.ToneAuto, func() { execute(true) }))
	}
	actions = append(actions,
		kit.SecondaryBtn("kanban-move-cancel", "Cancel", style.ToneAuto, closeMove),
		kit.PrimaryBtn("kanban-move-submit", title, style.Primary, func() { execute(false) }),
	)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "kanban-move-dialog",
		Title:      title + " · " + tk.GetId(),
		Subtitle:   boardMoveSubtitle(mv),
		MaxWidth:   68,
		Height:     boardCompactHeight(p.Viewport, 32),
		OnClose:    closeMove,
		FooterLeft: boardFormErr(t, errMsg),
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type boardFilterDialogProps struct {
	Viewport  style.Size
	Filter    boardTaskFilter
	Assignees []string
	Projects  []*kanbanv1.Project
	OnChange  func(boardTaskFilter)
	OnClose   func()
}

// boardFilterDialog filters and sorts tasks on the Kanban board, including archived tasks.
var boardFilterDialog = component.New(func(c *state.Ctx, p boardFilterDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	f := p.Filter
	set := func(fn func(*boardTaskFilter)) {
		next := f
		fn(&next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	assigneeOpts := []component.Choice[string]{{Item: component.Item{ID: "all", Label: "All assignees"}, Value: ""}}
	for _, a := range p.Assignees {
		assigneeOpts = append(assigneeOpts, component.Choice[string]{Item: component.Item{ID: a, Label: a}, Value: a})
	}
	projectOpts := []component.Choice[string]{
		{Item: component.Item{ID: "all", Label: "All projects"}, Value: ""},
		{Item: component.Item{ID: "none", Label: "No project"}, Value: "none"},
	}
	for _, pr := range p.Projects {
		projectOpts = append(projectOpts, component.Choice[string]{Item: component.Item{ID: pr.GetId(), Label: pr.GetName()}, Value: pr.GetId()})
	}
	sortOpts := []component.Choice[string]{
		{Item: component.Item{ID: "priority-desc", Label: "Priority (high to low)"}, Value: "priority-desc"},
		{Item: component.Item{ID: "priority", Label: "Priority (low to high)"}, Value: "priority"},
		{Item: component.Item{ID: "created-desc", Label: "Newest created"}, Value: "created-desc"},
		{Item: component.Item{ID: "created", Label: "Oldest created"}, Value: "created"},
		{Item: component.Item{ID: "updated", Label: "Recently updated"}, Value: "updated"},
		{Item: component.Item{ID: "completed-desc", Label: "Recently completed"}, Value: "completed-desc"},
		{Item: component.Item{ID: "status", Label: "Status"}, Value: "status"},
		{Item: component.Item{ID: "title", Label: "Title"}, Value: "title"},
		{Item: component.Item{ID: "assignee", Label: "Assignee"}, Value: "assignee"},
	}
	curSort := cmp.Or(f.Sort, "priority-desc")

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "kanban-filter-dialog",
		Title:    "Filter and sort tasks",
		MaxWidth: 64,
		Height:   boardCompactHeight(p.Viewport, 30),
		OnClose:  p.OnClose,
		FooterLeft: kit.SecondaryBtn("kanban-filter-reset", "Reset", style.ToneAuto, func() {
			if p.OnChange != nil {
				p.OnChange(boardTaskFilter{})
			}
		}),
		Actions: []element.Node{
			kit.PrimaryBtn("kanban-filter-done", "Done", style.Primary, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		boardField(t, "Search", boardInput("kanban-filter-query", f.Query, func(v string) { set(func(x *boardTaskFilter) { x.Query = v }) }, "Title, ID, details, or assignee...", true, p.OnClose)),
		kit.SettingRow(t, "Show archived tasks", "", "Adds the Archived column so you can view, reopen, or delete archived tasks", boardSwitch("kanban-filter-archived", f.Archived, func(v bool) { set(func(x *boardTaskFilter) { x.Archived = v }) }), false),
		boardField(t, "Assignee", boardSelect("kanban-filter-assignee", f.Assignee, func(v string) { set(func(x *boardTaskFilter) { x.Assignee = v }) }, assigneeOpts, style.Full)),
		boardField(t, "Project", boardSelect("kanban-filter-project", f.Project, func(v string) { set(func(x *boardTaskFilter) { x.Project = v }) }, projectOpts, style.Full)),
		boardField(t, "Tenant", boardInput("kanban-filter-tenant", f.Tenant, func(v string) { set(func(x *boardTaskFilter) { x.Tenant = v }) }, "All tenants", false, p.OnClose)),
		boardField(t, "Sort by", boardSelect("kanban-filter-sort", curSort, func(v string) { set(func(x *boardTaskFilter) { x.Sort = v }) }, sortOpts, style.Full)),
	))
})

type boardPlanDialogProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Board    string
	Tasks    []*kanbanv1.Row
	OnChange func()
	OnClose  func()
}

// boardPlanDialog provides a board-level entry to specify or decompose triage tasks without selecting one first.
var boardPlanDialog = component.New(func(c *state.Ctx, p boardPlanDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	tenant, setTenant := state.UseState(c, "")
	background, setBackground := state.UseState(c, true)
	busy, setBusy := state.UseState(c, "")
	errMsg, setErrMsg := state.UseState(c, "")
	resp, setResp := state.UseState[*kanbanv1.PlanResponse](c, nil)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelPlan := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelPlan() }
	}, state.OnMount)
	closePlan := func() {
		cancelPlan()
		p.OnClose()
	}

	triage := 0
	for _, tk := range p.Tasks {
		if tk.GetStatus() == "triage" {
			triage++
		}
	}

	runPlan := func(split bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || busy != "" {
			return
		}
		lbl := "Specifying triage tasks..."
		if split {
			lbl = "Decomposing triage tasks..."
		}
		setBusy(lbl)
		setErrMsg("")
		setResp(nil)
		cancelPlan()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			req := &kanbanv1.PlanRequest{
				Board:      p.Board,
				All:        true,
				Tenant:     strings.TrimSpace(tenant),
				Background: background,
				Session:    p.Runtime.ActiveSessionID(),
				RequestId:  rand.Text(),
			}
			call := svcs.Kanban.Specify
			if split {
				call = svcs.Kanban.Decompose
			}
			got, err := call(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy("")
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setResp(got)
			if p.OnChange != nil {
				p.OnChange()
			}
		}()
	}

	body := []element.Node{
		component.Text(fmt.Sprintf("%s currently in Triage.", kit.Plural(triage, "task", "tasks")), style.Style{FG: t.FGSecondary}),
		boardField(t, "Tenant filter (optional)", boardInput("kb-plan-tenant", tenant, setTenant, "All tenants", false, nil)),
		kit.SettingRow(t, "Run in background", "", "Starts planning immediately and reports outcomes to the active session", boardSwitch("kb-plan-bg", background, setBackground), false),
		component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, FlexShrink: style.Off},
			kit.PrimaryBtn("kb-plan-specify", "Specify all triage", style.Primary, func() { runPlan(false) }),
			kit.SecondaryBtn("kb-plan-decompose", "Decompose all triage", style.ToneAuto, func() { runPlan(true) }),
		),
	}
	if busy != "" {
		body = append(body, kit.LoadingRow(t, busy))
	}
	if errMsg != "" {
		body = append(body, boardErr(t, errMsg))
	}
	if resp != nil {
		body = append(body, boardPlanResultNodes(t, resp)...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "kb-plan-dialog",
		Title:    "Plan triage tasks",
		Subtitle: p.Board,
		MaxWidth: 72,
		Height:   boardCompactHeight(p.Viewport, 32),
		OnClose:  closePlan,
		Actions: []element.Node{
			kit.SecondaryBtn("kb-plan-close", "Close", style.ToneAuto, closePlan),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

// boardPlanResultNodes renders PlanResponse message, outcomes, pending background IDs, and parked import IDs.
func boardPlanResultNodes(t style.Theme, plan *kanbanv1.PlanResponse) []element.Node {
	if plan == nil {
		return nil
	}
	var out []element.Node
	if msg := strings.TrimSpace(plan.GetMessage()); msg != "" {
		out = append(out, kit.TintPanel(t, style.Success, 2, 0,
			component.Text(msg, style.Style{FG: t.Success, TextWrap: style.WrapWord}),
		))
	}
	if len(plan.GetOutcomes()) > 0 {
		var rows []element.Node
		for _, o := range plan.GetOutcomes() {
			dot := t.Danger
			meta := "failed"
			if o.GetOk() {
				dot = t.Success
				meta = "done"
				if n := len(o.GetChildren()); n > 0 {
					meta = kit.Plural(n, "subtask", "subtasks")
				}
			}
			desc := boardSanitizeCLIHint(o.GetReason())
			if len(o.GetChildren()) > 0 {
				desc = strings.TrimSpace(strings.Join(o.GetChildren(), ", ") + "\n" + desc)
			}
			rows = append(rows, kit.DotListRow(t, dot, cmp.Or(o.GetTitle(), o.GetTask()), meta, desc))
		}
		out = append(out, kit.GroupCard(t, "Result", "", nil, rows...))
	}
	if len(plan.GetPending()) > 0 {
		out = append(out, kit.StatusRow(t.Primary, t.FGSecondary, "Queued in background: "+strings.Join(plan.GetPending(), ", ")))
	}
	if len(plan.GetParked()) > 0 {
		out = append(out, kit.StatusRow(t.Warning, t.Warning, "Skipped imported tasks from another host: "+strings.Join(plan.GetParked(), ", ")))
	}
	return out
}
