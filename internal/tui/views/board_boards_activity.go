package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// boardActivityMax is how many events the activity list keeps.
const boardActivityMax = 100

func boardAgo(at time.Time) string {
	since := time.Since(at)
	switch {
	case since < time.Minute:
		return "just now"
	case since < 48*time.Hour:
		return kit.FormatDurationShort(since.Truncate(time.Minute)) + " ago"
	}
	return at.Local().Format("2006-01-02")
}

type boardActivityData struct {
	Rev    uint64
	Kinds  []*kanbanv1.EventKind
	Events []*kanbanv1.Event // newest first
	Loaded bool
	Err    string
}

// boardActivity loads and streams the board's recent events, filtered by kind and assignee, with payload details.
var boardActivity = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardActivityData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	kind, setKind := state.UseState(c, "")
	assignee, setAssignee := state.UseState(c, "")

	updateData := func(fn func(*boardActivityData)) {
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
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.EventKinds(bg, &kanbanv1.EventKindsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *boardActivityData) { d.Kinds = resp.GetKinds() })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		updateData(func(d *boardActivityData) { d.Events, d.Loaded, d.Err = nil, false, "" })
		svcs := p.Runtime.Services()
		cli := p.Runtime.Client()
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		if svcs != nil && svcs.Kanban != nil {
			go func() {
				reqCtx, stop := context.WithTimeout(ctx, 10*time.Second)
				defer stop()
				req := &kanbanv1.EventsRequest{Board: p.Board, Assignee: assignee, Limit: boardActivityMax}
				if kind != "" {
					req.Kinds = []string{kind}
				}
				resp, err := svcs.Kanban.Events(reqCtx, req)
				if ctx.Err() != nil {
					return
				}
				updateData(func(d *boardActivityData) {
					d.Loaded = true
					if err != nil {
						d.Err = rt.DescribeError(err).Message
						return
					}
					d.Err = ""
					// Events returns chronological order; store newest first and preserve any live events that landed first.
					seen := map[int64]bool{}
					var merged []*kanbanv1.Event
					for _, ev := range d.Events {
						if ev != nil && !seen[ev.GetId()] {
							seen[ev.GetId()] = true
							merged = append(merged, ev)
						}
					}
					evts := resp.GetEvents()
					for i := len(evts) - 1; i >= 0; i-- {
						ev := evts[i]
						if ev != nil && !seen[ev.GetId()] {
							seen[ev.GetId()] = true
							merged = append(merged, ev)
						}
					}
					if len(merged) > boardActivityMax {
						merged = merged[:boardActivityMax]
					}
					d.Events = merged
				})
			}()
		} else {
			updateData(func(d *boardActivityData) { d.Loaded = true })
		}

		var stopFollow func()
		if cli != nil {
			wreq := &kanbanv1.WatchEventsRequest{Board: p.Board, Assignee: assignee, Recent: false}
			if kind != "" {
				wreq.Kinds = []string{kind}
			}
			fe := cli.FollowBoardEvents(ctx, wreq, func(ev *kanbanv1.Event) {
				if ev == nil {
					return
				}
				updateData(func(d *boardActivityData) {
					d.Loaded = true
					for _, existing := range d.Events {
						if existing.GetId() == ev.GetId() {
							return
						}
					}
					d.Events = append([]*kanbanv1.Event{ev}, d.Events[:min(len(d.Events), boardActivityMax-1)]...)
				})
			}, nil, icebath.FollowOptions{})
			stopFollow = fe.Stop
		}
		return func() {
			cancel()
			if stopFollow != nil {
				stopFollow()
			}
		}
	}, state.On(p.Runtime, p.Board, kind, assignee, shellSnap.Profile))

	choices := []component.Choice[string]{{Item: component.Item{ID: "all", Label: "All events"}, Value: ""}}
	titles := map[string]string{}
	about := "Latest events on this board"
	for _, k := range data.Kinds {
		titles[k.GetKind()] = k.GetTitle()
		choices = append(choices, component.Choice[string]{Item: component.Item{ID: k.GetKind(), Label: k.GetTitle()}, Value: k.GetKind()})
		if k.GetKind() == kind {
			about = k.GetAbout()
		}
	}
	whoChoices := []component.Choice[string]{{Item: component.Item{ID: "all", Label: "All assignees"}, Value: ""}}
	for _, a := range p.Tasks.GetAssignees() {
		whoChoices = append(whoChoices, component.Choice[string]{Item: component.Item{ID: a, Label: a}, Value: a})
	}
	filters := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off},
		boardSelect("kb-activity-kind", kind, setKind, choices, style.Cells(22)),
		boardSelect("kb-activity-assignee", assignee, setAssignee, whoChoices, style.Cells(22)),
	)
	var rows []element.Node
	if p.HideHead {
		rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, FlexWrap: style.On, Gap: 1, FlexShrink: style.Off},
			component.Text(about, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			filters,
		))
	} else {
		rows = append(rows, kit.SectionHead(t, "Activity", about, filters))
	}
	if n := boardErr(t, data.Err); n != nil {
		rows = append(rows, n)
	}
	switch {
	case len(data.Events) > 0:
		var lines []element.Node
		for i, ev := range data.Events {
			title := titles[ev.GetKind()]
			if title == "" {
				title = ev.GetKind()
			}
			meta := []string{}
			if ev.GetAt() != nil {
				meta = append(meta, boardAgo(ev.GetAt().AsTime()))
			}
			if ev.GetAssignee() != "" {
				meta = append(meta, ev.GetAssignee())
			}
			name := ev.GetTitle()
			if name == "" {
				name = ev.GetTask()
			}
			id := ev.GetTask()
			payload := boardEventPayload(ev)
			rowNodes := []element.Node{
				component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
					component.Text(title, style.Style{FG: t.FG, Width: style.Cells(18), TextWrap: style.WrapWord, FlexShrink: style.Off}),
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						kit.PlainBtn(fmt.Sprintf("kb-event-%d", i), name, t.Primary, true, func() { p.OnTask(id) })),
					component.Text(strings.Join(meta, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
				),
			}
			if payload != "" {
				brief := shortLine(payload, 140)
				payTip := ""
				if brief != strings.TrimSpace(payload) {
					payTip = strings.TrimSpace(payload)
				}
				rowNodes = append(rowNodes, component.Box(component.Props{Tooltip: payTip, Padding: style.Edges{Left: 20}},
					component.Text(brief, style.Style{
						FG:       t.FGSecondary,
						TextWrap: style.WrapWord,
					}),
				))
			}
			lines = append(lines, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rowNodes...))
		}
		rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, boardSeparateWithHairlines(t, 1, lines)...))
	case !data.Loaded:
		rows = append(rows, kit.LoadingRow(t, "Loading activity..."))
	case kind != "" || assignee != "":
		rows = append(rows, kit.EmptyState(t, "No matching events", "", nil))
	default:
		rows = append(rows, kit.EmptyState(t, "No activity yet", "Task changes and worker runs appear here.", nil))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

