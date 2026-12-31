package jobs

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Mark says how a job is doing.
func Mark(job *runnerv1.Job) ui.State {
	switch job.GetState() {
	case "running":
		return ui.Working
	case "done":
		return ui.Good
	case "failed":
		return ui.Failed
	case "cut":
		return ui.Attention
	}
	return ui.Off
}

// Word says how a job is doing in a word or two, with how far it is while it runs.
func Word(job *runnerv1.Job) string {
	switch job.GetState() {
	case "running":
		if at, ok := share(job); ok {
			return fmt.Sprintf("running %.0f%%", at*100)
		}
	case "cut":
		return "cut off"
	}
	return job.GetState()
}

// share is how much of a job is done, from 0 to 1, and false when the job does not say how much there is.
func share(job *runnerv1.Job) (float64, bool) {
	total := job.GetTotal()
	if total == 0 && job.GetUnit() == "percent" {
		total = 100
	}
	if total <= 0 {
		return 0, false
	}
	return min(float64(job.GetDone())/float64(total), 1), true
}

// amount writes a number of a unit as the runner service names units.
func amount(words *lang.Language, n float64, unit string) string {
	switch unit {
	case "bytes":
		return words.Size(n)
	case "percent":
		return words.Number(n) + "%"
	case "seconds":
		return span(words, time.Duration(n*float64(time.Second)))
	case "USD":
		return fmt.Sprintf("$%.2f", n)
	}
	return strings.TrimSpace(words.Number(n) + " " + unit)
}

// span writes how long something takes, without parts of a second once it takes one.
func span(words *lang.Language, d time.Duration) string {
	if d >= time.Second {
		return words.Span(d.Truncate(time.Second))
	}
	return words.Span(d.Truncate(time.Millisecond))
}

// counted says how far a job is, how fast it goes and how long it takes, as far as it knows. It is empty for a job that counts nothing.
func counted(words *lang.Language, job *runnerv1.Job) string {
	if job.GetUnit() == "" {
		return ""
	}
	done := amount(words, float64(job.GetDone()), job.GetUnit())
	if job.GetTotal() > 0 && job.GetUnit() != "percent" {
		done = amount(words, float64(job.GetDone()), map[bool]string{true: "bytes"}[job.GetUnit() == "bytes"]) + " of " +
			amount(words, float64(job.GetTotal()), job.GetUnit())
	}
	parts := []string{done}
	if Running(job) && job.GetRate() > 0 {
		parts = append(parts, amount(words, job.GetRate(), job.GetUnit())+" a second")
	}
	if Running(job) && job.GetLeft() != nil {
		parts = append(parts, span(words, job.GetLeft().AsDuration())+" left")
	}
	return strings.Join(parts, ", ")
}

// Row is a job as a line of a [ui.Browser].
func Row(job *runnerv1.Job) ui.Row {
	about := cmp.Or(job.GetError(), job.GetDetail(), job.GetOwnerTitle(), job.GetKind()) // The phase of a job that ended says the same as its state.
	if Running(job) {
		about = cmp.Or(job.GetPhase(), job.GetDetail(), job.GetOwnerTitle(), job.GetKind())
	}
	return ui.Row{State: Mark(job), Name: job.GetTitle(), About: about, Status: Word(job)}
}

// Bar shows how far a job is: a bar with the numbers under it, or the current step alone for a job that counts nothing. A job that ended
// shows what it counted.
func Bar(words *lang.Language, job *runnerv1.Job) element.Node {
	var bar, numbers element.Node
	at, known := share(job)
	if known && job.GetState() != "done" || Running(job) {
		bar = component.Progress(component.ProgressProps{Value: at, Indeterminate: !known, ShowPercent: known, Style: style.Style{MaxWidth: 60}})
	}
	if text := counted(words, job); text != "" {
		numbers = ui.Quiet(text)
	}
	if bar == nil && numbers == nil {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, bar, numbers)
}

// Detail shows everything a job says about itself: how far it is, why it failed, when it ran and its facts.
func Detail(words *lang.Language, job *runnerv1.Job) element.Node {
	var failed element.Node
	if job.GetError() != "" {
		failed = ui.Status(ui.Failed, job.GetError())
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, Bar(words, job), failed, ui.Sheet(facts(words, job)...))
}

