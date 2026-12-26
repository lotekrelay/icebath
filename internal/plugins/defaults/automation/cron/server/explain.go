package server

import (
	"cmp"
	"time"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/plugins/defaults/automation/cron/crontab"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/strs"
)

// Explained summarizes a schedule in plain English along with upcoming run times.
type Explained struct {
	// Meaning is a plain-English description of the schedule.
	Meaning string
	// Next lists upcoming run times in the target timezone.
	Next []time.Time
	// Note provides extra context about the previewed times, or is empty.
	Note string
}

// Explain describes s in plain English (with localized one-time timestamps in said) and computes up to count upcoming run times in zone.
func Explain(said *lang.Language, s Schedule, zone *time.Location, count int) Explained {
	if said == nil {
		said = lang.English()
	}
	var out Explained
	switch s.Kind {
	case KindCron:
		e, err := crontab.Parse(s.Expr, cmp.Or(s.Hash, unmade))
		if err != nil {
			out.Meaning = strs.Full(err.Error())
			return out
		}
		out.Meaning = e.Describe()
		hashed, random := e.Picks()
		switch {
		case hashed && s.Hash == "":
			out.Note = "H uses a hash of the job ID once created, so these times are an example."
		case random:
			out.Note = "R picks a random value on each run, so these times are one sample."
		}
	case KindInterval:
		out.Meaning = "Every " + strs.Span(s.Every) + ", measured from each run."
	case KindOnce:
		out.Meaning = "Once, at " + said.When(s.RunAt.In(zone)) + "."
	}
	last, now := time.Time{}, time.Now()
	for i := range count {
		next, err := NextRun(s, last, now, zone, i)
		if err != nil || next.IsZero() {
			break
		}
		out.Next = append(out.Next, next.In(zone))
		last, now = next, next
		if !s.Recurring() {
			break
		}
	}
	return out
}

// ExplainJob describes job's schedule using said for one-time timestamps and returns up to three upcoming run times in the job or profile
// timezone, bounded by remaining repeat runs. Active jobs start from NextRunAt, paused interval jobs and completed jobs report no upcoming times.
func ExplainJob(said *lang.Language, cfg *config.Config, job *Job) Explained {
	loc := jobZone(job, zone(cfg))
	count := 3
	if job.Repeat.Times != nil {
		count = min(count, max(*job.Repeat.Times-job.Repeat.Completed, 0))
	}
	explained := Explain(said, job.Schedule, loc, count)
	switch {
	case job.State == Completed:
		explained.Next = nil
	case job.Runnable() && !job.NextRunAt.IsZero():
		explained.Next = nil
		for next := job.NextRunAt; len(explained.Next) < count; {
			explained.Next = append(explained.Next, next.In(loc))
			if !job.Schedule.Recurring() {
				break
			}
			after, err := NextRun(job.Schedule, next, next, loc, job.Repeat.Completed)
			if err != nil || !after.After(next) {
				break
			}
			next = after
		}
	case job.Schedule.Kind == KindInterval:
		explained.Next = nil
	}
	return explained
}
