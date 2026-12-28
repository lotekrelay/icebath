package cron

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The ways to choose a job's model.
const (
	modelFollow = ""     // The jobs model, even when it changes
	modelKeep   = "keep" // The current main model, even if the main model changes later
	modelOwn    = "own"  // A specific model for this job
)

// draft is a job in the editor. Except for From, lists and numbers are kept as the text that the user edits.
type draft struct {
	Name, Prompt, Schedule, Zone    string
	Paused                          bool // Only for a new job
	PausedReason                    string
	Deliver, FailureDeliver         string
	Wrap, Mirror                    string // "on", "off", or empty to follow the settings
	Uses, Model, Provider           string // Uses is modelFollow, modelKeep or modelOwn
	Effort, Speed                   string
	Skills                          string // One per line
	From                            []string
	Continuity, Attach              bool
	Script, Interpreter             string
	NoAgent                         bool
	Monitor                         string
	Criteria, Threshold, ItemFormat string
	Restricted                      bool
	Toolsets, Writable              string // One per line
	Folder                          string
	Times, Grace, Limit, MissedRuns string
}

// startOf returns a new job's draft from the text after /cron create: a quoted schedule and a prompt, or only a prompt.
func startOf(text string) draft {
	text = strings.TrimSpace(text)
	if text != "" && (text[0] == '"' || text[0] == '\'') {
		if end := strings.IndexByte(text[1:], text[0]); end >= 0 {
			return draft{Schedule: text[1 : end+1], Prompt: strings.TrimSpace(text[end+2:])}
		}
	}
	return draft{Prompt: text}
}

// draftOf returns a draft with the job's current values.
func draftOf(j *cronv1.Job) draft {
	d := draft{
		Name: j.GetName(), Prompt: j.GetPrompt(), Schedule: j.GetSchedule(), Zone: j.GetTimezone(),
		Deliver: j.GetDeliver(), FailureDeliver: j.GetFailureDeliver(), Wrap: j.GetWrap(), Mirror: j.GetMirror(),
		Effort: j.GetEffort(), Speed: j.GetSpeed(), Skills: strings.Join(j.GetSkills(), "\n"), From: slices.Clone(j.GetContextFrom()),
		Continuity: j.GetContinuity(), Attach: j.GetAttach(), Script: j.GetScript(), Interpreter: j.GetInterpreter(),
		NoAgent: j.GetNoAgent(), Monitor: j.GetMonitor(), Restricted: j.GetRestricted(), Toolsets: strings.Join(j.GetToolsets(), "\n"),
		Writable: strings.Join(j.GetWritable(), "\n"), Folder: j.GetWorkdir(), Grace: lengthText(j.GetGrace()),
		Limit: lengthText(j.GetLimit()), MissedRuns: j.GetCatchUp(),
	}
	// The server shows a one-time schedule as "once at" and the time, but does not accept that form as input. The editor shows only the
	// time.
	if at, ok := strings.CutPrefix(d.Schedule, "once at "); ok {
		d.Schedule = strings.Replace(at, " ", "T", 1)
	}
	if j.GetPinned() {
		d.Uses, d.Model, d.Provider = modelOwn, j.GetModel(), j.GetProvider()
	}
	if n := j.GetRepeatTimes(); n > 0 {
		d.Times = strconv.Itoa(int(n))
	}
	if t := j.GetTriage(); t != nil {
		d.Criteria, d.ItemFormat = t.GetCriteria(), t.GetFormat()
		if t.GetThreshold() > 0 {
			d.Threshold = strconv.Itoa(int(t.GetThreshold()))
		}
	}
	return d
}

