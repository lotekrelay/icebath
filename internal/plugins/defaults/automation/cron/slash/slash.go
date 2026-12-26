package slash

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/plugins/defaults/automation/cron/incidents"
	"github.com/lotekrelay/icebath/v2/internal/plugins/defaults/automation/cron/pausing"
	"github.com/lotekrelay/icebath/v2/internal/plugins/defaults/automation/cron/server"
	"github.com/lotekrelay/icebath/v2/internal/sessions"
	"github.com/lotekrelay/icebath/v2/internal/slash"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/strs"
)

type commands struct {
	config    *config.Config
	scheduler *server.Scheduler
	sessions  *sessions.Registry
}

// Register adds the /cron slash command for listing, explaining, pausing, resuming, and managing scheduled jobs.
func Register(registry *slash.Registry, cfg *config.Config, scheduler *server.Scheduler, stores *sessions.Registry) {
	registry.Register(commands{config: cfg, scheduler: scheduler, sessions: stores})
}

// usage lists the verbs /cron accepts.
const usage = "[list|status|doctor|tick|create <schedule> <prompt> [key=value...]|edit <job> key=value...|run <job> [context]|" +
	"stop <job> [<reason>]|remove <job>|runs <job> [count]|outputs <job> [number]|notepad <job> [list|get|set|delete|rename]|" +
	"incidents [<job>]|ack <incident>|inbox [count|read <session>|unread <session>]|pause <job> [until <time>]|resume <job> [at <time>]|" +
	"delays|lift <provider>|explain <schedule>]"

func (c commands) Commands(*config.Config) []slash.Command {
	return []slash.Command{{Name: "cron", UiAction: slash.OpenView("cron"), Usage: usage,
		Help: "Create, edit, run, stop, pause, resume and remove jobs, list them with their runs, outputs, notepads, incidents and " +
			"delays, read and mark the inbox, and check, report on and diagnose the scheduler",
		Run: c.run, Shows: []string{"list", "status", "doctor", "runs", "outputs", "notepad", "notes", "incidents", "inbox", "delays", "explain"},
		ShowsNot: []string{"notepad ... set ...", "notepad ... delete ...", "notepad ... rename ...",
			"notes ... set ...", "notes ... delete ...", "notes ... rename ...", "inbox read ...", "inbox unread ..."}},
		{Name: "blueprint", Aliases: []string{"bp"}, Usage: blueprintUsage,
			Help: "List automation blueprints, set one up with the agent asking for its values, or create it at once with slot=value pairs",
			Run:  c.blueprint, Values: c.blueprintValues}, {Name: "suggestions", Aliases: []string{"suggest"}, Usage: suggestionsUsage,
			Help: "List suggested automations, schedule or dismiss one, add the catalog starters, or clear accepted ones",
			Run:  c.suggestions}}
}

