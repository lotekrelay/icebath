package server

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/lotekrelay/icebath/v2/internal/config"
	cronconfig "github.com/lotekrelay/icebath/v2/internal/plugins/defaults/automation/cron/config"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/strs"
)

// Issue is a health problem of one job found by Diagnose.
type Issue struct {
	Job, Name string
	// Problem says what is wrong, Detail adds the evidence, and Fix what to do about it.
	Problem, Detail, Fix string
	// Severe marks a problem that stops the job from running or delivering. Others are warnings.
	Severe bool
	// Key identifies the problem for the job across checks.
	Key string
}

// Diagnose checks every job of cfg and returns the problems found along with the number of jobs checked, formatting timestamps with said.
func (s *Scheduler) Diagnose(said *lang.Language, cfg *config.Config) ([]Issue, int, error) {
	jobs, err := s.List(cfg)
	if err != nil {
		return nil, 0, err
	}
	var out []Issue
	for _, job := range jobs {
		out = append(out, s.problemsOf(said, cfg, job, time.Now())...)
	}
	return out, len(jobs), nil
}

// problemsOf returns the problems of one job.
func (s *Scheduler) problemsOf(said *lang.Language, cfg *config.Config, job *Job, now time.Time) []Issue {
	name := cmp.Or(job.Name, job.ID)
	issue := func(key, problem, detail, fix string, severe bool) Issue {
		return Issue{Job: job.ID, Name: name, Problem: problem, Detail: detail, Fix: fix, Severe: severe, Key: key + ":" + job.ID}
	}
	open := "Read its runs to see what failed."
	var out []Issue
	active := job.Runnable()
	switch {
	case job.FailureStreak >= 3:
		out = append(out, issue("failing", name+" failed its last "+strs.Count(job.FailureStreak, "run"), strs.Line(job.LastError),
			open+" Resolve the reported error or pause the job.", true))
	case job.LastStatus == statusError:
		out = append(out, issue("failed", name+" failed its last run", strs.Line(job.LastError), open, false))
	case job.LastStatus == statusMissed:
		out = append(out, issue("missed", name+" missed its run", strs.Line(job.LastError),
			"Resume it with a new time, or run it now.", false))
	}
	if job.LastDeliveryError != "" {
		out = append(out, issue("undelivered", "Failed to deliver last result of "+name, strs.Line(job.LastDeliveryError),
			"Check where "+name+" delivers its result, then run it again.", false))
	}
	if job.LastFireError != "" {
		out = append(out, issue("held", "The last due run of "+name+" was held at "+said.When(job.LastFireErrorAt.Local()),
			job.LastFireError, "It will run at the next scheduled check, or you can run it now.", false))
	}
	// A run that started well past the instant it served was a catch-up. The note clears at the next on-time run.
	allowed := grace(job, cfg.GetDuration(cronconfig.Grace), jobZone(job, zone(cfg)))
	if !job.Fired.IsZero() && !job.LastRunAt.Before(job.Fired) && job.LastRunAt.Sub(job.Fired) > allowed {
		out = append(out, issue("late", name+" last ran as a catch-up, "+strs.Span(job.LastRunAt.Sub(job.Fired).Round(time.Minute))+" late",
			"It was scheduled for "+said.When(job.Fired.Local())+".", "This clears at the next on-time run. Keep icebath "+
				"running so runs start on time.", false))
	}
	if active && job.NoAgent && job.Script == "" {
		out = append(out, issue("empty", name+" is agentless without a script", "",
			"Give "+name+" a script to run, or let the agent run it.", true))
	}
	if active && job.Script != "" {
		if _, err := s.host.Script(cfg, job.Script, job.Interpreter); err != nil {
			out = append(out, issue("script", "Script for "+name+" cannot run", strs.Full(err.Error()), strs.Full(err.Error()), true))
		}
	}
	if active && job.Workdir != "" {
		if _, err := os.Stat(fsx.ExpandHome(job.Workdir)); errors.Is(err, fs.ErrNotExist) {
			out = append(out, issue("workdir", "Working folder for "+name+" is missing", job.Workdir,
				"Choose a folder that exists as the working folder of "+name+".", true))
		}
	}
	if job.Timezone != "" {
		if _, err := time.LoadLocation(job.Timezone); err != nil {
			out = append(out, issue("zone", "Invalid time zone for "+name+", so it uses the profile time zone", job.Timezone,
				"Give "+name+" a valid time zone, such as Europe/Paris.", false))
		}
	}
	switch {
	case active && job.NextRunAt.IsZero():
		out = append(out, issue("unscheduled", name+" is enabled without a next run time", "",
			"Check the schedule of "+name+", or pause and resume it.", false))
	case active && now.Sub(job.NextRunAt) > OverdueSlack && s.Holding(cfg, job) == nil:
		out = append(out, issue("overdue", name+" is overdue by "+strs.Span(now.Sub(job.NextRunAt).Round(time.Minute)), "",
			"Scheduled jobs are not running for this profile. Run /cron status to see why, and keep icebath running.", false))
	}
	if !job.Queued.IsZero() && now.Sub(job.Queued) > OverdueSlack && !s.Running(cfg, job.ID) {
		out = append(out, issue("queued", "A run-now of "+name+" has waited since "+said.When(job.Queued.Local()), "",
			"It will start at the next scheduled check when an icebath server is running for this profile. Run /cron status to check.", false))
	}
	return out
}
