package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	securityv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/security/v1/securityv1connect"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// securitySection is the settings section of the security audit.
const securitySection = "security"

// The security view's tabs.
const (
	securityTabFindings = "findings"
	securityTabChecks   = "checks"
)

// securityView is the security audit view: what the audit found, how each finding is fixed, and what every check looked at.
func securityView() View {
	return View{
		Target: "security", Title: "Security audit",
		About: "Find weak spots in the settings, the server's computer and the programs icebath runs, and fix them",
		Group: GroupSafety, Words: "audit vulnerabilities findings repair harden fix checks",
		Render: func(open Open) m.Node { return securityPage(open) },
	}
}

// securityOpening is what the security view opens on.
type securityOpening struct {
	// tab is the tab that shows first
	tab string
	// choose is the finding to choose, by its identifier or its number among the open findings
	choose string
	// audit runs an audit as the view opens
	audit bool
}

// securityOpen reads what the security view is opened with: run, checks, or show, fix, dismiss or restore with a finding.
func securityOpen(argument string) securityOpening {
	word, rest, _ := strings.Cut(strings.TrimSpace(argument), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(word) {
	case "", "list", "ls":
		return securityOpening{tab: securityTabFindings}
	case "run", "audit":
		return securityOpening{tab: securityTabFindings, audit: true}
	case "checks":
		return securityOpening{tab: securityTabChecks}
	case "show", "fix", "dismiss", "restore":
		first, _, _ := strings.Cut(rest, " ")
		return securityOpening{tab: securityTabFindings, choose: first}
	}
	return securityOpening{tab: securityTabFindings, choose: word}
}

// securityPage draws the last audit of the profile, running one when the profile was never audited, and fixes, dismisses and
// restores its findings.
var securityPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	opening := securityOpen(open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	chosen, setChosen := m.UseState(c, opening.choose)
	failOn, setFailOn := m.UseState(c, "")
	report := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*securityv1.Report, error) {
		service := securityv1connect.NewSecurityServiceClient(conn)
		last, err := service.Report(ctx, &securityv1.ReportRequest{FailOn: failOn})
		if err != nil {
			return nil, err
		}
		if last.GetReport().GetAt() != nil {
			return last.GetReport(), nil
		}
		ran, err := service.Audit(ctx, &securityv1.AuditRequest{FailOn: failOn})
		return ran.GetReport(), err
	}, nil, failOn)

	audit := func(request *securityv1.AuditRequest) {
		run.Do(w.T("Security audit"), func(ctx context.Context, conn core.Conn) error {
			_, err := securityv1connect.NewSecurityServiceClient(conn).Audit(ctx, request)
			return err
		}, report.Reload)
	}
	m.UseEffect(c, func() m.Cleanup {
		if opening.audit {
			audit(&securityv1.AuditRequest{FailOn: failOn})
		}
		return nil
	}, m.OnMount)

	repair := func(ids []string, title, about string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: w.As("verb", "Fix"), Close: close,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*securityv1.RepairResponse, error) {
						return securityv1connect.NewSecurityServiceClient(conn).Repair(ctx, &securityv1.RepairRequest{Ids: ids, FailOn: failOn,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					report.Reload()
					securityRepaired(app, w, nav, answer)
					return nil
				}})
		})
	}
	dismiss := func(finding *securityv1.Finding, restore bool) {
		id := finding.GetId()
		run.Do(w.T("Security audit"), func(ctx context.Context, conn core.Conn) error {
			_, err := securityv1connect.NewSecurityServiceClient(conn).Dismiss(ctx, &securityv1.DismissRequest{Ids: []string{id},
				Restore: restore, FailOn: failOn})
			if err != nil {
				return err
			}
			said := w.T("Dismissed %s. It no longer counts.", finding.GetTitle())
			switch {
			case restore:
				said = w.T("%s counts again.", finding.GetTitle())
			case finding.GetGlobal():
				said = w.T("Dismissed %s for every profile, since its check looks at the server's computer.", finding.GetTitle())
			}
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Security audit"), Text: said, Key: "security-dismiss"})
			return nil
		}, report.Reload)
	}
	command := func(line, fix string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Run %s?", line), Action: w.As("verb", "Run"), Close: close, Detail: kit.OneLine(fix),
				About: w.T("icebath runs the command for you and shows what it answers."),
				Run: func(ctx context.Context) error {
					answer, err := app.Run(ctx, line)
					if err != nil {
						return err
					}
					report.Reload()
					app.Act(answer.GetUiAction())
					if output := strings.TrimSpace(answer.GetOutput()); output != "" &&
						answer.GetUiAction().GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_UNSPECIFIED {
						nav.Ask(func(close func()) m.Node {
							return kit.Show(kit.ShowProps{Title: line, Prose: output, Failed: answer.GetOutcome() != "ran", Close: close})
						})
					}
					return nil
				}})
		})
	}
	options := func() {
		levels := make([]kit.Option, 0, 5)
		for _, level := range []string{"", "critical", "high", "medium", "low"} {
			title, _ := securitySeverity(w, cmp.Or(level, "critical"))
			if level == "" {
				title = w.T("Critical, the default")
			}
			levels = append(levels, kit.Option{Value: level, Title: title})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Audit with options"), Action: w.T("Audit"), Close: close,
				About: w.T("The audit runs every check the profile does not skip, saves the report and shows it here."),
				Fields: []kit.Field{
					{Key: "offline", Label: w.T("Skip online checks"), Kind: kit.FieldToggle, Value: "false"},
					{Key: "skip", Label: w.T("Checks to skip"), Hint: "packages.",
						Help: w.T("Check names, or the start of names followed by a dot, separated by spaces. The Checks tab lists them.")},
					{Key: "fail", Label: w.T("Severity that fails the audit"), Kind: kit.FieldChoice, Value: failOn, Options: levels,
						Help: w.T("The lowest severity at which an open finding fails the audit.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					setFailOn(values["fail"])
					audit(&securityv1.AuditRequest{Offline: values["offline"] == "true", Skip: strings.Fields(values["skip"]),
						FailOn: values["fail"]})
					return nil
				},
			})
		})
	}

	findings := report.Value.GetFindings()
	pending := 0
	fixable := 0
	for _, finding := range findings {
		if !finding.GetDismissed() {
			pending++
			if finding.GetRepairs() != "" {
				fixable++
			}
		}
	}
	// The findings tab counts the open findings, so the note says how many of them are at the severity that fails the audit, and when
	// it ran.
	var notes []string
	if report.Value.GetFailed() {
		notes = append(notes, securityFailing(w, findings, failOn))
	}
	if since := securitySince(w, report.Value.GetAt()); since != "" {
		notes = append(notes, w.T("audited %s", since))
	}
	actions := []kit.Action{
		{Key: "t", Title: w.T("audit"), Run: func() { audit(&securityv1.AuditRequest{FailOn: failOn}) }},
		{Key: "T", Title: w.T("audit with options"), Run: options},
		{Key: "f", Title: w.T("fix all"), Off: off(fixable == 0, w.T("No open finding has an automatic fix.")), Run: func() {
			repair(nil, w.N(fixable, "Fix the finding that has an automatic fix?", "Fix the %d findings that have an automatic fix?", fixable),
				w.T("icebath runs each automatic repair, which changes settings or files on the server's computer, then audits again."))
		}},
		{Key: "R", Title: w.T("refresh"), Run: report.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(securitySection) }},
	}
	page := kit.PageProps{
		Title: w.T("Security audit"), Note: w.Capital(strings.Join(notes, ", ")), Actions: actions, Close: open.Close,
		Busy: run.Busy || (report.Loading && report.Ready), Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{
			{ID: securityTabFindings, Title: w.T("Findings"), Count: pending},
			{ID: securityTabChecks, Title: w.T("Checks"), Count: len(report.Value.GetChecks())},
		},
	}
	if !report.Ready {
		page.Note = ""
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: report.Problem == "", Problem: report.Problem}))
	}

	if tab == securityTabChecks {
		return m.Fragment(kit.Browse(kit.BrowseProps[*securityv1.Check]{
			Page: page, ID: "security-checks", Items: securityChecks(report.Value.GetChecks()),
			Empty: kit.EmptyProps{Title: w.T("No checks"), About: w.T("There are no security checks for this profile.")},
			Row: func(check *securityv1.Check) kit.Row {
				row := kit.Row{Key: check.GetName(), Title: kit.OneLine(cmp.Or(check.GetTitle(), check.GetName())), Find: check.GetName(),
					Tone: core.ToneGood, Group: w.T("This profile")}
				if check.GetGlobal() {
					row.Group = w.T("The server's computer")
				}
				switch {
				case check.GetFailure() != "":
					row.Tone, row.Badge = core.ToneError, w.T("could not run")
				case check.GetSkipped() != "":
					row.Plain, row.Dim, row.Badge = true, true, w.T("skipped")
				case check.GetFindings() > 0:
					row.Tone, row.Badge = core.ToneWarn, w.N(check.GetFindings(), "%d finding", "%d findings", check.GetFindings())
				}
				return row
			},
			Detail: func(check *securityv1.Check) m.Node {
				looks := w.T("This profile")
				if check.GetGlobal() {
					looks = w.T("The server's computer, the same for every profile")
				}
				online := ""
				if check.GetOnline() {
					online = w.T("It goes online, so an audit without network skips it")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(check.GetTitle(), check.GetName())), check.GetLooked()),
					kit.Facts([]kit.Fact{
						{Name: w.As("noun", "Check"), Value: check.GetName(), Code: true},
						{Name: w.T("Findings"), Value: cmp.Or(settingsCount(w.Number, check.GetFindings()), w.T("None"))},
						{Name: w.T("Looks at"), Value: looks},
						{Name: w.T("Network"), Value: online},
						{Name: w.T("Could not run"), Value: check.GetFailure(), Tone: core.ToneError},
						{Name: w.T("Skipped"), Value: check.GetSkipped()},
					}),
				)
			},
			Actions: func(check *securityv1.Check) []kit.Action {
				name := check.GetName()
				first := ""
				for _, finding := range findings {
					if finding.GetCheck() == name && first == "" {
						first = finding.GetId()
					}
				}
				return []kit.Action{
					{Key: "enter", Title: w.T("show findings"), Main: true, Off: off(first == "", w.T("This check found nothing.")), Run: func() {
						setChosen(first)
						setTab(securityTabFindings)
					}},
					{Key: "c", Title: w.T("copy name"), Run: func() { clip.Copy(name) }},
				}
			},
		})).Key(securityTabChecks)
	}

	// Every finding that one check reports has the same check title, so the rows show the check only when several checks reported.
	several := false
	for _, finding := range findings {
		several = several || finding.GetCheck() != findings[0].GetCheck()
	}
	return m.Fragment(kit.Browse(kit.BrowseProps[*securityv1.Finding]{
		Page: page, ID: "security-findings", Items: findings, Choose: securityChosen(findings, chosen),
		Chosen: func(finding *securityv1.Finding) { setChosen(finding.GetId()) },
		Empty: kit.EmptyProps{Title: w.T("Nothing to fix"),
			About:  w.T("The last audit found nothing to fix. Audit again after you change settings or install programs."),
			Action: &kit.Action{Title: w.T("Audit again"), Run: func() { audit(&securityv1.AuditRequest{FailOn: failOn}) }}},
		Row: func(finding *securityv1.Finding) kit.Row {
			title, tone := securitySeverity(w, finding.GetSeverity())
			row := kit.Row{Key: finding.GetId(), Title: kit.OneLine(finding.GetTitle()), Tone: tone,
				Group: title, Find: finding.GetId() + " " + finding.GetCheck() + " " + finding.GetCheckTitle() + " " + title}
			if several {
				row.Note = kit.OneLine(finding.GetCheckTitle())
			}
			if finding.GetDismissed() {
				row.Group, row.Badge, row.Dim, row.Plain = w.T("Dismissed"), title, true, true
			}
			return row
		},
		Detail: func(finding *securityv1.Finding) m.Node {
			severity, tone := securitySeverity(w, finding.GetSeverity())
			scope := w.T("This profile")
			if finding.GetGlobal() {
				scope = w.T("Every profile, since its check looks at the server's computer")
			}
			state := ""
			if finding.GetDismissed() {
				state = w.T("Dismissed, so it no longer counts")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(finding.GetTitle()), finding.GetCheckTitle()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Severity"), Value: severity, Tone: tone},
					{Name: w.T("Applies to"), Value: scope},
					{Name: w.T("State"), Value: state},
					{Name: w.T("Automatic fix"), Value: finding.GetRepairs()},
					{Name: w.T("Fixed by"), Value: finding.GetSlash(), Code: true},
					{Name: w.T("Setting"), Value: finding.GetSetting(), Code: true},
					{Name: w.T("Finding"), Value: finding.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Risk"), kit.Prose(finding.GetAbout())),
				kit.Part(th, w.T("How to fix it"), kit.Prose(finding.GetFix())),
			)
		},
		Actions: func(finding *securityv1.Finding) []kit.Action {
			title := kit.OneLine(finding.GetTitle())
			fix := kit.Action{Key: "enter", Title: w.T("fix"), Main: true,
				Off: w.T("This finding has no automatic fix. Its fix says what to do.")}
			switch {
			case finding.GetRepairs() != "":
				fix.Off = ""
				fix.Run = func() { repair([]string{finding.GetId()}, w.T("Fix %s?", title), finding.GetRepairs()) }
			case finding.GetSlash() != "":
				slash := finding.GetSlash()
				fix.Off = ""
				fix.Run = func() { command(slash, finding.GetFix()) }
				// A command the client has a view for opens that view, where the user sees what the fix does before it runs.
				name, rest, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(slash), "/"), " ")
				if nav.Has(name) {
					fix.Title = w.T("open %s", "/"+name)
					fix.Run = func() { nav.Open(name, strings.TrimSpace(rest)) }
				}
			case finding.GetSetting() != "":
				fix.Off = ""
				fix.Title = w.T("open setting")
				fix.Run = func() { nav.Setting(finding.GetSetting()) }
			}
			acts := []kit.Action{fix}
			if finding.GetSetting() != "" && (finding.GetRepairs() != "" || finding.GetSlash() != "") {
				acts = append(acts, kit.Action{Key: "e", Title: w.T("open setting"), Run: func() { nav.Setting(finding.GetSetting()) }})
			}
			if finding.GetDismissed() {
				acts = append(acts, kit.Action{Key: "x", Title: w.T("restore"), Run: func() { dismiss(finding, true) }})
			} else {
				acts = append(acts, kit.Action{Key: "x", Title: w.T("dismiss"), Run: func() { dismiss(finding, false) }})
			}
			copied := w.T("copy ID")
			if finding.GetSlash() != "" {
				copied = w.T("copy command")
			}
			return append(acts, kit.Action{Key: "c", Title: copied, Run: func() { clip.Copy(cmp.Or(finding.GetSlash(), finding.GetId())) }})
		},
	})).Key(securityTabFindings)
})

