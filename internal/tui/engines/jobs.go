package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type jobsSnapshot struct {
	Rev    uint64
	Loaded bool
	Jobs   []*runnerv1.Job
}

// JobsPanelProps configures the universal RunnerService job monitor (downloads, batches, trajectory compression).
type JobsPanelProps struct {
	Runtime       *rt.Runtime
	FilterOwner   string
	ExcludeOwner  string
	HideWhenEmpty bool
	Title         string
	EmptyTitle    string
	EmptyHint     string
	EmptyAction   element.Node
	OnOpen        func(*runnerv1.Job)
	RowActions    func(*runnerv1.Job) []element.Node
	OnNotice      func(string)
}

// JobsPanel streams live background jobs via Client.FollowJobs and exposes Stop/Resume/Remove controls
// with destructive removal confirmation whenever Job.deletes is non-empty or the job is still running.
var JobsPanel = component.New(func(c *state.Ctx, p JobsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(jobsSnapshot{}))
	snap := state.Use(c, storeRef.Current)
	pendingRemove, setPendingRemove := state.UseState[*runnerv1.Job](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		// Reset stale profile jobs & confirm overlay immediately on profile or owner filter switch.
		setPendingRemove(nil)
		cli := p.Runtime.Client()
		if cli == nil {
			storeRef.Current.Set(jobsSnapshot{Rev: 1, Loaded: true})
			return nil
		}
		storeRef.Current.Set(jobsSnapshot{})
		var rev uint64
		f := cli.FollowJobs(p.Runtime.Ctx(), &runnerv1.JobsRequest{Owner: p.FilterOwner}, func(resp *runnerv1.JobsResponse) {
			rev++
			storeRef.Current.Set(jobsSnapshot{
				Rev:    rev,
				Loaded: true,
				Jobs:   append([]*runnerv1.Job(nil), resp.GetJobs()...),
			})
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, p.FilterOwner, shellSnap.Profile))

	return renderJobsPanel(t, p, snap, pendingRemove, setPendingRemove)
})

