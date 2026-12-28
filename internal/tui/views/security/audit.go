package security

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// severity returns the display name and tone for one of the server's severities.
func severity(name string) (string, style.Tone) {
	switch name {
	case "critical":
		return kit.T("Critical"), style.Danger
	case "high":
		return kit.T("High"), style.Danger
	case "medium":
		return kit.T("Medium"), style.Warning
	case "low":
		return kit.T("Low"), style.Primary
	}
	return kit.T("Unknown"), style.Neutral
}

// severities returns the choices for the lowest severity that fails an audit.
func severities() []kit.Choice {
	return []kit.Choice{
		{Value: "critical", Label: kit.T("Critical"), About: kit.T("Only critical findings fail the audit")},
		{Value: "high", Label: kit.T("High"), About: kit.T("High and critical findings fail the audit")},
		{Value: "medium", Label: kit.T("Medium"), About: kit.T("Medium, high and critical findings fail the audit")},
		{Value: "low", Label: kit.T("Low"), About: kit.T("Every rated finding fails the audit")},
	}
}

// audit makes the server calls for the security audit view.
type audit struct {
	env     *kit.Env
	profile string
	failOn  *state.Store[string] // Lowest severity that fails the audit. Empty means critical.
	pulse   *state.Store[int]    // Incremented after every change to the saved report
	busy    *state.Store[string] // Description of the work in progress on the server. Empty when it is idle.
}

func (a *audit) client() securityv1connect.SecurityServiceClient {
	return securityv1connect.NewSecurityServiceClient(a.env.Conn())
}

// useReport fetches the saved report, and fetches it again after every change.
func (a *audit) useReport(c *state.Ctx) kit.Query[*securityv1.ReportResponse] {
	failOn, beats := state.Use(c, a.failOn), state.Use(c, a.pulse)
	saved := kit.UseQuery(c, func(ctx context.Context) (*securityv1.ReportResponse, error) {
		return a.client().Report(ctx, &securityv1.ReportRequest{Profile: a.profile, FailOn: a.failOn.Get()})
	})
	useAgain(c, saved.Reload, failOn, beats)
	return saved
}

// working shows said as the work in progress while run is running.
func (a *audit) working(said string, run func() error) error {
	a.busy.Set(said)
	defer a.busy.Set("")
	err := run()
	beat(a.pulse)
	return err
}

// run audits the profile.
func (a *audit) run(ctx context.Context, request *securityv1.AuditRequest) error {
	return a.working(kit.T("Running the checks. This can take a minute."), func() error {
		answer, err := a.client().Audit(ctx, request)
		if err != nil {
			return err
		}
		said, tone := verdict(answer.GetReport())
		a.env.Notify(tone, kit.T("Security audit"), said)
		return nil
	})
}

