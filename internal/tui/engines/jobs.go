package engines

import (
	"context"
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
	HideWhenEmpty bool
	Title         string
	EmptyTitle    string
	EmptyHint     string
	EmptyAction   element.Node
	OnNotice      func(string)
}

// JobsPanel streams live background jobs via Client.FollowJobs and exposes Stop/Resume/Remove controls
// with destructive removal confirmation whenever Job.deletes is non-empty.
var JobsPanel = component.New(func(c *state.Ctx, p JobsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(jobsSnapshot{}))
	snap := state.Use(c, storeRef.Current)
	pendingRemove, setPendingRemove := state.UseState[*runnerv1.Job](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			storeRef.Current.Set(jobsSnapshot{Rev: 1, Loaded: true})
			return nil
		}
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

	if len(snap.Jobs) == 0 {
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

	svcs := p.Runtime.Services()
	execRemove := func(j *runnerv1.Job) {
		if svcs == nil || svcs.Runner == nil || j == nil {
			return
		}
		title := j.GetTitle()
		if title == "" {
			title = j.GetKind()
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, err := svcs.Runner.RemoveJob(bg, &runnerv1.RemoveJobRequest{
				Owner: j.GetOwner(),
				Id:    j.GetId(),
			})
			if err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if p.OnNotice != nil {
				p.OnNotice("Removed: " + title)
			}
		}()
	}

	var rows []element.Node
	for _, job := range snap.Jobs {
		j := job
		ratio := 0.0
		if j.GetTotal() > 0 {
			ratio = float64(j.GetDone()) / float64(j.GetTotal())
			if ratio > 1 {
				ratio = 1
			}
		}

		title := j.GetTitle()
		if title == "" {
			title = j.GetKind()
		}
		var metaParts []string
		if ot := strings.TrimSpace(j.GetOwnerTitle()); ot != "" {
			metaParts = append(metaParts, ot)
		}
		if st := strings.TrimSpace(j.GetState()); st != "" {
			metaParts = append(metaParts, st)
		}
		if ph := strings.TrimSpace(j.GetPhase()); ph != "" {
			metaParts = append(metaParts, ph)
		}
		if batch, ok := icebath.BatchOf(j); ok && batch != nil {
			metaParts = append(metaParts, fmt.Sprintf("%d/%d done", batch.GetDone(), batch.GetTotal()))
		} else if comp, ok := icebath.CompressionOf(j); ok && comp != nil && comp.GetId() != "" {
			metaParts = append(metaParts, comp.GetId())
		} else if mj, ok := icebath.ModelJobOf(j); ok && mj != nil && mj.GetModel() != "" {
			metaParts = append(metaParts, mj.GetModel())
		}
		meta := strings.Join(metaParts, " · ")

		var actions []element.Node
		runJobAction := func(op string, fn func(context.Context) error) {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				if err := fn(bg); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					p.OnNotice(op + ": " + title)
				}
			}()
		}

		if svcs != nil && svcs.Runner != nil {
			if j.GetResumable() {
				actions = append(actions, kit.PrimaryBtn("job-resume-"+j.GetId(), "Resume", style.Primary, func() {
					runJobAction("Resumed", func(bg context.Context) error {
						_, err := svcs.Runner.ResumeJob(bg, &runnerv1.ResumeJobRequest{
							Owner: j.GetOwner(),
							Id:    j.GetId(),
						})
						return err
					})
				}))
			}
			if j.GetStoppable() {
				lbl := "Stop"
				if j.GetPauses() {
					lbl = "Pause"
				}
				actions = append(actions, kit.SecondaryBtn("job-stop-"+j.GetId(), lbl, style.Danger, func() {
					runJobAction(lbl, func(bg context.Context) error {
						_, err := svcs.Runner.StopJob(bg, &runnerv1.StopJobRequest{
							Owner: j.GetOwner(),
							Id:    j.GetId(),
						})
						return err
					})
				}))
			}
			if j.GetRemovable() {
				actions = append(actions, kit.SecondaryBtn("job-rm-"+j.GetId(), "Remove", style.ToneAuto, func() {
					if strings.TrimSpace(j.GetDeletes()) != "" {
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
		if j.GetTotal() > 0 {
			var progParts []string
			if strings.EqualFold(j.GetUnit(), "bytes") {
				progParts = append(progParts, fmt.Sprintf("%s / %s", kit.FormatBytes(j.GetDone()), kit.FormatBytes(j.GetTotal())))
			} else {
				progParts = append(progParts, strings.TrimSpace(fmt.Sprintf("%d / %d %s", j.GetDone(), j.GetTotal(), j.GetUnit())))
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
		rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rowNodes...))
	}

	cardTitle := p.Title
	if cardTitle == "" {
		cardTitle = "Background jobs"
	}
	var out []element.Node
	if card := kit.GroupCard(t, cardTitle, fmt.Sprintf("%d", len(rows)), nil, rows...); card != nil {
		out = append(out, card)
	}
	if pendingRemove != nil {
		j := pendingRemove
		jTitle := j.GetTitle()
		if jTitle == "" {
			jTitle = j.GetId()
		}
		out = append(out, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "job-remove-confirm",
			Title:        "Remove " + jTitle + "?",
			Message:      "Removing this job will also delete " + j.GetDeletes() + ".",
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
})
