package desktop

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strconv"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	computerusev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1/computerusev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const (
	driverSetting = "tools.computer_use.backend" // The setting a DriverInfo.name goes into.
	builtin       = "cua-driver"                 // The program of the driver icebath has built in (PackageService).
)

// thing is a line of the tab: the driver, its health report, a check, a permission or a driver to choose.
type thing struct {
	key, group string
	check      *computerusev1.Check
	permission *computerusev1.Permission
	driver     *computerusev1.DriverInfo
}

const (
	itself = "driver"
	report = "report"
	unread = "permissions"
)

// apps is how the agent uses the apps of the server's computer: the driver it does so with, whether that works, and what it may do.
var apps = component.View(func(c *state.Ctx) element.Node {
	health, found := state.UseState[*computerusev1.DoctorResponse](c, nil)
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*computerusev1.DriverStatus, error) {
		return computerusev1connect.NewComputerUseServiceClient(conn).Status(ctx, &computerusev1.StatusRequest{})
	})
	permissions := link.Load(c, func(ctx context.Context, conn link.Conn) (*computerusev1.DriverPermissions, error) {
		return computerusev1connect.NewComputerUseServiceClient(conn).Permissions(ctx, &computerusev1.PermissionsRequest{})
	})
	drivers := link.Load(c, func(ctx context.Context, conn link.Conn) (*computerusev1.DriversResponse, error) {
		return computerusev1connect.NewComputerUseServiceClient(conn).Drivers(ctx, &computerusev1.DriversRequest{})
	})
	reread := func() { status.Reload(); permissions.Reload(); drivers.Reload() }
	program := kit.UseProgram(c, builtin, reread)
	doctor := link.Do(c, link.Act[struct{}]{Name: "Check the driver", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := computerusev1connect.NewComputerUseServiceClient(conn).Doctor(ctx, &computerusev1.DoctorRequest{})
		if err != nil {
			return link.Outcome{}, err
		}
		found(done)
		return judged(done), nil
	}})
	grant := link.Do(c, link.Act[asked]{Name: "Ask for the permission",
		Ask: func(a asked) *link.Question {
			return &link.Question{Title: "Ask the system for " + a.title + "?", Text: a.about + " The system may show a prompt on the server's computer.", Yes: "Ask for it", Danger: true}
		},
		Done: func(asked, link.Outcome) { permissions.Reload(); status.Reload() },
		Call: func(ctx context.Context, conn link.Conn, a asked) (link.Outcome, error) {
			now, err := computerusev1connect.NewComputerUseServiceClient(conn).Grant(ctx, &computerusev1.GrantRequest{Permission: a.name, RequestId: rand.Text()})
			switch {
			case err != nil:
				return link.Outcome{}, err
			case now.GetProblem() != "":
				return link.Outcome{Tone: link.Broke, Said: now.GetProblem(), Next: lines(now.GetFixes())}, nil
			}
			for _, p := range now.GetPermissions() {
				if p.GetName() == a.name && p.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED {
					return link.Outcome{Tone: link.Warned, Said: "The driver still lacks " + p.GetTitle() + ".", Next: p.GetHow()}, nil
				}
			}
			return link.Did("The driver has " + a.title + "."), nil
		}})
	choose := link.Do(c, link.Act[string]{Name: "Choose the driver",
		Done: func(string, link.Outcome) { found(nil); reread() },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: driverSetting, Value: strconv.Quote(name), Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})

	return ui.Show(status, func(s *computerusev1.DriverStatus) element.Node {
		check := ui.Do("Check it", "c", doctor, struct{}{})
		page := []ui.Command{check, ui.Can("Read it again", "r", reread)}
		bar := []element.Node{ui.Buttons(false, page...)}
		if health != nil {
			bar = append(bar, ui.Status(verdict(health)))
		} else if _, over := doctor.Outcome(); over { // The report never came.
			bar = append(bar, ui.Outcome(doctor))
		}
		return ui.Page(bar, ui.Browse(ui.Browser[thing]{Label: "This computer's apps", Items: things(s, health, permissions, drivers), Page: page,
			Key: func(t thing) string { return t.key }, Group: func(t thing) string { return t.group },
			Text: func(t thing) string { return t.check.GetFix() + " " + t.permission.GetAbout() },
			Row: func(t thing) ui.Row {
				switch {
				case t.key == report:
					mark, word := verdict(health)
					return ui.Row{State: mark, Name: "Health", Status: word}
				case t.key == unread:
					return ui.Row{State: ui.Failed, Name: "Permissions", Status: "Unknown"}
				case t.check != nil:
					mark, word := outcome(t.check)
					return ui.Row{State: mark, Name: kit.Plain(t.check.GetName()), About: kit.Plain(t.check.GetDetail()), Status: word}
				case t.permission != nil:
					mark, word := permitted(t.permission)
					return ui.Row{State: mark, Name: t.permission.GetTitle(), About: t.permission.GetAbout(), Status: word}
				case t.driver != nil:
					return offered(t.driver)
				}
				mark, word := usable(s)
				if now := program.Row(); s.GetBuiltin() && (now.State == ui.Working || now.State == ui.Failed) {
					mark, word = now.State, now.Status // Its install runs or failed.
				}
				return ui.Row{State: mark, Name: kit.Plain(cmp.Or(s.GetTitle(), s.GetName())), Status: word}
			},
			Commands: func(t thing) []ui.Command {
				switch {
				case t.key == itself && s.GetBuiltin():
					return program.Commands("i")
				case t.permission.GetGrantable() && t.permission.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED:
					return []ui.Command{ui.Do("Ask for it", "g", grant, asked{t.permission.GetName(), t.permission.GetTitle(), t.permission.GetAbout()})}
				case t.driver != nil:
					return []ui.Command{ui.Do("Use it", "u", choose, t.driver.GetName())}
				}
				return nil
			},
			Detail: func(t thing) element.Node {
				switch {
				case t.key == report:
					return reported(health)
				case t.key == unread:
					return ui.Show(permissions, func(p *computerusev1.DriverPermissions) element.Node { return trouble(p.GetProblem(), p.GetFixes()) })
				case t.check != nil:
					return checked(t.check)
				case t.permission != nil:
					mark, word := permitted(t.permission)
					f := ui.Fact{Label: "State", Value: word, State: mark}
					if t.permission.GetHow() != "" {
						f.Notes = []string{t.permission.GetHow()}
					}
					return kit.Stack(component.Text(t.permission.GetAbout(), ui.Prose), ui.Sheet(f))
				case t.driver != nil:
					return driverDetail(t.driver)
				}
				all, _ := permissions.Value()
				var installs element.Node
				if s.GetBuiltin() {
					installs = kit.Section("Its program", program.Detail())
				}
				return kit.Stack(described(s, all), installs)
			}}))
	})
})

