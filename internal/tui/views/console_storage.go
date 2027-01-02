package views

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type maintTask struct {
	Task    sessionsv1.Task
	Label   string
	Desc    string
	Run     string
	Check   string // empty when the task has no dry run
	Confirm string // empty when the task needs no confirmation
}

var maintTasks = []maintTask{
	{Task: sessionsv1.Task_TASK_OPTIMIZE, Label: "Optimize database", Run: "Optimize",
		Desc:    "Merges the search index and compacts the database file.",
		Confirm: "This merges the search index and compacts the session database."},
	{Task: sessionsv1.Task_TASK_OPTIMIZE_STORAGE, Label: "Rebuild search index", Run: "Rebuild", Check: "Dry run",
		Desc:    "Rebuilds a missing, damaged, or unfinished search index.",
		Confirm: "This rebuilds the session search index."},
	{Task: sessionsv1.Task_TASK_REPAIR, Label: "Repair database", Run: "Repair", Check: "Check",
		Desc:    "Checks the schema and search index and repairs them.",
		Confirm: "This repairs the session database in place."},
	{Task: sessionsv1.Task_TASK_RECOVER, Label: "Recover damaged database", Run: "Recover", Check: "Check",
		Desc:    "Copies readable sessions from a damaged database into a new file.",
		Confirm: "This copies readable sessions from the damaged database into a new file."},
	{Task: sessionsv1.Task_TASK_JOURNAL_MODE, Label: "Journal mode", Run: "Switch",
		Desc:    "WAL is faster. DELETE works on network drives.",
		Confirm: "This changes the SQLite journal mode for all profiles."},
	{Task: sessionsv1.Task_TASK_DELETE_EMPTY, Label: "Delete empty sessions", Run: "Delete", Check: "Dry run",
		Desc:    "Ended sessions without messages. Keeps pinned and archived ones.",
		Confirm: "This permanently deletes ended sessions without messages from this profile."},
	{Task: sessionsv1.Task_TASK_SWEEP_EMPTY, Label: "Delete abandoned sessions", Run: "Delete", Check: "Dry run",
		Desc:    "Empty sessions left behind by clients, cron jobs, and subagents.",
		Confirm: "This permanently deletes abandoned empty sessions."},
	{Task: sessionsv1.Task_TASK_RETITLE_SKILLS, Label: "Fix skill titles", Run: "Retitle", Check: "Dry run",
		Desc:    "Retitles sessions named after their opening skill.",
		Confirm: "This renames sessions titled after a skill, based on their first prompt."},
	{Task: sessionsv1.Task_TASK_ORPHANS, Label: "Relink chat app sessions", Run: "Relink", Check: "Dry run",
		Desc:    "Restores the missing chat on continued chat app sessions.",
		Confirm: "Links sessions to their matching chat."},
	{Task: sessionsv1.Task_TASK_BARE_MARKERS, Label: "Clean up tool-call markers", Run: "Clean up", Check: "Dry run",
		Desc:    "Removes leftover tool-call marker text from replies.",
		Confirm: "This removes marker text from stored replies. Tool calls and results are kept."},
}

type maintState struct {
	Rev     uint64
	Task    sessionsv1.Task
	Running bool
	Lines   []*sessionsv1.MaintainResponse
	Held    bool
	Done    bool
}

type maintenancePanelProps struct {
	Runtime   *rt.Runtime
	Journal   string
	OnChanged func()
	OnNotice  func(string)
}

