package safety

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// security is the page of the security check: what it found, and the warnings about dangerous code the agent writes.
var security = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "check")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case asked(v):
			show(settings)
		case v.Target == "security-guidance":
			show("warnings")
		default:
			show("check")
		}
	})
	return frame(ui.Parts("Security check", state.Bind(at, show),
		ui.Part{ID: "check", Label: "Findings", Content: findings()},
		ui.Part{ID: "warnings", Label: "Code warnings", Content: warnings()},
		settingsPart("security", v)))
})

// severities are the severities of the service, the worst first. The service takes the first four as the lowest one that fails a check.
var severities = []string{"critical", "high", "medium", "low", "unknown"}

func severityState(severity string) ui.State {
	switch severity {
	case "critical", "high":
		return ui.Failed
	case "low":
		return ui.Plain
	}
	return ui.Attention
}

// auditing says which checks run.
type auditing struct {
	offline bool
	least   string // The lowest severity that fails the check.
}

// mending names the findings to repair by their IDs, one per line.
type mending struct{ ids, least string }

// outcast is a finding to dismiss or to count again.
type outcast struct {
	id, title string
	global    bool
	restore   bool
}

// item is a line of the list: a finding, or a check.
type item struct {
	finding *securityv1.Finding
	check   *securityv1.Check
}

func (i item) key() string {
	if i.finding != nil {
		return "finding " + i.finding.GetId()
	}
	return "check " + i.check.GetName()
}