// asked is a permission to ask the system for.
type asked struct{ name, title, about string }

// things lists the driver and what is wrong with it first, then the rest.
func things(s *computerusev1.DriverStatus, health *computerusev1.DoctorResponse, permissions link.Data[*computerusev1.DriverPermissions], drivers link.Data[*computerusev1.DriversResponse]) []thing {
	all := []thing{{key: itself, group: "Driver"}}
	if health != nil {
		all = append(all, thing{key: report, group: "Health"})
		checks := slices.Clone(health.GetChecks())
		slices.SortStableFunc(checks, func(a, b *computerusev1.Check) int { return cmp.Compare(gravity(a), gravity(b)) })
		for i, k := range checks {
			all = append(all, thing{key: "check:" + strconv.Itoa(i) + k.GetName(), group: "Health", check: k})
		}
	}
	given, ok := permissions.Value()
	if permissions.Phase() == link.Broken || ok && given.GetProblem() != "" && s.GetInstalled() {
		all = append(all, thing{key: unread, group: "Permissions"})
	}
	for _, p := range given.GetPermissions() {
		all = append(all, thing{key: "permission:" + p.GetName(), group: "Permissions", permission: p})
	}
	known, _ := drivers.Value()
	for _, d := range known.GetDrivers() {
		if d.GetName() != s.GetName() {
			all = append(all, thing{key: "driver:" + d.GetName(), group: "Other drivers", driver: d})
		}
	}
	return all
}

// usable says in a word whether the driver works.
func usable(s *computerusev1.DriverStatus) (ui.State, string) {
	switch {
	case s.GetProblem() != "":
		return ui.Failed, "Not found"
	case !s.GetSupported():
		return ui.Off, "Not for this system"
	case s.GetReady():
		return ui.Good, "Ready"
	case !s.GetInstalled():
		return ui.Off, "Not installed"
	}
	return ui.Attention, "Not ready"
}