func (c commands) run(ctx context.Context, call *slash.Call) (string, error) {
	cfg, err := c.sessions.Profile(ctx, c.config, call.SessionID)
	if err != nil {
		return "", err
	}
	said := lang.Of(ctx)
	verb, rest, _ := strings.Cut(strings.TrimSpace(call.Argument), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(verb) {
	case "", "list":
		return c.list(said, cfg)
	case "stop", "cancel":
		return c.stop(cfg, rest)
	case "incidents":
		return c.incidents(said, cfg, rest)
	case "ack":
		if rest == "" {
			return "", fmt.Errorf("Usage: /cron ack <incident>. Run /cron incidents to list incidents.")
		}
		i, err := c.scheduler.Ack(ctx, cfg, rest)
		if err != nil {
			return "", err
		}
		return server.AckSaid(i), nil
	case "delays":
		return c.holds(said, cfg), nil
	case "explain":
		if rest == "" {
			return "", fmt.Errorf("Usage: /cron explain <schedule>, such as /cron explain 0 9 * * 1-5.")
		}
		return explain(said, cfg, rest)
	case "lift":
		if rest == "" {
			return "", fmt.Errorf("Usage: /cron lift <provider>. Run /cron delays to list active delays.")
		}
		h, err := c.scheduler.Lift(ctx, cfg, rest)
		if err != nil {
			return "", err
		}
		return "Lifted the delay on " + h.Provider + ". Its jobs will resume at the next check, and missed runs will follow each job's catch-up setting.", nil
	case "pause", "resume":
		const pausing = "Usage: /cron pause <job> [until <time>], or /cron resume <job> [at <time>]."
		if rest == "" {
			return "", errors.New(pausing)
		}
		found, after, err := c.named(cfg, rest)
		if err != nil {
			return "", err
		}
		// The words after the job are empty, or until or at followed by the time to pause until or resume at.
		ref, when := found.ID, ""
		if after != "" {
			word, moment, _ := strings.Cut(after, " ")
			if word = strings.ToLower(word); word != "until" && word != "at" || strings.TrimSpace(moment) == "" {
				return "", errors.New(pausing)
			}
			when = strings.TrimSpace(moment)
		}
		at := time.Time{}
		if when != "" {
			loc := time.Local
			if z, err := cfg.Zone(); err == nil && z != nil {
				loc = z
			}
			parsed, err := server.ParseUntil(when, time.Now().In(loc))
			if err != nil {
				return "", err
			}
			at = parsed
		}
		if strings.EqualFold(verb, "pause") {
			job, err := c.scheduler.PauseUntil(ctx, cfg, ref, "Paused with /cron pause.", at)
			if err != nil {
				return "", err
			}
			if !at.IsZero() {
				return "Paused " + job.Title() + " until " + said.When(at) + ", then it resumes automatically.", nil
			}
			return "Paused " + job.Title() + ". It runs again once resumed.", nil
		}
		job, err := c.scheduler.ResumeAt(ctx, cfg, ref, at)
		if err != nil {
			return "", err
		}
		if !job.ResumeAt.IsZero() {
			return job.Title() + " resumes " + said.When(job.ResumeAt.Local()) + ".", nil
		}
		return "Resumed " + job.Title() + ". Missed runs while paused follow its catch-up setting.", nil
	}
	if out, handled, err := c.control(ctx, call, cfg, verb, rest); handled {
		return out, err
	}
	return "", fmt.Errorf("Usage: /cron %s", usage)
}

// list formats the profile's scheduled jobs with next run times and active statuses, each time in said's words.
func (c commands) list(said *lang.Language, cfg *config.Config) (string, error) {
	jobs, err := c.scheduler.List(cfg)
	if err != nil {
		return "", err
	}
	if len(jobs) == 0 {
		return "No scheduled jobs yet.", nil
	}
	book := c.scheduler.Incidents(cfg)
	lines := []string{strs.Count(len(jobs), "scheduled job") + ":", ""}
	if store := c.scheduler.StoreHealth(cfg); !store.Writable {
		lines = append(lines, "⚠ The job store "+server.StoreWords(said, store)+" "+store.Fix+" Due jobs are held until then.", "")
	}
	if notice := c.scheduler.Unscheduled(cfg, jobs); notice != "" {
		lines = append(lines, "⚠ "+notice, "")
	}
	now := time.Now()
	for _, job := range jobs {
		line := job.Title() + " (" + job.ID + "): " + job.Schedule.Display
		switch {
		case !job.Runnable():
			line += ", " + job.Effective()
		case !job.NextRunAt.IsZero():
			line += ", next " + said.When(job.NextRunAt.Local())
			if late := now.Sub(job.NextRunAt); late > server.OverdueSlack && c.scheduler.Holding(cfg, job) == nil {
				line += ", overdue by " + strs.Span(late.Round(time.Minute))
			}
		}
		lines = append(lines, line, "  "+server.ExplainJob(said, cfg, job).Meaning)
		if job.State == server.Paused && !job.ResumeAt.IsZero() {
			lines = append(lines, "  ⏸ Paused until "+said.When(job.ResumeAt.Local())+", then it resumes automatically.")
		}
		if pausing.Pinned(job.Provider, job.Model) {
			pinned := strs.Filled(job.Model, job.Provider)
			if job.Model != "" && job.Provider != "" {
				pinned = job.Model + " on " + job.Provider
			}
			lines = append(lines, "  📌 Pinned to "+pinned+", with no fallback models.")
		}
		if open := book.Of(job.ID, true); len(open) > 0 {
			lines = append(lines, "  ⚠ "+incidentLine(said, open[0]))
		}
		if h := c.scheduler.Holding(cfg, job); h != nil {
			lines = append(lines, "  ⏸ "+h.Said(said))
		}
		if job.Retry != nil {
			lines = append(lines, "  ↻ "+job.Retry.Said(said))
		}
		if job.LastFireError != "" {
			lines = append(lines, "  ⏸ "+job.LastFireError)
		}
		if !job.Queued.IsZero() {
			lines = append(lines, "  ⏭ A run-now asked for at "+said.Clock(job.Queued.Local())+" starts once the current run ends.")
		}
		if job.LastDeliveryError != "" {
			lines = append(lines, "  ⚠ The last result was not delivered: "+strs.Line(job.LastDeliveryError))
		}
	}
	return strings.Join(lines, "\n"), nil
}

// holds formats active provider rate-limit delays and affected jobs, each time in said's words.
func (c commands) holds(said *lang.Language, cfg *config.Config) string {
	jobs, _ := c.scheduler.List(cfg)
	active := c.scheduler.Holds(cfg).Active(time.Now())
	if len(active) == 0 {
		return "No provider limit is delaying jobs."
	}
	lines := []string{strs.Count(len(active), "delay") + ", soonest to lift first:", ""}
	for _, h := range active {
		var held []string
		for _, job := range jobs {
			if by := c.scheduler.Holding(cfg, job); by != nil && by.Provider == h.Provider && job.Runnable() {
				held = append(held, job.Title())
			}
		}
		line := fmt.Sprintf("%s until %s, its %s since %s", h.Provider, said.When(h.Until.Local()),
			strings.ReplaceAll(strs.Filled(h.Kind, "limit"), "_", " "), said.When(h.Since.Local()))
		if len(held) > 0 {
			line += ": " + strs.And(held)
		}
		lines = append(lines, line+".")
	}
	return strings.Join(append(lines, "", "/cron lift <provider> resumes its jobs before the provider delay expires."), "\n")
}

// incidents lists open and recent closed incidents for the profile or a specified job, and for a job also the failed runs the run ledger
// records, including the ones no incident still holds.
func (c commands) incidents(said *lang.Language, cfg *config.Config, ref string) (string, error) {
	job, ledger := "", ""
	if ref != "" {
		found, after, err := c.named(cfg, ref)
		switch {
		case err != nil:
			return "", err
		case after != "":
			return "", fmt.Errorf("/cron incidents takes one job, and %q after %s is not part of its name. Remove those extra words and try again.",
				strs.Line(after), found.Title())
		}
		job = found.ID
		total, latest, err := c.scheduler.FailedRuns(cfg, job)
		if err != nil {
			return "", err
		}
		if total > 0 {
			ledger = "The run ledger records " + strs.Count(total, "failed run") + " of " + found.Title() + ", the newest at " +
				said.When(latest.Local()) + ". /cron runs " + job + " lists them."
		}
	}
	book := c.scheduler.Incidents(cfg)
	listed := append(book.Of(job, true), closedOf(book, job)...)
	if len(listed) == 0 {
		return strings.TrimSpace("No incidents. " + ledger), nil
	}
	lines := []string{strs.Count(len(listed), "incident") + ", open first:", ""}
	for _, i := range listed {
		lines = append(lines, incidentLine(said, i))
	}
	if ledger != "" {
		lines = append(lines, "", ledger)
	}
	return strings.Join(append(lines, "", "/cron ack <incident> stops failure alerts for an incident."), "\n"), nil
}

// explain parses a schedule string and formats its description and next three run times, in said's words with the name of the
// profile's time zone.
func explain(said *lang.Language, cfg *config.Config, text string) (string, error) {
	loc := time.Local
	if z, err := cfg.Zone(); err == nil && z != nil {
		loc = z
	}
	schedule, err := server.ParseSchedule(text, time.Now().In(loc))
	if err != nil {
		return "", err
	}
	explained := server.Explain(said, schedule, loc, 3)
	lines := []string{explained.Meaning}
	if len(explained.Next) == 0 {
		lines = append(lines, "No upcoming runs.")
	}
	for _, next := range explained.Next {
		lines = append(lines, "  "+said.Day(next)+", "+said.When(next)+" "+next.Format("MST"))
	}
	if explained.Note != "" {
		lines = append(lines, explained.Note)
	}
	return strings.Join(lines, "\n"), nil
}

// closedOf returns up to 10 closed incidents for job, newest first.
func closedOf(book *incidents.Book, job string) []*incidents.Incident {
	var out []*incidents.Incident
	for _, i := range book.Of(job, false) {
		if !i.Open() && len(out) < 10 {
			out = append(out, i)
		}
	}
	return out
}

// incidentLine formats a single incident summary line, with its times in said's words.
func incidentLine(said *lang.Language, i *incidents.Incident) string {
	return fmt.Sprintf("%s, %s, %s: %s since %s, last %s. %s", i.ID, i.State, strings.ReplaceAll(i.Kind, "_", " "), strs.Count(i.Failures, "failure"),
		said.When(i.First.Local()), said.When(i.Last.Local()), strs.Full(strs.Line(i.Error)))
}
