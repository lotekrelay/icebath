package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"
	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type boardData struct {
	Rev            uint64
	EventsRev      uint64
	Loaded         bool
	Boards         *kanbanv1.BoardsResponse
	Tasks          *kanbanv1.TasksResponse
	TaskDetail     *kanbanv1.TaskResponse
	BlockedReason  string
	Projects       *projectsv1.ListResponse
	SessionFolder  string
	Worktrees      *worktreesv1.ListResponse
	WorktreeAudit  *worktreesv1.AuditResponse
	Verify         *verifyv1.StatusResponse
	GoalsRev       uint64
	KanbanErr      string
	ProjectsErr    string
	WorktreesErr   string
	VerifyErr      string
	LoadSeq        int
	TasksSeq       int
	FolderSeq      int
	ProjectTree    *projectsv1.TreeResponse
	OpenProject    string
	ReposOpen      bool
	NewProjectOpen bool
	OpenTree       *worktreesv1.Tree
	NewTree        bool
	PruneOpen      bool
	PruneScope     string
	BlackboardRoot *kanbanv1.Row
}

type pendingMoveReason struct {
	Board string
	Task  *kanbanv1.Row
	Move  *kanbanv1.Move
}

// BoardViewProps configures the Spatial Kanban, Projects, Worktrees, Goals & Verify view (Archetype B).
type BoardViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	Embedded   bool
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// BoardView renders the spatial Kanban board plus Projects, Goals, Worktrees, and Verify modes.
var BoardView = component.New(func(c *state.Ctx, p BoardViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(boardData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	prevProfileRef := state.UseRef(c, shellSnap.Profile)
	data := state.Use(c, storeRef.Current)

	resolveMode := func(sec string) string {
		switch sec {
		case "swarms", "workers", "activity", "diagnostics":
			return "swarms"
		case "worktrees":
			if p.Embedded {
				return "worktrees"
			}
			return "projects"
		case "goals":
			if p.Embedded {
				return "goals"
			}
			return "projects"
		case "projects", "verify":
			return "projects"
		default:
			return "kanban"
		}
	}
	initMode := resolveMode(p.InitialSec)
	mode, setMode := state.UseState(c, initMode)
	railCollapsed, setRailCollapsed := state.UseState(c, false)
	initSwarmTab := "swarms"
	if p.InitialSec == "workers" || p.InitialSec == "activity" || p.InitialSec == "diagnostics" {
		initSwarmTab = p.InitialSec
	}
	swarmTab, setSwarmTab := state.UseState(c, initSwarmTab)
	selectedBoard, setSelectedBoard := state.UseState(c, "")
	selectedTask, setSelectedTask := state.UseState(c, "")
	newTitle, setNewTitle := state.UseState(c, "")
	commentInput, setCommentInput := state.UseState(c, "")
	unblockInput, setUnblockInput := state.UseState(c, "")
	colPage, setColPage := state.UseState(c, -1) // -1 auto-centers on active task's column
	moveModal, setMoveModal := state.UseState[*pendingMoveReason](c, nil)
	removeTaskConfirm, setRemoveTaskConfirm := state.UseState[*kanbanv1.Row](c, nil)
	taskDialog, setTaskDialog := state.UseState[*taskDialogTarget](c, nil)
	newTaskOpen, setNewTaskOpen := state.UseState(c, false)
	filterOpen, setFilterOpen := state.UseState(c, false)
	planOpen, setPlanOpen := state.UseState(c, false)
	filter, setFilter := state.UseState(c, boardTaskFilter{})
	boardMenuSection, setBoardMenuSection := state.UseState(c, "")
	goalInitialSession, setGoalInitialSession := state.UseState(c, "")
	newProjName, setNewProjName := state.UseState(c, "")
	wtFolderInput, setWtFolderInput := state.UseState(c, "")
	verifyFolderInput, setVerifyFolderInput := state.UseState(c, "")
	auditDays, setAuditDays := state.UseState(c, "")
	inspectOnly, setInspectOnly := state.UseState(c, false)
	verifyHandleRef := state.UseRef(c, newBoardVerifyHandle())

	state.UseEffect(c, func() state.Cleanup {
		return func() { verifyHandleRef.Current.Stop() }
	}, state.OnMount)

	selectedBoardRef := state.UseRef(c, selectedBoard)
	selectedBoardRef.Current = selectedBoard
	filterRef := state.UseRef(c, filter)
	filterRef.Current = filter

	updateData := func(fn func(*boardData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	resolvedWtFolder := boardResolveFolder(wtFolderInput, data.SessionFolder, data.Projects, p.Runtime.CWD())
	resolvedVerifyFolder := boardResolveFolder(verifyFolderInput, data.SessionFolder, data.Projects, p.Runtime.CWD())

	reloadTasks := func(boardSlug string, f boardTaskFilter) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		seq := 0
		updateData(func(d *boardData) {
			d.TasksSeq++
			seq = d.TasksSeq
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			tsks, err := svcs.Kanban.Tasks(bg, &kanbanv1.TasksRequest{
				Board:    boardSlug,
				Archived: f.Archived,
				Assignee: f.Assignee,
				Project:  f.Project,
				Tenant:   strings.TrimSpace(f.Tenant),
				Sort:     f.Sort,
			})
			updateData(func(d *boardData) {
				if d.TasksSeq != seq {
					return
				}
				if cur := selectedBoardRef.Current; cur != "" && boardSlug != "" && cur != boardSlug {
					return
				}
				d.Loaded = true
				if err != nil {
					d.KanbanErr = rt.DescribeError(err).Message
				} else {
					d.KanbanErr = ""
					d.Tasks = tsks
				}
			})
		}()
	}

	reloadFolderData := func(wtFolder, verFolder, sid, olderTxt string) {
		svcs := p.Runtime.Services()
		if svcs == nil || (wtFolder == "" && verFolder == "") {
			return
		}
		seq := 0
		updateData(func(d *boardData) {
			d.FolderSeq++
			seq = d.FolderSeq
		})
		var older *float64
		if txt := strings.TrimSpace(olderTxt); txt != "" {
			if v, err := strconv.ParseFloat(txt, 64); err == nil && v >= 0 {
				older = &v
			}
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var wts *worktreesv1.ListResponse
			var wtAud *worktreesv1.AuditResponse
			var wtErr string
			var ver *verifyv1.StatusResponse
			var verErr string

			if svcs.Worktrees != nil && wtFolder != "" {
				wg.Add(1)
				go func() {
					defer wg.Done()
					wtDir := boardWorktreeRepoRoot(wtFolder)
					var err1, err2 error
					wts, err1 = svcs.Worktrees.List(bg, &worktreesv1.ListRequest{Directory: wtDir})
					auditDir := wtDir
					if err1 == nil {
						if mainPath := boardMainWorktreePath(wts.GetLines()); mainPath != "" {
							auditDir = mainPath
						}
					}
					wtAud, err2 = svcs.Worktrees.Audit(bg, &worktreesv1.AuditRequest{Directory: auditDir, OlderThan: older})
					if err1 != nil {
						wtErr = rt.DescribeError(err1).Message
					} else if err2 != nil {
						wtErr = rt.DescribeError(err2).Message
					}
				}()
			}
			if svcs.Verify != nil && verFolder != "" {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					ver, err = svcs.Verify.Status(bg, &verifyv1.StatusRequest{Cwd: verFolder, SessionId: sid})
					if err != nil {
						verErr = rt.DescribeError(err).Message
					}
				}()
			}
			wg.Wait()
			updateData(func(d *boardData) {
				if d.FolderSeq != seq {
					return
				}
				d.Worktrees = wts
				d.WorktreeAudit = wtAud
				d.WorktreesErr = wtErr
				d.Verify = ver
				d.VerifyErr = verErr
			})
		}()
	}

	reloadAll := func(boardSlug string, f boardTaskFilter) {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *boardData) { d.Loaded = true })
			return
		}
		cwd := p.Runtime.CWD()
		sid := p.Runtime.ActiveSessionID()
		pickedWtFolder := wtFolderInput
		pickedVerifyFolder := verifyFolderInput
		olderTxt := auditDays
		seq := 0
		updateData(func(d *boardData) {
			d.LoadSeq++
			d.TasksSeq++
			d.FolderSeq++
			seq = d.LoadSeq
		})
		if svcs.Projects != nil {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				previews := int32(0)
				tree, err := svcs.Projects.Tree(bg, &projectsv1.TreeRequest{Previews: &previews})
				updateData(func(d *boardData) {
					if err == nil && d.LoadSeq == seq {
						d.ProjectTree = tree
					}
				})
			}()
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var brds *kanbanv1.BoardsResponse
			var tsks *kanbanv1.TasksResponse
			var kanbanErr string
			var projs *projectsv1.ListResponse
			var projErr string
			var sessFolder string

			if svcs.Kanban != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					brds, err = svcs.Kanban.Boards(bg, &kanbanv1.BoardsRequest{Archived: true})
					if err != nil {
						kanbanErr = rt.DescribeError(err).Message
						return
					}
					slug := boardSlug
					if slug == "" && brds != nil {
						slug = brds.GetCurrent()
					}
					tsks, err = svcs.Kanban.Tasks(bg, &kanbanv1.TasksRequest{
						Board:    slug,
						Archived: f.Archived,
						Assignee: f.Assignee,
						Project:  f.Project,
						Tenant:   strings.TrimSpace(f.Tenant),
						Sort:     f.Sort,
					})
					if err != nil {
						kanbanErr = rt.DescribeError(err).Message
					}
				}()
			}
			if svcs.Projects != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					projs, err = svcs.Projects.List(bg, &projectsv1.ListRequest{Archived: true, Session: sid})
					if err != nil {
						projErr = rt.DescribeError(err).Message
					}
					if sid != "" {
						if loc, lerr := svcs.Projects.Locate(bg, &projectsv1.LocateRequest{Session: sid}); lerr == nil && loc.GetFolder() != "" {
							sessFolder = loc.GetFolder()
						}
					}
				}()
			}
			wg.Wait()

			wtFld := boardResolveFolder(pickedWtFolder, sessFolder, projs, cwd)
			verFld := boardResolveFolder(pickedVerifyFolder, sessFolder, projs, cwd)
			var wts *worktreesv1.ListResponse
			var wtAud *worktreesv1.AuditResponse
			var wtErr string
			var ver *verifyv1.StatusResponse
			var verErr string
			var older *float64
			if txt := strings.TrimSpace(olderTxt); txt != "" {
				if v, err := strconv.ParseFloat(txt, 64); err == nil && v >= 0 {
					older = &v
				}
			}
			if wtFld != "" || verFld != "" {
				var wg2 sync.WaitGroup
				if svcs.Worktrees != nil && wtFld != "" {
					wg2.Add(1)
					go func() {
						defer wg2.Done()
						wtDir := boardWorktreeRepoRoot(wtFld)
						var err1, err2 error
						wts, err1 = svcs.Worktrees.List(bg, &worktreesv1.ListRequest{Directory: wtDir})
						auditDir := wtDir
						if err1 == nil {
							if mainPath := boardMainWorktreePath(wts.GetLines()); mainPath != "" {
								auditDir = mainPath
							}
						}
						wtAud, err2 = svcs.Worktrees.Audit(bg, &worktreesv1.AuditRequest{Directory: auditDir, OlderThan: older})
						if err1 != nil {
							wtErr = rt.DescribeError(err1).Message
						} else if err2 != nil {
							wtErr = rt.DescribeError(err2).Message
						}
					}()
				}
				if svcs.Verify != nil && verFld != "" {
					wg2.Add(1)
					go func() {
						defer wg2.Done()
						var err error
						ver, err = svcs.Verify.Status(bg, &verifyv1.StatusRequest{Cwd: verFld, SessionId: sid})
						if err != nil {
							verErr = rt.DescribeError(err).Message
						}
					}()
				}
				wg2.Wait()
			}

			updateData(func(d *boardData) {
				if d.LoadSeq != seq {
					return
				}
				d.Loaded = true
				d.Boards = brds
				d.Tasks = tsks
				d.KanbanErr = kanbanErr
				d.Projects = projs
				d.ProjectsErr = projErr
				d.SessionFolder = sessFolder
				d.Worktrees = wts
				d.WorktreeAudit = wtAud
				d.WorktreesErr = wtErr
				d.Verify = ver
				d.VerifyErr = verErr
				d.GoalsRev++
			})
		}()
	}

	selectBoard := func(slug string) {
		setSelectedBoard(slug)
		setSelectedTask("")
		setColPage(-1)
		setInspectOnly(false)
		updateData(func(d *boardData) {
			d.TaskDetail = nil
			d.BlockedReason = ""
		})
	}

	// Reset all profile-scoped state cleanly on profile switch.
	state.UseEffect(c, func() state.Cleanup {
		if prevProfileRef.Current != shellSnap.Profile {
			prevProfileRef.Current = shellSnap.Profile
			setSelectedBoard("")
			setSelectedTask("")
			setColPage(-1)
			setMoveModal(nil)
			setRemoveTaskConfirm(nil)
			setTaskDialog(nil)
			setNewTaskOpen(false)
			setFilterOpen(false)
			setPlanOpen(false)
			setFilter(boardTaskFilter{})
			setBoardMenuSection("")
			setWtFolderInput("")
			setVerifyFolderInput("")
			setAuditDays("")
			setInspectOnly(false)
			verifyHandleRef.Current.Stop()
			updateData(func(d *boardData) {
				nextLoad := d.LoadSeq + 1
				nextTasks := d.TasksSeq + 1
				nextFolder := d.FolderSeq + 1
				*d = boardData{
					LoadSeq:   nextLoad,
					TasksSeq:  nextTasks,
					FolderSeq: nextFolder,
				}
			})
		}
		return nil
	}, state.On(shellSnap.Profile))

	// Primary data loader + single FollowBoards(Archived:true) & FollowBoardEvents streams.
	state.UseEffect(c, func() state.Cleanup {
		reloadAll(selectedBoard, filterRef.Current)
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		fb := cli.FollowBoards(p.Runtime.Ctx(), &kanbanv1.BoardsRequest{Archived: true}, func(resp *kanbanv1.BoardsResponse) {
			updateData(func(d *boardData) { d.Boards = resp })
		}, icebath.FollowOptions{})
		curSlug := selectedBoard
		onEvent := func() {
			reloadTasks(curSlug, filterRef.Current)
			updateData(func(d *boardData) { d.EventsRev++ })
		}
		fe := cli.FollowBoardEvents(p.Runtime.Ctx(), &kanbanv1.WatchEventsRequest{Board: curSlug}, func(*kanbanv1.Event) {
			onEvent()
		}, onEvent, icebath.FollowOptions{})
		return func() {
			fb.Stop()
			fe.Stop()
		}
	}, state.On(p.Runtime, selectedBoard, shellSnap.Profile))

	// Reload tasks whenever server-side task filters change.
	filterServerKey := filter.ServerKey()
	state.UseEffect(c, func() state.Cleanup {
		if data.Loaded {
			reloadTasks(selectedBoard, filter)
		}
		return nil
	}, state.On(filterServerKey))

	// Reload Worktrees & Verify whenever their independent target folders, active session, or audit idle-days change.
	state.UseEffect(c, func() state.Cleanup {
		if data.Loaded && (resolvedWtFolder != "" || resolvedVerifyFolder != "") {
			reloadFolderData(resolvedWtFolder, resolvedVerifyFolder, sess.SessionID, auditDays)
		}
		return nil
	}, state.On(p.Runtime, resolvedWtFolder, resolvedVerifyFolder, sess.SessionID, auditDays))

	// Compute active board slug and resolved selected task ID (applying local query filter).
	activeBoardSlug := selectedBoard
	if activeBoardSlug == "" && data.Tasks != nil {
		activeBoardSlug = data.Tasks.GetBoard()
	}
	filteredTasks := boardFilterTasks(data.Tasks.GetTasks(), filter.Query)
	resolvedTaskID := selectedTask
	if resolvedTaskID != "" {
		found := false
		for _, tk := range filteredTasks {
			if tk.GetId() == resolvedTaskID {
				found = true
				break
			}
		}
		if !found {
			resolvedTaskID = ""
		}
	}
	if resolvedTaskID == "" && len(filteredTasks) > 0 {
		resolvedTaskID = filteredTasks[0].GetId()
	}
	resolvedTaskRef := state.UseRef(c, resolvedTaskID)
	resolvedTaskRef.Current = resolvedTaskID

	// Load full task detail (and blocked event reason when blocked) with cancellation and stale-response guards.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || resolvedTaskID == "" {
			updateData(func(d *boardData) {
				d.TaskDetail = nil
				d.BlockedReason = ""
			})
			return nil
		}
		tid := resolvedTaskID
		bslug := activeBoardSlug
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Task(bg, &kanbanv1.TaskRequest{Board: bslug, Id: tid})
			if bg.Err() == context.Canceled || err != nil || resp == nil {
				return
			}
			var blockedReason string
			if strings.EqualFold(resp.GetTask().GetStatus(), "blocked") {
				if evResp, eerr := svcs.Kanban.Events(bg, &kanbanv1.EventsRequest{
					Board: bslug,
					Task:  tid,
					Kinds: []string{"blocked"},
					Limit: 5,
				}); eerr == nil && bg.Err() == nil {
					evts := evResp.GetEvents()
					for i := len(evts) - 1; i >= 0; i-- {
						if txt := boardEventPayload(evts[i]); txt != "" {
							blockedReason = txt
							break
						}
					}
				}
			}
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *boardData) {
				if resolvedTaskRef.Current != tid {
					return
				}
				d.TaskDetail = resp
				d.BlockedReason = blockedReason
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, activeBoardSlug, resolvedTaskID, data.EventsRev, shellSnap.Profile))

	// Honor route section and Argument/Target deep-links.
	state.UseEffect(c, func() state.Cleanup {
		nextMode := resolveMode(p.InitialSec)
		setMode(nextMode)
		arg := strings.TrimSpace(p.Argument)
		if arg == "" {
			return nil
		}
		switch p.InitialSec {
		case "", "kanban", "boards":
			switch strings.ToLower(arg) {
			case "boards", "overview", "subscriptions":
				setBoardMenuSection(strings.ToLower(arg))
			case "activity", "workers", "diagnostics", "swarms":
				setMode("swarms")
				setSwarmTab(strings.ToLower(arg))
			case "plan":
				setPlanOpen(true)
			default:
				matchedBoard := false
				for _, b := range storeRef.Current.Get().Boards.GetBoards() {
					if b.GetSlug() == arg {
						selectBoard(arg)
						matchedBoard = true
						break
					}
				}
				if !matchedBoard {
					setSelectedTask(arg)
					setColPage(-1)
				}
			}
		case "projects":
			for _, pr := range storeRef.Current.Get().Projects.GetProjects() {
				if pr.GetId() == arg || pr.GetSlug() == arg || strings.EqualFold(pr.GetName(), arg) {
					pid := pr.GetId()
					updateData(func(d *boardData) { d.OpenProject = pid })
					break
				}
			}
		case "worktrees":
			if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") {
				setWtFolderInput(boardLocalPath(arg))
			}
		case "verify":
			if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") {
				setVerifyFolderInput(boardLocalPath(arg))
			}
		case "goals":
			setGoalInitialSession(arg)
		}
		return nil
	}, state.On(p.InitialSec, p.Argument, p.Target, p.NavSeq))

	svcs := p.Runtime.Services()
	bumpTasksAndDetail := func(boardSlug string) {
		reloadTasks(boardSlug, filterRef.Current)
		updateData(func(d *boardData) { d.EventsRev++ })
	}

	openMoveByVerb := func(taskID, verb string) {
		var target *kanbanv1.Row
		for _, tk := range data.Tasks.GetTasks() {
			if tk.GetId() == taskID {
				target = tk
				break
			}
		}
		if target == nil && data.TaskDetail.GetTask().GetId() == taskID {
			target = data.TaskDetail.GetTask()
		}
		if target == nil {
			setSelectedTask(taskID)
			return
		}
		moves := target.GetMoves()
		if len(moves) == 0 && data.TaskDetail.GetTask().GetId() == taskID {
			moves = data.TaskDetail.GetMoves()
		}
		for _, mv := range moves {
			if strings.EqualFold(mv.GetVerb(), verb) {
				setMoveModal(&pendingMoveReason{Board: activeBoardSlug, Task: target, Move: mv})
				return
			}
		}
		setSelectedTask(taskID)
		setColPage(-1)
	}

	workItems := []kit.SegmentOption{
		{ID: "work-nav-boards", Label: "Boards", Value: "kanban"},
		{ID: "work-nav-swarms", Label: "Swarms", Value: "swarms"},
		{ID: "work-nav-projects", Label: "Projects", Value: "projects"},
	}

	var inspectToggle element.Node
	if mode == "kanban" && p.Viewport.W < kit.WideFrom && resolvedTaskID != "" {
		inspLbl := "Inspect"
		if inspectOnly {
			inspLbl = "Columns"
		}
		inspectToggle = kit.SecondaryBtn("kanban-inspect-btn", inspLbl, style.ToneAuto, func() { setInspectOnly(!inspectOnly) })
	}

	var railToggle element.Node
	if !p.Embedded && mode == "kanban" && p.Viewport.W >= kit.WideFrom {
		lbl := "◂ Rail"
		if railCollapsed {
			lbl = "▸ Work"
		}
		railToggle = kit.SecondaryBtn("work-rail-toggle", lbl, style.ToneAuto, func() { setRailCollapsed(!railCollapsed) })
	}

	var boardKindSwitch element.Node
	if p.Embedded && (mode == "kanban" || mode == "swarms") {
		boardKindSwitch = kit.SegmentedBar("boards-kind", []kit.SegmentOption{
			{ID: "boards-kind-kanban", Label: "Kanban", Value: "kanban"},
			{ID: "boards-kind-swarms", Label: "Swarms", Value: "swarms"},
		}, mode, setMode)
	}

	kanbanHeaderBar := component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Padding:        style.Edges{Left: 2, Right: 2, Top: 1},
		Gap:            1,
		FlexShrink:     style.Off,
	},
		component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			railToggle,
			component.Text("Boards", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			boardKindSwitch,
		),
		component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			inspectToggle,
			BoardMenu(BoardMenuProps{
				Runtime:            p.Runtime,
				Viewport:           p.Viewport,
				Show:               mode == "kanban",
				Board:              activeBoardSlug,
				Task:               resolvedTaskID,
				Boards:             data.Boards,
				Tasks:              data.Tasks,
				Events:             data.EventsRev,
				OpenSection:        boardMenuSection,
				OnClearOpenSection: func() { setBoardMenuSection("") },
				OnBoard:            selectBoard,
				OnTask:             func(id string) { setSelectedTask(id); setColPage(-1) },
				OnReload:           func() { bumpTasksAndDetail(activeBoardSlug) },
				OnOpenTaskDialog:   func(td taskDialogTarget) { setTaskDialog(&td) },
				OnOpenMove:         openMoveByVerb,
				OnOpenPlan:         func() { setPlanOpen(true) },
				OnNavigate:         p.OnNavigate,
				OnNotice:           p.OnNotice,
			}),
		),
	)

	verifyFolderChoices := boardFolderChoices(data.Projects, data.SessionFolder, p.Runtime.CWD(), resolvedVerifyFolder)
	verifyFolderFn := func(folder string) {
		setVerifyFolderInput(folder)
		setMode("projects")
	}

	var content element.Node
	switch mode {
	case "swarms":
		sp := boardSectionProps{
			Runtime:          p.Runtime,
			Viewport:         p.Viewport,
			Board:            activeBoardSlug,
			Task:             resolvedTaskID,
			Boards:           data.Boards,
			Tasks:            data.Tasks,
			Events:           data.EventsRev,
			OnBoard:          selectBoard,
			OnTask:           func(id string) { setSelectedTask(id); setColPage(-1); setMode("kanban") },
			OnReload:         func() { bumpTasksAndDetail(activeBoardSlug) },
			OnNavigate:       p.OnNavigate,
			OnCloseDialog:    func() {},
			OnOpenTaskDialog: func(td taskDialogTarget) { setTaskDialog(&td) },
			OnOpenMove:       openMoveByVerb,
			OnOpenPlan:       func() { setPlanOpen(true) },
			OnSection:        setSwarmTab,
			OnNotice:         p.OnNotice,
			HideHead:         true,
		}
		subBar := kit.SegmentedBar("work-swarms-tab", []kit.SegmentOption{
			{Label: "Swarms", Value: "swarms"},
			{Label: "Workers", Value: "workers"},
			{Label: "Activity", Value: "activity"},
			{Label: "Diagnostics", Value: "diagnostics"},
		}, swarmTab, setSwarmTab)
		var swBody element.Node
		switch swarmTab {
		case "workers":
			swBody = boardWorkers(sp)
		case "activity":
			swBody = boardActivity(sp)
		case "diagnostics":
			swBody = boardDiagnostics(sp)
		default:
			swBody = boardSwarms(sp)
		}
		content = kit.KeyedScrollBody("work-swarms-"+swarmTab, false,
			component.Col(component.Props{Width: style.Full, Gap: 1, Padding: style.Edges{Left: 2, Right: 2, Top: 1}},
				boardKindSwitch,
				kit.SectionHead(t, "Swarms", "Run parallel agents, inspect workers, and dispatch board tasks", subBar),
				swBody,
			),
		)
	case "goals":
		content = kit.KeyedScrollBody("board-goals", false,
			component.Col(component.Props{Width: style.Full, Gap: 1, Padding: style.Edges{Left: 2, Right: 2, Top: 1}},
				goalsPanel(goalsPanelProps{
					Runtime:        p.Runtime,
					Viewport:       p.Viewport,
					RefreshRev:     data.GoalsRev,
					InitialSession: goalInitialSession,
					Inline:         true,
					OnClearInitial: func() { setGoalInitialSession("") },
					OnNavigate:     p.OnNavigate,
					OnNotice:       p.OnNotice,
				}),
			),
		)
	case "worktrees":
		var wtRows []element.Node
		var wtHeadActs []element.Node
		if svcs != nil && svcs.Worktrees != nil && data.Worktrees != nil && len(data.Worktrees.GetLines()) > 0 {
			wtHeadActs = append(wtHeadActs, kit.SecondaryBtn("wt-prune", "Prune", style.Danger, func() {
				updateData(func(d *boardData) { d.PruneOpen = true; d.PruneScope = "both" })
			}))
		}
		if svcs != nil && svcs.Worktrees != nil {
			wtHeadActs = append(wtHeadActs, kit.SecondaryBtn("wt-new", "+ New worktree", style.ToneAuto, func() {
				updateData(func(d *boardData) { d.NewTree = true })
			}))
		}
		wtFolder := boardWorktreeRepoRoot(resolvedWtFolder)
		if data.Worktrees != nil {
			if mainPath := boardMainWorktreePath(data.Worktrees.GetLines()); mainPath != "" {
				wtFolder = mainPath
			}
		}
		wtFolderChoices := boardFolderChoices(data.Projects, boardWorktreeRepoRoot(data.SessionFolder), p.Runtime.CWD(), wtFolder)
		wtRows = append(wtRows,
			kit.SectionHead(t, "Files", projectPath(wtFolder), wtHeadActs...),
			boardFolderPicker(boardFolderPickerProps{
				ID:       "wt-folder",
				Value:    wtFolder,
				Choices:  wtFolderChoices,
				Viewport: p.Viewport,
				OnChange: setWtFolderInput,
			}),
		)
		if data.WorktreesErr != "" {
			wtRows = append(wtRows, boardErr(t, data.WorktreesErr))
		}
		if !data.Loaded {
			wtRows = append(wtRows, kit.LoadingRow(t, "Loading worktrees..."))
		} else if data.Worktrees == nil || len(data.Worktrees.GetLines()) == 0 {
			if data.WorktreesErr == "" {
				wtRows = append(wtRows, kit.EmptyState(t, "No active worktrees", "Git worktrees created for isolated tasks appear here.", nil))
			}
		} else {
			lineNodes := worktreeLines(t, data.Worktrees.GetRepo(), data.Worktrees.GetLines(), data.WorktreeAudit, func(tree *worktreesv1.Tree) {
				updateData(func(d *boardData) { d.OpenTree = tree })
			})
			repoTitle := projectPath(data.Worktrees.GetRepo())
			if repoTitle == "" {
				repoTitle = "Repository"
			}
			wtRows = append(wtRows, kit.GroupCard(t, repoTitle, kit.Plural(len(data.Worktrees.GetLines()), "worktree", "worktrees"), nil, lineNodes...))
		}
		wtRows = append(wtRows, component.Col(component.Props{Key: "worktrees-panel", Width: style.Full, FlexShrink: style.Off}, worktreesPanel(worktreesPanelProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			Folder:     wtFolder,
			OnNavigate: p.OnNavigate,
			Audit:      data.WorktreeAudit,
			OpenTree:   data.OpenTree,
			NewTree:    data.NewTree,
			PruneOpen:  data.PruneOpen,
			PruneScope: data.PruneScope,
			OnOpen:     func(tree *worktreesv1.Tree) { updateData(func(d *boardData) { d.OpenTree = tree }) },
			OnNew:      func(open bool) { updateData(func(d *boardData) { d.NewTree = open }) },
			OnPrune: func(open bool, scope string) {
				updateData(func(d *boardData) { d.PruneOpen = open; d.PruneScope = scope })
			},
			OnFolder: setWtFolderInput,
			OnReload: func() { reloadFolderData(wtFolder, resolvedVerifyFolder, sess.SessionID, auditDays) },
			OnNotice: p.OnNotice,
		})))
		content = kit.KeyedScrollBody("board-worktrees", false,
			component.Col(component.Props{Width: style.Full, Gap: 1, Padding: style.Edges{Left: 2, Right: 2, Top: 1}}, wtRows...),
		)
	case "projects":
		var rows []element.Node
		rows = append(rows, kit.SectionHead(t, "Projects", "Projects, standing goals, git worktrees, and verification"))
		createProj := func() {
			name := strings.TrimSpace(newProjName)
			if name == "" {
				updateData(func(d *boardData) { d.NewProjectOpen = true })
				return
			}
			if svcs == nil || svcs.Projects == nil {
				return
			}
			cwd := p.Runtime.CWD()
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				var folders []string
				if cwd != "" {
					folders = []string{cwd}
				}
				_, err := svcs.Projects.Create(bg, &projectsv1.CreateRequest{
					Name:      name,
					Folders:   folders,
					Use:       true,
					Session:   p.Runtime.ActiveSessionID(),
					Archived:  true,
					RequestId: rand.Text(),
				})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				setNewProjName("")
				if p.OnNotice != nil {
					p.OnNotice("Created and activated project " + name)
				}
				reloadAll(selectedBoard, filter)
			}()
		}
		if svcs != nil && svcs.Projects != nil {
			projBar := []element.Node{
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "proj-new-name", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(20)},
							Value: state.Bind(newProjName, setNewProjName),
						},
						Placeholder: "New project name...",
						OnSubmit:    func(string) { createProj() },
					},
				}),
				kit.SplitButton(kit.SplitButtonProps{
					ID:        "proj-create-btn",
					Label:     "+ New project",
					OnDefault: createProj,
					Options: []kit.SplitOption{
						{ID: "options", Label: "New project with options...", Run: func() {
							updateData(func(d *boardData) { d.NewProjectOpen = true })
						}},
					},
				}),
				kit.SecondaryBtn("proj-repos-btn", "Repositories", style.ToneAuto, func() { updateData(func(d *boardData) { d.ReposOpen = true }) }),
			}
			if p.OnNavigate != nil {
				projBar = append(projBar, kit.SecondaryBtn("proj-settings-btn", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.ResolveConfigRoute("projects.roots", "projects"))
				}))
			}
			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off}, projBar...))
		}
		if data.ProjectsErr != "" {
			rows = append(rows, boardErr(t, data.ProjectsErr))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading projects..."))
		} else if data.Projects == nil || len(data.Projects.GetProjects()) == 0 {
			if data.ProjectsErr == "" {
				rows = append(rows, kit.EmptyState(t, "No projects yet", "Projects organize directories, boards, and shared context.", nil))
			}
		} else {
			activeID := data.Projects.GetActive()
			var cardRows []element.Node
			for _, pr := range data.Projects.GetProjects() {
				proj := pr
				if proj.GetArchived() {
					continue
				}
				isActive := activeID != "" && (proj.GetId() == activeID || proj.GetSlug() == activeID)
				dot := t.FGDisabled
				var metaParts []string
				if isActive {
					dot = t.Success
					metaParts = append(metaParts, "active")
				}
				if n := len(proj.GetBoards()); n > 0 {
					metaParts = append(metaParts, kit.Plural(n, "board", "boards"))
				}
				if act := projectActivity(projectNode(data.ProjectTree, proj.GetId())); act != "" {
					metaParts = append(metaParts, act)
				}
				if len(metaParts) == 0 {
					metaParts = append(metaParts, proj.GetSlug())
				}
				meta := strings.Join(metaParts, " · ")
				var right []element.Node
				if svcs != nil && svcs.Projects != nil {
					if isActive {
						right = append(right, kit.SecondaryBtn("proj-clear-default", "Clear default", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Projects.Use(bg, &projectsv1.UseRequest{
									Project:   "",
									Session:   p.Runtime.ActiveSessionID(),
									Archived:  true,
									RequestId: rand.Text(),
								}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Cleared default project")
								}
								reloadAll(selectedBoard, filter)
							}()
						}))
					} else {
						pid := proj.GetId()
						pname := proj.GetName()
						right = append(right, kit.SecondaryBtn("proj-use-"+pid, "Use", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Projects.Use(bg, &projectsv1.UseRequest{
									Project:   pid,
									Session:   p.Runtime.ActiveSessionID(),
									Archived:  true,
									RequestId: rand.Text(),
								}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Switched to project " + pname)
								}
								reloadAll(selectedBoard, filter)
							}()
						}))
					}
				}
				right = append(right, kit.SecondaryBtn("proj-open-"+proj.GetId(), "Open", style.ToneAuto, func() {
					updateData(func(d *boardData) { d.OpenProject = proj.GetId() })
				}))
				cardRows = append(cardRows, kit.DotListRow(t, dot, proj.GetName(), meta, proj.GetDescription(), right...))
			}
			if card := kit.GroupCard(t, "Projects", kit.Plural(len(cardRows), "project", "projects"), nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rows = append(rows, component.Col(component.Props{Key: "projects-panel", Width: style.Full, FlexShrink: style.Off}, projectsPanel(projectsPanelProps{
			Runtime:        p.Runtime,
			Viewport:       p.Viewport,
			OnNavigate:     p.OnNavigate,
			List:           data.Projects,
			Tree:           data.ProjectTree,
			OpenProject:    data.OpenProject,
			ReposOpen:      data.ReposOpen,
			NewOpen:        data.NewProjectOpen,
			InitialNewName: strings.TrimSpace(newProjName),
			OnOpen:         func(id string) { updateData(func(d *boardData) { d.OpenProject = id }) },
			OnRepos:        func(open bool) { updateData(func(d *boardData) { d.ReposOpen = open }) },
			OnNew: func(open bool) {
				if !open {
					setNewProjName("")
				}
				updateData(func(d *boardData) { d.NewProjectOpen = open })
			},
			OnList:         func(list *projectsv1.ListResponse) { updateData(func(d *boardData) { d.Projects = list }) },
			OnReload:       func() { reloadAll(selectedBoard, filter) },
			OnVerifyFolder: verifyFolderFn,
			OnNotice:       p.OnNotice,
		})))

		// Inline Goals + Worktrees (shown in standalone BoardView; Work canvas gives them dedicated tabs).
		if !p.Embedded {
			rows = append(rows, goalsPanel(goalsPanelProps{
				Runtime:        p.Runtime,
				Viewport:       p.Viewport,
				RefreshRev:     data.GoalsRev,
				InitialSession: goalInitialSession,
				Inline:         true,
				OnClearInitial: func() { setGoalInitialSession("") },
				OnNavigate:     p.OnNavigate,
				OnNotice:       p.OnNotice,
			}))

			// Inline Worktrees (with independent wtFolderInput)
			var wtHeadActs []element.Node
			if svcs != nil && svcs.Worktrees != nil && data.Worktrees != nil && len(data.Worktrees.GetLines()) > 0 {
				wtHeadActs = append(wtHeadActs, kit.SecondaryBtn("wt-prune", "Prune", style.Danger, func() {
					updateData(func(d *boardData) { d.PruneOpen = true; d.PruneScope = "both" })
				}))
			}
			if svcs != nil && svcs.Worktrees != nil {
				wtHeadActs = append(wtHeadActs, kit.SecondaryBtn("wt-new", "+ New worktree", style.ToneAuto, func() {
					updateData(func(d *boardData) { d.NewTree = true })
				}))
			}
			if p.OnNavigate != nil {
				wtHeadActs = append(wtHeadActs, kit.SecondaryBtn("wt-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.ResolveConfigRoute("tools.worktrees", "tools.worktrees"))
				}))
			}
			wtFolder := boardWorktreeRepoRoot(resolvedWtFolder)
			if data.Worktrees != nil {
				if mainPath := boardMainWorktreePath(data.Worktrees.GetLines()); mainPath != "" {
					wtFolder = mainPath
				}
			}
			wtFolderChoices := boardFolderChoices(data.Projects, boardWorktreeRepoRoot(data.SessionFolder), p.Runtime.CWD(), wtFolder)
			rows = append(rows,
				kit.SectionHead(t, "Worktrees", projectPath(wtFolder), wtHeadActs...),
				boardFolderPicker(boardFolderPickerProps{
					ID:       "wt-folder",
					Value:    wtFolder,
					Choices:  wtFolderChoices,
					Viewport: p.Viewport,
					OnChange: setWtFolderInput,
				}),
			)
			if data.WorktreesErr != "" {
				rows = append(rows, boardErr(t, data.WorktreesErr))
			}
			if !data.Loaded {
				rows = append(rows, kit.LoadingRow(t, "Loading worktrees..."))
			} else if data.Worktrees == nil || len(data.Worktrees.GetLines()) == 0 {
				if data.WorktreesErr == "" {
					rows = append(rows, kit.EmptyState(t, "No active worktrees", "Git worktrees created for isolated tasks appear here.", nil))
				}
			} else {
				lineNodes := worktreeLines(t, data.Worktrees.GetRepo(), data.Worktrees.GetLines(), data.WorktreeAudit, func(tree *worktreesv1.Tree) {
					updateData(func(d *boardData) { d.OpenTree = tree })
				})
				repoTitle := projectPath(data.Worktrees.GetRepo())
				if repoTitle == "" {
					repoTitle = "Repository"
				}
				rows = append(rows, kit.GroupCard(t, repoTitle, kit.Plural(len(data.Worktrees.GetLines()), "worktree", "worktrees"), nil, lineNodes...))
				if aud := data.WorktreeAudit; aud != nil && (len(aud.GetTrees()) > 0 || len(aud.GetBranches()) > 0 || len(aud.GetArchives()) > 0) {
					summary := fmt.Sprintf("%s · %s · %d archived",
						kit.Plural(len(aud.GetTrees()), "tracked worktree", "tracked worktrees"),
						kit.Plural(len(aud.GetBranches()), "local branch", "local branches"),
						len(aud.GetArchives()))
					daysCtrl := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
						component.Text("Idle days", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
						component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "wt-audit-days", Width: style.Cells(8), Material: style.Panel, Elevation: style.Flat},
									Value: state.Bind(auditDays, setAuditDays),
								},
								Placeholder: "Auto",
							},
						}),
					)
					rows = append(rows, kit.GroupCard(t, "Audit summary", "", daysCtrl,
						component.Text(summary, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					))
				}
			}
			rows = append(rows, component.Col(component.Props{Key: "worktrees-panel", Width: style.Full, FlexShrink: style.Off}, worktreesPanel(worktreesPanelProps{
				Runtime:    p.Runtime,
				Viewport:   p.Viewport,
				Folder:     wtFolder,
				OnNavigate: p.OnNavigate,
				Audit:      data.WorktreeAudit,
				OpenTree:   data.OpenTree,
				NewTree:    data.NewTree,
				PruneOpen:  data.PruneOpen,
				PruneScope: data.PruneScope,
				OnOpen:     func(tree *worktreesv1.Tree) { updateData(func(d *boardData) { d.OpenTree = tree }) },
				OnNew:      func(open bool) { updateData(func(d *boardData) { d.NewTree = open }) },
				OnPrune: func(open bool, scope string) {
					updateData(func(d *boardData) { d.PruneOpen = open; d.PruneScope = scope })
				},
				OnFolder: setWtFolderInput,
				OnReload: func() { reloadFolderData(wtFolder, resolvedVerifyFolder, sess.SessionID, auditDays) },
				OnNotice: p.OnNotice,
			})))
		}

		// Inline Verification (with hoisted Verify.Run handle & independent verifyFolderInput)
		rows = append(rows, boardVerifySection(boardVerifyProps{
			Runtime:       p.Runtime,
			Viewport:      p.Viewport,
			Folder:        resolvedVerifyFolder,
			FolderChoices: verifyFolderChoices,
			Status:        data.Verify,
			StatusErr:     data.VerifyErr,
			Loaded:        data.Loaded,
			Inline:        true,
			Handle:        verifyHandleRef.Current,
			OnFolder:      setVerifyFolderInput,
			OnReload:      func() { reloadFolderData(resolvedWtFolder, resolvedVerifyFolder, sess.SessionID, auditDays) },
			OnNavigate:    p.OnNavigate,
			OnNotice:      p.OnNotice,
		}))

		content = kit.KeyedScrollBody("board-projects", false, rows...)

	default:
		content = component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinHeight: style.Zero,
			Gap:       1,
		},
			kanbanHeaderBar,
			renderKanbanCanvas(
				t, p, data, filteredTasks, selectedBoard, selectBoard, selectedTask, setSelectedTask,
				newTitle, setNewTitle, commentInput, setCommentInput, unblockInput, setUnblockInput,
				colPage, setColPage, filter, setFilter, setFilterOpen, setNewTaskOpen, setPlanOpen,
				inspectOnly, setInspectOnly, func(sec string) {
					if sec == "workers" || sec == "swarms" || sec == "activity" || sec == "diagnostics" {
						setMode("swarms")
						setSwarmTab(sec)
						return
					}
					setBoardMenuSection(sec)
				},
				setMoveModal, setRemoveTaskConfirm, setTaskDialog,
				func(root *kanbanv1.Row) { updateData(func(d *boardData) { d.BlackboardRoot = root }) },
				func(resp *kanbanv1.TaskResponse) {
					if resp != nil && resp.GetTask() != nil {
						updateData(func(d *boardData) {
							if resolvedTaskRef.Current == resp.GetTask().GetId() {
								d.TaskDetail = resp
							}
							d.EventsRev++
						})
					}
					reloadTasks(activeBoardSlug, filterRef.Current)
				},
				bumpTasksAndDetail,
				openMoveByVerb,
			),
		)
	}

	// Overlays are always mounted in consistent slots beside toolbar & content so opening/closing
	// overlays or resizing never unmounts the view body.
	var overlays []element.Node

	if moveModal != nil {
		mm := moveModal
		overlays = append(overlays, KanbanMoveDialog(kanbanMoveDialogProps{
			Runtime:   p.Runtime,
			Viewport:  p.Viewport,
			Board:     mm.Board,
			Task:      mm.Task,
			Move:      mm.Move,
			Assignees: data.Tasks.GetAssignees(),
			OnMoved: func(resp *kanbanv1.TaskResponse) {
				if resp != nil && resp.GetTask() != nil {
					updateData(func(d *boardData) {
						if resolvedTaskRef.Current == resp.GetTask().GetId() {
							d.TaskDetail = resp
						}
						d.EventsRev++
					})
				}
				reloadTasks(mm.Board, filterRef.Current)
			},
			OnClose:  func() { setMoveModal(nil) },
			OnNotice: p.OnNotice,
		}))
	}

	if newTaskOpen {
		overlays = append(overlays, boardNewTaskDialog(boardNewTaskProps{
			Runtime:      p.Runtime,
			Viewport:     p.Viewport,
			Board:        activeBoardSlug,
			InitialTitle: strings.TrimSpace(newTitle),
			Tasks:        data.Tasks,
			OnCreated: func(resp *kanbanv1.TaskResponse) {
				setNewTitle("")
				if id := resp.GetTask().GetId(); id != "" {
					setSelectedTask(id)
					setColPage(-1)
				}
				updateData(func(d *boardData) {
					if resp != nil && resp.GetTask() != nil {
						d.TaskDetail = resp
					}
					d.EventsRev++
				})
				reloadTasks(activeBoardSlug, filterRef.Current)
			},
			OnClose:    func() { setNewTaskOpen(false) },
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}))
	}

	if filterOpen {
		overlays = append(overlays, boardFilterDialog(boardFilterDialogProps{
			Viewport:  p.Viewport,
			Filter:    filter,
			Assignees: data.Tasks.GetAssignees(),
			Projects:  data.Tasks.GetProjects(),
			OnChange: func(next boardTaskFilter) {
				setFilter(next)
				setColPage(-1)
			},
			OnClose: func() { setFilterOpen(false) },
		}))
	}

	if planOpen {
		overlays = append(overlays, boardPlanDialog(boardPlanDialogProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Board:    activeBoardSlug,
			Tasks:    data.Tasks.GetTasks(),
			OnChange: func() { bumpTasksAndDetail(activeBoardSlug) },
			OnClose:  func() { setPlanOpen(false) },
		}))
	}

	if data.BlackboardRoot != nil {
		overlays = append(overlays, boardBlackboard(boardBlackboardProps{
			boardSectionProps: boardSectionProps{
				Runtime:  p.Runtime,
				Viewport: p.Viewport,
				Board:    activeBoardSlug,
				Events:   data.EventsRev,
				OnNotice: func(msg string) {
					if p.OnNotice != nil && msg != "" {
						p.OnNotice(msg)
					}
				},
			},
			Root:    data.BlackboardRoot,
			OnClose: func() { updateData(func(d *boardData) { d.BlackboardRoot = nil }) },
		}))
	}

	if removeTaskConfirm != nil {
		tk := removeTaskConfirm
		isArchived := strings.EqualFold(tk.GetStatus(), "archived")
		verbLbl := "Archive"
		msg := "Archive this task and hide it from active columns?"
		if isArchived {
			verbLbl = "Delete"
			msg = "Permanently delete this archived task?"
		} else if tk.GetLive() {
			msg = "A worker is currently running on this task. Archiving stops it and hides the task from active columns."
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "kanban-remove-confirm",
			Title:        verbLbl + " " + tk.GetTitle() + "?",
			Message:      msg,
			ConfirmLabel: verbLbl,
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemoveTaskConfirm(nil) },
			OnConfirm: func() {
				setRemoveTaskConfirm(nil)
				if svcs == nil || svcs.Kanban == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Kanban.Remove(bg, &kanbanv1.RemoveRequest{
						Board:     activeBoardSlug,
						Id:        tk.GetId(),
						Delete:    isArchived,
						RequestId: rand.Text(),
					})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					} else if p.OnNotice != nil {
						note := cmp.Or(resp.GetMessage(), verbLbl+"d "+tk.GetId())
						if resp.GetStopped() && !strings.Contains(strings.ToLower(note), "stopped") {
							note += " Its worker was stopped."
						}
						p.OnNotice(note)
					}
					setSelectedTask("")
					bumpTasksAndDetail(activeBoardSlug)
				}()
			},
		}))
	}

	if taskDialog != nil {
		td := taskDialog
		if td.Tab == "bulk" {
			overlays = append(overlays, KanbanBulkDialog(KanbanBulkDialogProps{
				Runtime:  p.Runtime,
				Viewport: p.Viewport,
				Board:    td.Board,
				Task:     td.Task,
				Tasks:    data.Tasks.GetTasks(),
				Columns:  data.Tasks.GetColumns(),
				OnChange: func() { bumpTasksAndDetail(td.Board) },
				OnClose:  func() { setTaskDialog(nil) },
			}))
		} else {
			overlays = append(overlays, KanbanTaskDialog(KanbanTaskDialogProps{
				Runtime:          p.Runtime,
				Viewport:         p.Viewport,
				Board:            td.Board,
				Task:             td.Task,
				Tab:              td.Tab,
				InitialWorkspace: td.Workspace,
				Tasks:            data.Tasks.GetTasks(),
				OnChange: func(resp *kanbanv1.TaskResponse) {
					updateData(func(d *boardData) {
						if d.TaskDetail.GetTask().GetId() == resp.GetTask().GetId() {
							d.TaskDetail = resp
						}
						d.EventsRev++
					})
					reloadTasks(td.Board, filterRef.Current)
				},
				OnNavigate: p.OnNavigate,
				OnClose:    func() { setTaskDialog(nil) },
			}))
		}
	}

	var wb element.Node
	if p.Embedded || (mode == "kanban" && railCollapsed && p.Viewport.W >= kit.WideFrom) {
		wb = content
	} else {
		wb = kit.SidebarWorkbench(t, "work-split", p.Viewport, "Work", workItems, mode, setMode, nil, content)
	}

	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinHeight: style.Zero,
	}, wb, element.Fragment(overlays...))
})