// repair repairs the findings with the given IDs and shows the results. Without IDs, it repairs every finding that has a repair.
func (a *audit) repair(ctx context.Context, ids ...string) error {
	return a.working(kit.T("Running the repairs, then checking again."), func() error {
		answer, err := a.client().Repair(ctx, &securityv1.RepairRequest{
			Profile: a.profile, Ids: ids, FailOn: a.failOn.Get(), RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		a.env.Show(kit.T("Repair results"), repairedList(answer))
		return nil
	})
}

// dismiss stops counting findings, or counts them again if restore is set.
func (a *audit) dismiss(ctx context.Context, restore bool, ids ...string) error {
	_, err := a.client().Dismiss(ctx, &securityv1.DismissRequest{Profile: a.profile, Ids: ids, Restore: restore, FailOn: a.failOn.Get()})
	if err != nil {
		return err
	}
	beat(a.pulse)
	if restore {
		a.env.Done(kit.T("The finding counts again"))
	} else {
		a.env.Done(kit.T("The finding no longer counts"))
	}
	return nil
}

// actions returns the actions for a finding.
func (a *audit) actions(f *securityv1.Finding, busy bool) []kit.Action {
	where := kit.T("The finding stays in the list but no longer counts in this profile. You can count it again at any time.")
	if f.GetGlobal() {
		where = kit.T("The finding is about the server's computer, so it will no longer count in any profile. You can count it again at any time.")
	}
	return []kit.Action{
		{Label: kit.T("Repair"), Key: "f", Primary: true, Hidden: f.GetRepairs() == "" || f.GetDismissed(), Disabled: busy,
			Confirm: kit.T("%s Do this?", f.GetRepairs()),
			Run:     func(ctx context.Context) error { return a.repair(ctx, f.GetId()) }},
		{Label: kit.T("Open the setting"), Key: "s", Hidden: f.GetSetting() == "",
			Do: func() { a.env.Open(kit.SettingsView, f.GetSetting()) }},
		{Label: kit.T("Run %s", f.GetSlash()), Key: "c", Hidden: f.GetSlash() == "",
			Confirm: kit.T("Run the command %s to fix this?", f.GetSlash()),
			Do: func() {
				a.env.RunCommand(f.GetSlash())
			}},
		{Label: kit.T("Dismiss"), Key: "d", Tone: style.Warning, Hidden: f.GetDismissed(), Disabled: busy,
			Confirm: kit.T("Accept the risk of \"%s\"?", f.GetTitle()) + " " + where,
			Run:     func(ctx context.Context) error { return a.dismiss(ctx, false, f.GetId()) }},
		{Label: kit.T("Count it again"), Key: "d", Hidden: !f.GetDismissed(), Disabled: busy,
			Run: func(ctx context.Context) error { return a.dismiss(ctx, true, f.GetId()) }},
	}
}

// auditView shows the security audit. Its argument is [@profile] [list | run | show <finding> | checks | fix <finding> |
// dismiss <finding> | restore <finding>], where <finding> is a number in the report, an ID or the start of an ID.
var auditView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, rest := splitProfile(arg)
	verb, ref := splitVerb(rest)
	pulse := usePulse(c)
	a := state.UseMemo(c, func() *audit {
		return &audit{env: env, profile: profile, failOn: state.NewStore(""), pulse: pulse, busy: state.NewStore("")}
	}, state.OnMount)
	busy, failOn := state.Use(c, a.busy), state.Use(c, a.failOn)
	saved := a.useReport(c)
	report := saved.Value.GetReport()

	// If the argument asks to show a finding, open it once the report has loaded.
	shown := state.UseRef(c, false)
	asked := find(report, ref)
	state.UseEffect(c, func() state.Cleanup {
		if verb == "show" && asked != nil && !shown.Current {
			shown.Current = true
			env.Push(asked.GetTitle(), findingPage(findingProps{audit: a, id: asked.GetId()}))
		}
		return nil
	}, state.On(asked.GetId()))

	repairable := 0
	for _, f := range report.GetFindings() {
		if f.GetRepairs() != "" && !f.GetDismissed() {
			repairable++
		}
	}
	actions := []kit.Action{
		{Label: kit.T("Run the audit"), Key: "r", Primary: report == nil, Disabled: busy != "", Run: func(ctx context.Context) error {
			return a.run(ctx, &securityv1.AuditRequest{Profile: profile, FailOn: failOn})
		}},
		{Label: kit.T("Run with options"), Key: "o", Disabled: busy != "", Do: func() { a.askRun(report) }},
		{Label: kit.T("Repair everything"), Key: "a", Disabled: busy != "" || repairable == 0,
			Confirm: kit.N(repairable, "Repair %d finding automatically? This changes settings or files on the server's computer.",
				"Repair %d findings automatically? This changes settings or files on the server's computer.", repairable),
			Run: func(ctx context.Context) error { return a.repair(ctx) }},
		{Label: kit.T("Set failing severity"), Key: "l", Do: func() {
			env.Choose(kit.Choosing{Title: kit.T("Lowest severity that fails the audit"), Options: severities(),
				Pick: func(_ context.Context, value string) error {
					a.failOn.Set(value)
					return nil
				}})
		}},
	}
	var working element.Node
	if busy != "" {
		working = kit.Loading(busy)
	}
	start := "findings"
	if verb == "checks" {
		start = "checks"
	}
	return kit.Body(kit.BodyProps{
		About:   kit.T("The audit looks for security risks in the profile's settings, on the server's computer and in its programs."),
		Actions: actions,
	},
		aboutProfile(profile), working,
		kit.Load(saved, func(r *securityv1.ReportResponse) element.Node {
			report := r.GetReport()
			if report == nil {
				return kit.Empty(kit.T("This profile has not been audited yet. Choose \"Run the audit\" to check it, or \"Run with options\" to skip the checks that use the network."))
			}
			said, tone := verdict(report)
			return column(
				component.Col(component.Props{FlexShrink: style.Off},
					kit.Banner(tone, said),
					kit.Quiet(kit.T("Audited %s.", kit.Ago(report.GetAt().AsTime()))),
				),
				kit.Tabs(start,
					kit.Tab{ID: "findings", Label: kit.T("Findings"), Badge: count(len(open(report))),
						Content: findingsTab(findingsProps{audit: a, report: report, ref: ref, busy: busy != ""})},
					kit.Tab{ID: "checks", Label: kit.T("Checks"), Badge: count(len(report.GetChecks())), Content: checksTab(report)},
				),
			)
		}),
	)
})

