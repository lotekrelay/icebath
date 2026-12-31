package views

import (
	"context"
	"fmt"
	"io"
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
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type boardData struct {
	Rev           uint64
	Loaded        bool
	Boards        *kanbanv1.BoardsResponse
	Tasks         *kanbanv1.TasksResponse
	TaskDetail    *kanbanv1.TaskResponse
	Projects      *projectsv1.ListResponse
	Worktrees     *worktreesv1.ListResponse
	WorktreeAudit *worktreesv1.AuditResponse
	Verify        *verifyv1.StatusResponse
	VerifyBusy    bool
	VerifyLive    string
	VerifyReport  *verifyv1.Report
	Err           string
}

type pendingMoveReason struct {
	Board string
	Task  *kanbanv1.Row
	Move  *kanbanv1.Move
}

// BoardViewProps configures the Spatial Kanban, Projects, Worktrees & Verify view (Archetype B).
type BoardViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	OnNotice   func(string)
}

// BoardView renders the spatial Kanban board (real server-declared Moves, task details + comments, live board events)
// plus Projects, Worktrees, and live streaming Verify modes via a uniform 3-row SegmentedBar.
var BoardView = component.New(func(c *state.Ctx, p BoardViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	resolveMode := func(sec string) string {
		switch sec {
		case "projects", "goals":
			return "projects"
		case "worktrees":
			return "worktrees"
		case "verify":
			return "verify"
		default:
			return "kanban"
		}
	}
	initMode := resolveMode(p.InitialSec)
	mode, setMode := state.UseState(c, initMode)
	selectedBoard, setSelectedBoard := state.UseState(c, "")
	selectedTask, setSelectedTask := state.UseState(c, "")
	newTitle, setNewTitle := state.UseState(c, "")
	commentInput, setCommentInput := state.UseState(c, "")
	colPage, setColPage := state.UseState(c, -1) // -1 auto-centers on active task's column
	moveModal, setMoveModal := state.UseState[*pendingMoveReason](c, nil)
	moveReasonVal, setMoveReasonVal := state.UseState(c, "")
	removeTaskConfirm, setRemoveTaskConfirm := state.UseState[*kanbanv1.Row](c, nil)
	pruneConfirm, setPruneConfirm := state.UseState(c, false)
	newProjName, setNewProjName := state.UseState(c, "")

	updateData := func(fn func(*boardData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reloadTasks := func(boardSlug string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			tsks, err := svcs.Kanban.Tasks(bg, &kanbanv1.TasksRequest{Board: boardSlug})
			updateData(func(d *boardData) {
				d.Loaded = true
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.Err = ""
					d.Tasks = tsks
				}
			})
		}()
	}

	reloadAll := func(boardSlug string) {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *boardData) { d.Loaded = true })
			return
		}
		cwd := p.Runtime.CWD()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var brds *kanbanv1.BoardsResponse
			var tsks *kanbanv1.TasksResponse
			var projs *projectsv1.ListResponse
			var wts *worktreesv1.ListResponse
			var wtAud *worktreesv1.AuditResponse
			var ver *verifyv1.StatusResponse

			if svcs.Kanban != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					brds, _ = svcs.Kanban.Boards(bg, &kanbanv1.BoardsRequest{})
					slug := boardSlug
					if slug == "" && brds != nil {
						slug = brds.GetCurrent()
					}
					tsks, _ = svcs.Kanban.Tasks(bg, &kanbanv1.TasksRequest{Board: slug})
				}()
			}
			if svcs.Projects != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					projs, _ = svcs.Projects.List(bg, &projectsv1.ListRequest{})
				}()
			}
			if svcs.Worktrees != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					wts, _ = svcs.Worktrees.List(bg, &worktreesv1.ListRequest{Directory: cwd})
					wtAud, _ = svcs.Worktrees.Audit(bg, &worktreesv1.AuditRequest{Directory: cwd})
				}()
			}
			if svcs.Verify != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ver, _ = svcs.Verify.Status(bg, &verifyv1.StatusRequest{Cwd: cwd})
				}()
			}
			wg.Wait()
			updateData(func(d *boardData) {
				d.Loaded = true
				if brds != nil {
					d.Boards = brds
				}
				if tsks != nil {
					d.Tasks = tsks
				}
				d.Projects = projs
				d.Worktrees = wts
				d.WorktreeAudit = wtAud
				d.Verify = ver
			})
		}()
	}

	selectBoard := func(slug string) {
		setSelectedBoard(slug)
		setSelectedTask("")
		setColPage(-1)
		updateData(func(d *boardData) { d.TaskDetail = nil })
	}

	state.UseEffect(c, func() state.Cleanup {
		reloadAll(selectedBoard)
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		fb := cli.FollowBoards(p.Runtime.Ctx(), &kanbanv1.BoardsRequest{}, func(resp *kanbanv1.BoardsResponse) {
			updateData(func(d *boardData) { d.Boards = resp })
		}, icebath.FollowOptions{})
		curSlug := selectedBoard
		fe := cli.FollowBoardEvents(p.Runtime.Ctx(), &kanbanv1.WatchEventsRequest{Board: curSlug}, func(*kanbanv1.Event) {
			reloadTasks(curSlug)
		}, func() {
			reloadTasks(curSlug)
		}, icebath.FollowOptions{})
		return func() {
			fb.Stop()
			fe.Stop()
		}
	}, state.On(p.Runtime, selectedBoard, shellSnap.Profile))

	// Load full task detail (body, comments, warnings) whenever selected task changes.
	activeBoardSlug := selectedBoard
	if activeBoardSlug == "" && data.Tasks != nil {
		activeBoardSlug = data.Tasks.GetBoard()
	}
	resolvedTaskID := selectedTask
	if resolvedTaskID == "" && data.Tasks != nil && len(data.Tasks.GetTasks()) > 0 {
		resolvedTaskID = data.Tasks.GetTasks()[0].GetId()
	}
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || resolvedTaskID == "" {
			updateData(func(d *boardData) { d.TaskDetail = nil })
			return nil
		}
		tid := resolvedTaskID
		bslug := activeBoardSlug
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Kanban.Task(bg, &kanbanv1.TaskRequest{Board: bslug, Id: tid})
			if err == nil && resp != nil {
				updateData(func(d *boardData) { d.TaskDetail = resp })
			}
		}()
		return nil
	}, state.On(p.Runtime, activeBoardSlug, resolvedTaskID))

	state.UseEffect(c, func() state.Cleanup {
		setMode(resolveMode(p.InitialSec))
		return nil
	}, state.On(p.InitialSec, p.NavSeq))

	svcs := p.Runtime.Services()

	toolbar := component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Padding:        style.Edges{Right: 1},
		Gap:            2,
		FlexShrink:     style.Off,
	},
		kit.SegmentedBar("board-mode", []kit.SegmentOption{
			{Label: "Kanban", Value: "kanban"},
			{Label: "Projects", Value: "projects"},
			{Label: "Worktrees", Value: "worktrees"},
			{Label: "Verify", Value: "verify"},
		}, mode, setMode),
		kit.SecondaryBtn("board-refresh", "Refresh", style.ToneAuto, func() { reloadAll(selectedBoard) }),
	)

	var content element.Node
	switch mode {
	case "projects":
		var rows []element.Node
		createProj := func() {
			name := strings.TrimSpace(newProjName)
			if name == "" || svcs == nil || svcs.Projects == nil {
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
					Name:    name,
					Folders: folders,
					Use:     true,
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
				reloadAll(selectedBoard)
			}()
		}
		if svcs != nil && svcs.Projects != nil {
			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "proj-new-name", FlexGrow: 1, FlexBasis: style.Zero},
							Value: state.Bind(newProjName, setNewProjName),
						},
						Placeholder: "New project name (uses current workspace folder)...",
						OnSubmit:    func(string) { createProj() },
					},
				}),
				kit.PrimaryBtn("proj-create-btn", "+ New project", style.Primary, createProj),
			))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading projects..."))
		} else if data.Projects == nil || len(data.Projects.GetProjects()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No projects yet", "Projects organize directories, boards, and shared context.", nil))
		} else {
			activeID := data.Projects.GetActive()
			var cardRows []element.Node
			for _, pr := range data.Projects.GetProjects() {
				proj := pr
				isActive := activeID != "" && (proj.GetId() == activeID || proj.GetSlug() == activeID)
				dot := t.FGDisabled
				meta := fmt.Sprintf("%s · %d boards", proj.GetSlug(), len(proj.GetBoards()))
				if isActive {
					dot = t.Success
					meta = proj.GetSlug() + " · active · " + fmt.Sprintf("%d boards", len(proj.GetBoards()))
				}
				var right []element.Node
				if !isActive && svcs != nil && svcs.Projects != nil {
					pid := proj.GetId()
					pname := proj.GetName()
					right = append(right, kit.SecondaryBtn("proj-use-"+pid, "Use", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Projects.Use(bg, &projectsv1.UseRequest{Project: pid}); err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Switched to project " + pname)
							}
							reloadAll(selectedBoard)
						}()
					}))
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, proj.GetName(), meta, proj.GetDescription(), right...))
			}
			if card := kit.GroupCard(t, "Projects", fmt.Sprintf("%d projects", len(cardRows)), nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		content = kit.ScrollBody(false, rows...)

	case "worktrees":
		var rows []element.Node
		var wtHeadActs []element.Node
		if svcs != nil && svcs.Worktrees != nil && data.Worktrees != nil && len(data.Worktrees.GetLines()) > 0 {
			wtHeadActs = append(wtHeadActs, kit.SecondaryBtn("wt-prune", "Prune clean", style.Danger, func() {
				setPruneConfirm(true)
			}))
		}
		rows = append(rows, kit.SectionHead(t, "Worktrees", p.Runtime.CWD(), wtHeadActs...))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading worktrees..."))
		} else if data.Worktrees == nil || len(data.Worktrees.GetLines()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No active worktrees", "Git worktrees created for isolated tasks appear here.", nil))
		} else {
			var lineNodes []element.Node
			for _, ln := range data.Worktrees.GetLines() {
				lineNodes = append(lineNodes, component.Text(ln, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
			}
			repoTitle := data.Worktrees.GetRepo()
			if repoTitle == "" {
				repoTitle = "Repository"
			}
			rows = append(rows, kit.GroupCard(t, repoTitle, fmt.Sprintf("%d worktrees", len(lineNodes)), nil,
				component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lineNodes...),
			))
			if aud := data.WorktreeAudit; aud != nil && (len(aud.GetTrees()) > 0 || len(aud.GetBranches()) > 0 || len(aud.GetArchives()) > 0) {
				summary := fmt.Sprintf("%d tracked worktrees · %d local branches · %d archived",
					len(aud.GetTrees()), len(aud.GetBranches()), len(aud.GetArchives()))
				rows = append(rows, kit.GroupCard(t, "Audit summary", "", nil,
					component.Text(summary, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				))
			}
		}
		content = kit.ScrollBody(false, rows...)

	case "verify":
		var rows []element.Node
		statusTxt := "Idle"
		if data.VerifyLive != "" {
			statusTxt = data.VerifyLive
		} else if data.Verify != nil && data.Verify.GetStatus() != "" {
			statusTxt = data.Verify.GetStatus()
		}
		var acts []element.Node
		if data.VerifyBusy {
			acts = append(acts, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		acts = append(acts, kit.PrimaryBtn("verify-run", "Run verify", style.Primary, func() {
			if svcs == nil || svcs.Verify == nil || data.VerifyBusy {
				return
			}
			cwd := p.Runtime.CWD()
			updateData(func(d *boardData) {
				d.VerifyBusy = true
				d.VerifyLive = "Running verification..."
			})
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 90*time.Second)
				defer cancel()
				stream, err := svcs.Verify.Run(bg, &verifyv1.RunRequest{Folder: cwd})
				if err != nil {
					updateData(func(d *boardData) { d.VerifyBusy = false; d.VerifyLive = "" })
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				defer stream.Close()
				var finalRep *verifyv1.Report
				for {
					ev, recvErr := stream.Receive()
					if recvErr != nil {
						if recvErr != io.EOF && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(recvErr).Message)
						}
						break
					}
					if s := ev.GetStatus(); s != "" {
						updateData(func(d *boardData) { d.VerifyLive = s })
					}
					if rep := ev.GetReport(); rep != nil {
						finalRep = rep
						updateData(func(d *boardData) { d.VerifyReport = rep })
					}
				}
				updateData(func(d *boardData) { d.VerifyBusy = false })
				if p.OnNotice != nil {
					if finalRep != nil && finalRep.GetOk() {
						p.OnNotice("Verification passed")
					} else if finalRep != nil {
						p.OnNotice("Verification finished with failures")
					} else {
						p.OnNotice("Verification completed")
					}
				}
				reloadAll(selectedBoard)
			}()
		}))
		rows = append(rows, kit.SectionHead(t, "Verification", statusTxt, acts...))
		if data.Verify != nil && len(data.Verify.GetChangedPaths()) > 0 {
			rows = append(rows, kit.TintBar(t, style.Warning, 2,
				component.Text(fmt.Sprintf("%d files modified since last verification", len(data.Verify.GetChangedPaths())), style.Style{FG: t.Warning}),
			))
		}
		if data.VerifyReport != nil {
			rep := data.VerifyReport
			verdictDot := t.Danger
			verdictTxt := "Failed"
			if rep.GetOk() {
				verdictDot = t.Success
				verdictTxt = "Passed"
			}
			var phaseRows []element.Node
			for _, ph := range rep.GetPhases() {
				pDot := t.Danger
				pState := fmt.Sprintf("exit %d · %.1fs", ph.GetExitCode(), ph.GetSeconds())
				if ph.GetOk() {
					pDot = t.Success
					pState = fmt.Sprintf("ok · %.1fs", ph.GetSeconds())
				} else if ph.GetTimedOut() {
					pState = "timed out"
				}
				desc := ph.GetCommand()
				if tail := strings.TrimSpace(ph.GetTail()); tail != "" && !ph.GetOk() {
					desc = desc + "\n" + tail
				}
				phaseRows = append(phaseRows, kit.DotListRow(t, pDot, ph.GetPhase(), pState, desc))
			}
			if card := kit.GroupCard(t, "Latest run", rep.GetRoot(), kit.StatusDot(verdictDot, t.FGSecondary, verdictTxt), phaseRows...); card != nil {
				rows = append(rows, card)
			}
		} else if data.Verify != nil && data.Verify.GetEvidence() != nil {
			ev := data.Verify.GetEvidence()
			rows = append(rows, kit.GroupCard(t, "Last verification", ev.GetCreatedAt(), nil,
				kit.DotListRow(t, t.Primary, ev.GetCommand(), fmt.Sprintf("exit %d · %s", ev.GetExitCode(), strings.ToLower(ev.GetStatus())), ev.GetOutputSummary()),
			))
		} else if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Checking verification status..."))
		} else {
			rows = append(rows, kit.EmptyState(t, "No verification run yet", "Checks build, tests, and workspace health.", nil))
		}
		content = kit.ScrollBody(false, rows...)

	default:
		content = renderKanbanCanvas(
			t, p, data, selectedBoard, selectBoard, selectedTask, setSelectedTask,
			newTitle, setNewTitle, commentInput, setCommentInput,
			colPage, setColPage, setMoveModal, setMoveReasonVal, setRemoveTaskConfirm, reloadTasks,
		)
	}

	rootNodes := []element.Node{toolbar, content}

	// Move Reason Modal (when server Move.Asks / ReasonRequired is true)
	if moveModal != nil {
		mm := moveModal
		reasonLabel := mm.Move.GetReason()
		if reasonLabel == "" {
			reasonLabel = "Reason"
		}
		title := mm.Move.GetTitle()
		if title == "" {
			title = mm.Move.GetVerb()
		}
		submitMove := func() {
			if mm.Move.GetReasonRequired() && strings.TrimSpace(moveReasonVal) == "" {
				if p.OnNotice != nil {
					p.OnNotice(reasonLabel + " is required")
				}
				return
			}
			reason := strings.TrimSpace(moveReasonVal)
			setMoveModal(nil)
			setMoveReasonVal("")
			if svcs == nil || svcs.Kanban == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Kanban.Move(bg, &kanbanv1.MoveRequest{
					Board:  mm.Board,
					Id:     mm.Task.GetId(),
					Verb:   mm.Move.GetVerb(),
					Reason: reason,
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				reloadTasks(mm.Board)
			}()
		}
		rootNodes = append(rootNodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "kanban-move-dialog",
			Title:    title + " · " + mm.Task.GetId(),
			Subtitle: mm.Move.GetAbout(),
			MaxWidth: 60,
			OnClose:  func() { setMoveModal(nil); setMoveReasonVal("") },
			Actions: []element.Node{
				kit.SecondaryBtn("kanban-move-cancel", "Cancel", style.ToneAuto, func() { setMoveModal(nil); setMoveReasonVal("") }),
				kit.PrimaryBtn("kanban-move-submit", title, style.Primary, submitMove),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text(reasonLabel, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "kanban-move-reason",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: true,
						},
						Value: state.Bind(moveReasonVal, setMoveReasonVal),
					},
					Placeholder: "Enter " + strings.ToLower(reasonLabel) + "...",
					OnSubmit:    func(string) { submitMove() },
				},
			}),
		)))
	}

	// Archive / Remove Task Confirm Dialog
	if removeTaskConfirm != nil {
		tk := removeTaskConfirm
		isArchived := strings.EqualFold(tk.GetStatus(), "archived")
		verbLbl := "Archive"
		msg := "Archive this task and hide it from active columns?"
		if isArchived {
			verbLbl = "Delete"
			msg = "Permanently delete this archived task?"
		}
		rootNodes = append(rootNodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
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
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Kanban.Remove(bg, &kanbanv1.RemoveRequest{
						Board:  activeBoardSlug,
						Id:     tk.GetId(),
						Delete: isArchived,
					})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice(verbLbl + "d " + tk.GetId())
					}
					setSelectedTask("")
					reloadTasks(activeBoardSlug)
				}()
			},
		}))
	}

	// Worktree Prune Confirm Dialog
	if pruneConfirm {
		rootNodes = append(rootNodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "wt-prune-confirm",
			Title:        "Prune clean worktrees?",
			Message:      "This removes merged and idle worktrees with no unsaved changes. Worktrees with uncommitted edits are preserved.",
			ConfirmLabel: "Prune",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setPruneConfirm(false) },
			OnConfirm: func() {
				setPruneConfirm(false)
				if svcs == nil || svcs.Worktrees == nil {
					return
				}
				cwd := p.Runtime.CWD()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Worktrees.Prune(bg, &worktreesv1.PruneRequest{Directory: cwd})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						if len(resp.GetActions()) > 0 {
							p.OnNotice(resp.GetActions()[0])
						} else {
							p.OnNotice("Worktree prune complete")
						}
					}
					reloadAll(selectedBoard)
				}()
			},
		}))
	}

	return component.Col(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Top: 1},
		Gap:       1,
	}, rootNodes...)
})