func facts(words *lang.Language, job *runnerv1.Job) []ui.Fact {
	var all []ui.Fact
	add := func(label, value string, notes ...string) {
		if value != "" {
			all = append(all, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	step := "Step"
	switch job.GetState() {
	case "running":
	case "failed", "cut":
		step = "Last step"
	default:
		step = "Outcome"
	}
	if job.GetPhase() != "" && job.GetDetail() != "" {
		add(step, job.GetPhase(), job.GetDetail())
	} else {
		add(step, cmp.Or(job.GetPhase(), job.GetDetail()))
	}
	add("Service", cmp.Or(job.GetOwnerTitle(), job.GetOwner()))
	add("Work", job.GetKind())
	if job.GetStarted() != nil {
		add("Started", words.When(job.GetStarted().AsTime().Local()))
	}
	if job.GetStarted() != nil && job.GetEnded() != nil {
		add("Ended", words.When(job.GetEnded().AsTime().Local()), "After "+span(words, job.GetEnded().AsTime().Sub(job.GetStarted().AsTime())))
	}
	for _, f := range job.GetFacts() {
		value := f.GetValue()
		switch unit := f.GetUnit(); {
		case f.Number == nil || unit == "":
		case unit == "bytes" || unit == "percent" || unit == "seconds" || unit == "USD":
			value = amount(words, f.GetNumber(), unit)
		default:
			value = words.Number(f.GetNumber()) // The title names what it counts.
		}
		add(cmp.Or(f.GetTitle(), f.GetKey()), value)
	}
	return all
}

type panelProps struct {
	owner string
	empty element.Node
}

// Panel is a pane with the jobs of the service owner, or of every service when owner is empty. empty shows when there is none, usually
// made with [ui.Empty].
func Panel(owner string, empty element.Node) element.Node { return panel(panelProps{owner, empty}) }

var panel = component.New(func(c *state.Ctx, p panelProps) element.Node {
	words, controls := link.Words(c), Use(c)
	return ui.Show(Follow(c, p.owner), func(all []*runnerv1.Job) element.Node {
		return ui.Browse(ui.Browser[*runnerv1.Job]{Label: "Jobs", Items: all, Key: func(j *runnerv1.Job) string { return j.GetOwner() + "/" + j.GetId() },
			Row: Row, Text: func(j *runnerv1.Job) string { return j.GetOwnerTitle() + " " + j.GetKind() + " " + j.GetDetail() },
			Commands: controls.Commands, Detail: func(j *runnerv1.Job) element.Node { return Detail(words, j) }, Empty: p.empty})
	})
})

// Card shows one job where the person started it: its title, how far it is, the steps it went through and what it takes. It follows the
// job until it ends and then says how, and again when the job is resumed. It says so when the job is gone. It draws nothing for the zero Ref. The keys of its commands work while it shows.
func Card(ref Ref) element.Node {
	if ref == (Ref{}) {
		return nil
	}
	return card(ref)
}

var card = component.New(func(c *state.Ctx, ref Ref) element.Node {
	words, controls, data := link.Words(c), Use(c), One(c, ref)
	story, has := data.Value()

	// The follow of a job ends with the job. The list tells when it runs again, and when it is gone.
	all, listed := Follow(c, ref.Owner).Value()
	at := slices.IndexFunc(all, func(j *runnerv1.Job) bool { return j.GetId() == ref.ID })
	seen, over := state.UseRef(c, Ref{}), data.Phase() == link.Ended
	again := over && at >= 0 && Running(all[at])
	state.UseEffect(c, func() state.Cleanup {
		if at >= 0 {
			seen.Current = ref
		}
		if again {
			data.Reload()
		}
		return nil
	}, state.On(ref, at >= 0, again))
	gone := over && has && listed && at < 0 && seen.Current == ref

	var commands []ui.Command
	if has && !gone {
		commands = controls.Commands(story.Job)
	}
	ui.UseCommands(c, commands...)
	if gone {
		return ui.Status(ui.Off, story.Job.GetTitle()+" is no longer among the jobs of this server.")
	}
	return ui.Show(data, func(s Story) element.Node {
		const most = 6
		said := s.Steps[max(0, len(s.Steps)-most):]
		var failed element.Node
		if s.Job.GetError() != "" {
			failed = component.Text(s.Job.GetError(), ui.Prose)
		} else if s.Job.GetDetail() != "" {
			said = append(said[:len(said):len(said)], s.Job.GetDetail())
		}
		return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, Role: "group", Label: s.Job.GetTitle()},
			component.Row(component.Props{ColumnGap: 2, RowGap: 1, FlexWrap: style.On}, ui.Status(Mark(s.Job), s.Job.GetTitle()+", "+Word(s.Job)), ui.Buttons(false, commands...)),
			Bar(words, s.Job), component.Col(component.Props{}, ui.Quiet(strings.Join(said, "\n"), ui.Prose), failed))
	})
})