func described(s *computerusev1.DriverStatus, permissions *computerusev1.DriverPermissions) element.Node {
	yes := func(label string, ok bool, good, bad string) ui.Fact {
		if ok {
			return ui.Fact{Label: label, Value: good, State: ui.Good}
		}
		return ui.Fact{Label: label, Value: bad, State: ui.Attention}
	}
	facts := []ui.Fact{
		yes("Supported", s.GetSupported(), "It works on this system, "+s.GetPlatform(), "It does not work on this system, "+s.GetPlatform()),
		yes("Installed", s.GetInstalled(), "Yes", "No, its program is not on the server's computer"),
		running(s),
		may(s, permissions),
	}
	for _, f := range []ui.Fact{{Label: "Version", Value: s.GetVersion()}, {Label: "Program", Value: s.GetProgram()}, {Label: "From", Value: cmp.Or(s.GetExtensionTitle(), s.GetExtension())}} {
		if f.Value != "" {
			f.Value = kit.Plain(f.Value)
			facts = append(facts, f)
		}
	}
	if s.GetCustom() {
		facts = append(facts, ui.Fact{Label: "Chosen by a setting", Value: "Yes", Notes: []string{"icebath does not update this program."}})
	}
	for _, f := range slices.Concat(s.GetFacts(), permissions.GetFacts()) {
		facts = append(facts, factOf(f))
	}
	var elsewhere element.Node
	if s.GetSandboxed() {
		elsewhere = ui.Status(ui.Plain, "The sessions of this profile run the driver inside the sandboxed desktop, which brings its own. What stands here is about the server's computer.")
	}
	return kit.Stack(trouble(s.GetProblem(), nil), elsewhere, ui.Sheet(facts...))
}

func running(s *computerusev1.DriverStatus) ui.Fact {
	f := ui.Fact{Label: "Running", Value: "Not checked"}
	switch s.GetRunning() {
	case computerusev1.Serving_SERVING_UP:
		f.Value, f.State = "Its server answers", ui.Good
	case computerusev1.Serving_SERVING_DOWN:
		f.Value, f.State = "Its server does not answer", ui.Off
	case computerusev1.Serving_SERVING_UNKNOWN:
		f.Value, f.State = "It could not tell", ui.Attention
	}
	return f
}

// may says whether the driver has every permission it needs.
func may(s *computerusev1.DriverStatus, all *computerusev1.DriverPermissions) ui.Fact {
	f := ui.Fact{Label: "Permitted", Value: "It needs no permission here", State: ui.Good}
	var lacks []string
	for _, p := range all.GetPermissions() {
		f.Value = "It has every permission it needs"
		if p.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED {
			lacks = append(lacks, p.GetTitle())
		}
	}
	switch {
	case all == nil || all.GetProblem() != "" || !s.GetInstalled():
		f.Value, f.State = "Not known", ui.Plain
		if all.GetProblem() != "" {
			f.Notes = append([]string{all.GetProblem()}, all.GetFixes()...)
		}
	case len(lacks) > 0:
		f.Value, f.State = "It lacks "+strings.Join(lacks, " and "), ui.Attention
	}
	return f
}

func factOf(f *computerusev1.Fact) ui.Fact {
	fact := ui.Fact{Label: kit.Plain(f.GetTitle()), Value: kit.Plain(f.GetValue()), State: map[computerusev1.FactState]ui.State{
		computerusev1.FactState_FACT_STATE_GOOD: ui.Good, computerusev1.FactState_FACT_STATE_BAD: ui.Failed, computerusev1.FactState_FACT_STATE_UNKNOWN: ui.Attention}[f.GetState()]}
	if f.GetFix() != "" {
		fact.Notes = []string{kit.Plain(f.GetFix())}
	}
	return fact
}

func permitted(p *computerusev1.Permission) (ui.State, string) {
	switch p.GetState() {
	case computerusev1.PermissionState_PERMISSION_STATE_GRANTED:
		return ui.Good, "Granted"
	case computerusev1.PermissionState_PERMISSION_STATE_DENIED:
		return ui.Failed, "Not granted"
	}
	return ui.Attention, "Not known"
}

func offered(d *computerusev1.DriverInfo) ui.Row {
	r := ui.Row{Name: kit.Plain(d.GetTitle()), About: kit.Plain(d.GetAbout()), State: ui.Off, Status: "Cannot run"}
	if d.GetAvailable() {
		r.State, r.Status = ui.Plain, "Can run"
	}
	return r
}

func driverDetail(d *computerusev1.DriverInfo) element.Node {
	from := "icebath"
	if !d.GetBuiltin() {
		from = "The extension " + kit.Plain(d.GetExtension())
	}
	checks := "None"
	if d.GetDoctor() {
		checks = "Its own"
	}
	return kit.Stack(component.Text(kit.Plain(d.GetAbout()), ui.Prose), ui.Sheet(ui.Fact{Label: "From", Value: from}, ui.Fact{Label: "Health checks", Value: checks}))
}