func renderKanbanCanvas(
	t style.Theme,
	p BoardViewProps,
	data boardData,
	selectedBoard string,
	setSelectedBoard func(string),
	selectedTask string,
	setSelectedTask func(string),
	newTitle string,
	setNewTitle func(string),
	commentInput string,
	setCommentInput func(string),
	colPage int,
	setColPage func(int),
	setMoveModal func(*pendingMoveReason),
	setMoveReasonVal func(string),
	setRemoveTaskConfirm func(*kanbanv1.Row),
	reloadTasks func(string),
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
			lbl := b.GetName()
			if lbl == "" {
				lbl = b.GetSlug()
			}
			boardChoices = append(boardChoices, component.Choice[string]{
				Item:  component.Item{Label: lbl},
				Value: b.GetSlug(),
			})
		}
	}

	addTask := func() {
		title := strings.TrimSpace(newTitle)
		if title == "" || svcs == nil || svcs.Kanban == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, err := svcs.Kanban.Save(bg, &kanbanv1.SaveRequest{
				Board: boardSlug,
				Title: &title,
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setNewTitle("")
			reloadTasks(boardSlug)
		}()
	}

	var topControls []element.Node
	if len(boardChoices) > 0 {
		topControls = append(topControls, component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "kanban-board-select", Width: style.Cells(24)},
				Value: state.Bind(boardSlug, setSelectedBoard),
			},
			Choices:     component.Choices[string]{Options: boardChoices},
			Placeholder: "Board",
		}))
	}
	topControls = append(topControls,
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "kanban-new-task", FlexGrow: 1, FlexBasis: style.Zero},
					Value: state.Bind(newTitle, setNewTitle),
				},
				Placeholder: "New task title...",
				OnSubmit:    func(string) { addTask() },
			},
		}),
		kit.PrimaryBtn("kanban-add-btn", "+ Task", style.Primary, addTask),
	)
	bar := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, topControls...)

	cols := []*kanbanv1.Column{
		{Key: "backlog", Label: "Backlog"},
		{Key: "in_progress", Label: "In Progress"},
		{Key: "review", Label: "Review"},
		{Key: "done", Label: "Done"},
	}
	var allTasks []*kanbanv1.Row
	if data.Tasks != nil {
		if len(data.Tasks.GetColumns()) > 0 {
			cols = data.Tasks.GetColumns()
		}
		allTasks = data.Tasks.GetTasks()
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

	// Compute off-screen task count for pager visibility
	if len(cols) > maxCols {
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
		pagerLbl := fmt.Sprintf("%d–%d / %d", startCol+1, startCol+len(visibleCols), len(cols))
		if offscreen > 0 {
			pagerLbl += fmt.Sprintf(" (+%d)", offscreen)
		}
		pager := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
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
		bar = component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, append(topControls, pager)...)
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
			cardContent := []element.Node{
				component.Text(task.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}),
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
		colHead := kit.SectionHead(t, col.GetLabel(), "",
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
		}, component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill, HideScrollbar: true},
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

		// Strictly use server-declared legal Moves (tk.GetMoves() or detail.GetMoves()) — NEVER fabricate verbs!
		moves := tk.GetMoves()
		if len(moves) == 0 && detail != nil {
			moves = detail.GetMoves()
		}

		runMove := func(mv *kanbanv1.Move) {
			if svcs == nil || svcs.Kanban == nil || mv == nil {
				return
			}
			if mv.GetAsks() || mv.GetReasonRequired() {
				setMoveReasonVal("")
				setMoveModal(&pendingMoveReason{Board: boardSlug, Task: tk, Move: mv})
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Kanban.Move(bg, &kanbanv1.MoveRequest{
					Board: boardSlug,
					Id:    tk.GetId(),
					Verb:  mv.GetVerb(),
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				reloadTasks(boardSlug)
			}()
		}

		var moveBtns []element.Node
		for _, m := range moves {
			mv := m
			if mv == nil || mv.GetVerb() == "" || strings.EqualFold(mv.GetVerb(), "archive") || strings.EqualFold(mv.GetTo(), "archived") {
				continue
			}
			lbl := strings.TrimSpace(mv.GetTitle())
			if lbl == "" {
				lbl = mv.GetVerb()
			}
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
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Kanban.Reclaim(bg, &kanbanv1.ReclaimRequest{Board: boardSlug, Id: tk.GetId()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Reclaimed " + tk.GetId())
					}
					reloadTasks(boardSlug)
				}()
			}))
		}
		if svcs != nil && svcs.Kanban != nil {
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
				_, err := svcs.Kanban.Comment(bg, &kanbanv1.CommentRequest{
					Board: boardSlug,
					Id:    tk.GetId(),
					Text:  txt,
				})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				setCommentInput("")
				reloadTasks(boardSlug)
			}()
		}

		bodyNodes := []element.Node{
			component.Text(tk.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}),
			kit.StatusDot(t.Primary, t.FGSecondary, fmt.Sprintf("%s · %s", tk.GetId(), tk.GetStatus())),
			kit.TextOrNil(tk.GetBody(), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.TextOrNil(tk.GetResult(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			kit.TextOrNil(tk.GetLastError(), style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		}
		if len(moveBtns) > 0 {
			bodyNodes = append(bodyNodes, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, moveBtns...))
		}
		if detail != nil && len(detail.GetComments()) > 0 {
			bodyNodes = append(bodyNodes, component.Divider(component.Props{Width: style.Full, FG: t.Border}))
			bodyNodes = append(bodyNodes, component.Text(fmt.Sprintf("Comments (%d)", len(detail.GetComments())), style.Style{FG: t.FGSecondary, Attrs: style.Bold}))
			for _, cm := range detail.GetComments() {
				if cm == nil {
					continue
				}
				author := cm.GetAuthor()
				if author == "" {
					author = "note"
				}
				bodyNodes = append(bodyNodes, component.Text(author+": "+cm.GetBody(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
		if svcs != nil && svcs.Kanban != nil {
			bodyNodes = append(bodyNodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "tk-comment-input", FlexGrow: 1, FlexBasis: style.Zero},
							Value: state.Bind(commentInput, setCommentInput),
						},
						Placeholder: "Add comment...",
						OnSubmit:    func(string) { postComment() },
					},
				}),
				kit.SecondaryBtn("tk-comment-send", "Post", style.ToneAuto, postComment),
			))
		}

		if grow {
			return component.Card(component.CardProps{
				Props: component.Props{Width: style.Full, Height: style.Full},
				Parts: component.Parts{Title: "Task details"},
			}, component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
				component.Col(component.Props{Width: style.Full, Gap: 1}, bodyNodes...),
			))
		}
		return kit.GroupCard(t, "Selected task", tk.GetId(), nil, component.Col(component.Props{Width: style.Full, Gap: 1}, bodyNodes...))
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
		} else {
			body = component.Col(component.Props{
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinHeight: style.Zero,
				Gap:       1,
			}, columnsRow, buildInspector(activeTask, false))
		}
	}

	return component.Col(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Right: 1},
		Gap:       1,
	}, bar, body)
}