func boardFilterTasks(tasks []*kanbanv1.Row, query string) []*kanbanv1.Row {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return tasks
	}
	var out []*kanbanv1.Row
	for _, tk := range tasks {
		if strings.Contains(strings.ToLower(tk.GetTitle()), q) ||
			strings.Contains(strings.ToLower(tk.GetId()), q) ||
			strings.Contains(strings.ToLower(tk.GetBody()), q) ||
			strings.Contains(strings.ToLower(tk.GetAssignee()), q) ||
			strings.Contains(strings.ToLower(tk.GetTenant()), q) {
			out = append(out, tk)
		}
	}
	return out
}

func boardResolveSwarmRoot(tk *kanbanv1.Row, detail *kanbanv1.TaskResponse, all []*kanbanv1.Row) *kanbanv1.Row {
	if tk == nil || !strings.HasPrefix(tk.GetRole(), "swarm_") {
		return nil
	}
	if tk.GetRole() == "swarm_root" {
		return tk
	}
	for _, pr := range detail.GetParents() {
		if pr.GetRole() == "swarm_root" {
			return pr
		}
	}
	// Verifier/synthesizer tasks may be 2 hops from the root; fall back to matching swarm root on the board.
	var onlyRoot *kanbanv1.Row
	roots := 0
	for _, other := range all {
		if other.GetRole() == "swarm_root" {
			roots++
			onlyRoot = other
		}
	}
	if roots == 1 {
		return onlyRoot
	}
	return nil
}