// changes returns the differences between d and was, so that a save sends only changed fields. The error describes an invalid number
// or duration, or a missing model.
func (d draft) changes(was draft, creating bool) (*cronv1.Changes, error) {
	out := &cronv1.Changes{}
	text := func(now, before string, into **string) {
		if now != before {
			*into = &now
		}
	}
	toggle := func(now, before bool, into **bool) {
		if now != before {
			*into = &now
		}
	}
	text(d.Name, was.Name, &out.Name)
	text(d.Prompt, was.Prompt, &out.Prompt)
	text(d.Schedule, was.Schedule, &out.Schedule)
	text(d.Zone, was.Zone, &out.Timezone)
	text(d.Deliver, was.Deliver, &out.Deliver)
	text(d.FailureDeliver, was.FailureDeliver, &out.FailureDeliver)
	text(d.Wrap, was.Wrap, &out.Wrap)
	text(d.Mirror, was.Mirror, &out.Mirror)
	text(d.Effort, was.Effort, &out.Effort)
	text(d.Speed, was.Speed, &out.Speed)
	text(d.Script, was.Script, &out.Script)
	text(d.Interpreter, was.Interpreter, &out.Interpreter)
	text(d.Monitor, was.Monitor, &out.Monitor)
	text(d.Folder, was.Folder, &out.Workdir)
	text(d.MissedRuns, was.MissedRuns, &out.CatchUp)
	toggle(d.NoAgent, was.NoAgent, &out.NoAgent)
	toggle(d.Continuity, was.Continuity, &out.Continuity)
	toggle(d.Attach, was.Attach, &out.Attach)
	if d.Skills != was.Skills {
		out.Skills = &cronv1.Names{Names: lines(d.Skills)}
	}
	if d.Writable != was.Writable {
		out.Writable = &cronv1.Names{Names: lines(d.Writable)}
	}
	if !slices.Equal(d.From, was.From) {
		out.ContextFrom = &cronv1.Names{Names: d.From}
	}
	if d.Restricted != was.Restricted || d.Restricted && d.Toolsets != was.Toolsets {
		out.Toolsets = &cronv1.Toolsets{Restricted: d.Restricted}
		if d.Restricted {
			out.Toolsets.Names = lines(d.Toolsets)
		}
	}
	switch pin := d.Uses == modelKeep; {
	case d.Uses == modelOwn && (was.Uses != modelOwn || d.Model != was.Model || d.Provider != was.Provider):
		if strings.TrimSpace(d.Model) == "" && strings.TrimSpace(d.Provider) == "" {
			return nil, errors.New(kit.T("Choose a model for the job, or let it use the jobs model."))
		}
		out.Model, out.Provider = &d.Model, &d.Provider
	case d.Uses != modelOwn && d.Uses != was.Uses:
		out.Pinned = &pin
	}
	if creating && d.Paused {
		out.Paused = &d.Paused
		text(d.PausedReason, "", &out.PausedReason)
	}
	if d.Criteria != was.Criteria || d.Criteria != "" && (d.Threshold != was.Threshold || d.ItemFormat != was.ItemFormat) {
		score, err := whole(kit.T("Lowest score"), d.Threshold)
		if err != nil {
			return nil, err
		}
		out.Triage = &cronv1.Triage{Criteria: d.Criteria, Threshold: score, Format: d.ItemFormat}
	}
	if d.Times != was.Times {
		times, err := whole(kit.T("Number of runs"), d.Times)
		if err != nil {
			return nil, err
		}
		out.RepeatTimes = &times
	}
	for _, l := range []struct {
		label, now, before string
		into               **int64
	}{{kit.T("Late start"), d.Grace, was.Grace, &out.Grace}, {kit.T("Longest run"), d.Limit, was.Limit, &out.Limit}} {
		if l.now == l.before {
			continue
		}
		n, ok := lengthOf(l.now)
		if !ok {
			return nil, errors.New(kit.T("%s: enter a duration, such as 90s, 15m, 2h or 1d.", l.label))
		}
		*l.into = &n
	}
	return out, nil
}

// whole parses a whole number that is not negative. Empty text means zero.
func whole(label, text string) (int32, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return 0, errors.New(kit.T("%s: enter a whole number.", label))
	}
	return int32(n), nil
}

// lines splits text into lines, trims them and drops the empty lines.
func lines(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// addLine adds a line to text, unless the text already has it.
func addLine(text, line string) string {
	all := lines(text)
	if !slices.Contains(all, line) {
		all = append(all, line)
	}
	return strings.Join(all, "\n")
}
