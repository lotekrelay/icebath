package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func conTrajectoryKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "turns":
		return "conversations"
	case "failed":
		return "failed replies"
	case "batch":
		return "batch"
	case "compressed":
		return "compressed"
	case "":
		return ""
	default:
		return strings.ReplaceAll(kind, "_", " ")
	}
}

type trajectoryUploadDialogProps struct {
	Runtime  *rt.Runtime
	File     *trajectoriesv1.File
	OnClose  func()
	OnNotice func(string)
}

// trajectoryUploadDialog sends one trajectory file to a destination from SessionService.Destinations.
var trajectoryUploadDialog = component.New(func(c *state.Ctx, p trajectoryUploadDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	dests, setDests := state.UseState(c, []*sessionsv1.Destination(nil))
	loaded, setLoaded := state.UseState(c, false)
	destName, setDestName := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string(nil))
	keep, setKeep := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	confirm, setConfirm := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")
	done, setDone := state.UseState(c, "")
	doneSent, setDoneSent := state.UseState(c, true)

	svcs := p.Runtime.Services()
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Sessions == nil {
			setLoaded(true)
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Sessions.Destinations(bg, &sessionsv1.DestinationsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			setLoaded(true)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			var list []*sessionsv1.Destination
			for _, d := range resp.GetDestinations() {
				if slices.Contains(d.GetFormats(), "trajectory") {
					list = append(list, d)
				}
			}
			setDests(list)
			if len(list) > 0 {
				setDestName(list[0].GetName())
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime))

	var dest *sessionsv1.Destination
	for _, d := range dests {
		if d.GetName() == destName {
			dest = d
		}
	}
	setValue := func(key, val string) {
		next := map[string]string{}
		for k, v := range values {
			next[k] = v
		}
		next[key] = val
		setValues(next)
	}
	validate := func() (map[string]string, bool) {
		send := map[string]string{}
		for _, f := range dest.GetFields() {
			v := strings.TrimSpace(values[f.GetKey()])
			if v == "" && f.GetNeeded() && !f.GetSaved() {
				setErrText(f.GetTitle() + " is required.")
				return nil, false
			}
			if v != "" {
				send[f.GetKey()] = v
			}
		}
		setErrText("")
		return send, true
	}
	askUpload := func() {
		if busy || dest == nil || svcs == nil || svcs.Trajectories == nil {
			return
		}
		if _, ok := validate(); !ok {
			return
		}
		setConfirm(true)
	}
	doUpload := func() {
		if busy || dest == nil || svcs == nil || svcs.Trajectories == nil {
			return
		}
		send, ok := validate()
		if !ok {
			return
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Minute)
			defer cancel()
			resp, err := svcs.Trajectories.Upload(bg, &trajectoriesv1.UploadRequest{
				Path:        p.File.GetPath(),
				Destination: dest.GetName(),
				Values:      send,
				Keep:        keep,
				RequestId:   rand.Text(),
			})
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			msg := cmp.Or(strings.TrimSpace(resp.GetMessage()), func() string {
				if resp.GetSent() {
					return "Uploaded trajectory file."
				}
				return "File was not uploaded (already present at destination)."
			}())
			setDoneSent(resp.GetSent())
			setDone(msg)
			if p.OnNotice != nil {
				p.OnNotice(msg)
			}
		}()
	}

	if confirm && dest != nil {
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "traj-up-confirm",
			Title:        "Upload to " + cmp.Or(dest.GetTitle(), dest.GetName()) + "?",
			Message:      fmt.Sprintf("Uploads %s (%s) to %s. Secrets are redacted before upload.", p.File.GetTitle(), kit.FormatBytes(p.File.GetSize()), cmp.Or(dest.GetTitle(), dest.GetName())),
			ConfirmLabel: "Upload",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				setConfirm(false)
				doUpload()
			},
		})
	}

	var body []element.Node
	switch {
	case !loaded:
		body = append(body, kit.LoadingRow(t, "Loading destinations..."))
	case done != "":
		tone := style.Success
		fg := t.Success
		if !doneSent {
			tone = style.Warning
			fg = t.Warning
		}
		body = append(body, kit.TintPanel(t, tone, 2, 0,
			component.Text(done, style.Style{FG: fg, TextWrap: style.WrapWord}),
		))
	case dest == nil:
		if errText == "" {
			body = append(body, kit.EmptyState(t, "No upload destinations", "Enable a destination plugin in Extensions.", nil))
		}
	default:
		if len(dests) > 1 {
			var opts []component.Choice[string]
			for _, d := range dests {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: d.GetTitle()}, Value: d.GetName()})
			}
			body = append(body, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "traj-up-dest", Width: style.Full, Disabled: busy},
					Value: state.Bind(destName, func(v string) {
						setDestName(v)
						setValues(nil)
						setErrText("")
					}),
				},
				Choices: component.Choices[string]{Options: opts},
			}))
		} else {
			body = append(body, component.Text(dest.GetTitle(), style.Style{FG: t.FG, Attrs: style.Bold}))
		}
		if dest.GetAbout() != "" {
			body = append(body, component.Text(dest.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if len(dest.GetFields()) > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		canKeep := false
		for idx, fl := range dest.GetFields() {
			f := fl
			key := f.GetKey()
			canKeep = canKeep || f.GetKeeps()
			if idx > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			if f.GetToggle() {
				body = append(body, kit.SettingRow(t, f.GetTitle(), "", f.GetAbout(),
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "traj-up-" + key, Disabled: busy},
							Value: state.Bind(values[key] == "true", func(on bool) {
								if on {
									setValue(key, "true")
								} else {
									setValue(key, "")
								}
							}),
						},
					}), false))
				continue
			}
			var mask rune
			if f.GetSecret() {
				mask = '•'
			}
			hint := ""
			if f.GetSaved() {
				hint = "Saved — leave blank to keep current value"
			} else if f.GetSecret() && strings.Contains(strings.ToLower(dest.GetName()+" "+dest.GetTitle()+" "+f.GetAbout()), "hugging") {
				hint = "hf_..."
			} else if f.GetTitle() != "" {
				hint = "Enter " + strings.ToLower(f.GetTitle()) + "..."
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(f.GetTitle(), style.Style{FG: t.FG}),
				kit.TextOrNil(f.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "traj-up-" + key, Width: style.Full, Material: style.Panel, Elevation: style.Flat, Disabled: busy},
							Value: state.Bind(values[key], func(v string) { setValue(key, v) }),
						},
						Placeholder: hint,
						OnSubmit:    func(string) { askUpload() },
					},
					Mask: mask,
				}),
			))
		}
		if canKeep {
			body = append(body,
				kit.Hairline(t, 1),
				kit.SettingRow(t, "Remember credentials", "", "Saves them to this profile for later uploads.",
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "traj-up-keep", Disabled: busy},
							Value: state.Bind(keep, setKeep),
						},
					}), false),
			)
		}
		if busy {
			body = append(body, kit.LoadingRow(t, "Uploading..."))
		}
	}
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	var acts []element.Node
	if done != "" {
		acts = append(acts, kit.PrimaryBtn("traj-up-done", "Done", style.Primary, p.OnClose))
	} else {
		acts = append(acts, kit.SecondaryBtn("traj-up-cancel", "Cancel", style.ToneAuto, p.OnClose))
		if dest != nil && !busy {
			acts = append(acts, kit.PrimaryBtn("traj-up-send", "Upload", style.Primary, askUpload))
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "traj-upload-dialog",
		Title:    "Upload " + p.File.GetTitle(),
		Subtitle: "Secrets are redacted before upload",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type conTrajectoryCompressProps struct {
	Runtime      *rt.Runtime
	Defaults     *trajectoriesv1.CompressOptions
	InitialInput string
	OnStarted    func(jobID string)
	OnClose      func()
	OnNotice     func(string)
}

// conTrajectoryCompressDialog configures and launches TrajectoriesService.Compress pre-filled from FilesResponse.Defaults.
var conTrajectoryCompressDialog = component.New(func(c *state.Ctx, p conTrajectoryCompressProps) element.Node {
	t := state.Use(c, app.Theme)
	d := p.Defaults
	initInput := cmp.Or(p.InitialInput, d.GetInput())
	initTarget := ""
	if d.GetTarget() > 0 {
		initTarget = strconv.Itoa(int(d.GetTarget()))
	}
	initSummary := ""
	if d.GetSummary() > 0 {
		initSummary = strconv.Itoa(int(d.GetSummary()))
	}
	initSample := ""
	if d.GetSample() > 0 {
		initSample = strconv.FormatFloat(d.GetSample(), 'g', 4, 64)
	}
	initSeed := ""
	if d.GetSeed() != 0 {
		initSeed = strconv.FormatInt(d.GetSeed(), 10)
	}

	inputPath, setInputPath := state.UseState(c, initInput)
	outputPath, setOutputPath := state.UseState(c, d.GetOutput())
	tokenizer, setTokenizer := state.UseState(c, d.GetTokenizer())
	targetStr, setTargetStr := state.UseState(c, initTarget)
	summaryStr, setSummaryStr := state.UseState(c, initSummary)
	sampleStr, setSampleStr := state.UseState(c, initSample)
	seedStr, setSeedStr := state.UseState(c, initSeed)
	modelStr, setModelStr := state.UseState(c, d.GetModel())
	dryRun, setDryRun := state.UseState(c, d.GetDry())
	busy, setBusy := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Trajectories == nil {
			return
		}
		opts := &trajectoriesv1.CompressOptions{
			Input:     strings.TrimSpace(inputPath),
			Output:    strings.TrimSpace(outputPath),
			Tokenizer: strings.TrimSpace(tokenizer),
			Model:     strings.TrimSpace(modelStr),
			Dry:       dryRun,
		}
		if s := strings.TrimSpace(targetStr); s != "" {
			v, err := strconv.Atoi(s)
			if err != nil || v < 0 {
				setErrText("Target token budget must be a non-negative whole number.")
				return
			}
			opts.Target = int32(v)
		}
		if s := strings.TrimSpace(summaryStr); s != "" {
			v, err := strconv.Atoi(s)
			if err != nil || v < 0 {
				setErrText("Summary token size must be a non-negative whole number.")
				return
			}
			opts.Summary = int32(v)
		}
		if s := strings.TrimSpace(sampleStr); s != "" {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v < 0 || v > 100 {
				setErrText("Sample percentage must be between 0 and 100.")
				return
			}
			opts.Sample = v
		}
		if s := strings.TrimSpace(seedStr); s != "" {
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				setErrText("Random seed must be a whole number.")
				return
			}
			opts.Seed = v
		}
		setErrText("")
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Trajectories.Compress(bg, &trajectoriesv1.CompressRequest{
				Options:   opts,
				RequestId: rand.Text(),
			})
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			jobID := ""
			if resp.GetCompression() != nil {
				jobID = resp.GetCompression().GetId()
			} else if resp.GetJob() != nil {
				jobID = resp.GetJob().GetId()
			}
			if p.OnNotice != nil {
				if dryRun {
					p.OnNotice("Started trajectory compression dry run")
				} else {
					p.OnNotice("Started trajectory compression job")
				}
			}
			p.OnClose()
			if jobID != "" && p.OnStarted != nil {
				p.OnStarted(jobID)
			}
		}()
	}

	field := func(id, label, placeholder, val string, set func(string)) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat, Disabled: busy},
						Value: state.Bind(val, set),
					},
					Placeholder: placeholder,
				},
			}),
		)
	}

	var body []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	body = append(body,
		field("traj-cmp-input", "Input file or folder", "Leave blank to use default folder", inputPath, setInputPath),
		field("traj-cmp-output", "Output file or folder (optional)", "Writes next to input when blank", outputPath, setOutputPath),
		component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				field("traj-cmp-tokenizer", "Tokenizer", "Profile default", tokenizer, setTokenizer),
			),
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				field("traj-cmp-model", "Summary model (optional)", "provider:model", modelStr, setModelStr),
			),
		),
		component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				field("traj-cmp-target", "Target token budget", "0 = default", targetStr, setTargetStr),
			),
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				field("traj-cmp-summary", "Summary token size", "0 = default", summaryStr, setSummaryStr),
			),
		),
		component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				field("traj-cmp-sample", "Sample % (0 = all)", "0–100", sampleStr, setSampleStr),
			),
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				field("traj-cmp-seed", "Random seed (0 = default)", "0", seedStr, setSeedStr),
			),
		),
		kit.SettingRow(t, "Dry run", "", "Compute counts and plan without writing output files.",
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "traj-cmp-dry", Disabled: busy},
					Value: state.Bind(dryRun, setDryRun),
				},
			}), false),
	)

	runLbl := "Start compression"
	if busy {
		runLbl = "Starting..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "traj-compress-dialog",
		Title:    "Compress trajectories",
		Subtitle: "Shrink trajectory files to a target token budget",
		MaxWidth: 74,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("traj-cmp-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("traj-cmp-submit", runLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type conTrajectoryJobProps struct {
	Runtime  *rt.Runtime
	JobID    string
	OnClose  func()
	OnNotice func(string)
}

// conTrajectoryJobDialog loads and displays full metrics and status for one trajectory compression job via TrajectoriesService.Job.
var conTrajectoryJobDialog = component.New(func(c *state.Ctx, p conTrajectoryJobProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	job, setJob := state.UseState[*trajectoriesv1.Job](c, nil)
	errText, setErrText := state.UseState(c, "")
	seq, setSeq := state.UseState(c, 0)

	tick := time.Duration(0)
	if job != nil && job.GetState() == "running" {
		tick = 3 * time.Second
	}
	state.UseInterval(c, tick, func() { setSeq(seq + 1) })

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Trajectories == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Trajectories.Job(bg, &trajectoriesv1.JobRequest{Id: p.JobID})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setJob(resp.GetJob())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.JobID, seq))

	var body []element.Node
	sub := p.JobID
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if job == nil {
		body = append(body, kit.LoadingRow(t, "Loading compression job details..."))
	} else {
		sub = fmt.Sprintf("%s · %s", job.GetId(), cmp.Or(job.GetState(), "unknown"))
		var kv []element.Node
		addKV := func(label, val string) {
			if strings.TrimSpace(val) != "" {
				kv = append(kv, kit.ListRow(t, label, val, ""))
			}
		}
		addKV("State", job.GetState())
		if job.GetTotal() > 0 || job.GetDone() > 0 {
			prog := fmt.Sprintf("%d / %d", job.GetDone(), job.GetTotal())
			if job.GetInFlight() > 0 {
				prog += fmt.Sprintf(" (%d in flight)", job.GetInFlight())
			}
			addKV("Progress", prog)
		}
		addKV("Compressed", fmt.Sprintf("%d compressed · %s",
			job.GetCompressed(), kit.Plural(int(job.GetSummaries()), "summary", "summaries")))
		var issueBits []string
		if job.GetSkipped() > 0 {
			issueBits = append(issueBits, fmt.Sprintf("%d skipped", job.GetSkipped()))
		}
		if job.GetFailed() > 0 {
			issueBits = append(issueBits, fmt.Sprintf("%d failed", job.GetFailed()))
		}
		if job.GetTimeouts() > 0 {
			issueBits = append(issueBits, fmt.Sprintf("%d timeouts", job.GetTimeouts()))
		}
		if len(issueBits) > 0 {
			addKV("Skipped & errors", strings.Join(issueBits, " · "))
		}
		if job.GetStarted() != nil {
			addKV("Started", job.GetStarted().AsTime().Local().Format("Jan 2, 15:04:05"))
		}
		if job.GetEnded() != nil {
			addKV("Ended", job.GetEnded().AsTime().Local().Format("Jan 2, 15:04:05"))
		}
		if job.GetOutput() != "" {
			outPath := job.GetOutput()
			kv = append(kv, kit.ListRow(t, "Output", "", outPath,
				kit.SecondaryBtn("traj-job-copy-out", "Copy path", style.ToneAuto, func() {
					conCopyNotice(curApp, outPath, "Output path copied", p.OnNotice)
				}),
			))
		}
		if job.GetMetricsFile() != "" {
			kv = append(kv, kit.ListRow(t, "Metrics file", "", job.GetMetricsFile()))
		}
		if opts := job.GetOptions(); opts != nil {
			var ob []string
			if opts.GetTokenizer() != "" {
				ob = append(ob, "tokenizer "+opts.GetTokenizer())
			}
			if opts.GetTarget() > 0 {
				ob = append(ob, fmt.Sprintf("target %d tokens", opts.GetTarget()))
			}
			if opts.GetSummary() > 0 {
				ob = append(ob, fmt.Sprintf("summary %d tokens", opts.GetSummary()))
			}
			if opts.GetModel() != "" {
				ob = append(ob, opts.GetModel())
			}
			if opts.GetDry() {
				ob = append(ob, "dry run")
			}
			if len(ob) > 0 {
				addKV("Options", strings.Join(ob, " · "))
			}
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, kv...))
		if reason := strings.TrimSpace(job.GetReason()); reason != "" {
			tone := style.Warning
			fg := t.Warning
			if job.GetState() == "failed" {
				tone = style.Danger
				fg = t.Danger
			}
			body = append(body, kit.TintPanel(t, tone, 2, 0,
				component.Text(reason, style.Style{FG: fg, TextWrap: style.WrapWord}),
			))
		}
		if m := job.GetMetrics(); m != nil {
			body = append(body,
				kit.Hairline(t, 1),
				component.Text("Compression metrics", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				kit.ListRow(t, "Tokens", fmt.Sprintf("%s → %s", formatTokens(m.GetTokensBefore()), formatTokens(m.GetTokensAfter())),
					fmt.Sprintf("Saved %s tokens (ratio %.2fx)", formatTokens(m.GetTokensSaved()), m.GetRatio())),
				kit.Hairline(t, 1),
				kit.ListRow(t, "Turns", fmt.Sprintf("%d → %d", m.GetTurnsBefore(), m.GetTurnsAfter()),
					fmt.Sprintf("%s removed · %d over limit", kit.Plural64(m.GetTurnsRemoved(), "turn", "turns"), m.GetOverLimit())),
				kit.Hairline(t, 1),
				kit.ListRow(t, "Run time", fmt.Sprintf("%.1fs", m.GetDurationSeconds()),
					fmt.Sprintf("%.0f%% success rate · %d summary errors", m.GetSuccessRate()*100, m.GetSummaryErrors())),
			)
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "traj-job-dialog",
		Title:    "Compression job",
		Subtitle: sub,
		MaxWidth: 82,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("traj-job-refresh", "Refresh", style.ToneAuto, func() { setSeq(seq + 1) }),
			kit.PrimaryBtn("traj-job-close", "Close", style.Primary, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})