// askRun asks which checks to skip and which severity fails the audit, then runs it.
func (a *audit) askRun(report *securityv1.Report) {
	var names []string
	for _, check := range report.GetChecks() {
		names = append(names, check.GetName())
	}
	hint := kit.T("Names of checks to skip, one per line. A name that ends in a dot skips every check that starts with it.")
	if len(names) > 0 {
		hint += " " + kit.T("The \"Checks\" tab lists the names.")
	}
	a.env.Ask(kit.T("Run the audit"), kit.FormProps{
		Message: &securityv1.AuditRequest{Profile: a.profile, FailOn: a.failOn.Get()}, Yes: kit.T("Run"),
		Labels: map[string]string{
			"skip": kit.T("Skip checks"), "offline": kit.T("Skip network checks"), "fail_on": kit.T("Lowest severity that fails"),
		},
		Hints:   map[string]string{"skip": hint},
		Choices: map[string][]kit.Choice{"fail_on": severities()},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*securityv1.AuditRequest)
			a.failOn.Set(request.GetFailOn())
			a.env.Go(kit.T("Run the audit"), func(ctx context.Context) error { return a.run(ctx, request) })
			return nil
		},
	})
}

// open returns the report's findings, except dismissed findings.
func open(report *securityv1.Report) []*securityv1.Finding {
	var all []*securityv1.Finding
	for _, f := range report.GetFindings() {
		if !f.GetDismissed() {
			all = append(all, f)
		}
	}
	return all
}

// find returns the finding for the first word of ref, which is a number in the report, an ID or the start of an ID. It returns nil when
// no finding matches, or when several IDs start with the word.
func find(report *securityv1.Report, ref string) *securityv1.Finding {
	word, _ := splitVerb(ref)
	if word == "" {
		return nil
	}
	all := report.GetFindings()
	if n, err := strconv.Atoi(word); err == nil {
		if n >= 1 && n <= len(all) {
			return all[n-1]
		}
		return nil
	}
	var found *securityv1.Finding
	for _, f := range all {
		id := strings.ToLower(f.GetId())
		if id == word {
			return f
		}
		if strings.HasPrefix(id, word) {
			if found != nil {
				return nil
			}
			found = f
		}
	}
	return found
}

// verdict summarizes how many findings count at each severity and whether the audit passes.
func verdict(report *securityv1.Report) (string, style.Tone) {
	tally := map[string]int{}
	for _, f := range open(report) {
		tally[f.GetSeverity()]++
	}
	var parts []string
	for _, name := range []string{"critical", "high", "medium", "low", "unknown"} {
		if n := tally[name]; n > 0 {
			word, _ := severity(name)
			parts = append(parts, kit.Number(n)+" "+strings.ToLower(word))
		}
	}
	switch {
	case len(parts) == 0:
		return kit.T("The audit passed with no open findings."), style.Success
	case report.GetFailed():
		return kit.T("The audit failed. Open findings: %s.", strings.Join(parts, ", ")), style.Danger
	}
	return kit.T("The audit passed. Open findings: %s.", strings.Join(parts, ", ")), style.Warning
}

// findingsProps are the props of findingsTab.
type findingsProps struct {
	audit  *audit
	report *securityv1.Report
	ref    string
	busy   bool
}