// securityChosen returns the chosen finding's identifier, which the user gives by identifier or by its number among the open
// findings.
func securityChosen(findings []*securityv1.Finding, chosen string) string {
	n, err := strconv.Atoi(chosen)
	if err != nil || n < 1 {
		return chosen
	}
	for _, finding := range findings {
		if finding.GetDismissed() {
			continue
		}
		if n--; n == 0 {
			return finding.GetId()
		}
	}
	return chosen
}

// securitySeverity returns a severity's name in the window's language, and its tone.
func securitySeverity(w *lang.Language, severity string) (string, core.Tone) {
	switch severity {
	case "critical":
		return w.T("Critical"), core.ToneError
	case "high":
		return w.T("High"), core.ToneError
	case "medium":
		return w.T("Medium"), core.ToneWarn
	case "low":
		return w.T("Low"), core.ToneInfo
	}
	return w.T("Severity not known"), core.ToneInfo
}

// securityFailing says how many open findings are at or above the severity that fails the audit, with failOn that severity and
// critical when it is empty.
func securityFailing(w *lang.Language, findings []*securityv1.Finding, failOn string) string {
	// The severities go from highest to lowest, so a severity fails the audit together with the ones before it.
	severities := []string{"critical", "high", "medium", "low"}
	level := slices.Index(severities, cmp.Or(failOn, "critical"))
	if level < 0 {
		level = 0
	}
	count := 0
	for _, finding := range findings {
		if at := slices.Index(severities, finding.GetSeverity()); !finding.GetDismissed() && at >= 0 && at <= level {
			count++
		}
	}
	if level == 0 {
		return w.N(count, "%d critical finding", "%d critical findings", count)
	}
	title, _ := securitySeverity(w, severities[level])
	return w.N(count, "%d finding at %s or higher", "%d findings at %s or higher", count, strings.ToLower(title))
}