type boardWorkersData struct {
	Rev       uint64
	Workers   *kanbanv1.WorkersResponse
	Init      *kanbanv1.InitBoardResponse
	Assignees []*kanbanv1.Assignee
	Plan      *kanbanv1.OrchestrationResponse
	Pass      *kanbanv1.DispatchResponse
	Err       string
}

// boardWorkers shows running workers, auto-dispatch status, per-profile counts, the dispatcher, and planning controls.
var boardWorkers = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardWorkersData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	opCancelRef := state.UseRef[context.CancelFunc](c, nil)
	data := state.Use(c, storeRef.Current)
	limit, setLimit := state.UseState(c, "")
	failures, setFailures := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	stopTarget, setStopTarget := state.UseState[*kanbanv1.Worker](c, nil)

	cancelOp := func() {
		if opCancelRef.Current != nil {
			opCancelRef.Current()
			opCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelOp() }
	}, state.OnMount)

	updateData := func(fn func(*boardWorkersData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			workers, err := svcs.Kanban.Workers(bg, &kanbanv1.WorkersRequest{Board: p.Board})
			initResp, _ := svcs.Kanban.InitBoard(bg, &kanbanv1.InitBoardRequest{Board: p.Board})
			assignees, _ := svcs.Kanban.Assignees(bg, &kanbanv1.AssigneesRequest{Board: p.Board})
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *boardWorkersData) {
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Err = ""
				d.Workers = workers
				if initResp != nil {
					d.Init = initResp
				}
				if assignees != nil {
					d.Assignees = assignees.GetAssignees()
				}
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Events, shellSnap.Profile))

	// An empty request reads the settings, and one with fields changes them.
	plan := func(ctx context.Context, req *kanbanv1.OrchestrationRequest) {
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			resp, err := svcs.Kanban.Orchestration(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *boardWorkersData) { d.Plan = resp })
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		plan(ctx, &kanbanv1.OrchestrationRequest{})
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile))
	state.UseEffect(c, func() state.Cleanup {
		updateData(func(d *boardWorkersData) { d.Pass = nil })
		return nil
	}, state.On(p.Board, shellSnap.Profile))

	dispatch := func(dry bool) {
		if svcs == nil || svcs.Kanban == nil || busy {
			return
		}
		count := func(text string) (int32, bool) {
			if text = strings.TrimSpace(text); text == "" {
				return 0, true
			}
			n, err := strconv.ParseInt(text, 10, 32)
			return int32(n), err == nil && n >= 1
		}
		most, ok := count(limit)
		if !ok {
			p.OnNotice("Task limit must be 1 or more")
			return
		}
		failed, ok := count(failures)
		if !ok {
			p.OnNotice("Failure limit must be 1 or more")
			return
		}
		setBusy(true)
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Dispatch(bg, &kanbanv1.DispatchRequest{Board: p.Board, DryRun: dry, Max: most, FailureLimit: failed, RequestId: rand.Text()})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *boardWorkersData) { d.Pass = resp })
			if p.OnReload != nil {
				p.OnReload()
			}
		}()
	}

	stopWorker := func(w *kanbanv1.Worker) {
		if svcs == nil || svcs.Kanban == nil || w == nil {
			return
		}
		runID := w.GetRun().GetId()
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Terminate(bg, &kanbanv1.TerminateRequest{
				Board:     p.Board,
				Run:       runID,
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(cmp.Or(resp.GetMessage(), fmt.Sprintf("Stopped attempt %d", runID)))
			if p.OnReload != nil {
				p.OnReload()
			}
		}()
	}

	liveActivity := map[string]string{}
	for _, ls := range shellSnap.Live {
		if ls.GetSessionId() != "" && ls.GetActivity() != "" {
			liveActivity[ls.GetSessionId()] = ls.GetActivity()
		}
	}

	var rows []element.Node
	if n := boardErr(t, data.Err); n != nil {
		rows = append(rows, n)
	}
	var working []element.Node
	for _, w := range data.Workers.GetWorkers() {
		worker := w
		run := worker.GetRun()
		who := cmp.Or(run.GetProfile(), worker.GetAssignee())
		meta := []string{who}
		if run.GetStarted() != nil {
			meta = append(meta, "running "+kit.FormatDurationShort(max(time.Since(run.GetStarted().AsTime()), time.Second)))
		}
		dot := t.Success
		switch {
		case run.GetLeaseSeconds() > 0 || run.GetClaim() != "":
			dot, meta = t.Primary, append(meta, "claimed by "+boardClaimHolder(run.GetClaim()))
		case !worker.GetLive():
			dot, meta = t.Warning, append(meta, "on another server")
		}
		desc := ""
		if act := liveActivity[run.GetSession()]; act != "" {
			desc = act
		}
		id := run.GetTask()
		runKey := strconv.FormatInt(run.GetId(), 10)
		var rowBtns []element.Node
		if sid := run.GetSession(); sid != "" && p.OnNavigate != nil {
			rowBtns = append(rowBtns, kit.SecondaryBtn("kb-worker-chat-"+runKey, "Open chat", style.ToneAuto, func() {
				if p.OnCloseDialog != nil {
					p.OnCloseDialog()
				}
				boardOpenChat(p.Runtime, p.OnNavigate, sid)
			}))
		}
		rowBtns = append(rowBtns,
			kit.SecondaryBtn("kb-worker-"+runKey, "Open task", style.ToneAuto, func() { p.OnTask(id) }),
			kit.SecondaryBtn("kb-worker-stop-"+runKey, "Stop", style.Danger, func() { setStopTarget(worker) }),
		)
		working = append(working, kit.AlignedDotListRow(t, dot, worker.GetTitle(), "", desc, boardMeta(t, strings.Join(meta, " · ")), 0, rowBtns...))
	}
	switch {
	case len(working) > 0:
		rows = append(rows, kit.GroupCard(t, "Active workers", boardCount(len(working), "worker"), nil, working...))
	case data.Workers == nil && data.Err == "":
		rows = append(rows, kit.LoadingRow(t, "Loading workers..."))
	default:
		rows = append(rows, kit.GroupCard(t, "Active workers", "", nil, component.Text("No workers running", style.Style{FG: t.FGSecondary})))
	}

	var dispSettingsBtn element.Node
	if p.OnNavigate != nil {
		dispSettingsBtn = kit.SecondaryBtn("kb-workers-settings", "Settings", style.ToneAuto, func() {
			if p.OnCloseDialog != nil {
				p.OnCloseDialog()
			}
			p.OnNavigate(nav.ResolveConfigRoute("kanban.dispatch", "kanban"))
		})
	}
	acts := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		kit.SecondaryBtn("kb-dispatch-dry", "Dry run", style.ToneAuto, func() { dispatch(true) }),
		kit.PrimaryBtn("kb-dispatch", "Dispatch", style.Primary, func() { dispatch(false) }),
	)
	limitInput := func(id, label, value string, set func(string)) element.Node {
		return component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Cells(9), Material: style.Panel, Elevation: style.Flat},
					Value: state.Bind(value, set),
				},
				Placeholder: "Auto",
				MaxLength:   4,
			}}),
		)
	}
	var queue []element.Node
	if init := data.Init; init != nil {
		dot, status := t.FGDisabled, "Auto-dispatch is off"
		if init.GetDispatching() {
			dot = t.Success
			status = "Auto-dispatch is on"
			if iv := strings.TrimSpace(init.GetInterval()); iv != "" {
				status += " · checks every " + iv
			}
		}
		queue = append(queue, kit.StatusRow(dot, t.FGSecondary, status))
	}
	queue = append(queue, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		kit.ListRow(t, "Dispatch now", "", "Starts ready tasks without waiting for the next pass", kit.MarkTall(acts)),
		component.Row(component.Props{Gap: 3, FlexWrap: style.On, FlexShrink: style.Off},
			limitInput("kb-dispatch-max", "Task limit", limit, setLimit),
			limitInput("kb-dispatch-failures", "Failure limit", failures, setFailures),
		),
	))
	var waits []element.Node
	seenWaits := map[string]bool{}
	for _, w := range append(slices.Clone(p.Tasks.GetWaits()), data.Init.GetWaits()...) {
		msg := boardConciseWait(w)
		if msg != "" && !seenWaits[msg] {
			seenWaits[msg] = true
			waits = append(waits, kit.StatusRow(t.Warning, t.FGSecondary, msg))
		}
	}
	if stuck := boardConciseStuck(p.Tasks.GetStuck()); stuck != "" {
		waits = append(waits, kit.StatusRow(t.Danger, t.FG, stuck))
	}
	if len(waits) > 0 {
		queue = append(queue, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, waits...))
	}
	if busy {
		queue = append(queue, kit.LoadingRow(t, "Dispatching..."))
	} else if data.Pass != nil {
		queue = append(queue, boardPass(t, data.Pass, p.Tasks))
	}
	rows = append(rows, kit.GroupCard(t, "Dispatcher", "", dispSettingsBtn, queue...))

	if len(data.Assignees) > 0 {
		var profileRows []element.Node
		for _, a := range data.Assignees {
			dot := t.Success
			meta := ""
			if !a.GetOnDisk() {
				dot = t.Warning
				meta = "Profile not found locally"
			}
			var parts []string
			for _, kv := range boardStatuses(p.Tasks, a.GetCounts()) {
				parts = append(parts, kv[1]+" "+strings.ToLower(kv[0]))
			}
			desc := "No open tasks"
			if len(parts) > 0 {
				desc = strings.Join(parts, " · ")
			}
			profileRows = append(profileRows, kit.DotListRow(t, dot, a.GetName(), meta, desc))
		}
		if card := kit.GroupCard(t, "Profiles", kit.Plural(len(data.Assignees), "profile", "profiles"), nil, profileRows...); card != nil {
			rows = append(rows, card)
		}
	}

	if set := data.Plan; set != nil {
		profiles := func(empty, value string) []component.Choice[string] {
			out := []component.Choice[string]{{Item: component.Item{ID: "none", Label: empty}, Value: ""}}
			names := slices.Clone(p.Tasks.GetAssignees())
			if value != "" && !slices.Contains(names, value) {
				names = append(names, value)
			}
			for _, n := range names {
				out = append(out, component.Choice[string]{Item: component.Item{ID: "p-" + n, Label: n}, Value: n})
			}
			return out
		}
		rows = append(rows, kit.GroupCard(t, "Planning", "Applies to all boards", nil,
			kit.SettingRow(t, "Fallback profile", "", "Runs ready tasks without an assignee", boardSelect("kb-plan-assignee", set.GetDefaultAssignee(), func(v string) {
				plan(p.Runtime.Ctx(), &kanbanv1.OrchestrationRequest{DefaultAssignee: &v})
			}, profiles("None", set.GetDefaultAssignee()), style.Cells(26)), false),
			kit.SettingRow(t, "Planner", "", "Splits triage tasks into subtasks", boardSelect("kb-plan-planner", set.GetPlanner(), func(v string) {
				plan(p.Runtime.Ctx(), &kanbanv1.OrchestrationRequest{Planner: &v})
			}, profiles("Active ("+set.GetActiveProfile()+")", set.GetPlanner()), style.Cells(26)), false),
			kit.SettingRow(t, "Split triage", "", "Splits and assigns triage tasks automatically", boardSwitch("kb-plan-split", set.GetAutoDecompose(), func(v bool) {
				plan(p.Runtime.Ctx(), &kanbanv1.OrchestrationRequest{AutoDecompose: &v})
			}), false),
			kit.SettingRow(t, "Start subtasks", "", "Starts subtasks as soon as they are created", boardSwitch("kb-plan-promote", set.GetAutoPromote(), func(v bool) {
				plan(p.Runtime.Ctx(), &kanbanv1.OrchestrationRequest{AutoPromote: &v})
			}), false),
		))
	}
	if stopTarget != nil {
		w := stopTarget
		rows = append(rows, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "kb-worker-stop-confirm",
			Title:        "Stop worker on " + cmp.Or(w.GetTitle(), w.GetRun().GetTask()) + "?",
			Message:      "This terminates the running attempt and returns the task to its queue.",
			ConfirmLabel: "Stop worker",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setStopTarget(nil) },
			OnConfirm: func() {
				setStopTarget(nil)
				stopWorker(w)
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

// boardPass renders what a dispatch pass started, changed and skipped.
func boardPass(t style.Theme, r *kanbanv1.DispatchResponse, tasks *kanbanv1.TasksResponse) element.Node {
	name := func(id string) string {
		for _, tk := range tasks.GetTasks() {
			if tk.GetId() == id {
				return tk.GetTitle() + " (" + id + ")"
			}
		}
		return id
	}
	title, verb := "Last dispatch", "Started "
	if r.GetDryRun() {
		title, verb = "Dry run", "Would start "
	}
	lines := []element.Node{component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold})}
	add := func(dot style.Color, text string) { lines = append(lines, kit.StatusRow(dot, t.FG, text)) }

	for _, s := range r.GetStarted() {
		line := verb + name(s.GetTask()) + " with " + s.GetAssignee()
		if s.GetWorkspace() != "" {
			line += " in " + s.GetWorkspace()
		}
		add(t.Success, line)
	}
	if len(r.GetStarted()) == 0 {
		add(t.FGDisabled, "No tasks to start")
	}
	for _, id := range r.GetDefaulted() {
		add(t.Primary, "Assigned to "+r.GetFallback()+": "+name(id))
	}
	for _, id := range r.GetUnassigned() {
		add(t.Warning, "No assignee: "+name(id))
	}
	for _, id := range r.GetNonspawnable() {
		add(t.Warning, "Assignee cannot run workers: "+name(id))
	}
	for _, cp := range r.GetCapped() {
		add(t.Warning, fmt.Sprintf("%s is at its limit (%d running): %s", cp.GetAssignee(), cp.GetRunning(), name(cp.GetTask())))
	}
	for _, g := range r.GetGuarded() {
		add(t.Warning, "Held back ("+boardGuardReason(g.GetReason())+"): "+name(g.GetTask()))
	}
	for _, ended := range []struct {
		label string
		tasks []string
	}{
		{"Crashed", r.GetCrashedTasks()}, {"Timed out", r.GetTimedOutTasks()}, {"Stale", r.GetStaleTasks()},
		{"Blocked after repeated failures", r.GetGaveUpTasks()}, {"Rate limited", r.GetRateLimitedTasks()},
	} {
		for _, id := range ended.tasks {
			add(t.Danger, ended.label+": "+name(id))
		}
	}
	var counts []string
	for _, n := range []struct {
		label string
		n     int32
	}{
		{"reclaimed", r.GetReclaimed()}, {"promoted", r.GetPromoted()}, {"woken", r.GetWoke()},
		{"requeued", r.GetReconciled()}, {"interrupted", r.GetInterrupted()},
	} {
		if n.n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n.n, n.label))
		}
	}
	if len(counts) > 0 {
		add(t.Primary, strings.Join(counts, " · "))
	}
	if r.GetWaited() {
		add(t.Warning, "Another icebath server is dispatching this board")
	}
	if r.GetPressure() != "" {
		add(t.Warning, "Memory pressure: "+r.GetPressure())
	}
	if r.GetStuck() != "" && r.GetStuck() != tasks.GetStuck() {
		add(t.Danger, boardConciseStuck(r.GetStuck()))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...)
}