// findingsTab lists the findings, with the most severe first and dismissed findings last.
var findingsTab = component.New(func(c *state.Ctx, props findingsProps) element.Node {
	env := kit.Use(c)
	rows := props.report.GetFindings()
	number := map[string]string{}
	for i, f := range rows {
		number[f.GetId()] = strconv.Itoa(i + 1)
	}
	wanted := find(props.report, props.ref)
	return lead(kit.Table(kit.TableProps[*securityv1.Finding]{
		Label: kit.T("Findings"), Items: rows, Key: (*securityv1.Finding).GetId, Filter: len(rows) > 12, NoSort: true,
		Selected: startRow(rows, (*securityv1.Finding).GetId, wanted.GetId()),
		Empty:    kit.T("The audit did not find any problems. The \"Checks\" tab shows everything it checked."),
		Columns: []kit.Column[*securityv1.Finding]{
			{Title: "#", Width: 3, Align: style.End, Quiet: true, Text: func(f *securityv1.Finding) string { return number[f.GetId()] }},
			{Title: kit.T("Severity"), Width: 10,
				Text: func(f *securityv1.Finding) string {
					if f.GetDismissed() {
						return kit.T("Dismissed")
					}
					word, _ := severity(f.GetSeverity())
					return word
				},
				Tone: func(f *securityv1.Finding) style.Tone {
					if f.GetDismissed() {
						return style.Neutral
					}
					_, tone := severity(f.GetSeverity())
					return tone
				}},
			{Title: kit.T("Finding"), Width: style.Fr(3), Text: (*securityv1.Finding).GetTitle},
			{Title: kit.T("Check"), Width: style.Fr(1), Quiet: true, Text: (*securityv1.Finding).GetCheckTitle},
			{Title: kit.T("Repair"), Width: 10, Text: func(f *securityv1.Finding) string {
				if f.GetRepairs() != "" {
					return kit.T("Automatic")
				}
				return kit.T("Manual")
			}},
		},
		OnOpen: func(f *securityv1.Finding) {
			env.Push(f.GetTitle(), findingPage(findingProps{audit: props.audit, id: f.GetId()}))
		},
		Actions: func(f *securityv1.Finding) []kit.Action { return props.audit.actions(f, props.busy) },
	}))
})

// findingProps are the props of findingPage.
type findingProps struct {
	audit *audit
	id    string
}

// findingPage shows a finding's details: its explanation, how to fix it and its automatic repair.
var findingPage = component.New(func(c *state.Ctx, props findingProps) element.Node {
	busy := state.Use(c, props.audit.busy)
	saved := props.audit.useReport(c)
	return kit.Load(saved, func(r *securityv1.ReportResponse) element.Node {
		for _, f := range r.GetReport().GetFindings() {
			if f.GetId() == props.id {
				return findingBody(findingBodyProps{audit: props.audit, finding: f, busy: busy})
			}
		}
		return kit.Empty(kit.T("This finding is no longer in the latest audit."))
	})
})

type findingBodyProps struct {
	audit   *audit
	finding *securityv1.Finding
	busy    string
}

var findingBody = component.New(func(_ *state.Ctx, props findingBodyProps) element.Node {
	f := props.finding
	word, tone := severity(f.GetSeverity())
	state := kit.T("Open")
	if f.GetDismissed() {
		state = kit.T("Dismissed, so it does not count")
	}
	reach := kit.T("This profile")
	if f.GetGlobal() {
		reach = kit.T("The server's computer, which affects every profile")
	}
	var working element.Node
	if props.busy != "" {
		working = kit.Loading(props.busy)
	}
	part := func(title, said string) element.Node {
		if said == "" {
			return nil
		}
		return kit.Section(title, component.Text(said))
	}
	return kit.Body(kit.BodyProps{Actions: props.audit.actions(f, props.busy != ""), Group: kit.T("This finding"), Scroll: true},
		working,
		kit.Strong(f.GetTitle()),
		kit.Facts(
			kit.Fact{Label: kit.T("Severity"), Value: word, Tone: tone},
			kit.Fact{Label: kit.T("State"), Value: state},
			kit.Fact{Label: kit.T("Affects"), Value: reach},
			kit.Fact{Label: kit.T("Check"), Value: f.GetCheckTitle()},
			kit.Fact{Label: kit.T("ID"), Value: f.GetId()},
			kit.Fact{Label: kit.T("Setting"), Value: f.GetSetting()},
			kit.Fact{Label: kit.T("Command"), Value: f.GetSlash()},
		),
		part(kit.T("Explanation"), f.GetAbout()),
		part(kit.T("How to fix it"), f.GetFix()),
		part(kit.T("Automatic repair"), kit.Or(f.GetRepairs(), kit.T("This finding has no automatic repair."))),
	)
})

