package system

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1/statusv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// health is the first page of System: what needs attention, what the installation is, how the server process does, and the reports a
// person shares with support.
var health = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "checks")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case strings.HasPrefix(v.Argument, "share") || strings.HasPrefix(v.Argument, "delete"):
			show("support")
		default:
			show("checks")
		}
	})
	return ui.Parts("Health", state.Bind(at, show),
		ui.Part{ID: "checks", Label: "Checks and facts", Content: checks()},
		ui.Part{ID: "process", Label: "Server process", Content: process()}, ui.Part{ID: "support", Label: "Support reports", Content: support()},
		settingsform.Part("health", v))
})

// run says which checks to run, on top of the results that show.
type run struct {
	only    []string // Areas, checks or the start of their names. Empty runs all.
	online  bool     // Checks that reach the network run too.
	live    bool     // Checks that may cost money run too.
	repair  bool     // Repairs what can be repaired.
	finding string   // Repairs this finding alone.
	before  report
}

// report is what the checks found so far.
type report struct {
	planned int
	done    int
	now     string // The title of the check that finished last.
	results map[string]*doctorv1.Result
	summary *doctorv1.Summary
	at      time.Time
	said    []string // What the repairs did.
	failed  []string // What the repairs could not do.
}

// open runs the checks.
func (r run) open(ctx context.Context, conn link.Conn) (icebath.Stream[doctorv1.RunResponse], error) {
	return doctorv1connect.NewDoctorServiceClient(conn).Run(ctx, &doctorv1.RunRequest{Only: r.only, Offline: !r.online, Live: r.live,
		Repair: r.repair, Finding: r.finding})
}

// step adds a message of the run to the report. The summary ends the run.
func step(r run, now report, message *doctorv1.RunResponse) (report, *link.Outcome) {
	if now.results == nil {
		now.results = map[string]*doctorv1.Result{}
		for name, result := range r.before.results {
			now.results[name] = result
		}
		now.summary, now.at = r.before.summary, r.before.at
	}
	switch {
	case message.GetPlan() != nil:
		now.planned = len(message.GetPlan().GetChecks())
	case message.GetResult() != nil:
		result := message.GetResult()
		results := make(map[string]*doctorv1.Result, len(now.results)+1)
		for name, kept := range now.results {
			results[name] = kept
		}
		results[result.GetCheck().GetName()] = result
		now.results, now.done, now.now = results, now.done+1, result.GetCheck().GetTitle()
		for _, repair := range result.GetRepairs() {
			if repair.GetError() != "" {
				now.failed = append(slices.Clone(now.failed), repair.GetError())
			} else {
				now.said = append(slices.Clone(now.said), repair.GetSaid())
			}
		}
	case message.GetSummary() != nil:
		now.at = time.Now()
		if len(r.only) == 0 && r.finding == "" {
			now.summary = message.GetSummary()
		}
		out := link.Outcome{Said: strings.Join(now.said, "\n")}
		if len(now.failed) > 0 {
			out = link.Outcome{Tone: link.Broke, Said: strings.Join(now.failed, "\n"), Detail: out.Said}
		}
		return now, &out
	}
	return now, nil
}

// entry is a row of the Checks and facts list: a finding of a check, a check that has not run, or a fact about the installation.
type entry struct {
	key, group string
	check      *doctorv1.Check
	finding    *doctorv1.Finding
	repairs    []*doctorv1.Repair
	fact       *statusv1.Row
	section    *statusv1.Section
}

const (
	needs     = "Needs attention"
	inOrder   = "In order"
	dismissed = "Dismissed"
	notRun    = "Not checked"
)

