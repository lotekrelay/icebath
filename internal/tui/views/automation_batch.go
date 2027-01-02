package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const batchRowsPage = 50

type autoBatchFormDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

type autoBatchFormState struct {
	dataset          string
	name             string
	distribution     string
	restricted       bool
	toolsets         string
	provider         string
	model            string
	effort           string
	speed            string
	instructions     string
	prefill          string
	writable         string
	workers          string
	batchSize        string
	maxSamples       string
	maxTurns         string
	rowTimeout       string
	retries          string
	requireReasoning string // "", "yes", "no"
	compress         string // "", "yes", "no"
}

// autoBatchFormDialog starts a batch run exposing all batchv1.Options fields with validation.
var autoBatchFormDialog = component.New(func(c *state.Ctx, p autoBatchFormDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	f, setF := state.UseState(c, autoBatchFormState{})
	tab, setTab := state.UseState(c, "dataset")
	optsResp, setOptsResp := state.UseState[*batchv1.StartOptionsResponse](c, nil)
	formErr, setFormErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	reqIDRef := state.UseRef(c, rand.Text())
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Batch == nil {
			return nil
		}
		batchSvc := svcs.Batch
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := batchSvc.StartOptions(bg, &batchv1.StartOptionsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			setOptsResp(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile))

	upd := func(fn func(*autoBatchFormState)) {
		next := f
		fn(&next)
		reqIDRef.Current = rand.Text()
		setF(next)
		if formErr != "" {
			setFormErr("")
		}
	}

	parsePosInt := func(raw, label, targetTab string, allowZero bool) (int32, bool, bool) {
		s := strings.TrimSpace(raw)
		if s == "" {
			return 0, false, true
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || (!allowZero && n == 0) {
			if allowZero {
				setFormErr(label + " must be a whole number (0 or greater).")
			} else {
				setFormErr(label + " must be a positive whole number.")
			}
			setTab(targetTab)
			return 0, false, false
		}
		return int32(n), true, true
	}

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Batch == nil {
			setFormErr("Batch service is unavailable.")
			return
		}
		ds := strings.TrimSpace(f.dataset)
		if ds == "" {
			setFormErr("Dataset JSONL path is required.")
			setTab("dataset")
			return
		}
		workers, _, ok := parsePosInt(f.workers, "Workers", "execution", false)
		if !ok {
			return
		}
		batchSize, _, ok := parsePosInt(f.batchSize, "Batch size", "execution", false)
		if !ok {
			return
		}
		maxSamples, _, ok := parsePosInt(f.maxSamples, "Max rows", "execution", false)
		if !ok {
			return
		}
		maxTurns, _, ok := parsePosInt(f.maxTurns, "Max turns", "execution", false)
		if !ok {
			return
		}
		retriesVal, hasRetries, ok := parsePosInt(f.retries, "Retries", "execution", true)
		if !ok {
			return
		}
		timeoutSecs, ok := autoParseDurationSecs(f.rowTimeout)
		if !ok {
			setFormErr("Row timeout must be a duration such as 90s or 5m.")
			setTab("execution")
			return
		}

		opts := &batchv1.Options{
			Name:         strings.TrimSpace(f.name),
			Dataset:      ds,
			BatchSize:    batchSize,
			Workers:      workers,
			Restricted:   f.restricted,
			MaxTurns:     maxTurns,
			Provider:     strings.TrimSpace(f.provider),
			Model:        strings.TrimSpace(f.model),
			Effort:       strings.TrimSpace(f.effort),
			Speed:        f.speed,
			Instructions: f.instructions,
			Prefill:      strings.TrimSpace(f.prefill),
			MaxSamples:   maxSamples,
			RowTimeout:   int32(timeoutSecs),
			Writable:     autoParseLines(f.writable),
		}
		if f.restricted {
			opts.Toolsets = autoParseCSV(f.toolsets)
		} else {
			opts.Distribution = f.distribution
		}
		if hasRetries {
			v := retriesVal
			opts.Retries = &v
		}
		if f.requireReasoning == "yes" {
			v := true
			opts.RequireReasoning = &v
		} else if f.requireReasoning == "no" {
			v := false
			opts.RequireReasoning = &v
		}
		if f.compress == "yes" {
			v := true
			opts.Compress = &v
		} else if f.compress == "no" {
			v := false
			opts.Compress = &v
		}

		batchSvc := svcs.Batch
		reqID := reqIDRef.Current
		setBusy(true)
		setFormErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := batchSvc.Start(bg, &batchv1.StartRequest{
				Options:   opts,
				RequestId: reqID,
			})
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				lbl := resp.GetJob().GetTitle()
				if lbl == "" {
					lbl = opts.Name
				}
				p.OnNotice("Started batch " + lbl)
			}
			p.OnClose()
		}()
	}

	defaults := optsResp.GetDefaults()
	workersHint := "Default"
	if n := defaults.GetWorkers(); n > 0 {
		workersHint = fmt.Sprintf("Default (%d)", n)
	}
	batchSizeHint := "Default"
	if n := defaults.GetBatchSize(); n > 0 {
		batchSizeHint = fmt.Sprintf("Default (%d)", n)
	}
	maxTurnsHint := "Default"
	if n := defaults.GetMaxTurns(); n > 0 {
		maxTurnsHint = fmt.Sprintf("Default (%d)", n)
	}
	timeoutHint := "Default"
	if n := defaults.GetRowTimeout(); n > 0 {
		timeoutHint = fmt.Sprintf("Default (%s)", autoFormatDurationSecs(int64(n)))
	}
	retriesHint := "Default"
	if defaults != nil && defaults.Retries != nil {
		retriesHint = fmt.Sprintf("Default (%d)", defaults.GetRetries())
	}

	boolDefaultLbl := func(v *bool) string {
		if v == nil {
			return "Default"
		}
		if *v {
			return "Default (yes)"
		}
		return "Default (no)"
	}

	formTabs := kit.SegmentedBar("batch-form-tab", []kit.SegmentOption{
		{Label: "Dataset", Value: "dataset"},
		{Label: "Model & Tools", Value: "model"},
		{Label: "Execution", Value: "execution"},
		{Label: "Output", Value: "output"},
	}, tab, setTab)

	var body []element.Node
	if formErr != "" {
		body = append(body, autoErrorPanel(t, formErr))
	}

	switch tab {
	case "model":
		body = append(body,
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Provider (optional)", autoInput("batch-f-provider", f.provider, func(v string) { upd(func(s *autoBatchFormState) { s.provider = v }) }, "Default provider", false, nil)),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Model (optional)", autoInput("batch-f-model", f.model, func(v string) { upd(func(s *autoBatchFormState) { s.model = v }) }, "Default model", false, nil)),
				),
			),
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Reasoning effort", component.Input(component.InputProps{
						Suggestions: []string{"low", "medium", "high", "max"},
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "batch-f-effort", Width: style.Full, Elevation: style.Flat},
								Value: state.Bind(f.effort, func(v string) { upd(func(s *autoBatchFormState) { s.effort = v }) }),
							},
							Placeholder: "Default",
						},
					})),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Speed tier", component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "batch-f-speed", Width: style.Full},
							Value: state.Bind(f.speed, func(v string) { upd(func(s *autoBatchFormState) { s.speed = v }) }),
						},
						Choices: component.Choices[string]{Options: []component.Choice[string]{
							{Item: component.Item{Label: "Default"}, Value: ""},
							{Item: component.Item{Label: "Normal"}, Value: "normal"},
							{Item: component.Item{Label: "Slow"}, Value: "slow"},
							{Item: component.Item{Label: "Fast"}, Value: "fast"},
							{Item: component.Item{Label: "Ultrafast"}, Value: "ultrafast"},
						}},
					})),
				),
			),
			autoField(t, "Extra instructions (optional)", autoTextArea("batch-f-inst", f.instructions, func(v string) { upd(func(s *autoBatchFormState) { s.instructions = v }) }, "Appended to system prompt, excluded from exported trajectories.", 2, false)),
			autoField(t, "Prefill JSON file (optional)", autoGrowInput("batch-f-prefill", f.prefill, func(v string) { upd(func(s *autoBatchFormState) { s.prefill = v }) }, "/path/to/prefill.json", false, nil)),
			autoField(t, "Writable folders (one per line, optional)", autoTextArea("batch-f-writable", f.writable, func(v string) { upd(func(s *autoBatchFormState) { s.writable = v }) }, "/path/to/writable/dir", 2, false)),
		)

	case "execution":
		body = append(body,
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Workers (optional)", autoInput("batch-exec-workers", f.workers, func(v string) { upd(func(s *autoBatchFormState) { s.workers = v }) }, workersHint, false, nil)),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Batch size (optional)", autoInput("batch-f-size", f.batchSize, func(v string) { upd(func(s *autoBatchFormState) { s.batchSize = v }) }, batchSizeHint, false, nil)),
				),
			),
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Max rows (optional)", autoInput("batch-exec-max", f.maxSamples, func(v string) { upd(func(s *autoBatchFormState) { s.maxSamples = v }) }, "All rows", false, nil)),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Max turns per row (optional)", autoInput("batch-f-turns", f.maxTurns, func(v string) { upd(func(s *autoBatchFormState) { s.maxTurns = v }) }, maxTurnsHint, false, nil)),
				),
			),
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Row timeout (optional)", autoInput("batch-f-timeout", f.rowTimeout, func(v string) { upd(func(s *autoBatchFormState) { s.rowTimeout = v }) }, timeoutHint, false, nil)),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Retries for failed rows", autoInput("batch-f-retries", f.retries, func(v string) { upd(func(s *autoBatchFormState) { s.retries = v }) }, retriesHint, false, submit)),
				),
			),
		)

	case "output":
		var defReasoning, defCompress *bool
		if defaults != nil {
			defReasoning = defaults.RequireReasoning
			defCompress = defaults.Compress
		}
		body = append(body,
			autoField(t, "Require reasoning content",
				kit.SegmentedBar("batch-new-reasoning", []kit.SegmentOption{
					{Label: boolDefaultLbl(defReasoning), Value: ""},
					{Label: "Yes", Value: "yes"},
					{Label: "No", Value: "no"},
				}, f.requireReasoning, func(v string) { upd(func(s *autoBatchFormState) { s.requireReasoning = v }) }),
				component.Text("When enabled, rows without model reasoning content are discarded.", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
			),
			autoField(t, "Compress output trajectories",
				kit.SegmentedBar("batch-new-compress", []kit.SegmentOption{
					{Label: boolDefaultLbl(defCompress), Value: ""},
					{Label: "Yes", Value: "yes"},
					{Label: "No", Value: "no"},
				}, f.compress, func(v string) { upd(func(s *autoBatchFormState) { s.compress = v }) }),
				component.Text("Compress exported trajectories to the target token budget after completion.", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
			),
		)

	default:
		dist := f.distribution
		if dist == "" {
			dist = defaults.GetDistribution()
		}
		var distOpts []component.Choice[string]
		var distHint, distWeights string
		for _, d := range optsResp.GetDistributions() {
			lbl := d.GetName()
			if d.GetOwn() {
				lbl += " (custom)"
			}
			distOpts = append(distOpts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: d.GetName()})
			if d.GetName() == dist {
				distHint = d.GetDescription()
				var shares []string
				for _, ch := range d.GetChances() {
					shares = append(shares, fmt.Sprintf("%s %d%%", ch.GetToolsets(), ch.GetPercent()))
				}
				distWeights = strings.Join(shares, " · ")
			}
		}
		body = append(body,
			autoField(t, "Dataset JSONL path", autoGrowInput("batch-new-ds", f.dataset, func(v string) { upd(func(s *autoBatchFormState) { s.dataset = v }) }, "/path/to/prompts.jsonl", true, nil)),
			autoField(t, "Batch name (optional)", autoInput("batch-new-name", f.name, func(v string) { upd(func(s *autoBatchFormState) { s.name = v }) }, "Defaults to dataset filename", false, nil)),
			autoSwitchRow(t, "batch-f-restricted", "Use fixed toolsets for every row", "Overrides toolset distribution sampling.", f.restricted, func(v bool) { upd(func(s *autoBatchFormState) { s.restricted = v }) }),
		)
		if f.restricted {
			body = append(body, autoField(t, "Allowed toolsets (comma-separated)", autoGrowInput("batch-f-toolsets", f.toolsets, func(v string) { upd(func(s *autoBatchFormState) { s.toolsets = v }) }, "Empty disables all tools", false, nil)))
		} else {
			body = append(body, autoField(t, "Toolset distribution",
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "batch-new-dist", Width: style.Full},
						Value: state.Bind(dist, func(v string) { upd(func(s *autoBatchFormState) { s.distribution = v }) }),
					},
					Choices:     component.Choices[string]{Options: distOpts},
					Placeholder: "Default",
				}),
				kit.TextOrNil(distHint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
				kit.TextOrNil(distWeights, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		}
	}

	submitLbl := "Start batch"
	if busy {
		submitLbl = "Starting..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "batch-new-modal",
		Title:     "New batch run",
		Subtitle:  "Run prompts in parallel over a JSONL dataset",
		SubHeader: formTabs,
		MaxWidth:  74,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("batch-new-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("batch-new-submit", submitLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

func autoBatchFullUsage(u *batchv1.Usage) string {
	if u == nil {
		return ""
	}
	var parts []string
	if u.GetInput() > 0 || u.GetOutput() > 0 {
		parts = append(parts, fmt.Sprintf("%d in / %d out tokens", u.GetInput(), u.GetOutput()))
	}
	if u.GetReasoning() > 0 {
		parts = append(parts, fmt.Sprintf("%d reasoning", u.GetReasoning()))
	}
	if u.GetCacheRead() > 0 || u.GetCacheWrite() > 0 {
		parts = append(parts, fmt.Sprintf("cache %d read / %d write", u.GetCacheRead(), u.GetCacheWrite()))
	}
	if u.GetApiCalls() > 0 {
		parts = append(parts, kit.Plural64(u.GetApiCalls(), "API call", "API calls"))
	}
	if u.GetCost() > 0 {
		parts = append(parts, fmt.Sprintf("$%.4f", u.GetCost()))
	}
	return strings.Join(parts, " · ")
}

type batchDetailDialogProps struct {
	Runtime            *rt.Runtime
	Name               string
	OnOpenRun          func(autoRunRef)
	OnOpenSession      func(string)
	OnOpenTrajectories func()
	OnClose            func()
	OnNotice           func(string)
}

// batchDetailDialog shows the summary, rows, statistics, and log of one batch and follows it while it runs.
var batchDetailDialog = component.New(func(c *state.Ctx, p batchDetailDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	tab, setTab := state.UseState(c, "summary")
	rowState, setRowState := state.UseState(c, "")
	offset, setOffset := state.UseState(c, 0)
	job, setJob := state.UseState[*runnerv1.Job](c, nil)
	detail, setDetail := state.UseState[*batchv1.GetResponse](c, nil)
	page, setPage := state.UseState[*batchv1.RowsResponse](c, nil)
	loadErr, setLoadErr := state.UseState(c, "")
	confirmRemove, setConfirmRemove := state.UseState(c, false)
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)

	state.UseEffect(c, func() state.Cleanup {
		setJob(nil)
		setDetail(nil)
		setPage(nil)
		setLoadErr("")
		setConfirmRemove(false)
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		f := cli.FollowJob(p.Runtime.Ctx(), &runnerv1.JobRequest{Owner: "batches", Id: p.Name}, setJob, icebath.FollowOptions{
			Events: func(ev icebath.FollowEvent) {
				if ev.Kind == icebath.FollowEnded && ev.Err != nil && p.Runtime.Ctx().Err() == nil {
					setLoadErr(rt.DescribeError(ev.Err).Message)
				}
			},
		})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Name))

	// Key detail/row reloads on stable progress values rather than the job pointer.
	jobState := job.GetState()
	jobDone := job.GetDone()
	jobTotal := job.GetTotal()
	jobPhase := job.GetPhase()

	// Refresh summary/detail whenever job progress changes even while viewing the Rows tab.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Batch == nil {
			return nil
		}
		batchSvc := svcs.Batch
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			resp, err := batchSvc.Get(bg, &batchv1.GetRequest{Name: p.Name})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
			} else {
				setDetail(resp)
				setLoadErr("")
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Name, jobState, jobDone, jobTotal, jobPhase, rev))

	state.UseEffect(c, func() state.Cleanup {
		if tab != "rows" {
			return nil
		}
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Batch == nil {
			return nil
		}
		batchSvc := svcs.Batch
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			resp, err := batchSvc.Rows(bg, &batchv1.RowsRequest{Name: p.Name, State: rowState, Offset: int32(offset), Limit: batchRowsPage})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
			} else {
				setPage(resp)
				setLoadErr("")
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Name, tab, rowState, offset, jobState, jobDone, jobTotal, rev))

	svcs := p.Runtime.Services()
	runJobOp := func(fallback string, closeAfter bool, fn func(context.Context, *rt.Services, string) (string, error)) {
		if svcs == nil || svcs.Runner == nil {
			return
		}
		curSvcs := svcs
		reqID := rand.Text()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			done, err := fn(bg, curSvcs, reqID)
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				if strings.TrimSpace(done) == "" {
					done = fallback
				}
				p.OnNotice(done)
			}
			if closeAfter {
				p.OnClose()
				return
			}
			bumpRev(0)
		}()
	}

	detailTabs := kit.SegmentedBar("batch-tab", []kit.SegmentOption{
		{Label: "Summary", Value: "summary"},
		{Label: "Rows", Value: "rows"},
		{Label: "Log", Value: "log"},
	}, tab, setTab)
	var body []element.Node
	var footerLeft element.Node
	if loadErr != "" {
		body = append(body, autoErrorPanel(t, loadErr))
	}
	switch {
	case tab == "rows":
		body = append(body,
			kit.SegmentedBar("batch-rows", []kit.SegmentOption{
				{Label: "All", Value: ""},
				{Label: "Done", Value: "done"},
				{Label: "Running", Value: "running"},
				{Label: "Failed", Value: "failed"},
				{Label: "Discarded", Value: "discarded"},
				{Label: "Stopped", Value: "stopped"},
			}, rowState, func(v string) {
				setRowState(v)
				setOffset(0)
			}),
			kit.Hairline(t, 1),
		)
		if page == nil {
			if loadErr == "" {
				body = append(body, kit.LoadingRow(t, "Loading rows..."))
			}
			break
		}
		var rows []element.Node
		for _, item := range page.GetRows() {
			r := item
			desc := strings.TrimSpace(r.GetPrompt())
			if r.GetPartial() {
				desc = strings.TrimSpace(desc + "\nHit turn limit")
			}
			if r.GetError() != "" {
				desc = strings.TrimSpace(desc + "\n" + r.GetError())
			}
			title := fmt.Sprintf("Row %d", r.GetIndex()+1)
			second := cmp.Or(
				autoDuration(r.GetStarted(), r.GetEnded()),
				autoUsage(r.GetUsage().GetInput()+r.GetUsage().GetOutput(), r.GetUsage().GetCost()),
			)
			var right []element.Node
			if r.GetRun() != "" || r.GetSession() != "" {
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("batch-row-%d", r.GetIndex()), "Details", style.ToneAuto, func() {
					p.OnOpenRun(autoRunRef{Run: r.GetRun(), Session: r.GetSession(), Title: p.Name + " · " + title})
				}))
			}
			if r.GetSession() != "" && p.OnOpenSession != nil {
				sid := r.GetSession()
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("batch-row-chat-%d", r.GetIndex()), "Open chat", style.ToneAuto, func() {
					p.OnClose()
					p.OnOpenSession(sid)
				}))
			}
			rows = append(rows, kit.DotListRow(t, autoStateDot(t, r.GetState()), title,
				autoMeta(r.GetState(), second), desc, right...))
		}
		if len(rows) == 0 {
			body = append(body, kit.EmptyState(t, "No rows", "", nil))
		} else {
			body = append(body, autoDialogRows(t, rows...))
		}
		if total := int(page.GetTotal()); total > batchRowsPage {
			pager := []element.Node{component.Text(fmt.Sprintf("%d–%d of %d", offset+1, min(offset+batchRowsPage, total), total), style.Style{FG: t.FGSecondary})}
			if offset > 0 {
				pager = append(pager, kit.SecondaryBtn("batch-rows-prev", "Previous", style.ToneAuto, func() { setOffset(max(offset-batchRowsPage, 0)) }))
			}
			if offset+batchRowsPage < total {
				pager = append(pager, kit.SecondaryBtn("batch-rows-next", "Next", style.ToneAuto, func() { setOffset(offset + batchRowsPage) }))
			}
			body = append(body, component.Row(component.Props{Gap: 1, AlignItems: style.Center}, pager...))
		}
	case tab == "log" && detail != nil:
		if len(detail.GetLog()) == 0 {
			body = append(body, kit.EmptyState(t, "Log is empty", "", nil))
		} else {
			logText := strings.Join(detail.GetLog(), "\n")
			footerLeft = kit.SecondaryBtn("batch-log-copy", "Copy log", style.ToneAuto, func() {
				if curApp != nil {
					_ = curApp.Clipboard().Write(logText)
				}
				if p.OnNotice != nil {
					p.OnNotice("Log copied")
				}
			})
			body = append(body, component.Text(logText, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
	case tab == "summary" && detail != nil:
		b := detail.GetBatch()
		o := detail.GetOptions()
		if b.GetReason() != "" {
			body = append(body, autoErrorPanel(t, b.GetReason()))
		}
		if b.GetState() == "running" && !b.GetHere() {
			body = append(body, autoWarnPanel(t, "Running in another icebath process."))
		}

		rowParts := []string{
			fmt.Sprintf("%d total", b.GetTotal()),
			fmt.Sprintf("%d done", b.GetDone()),
		}
		if b.GetRunning() > 0 {
			rowParts = append(rowParts, fmt.Sprintf("%d running", b.GetRunning()))
		}
		if b.GetSkipped() > 0 {
			rowParts = append(rowParts, fmt.Sprintf("%d skipped", b.GetSkipped()))
		}
		rowParts = append(rowParts, fmt.Sprintf("%d failed", b.GetFailed()), fmt.Sprintf("%d discarded", b.GetDiscarded()))
		if b.GetBatches() > 0 {
			rowParts = append(rowParts, fmt.Sprintf("%d/%d sub-batches", b.GetBatchesDone(), b.GetBatches()))
		}

		var execParts, modelParts []string
		if o.GetWorkers() > 0 {
			execParts = append(execParts, kit.Plural(int(o.GetWorkers()), "worker", "workers"))
		}
		if o.GetBatchSize() > 0 {
			execParts = append(execParts, fmt.Sprintf("batch size %d", o.GetBatchSize()))
		}
		if o.GetMaxTurns() > 0 {
			execParts = append(execParts, "max "+kit.Plural(int(o.GetMaxTurns()), "turn", "turns"))
		}
		if o.GetMaxSamples() > 0 {
			execParts = append(execParts, "first "+kit.Plural(int(o.GetMaxSamples()), "row", "rows"))
		}
		if o.GetRowTimeout() > 0 {
			execParts = append(execParts, "timeout "+autoFormatDurationSecs(int64(o.GetRowTimeout())))
		}
		if o.GetRetries() > 0 {
			execParts = append(execParts, kit.Plural(int(o.GetRetries()), "retry", "retries"))
		}

		if o.GetRestricted() {
			if len(o.GetToolsets()) == 0 {
				modelParts = append(modelParts, "toolsets: none")
			} else {
				modelParts = append(modelParts, "toolsets: "+strings.Join(o.GetToolsets(), ", "))
			}
		} else if o.GetDistribution() != "" {
			modelParts = append(modelParts, o.GetDistribution())
		}
		modelStr := autoMeta(o.GetProvider(), b.GetModel())
		if modelStr == "" {
			modelStr = o.GetModel()
		}
		if modelStr != "" {
			modelParts = append(modelParts, modelStr)
		}
		if o.GetEffort() != "" {
			modelParts = append(modelParts, "effort "+o.GetEffort())
		}
		if o.GetSpeed() != "" {
			modelParts = append(modelParts, "speed "+o.GetSpeed())
		}
		if o != nil && o.RequireReasoning != nil {
			if o.GetRequireReasoning() {
				modelParts = append(modelParts, "reasoning required")
			} else {
				modelParts = append(modelParts, "reasoning optional")
			}
		}
		if o != nil && o.Compress != nil && o.GetCompress() {
			modelParts = append(modelParts, "compress output")
		}

		rows := []element.Node{
			kit.ListRow(t, "Rows", strings.Join(rowParts, " · "), ""),
			kit.ListRow(t, "Dataset", "", o.GetDataset()),
		}
		if len(execParts) > 0 {
			rows = append(rows, kit.ListRow(t, "Execution", strings.Join(execParts, " · "), ""))
		}
		if len(modelParts) > 0 {
			rows = append(rows, kit.ListRow(t, "Model & tools", strings.Join(modelParts, " · "), ""))
		}
		if o.GetPrefill() != "" || len(o.GetWritable()) > 0 {
			var extra []string
			if o.GetPrefill() != "" {
				extra = append(extra, "prefill: "+o.GetPrefill())
			}
			if len(o.GetWritable()) > 0 {
				extra = append(extra, "writable: "+strings.Join(o.GetWritable(), ", "))
			}
			rows = append(rows, kit.ListRow(t, "Environment", "", strings.Join(extra, "\n")))
		}
		if u := autoBatchFullUsage(b.GetUsage()); u != "" {
			rows = append(rows, kit.ListRow(t, "Usage", u, ""))
		}
		if b.GetFolder() != "" {
			rows = append(rows, kit.ListRow(t, "Output folder", "", b.GetFolder()))
		}
		if b.GetTrajectories() != "" || b.GetCompressed() != "" || b.GetCompression() != "" {
			var trajLines []string
			hasExtra := b.GetCompressed() != "" || b.GetCompression() != ""
			if b.GetTrajectories() != "" {
				if hasExtra {
					trajLines = append(trajLines, "Raw: "+b.GetTrajectories())
				} else {
					trajLines = append(trajLines, b.GetTrajectories())
				}
			}
			if b.GetCompressed() != "" {
				trajLines = append(trajLines, "Compressed: "+b.GetCompressed())
			}
			if b.GetCompression() != "" {
				trajLines = append(trajLines, "Compression job: "+b.GetCompression())
			}
			var trajBtns []element.Node
			if copyPath := cmp.Or(b.GetCompressed(), b.GetTrajectories()); copyPath != "" {
				trajBtns = append(trajBtns, kit.SecondaryBtn("batch-copy-traj", "Copy path", style.ToneAuto, func() {
					if curApp != nil {
						_ = curApp.Clipboard().Write(copyPath)
					}
					if p.OnNotice != nil {
						p.OnNotice("Trajectories path copied")
					}
				}))
			}
			if p.OnOpenTrajectories != nil {
				trajBtns = append(trajBtns, kit.SecondaryBtn("batch-open-traj", "Open trajectories", style.ToneAuto, func() {
					p.OnClose()
					p.OnOpenTrajectories()
				}))
			}
			rows = append(rows, kit.ListRow(t, "Trajectories", "", strings.Join(trajLines, "\n"), trajBtns...))
		}
		if s := detail.GetStatistics(); s != nil {
			var statParts []string
			statParts = append(statParts, fmt.Sprintf("%d total", s.GetAssistantTurns()))
			statParts = append(statParts, fmt.Sprintf("%d with reasoning", s.GetWithReasoning()))
			if s.GetWithoutReasoning() > 0 {
				statParts = append(statParts, fmt.Sprintf("%d without reasoning", s.GetWithoutReasoning()))
			}
			if s.GetDiscarded() > 0 {
				statParts = append(statParts, fmt.Sprintf("%d discarded", s.GetDiscarded()))
			}
			if secs := int64(math.Round(s.GetDurationSeconds())); secs > 0 {
				statParts = append(statParts, kit.FormatDurationShort(time.Duration(secs)*time.Second))
			}
			rows = append(rows, kit.ListRow(t, "Assistant turns", strings.Join(statParts, " · "), ""))
			for _, tool := range s.GetTools() {
				failStr := ""
				if tool.GetFailure() > 0 {
					failStr = kit.Plural(int(tool.GetFailure()), "failure", "failures")
				}
				rows = append(rows, kit.ListRow(t, tool.GetName(),
					autoMeta(kit.Plural(int(tool.GetCount()), "call", "calls"), fmt.Sprintf("%.0f%% succeeded", tool.GetSuccessRate()), failStr), ""))
			}
		}
		body = append(body, autoDialogRows(t, rows...))
	case loadErr == "":
		body = append(body, kit.LoadingRow(t, "Loading batch..."))
	}

	var canStop, canResume, canRemove bool
	if job != nil {
		canStop = job.GetStoppable()
		canResume = job.GetResumable()
		canRemove = job.GetRemovable()
	} else {
		bActs := detail.GetBatch().GetActions()
		canStop = slices.Contains(bActs, "stop")
		canResume = slices.Contains(bActs, "continue")
		canRemove = slices.Contains(bActs, "remove")
	}

	var actions []element.Node
	if svcs != nil && svcs.Runner != nil {
		if canResume {
			actions = append(actions, kit.SecondaryBtn("batch-detail-resume", "Resume", style.Primary, func() {
				runJobOp("Resumed "+p.Name, false, func(bg context.Context, s *rt.Services, reqID string) (string, error) {
					resp, err := s.Runner.ResumeJob(bg, &runnerv1.ResumeJobRequest{Owner: "batches", Id: p.Name, RequestId: reqID})
					return resp.GetDone(), err
				})
			}))
		}
		if canStop {
			lbl := "Stop"
			if job.GetPauses() {
				lbl = "Pause"
			}
			actions = append(actions, kit.SecondaryBtn("batch-detail-stop", lbl, style.Danger, func() {
				runJobOp("Stopped "+p.Name, false, func(bg context.Context, s *rt.Services, reqID string) (string, error) {
					resp, err := s.Runner.StopJob(bg, &runnerv1.StopJobRequest{Owner: "batches", Id: p.Name, RequestId: reqID})
					return resp.GetDone(), err
				})
			}))
		}
		if canRemove {
			actions = append(actions, kit.SecondaryBtn("batch-detail-rm", "Remove", style.Danger, func() { setConfirmRemove(true) }))
		}
	}
	actions = append(actions, kit.PrimaryBtn("batch-detail-done", "Done", style.Primary, p.OnClose))

	subtitle := ""
	if job != nil {
		subtitle = job.GetState()
		if job.GetTotal() > 0 && !strings.EqualFold(job.GetUnit(), "percent") {
			subtitle += fmt.Sprintf(" · %d/%d %s", job.GetDone(), job.GetTotal(), job.GetUnit())
		}
		if job.GetPhase() != "" && !strings.EqualFold(job.GetPhase(), job.GetState()) {
			subtitle = autoMeta(subtitle, job.GetPhase())
		}
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "batch-detail-modal",
		Title:      p.Name,
		Subtitle:   subtitle,
		SubHeader:  detailTabs,
		MaxWidth:   84,
		OnClose:    p.OnClose,
		FooterLeft: footerLeft,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}

	if confirmRemove {
		msg := "Removes this batch record, its output files, and its row sessions."
		if del := strings.TrimSpace(job.GetDeletes()); del != "" {
			msg = "Removing this batch will also delete " + del + "."
		}
		if job.GetState() == "running" {
			msg = "Stops the running batch first. " + msg
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "batch-remove-confirm",
			Title:        "Remove batch " + p.Name + "?",
			Message:      msg,
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemove(false) },
			OnConfirm: func() {
				setConfirmRemove(false)
				runJobOp("Removed "+p.Name, true, func(bg context.Context, s *rt.Services, reqID string) (string, error) {
					resp, err := s.Runner.RemoveJob(bg, &runnerv1.RemoveJobRequest{Owner: "batches", Id: p.Name, RequestId: reqID})
					return resp.GetDone(), err
				})
			},
		}))
	}
	return element.Fragment(nodes...)
})
