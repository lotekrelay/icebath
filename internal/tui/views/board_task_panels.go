package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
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

// KanbanTaskPanelProps configures one tab of the task dialog.
type KanbanTaskPanelProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	Board      string
	Detail     *kanbanv1.TaskResponse
	Kind       string
	Run        taskRunner
	Ask        func(*taskConfirm)
	OnNavigate func(nav.Route)
	OnClose    func()
}

// maxAttachment is the server's attachment size limit.
const maxAttachment = 25 << 20

// localPath expands ~ in a path on this computer.
func localPath(path string) string {
	path = strings.TrimSpace(path)
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

func readAttachment(path string) ([]byte, error) {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, errors.New(path + " is not a file")
	case info.Size() == 0:
		return nil, errors.New(path + " is empty")
	case info.Size() > maxAttachment:
		return nil, errors.New("Attachments are limited to " + kit.FormatBytes(maxAttachment))
	}
	return os.ReadFile(path)
}

func writeAttachment(path string, content []byte, overwrite bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return errors.New(path + " already exists")
	}
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Close())
}

// KanbanTaskFiles lists a task's attachments and moves files between this computer, server paths, and the task.
var KanbanTaskFiles = component.New(func(c *state.Ctx, p KanbanTaskPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	attachSource, setAttachSource := state.UseState(c, "local")
	attachPath, setAttachPath := state.UseState(c, "")
	saving, setSaving := state.UseState[*kanbanv1.Attachment](c, nil)
	savePath, setSavePath := state.UseState(c, "")
	overwrite, setOverwrite := state.UseState(c, false)
	id := p.Detail.GetTask().GetId()

	attach := func() {
		raw := strings.TrimSpace(attachPath)
		if raw == "" {
			return
		}
		if attachSource == "server" {
			p.Run("Attaching...", 2*time.Minute, func(ctx context.Context, svcs *rt.Services) (string, error) {
				resp, err := svcs.Kanban.Attach(ctx, &kanbanv1.AttachRequest{
					Board:     p.Board,
					Id:        id,
					Path:      raw,
					RequestId: rand.Text(),
				})
				if err == nil {
					setAttachPath("")
					var attName string
					var attSize int64
					if atts := resp.GetAttachments(); len(atts) > 0 {
						last := atts[len(atts)-1]
						attName, attSize = last.GetName(), last.GetSize()
					}
					return boardFormatAttachedNotice(attName, attSize, resp.GetMessage()), nil
				}
				return "", err
			})
			return
		}
		path := localPath(raw)
		if path == "" {
			return
		}
		p.Run("Attaching...", 2*time.Minute, func(ctx context.Context, svcs *rt.Services) (string, error) {
			content, err := readAttachment(path)
			if err != nil {
				return "", err
			}
			ct := mime.TypeByExtension(filepath.Ext(path))
			if ct == "" {
				ct = http.DetectContentType(content)
			}
			resp, err := svcs.Kanban.Attach(ctx, &kanbanv1.AttachRequest{
				Board:       p.Board,
				Id:          id,
				Name:        filepath.Base(path),
				ContentType: ct,
				Content:     content,
				RequestId:   rand.Text(),
			})
			if err == nil {
				setAttachPath("")
				attName, attSize := filepath.Base(path), int64(len(content))
				if atts := resp.GetAttachments(); len(atts) > 0 {
					last := atts[len(atts)-1]
					attName = cmp.Or(last.GetName(), attName)
					if last.GetSize() > 0 {
						attSize = last.GetSize()
					}
				}
				return boardFormatAttachedNotice(attName, attSize, resp.GetMessage()), nil
			}
			return "", err
		})
	}
	download := func() {
		file := saving
		path := localPath(savePath)
		if file == nil || path == "" {
			return
		}
		p.Run("Downloading...", 2*time.Minute, func(ctx context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Kanban.Download(ctx, &kanbanv1.DownloadRequest{Board: p.Board, Attachment: file.GetId()})
			if err != nil {
				return "", err
			}
			if err := writeAttachment(path, resp.GetContent(), overwrite); err != nil {
				return "", err
			}
			setSaving(nil)
			return "Saved " + resp.GetAttachment().GetName() + " to " + path, nil
		})
	}

	if saving != nil {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			kit.SectionHead(t, "Download "+saving.GetName(), kit.FormatBytes(saving.GetSize())),
			taskField(t, "Destination file on this computer", taskInput("tkd-save-path", savePath, setSavePath, "~/file", download)),
			component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
				component.Text("Overwrite existing file", style.Style{FG: t.FG}),
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "tkd-save-overwrite"},
						Value: state.Bind(overwrite, setOverwrite),
					},
				}),
			),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center},
				kit.SecondaryBtn("tkd-save-cancel", "Cancel", style.ToneAuto, func() { setSaving(nil) }),
				kit.PrimaryBtn("tkd-save-start", "Download", style.Primary, download),
			),
		)
	}

	var rows []element.Node
	for _, f := range p.Detail.GetAttachments() {
		file := f
		key := strconv.FormatInt(file.GetId(), 10)
		meta := kit.FormatBytes(file.GetSize())
		if file.GetBy() != "" {
			meta += " · " + file.GetBy()
		}
		rows = append(rows, kit.ListRow(t, file.GetName(), meta, "",
			kit.SecondaryBtn("tkd-save-"+key, "Download", style.ToneAuto, func() {
				home, _ := os.UserHomeDir()
				setSavePath(filepath.Join(home, filepath.Base(strings.ReplaceAll(file.GetName(), `\`, "/"))))
				setOverwrite(false)
				setSaving(file)
			}),
			kit.SecondaryBtn("tkd-detach-"+key, "Remove", style.Danger, func() {
				p.Ask(&taskConfirm{
					Title:   "Remove " + file.GetName() + "?",
					Message: "This permanently deletes the attachment from the task.",
					Label:   "Remove",
					Run: func(string) {
						p.Run("Removing...", 15*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
							resp, err := svcs.Kanban.Detach(ctx, &kanbanv1.DetachRequest{
								Board:      p.Board,
								Attachment: file.GetId(),
								RequestId:  rand.Text(),
							})
							return resp.GetMessage(), err
						})
					},
				})
			}),
		))
	}

	var list element.Node = kit.EmptyState(t, "No attachments", "Attached files are available to the task's worker.", nil)
	if len(rows) > 0 {
		list = kit.GroupCard(t, "Attachments", "", nil, rows...)
	}
	pathLbl := "File on this computer"
	pathHint := "~/notes/plan.md"
	if attachSource == "server" {
		pathLbl = "File path on server"
		pathHint = "/path/on/server/file.md"
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		list,
		kit.SegmentedBar("tkd-attach-source", []kit.SegmentOption{
			{Label: "This computer", Value: "local"},
			{Label: "Server path", Value: "server"},
		}, attachSource, setAttachSource),
		kit.Hairline(t, 1),
		taskField(t, pathLbl, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				taskInput("tkd-attach-path", attachPath, setAttachPath, pathHint, attach),
			),
			kit.PrimaryBtn("tkd-attach", "Attach", style.Primary, attach),
		)),
	)
})

func taskClock(at *timestamppb.Timestamp) string {
	when := at.AsTime().Local()
	if time.Until(when).Abs() < 12*time.Hour {
		return when.Format("15:04")
	}
	return when.Format("Jan 2 15:04")
}

// KanbanTaskWorker shows the active attempt, manual claim controls, and full past attempt history.
var KanbanTaskWorker = component.New(func(c *state.Ctx, p KanbanTaskPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore[*kanbanv1.InspectResponse](nil))
	worker := state.Use(c, storeRef.Current)
	errStore := state.UseRef(c, state.NewStore(""))
	inspectErr := state.Use(c, errStore.Current)
	leaseHours, setLeaseHours := state.UseState(c, "")
	leaseErr, setLeaseErr := state.UseState(c, "")
	beatNote, setBeatNote := state.UseState(c, "")
	outcomeFilter, setOutcomeFilter := state.UseState(c, "")
	expandedRun, setExpandedRun := state.UseState[int64](c, 0)
	tk := p.Detail.GetTask()
	runID := tk.GetRun()

	var open *kanbanv1.Run
	var past []*kanbanv1.Run
	for _, r := range p.Detail.GetRuns() {
		if r.GetId() == runID && runID != 0 {
			open = r
		} else {
			past = append(past, r)
		}
	}
	slices.Reverse(past) // newest first
	byHand := open != nil && open.GetClaim() != ""

	inspect := func(ctx context.Context) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || runID == 0 || byHand {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			resp, err := svcs.Kanban.Inspect(bg, &kanbanv1.RunRequest{Board: p.Board, Run: runID})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				errStore.Current.Set(rt.DescribeError(err).Message)
				return
			}
			errStore.Current.Set("")
			storeRef.Current.Set(resp)
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		if runID == 0 || byHand {
			storeRef.Current.Set(nil)
			errStore.Current.Set("")
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		inspect(ctx)
		return func() { cancel() }
	}, state.On(p.Board, runID, byHand))
	state.UseInterval(c, 3*time.Second, func() {
		if runID != 0 && !byHand {
			inspect(p.Runtime.Ctx())
		}
	})

	openChat := func(sid string) {
		if p.OnClose != nil {
			p.OnClose()
		}
		boardOpenChat(p.Runtime, p.OnNavigate, sid)
	}

	var sections []element.Node
	if open == nil {
		if tk.GetStatus() != "ready" && tk.GetStatus() != "review" {
			sections = append(sections, kit.EmptyState(t, "No open attempt", "Tasks in Ready or Review can be claimed manually.", nil))
		} else {
			claim := func() {
				var ttl int64
				if text := strings.TrimSpace(leaseHours); text != "" {
					hours, err := strconv.ParseFloat(text, 64)
					if err != nil || !(hours > 0 && hours <= 168) {
						setLeaseErr("Enter a number of hours up to 168")
						return
					}
					ttl = max(int64(hours*3600), 1)
				}
				setLeaseErr("")
				p.Run("Claiming...", 60*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
					resp, err := svcs.Kanban.Claim(ctx, &kanbanv1.ClaimRequest{
						Board:      p.Board,
						Id:         tk.GetId(),
						TtlSeconds: ttl,
						RequestId:  rand.Text(),
					})
					return resp.GetMessage(), err
				})
			}
			sections = append(sections, kit.GroupCard(t, "Manual claim", "", nil,
				component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
					component.Text("Reserves the task for work done outside icebath.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					taskField(t, "Hours", component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
						component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
							taskInput("tkd-claim-hours", leaseHours, setLeaseHours, "0.25", claim),
						),
						kit.PrimaryBtn("tkd-claim", "Claim", style.Primary, claim),
					)),
					kit.TextOrNil(leaseErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				),
			))
		}
	} else {
		dot := t.Warning
		meta := open.GetProfile()
		var facts []string
		sessionID := open.GetSession()
		switch {
		case byHand:
			dot = t.Primary
			meta = "claimed by " + boardClaimHolder(open.GetClaim())
			if open.GetExpires() != nil {
				facts = append(facts, "expires "+taskClock(open.GetExpires()))
			}
			if open.GetHeartbeat() != nil {
				facts = append(facts, "heartbeat "+taskClock(open.GetHeartbeat()))
			}
		case inspectErr != "":
			facts = append(facts, inspectErr)
		case worker == nil || worker.GetRun() != runID:
			facts = append(facts, "Checking worker...")
		case !worker.GetAlive():
			facts = append(facts, worker.GetReason())
		default:
			dot = t.Success
			if worker.GetProfile() != "" {
				meta = worker.GetProfile()
			}
			if worker.GetSession() != "" {
				sessionID = worker.GetSession()
			}
			facts = append(facts, "running "+kit.FormatDurationShort(time.Duration(max(worker.GetRuntimeSeconds(), 1))*time.Second))
			if n := worker.GetMaxRuntimeSeconds(); n > 0 {
				facts = append(facts, "limit "+kit.FormatDurationShort(time.Duration(n)*time.Second))
			}
			if n := worker.GetTurns(); n > 0 {
				facts = append(facts, kit.Plural(int(n), "turn", "turns"))
			}
			if n := worker.GetResumes(); n > 0 {
				facts = append(facts, kit.Plural(int(n), "resume", "resumes"))
			}
			if worker.GetHeartbeat() != nil {
				facts = append(facts, "heartbeat "+taskClock(worker.GetHeartbeat()))
			}
		}

		var right []element.Node
		if sessionID != "" && p.OnNavigate != nil {
			sid := sessionID
			right = append(right, kit.SecondaryBtn("tkd-worker-chat", "Open chat", style.ToneAuto, func() { openChat(sid) }))
		}
		right = append(right, kit.SecondaryBtn("tkd-terminate", "Terminate", style.Danger, func() {
			p.Ask(&taskConfirm{
				Title:      fmt.Sprintf("Terminate attempt %d?", runID),
				Message:    "This stops the attempt and returns the task to its queue.",
				Label:      "Terminate",
				AsksReason: true,
				Run: func(reason string) {
					p.Run("Terminating...", 30*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
						resp, err := svcs.Kanban.Terminate(ctx, &kanbanv1.TerminateRequest{
							Board:     p.Board,
							Run:       runID,
							Reason:    reason,
							RequestId: rand.Text(),
						})
						return resp.GetMessage(), err
					})
				},
			})
		}))

		rows := []element.Node{
			kit.DotListRow(t, dot, fmt.Sprintf("Attempt %d", runID), meta, strings.Join(facts, " · "), right...),
		}
		if byHand {
			beat := func() {
				note := strings.TrimSpace(beatNote)
				p.Run("Sending heartbeat...", 15*time.Second, func(ctx context.Context, svcs *rt.Services) (string, error) {
					resp, err := svcs.Kanban.Heartbeat(ctx, &kanbanv1.HeartbeatRequest{
						Board:     p.Board,
						Id:        tk.GetId(),
						Note:      note,
						RequestId: rand.Text(),
					})
					if err == nil {
						setBeatNote("")
					}
					return resp.GetMessage(), err
				})
			}
			rows = append(rows, taskField(t, "Progress note", component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					boardAutoTextArea("tkd-beat-note", beatNote, setBeatNote, "Optional", 1, 5, false, false, true, true, beat),
				),
				kit.PrimaryBtn("tkd-beat", "Renew claim", style.Primary, beat),
			)))
		}
		sections = append(sections, kit.GroupCard(t, "Current attempt", "", nil, rows...))
	}

	if len(past) > 0 {
		seenOutcomes := map[string]bool{}
		outcomeOpts := []component.Choice[string]{{Item: component.Item{ID: "all", Label: "All outcomes"}, Value: ""}}
		for _, r := range past {
			o := cmp.Or(r.GetOutcome(), "ended")
			if !seenOutcomes[o] {
				seenOutcomes[o] = true
				outcomeOpts = append(outcomeOpts, component.Choice[string]{
					Item:  component.Item{ID: o, Label: strings.ToUpper(o[:1]) + strings.ReplaceAll(o[1:], "_", " ")},
					Value: o,
				})
			}
		}

		var pastRows []element.Node
		for _, r := range past {
			run := r
			outcome := cmp.Or(run.GetOutcome(), "ended")
			if outcomeFilter != "" && outcome != outcomeFilter {
				continue
			}
			dot := t.FGDisabled
			switch outcome {
			case "completed", "done", "reviewed":
				dot = t.Success
			case "failed", "crashed", "timed_out", "error":
				dot = t.Danger
			case "reclaimed", "interrupted", "blocked", "stale":
				dot = t.Warning
			}
			var metaParts []string
			metaParts = append(metaParts, strings.ReplaceAll(outcome, "_", " "))
			switch {
			case run.GetClaim() != "":
				metaParts = append(metaParts, "claimed by "+boardClaimHolder(run.GetClaim()))
			case run.GetProfile() != "":
				metaParts = append(metaParts, run.GetProfile())
			}
			var durStr string
			if run.GetStarted() != nil && run.GetEnded() != nil {
				if dur := run.GetEnded().AsTime().Sub(run.GetStarted().AsTime()); dur > 0 {
					durStr = kit.FormatDurationShort(dur)
				}
			}
			if run.GetStarted() != nil {
				metaParts = append(metaParts, taskClock(run.GetStarted()))
			}

			rid := run.GetId()
			isExpanded := expandedRun == rid
			hasDetails := strings.TrimSpace(run.GetSummary()) != "" ||
				strings.TrimSpace(run.GetError()) != "" ||
				strings.TrimSpace(run.GetMetadata()) != "" ||
				durStr != "" || run.GetTurns() > 0 || run.GetResumes() > 0
			var rowActs []element.Node
			if hasDetails {
				lbl := "Details"
				if isExpanded {
					lbl = "Hide"
				}
				rowActs = append(rowActs, kit.SecondaryBtn(fmt.Sprintf("tkd-run-toggle-%d", rid), lbl, style.ToneAuto, func() {
					if isExpanded {
						setExpandedRun(0)
					} else {
						setExpandedRun(rid)
					}
				}))
			}
			if sid := run.GetSession(); sid != "" && p.OnNavigate != nil {
				rowActs = append(rowActs, kit.SecondaryBtn(fmt.Sprintf("tkd-run-chat-%d", rid), "Open session", style.ToneAuto, func() { openChat(sid) }))
			}

			preview := ""
			if !isExpanded {
				preview = cmp.Or(strings.TrimSpace(run.GetError()), strings.TrimSpace(run.GetSummary()))
				if preview != "" {
					preview = shortLine(preview, 120)
				}
			}
			pastRows = append(pastRows, kit.DotListRow(t, dot, fmt.Sprintf("Attempt %d", rid), strings.Join(metaParts, " · "), preview, rowActs...))
			if isExpanded {
				var detailNodes []element.Node
				turnsStr := ""
				if n := run.GetTurns(); n > 0 {
					turnsStr = kit.Plural(int(n), "turn", "turns")
				}
				resumesStr := ""
				if n := run.GetResumes(); n > 0 {
					resumesStr = kit.Plural(int(n), "resume", "resumes")
				}
				if factsNode := boardFacts(t,
					[2]string{"Profile", run.GetProfile()},
					[2]string{"Duration", durStr},
					[2]string{"Turns", turnsStr},
					[2]string{"Resumes", resumesStr},
					[2]string{"Started", boardFormatTimestamp(run.GetStarted())},
					[2]string{"Ended", boardFormatTimestamp(run.GetEnded())},
					[2]string{"Lane", run.GetLane()},
				); factsNode != nil {
					detailNodes = append(detailNodes, factsNode)
				}
				if s := strings.TrimSpace(run.GetSummary()); s != "" {
					detailNodes = append(detailNodes, component.Text("Summary: "+s, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
				}
				if e := strings.TrimSpace(run.GetError()); e != "" {
					detailNodes = append(detailNodes, component.Text("Error: "+e, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
				}
				if m := strings.TrimSpace(run.GetMetadata()); m != "" {
					detailNodes = append(detailNodes, component.Text("Metadata:", style.Style{FG: t.FGSecondary}), boardPosted(t, m))
				}
				if len(detailNodes) > 0 {
					pastRows = append(pastRows, component.Col(component.Props{
						Width:      style.Full,
						Gap:        0,
						Padding:    style.Edges{Left: 2},
						FlexShrink: style.Off,
					}, detailNodes...))
				}
			}
		}

		var filterCtrl element.Node
		if len(outcomeOpts) > 2 {
			filterCtrl = boardSelect("tkd-runs-filter", outcomeFilter, setOutcomeFilter, outcomeOpts, style.Cells(20))
		}
		if len(pastRows) == 0 {
			pastRows = append(pastRows, component.Text("No attempts with this outcome", style.Style{FG: t.FGSecondary}))
		}
		sections = append(sections, kit.GroupCard(t, "Past attempts", kit.Plural(len(past), "attempt", "attempts"), filterCtrl, pastRows...))
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, sections...)
})

type taskTextData struct {
	Loaded    bool
	Text      string
	Err       string
	Size      int64
	Truncated bool
	NotFound  bool
}

// taskLogTail is how much of the log is read before the full log is requested.
const taskLogTail = 32 << 10

// KanbanTaskText shows the worker log or the worker context of a task.
var KanbanTaskText = component.New(func(c *state.Ctx, p KanbanTaskPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(taskTextData{}))
	seqRef := state.UseRef[uint64](c, 0)
	data := state.Use(c, storeRef.Current)
	full, setFull := state.UseState(c, false)
	tk := p.Detail.GetTask()
	isLog := p.Kind == "log"

	load := func(ctx context.Context, wantFull bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		seqRef.Current++
		mySeq := seqRef.Current
		boardSlug, taskID, kind := p.Board, tk.GetId(), p.Kind
		go func() {
			bg, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			next := taskTextData{Loaded: true}
			var err error
			if kind == "log" {
				tail := int64(taskLogTail)
				if wantFull {
					tail = 0
				}
				var resp *kanbanv1.LogResponse
				resp, err = svcs.Kanban.Log(bg, &kanbanv1.LogRequest{Board: boardSlug, Id: taskID, Tail: tail})
				next.Text, next.Size, next.Truncated = resp.GetText(), resp.GetSize(), resp.GetTruncated()
			} else {
				var resp *kanbanv1.TextResponse
				resp, err = svcs.Kanban.Context(bg, &kanbanv1.ContextRequest{Board: boardSlug, Id: taskID})
				next.Text = resp.GetText()
				next.Size = int64(len(next.Text))
			}
			if bg.Err() == context.Canceled || seqRef.Current != mySeq {
				return
			}
			if err != nil {
				desc := rt.DescribeError(err)
				next.Err = desc.Message
				next.NotFound = strings.Contains(strings.ToLower(err.Error()), "not_found") || strings.Contains(strings.ToLower(desc.Message), "not found") || strings.Contains(strings.ToLower(desc.Message), "no log")
			}
			storeRef.Current.Set(next)
		}()
	}

	// Reset full-log toggle whenever board, task, or kind changes.
	state.UseEffect(c, func() state.Cleanup {
		setFull(false)
		return nil
	}, state.On(p.Board, tk.GetId(), p.Kind))

	state.UseEffect(c, func() state.Cleanup {
		storeRef.Current.Set(taskTextData{})
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		load(ctx, full)
		return func() { cancel() }
	}, state.On(p.Board, tk.GetId(), p.Kind, full))

	state.UseInterval(c, 3*time.Second, func() {
		if isLog && tk.GetLive() && !full {
			load(p.Runtime.Ctx(), false)
		}
	})

	refresh := func() { load(p.Runtime.Ctx(), full) }
	title := "Worker context"
	emptyTitle := "No worker context available"
	if isLog {
		title = "Worker log"
		emptyTitle = "No worker log yet"
	}
	if !data.Loaded {
		return kit.LoadingRow(t, "Loading...")
	}
	if data.Err != "" || strings.TrimSpace(data.Text) == "" {
		hint := data.Err
		if data.NotFound {
			hint = "Output appears here once a worker starts running this task."
		}
		return kit.EmptyState(t, emptyTitle, hint, kit.SecondaryBtn("tkd-text-refresh", "Refresh", style.ToneAuto, refresh))
	}
	meta := kit.FormatBytes(data.Size)
	acts := []element.Node{}
	if data.Truncated {
		meta = fmt.Sprintf("Last %s of %s", kit.FormatBytes(int64(len(data.Text))), kit.FormatBytes(data.Size))
		acts = append(acts, kit.SecondaryBtn("tkd-text-full", "Full log", style.ToneAuto, func() { setFull(true) }))
	}
	acts = append(acts, kit.SecondaryBtn("tkd-text-refresh", "Refresh", style.ToneAuto, refresh))
	bg := kit.CodeEditorBG(t)
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		kit.SectionHead(t, title, meta, acts...),
		component.Box(component.Props{Width: style.Full, Height: style.Cells(min(max(p.Viewport.H-22, 6), 22)), BG: bg, Padding: style.XY(2, 1), FlexShrink: style.Off},
			component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill, FollowEnd: isLog},
				component.Text(strings.TrimRight(data.Text, "\n"), style.Style{FG: t.FG, Width: style.Full, TextWrap: style.WrapWord}),
			),
		),
	)
})