func renderJobsPanel(t style.Theme, p JobsPanelProps, snap jobsSnapshot, pendingRemove *runnerv1.Job, setPendingRemove func(*runnerv1.Job)) element.Node {
	var visible []*runnerv1.Job
	for _, j := range snap.Jobs {
		if p.ExcludeOwner != "" && strings.EqualFold(j.GetOwner(), p.ExcludeOwner) {
			continue
		}
		visible = append(visible, j)
	}
	if len(visible) == 0 {
		if p.HideWhenEmpty {
			return nil
		}
		if !snap.Loaded {
			return kit.LoadingRow(t, "Loading background jobs...")
		}
		eTitle := p.EmptyTitle
		if eTitle == "" {
			eTitle = "No active background jobs"
		}
		eHint := p.EmptyHint
		if eHint == "" {
			eHint = "Long-running downloads, batches, and compressions stream live here."
		}
		return kit.EmptyState(t, eTitle, eHint, p.EmptyAction)
	}
	snap.Jobs = visible

	svcs := p.Runtime.Services()
	execRemove := func(j *runnerv1.Job) {
		if svcs == nil || svcs.Runner == nil || j == nil {
			return
		}
		title := cmp.Or(j.GetTitle(), j.GetKind(), j.GetId())
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Runner.RemoveJob(bg, &runnerv1.RemoveJobRequest{
				Owner:     j.GetOwner(),
				Id:        j.GetId(),
				RequestId: rand.Text(),
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(cmp.Or(strings.TrimSpace(resp.GetDone()), "Removed "+title))
			}
		}()
	}

	var rows []element.Node
	for _, job := range snap.Jobs {
		j := job
		idKey := j.GetOwner() + "-" + j.GetId()
		isPercent := strings.EqualFold(strings.TrimSpace(j.GetUnit()), "percent")

		ratio := 0.0
		hasProgress := false
		if isPercent && (j.GetTotal() > 0 || j.GetDone() > 0) {
			hasProgress = true
			denom := float64(j.GetTotal())
			if denom <= 0 {
				denom = 100
			}
			ratio = float64(j.GetDone()) / denom
		} else if j.GetTotal() > 0 {
			hasProgress = true
			ratio = float64(j.GetDone()) / float64(j.GetTotal())
		}
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}

		title := cmp.Or(j.GetTitle(), j.GetKind(), j.GetId())
		batch, isBatch := icebath.BatchOf(j)
		var metaParts []string
		st := strings.TrimSpace(j.GetState())
		if isBatch && batch != nil {
			if st != "" {
				metaParts = append(metaParts, st)
			}
			switch {
			case batch.GetFailed() > 0:
				metaParts = append(metaParts, fmt.Sprintf("%d failed", batch.GetFailed()))
			case batch.GetDiscarded() > 0:
				metaParts = append(metaParts, fmt.Sprintf("%d discarded", batch.GetDiscarded()))
			case batch.GetDone() > 0 && batch.GetTotal() > 0:
				metaParts = append(metaParts, fmt.Sprintf("%d/%d done", batch.GetDone(), batch.GetTotal()))
			case batch.GetDone() > 0:
				metaParts = append(metaParts, fmt.Sprintf("%d done", batch.GetDone()))
			case batch.GetTotal() > 0:
				metaParts = append(metaParts, fmt.Sprintf("0/%d done", batch.GetTotal()))
			}
		} else {
			if p.FilterOwner == "" {
				if ot := strings.TrimSpace(j.GetOwnerTitle()); ot != "" {
					metaParts = append(metaParts, ot)
				}
			}
			if st != "" {
				metaParts = append(metaParts, st)
			}
			if comp, ok := icebath.CompressionOf(j); ok && comp != nil && comp.GetId() != "" {
				metaParts = append(metaParts, comp.GetId())
			} else if mj, ok := icebath.ModelJobOf(j); ok && mj != nil && mj.GetModel() != "" {
				metaParts = append(metaParts, mj.GetModel())
			} else if ph := strings.TrimSpace(j.GetPhase()); ph != "" && !strings.EqualFold(ph, st) && len(metaParts) < 2 {
				metaParts = append(metaParts, ph)
			}
		}
		meta := strings.Join(metaParts, " · ")

		var actions []element.Node
		if p.OnOpen != nil {
			actions = append(actions, kit.SecondaryBtn("job-open-"+idKey, "Open", style.Primary, func() {
				p.OnOpen(j)
			}))
		}
		if p.RowActions != nil {
			actions = append(actions, p.RowActions(j)...)
		}

		runJobAction := func(fallback string, fn func(context.Context) (string, error)) {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				doneMsg, err := fn(bg)
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if p.OnNotice != nil {
					p.OnNotice(cmp.Or(strings.TrimSpace(doneMsg), fallback))
				}
			}()
		}

		if svcs != nil && svcs.Runner != nil {
			if j.GetResumable() {
				actions = append(actions, kit.PrimaryBtn("job-resume-"+idKey, "Resume", style.Primary, func() {
					runJobAction("Resumed "+title, func(bg context.Context) (string, error) {
						resp, err := svcs.Runner.ResumeJob(bg, &runnerv1.ResumeJobRequest{
							Owner:     j.GetOwner(),
							Id:        j.GetId(),
							RequestId: rand.Text(),
						})
						return resp.GetDone(), err
					})
				}))
			}
			if j.GetStoppable() {
				lbl := "Stop"
				fallback := "Stopped " + title
				if j.GetPauses() {
					lbl = "Pause"
					fallback = "Paused " + title
				}
				actions = append(actions, kit.SecondaryBtn("job-stop-"+idKey, lbl, style.Danger, func() {
					runJobAction(fallback, func(bg context.Context) (string, error) {
						resp, err := svcs.Runner.StopJob(bg, &runnerv1.StopJobRequest{
							Owner:     j.GetOwner(),
							Id:        j.GetId(),
							RequestId: rand.Text(),
						})
						return resp.GetDone(), err
					})
				}))
			}
			if j.GetRemovable() {
				actions = append(actions, kit.SecondaryBtn("job-rm-"+idKey, "Remove", style.ToneAuto, func() {
					if strings.TrimSpace(j.GetDeletes()) != "" || strings.EqualFold(j.GetState(), "running") {
						setPendingRemove(j)
						return
					}
					execRemove(j)
				}))
			}
		}

		rowNodes := []element.Node{
			kit.ListRow(t, title, meta, j.GetDetail(), actions...),
		}
		// Full details for openable / batch jobs belong in their detail modal, not as a fact wall on the list card.
		if p.OnOpen == nil && !isBatch {
			if facts := formatJobFacts(j.GetFacts()); facts != "" {
				rowNodes = append(rowNodes, component.Text(facts, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
		if hasProgress {
			var progParts []string
			if !isPercent {
				if strings.EqualFold(j.GetUnit(), "bytes") {
					progParts = append(progParts, fmt.Sprintf("%s / %s", kit.FormatBytes(j.GetDone()), kit.FormatBytes(j.GetTotal())))
				} else {
					progParts = append(progParts, strings.TrimSpace(fmt.Sprintf("%d / %d %s", j.GetDone(), j.GetTotal(), j.GetUnit())))
				}
			}
			if r := kit.FormatRate(j.GetRate(), j.GetUnit()); r != "" {
				progParts = append(progParts, r)
			}
			if left := j.GetLeft(); left != nil && left.AsDuration() > 0 {
				if eta := kit.FormatDurationShort(left.AsDuration()); eta != "" {
					progParts = append(progParts, eta+" left")
				}
			}
			rowNodes = append(rowNodes, component.Progress(component.ProgressProps{
				Props:       component.Props{Width: style.Full, Label: strings.Join(progParts, " · ")},
				Value:       ratio,
				ShowPercent: true,
			}))
		}
		if j.GetError() != "" {
			rowNodes = append(rowNodes, component.Text(j.GetError(), style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
		}
		rows = append(rows, component.Col(component.Props{Key: idKey, Width: style.Full, Gap: 1, FlexShrink: style.Off}, rowNodes...))
	}

	cardTitle := cmp.Or(p.Title, "Background jobs")
	cardSub := kit.Plural(len(rows), "job", "jobs")
	ownerLow := strings.ToLower(strings.TrimSpace(p.FilterOwner))
	if ownerLow == "batch" || ownerLow == "batches" {
		cardSub = kit.Plural(len(rows), "batch", "batches")
	}
	var out []element.Node
	if card := kit.GroupCard(t, cardTitle, cardSub, nil, rows...); card != nil {
		out = append(out, card)
	}
	if pendingRemove != nil {
		j := pendingRemove
		jTitle := cmp.Or(j.GetTitle(), j.GetId())
		msg := "This job is still running. Removing it stops the job and clears its record."
		if del := strings.TrimSpace(j.GetDeletes()); del != "" {
			if strings.EqualFold(j.GetState(), "running") {
				msg = "This job is still running. Removing it stops the job and deletes " + del + "."
			} else {
				msg = "Removing this job will also delete " + del + "."
			}
		}
		out = append(out, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "job-remove-confirm",
			Title:        "Remove " + jTitle + "?",
			Message:      msg,
			ConfirmLabel: "Remove",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setPendingRemove(nil) },
			OnConfirm: func() {
				setPendingRemove(nil)
				execRemove(j)
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, out...)
}

func formatJobFacts(facts []*runnerv1.Fact) string {
	if len(facts) == 0 {
		return ""
	}
	const maxListFacts = 2
	parts := make([]string, 0, maxListFacts)
	for _, f := range facts {
		if f == nil {
			continue
		}
		if f.Number != nil && f.GetNumber() == 0 {
			continue
		}
		if f.Number == nil && isZeroFactValue(f.GetValue()) {
			continue
		}
		lbl := cmp.Or(strings.TrimSpace(f.GetTitle()), strings.TrimSpace(f.GetKey()))
		val := formatFactValue(f)
		if lbl == "" || val == "" || isJobPathFact(f, val) {
			continue
		}
		parts = append(parts, lbl+": "+val)
		if len(parts) >= maxListFacts {
			break
		}
	}
	return strings.Join(parts, " · ")
}

func isZeroFactValue(raw string) bool {
	switch strings.TrimSpace(raw) {
	case "0", "0.0", "0.00", "$0", "$0.00", "$0.0000", "0%":
		return true
	}
	return false
}

func isJobPathFact(f *runnerv1.Fact, val string) bool {
	if strings.Contains(val, "/") || strings.Contains(val, `\`) {
		return true
	}
	key := strings.ToLower(strings.TrimSpace(cmp.Or(f.GetKey(), f.GetTitle())))
	switch key {
	case "folder", "dir", "directory", "path", "dataset", "trajectories", "output_path", "file":
		return true
	}
	return false
}

func formatFactValue(f *runnerv1.Fact) string {
	if f.Number != nil {
		n := f.GetNumber()
		unit := strings.TrimSpace(f.GetUnit())
		switch strings.ToLower(unit) {
		case "bytes":
			return kit.FormatBytes(int64(n))
		case "percent":
			return fmt.Sprintf("%.0f%%", n)
		case "seconds":
			return kit.FormatDurationShort(time.Duration(n * float64(time.Second)))
		case "usd":
			return fmt.Sprintf("$%.4f", n)
		case "":
			if v := strings.TrimSpace(f.GetValue()); v != "" {
				return v
			}
			return fmt.Sprintf("%g", n)
		default:
			u := formatFactUnit(n, unit)
			if v := strings.TrimSpace(f.GetValue()); v != "" {
				return v + " " + u
			}
			return fmt.Sprintf("%g %s", n, u)
		}
	}
	v := strings.TrimSpace(f.GetValue())
	if v == "" {
		return ""
	}
	if unit := strings.TrimSpace(f.GetUnit()); unit != "" && !strings.Contains(strings.ToLower(v), strings.ToLower(unit)) {
		n := 0.0
		if v == "1" {
			n = 1
		}
		return v + " " + formatFactUnit(n, unit)
	}
	return v
}

func formatFactUnit(n float64, unit string) string {
	if n != 1 {
		return unit
	}
	switch strings.ToLower(unit) {
	case "batches":
		return "batch"
	case "sub-batches":
		return "sub-batch"
	case "entries":
		return "entry"
	case "retries":
		return "retry"
	default:
		if strings.HasSuffix(unit, "s") && !strings.HasSuffix(unit, "ss") && len(unit) > 2 {
			return strings.TrimSuffix(unit, "s")
		}
		return unit
	}
}