// securitySince says how long ago at was, and nothing when at is not set.
func securitySince(w *lang.Language, at *timestamppb.Timestamp) string {
	return kit.Since(w, kit.At(at))
}

// securityRepaired tells the user what the repairs did: each failure in a dialog, and a notice when every repair worked.
func securityRepaired(app *core.App, w *lang.Language, nav kit.Nav, answer *securityv1.RepairResponse) {
	var parts, said []string
	failed := false
	for _, repaired := range answer.GetRepaired() {
		text := repaired.GetSaid()
		if repaired.GetFailure() != "" {
			failed = true
			text = repaired.GetFailure()
		}
		parts = append(parts, "**"+kit.OneLine(cmp.Or(repaired.GetTitle(), repaired.GetId()))+"**\n\n"+text)
		said = append(said, text)
	}
	switch {
	case len(parts) == 0:
		app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Security audit"), Text: w.T("No finding needed a repair."), Key: "security-repair"})
	case failed:
		nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Repairs"), Prose: strings.Join(parts, "\n\n"), Failed: true, Close: close})
		})
	default:
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Security audit"), Text: strings.Join(said, " "), Key: "security-repair"})
	}
}

// securityChecks returns the checks with those about the profile first and those about the server's computer after them, each part in
// the order the server registered them.
func securityChecks(checks []*securityv1.Check) []*securityv1.Check {
	sorted := slices.Clone(checks)
	slices.SortStableFunc(sorted, func(a, b *securityv1.Check) int {
		switch {
		case a.GetGlobal() == b.GetGlobal():
			return 0
		case a.GetGlobal():
			return 1
		}
		return -1
	})
	return sorted
}