func renderKanbanCanvas(
	t style.Theme,
	p BoardViewProps,
	data boardData,
	allTasks []*kanbanv1.Row,
	selectedBoard string,
	setSelectedBoard func(string),
	selectedTask string,
	setSelectedTask func(string),
	newTitle string,
	setNewTitle func(string),
	commentInput string,
	setCommentInput func(string),
	unblockInput string,
	setUnblockInput func(string),
	colPage int,
	setColPage func(int),
	filter boardTaskFilter,
	setFilter func(boardTaskFilter),
	setFilterOpen func(bool),
	setNewTaskOpen func(bool),
	setPlanOpen func(bool),
	inspectOnly bool,
	setInspectOnly func(bool),
	setBoardMenuSection func(string),
	setMoveModal func(*pendingMoveReason),
	setRemoveTaskConfirm func(*kanbanv1.Row),
	setTaskDialog func(*taskDialogTarget),
	setBlackboardRoot func(*kanbanv1.Row),
	onTaskResponse func(*kanbanv1.TaskResponse),
	bumpTasksAndDetail func(string),
	openMoveByVerb func(taskID, verb string),
) element.Node {
	svcs := p.Runtime.Services()
	boardSlug := selectedBoard
	if boardSlug == "" && data.Tasks != nil {
		boardSlug = data.Tasks.GetBoard()
	}

	if !data.Loaded && data.Tasks == nil {
		return kit.LoadingRow(t, "Loading Kanban board...")
	}

	var boardChoices []component.Choice[string]
	if data.Boards != nil {
		for _, b := range data.Boards.GetBoards() {
			if b.GetArchived() {
				continue
			}
			lbl := cmp.Or(b.GetName(), b.GetSlug())
			boardChoices = append(boardChoices, component.Choice[string]{
				Item:  component.Item{Label: lbl},
				Value: b.GetSlug(),
			})
		}
	}

	addTask := func() {
		title := strings.TrimSpace(newTitle)
		if title == "" {
			setNewTaskOpen(true)
			return
		}
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Kanban.Save(bg, &kanbanv1.SaveRequest{
				Board:     boardSlug,
				Title:     &title,
				Session:   p.Runtime.ActiveSessionID(),
				RequestId: rand.Text(),
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setNewTitle("")
			onTaskResponse(resp)
		}()
	}

	cols := []*kanbanv1.Column{
		{Key: "backlog", Label: "Backlog"},
		{Key: "in_progress", Label: "In Progress"},
		{Key: "review", Label: "Review"},
		{Key: "done", Label: "Done"},
	}
	if data.Tasks != nil && len(data.Tasks.GetColumns()) > 0 {
		cols = data.Tasks.GetColumns()
	}

	var activeTask *kanbanv1.Row
	for _, tk := range allTasks {
		if tk.GetId() == selectedTask {
			activeTask = tk
			break
		}
	}
	if activeTask == nil && len(allTasks) > 0 {
		activeTask = allTasks[0]
	}

	availW := p.Viewport.W - 4
	if activeTask != nil && p.Viewport.W >= kit.WideFrom {
		availW = (availW * 3) / 4
	}
	maxCols := availW / 24
	if p.Viewport.W < kit.WideFrom {
		// Narrow viewports (e.g. 80x24) use single-column segmented Kanban to prevent cramped card clipping (TUI_SPEC.md Section 4).
		maxCols = 1
	}
	if maxCols < 1 {
		maxCols = 1
	}
	if maxCols > 4 {
		maxCols = 4
	}
	if maxCols > len(cols) {
		maxCols = len(cols)
	}

	startCol := colPage
	if startCol < 0 {
		startCol = 0
		if activeTask != nil {
			for i, col := range cols {
				if strings.EqualFold(activeTask.GetStatus(), col.GetKey()) {
					startCol = i
					break
				}
			}
		}
	}
	if startCol+maxCols > len(cols) {
		startCol = len(cols) - maxCols
	}
	if startCol < 0 {
		startCol = 0
	}
	visibleCols := cols[startCol : startCol+maxCols]

	var pager element.Node
	if len(cols) > maxCols && p.Viewport.W < kit.WideFrom {
		segOpts := make([]kit.SegmentOption, 0, len(cols))
		for i, col := range cols {
			lbl := col.GetLabel()
			if lbl == "" {
				lbl = col.GetKey()
			}
			segOpts = append(segOpts, kit.SegmentOption{
				ID:    fmt.Sprintf("kanban-col-seg-%d", i),
				Label: lbl,
				Value: strconv.Itoa(i),
			})
		}
		pager = kit.SegmentedBar("kanban-col-tabs", segOpts, strconv.Itoa(startCol), func(v string) {
			if idx, err := strconv.Atoi(v); err == nil {
				setColPage(idx)
			}
		})
	} else if len(cols) > maxCols {
		visSet := make(map[string]bool, len(visibleCols))
		for _, vc := range visibleCols {
			visSet[strings.ToLower(vc.GetKey())] = true
		}
		offscreen := 0
		for _, tk := range allTasks {
			if !visSet[strings.ToLower(tk.GetStatus())] {
				offscreen++
			}
		}
		pagerLbl := fmt.Sprintf("Cols %d–%d of %d", startCol+1, startCol+len(visibleCols), len(cols))
		if p.Viewport.W < kit.WideFrom {
			pagerLbl = fmt.Sprintf("Cols %d–%d/%d", startCol+1, startCol+len(visibleCols), len(cols))
		} else if offscreen > 0 {
			pagerLbl += fmt.Sprintf(" · %d hidden", offscreen)
		}
		pager = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			kit.SecondaryBtn("kanban-prev-cols", "◂", style.ToneAuto, func() {
				next := startCol - 1
				if next < 0 {
					next = 0
				}
				setColPage(next)
			}),
			component.Text(pagerLbl, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			kit.SecondaryBtn("kanban-next-cols", "▸", style.ToneAuto, func() {
				next := startCol + 1
				if next+maxCols > len(cols) {
					next = len(cols) - maxCols
				}
				setColPage(next)
			}),
		)
	}

	filterLbl := "Filter"
	filterTone := style.ToneAuto
	if n := filter.ActiveCount(); n > 0 {
		filterLbl = fmt.Sprintf("Filter (%d)", n)
		filterTone = style.Primary
	}
	filterBtn := kit.SecondaryBtn("kanban-filter-btn", filterLbl, filterTone, func() { setFilterOpen(true) })

	addBtn := kit.SplitButton(kit.SplitButtonProps{
		ID:        "kanban-add-btn",
		Label:     "+ Task",
		OnDefault: addTask,
		Options: []kit.SplitOption{
			{ID: "new-full", Label: "New task...", Run: func() { setNewTaskOpen(true) }},
			{ID: "plan", Label: "Plan triage...", DividerBefore: true, Run: func() { setPlanOpen(true) }},
			{ID: "bulk", Label: "Bulk edit...", Run: func() {
				tid := ""
				if activeTask != nil {
					tid = activeTask.GetId()
				}
				setTaskDialog(&taskDialogTarget{Board: boardSlug, Task: tid, Tab: "bulk"})
			}},
		},
	})

	newInput := component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: "kanban-new-task", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(12)},
				Value: state.Bind(newTitle, setNewTitle),
			},
			Placeholder: "New task title...",
			OnSubmit:    func(string) { addTask() },
		},
	})

	var boardSel element.Node
	if len(boardChoices) > 0 {
		selW := style.Cells(22)
		if p.Viewport.W < kit.WideFrom {
			selW = style.Cells(16)
		}
		boardSel = component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "kanban-board-select", Width: selW, FlexShrink: style.Off},
				Value: state.Bind(boardSlug, setSelectedBoard),
			},
			Choices:     component.Choices[string]{Options: boardChoices},
			Placeholder: "Board",
		})
	}

	var topControls []element.Node
	if boardSel != nil {
		topControls = append(topControls, boardSel)
	}
	topControls = append(topControls, newInput, addBtn, filterBtn)
	if pager != nil {
		topControls = append(topControls, pager)
	}
	bar := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off}, topControls...)

	var banners []element.Node
	if data.KanbanErr != "" {
		banners = append(banners, boardErr(t, data.KanbanErr))
	}
	if filter.ActiveCount() > 0 {
		var chips []string
		if filter.Archived {
			chips = append(chips, "archived shown")
		}
		if q := strings.TrimSpace(filter.Query); q != "" {
			chips = append(chips, `search "`+q+`"`)
		}
		if filter.Assignee != "" {
			chips = append(chips, "assignee "+filter.Assignee)
		}
		if filter.Project != "" {
			chips = append(chips, "project "+filter.Project)
		}
		if tn := strings.TrimSpace(filter.Tenant); tn != "" {
			chips = append(chips, "tenant "+tn)
		}
		if filter.Sort != "" && filter.Sort != "priority-desc" {
			chips = append(chips, "sort "+filter.Sort)
		}
		banners = append(banners, kit.TintBar(t, style.Primary, 1,
			component.Text("Filters: "+strings.Join(chips, " · "), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.SecondaryBtn("kanban-filter-clear", "Clear", style.ToneAuto, func() { setFilter(boardTaskFilter{}) }),
		))
	}
	if data.Tasks != nil && (len(data.Tasks.GetWaits()) > 0 || data.Tasks.GetStuck() != "") {
		hasReady := false
		for _, tk := range data.Tasks.GetTasks() {
			if tk.GetStatus() == "ready" {
				hasReady = true
				break
			}
		}
		if hasReady || data.Tasks.GetStuck() != "" {
			var parts []string
			seenWarn := map[string]bool{}
			addWarn := func(msg string) {
				if msg != "" && !seenWarn[msg] {
					seenWarn[msg] = true
					parts = append(parts, msg)
				}
			}
			if data.Tasks.GetStuck() != "" {
				addWarn(boardConciseStuck(data.Tasks.GetStuck()))
			}
			for _, w := range data.Tasks.GetWaits() {
				if w != "" {
					addWarn(boardConciseWait(w))
				}
			}
			var warnActs []element.Node
			warnActs = append(warnActs, kit.SecondaryBtn("kanban-waits-workers", "Workers", style.ToneAuto, func() {
				setBoardMenuSection("workers")
			}))
			if p.OnNavigate != nil {
				warnActs = append(warnActs, kit.SecondaryBtn("kanban-waits-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.ResolveConfigRoute("kanban", "kanban"))
				}))
			}
			banners = append(banners, kit.TintBar(t, style.Warning, 1,
				append([]element.Node{
					component.Text(strings.Join(parts, " · "), style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				}, warnActs...)...,
			))
		}
	}

	var colNodes []element.Node
	for _, col := range visibleCols {
		var cards []element.Node
		count := 0
		for _, tk := range allTasks {
			if !strings.EqualFold(tk.GetStatus(), col.GetKey()) {
				continue
			}
			count++
			task := tk
			isSel := activeTask != nil && task.GetId() == activeTask.GetId()
			meta := task.GetId()
			if task.GetAssignee() != "" {
				meta += " · " + task.GetAssignee()
			}
			if task.GetLive() {
				meta += " · live"
			}
			titleWrap := style.WrapWord
			if p.Viewport.H > 0 && p.Viewport.H <= 24 {
				titleWrap = style.WrapTruncate
			}
			cardContent := []element.Node{
				component.Text(task.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: titleWrap}),
				component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}),
			}
			var card *element.Element
			if isSel {
				card = kit.TintPanel(t, style.Primary, 1, 0, cardContent...)
			} else {
				card = kit.StillPanel(t, 1, 1, 0, cardContent...)
			}
			cards = append(cards, component.Col(component.Props{
				ID:         "task-card-" + task.GetId(),
				Label:      task.GetTitle(),
				Role:       "button",
				Focusable:  true,
				Width:      style.Full,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				OnClick:    func(*event.MouseEvent) { setSelectedTask(task.GetId()) },
				OnKeyDown: func(ev *event.KeyEvent) {
					if ev.Mod != 0 || ev.Repeat {
						return
					}
					if ev.Key == event.KeyEnter || ev.Key == event.KeySpace {
						ev.PreventDefault()
						ev.StopPropagation()
						setSelectedTask(task.GetId())
					}
				},
			}, card))
		}
		if len(cards) == 0 {
			cards = append(cards, component.Text("No tasks", style.Style{FG: t.FGSecondary}))
		}
		colHead := component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            1,
			FlexShrink:     style.Off,
		},
			component.Text(col.GetLabel(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
			component.Text(fmt.Sprintf("%d", count), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		)
		colNodes = append(colNodes, component.Card(component.CardProps{
			Props: component.Props{
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
				Height:    style.Full,
			},
			Parts: component.Parts{Header: colHead},
		}, component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, cards...),
		)))
	}

	columnsRow := component.Row(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinHeight: style.Zero,
		Gap:       1,
	}, colNodes...)

	buildInspector := func(tk *kanbanv1.Row, grow bool) element.Node {
		var detail *kanbanv1.TaskResponse
		if data.TaskDetail != nil && data.TaskDetail.GetTask() != nil && data.TaskDetail.GetTask().GetId() == tk.GetId() {
			detail = data.TaskDetail
		}

		// Strictly use server-declared legal Moves — NEVER fabricate verbs.
		moves := tk.GetMoves()
		if len(moves) == 0 && detail != nil {
			moves = detail.GetMoves()
		}

		runMove := func(mv *kanbanv1.Move) {
			if svcs == nil || svcs.Kanban == nil || mv == nil {
				return
			}
			if boardMoveNeedsDialog(mv) {
				setMoveModal(&pendingMoveReason{Board: boardSlug, Task: tk, Move: mv})
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
				defer cancel()
				resp, err := svcs.Kanban.Move(bg, &kanbanv1.MoveRequest{
					Board:     boardSlug,
					Id:        tk.GetId(),
					Verb:      mv.GetVerb(),
					RequestId: rand.Text(),
				})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if p.OnNotice != nil && resp.GetMessage() != "" {
					p.OnNotice(resp.GetMessage())
				}
				onTaskResponse(resp)
			}()
		}

		var unblockMove *kanbanv1.Move
		var moveBtns []element.Node
		for _, m := range moves {
			mv := m
			if mv == nil || mv.GetVerb() == "" || strings.EqualFold(mv.GetVerb(), "archive") || strings.EqualFold(mv.GetTo(), "archived") {
				continue
			}
			if strings.EqualFold(mv.GetVerb(), "unblock") {
				unblockMove = mv
			}
			lbl := cmp.Or(strings.TrimSpace(mv.GetTitle()), mv.GetVerb())
			tone := style.ToneAuto
			switch mv.GetTo() {
			case "in_progress", "running", "ready":
				tone = style.Primary
			case "done":
				tone = style.Success
			case "blocked":
				tone = style.Warning
			}
			moveBtns = append(moveBtns, kit.SecondaryBtn("tk-mv-"+mv.GetVerb(), lbl, tone, func() { runMove(mv) }))
		}
		if tk.GetLive() && svcs != nil && svcs.Kanban != nil {
			moveBtns = append(moveBtns, kit.SecondaryBtn("tk-reclaim-"+tk.GetId(), "Reclaim", style.Warning, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Kanban.Reclaim(bg, &kanbanv1.ReclaimRequest{
						Board:     boardSlug,
						Id:        tk.GetId(),
						RequestId: rand.Text(),
					})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice(cmp.Or(resp.GetMessage(), "Reclaimed "+tk.GetId()))
					}
					onTaskResponse(resp)
				}()
			}))
		}
		if swarmRoot := boardResolveSwarmRoot(tk, detail, data.Tasks.GetTasks()); swarmRoot != nil {
			root := swarmRoot
			moveBtns = append(moveBtns, kit.SecondaryBtn("tk-open-blackboard", "Blackboard", style.ToneAuto, func() {
				setBlackboardRoot(root)
			}))
		}
		if sid := tk.GetSession(); sid != "" && p.OnNavigate != nil {
			moveBtns = append(moveBtns, kit.SecondaryBtn("tk-open-session", "Open session", style.ToneAuto, func() {
				boardOpenChat(p.Runtime, p.OnNavigate, sid)
			}))
		}
		var editBtn element.Node
		if svcs != nil && svcs.Kanban != nil {
			openTab := func(tab string) func() {
				return func() { setTaskDialog(&taskDialogTarget{Board: boardSlug, Task: tk.GetId(), Tab: tab}) }
			}
			var editOpts []kit.SplitOption
			for _, o := range taskDialogTabs {
				editOpts = append(editOpts, kit.SplitOption{ID: o.Value, Label: o.Label, Run: openTab(o.Value)})
			}
			editOpts = append(editOpts, kit.SplitOption{ID: "bulk", Label: "Bulk edit...", DividerBefore: true, Run: openTab("bulk")})
			editBtn = kit.SplitButton(kit.SplitButtonProps{
				ID:        "tk-edit",
				Label:     "Edit",
				OnDefault: openTab("setup"),
				Options:   editOpts,
			})
			rmLbl := "Archive"
			if strings.EqualFold(tk.GetStatus(), "archived") {
				rmLbl = "Delete"
			}
			moveBtns = append(moveBtns, kit.SecondaryBtn("tk-rm-"+tk.GetId(), rmLbl, style.Danger, func() {
				setRemoveTaskConfirm(tk)
			}))
		}

		postComment := func() {
			txt := strings.TrimSpace(commentInput)
			if txt == "" || svcs == nil || svcs.Kanban == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.Kanban.Comment(bg, &kanbanv1.CommentRequest{
					Board:     boardSlug,
					Id:        tk.GetId(),
					Text:      txt,
					RequestId: rand.Text(),
				})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				setCommentInput("")
				onTaskResponse(resp)
			}()
		}

		bodyNodes := []element.Node{
			component.Text(tk.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}),
			kit.StatusDot(t.Primary, t.FGSecondary, fmt.Sprintf("%s · %s", tk.GetId(), tk.GetStatus())),
			kit.TextOrNil(taskSetupLine(tk), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		}

		// Blocked question banner + inline answer & unblock flow.
		if strings.EqualFold(tk.GetStatus(), "blocked") {
			asksInput := strings.EqualFold(tk.GetBlockKind(), "needs_input")
			blockHeading := "Blocked"
			if tk.GetBlockKind() != "" {
				blockHeading = "Blocked · " + boardBlockKindLabel(tk.GetBlockKind())
			}
			whyTxt := cmp.Or(data.BlockedReason, detail.GetLatestSummary(), tk.GetLastError())
			blkNodes := []element.Node{
				component.Text(blockHeading, style.Style{FG: t.Warning, Attrs: style.Bold}),
			}
			if whyTxt != "" {
				blkNodes = append(blkNodes, component.Text(whyTxt, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
			}
			if unblockMove != nil && svcs != nil && svcs.Kanban != nil {
				submitUnblock := func() {
					ans := strings.TrimSpace(unblockInput)
					if (asksInput || unblockMove.GetReasonRequired()) && ans == "" {
						if p.OnNotice != nil {
							p.OnNotice("Enter an answer to unblock this task")
						}
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
						defer cancel()
						resp, err := svcs.Kanban.Move(bg, &kanbanv1.MoveRequest{
							Board:     boardSlug,
							Id:        tk.GetId(),
							Verb:      "unblock",
							Reason:    ans,
							RequestId: rand.Text(),
						})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						setUnblockInput("")
						if p.OnNotice != nil && resp.GetMessage() != "" {
							p.OnNotice(resp.GetMessage())
						}
						onTaskResponse(resp)
					}()
				}
				btnLbl := "Unblock"
				ph := "What changed..."
				if asksInput {
					btnLbl = "Answer"
					ph = "Write your answer..."
				}
				blkNodes = append(blkNodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						boardAutoTextArea("tk-unblock-input", unblockInput, setUnblockInput, ph, 1, 6, false, false, true, true, submitUnblock),
					),
					kit.PrimaryBtn("tk-unblock-btn", btnLbl, style.Primary, submitUnblock),
				))
			}
			bodyNodes = append(bodyNodes, kit.TintPanel(t, style.Warning, 2, 0, blkNodes...))
		}

		bodyNodes = append(bodyNodes,
			kit.TextOrNil(tk.GetBody(), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.TextOrNil(tk.GetResult(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		)
		if tk.GetResult() == "" && detail != nil {
			if sum := strings.TrimSpace(detail.GetLatestSummary()); sum != "" {
				bodyNodes = append(bodyNodes, component.Text("Latest summary: "+sum, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
		bodyNodes = append(bodyNodes, kit.TextOrNil(tk.GetLastError(), style.Style{FG: t.Danger, TextWrap: style.WrapWord}))

		if len(moveBtns) > 0 {
			bodyNodes = append(bodyNodes, kit.Hairline(t, 0), component.Row(component.Props{Gap: 1, FlexWrap: style.On}, moveBtns...))
		}

		// Task diagnostics warnings with clickable remedies.
		if detail != nil && len(detail.GetWarnings()) > 0 {
			for i, w := range detail.GetWarnings() {
				bodyNodes = append(bodyNodes, boardRenderWarningCard(t, w, boardWarningHandlers{
					Prefix:     fmt.Sprintf("tk-warn-%s-%d", tk.GetId(), i),
					Board:      boardSlug,
					TaskID:     tk.GetId(),
					Runtime:    p.Runtime,
					OnNavigate: p.OnNavigate,
					OnNotice:   p.OnNotice,
					OnReload:   func() { bumpTasksAndDetail(boardSlug) },
					OnOpenTab: func(taskID, tab, ws string) {
						setTaskDialog(&taskDialogTarget{Board: boardSlug, Task: taskID, Tab: tab, Workspace: ws})
					},
					OnOpenBoard: setBoardMenuSection,
					OnFocusNote: func(string) {
						if p.OnNotice != nil {
							p.OnNotice("Add a comment below to update this task")
						}
					},
					OnOpenMove: openMoveByVerb,
				}))
			}
		}

		// Rich task metadata facts.
		var metaFacts [][2]string
		if tk.GetPriority() != 0 {
			metaFacts = append(metaFacts, [2]string{"Priority", strconv.Itoa(int(tk.GetPriority()))})
		}
		if tk.GetProject() != "" {
			metaFacts = append(metaFacts, [2]string{"Project", tk.GetProject()})
		}
		if len(tk.GetSkills()) > 0 {
			metaFacts = append(metaFacts, [2]string{"Skills", strings.Join(tk.GetSkills(), ", ")})
		}
		if len(tk.GetWritable()) > 0 {
			metaFacts = append(metaFacts, [2]string{"Writable", strings.Join(tk.GetWritable(), ", ")})
		}
		if tk.GetContract() != "" {
			metaFacts = append(metaFacts, [2]string{"Repository scope", tk.GetContract()})
		}
		if tk.GetGoal() {
			gTxt := "Enabled"
			if tk.GetGoalTurns() > 0 {
				gTxt = fmt.Sprintf("Up to %s", kit.Plural(int(tk.GetGoalTurns()), "turn", "turns"))
			}
			metaFacts = append(metaFacts, [2]string{"Goal loop", gTxt})
		}
		if tk.GetMaxRuntimeSeconds() > 0 {
			metaFacts = append(metaFacts, [2]string{"Time limit", kit.FormatDurationShort(time.Duration(tk.GetMaxRuntimeSeconds()) * time.Second)})
		}
		if detail != nil && detail.GetRetries() > 0 {
			rTxt := kit.Plural(int(detail.GetRetries()), "failure", "failures")
			if detail.GetRetriesFrom() != "" {
				rTxt += " (" + detail.GetRetriesFrom() + ")"
			}
			metaFacts = append(metaFacts, [2]string{"Retry limit", rTxt})
		}
		if tk.GetFailures() > 0 {
			metaFacts = append(metaFacts, [2]string{"Failures", strconv.Itoa(int(tk.GetFailures()))})
		}
		if tk.GetUntil() != nil {
			metaFacts = append(metaFacts, [2]string{"Wakes at", boardFormatTimestamp(tk.GetUntil())})
		}
		if tk.GetTenant() != "" {
			metaFacts = append(metaFacts, [2]string{"Tenant", tk.GetTenant()})
		}
		if tk.GetParents() > 0 || tk.GetChildren() > 0 {
			var depParts []string
			if tk.GetParents() > 0 {
				depParts = append(depParts, "depends on "+strconv.Itoa(int(tk.GetParents())))
			}
			if tk.GetChildren() > 0 {
				depParts = append(depParts, "blocks "+strconv.Itoa(int(tk.GetChildren())))
			}
			metaFacts = append(metaFacts, [2]string{"Dependencies", strings.Join(depParts, " · ")})
		}
		if tk.GetCreatedBy() != "" {
			metaFacts = append(metaFacts, [2]string{"Created by", tk.GetCreatedBy()})
		}
		if ts := boardFormatTimestamp(tk.GetCreated()); ts != "" {
			metaFacts = append(metaFacts, [2]string{"Created", ts})
		}
		if ts := boardFormatTimestamp(tk.GetStarted()); ts != "" {
			metaFacts = append(metaFacts, [2]string{"Started", ts})
		}
		if ts := boardFormatTimestamp(tk.GetCompleted()); ts != "" {
			metaFacts = append(metaFacts, [2]string{"Completed", ts})
		}
		if factsNode := boardFacts(t, metaFacts...); factsNode != nil {
			bodyNodes = append(bodyNodes, kit.Hairline(t, 0), factsNode)
		}

		if detail != nil && len(detail.GetComments()) > 0 {
			bodyNodes = append(bodyNodes, kit.Hairline(t, 0))
			bodyNodes = append(bodyNodes, component.Text(fmt.Sprintf("Comments (%d)", len(detail.GetComments())), style.Style{FG: t.FGSecondary, Attrs: style.Bold}))
			var commentRows []element.Node
			for _, cm := range detail.GetComments() {
				if cm == nil {
					continue
				}
				author := cmp.Or(cm.GetAuthor(), "note")
				commentRows = append(commentRows, component.Text(author+": "+cm.GetBody(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			bodyNodes = append(bodyNodes, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, boardSeparateWithHairlines(t, 0, commentRows)...))
		}
		if svcs != nil && svcs.Kanban != nil {
			bodyNodes = append(bodyNodes, kit.Hairline(t, 0), component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					boardAutoTextArea("tk-comment-input", commentInput, setCommentInput, "Add comment...", 1, 6, false, false, false, true, postComment),
				),
				kit.SecondaryBtn("tk-comment-send", "Post", style.ToneAuto, postComment),
			))
		}

		if grow {
			return component.Card(component.CardProps{
				Props: component.Props{Width: style.Full, Height: style.Full},
				Parts: component.Parts{Header: kit.SectionHead(t, "Task details", "", editBtn)},
			}, component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
				component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, bodyNodes...),
			))
		}
		return kit.GroupCard(t, "Selected task", tk.GetId(), editBtn, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, bodyNodes...))
	}

	var body element.Node = columnsRow
	if activeTask != nil {
		if p.Viewport.W >= kit.WideFrom {
			body = component.Row(component.Props{
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinHeight: style.Zero,
				Gap:       1,
			},
				component.Box(component.Props{FlexGrow: 10, FlexBasis: style.Zero, MinWidth: style.Zero, Height: style.Full}, columnsRow),
				component.Box(component.Props{FlexGrow: 4, FlexBasis: style.Zero, MinWidth: style.Cells(34), Height: style.Full}, buildInspector(activeTask, true)),
			)
		} else if inspectOnly {
			body = component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
				component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
					buildInspector(activeTask, false),
				),
			)
		} else {
			colBox := component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Cells(10), MinHeight: style.Cells(10), FlexShrink: style.Off}
			if p.Viewport.H <= 24 {
				colBox = component.Props{Width: style.Full, Height: style.Cells(10), FlexShrink: style.Off}
			}
			body = component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
				component.Col(component.Props{Width: style.Full, MinHeight: style.Full, Gap: 1, FlexShrink: style.Off},
					component.Col(colBox, columnsRow),
					buildInspector(activeTask, false),
				),
			)
		}
	}

	canvasNodes := []element.Node{bar}
	canvasNodes = append(canvasNodes, banners...)
	canvasNodes = append(canvasNodes, body)
	return component.Col(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Right: 1},
		Gap:       1,
	}, canvasNodes...)
}