type boardDiagnosticsData struct {
	Rev    uint64
	Report *kanbanv1.DiagnosticsResponse
	Err    string
}

// boardDiagnostics lists the tasks the server warns about with clickable remedies.
var boardDiagnostics = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardDiagnosticsData{}))
	data := state.Use(c, storeRef.Current)
	severity, setSeverity := state.UseState(c, "")
	localRev, setLocalRev := state.UseState(c, 0)
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Diagnostics(bg, &kanbanv1.DiagnosticsRequest{Board: p.Board, Severity: severity})
			if bg.Err() == context.Canceled {
				return
			}
			next := boardDiagnosticsData{Rev: storeRef.Current.Get().Rev + 1, Report: resp}
			if err != nil {
				next.Err = rt.DescribeError(err).Message
			}
			storeRef.Current.Set(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Events, severity, localRev, shellSnap.Profile))

	sub := "Stuck, failing, and misconfigured tasks"
	if n := int(data.Report.GetCount()); n > 0 {
		sub = boardCount(n, "warning")
	}
	sevSel := boardSelect("kb-diag-severity", severity, setSeverity, []component.Choice[string]{
		{Item: component.Item{ID: "all", Label: "All severities"}, Value: ""},
		{Item: component.Item{ID: "error", Label: "Errors"}, Value: "error"},
		{Item: component.Item{ID: "critical", Label: "Critical"}, Value: "critical"},
	}, style.Cells(22))
	var rows []element.Node
	if p.HideHead {
		rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, FlexWrap: style.On, Gap: 1, FlexShrink: style.Off},
			component.Text(sub, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			sevSel,
		))
	} else {
		rows = append(rows, kit.SectionHead(t, "Diagnostics", sub, sevSel))
	}
	if n := boardErr(t, data.Err); n != nil {
		rows = append(rows, n)
	}
	if data.Report == nil {
		if data.Err == "" {
			rows = append(rows, kit.LoadingRow(t, "Loading diagnostics..."))
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
	}
	for _, tk := range data.Report.GetTasks() {
		id := tk.GetTask()
		var found []element.Node
		for i, w := range tk.GetWarnings() {
			found = append(found, boardRenderWarningCard(t, w, boardWarningHandlers{
				Prefix:  fmt.Sprintf("kb-diag-%s-%d", id, i),
				Board:   p.Board,
				TaskID:  id,
				Runtime: p.Runtime,
				OnNavigate: func(r nav.Route) {
					if p.OnCloseDialog != nil {
						p.OnCloseDialog()
					}
					if p.OnNavigate != nil {
						p.OnNavigate(r)
					}
				},
				OnNotice: p.OnNotice,
				OnReload: func() {
					setLocalRev(localRev + 1)
					if p.OnReload != nil {
						p.OnReload()
					}
				},
				OnOpenTab: func(taskID, tab, workspace string) {
					if p.OnCloseDialog != nil {
						p.OnCloseDialog()
					}
					if p.OnOpenTaskDialog != nil {
						p.OnOpenTaskDialog(taskDialogTarget{Board: p.Board, Task: taskID, Tab: tab, Workspace: workspace})
					} else {
						p.OnTask(taskID)
					}
				},
				OnOpenBoard: func(sec string) {
					if p.OnSection != nil {
						p.OnSection(sec)
					}
				},
				OnFocusNote: func(taskID string) {
					p.OnTask(taskID)
				},
				OnOpenMove: func(taskID, verb string) {
					if p.OnCloseDialog != nil {
						p.OnCloseDialog()
					}
					if p.OnOpenMove != nil {
						p.OnOpenMove(taskID, verb)
					} else {
						p.OnTask(taskID)
					}
				},
			}))
		}
		meta := id + " · " + tk.GetStatus()
		if tk.GetAssignee() != "" {
			meta += " · " + tk.GetAssignee()
		}
		if card := kit.GroupCard(t, tk.GetTitle(), meta, kit.SecondaryBtn("kb-diag-open-"+id, "Open task", style.ToneAuto, func() { p.OnTask(id) }), found...); card != nil {
			rows = append(rows, card)
		}
	}
	if len(data.Report.GetTasks()) == 0 {
		rows = append(rows, kit.GroupCard(t, "", "", nil, kit.StatusRow(t.Success, t.Success, "No warnings")))
	}
	if allowed := data.Report.GetAllowed(); allowed != "" && allowed != "any" {
		rows = append(rows, component.Text("Allowed assignees: "+allowed, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})