var checks = component.View(func(c *state.Ctx) element.Node {
	program, words := state.Use(c, app.Current), link.Words(c)
	whole, showWhole := state.UseState(c, false)
	deep, setDeep := state.UseState(c, false)

	doctor := link.Task(c, link.Job[run, report]{Name: "Checks", Inline: true,
		Run: link.Drain(func(ctx context.Context, conn link.Conn, r run) (icebath.Stream[doctorv1.RunResponse], error) {
			return r.open(ctx, conn)
		}, step),
		Ask: func(r run) *link.Question {
			switch {
			case r.live:
				return &link.Question{Title: "Run the live checks?", Text: "They make real requests to your providers and services, which may cost money or take a while.", Yes: "Run them"}
			case r.repair:
				return &link.Question{Title: "Repair everything that can be repaired?", Text: strings.Join(repairable(r.before), "\n"), Yes: "Repair"}
			}
			return nil
		}})
	plan := link.Load(c, func(ctx context.Context, conn link.Conn) (*doctorv1.ChecksResponse, error) {
		return doctorv1connect.NewDoctorServiceClient(conn).Checks(ctx, &doctorv1.ChecksRequest{Live: true})
	})
	facts := link.Load(c, func(ctx context.Context, conn link.Conn) (*statusv1.ReportResponse, error) {
		depth := statusv1.Depth_DEPTH_FULL
		if deep {
			depth = statusv1.Depth_DEPTH_DEEP
		}
		return statusv1connect.NewStatusServiceClient(conn).Report(ctx, &statusv1.ReportRequest{Depth: depth})
	}, deep)
	now := doctor.State()
	dismiss := link.Do(c, link.Act[*doctorv1.Finding]{Name: "Dismiss a finding", Call: func(ctx context.Context, conn link.Conn, f *doctorv1.Finding) (link.Outcome, error) {
		_, err := doctorv1connect.NewDoctorServiceClient(conn).Dismiss(ctx, &doctorv1.DismissRequest{Ref: f.GetRef(), Restore: f.GetDismissed()})
		return link.Outcome{}, err
	}, Done: func(f *doctorv1.Finding, _ link.Outcome) {
		check, _, _ := strings.Cut(f.GetRef(), "/")
		doctor.Run(run{online: true, only: []string{check}, before: now})
	}})
	copied := link.Do(c, link.Act[bool]{Name: "Copy the report", Call: func(ctx context.Context, conn link.Conn, keys bool) (link.Outcome, error) {
		dump, err := statusv1connect.NewStatusServiceClient(conn).Dump(ctx, &statusv1.DumpRequest{Keys: keys})
		if err != nil {
			return link.Outcome{}, err
		}
		if err := program.Clipboard().Write(dump.GetText()); err != nil {
			return link.Outcome{Tone: link.Warned, Said: "The terminal does not let programs use the clipboard, so the report stays inside this window."}, nil
		}
		return link.Did("The report is on the clipboard, with secrets masked."), nil
	}})

	// The checks that stay on this computer run as the page opens, and again in another profile or on another server.
	here := state.Use(c, state.Use(c, link.Current).Server())
	state.UseEffect(c, func() state.Cleanup {
		doctor.Run(run{})
		return nil
	}, state.On(here.Join, here.Profile))

	planned, _ := plan.Value()
	told, _ := facts.Value()
	items := entries(now, planned, told, whole)
	look := ui.Can("Show what is in order", "g", func() { showWhole(!whole) })
	if whole {
		look.Label = "Show problems only"
	}
	page := []ui.Command{
		ui.Do("Check again", "r", doctor, run{before: now}),
		ui.Do("Check the network too", "o", doctor, run{online: true, before: now}),
		ui.Do("Run live checks", "l", doctor, run{online: true, live: true, before: now}),
		look,
		ui.Can(map[bool]string{false: "Verify keys and services", true: "Report without live checks"}[deep], "v", func() { setDeep(!deep) }),
		ui.Do("Copy as text", "y", copied, false),
	}
	if len(repairable(now)) > 0 {
		page = append(page, ui.Do("Repair everything", "shift+r", doctor, run{repair: true, before: now}))
	}
	if doctor.Pending() {
		page = append(page, ui.Can("Stop", "x", doctor.Cancel))
	}

	list := ui.Browse(ui.Browser[entry]{
		Label: "Findings and facts", Items: items, Page: page,
		Key: func(e entry) string { return e.key }, Group: func(e entry) string { return e.group }, Row: entry.row,
		Text:   func(e entry) string { return e.check.GetName() + " " + e.finding.GetFix() },
		Detail: entry.detail,
		Commands: func(e entry) []ui.Command {
			var all []ui.Command
			if e.finding.GetRepairable() && !e.finding.GetDismissed() {
				repair := ui.Do("Repair", "p", doctor, run{finding: e.finding.GetRef(), online: true, before: now})
				all = append(all, repair)
			}
			if e.check != nil {
				all = append(all, ui.Do("Check this again", "c", doctor, run{only: []string{e.check.GetName()}, online: true,
					live: e.check.GetReach() == doctorv1.Reach_REACH_LIVE, before: now}))
			}
			if e.finding != nil && e.finding.GetStatus() > doctorv1.Status_STATUS_GOOD {
				label := "Dismiss"
				if e.finding.GetDismissed() {
					label = "Restore"
				}
				all = append(all, ui.Do(label, "d", dismiss, e.finding))
			}
			return all
		},
	})
	var trouble element.Node
	if facts.Err() != nil || plan.Err() != nil {
		trouble = component.Col(component.Props{FlexShrink: style.Off}, broken(facts), broken(plan))
	}
	return ui.Page([]element.Node{summary(summaryProps{now: now, going: doctor.Pending(), ago: words.Ago(time.Since(now.at))}),
		ui.Buttons(false, page[0], page[1], page[3])}, ui.Outcome(doctor), trouble, list)
})