// checksTab lists the checks with their results.
func checksTab(report *securityv1.Report) element.Node {
	return checks(report)
}

var checks = component.New(func(c *state.Ctx, report *securityv1.Report) element.Node {
	env := kit.Use(c)
	rows := report.GetChecks()
	return lead(kit.Table(kit.TableProps[*securityv1.Check]{
		Label: kit.T("Checks"), Items: rows, Key: (*securityv1.Check).GetName, Filter: true,
		Selected: startRow(rows, (*securityv1.Check).GetName, ""),
		Columns: []kit.Column[*securityv1.Check]{
			{Title: kit.T("Result"), Width: 12,
				Text: func(k *securityv1.Check) string {
					word, _, _ := checkResult(k)
					return word
				},
				Tone: func(k *securityv1.Check) style.Tone {
					_, tone, _ := checkResult(k)
					return tone
				}},
			{Title: kit.T("Check"), Width: style.Fr(2), Text: (*securityv1.Check).GetTitle},
			{Title: kit.T("Name"), Width: style.Fr(2), Quiet: true, Text: (*securityv1.Check).GetName},
			{Title: kit.T("Details"), Width: style.Fr(3), Text: func(k *securityv1.Check) string {
				_, _, said := checkResult(k)
				return said
			}},
		},
		OnOpen: func(k *securityv1.Check) {
			word, tone, said := checkResult(k)
			env.Show(k.GetTitle(), kit.Facts(
				kit.Fact{Label: kit.T("Result"), Value: word, Tone: tone},
				kit.Fact{Label: kit.T("Details"), Value: said},
				kit.Fact{Label: kit.T("Name"), Value: k.GetName()},
				kit.Fact{Label: kit.T("Findings"), Value: kit.Number(k.GetFindings())},
				kit.Fact{Label: kit.T("Affects every profile"), Value: yesNo(k.GetGlobal())},
				kit.Fact{Label: kit.T("Uses the network"), Value: yesNo(k.GetOnline())},
			))
		},
	}))
})

// checkResult returns a check's result, its tone and the server's details about it.
func checkResult(k *securityv1.Check) (string, style.Tone, string) {
	switch {
	case k.GetFailure() != "":
		return kit.T("Failed"), style.Danger, k.GetFailure()
	case k.GetSkipped() != "":
		return kit.T("Skipped"), style.Neutral, k.GetSkipped()
	case k.GetFindings() > 0:
		return kit.N(k.GetFindings(), "%d finding", "%d findings", k.GetFindings()), style.Warning, k.GetLooked()
	}
	return kit.T("Passed"), style.Success, k.GetLooked()
}

// repairedList shows each repair's result, followed by the new audit's verdict.
func repairedList(answer *securityv1.RepairResponse) element.Node {
	var all []element.Node
	for _, r := range answer.GetRepaired() {
		title := kit.Or(r.GetTitle(), r.GetId())
		if r.GetFailure() != "" {
			all = append(all, component.Col(component.Props{}, kit.Toned(kit.T("Not repaired: %s", title), style.Danger),
				component.Text(r.GetFailure())))
			continue
		}
		all = append(all, component.Col(component.Props{}, kit.Toned(kit.T("Repaired: %s", title), style.Success),
			component.Text(r.GetSaid())))
	}
	if len(all) == 0 {
		all = append(all, component.Text(kit.T("None of the findings could be repaired automatically.")))
	}
	said, tone := verdict(answer.GetReport())
	return component.Col(component.Props{Gap: 1}, append(all, kit.Banner(tone, said))...)
}