// findings lists what the last check found, the worst first, and the checks that did not run.
var findings = component.View(func(c *state.Ctx) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	last, keep := state.UseState(c, auditing{least: severities[0]})
	starting, start := state.UseState(c, false)
	every, showEvery := state.UseState(c, false)
	saved := link.Load(c, func(ctx context.Context, conn link.Conn) (*securityv1.Report, error) {
		got, err := securityv1connect.NewSecurityServiceClient(conn).Report(ctx, &securityv1.ReportRequest{})
		return got.GetReport(), err
	})
	reread := func() { saved.Reload() }
	audit := link.Do(c, link.Act[auditing]{Name: "Run the security check", Inline: true, Done: func(auditing, link.Outcome) { reread() },
		Call: func(ctx context.Context, conn link.Conn, a auditing) (link.Outcome, error) {
			done, err := securityv1connect.NewSecurityServiceClient(conn).Audit(ctx, &securityv1.AuditRequest{Offline: a.offline, FailOn: a.least})
			return audited(done.GetReport(), a.least), err
		}})
	repair := link.Do(c, link.Act[mending]{Name: "Fix it", Inline: true, Done: func(mending, link.Outcome) { reread() },
		Ask: func(m mending) *link.Question {
			report, _ := saved.Value()
			return repairQuestion(report, strings.Split(m.ids, "\n"))
		},
		Call: func(ctx context.Context, conn link.Conn, m mending) (link.Outcome, error) {
			done, err := securityv1connect.NewSecurityServiceClient(conn).Repair(ctx, &securityv1.RepairRequest{Ids: strings.Split(m.ids, "\n"), FailOn: m.least, RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			reread() // Part of it can be fixed although the rest failed.
			return repaired(done.GetRepaired()), nil
		}})
	dismiss := link.Do(c, link.Act[outcast]{Name: "Change what counts", Done: func(outcast, link.Outcome) { reread() },
		Ask: func(o outcast) *link.Question {
			whom := ""
			if o.global {
				whom = "It is about the server's computer, so this counts for every profile."
			}
			if o.restore {
				return &link.Question{Title: "Count this finding again?", Text: lined(o.title, whom), Yes: "Count it again"}
			}
			return &link.Question{Title: "Dismiss this finding?", Text: lined(o.title, "It no longer counts, and no alert tells you about it. The risk stays as it is.", whom), Yes: "Dismiss it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, o outcast) (link.Outcome, error) {
			_, err := securityv1connect.NewSecurityServiceClient(conn).Dismiss(ctx, &securityv1.DismissRequest{Ids: []string{o.id}, Restore: o.restore})
			return link.Outcome{}, err
		}})
	run := link.Do(c, link.Act[string]{Name: "Run a command", Inline: true,
		Ask: func(line string) *link.Question {
			return &link.Question{Title: "Run this command?", Text: line, Yes: "Run it", Danger: true}
		},
		Call: func(_ context.Context, _ link.Conn, line string) (link.Outcome, error) {
			nav.Say(line)
			return link.Outcome{}, nil
		}})

	check := ui.Can("Run the check", "r", func() { start(true) })
	check.Busy = audit.Pending()
	var dialog element.Node
	if starting {
		dialog = startAudit(startProps{start: last, close: func() { start(false) }, run: func(a auditing) { keep(a); audit.Run(a) }})
	}
	return element.Fragment(ui.Show(saved, func(report *securityv1.Report) element.Node {
		var fixable []string
		for _, f := range report.GetFindings() {
			if !f.GetDismissed() && f.GetRepairs() != "" {
				fixable = append(fixable, f.GetId())
			}
		}
		page := []ui.Command{check}
		if audit.Pending() {
			page = append(page, ui.Can("Stop", "x", audit.Cancel))
		}
		if len(fixable) > 1 {
			page = append(page, ui.Do("Fix all that can be fixed", "shift+f", repair, mending{strings.Join(fixable, "\n"), last.least}))
		}
		look := ui.Can("Show every check", "g", func() { showEvery(!every) })
		if every {
			look.Label = "Leave out the checks that ran"
		}
		if report != nil {
			page = append(page, look)
		}
		var going element.Node
		if audit.Pending() {
			going = running(runningProps{audit.Began(), len(report.GetChecks())})
		}
		if report == nil {
			if audit.Pending() {
				return ui.Page([]element.Node{ui.Buttons(false, page...)}, going)
			}
			return ui.Page(nil, told(ui.Outcome(audit)), vacant("This profile was never checked", "The check looks at its settings, at the server's computer and at the programs icebath runs. It changes none of them.", check))
		}
		return ui.Page([]element.Node{summary(fails(report, last.least), words.Ago(time.Since(report.GetAt().AsTime()))), ui.Buttons(false, page...)}, told(going, ui.Outcome(audit), ui.Outcome(repair)),
			ui.Browse(ui.Browser[item]{
				Label: "Findings", Items: itemsOf(report, every), Page: page, Key: item.key, Group: item.group, Row: item.row, Detail: item.detail,
				Text: func(i item) string {
					return i.finding.GetAbout() + " " + i.finding.GetCheckTitle() + " " + i.finding.GetSeverity()
				},
				Commands: func(i item) []ui.Command {
					f := i.finding
					if f == nil {
						return nil
					}
					var all []ui.Command
					if f.GetRepairs() != "" && !f.GetDismissed() {
						all = append(all, ui.Do("Fix it", "f", repair, mending{f.GetId(), last.least}))
					}
					if _, has := nav.Registry().Area(f.GetSetting()); has && f.GetSetting() != "" {
						all = append(all, ui.Can("Open the setting", "i", func() { nav.Setting(f.GetSetting()) }))
					}
					if f.GetSlash() != "" {
						line := "/" + strings.TrimPrefix(f.GetSlash(), "/")
						all = append(all, ui.Do("Run "+line, "c", run, line))
					}
					label := "Dismiss it"
					if f.GetDismissed() {
						label = "Count it again"
					}
					return append(all, ui.Do(label, "d", dismiss, outcast{f.GetId(), f.GetTitle(), f.GetGlobal(), f.GetDismissed()}))
				},
				Empty: ui.Empty("The check found nothing", audited(report, last.least).Text(), look),
			}))
	}), dialog)
})

// audited is how a check went. Checks that could not run are part of the answer, so "nothing found" never hides them.
func audited(report *securityv1.Report, least string) link.Outcome {
	open, ran := 0, 0
	var broken []string
	for _, f := range report.GetFindings() {
		if !f.GetDismissed() {
			open++
		}
	}
	for _, check := range report.GetChecks() {
		switch {
		case check.GetFailure() != "":
			broken = append(broken, check.GetTitle()+" could not run: "+check.GetFailure())
		case check.GetSkipped() == "":
			ran++
		}
	}
	out := link.Outcome{Said: fmt.Sprintf("%d checks ran. Findings that count: %d.", ran, open), Detail: strings.Join(broken, "\n")}
	if report.GetFailed() {
		out.Tone, out.Said = link.Warned, out.Said+" At least one is "+least+" or worse."
	}
	if len(broken) > 0 {
		out.Tone = link.Warned
	}
	return out
}

// repairQuestion says what each repair does, in the server's words.
func repairQuestion(report *securityv1.Report, ids []string) *link.Question {
	q := &link.Question{Title: "Fix this?", Yes: "Fix it", Danger: true}
	if len(ids) > 1 {
		q.Title = fmt.Sprintf("Fix these %d findings?", len(ids))
	}
	var lines []string
	for _, f := range report.GetFindings() {
		if slices.Contains(ids, f.GetId()) {
			lines = append(lines, f.GetTitle()+": "+f.GetRepairs())
		}
	}
	q.Text = strings.Join(lines, "\n")
	return q
}

// repaired is how the repairs went, one line for each.
func repaired(all []*securityv1.Repaired) link.Outcome {
	var said, failed []string
	for _, r := range all {
		if r.GetFailure() != "" {
			failed = append(failed, r.GetTitle()+": "+r.GetFailure())
		} else {
			said = append(said, r.GetTitle()+": "+r.GetSaid())
		}
	}
	switch {
	case len(all) == 0:
		return link.Outcome{Tone: link.Broke, Said: "The server repaired nothing and did not say why."}
	case len(failed) == 0:
		return link.Did(strings.Join(said, "\n"))
	case len(said) == 0:
		return link.Outcome{Tone: link.Broke, Said: strings.Join(failed, "\n")}
	}
	return link.Outcome{Tone: link.Warned, Said: strings.Join(failed, "\n"), Detail: strings.Join(said, "\n")}
}

// fails reports whether a finding that counts is as severe as least, or worse. The saved report says it for the severity the service takes by
// itself alone.
func fails(report *securityv1.Report, least string) bool {
	return slices.ContainsFunc(report.GetFindings(), func(f *securityv1.Finding) bool {
		at := slices.Index(severities, f.GetSeverity())
		return !f.GetDismissed() && at >= 0 && at <= slices.Index(severities, least)
	})
}

func summary(failed bool, ago string) element.Node {
	if failed {
		return ui.Status(ui.Failed, "Failed, checked "+ago)
	}
	return ui.Status(ui.Good, "Passed, checked "+ago)
}

type runningProps struct {
	began time.Time
	last  int // How many checks the last report has.
}

// running shows that the check runs. The server answers once all of it is done and tells nothing before.
var running = component.New(func(c *state.Ctx, p runningProps) element.Node {
	now, tick := state.UseState(c, time.Now())
	state.UseInterval(c, time.Second, func() { tick(time.Now()) })
	words := "The checks run"
	if p.last > 0 {
		words = fmt.Sprintf("%d checks run", p.last)
	}
	return component.Spinner(component.SpinnerProps{Label: words + ", " + link.Words(c).Span(max(now.Sub(p.began), 0).Round(time.Second)) + " so far"})
})

// itemsOf lists the findings by severity, then the dismissed ones and the checks.
func itemsOf(report *securityv1.Report, every bool) []item {
	var all, dismissed []item
	for _, f := range report.GetFindings() {
		if f.GetDismissed() {
			dismissed = append(dismissed, item{finding: f})
		} else {
			all = append(all, item{finding: f})
		}
	}
	rank := func(i item) int {
		at := slices.Index(severities, i.finding.GetSeverity())
		if at < 0 {
			return len(severities)
		}
		return at
	}
	slices.SortStableFunc(all, func(a, b item) int { return cmp.Compare(rank(a), rank(b)) })
	all = append(all, dismissed...)
	for _, group := range []string{broke, left, ran} {
		for _, check := range report.GetChecks() {
			i := item{check: check}
			if i.group() == group && (every || group == broke) {
				all = append(all, i)
			}
		}
	}
	return all
}

// The groups of the checks.
const (
	broke = "Checks that could not run"
	left  = "Checks that were left out"
	ran   = "Checks that ran"
)

func (i item) group() string {
	switch {
	case i.finding.GetDismissed():
		return "Dismissed"
	case i.finding != nil:
		word := i.finding.GetSeverity()
		return strings.ToUpper(word[:min(1, len(word))]) + word[min(1, len(word)):]
	case i.check.GetFailure() != "":
		return broke
	case i.check.GetSkipped() != "":
		return left
	}
	return ran
}

func (i item) row() ui.Row {
	if f := i.finding; f != nil {
		row := ui.Row{State: severityState(f.GetSeverity()), Name: f.GetTitle(), Status: f.GetSeverity()}
		switch {
		case f.GetDismissed():
			row.State, row.Status = ui.Off, "dismissed"
		case f.GetRepairs() != "":
			row.Status += ", can be fixed"
		}
		return row
	}
	switch i.group() {
	case broke:
		return ui.Row{State: ui.Failed, Name: i.check.GetTitle(), Status: "could not run"}
	case left:
		return ui.Row{State: ui.Off, Name: i.check.GetTitle(), Status: "left out"}
	}
	if n := i.check.GetFindings(); n > 0 {
		return ui.Row{State: ui.Attention, Name: i.check.GetTitle(), Status: fmt.Sprintf("%d found", n)}
	}
	return ui.Row{State: ui.Good, Name: i.check.GetTitle(), Status: "nothing found"}
}

func (i item) detail() element.Node {
	about := func(global bool) ui.Fact {
		if global {
			return ui.Fact{Label: "About", Value: "The server's computer, for every profile"}
		}
		return ui.Fact{Label: "About", Value: "This profile"}
	}
	if f := i.finding; f != nil {
		can := ui.Quiet("icebath cannot fix this by itself.", ui.Prose)
		if f.GetRepairs() != "" {
			can = part("What the fix does", component.Text(f.GetRepairs(), ui.Prose))
		}
		var fix element.Node
		if f.GetFix() != "" {
			fix = part("What to do", component.Text(f.GetFix(), ui.Prose))
		}
		return detail(part("What it means", component.Text(f.GetAbout(), ui.Prose)), fix, can, ui.Sheet(ui.Fact{Label: "Found by", Value: f.GetCheckTitle()}, about(f.GetGlobal())))
	}
	parts := []element.Node{}
	for _, why := range []string{i.check.GetFailure(), i.check.GetSkipped(), i.check.GetLooked()} {
		if why != "" {
			parts = append(parts, component.Text(why, ui.Prose))
		}
	}
	facts := []ui.Fact{about(i.check.GetGlobal())}
	if i.check.GetOnline() {
		facts = append(facts, ui.Fact{Label: "Network", Value: "It asks services on the internet"})
	}
	return detail(append(parts, ui.Sheet(facts...))...)
}

type startProps struct {
	start auditing
	close func()
	run   func(auditing)
}

// startAudit asks how to check. The check runs on the page, so the dialog makes way for it.
var startAudit = component.New(func(c *state.Ctx, p startProps) element.Node {
	return sheet("Run the security check", "Run it", false, p.start, func(_ context.Context, a auditing) error {
		p.close()
		p.run(a)
		return nil
	}, p.close, func(a state.Binding[auditing]) []element.Node {
		var least []component.Choice[string]
		for _, severity := range severities[:4] {
			least = append(least, option(severity, severity, "", severity))
		}
		return []element.Node{
			component.Text("It looks at the settings of the profile, at the server's computer and at the programs icebath runs, and saves its report. It changes none of them.", ui.Prose),
			component.Checkbox(component.ToggleProps{Label: "Leave out the checks that ask the network", Value: a.Field(func(a *auditing) *bool { return &a.offline })}),
			ui.Select(component.SelectProps[string]{Field: component.Field[string]{Label: "It fails from this severity on", Value: a.Field(func(a *auditing) *string { return &a.least })}, Choices: component.Choices[string]{Options: least}}),
		}
	})
})