// judged is the outcome of a health report: a driver that does not work is no success.
func judged(d *computerusev1.DoctorResponse) link.Outcome {
	mark, word := verdict(d)
	out := link.Outcome{Said: word + ".", Detail: d.GetProblem(), Next: lines(d.GetFixes())}
	switch mark {
	case ui.Failed:
		out.Tone = link.Broke
	case ui.Attention:
		out.Tone = link.Warned
	}
	return out
}

func verdict(d *computerusev1.DoctorResponse) (ui.State, string) {
	switch d.GetVerdict() {
	case computerusev1.Verdict_VERDICT_OK:
		return ui.Good, "The driver works"
	case computerusev1.Verdict_VERDICT_DEGRADED:
		return ui.Attention, "The driver works in part"
	case computerusev1.Verdict_VERDICT_FAILED:
		return ui.Failed, "The driver does not work"
	case computerusev1.Verdict_VERDICT_UNAVAILABLE:
		return ui.Failed, "The checks could not run"
	}
	return ui.Attention, "The driver said " + kit.Plain(cmp.Or(d.GetReported(), "nothing"))
}

func reported(d *computerusev1.DoctorResponse) element.Node {
	var facts []ui.Fact
	for _, f := range []ui.Fact{{Label: "Program", Value: d.GetProgram()}, {Label: "Version", Value: d.GetProgramVersion()}, {Label: "System", Value: d.GetPlatform()},
		{Label: "Wayland display", Value: d.GetEnvironment().GetWaylandDisplay()}, {Label: "X11 display", Value: d.GetEnvironment().GetX11Display()}} {
		if f.Value != "" {
			f.Value = kit.Plain(f.Value)
			facts = append(facts, f)
		}
	}
	if d.GetVersionMismatch() {
		facts = append(facts, ui.Fact{Label: "Another version reported", Value: kit.Plain(d.GetReportVersion()), State: ui.Attention, Notes: []string{"The version of the program counts."}})
	}
	if d.GetSynthesized() {
		facts = append(facts, ui.Fact{Label: "No report of its own", Value: "Built from its other answers", State: ui.Attention, Notes: []string{kit.Plain(d.GetSynthesizedReason())}})
	}
	return kit.Stack(trouble(d.GetProblem(), d.GetFixes()), ui.Sheet(facts...))
}

// trouble says what is wrong and each step that solves it, and nothing when nothing is.
func trouble(problem string, fixes []string) element.Node {
	if problem == "" {
		return nil
	}
	parts := []element.Node{ui.Status(ui.Failed, kit.Plain(problem))}
	for _, fix := range fixes {
		parts = append(parts, ui.Quiet(kit.Plain(fix), ui.Prose))
	}
	return kit.Stack(parts...)
}

func outcome(k *computerusev1.Check) (ui.State, string) {
	switch k.GetStatus() {
	case computerusev1.CheckStatus_CHECK_STATUS_PASS:
		return ui.Good, "Passed"
	case computerusev1.CheckStatus_CHECK_STATUS_WARN:
		return ui.Attention, "Warning"
	case computerusev1.CheckStatus_CHECK_STATUS_FAIL:
		return ui.Failed, "Failed"
	case computerusev1.CheckStatus_CHECK_STATUS_SKIP:
		return ui.Off, "Did not run"
	}
	return ui.Plain, kit.Plain(k.GetReported())
}

// gravity orders checks, the failed ones first.
func gravity(k *computerusev1.Check) int {
	mark, _ := outcome(k)
	return slices.Index([]ui.State{ui.Failed, ui.Attention, ui.Plain, ui.Off, ui.Good}, mark)
}

func checked(k *computerusev1.Check) element.Node {
	mark, word := outcome(k)
	facts := []ui.Fact{{Label: "Outcome", Value: word, State: mark}}
	for _, name := range slices.Sorted(maps.Keys(k.GetData())) {
		facts = append(facts, ui.Fact{Label: kit.Plain(name), Value: kit.Plain(k.GetData()[name])})
	}
	var fix element.Node
	if k.GetFix() != "" {
		fix = kit.Section("What to do", component.Text(kit.Plain(k.GetFix()), ui.Prose))
	}
	return kit.Stack(component.Text(kit.Plain(k.GetDetail()), ui.Prose), fix, ui.Sheet(facts...))
}

func lines(all []string) string { return strings.Join(all, "\n") }