// broken shows why something could not be read, and nothing while it could.
func broken[T any](d link.Data[T]) element.Node {
	if d.Err() == nil {
		return nil
	}
	return ui.Show(d, func(T) element.Node { return nil })
}

// checked returns the names of the checks that ran, in order.
func (r report) checked() []string {
	var names []string
	for name := range r.results {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// repairable lists what a repair of everything would repair.
func repairable(r report) []string {
	var all []string
	for _, name := range r.checked() {
		for _, f := range r.results[name].GetFindings() {
			if f.GetRepairable() && !f.GetDismissed() && f.GetStatus() > doctorv1.Status_STATUS_NOTE {
				all = append(all, f.GetText())
			}
		}
	}
	return all
}

type summaryProps struct {
	now   report
	going bool
	ago   string
}

// summary is the page's one line: how the checks go, or what they found.
var summary = component.New(func(c *state.Ctx, p summaryProps) element.Node {
	if p.going {
		return component.Row(component.Props{Gap: 2, MinWidth: style.Zero},
			component.Progress(component.ProgressProps{Label: "Checking", Value: float64(p.now.done), Max: float64(max(p.now.planned, 1)), Width: 20, FlexShrink: style.Off}),
			ui.Quiet(fmt.Sprintf("%d of %d  %s", p.now.done, p.now.planned, p.now.now), ui.Line))
	}
	var failures, warnings, good int
	for _, result := range p.now.results {
		for _, f := range result.GetFindings() {
			switch {
			case f.GetDismissed():
			case f.GetStatus() == doctorv1.Status_STATUS_FAIL:
				failures++
			case f.GetStatus() == doctorv1.Status_STATUS_WARN:
				warnings++
			case f.GetStatus() == doctorv1.Status_STATUS_GOOD:
				good++
			}
		}
	}
	if p.now.results == nil {
		return ui.Quiet("Not checked yet")
	}
	parts := []element.Node{}
	if failures > 0 {
		parts = append(parts, ui.Status(ui.Failed, strconv.Itoa(failures)+" failed"))
	}
	if warnings > 0 {
		parts = append(parts, ui.Status(ui.Attention, plural(warnings, "warning", "warnings")))
	}
	parts = append(parts, ui.Status(ui.Good, strconv.Itoa(good)+" in order"), ui.Quiet(p.ago))
	return component.Row(component.Props{Gap: 2}, parts...)
})

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// entries lists problems first, then the facts by section. What is in order, dismissed or not checked shows when whole is set.
func entries(now report, plan *doctorv1.ChecksResponse, told *statusv1.ReportResponse, whole bool) []entry {
	groups := map[string][]entry{}
	add := func(e entry) { groups[e.group] = append(groups[e.group], e) }
	for _, name := range now.checked() {
		result := now.results[name]
		for i, f := range result.GetFindings() {
			e := entry{key: name + "/" + strconv.Itoa(i) + f.GetRef(), group: inOrder, check: result.GetCheck(), finding: f, repairs: result.GetRepairs()}
			switch {
			case f.GetDismissed():
				e.group = dismissed
			case f.GetStatus() >= doctorv1.Status_STATUS_WARN:
				e.group = needs
			}
			add(e)
		}
	}
	for _, check := range plan.GetChecks() {
		if now.results[check.GetName()] == nil {
			add(entry{key: check.GetName(), group: notRun, check: check})
		}
	}
	slices.SortStableFunc(groups[needs], func(a, b entry) int { return int(b.finding.GetStatus()) - int(a.finding.GetStatus()) })
	all := groups[needs]
	if told.GetLeft() != "" {
		all = append(all, entry{key: "left", group: needs, fact: &statusv1.Row{Label: "The report is incomplete", Value: told.GetLeft(), Mark: statusv1.Mark_MARK_WARN}})
	}
	if whole {
		all = slices.Concat(all, groups[inOrder], groups[dismissed], groups[notRun])
	}
	for _, section := range told.GetSections() {
		for i, fact := range section.GetRows() {
			all = append(all, entry{key: section.GetName() + "/" + strconv.Itoa(i) + fact.GetLabel(), group: section.GetTitle(), fact: fact, section: section})
		}
	}
	return all
}

// marks and statuses translate the server's words for how a thing is doing.
var (
	marks = map[statusv1.Mark]ui.State{statusv1.Mark_MARK_GOOD: ui.Good, statusv1.Mark_MARK_OFF: ui.Off, statusv1.Mark_MARK_WARN: ui.Attention, statusv1.Mark_MARK_BAD: ui.Failed}
	found = map[doctorv1.Status]ui.State{doctorv1.Status_STATUS_GOOD: ui.Good, doctorv1.Status_STATUS_WARN: ui.Attention, doctorv1.Status_STATUS_FAIL: ui.Failed}
	reach = map[doctorv1.Reach]string{doctorv1.Reach_REACH_LOCAL: "On this computer", doctorv1.Reach_REACH_ONLINE: "Needs the network", doctorv1.Reach_REACH_LIVE: "May cost money"}
)

func (e entry) row() ui.Row {
	switch {
	case e.finding != nil:
		word := map[doctorv1.Status]string{doctorv1.Status_STATUS_WARN: "warning", doctorv1.Status_STATUS_FAIL: "failed", doctorv1.Status_STATUS_NOTE: "note"}[e.finding.GetStatus()]
		if e.finding.GetRepairable() && e.group == needs {
			word += ", repairable"
		}
		return ui.Row{State: found[e.finding.GetStatus()], Name: e.finding.GetText(), Status: word}
	case e.fact != nil:
		return ui.Row{State: marks[e.fact.GetMark()], Name: e.fact.GetLabel(), About: e.fact.GetValue()}
	}
	return ui.Row{State: ui.Off, Name: e.check.GetTitle(), Status: reach[e.check.GetReach()]}
}

func (e entry) detail() element.Node {
	if e.fact != nil {
		return ui.Sheet(ui.Fact{Label: e.fact.GetLabel(), Value: e.fact.GetValue(), State: marks[e.fact.GetMark()], Notes: e.fact.GetNotes(), Rows: factsOf(e.fact.GetRows())})
	}
	var parts []element.Node
	if e.finding.GetDetail() != "" {
		parts = append(parts, component.Text(e.finding.GetDetail(), ui.Prose))
	}
	if e.finding.GetFix() != "" {
		parts = append(parts, component.Col(component.Props{}, ui.Heading("What to do"), component.Text(e.finding.GetFix(), ui.Prose)))
	}
	for _, repair := range e.repairs {
		if repair.GetError() != "" {
			parts = append(parts, ui.Status(ui.Failed, repair.GetError()))
		} else if repair.GetSaid() != "" {
			parts = append(parts, ui.Status(ui.Good, repair.GetSaid()))
		}
	}
	parts = append(parts, ui.Quiet(e.check.GetTitle()+", the check "+e.check.GetName()+". "+reach[e.check.GetReach()]+".", ui.Prose))
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

func factsOf(rows []*statusv1.Row) []ui.Fact {
	all := make([]ui.Fact, len(rows))
	for i, r := range rows {
		all[i] = ui.Fact{Label: r.GetLabel(), Value: r.GetValue(), State: marks[r.GetMark()], Notes: r.GetNotes(), Rows: factsOf(r.GetRows())}
	}
	return all
}