// maintenancePanel runs one session store task at a time via Client.MaintainSessions and streams its output.
var maintenancePanel = component.New(func(c *state.Ctx, p maintenancePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(maintState{}))
	snap := state.Use(c, storeRef.Current)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	taskID, setTaskID := state.UseState(c, sessionsv1.Task_TASK_OPTIMIZE)
	confirm, setConfirm := state.UseState(c, false)
	force, setForce := state.UseState(c, false)
	compact, setCompact := state.UseState(c, true)
	backup, setBackup := state.UseState(c, true)
	partial, setPartial := state.UseState(c, false)
	mode, setMode := state.UseState(c, "")
	gapSecs, setGapSecs := state.UseState(c, "900")
	customPath, setCustomPath := state.UseState(c, "")
	source, setSource := state.UseState(c, "")
	output, setOutput := state.UseState(c, "")
	workDir, setWorkDir := state.UseState(c, "")
	reportPath, setReportPath := state.UseState(c, "")
	chunkSize, setChunkSize := state.UseState(c, "")

	// Cancel any active maintenance stream on unmount or profile switch and clear stale task state.
	state.UseEffect(c, func() state.Cleanup {
		setConfirm(false)
		setForce(false)
		storeRef.Current.Set(maintState{Rev: storeRef.Current.Get().Rev + 1})
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
				cancelRef.Current = nil
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	cur := maintTasks[0]
	for _, m := range maintTasks {
		if m.Task == taskID {
			cur = m
		}
	}
	if mode == "" {
		mode = strings.ToLower(p.Journal)
	}

	run := func(check, forced bool) {
		cli := p.Runtime.Client()
		if cli == nil {
			if p.OnNotice != nil {
				p.OnNotice("Disconnected from server")
			}
			return
		}
		if storeRef.Current.Get().Running {
			return
		}
		req := &sessionsv1.MaintainRequest{Task: cur.Task, Force: forced, Backup: backup, NoVacuum: !compact}
		switch cur.Task {
		case sessionsv1.Task_TASK_REPAIR:
			req.CheckOnly = check
			req.Path = strings.TrimSpace(customPath)
		case sessionsv1.Task_TASK_RECOVER:
			req.CheckOnly = check
			req.Path = strings.TrimSpace(source)
			req.WorkDir = strings.TrimSpace(workDir)
			req.Report = strings.TrimSpace(reportPath)
			if cs := strings.TrimSpace(chunkSize); cs != "" {
				n, err := strconv.Atoi(cs)
				if err != nil || n < 0 {
					if p.OnNotice != nil {
						p.OnNotice("Enter chunk size as a non-negative whole number.")
					}
					return
				}
				req.ChunkSize = int32(n)
			}
			if !check {
				req.Output = strings.TrimSpace(output)
				req.AllowPartial = partial
			}
		case sessionsv1.Task_TASK_JOURNAL_MODE:
			req.Mode = mode
			req.Path = strings.TrimSpace(customPath)
		case sessionsv1.Task_TASK_ORPHANS:
			secsVal, err := strconv.Atoi(strings.TrimSpace(gapSecs))
			if err != nil || secsVal < 0 {
				if p.OnNotice != nil {
					p.OnNotice("Enter the matching window as a non-negative number of seconds.")
				}
				return
			}
			secs := int32(secsVal)
			req.GapSeconds = &secs
			req.DryRun = check
		default:
			req.DryRun = check
		}
		label := cur.Label
		bg, cancel := context.WithCancel(p.Runtime.Ctx())
		cancelRef.Current = cancel
		cs := maintState{Rev: storeRef.Current.Get().Rev + 1, Task: cur.Task, Running: true}
		storeRef.Current.Set(cs)
		go func() {
			defer cancel()
			add := func(line *sessionsv1.MaintainResponse) {
				if strings.TrimSpace(line.GetLine()) == "" {
					return
				}
				cs.Lines = append(cs.Lines[:len(cs.Lines):len(cs.Lines)], line)
				if len(cs.Lines) > 100 {
					cs.Lines = cs.Lines[len(cs.Lines)-100:]
				}
			}
			last, err := cli.MaintainSessions(bg, req, func(m *sessionsv1.MaintainResponse) {
				if m.GetDone() {
					return
				}
				add(m)
				cs.Rev++
				storeRef.Current.Set(cs)
			})
			notice := label + " finished"
			switch {
			case bg.Err() != nil:
				notice = label + " stopped"
				add(&sessionsv1.MaintainResponse{Line: "Stopped", Tone: sessionsv1.Tone_TONE_WARN})
			case err != nil:
				notice = label + " failed"
				add(&sessionsv1.MaintainResponse{Line: rt.DescribeError(err).Message, Tone: sessionsv1.Tone_TONE_BAD})
			default:
				if last.GetFailed() {
					notice = label + " failed"
					last.Tone = sessionsv1.Tone_TONE_BAD
				} else if last.GetUnneeded() {
					notice = label + ": no action needed"
				}
				add(last)
				cs.Held = last.GetHeld()
			}
			cs.Running = false
			cs.Done = true
			cs.Rev++
			storeRef.Current.Set(cs)
			if !check && p.OnNotice != nil {
				p.OnNotice(notice)
			}
			if !check && p.OnChanged != nil {
				p.OnChanged()
			}
		}()
	}

	var opts []component.Choice[sessionsv1.Task]
	for _, m := range maintTasks {
		opts = append(opts, component.Choice[sessionsv1.Task]{Item: component.Item{Label: m.Label}, Value: m.Task})
	}
	sameTask := snap.Task == cur.Task

	var acts []element.Node
	if snap.Running {
		acts = append(acts, kit.SecondaryBtn("maint-stop", "Stop", style.Danger, func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}))
	} else {
		if cur.Check != "" {
			acts = append(acts, kit.SecondaryBtn("maint-check", cur.Check, style.ToneAuto, func() { run(true, false) }))
		}
		tone := style.Primary
		if cur.Run == "Delete" {
			tone = style.Danger
		}
		acts = append(acts, kit.PrimaryBtn("maint-run", cur.Run, tone, func() {
			if cur.Task == sessionsv1.Task_TASK_RECOVER && (strings.TrimSpace(source) == "" || strings.TrimSpace(output) == "") {
				if p.OnNotice != nil {
					p.OnNotice("Enter both the source database path and the output file path.")
				}
				return
			}
			setForce(false)
			if cur.Confirm != "" {
				setConfirm(true)
				return
			}
			run(false, false)
		}))
	}

	picker := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, JustifyContent: style.SpaceBetween, FlexWrap: style.On, FlexShrink: style.Off},
		component.Select(component.SelectProps[sessionsv1.Task]{
			Field: component.Field[sessionsv1.Task]{
				Props: component.Props{ID: "maint-task", Width: style.Cells(34), Disabled: snap.Running},
				Value: state.Bind(taskID, setTaskID),
			},
			Choices: component.Choices[sessionsv1.Task]{Options: opts},
		}),
		component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
	)
	body := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, picker,
			component.Text(strings.TrimSuffix(cur.Desc, "."), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		),
	}

	toggle := func(id, label string, val bool, set func(bool)) element.Node {
		return component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FG}),
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: id, Disabled: snap.Running},
					Value: state.Bind(val, set),
				},
			}),
		)
	}
	field := func(id, label, placeholder string, val string, set func(string)) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Disabled: snap.Running},
						Value: state.Bind(val, set),
					},
					Placeholder: placeholder,
				},
			}),
		)
	}
	switch cur.Task {
	case sessionsv1.Task_TASK_OPTIMIZE_STORAGE:
		body = append(body, toggle("maint-compact", "Compact afterwards", compact, setCompact))
	case sessionsv1.Task_TASK_REPAIR:
		body = append(body,
			toggle("maint-backup", "Back up first", backup, setBackup),
			field("maint-path", "Database path (optional)", "Uses active session database when blank", customPath, setCustomPath),
		)
	case sessionsv1.Task_TASK_BARE_MARKERS:
		body = append(body, toggle("maint-backup", "Back up first", backup, setBackup))
	case sessionsv1.Task_TASK_JOURNAL_MODE:
		body = append(body,
			kit.SegmentedBar("maint-mode", []kit.SegmentOption{
				{Label: "WAL", Value: "wal"},
				{Label: "DELETE", Value: "delete"},
			}, mode, setMode),
			field("maint-path", "Database path (optional)", "Uses active session database when blank", customPath, setCustomPath),
		)
	case sessionsv1.Task_TASK_ORPHANS:
		body = append(body, field("maint-gap", "Matching window in seconds", "900", gapSecs, setGapSecs))
	case sessionsv1.Task_TASK_RECOVER:
		body = append(body,
			field("maint-source", "Damaged database on the server", "/path/to/damaged.db", source, setSource),
			field("maint-output", "New database file", "/path/to/recovered.db", output, setOutput),
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					field("maint-workdir", "Work directory (optional)", "Temp directory", workDir, setWorkDir),
				),
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					field("maint-chunk", "Batch chunk size (optional)", "Default", chunkSize, setChunkSize),
				),
			),
			field("maint-report", "Report file path (optional)", "/path/to/report.json", reportPath, setReportPath),
			toggle("maint-partial", "Allow partial recovery", partial, setPartial),
		)
	}
	rows := []element.Node{component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)}

	if sameTask && (snap.Running || snap.Done) {
		var lines []element.Node
		for _, ln := range snap.Lines {
			fg := t.FGSecondary
			switch ln.GetTone() {
			case sessionsv1.Tone_TONE_GOOD:
				fg = t.Success
			case sessionsv1.Tone_TONE_WARN:
				fg = t.Warning
			case sessionsv1.Tone_TONE_BAD:
				fg = t.Danger
			}
			lines = append(lines, component.Text(strings.TrimSpace(ln.GetLine()), style.Style{FG: fg, TextWrap: style.WrapWord}))
		}
		if snap.Running {
			lines = append(lines, kit.LoadingRow(t, "Running..."))
		} else if len(lines) == 0 {
			lines = append(lines, component.Text("Done", style.Style{FG: t.Success}))
		}
		if snap.Held && !snap.Running {
			lines = append(lines, component.Box(component.Props{Padding: style.Edges{Top: 1}, FlexShrink: style.Off},
				kit.SecondaryBtn("maint-force", "Run anyway", style.Danger, func() {
					setForce(true)
					setConfirm(true)
				}),
			))
		}
		rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
	}

	nodes := []element.Node{kit.GroupCard(t, "Maintenance", "", nil, rows...)}
	if confirm {
		msg := cur.Confirm
		if msg == "" {
			msg = cur.Desc
		}
		if force {
			msg = strings.TrimSpace(msg + "\n\nAnother process is holding the session database open. Forcing this task may interrupt active sessions or fail if locks remain held.")
		}
		confirmLbl := cur.Run
		if force {
			confirmLbl = "Run anyway"
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "maint-confirm",
			Title:        cur.Label + "?",
			Message:      msg,
			ConfirmLabel: confirmLbl,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				setConfirm(false)
				run(false, force)
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

type prunePreview struct {
	Unused   bool
	Days     float64
	At       time.Time
	Filter   *sessionsv1.Filter
	Sessions []*sessionsv1.Session
	Bytes    int64
	Kept     string
}

func pruneKept(resp *sessionsv1.PruneResponse) string {
	var parts []string
	if n := resp.GetPinned(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d pinned", n))
	}
	if n := resp.GetOwned(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d in use", n))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " and ") + " kept"
}

type prunePanelProps struct {
	Runtime   *rt.Runtime
	OnChanged func()
	OnNotice  func(string)
}

// prunePanel previews and deletes old or unused sessions via SessionService.Prune.
var prunePanel = component.New(func(c *state.Ctx, p prunePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	kind, setKind := state.UseState(c, "idle")
	days, setDays := state.UseState(c, "90")
	archived, setArchived := state.UseState(c, false)
	filterSource, setFilterSource := state.UseState(c, "")
	filterProject, setFilterProject := state.UseState(c, "")
	filterModel, setFilterModel := state.UseState(c, "")
	filterSearch, setFilterSearch := state.UseState(c, "")
	showFilters, setShowFilters := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	confirm, setConfirm := state.UseState(c, false)
	found, setFound := state.UseState[*prunePreview](c, nil)

	// Reset preview state on profile switch so old profile session IDs can never be pruned.
	state.UseEffect(c, func() state.Cleanup {
		setFound(nil)
		setConfirm(false)
		setBusy(false)
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	svcs := p.Runtime.Services()
	notice := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	preview := func() {
		if svcs == nil || svcs.Sessions == nil || busy {
			return
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(days), 64)
		if err != nil || n < 0 || n > 36500 {
			notice("Enter a number of days")
			return
		}
		next := &prunePreview{Unused: kind == "unused", Days: n, At: time.Now()}
		req := &sessionsv1.PruneRequest{DryRun: true}
		if next.Unused {
			req.NeverActiveDays = &next.Days
		} else {
			next.Filter = &sessionsv1.Filter{
				ActiveBefore:    timestamppb.New(next.At.Add(-time.Duration(n * float64(24*time.Hour)))),
				IncludeArchived: archived,
				Source:          strings.TrimSpace(filterSource),
				Workspace:       strings.TrimSpace(filterProject),
				Model:           strings.TrimSpace(filterModel),
				Search:          strings.TrimSpace(filterSearch),
			}
			req.Filter = next.Filter
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			defer cancel()
			resp, err := svcs.Sessions.Prune(bg, req)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			next.Sessions = resp.GetSessions()
			next.Kept = pruneKept(resp)
			if !next.Unused && len(next.Sessions) > 0 {
				// Limit the deletion to the sessions listed in this preview.
				for _, s := range next.Sessions {
					next.Filter.Ids = append(next.Filter.Ids, s.GetId())
				}
				if est, err := svcs.Sessions.Prune(bg, &sessionsv1.PruneRequest{Filter: next.Filter, Estimate: true, Whole: true}); err == nil {
					next.Bytes = est.GetEstimate().GetPrunableBytes()
				}
			}
			setFound(next)
		}()
	}

	rows := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, JustifyContent: style.SpaceBetween, FlexWrap: style.On, FlexShrink: style.Off},
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "prune-kind", Width: style.Cells(22), Elevation: -1},
						Value: state.Bind(kind, func(v string) {
							setKind(v)
							setFound(nil)
						}),
					},
					Choices: component.Choices[string]{Options: []component.Choice[string]{
						{Item: component.Item{Label: "Idle for"}, Value: "idle"},
						{Item: component.Item{Label: "Never used for"}, Value: "unused"},
					}},
				}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "prune-days", Width: style.Cells(9), Elevation: -1},
							Value: state.Bind(days, func(v string) {
								setDays(v)
								setFound(nil)
							}),
						},
						Placeholder: "90",
						OnSubmit:    func(string) { preview() },
					},
				}),
				component.Text("days", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
			),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				func() element.Node {
					if kind != "idle" {
						return nil
					}
					lbl := "Filters"
					if showFilters {
						lbl = "Hide filters"
					}
					return kit.PlainBtn("prune-filters-toggle", lbl, t.Primary, false, func() { setShowFilters(!showFilters) })
				}(),
				kit.SecondaryBtn("prune-preview", "Preview", style.ToneAuto, preview),
			),
		),
	}
	if kind == "idle" {
		rows = append(rows, kit.SettingRow(t, "Include archived", "", "",
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "prune-archived"},
					Value: state.Bind(archived, func(on bool) {
						setArchived(on)
						setFound(nil)
					}),
				},
			}), false))
		if showFilters {
			fltInput := func(id, placeholder, val string, set func(string)) element.Node {
				return component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: id, Width: style.Full, Elevation: -1},
								Value: state.Bind(val, func(v string) { set(v); setFound(nil) }),
							},
							Placeholder: placeholder,
							OnSubmit:    func(string) { preview() },
						},
					}),
				)
			}
			rows = append(rows,
				component.Row(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
					fltInput("prune-source", "Source (e.g. tui, telegram, cron)", filterSource, setFilterSource),
					fltInput("prune-project", "Project or folder substring", filterProject, setFilterProject),
				),
				component.Row(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
					fltInput("prune-model", "Model name filter", filterModel, setFilterModel),
					fltInput("prune-search", "Title or message search", filterSearch, setFilterSearch),
				),
			)
		}
	}
	if busy {
		rows = append(rows, kit.LoadingRow(t, "Checking sessions..."))
	} else if found != nil && len(found.Sessions) == 0 {
		msg := "No sessions match"
		if found.Kept != "" {
			msg += " · " + found.Kept
		}
		rows = append(rows, component.Text(msg, style.Style{FG: t.FGSecondary}))
	} else if found != nil {
		meta := found.Kept
		if found.Bytes > 0 {
			meta = strings.TrimSuffix(kit.FormatBytes(found.Bytes)+" · "+meta, " · ")
		}
		rows = append(rows, kit.ListRow(t, kit.Plural(len(found.Sessions), "session matches", "sessions match"), meta, "",
			kit.SecondaryBtn("prune-delete", fmt.Sprintf("Delete %d", len(found.Sessions)), style.Danger, func() { setConfirm(true) }),
		))
		const shown = 50
		var lines []element.Node
		for i, s := range found.Sessions {
			if i == shown {
				lines = append(lines, component.Text(fmt.Sprintf("+%d more", len(found.Sessions)-shown), style.Style{FG: t.FGSecondary}))
				break
			}
			title := s.GetTitle()
			if title == "" {
				title = s.GetId()
			}
			lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
				component.Text(title, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
				component.Text(fmt.Sprintf("%s · %s", kit.Plural64(s.GetMessages(), "message", "messages"), s.GetUpdated().AsTime().Local().Format("Jan 2 2006")),
					style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			))
		}
		rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
	}

	nodes := []element.Node{kit.GroupCard(t, "Delete old sessions", "", nil, rows...)}
	if confirm && found != nil {
		target := found
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prune-confirm",
			Title:        fmt.Sprintf("Delete %s?", kit.Plural(len(target.Sessions), "session", "sessions")),
			Message:      "This permanently deletes these sessions and their messages.",
			ConfirmLabel: "Delete",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				setConfirm(false)
				if svcs == nil || svcs.Sessions == nil {
					return
				}
				setBusy(true)
				go func() {
					defer setBusy(false)
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
					defer cancel()
					req := &sessionsv1.PruneRequest{Filter: target.Filter}
					if target.Unused {
						// Keep the cutoff from the preview, so sessions that aged since then are left out.
						cutoff := target.Days + time.Since(target.At).Hours()/24
						req.NeverActiveDays = &cutoff
					}
					resp, err := svcs.Sessions.Prune(bg, req)
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					msg := "Deleted " + kit.Plural(len(resp.GetSessions()), "session", "sessions")
					if n := len(resp.GetSkipped()); n > 0 {
						msg += fmt.Sprintf(" · %d busy", n)
					}
					if resp.GetStoppedEarly() {
						msg += " · stopped early, database busy"
					}
					notice(msg)
					setFound(nil)
					p.Runtime.RefreshSessions()
					if p.OnChanged != nil {
						p.OnChanged()
					}
				}()
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

type storedPromptsPanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// storedPromptsPanel refreshes, checks, and repairs the system prompts stored with sessions.
var storedPromptsPanel = component.New(func(c *state.Ctx, p storedPromptsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
	busy, setBusy := state.UseState(c, false)
	confirm, setConfirm := state.UseState(c, false)
	result, setResult := state.UseState[*sessionsv1.RepairPromptsResponse](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		setResult(nil)
		setConfirm(false)
		setBusy(false)
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	svcs := p.Runtime.Services()
	notice := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	refresh := func(sid string) func() {
		return func() {
			if svcs == nil || svcs.Sessions == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
				defer cancel()
				resp, err := svcs.Sessions.RefreshPrompts(bg, &sessionsv1.RefreshPromptsRequest{SessionId: sid})
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				notice("Scheduled prompt refresh for " + kit.Plural(int(resp.GetSessions()), "session", "sessions"))
			}()
		}
	}
	repair := func(apply bool) {
		if svcs == nil || svcs.Sessions == nil || busy {
			return
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
			defer cancel()
			resp, err := svcs.Sessions.RepairPrompts(bg, &sessionsv1.RepairPromptsRequest{Apply: apply})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			setResult(resp)
			if apply {
				clearedN := len(resp.GetCleared())
				heldN := len(resp.GetHeld())
				switch {
				case clearedN == 0 && heldN > 0:
					notice(fmt.Sprintf("Could not repair %s (sessions busy or held)", kit.Plural(heldN, "prompt", "prompts")))
				case heldN > 0:
					notice(fmt.Sprintf("Repaired %s (%d held/busy)", kit.Plural(clearedN, "prompt", "prompts"), heldN))
				default:
					notice("Repaired " + kit.Plural(clearedN, "prompt", "prompts"))
				}
			}
		}()
	}

	var opts []kit.SplitOption
	if sessSnap.SessionID != "" {
		opts = append(opts, kit.SplitOption{ID: "session", Label: "Current session only", Run: refresh(sessSnap.SessionID)})
	}
	checkActs := []element.Node{kit.SecondaryBtn("prompts-check", "Check", style.ToneAuto, func() { repair(false) })}
	meta := ""
	var lines []element.Node
	if result != nil {
		cleared := map[string]bool{}
		for _, id := range result.GetCleared() {
			cleared[id] = true
		}
		held := map[string]string{}
		for _, f := range result.GetHeld() {
			held[f.GetId()] = f.GetReason()
		}
		left := 0
		for _, f := range result.GetFindings() {
			dot, text := t.Warning, f.GetId()+" · "+f.GetReason()
			if cleared[f.GetId()] {
				dot, text = t.Success, f.GetId()+" · repaired"
			} else {
				left++
				if why := held[f.GetId()]; why != "" {
					text = f.GetId() + " · " + why
				}
			}
			lines = append(lines, kit.StatusRow(dot, t.FGSecondary, text))
		}
		for _, f := range result.GetUnverifiable() {
			lines = append(lines, kit.StatusRow(t.FGDisabled, t.FGSecondary, f.GetId()+" · not checked: "+f.GetReason()))
		}
		switch {
		case left > 0:
			meta = fmt.Sprintf("%d need repair", left)
			checkActs = append(checkActs, kit.SecondaryBtn("prompts-repair", fmt.Sprintf("Repair %d", left), style.Warning, func() { setConfirm(true) }))
		case len(result.GetUnverifiable()) > 0:
			meta = fmt.Sprintf("%d not checked", len(result.GetUnverifiable()))
		default:
			meta = "no problems found"
		}
	}
	if busy {
		checkActs = []element.Node{component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}})}
	}
	rows := []element.Node{
		kit.ListRow(t, "Refresh prompts", "", "Rebuilds system prompts on the next message.",
			kit.SplitButton(kit.SplitButtonProps{ID: "prompts-refresh", Label: "Refresh all", OnDefault: refresh(""), Options: opts}),
		),
		kit.ListRow(t, "Check prompts", meta, "Finds system prompts stored with missing tools.", checkActs...),
	}
	if len(lines) > 0 {
		rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
	}
	nodes := []element.Node{kit.GroupCard(t, "Stored system prompts", "", nil, rows...)}
	if confirm {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prompts-repair-confirm",
			Title:        "Repair system prompts?",
			Message:      "This clears the damaged prompts. Each session rebuilds its prompt on the next message.",
			ConfirmLabel: "Repair",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				setConfirm(false)
				repair(true)
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})
