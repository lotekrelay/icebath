package browser

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	computerusev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1/computerusev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// driverSetting is the setting that selects the computer use driver.
const driverSetting = "tools.computer_use.backend"

// computerView shows the driver that lets the agent use the apps on the server's computer: its status, its health checks, its permissions
// and the other available drivers. Its argument is a /computer verb.
var computerView = component.New(func(c *state.Ctx, to aim) element.Node {
	env := kit.Use(c)
	d := desk{env: env, profile: to.profile}
	client := computerusev1connect.NewComputerUseServiceClient(env.Conn())
	set := useSettings(c, d, "tools.computer_use")
	start, named := "status", []string(nil)
	switch to.verb() {
	case "drivers", "permissions":
		start = to.verb()
	case "grant":
		start = "permissions"
	case "health":
		start, named = "health", to.words[1:]
	}
	p := computerProps{desk: d, client: client, stamp: set.stamp()}
	return kit.Body(kit.BodyProps{
		About: kit.T("The agent sees and operates the apps on the server's computer through a driver."),
	},
		about(d.profile),
		kit.Tabs(start,
			kit.Tab{ID: "status", Label: kit.T("Driver"), Content: driverTab(p)},
			kit.Tab{ID: "health", Label: kit.T("Health checks"), Content: healthTab(healthProps{computerProps: p, named: named})},
			kit.Tab{ID: "permissions", Label: kit.T("Permissions"), Content: permissionsTab(permissionsProps{computerProps: p, named: to.word(1)})},
			kit.Tab{ID: "drivers", Label: kit.T("All drivers"), Content: driversTab(p)},
		),
	)
})

// computerProps are the props for every part of the view. The stamp changes whenever a computer use setting changes.
type computerProps struct {
	desk
	client computerusev1connect.ComputerUseServiceClient
	stamp  string
}

// driverTab shows the profile's selected driver and its details.
var driverTab = component.New(func(c *state.Ctx, props computerProps) element.Node {
	status := kit.UseQuery(c, func(ctx context.Context) (*computerusev1.DriverStatus, error) {
		return props.client.Status(ctx, &computerusev1.StatusRequest{Profile: props.profile})
	}, props.profile)
	useChanged(c, props.stamp, status.Reload)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Reload"), Key: "r", Do: status.Reload},
		{Label: kit.T("Install or update"), Key: "i", Hidden: !status.Loaded || status.Value.GetName() != "cua" || status.Value.GetCustom(),
			Primary: status.Loaded && !status.Value.GetInstalled(), Do: func() { props.env.Open("programs", "cua-driver") }},
		{Label: kit.T("Settings"), Key: "e", Do: func() { props.settings("tools.computer_use") }},
	}},
		kit.Load(status, func(s *computerusev1.DriverStatus) element.Node {
			var sandbox element.Node
			if s.GetSandboxed() {
				sandbox = kit.Banner(style.Primary, kit.T("This profile's sessions run the driver inside their sandbox, which has its own copy. "+
					"The details below are about the server's computer."))
			}
			from := kit.T("Built in")
			if !s.GetBuiltin() {
				from = kit.T("The extension %s", kit.Or(s.GetExtensionTitle(), s.GetExtension()))
			}
			if s.GetProblem() != "" && s.GetTitle() == "" {
				from = ""
			}
			return column(
				standing(s),
				sandbox,
				scroll(
					kit.Facts(
						kit.Fact{Label: kit.T("Driver"), Value: kit.Or(s.GetTitle(), s.GetName())},
						kit.Fact{Label: kit.T("From"), Value: from},
						kit.Fact{Label: kit.T("Works on this system"), Value: yesNo(s.GetSupported()) + ", " + systemName(s.GetPlatform()),
							Tone: good(s.GetSupported())},
						kit.Fact{Label: kit.T("Installed"), Value: yesNo(s.GetInstalled()), Tone: good(s.GetInstalled())},
						kit.Fact{Label: kit.T("Program"), Value: s.GetProgram()},
						kit.Fact{Label: kit.T("Updates"), Value: updates(s)},
						kit.Fact{Label: kit.T("Version"), Value: s.GetVersion()},
						kit.Fact{Label: kit.T("Driver server"), Value: answers(s.GetRunning())},
						kit.Fact{Label: kit.T("Has health checks"), Value: yesNo(s.GetDoctor())},
					),
					facts(s.GetFacts()),
					kit.Section(kit.T("Permissions"), permissionLines(s.GetPermissions())),
				),
			)
		}),
	)
})

// standing shows in one line whether the driver is usable.
func standing(s *computerusev1.DriverStatus) element.Node {
	switch {
	case s.GetProblem() != "":
		return kit.Banner(style.Danger, s.GetProblem())
	case s.GetReady():
		return kit.Banner(style.Success, kit.T("The driver %s is ready.", kit.Or(s.GetTitle(), s.GetName())))
	case !s.GetSupported():
		return kit.Banner(style.Danger, kit.T("The driver %s does not work on the server's operating system.", kit.Or(s.GetTitle(), s.GetName())))
	case !s.GetInstalled():
		return kit.Banner(style.Warning, kit.T("The driver %s is not installed.", kit.Or(s.GetTitle(), s.GetName())))
	}
	return kit.Banner(style.Warning, kit.T("The driver %s is installed but not ready. Run the health checks to see why.",
		kit.Or(s.GetTitle(), s.GetName())))
}

// updates returns who keeps a driver's program up to date.
func updates(s *computerusev1.DriverStatus) string {
	switch {
	case s.GetProgram() == "":
		return ""
	case s.GetCustom():
		return kit.T("By you, because the program is set in the settings")
	}
	return kit.T("By icebath")
}

// answers returns whether a driver's server answers.
func answers(s computerusev1.Serving) string {
	switch s {
	case computerusev1.Serving_SERVING_UP:
		return kit.T("Answers")
	case computerusev1.Serving_SERVING_DOWN:
		return kit.T("Does not answer")
	case computerusev1.Serving_SERVING_UNKNOWN:
		return kit.T("The driver does not know")
	}
	return kit.T("Not checked")
}

// systemName returns an operating system's common name for its name in Go.
func systemName(platform string) string {
	switch platform {
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	}
	return platform
}

// facts shows the details that a driver reports, each with its fix if something is wrong.
func facts(all []*computerusev1.Fact) element.Node {
	if len(all) == 0 {
		return nil
	}
	shown := make([]kit.Fact, 0, 2*len(all))
	for _, f := range all {
		tone := style.ToneAuto
		switch f.GetState() {
		case computerusev1.FactState_FACT_STATE_GOOD:
			tone = style.Success
		case computerusev1.FactState_FACT_STATE_BAD:
			tone = style.Danger
		case computerusev1.FactState_FACT_STATE_UNKNOWN:
			tone = style.Warning
		}
		shown = append(shown, kit.Fact{Label: kit.Or(f.GetTitle(), f.GetName()), Value: f.GetValue(), Tone: tone},
			kit.Fact{Label: "", Value: f.GetFix()})
	}
	return kit.Section(kit.T("Driver details"), kit.Facts(shown...))
}

// permissionLines shows a driver's permissions in a few lines.
func permissionLines(p *computerusev1.DriverPermissions) element.Node {
	if p.GetProblem() != "" {
		return kit.Toned(p.GetProblem(), style.Warning)
	}
	if len(p.GetPermissions()) == 0 {
		return kit.Quiet(kit.T("The driver does not need any permissions on the server's computer."))
	}
	shown := make([]kit.Fact, len(p.GetPermissions()))
	for i, one := range p.GetPermissions() {
		shown[i] = kit.Fact{Label: kit.Or(one.GetTitle(), one.GetName()), Value: granted(one.GetState()), Tone: grantTone(one.GetState())}
	}
	return kit.Facts(shown...)
}

// granted returns whether a driver has a permission.
func granted(s computerusev1.PermissionState) string {
	switch s {
	case computerusev1.PermissionState_PERMISSION_STATE_GRANTED:
		return kit.T("Granted")
	case computerusev1.PermissionState_PERMISSION_STATE_DENIED:
		return kit.T("Not granted")
	}
	return kit.T("Unknown")
}

func grantTone(s computerusev1.PermissionState) style.Tone {
	switch s {
	case computerusev1.PermissionState_PERMISSION_STATE_GRANTED:
		return style.Success
	case computerusev1.PermissionState_PERMISSION_STATE_DENIED:
		return style.Danger
	}
	return style.Warning
}

type healthProps struct {
	computerProps
	named []string // Checks to run at first. Empty means every check.
}

// healthTab runs the driver's health checks and shows their results. The user chooses which checks to run and which to skip.
var healthTab = component.New(func(c *state.Ctx, props healthProps) element.Node {
	env := props.env
	asked, ask := state.UseState(c, &computerusev1.DoctorRequest{Profile: props.profile, Include: props.named})
	report := kit.UseQuery(c, func(ctx context.Context) (*computerusev1.DoctorResponse, error) {
		return props.client.Doctor(ctx, asked)
	}, asked)
	useChanged(c, props.stamp, report.Reload)
	with := func(include, skip []string) {
		ask(&computerusev1.DoctorRequest{Profile: props.profile, Include: include, Skip: skip})
	}
	chosen := len(asked.GetInclude())+len(asked.GetSkip()) > 0
	checks := report.Value.GetChecks()
	selected, row := useRow(c, checks, (*computerusev1.Check).GetName, "")
	var detail element.Node
	if row != nil {
		detail = kit.Panel((*row).GetName(), checkDetail(*row))
	}
	busy := report.Pending
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Health checks"), Actions: []kit.Action{
		{Label: kit.T("Run the checks again"), Key: "r", Primary: true, Disabled: busy, Do: report.Reload},
		{Label: kit.T("Choose checks"), Key: "c", Do: func() {
			env.Ask(kit.T("Choose checks"), kit.FormProps{
				Message: asked, Yes: kit.T("Run"),
				Labels: map[string]string{"include": kit.T("Checks to run"), "skip": kit.T("Checks to skip")},
				Hints: map[string]string{"include": kit.T("Check names, one per line. Leave it empty to run every check."),
					"skip": kit.T("Check names, one per line.")},
				OnSubmit: func(_ context.Context, m proto.Message) error {
					ask(m.(*computerusev1.DoctorRequest))
					return nil
				},
			})
		}},
		{Label: kit.T("Run every check"), Key: "a", Hidden: !chosen, Do: func() { with(nil, nil) }},
	}},
		choice(asked),
		running(busy),
		kit.Load(report, func(r *computerusev1.DoctorResponse) element.Node {
			return column(
				verdict(r),
				reported(r),
				kit.Split("computer-checks", 0.6, kit.Table(kit.TableProps[*computerusev1.Check]{
					Label: kit.T("Checks"), Items: checks, Key: (*computerusev1.Check).GetName, Selected: selected,
					Empty: kit.T("No checks ran."),
					Columns: []kit.Column[*computerusev1.Check]{
						{Title: kit.T("Result"), Width: 10, Text: func(k *computerusev1.Check) string { return first(checked(k)) },
							Tone: func(k *computerusev1.Check) style.Tone { return second(checked(k)) }},
						{Title: kit.T("Check"), Width: style.Fr(2), Text: (*computerusev1.Check).GetName},
						{Title: kit.T("Details"), Width: style.Fr(3), Quiet: true, Text: (*computerusev1.Check).GetDetail},
					},
					Actions: func(k *computerusev1.Check) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Run only this check"), Key: "o", Disabled: busy, Do: func() { with([]string{k.GetName()}, nil) }},
							{Label: kit.T("Skip this check"), Key: "x", Disabled: busy, Do: func() {
								include := slices.DeleteFunc(slices.Clone(asked.GetInclude()), func(name string) bool { return name == k.GetName() })
								with(include, append(slices.Clone(asked.GetSkip()), k.GetName()))
							}},
						}
					},
				}), detail),
			)
		}),
	)
})

// first returns the words from a pair of words and their tone.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from such a pair.
func second(_ string, tone style.Tone) style.Tone { return tone }

// choice shows which checks were requested, unless that is every check.
func choice(asked *computerusev1.DoctorRequest) element.Node {
	var said []string
	if len(asked.GetInclude()) > 0 {
		said = append(said, kit.T("Only these checks: %s.", strings.Join(asked.GetInclude(), ", ")))
	}
	if len(asked.GetSkip()) > 0 {
		said = append(said, kit.T("Skipped: %s.", strings.Join(asked.GetSkip(), ", ")))
	}
	return kit.Quiet(strings.Join(said, " "))
}

// running shows that the checks are running again.
func running(busy bool) element.Node {
	if !busy {
		return nil
	}
	return component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("The checks are running")}})
}

// verdict shows in one line how well the driver works.
func verdict(r *computerusev1.DoctorResponse) element.Node {
	switch r.GetVerdict() {
	case computerusev1.Verdict_VERDICT_OK:
		return kit.Banner(style.Success, kit.T("The driver works."))
	case computerusev1.Verdict_VERDICT_DEGRADED:
		return kit.Banner(style.Warning, kit.T("The driver partly works. Some checks failed."))
	case computerusev1.Verdict_VERDICT_FAILED:
		return kit.Banner(style.Danger, kit.T("The driver does not work."))
	case computerusev1.Verdict_VERDICT_UNAVAILABLE:
		return component.Col(component.Props{FlexShrink: style.Off},
			kit.Banner(style.Danger, kit.Or(r.GetProblem(), kit.T("The checks could not run."))),
			steps(r.GetFixes()))
	}
	if r.GetReported() == "" {
		return kit.Banner(style.Neutral, kit.T("None of the driver's checks were requested."))
	}
	return kit.Banner(style.Neutral, kit.T("The driver reports: %s.", r.GetReported()))
}

// steps shows the steps that fix a problem, one per line.
func steps(fixes []string) element.Node {
	if len(fixes) == 0 {
		return nil
	}
	lines := make([]element.Node, len(fixes))
	for i, fix := range fixes {
		lines[i] = component.Text("• " + fix)
	}
	return component.Col(component.Props{Padding: style.XY(1, 0)}, lines...)
}

// reported shows the program, the version and the system from the checks' report.
func reported(r *computerusev1.DoctorResponse) element.Node {
	version := r.GetProgramVersion()
	if r.GetVersionMismatch() {
		version = kit.T("%s, but its report says %s", version, r.GetReportVersion())
	} else {
		version = kit.Or(version, r.GetReportVersion())
	}
	synthesized := ""
	if r.GetSynthesized() {
		synthesized = kit.Or(r.GetSynthesizedReason(), kit.T("Pieced together from the driver's other answers because it did not return a report"))
	}
	display := ""
	if e := r.GetEnvironment(); e != nil {
		display = kit.T("Wayland %s through X11 %s", e.GetWaylandDisplay(), kit.Or(e.GetX11Display(), "-"))
		if e.GetNativeWayland() {
			display = kit.T("Wayland %s, direct connection", e.GetWaylandDisplay())
		}
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Program"), Value: r.GetProgram()},
		kit.Fact{Label: kit.T("Version"), Value: version},
		kit.Fact{Label: kit.T("System"), Value: systemName(r.GetPlatform())},
		kit.Fact{Label: kit.T("Report"), Value: synthesized},
		kit.Fact{Label: kit.T("Display"), Value: display},
	)
}

// checked returns a check's result in words, with its tone.
func checked(k *computerusev1.Check) (string, style.Tone) {
	switch k.GetStatus() {
	case computerusev1.CheckStatus_CHECK_STATUS_PASS:
		return kit.T("Passed"), style.Success
	case computerusev1.CheckStatus_CHECK_STATUS_WARN:
		return kit.T("Warning"), style.Warning
	case computerusev1.CheckStatus_CHECK_STATUS_FAIL:
		return kit.T("Failed"), style.Danger
	case computerusev1.CheckStatus_CHECK_STATUS_SKIP:
		return kit.T("Skipped"), style.Neutral
	}
	return kit.Or(k.GetReported(), "-"), style.Neutral
}

// checkDetail shows a check's finding, its fix and its measurements.
func checkDetail(k *computerusev1.Check) element.Node {
	word, tone := checked(k)
	all := []kit.Fact{
		{Label: kit.T("Result"), Value: word, Tone: tone},
		{Label: kit.T("How to fix it"), Value: k.GetFix()},
	}
	for _, name := range slices.Sorted(maps.Keys(k.GetData())) {
		all = append(all, kit.Fact{Label: kit.Humanize(name), Value: k.GetData()[name]})
	}
	return scroll(component.Text(k.GetDetail()), kit.Facts(all...))
}

type permissionsProps struct {
	computerProps
	named string // Permission to select at first
}

// permissionsTab shows the system permissions that the driver needs, and asks the system for the missing permissions.
var permissionsTab = component.New(func(c *state.Ctx, props permissionsProps) element.Node {
	env := props.env
	asked := kit.UseQuery(c, func(ctx context.Context) (*computerusev1.DriverPermissions, error) {
		return props.client.Permissions(ctx, &computerusev1.PermissionsRequest{Profile: props.profile})
	}, props.profile)
	useChanged(c, props.stamp, asked.Reload)
	grant := func(name, title string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := props.client.Grant(ctx, &computerusev1.GrantRequest{
				Profile: props.profile, Permission: name, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			asked.Reload()
			if answer.GetProblem() != "" {
				env.Notify(style.Warning, title, strings.Join(append([]string{answer.GetProblem()}, answer.GetFixes()...), " "))
				return nil
			}
			for _, p := range answer.GetPermissions() {
				if (name == "" || p.GetName() == name) && p.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED {
					env.Notify(style.Warning, title, kit.T("The system has not granted %s. %s", kit.Or(p.GetTitle(), p.GetName()), p.GetHow()))
					return nil
				}
			}
			env.Done(kit.T("The requested permissions are granted"))
			return nil
		}
	}
	prompts := kit.T("The system may show a prompt on the server computer's screen. Approve it there. The driver can then see and " +
		"operate every app.")
	missing := slices.ContainsFunc(asked.Value.GetPermissions(), func(p *computerusev1.Permission) bool {
		return p.GetGrantable() && p.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED
	})
	selected, row := useRow(c, asked.Value.GetPermissions(), (*computerusev1.Permission).GetName, strings.ToLower(props.named))
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Permissions"), Actions: []kit.Action{
		{Label: kit.T("Request missing permissions"), Key: "a", Primary: missing, Disabled: !missing, Confirm: prompts,
			Run: grant("", kit.T("Request missing permissions"))},
		{Label: kit.T("Reload"), Key: "r", Do: asked.Reload},
	}},
		kit.Load(asked, func(p *computerusev1.DriverPermissions) element.Node {
			var problem, detail element.Node
			if p.GetProblem() != "" {
				problem = component.Col(component.Props{FlexShrink: style.Off}, kit.Banner(style.Warning, p.GetProblem()), steps(p.GetFixes()))
			}
			if row != nil {
				detail = kit.Section(kit.Or((*row).GetTitle(), (*row).GetName()), component.Text((*row).GetAbout()), kit.Quiet((*row).GetHow()))
			}
			empty := kit.T("The driver does not need any permissions on the server's computer.")
			if problem != nil {
				empty = kit.T("The driver's permissions are unknown.")
			}
			return column(
				problem,
				kit.Table(kit.TableProps[*computerusev1.Permission]{
					Label: kit.T("Permissions"), Items: p.GetPermissions(), Key: (*computerusev1.Permission).GetName, Selected: selected, Empty: empty,
					Rows: 8,
					Columns: []kit.Column[*computerusev1.Permission]{
						{Title: kit.T("Permission"), Width: style.Fr(1),
							Text: func(p *computerusev1.Permission) string { return kit.Or(p.GetTitle(), p.GetName()) }},
						{Title: kit.T("State"), Width: 13, Text: func(p *computerusev1.Permission) string { return granted(p.GetState()) },
							Tone: func(p *computerusev1.Permission) style.Tone { return grantTone(p.GetState()) }},
						{Title: kit.T("Purpose"), Width: style.Fr(3), Quiet: true, Text: (*computerusev1.Permission).GetAbout},
					},
					Actions: func(p *computerusev1.Permission) []kit.Action {
						has := p.GetState() == computerusev1.PermissionState_PERMISSION_STATE_GRANTED
						title := kit.T("Request this permission")
						return []kit.Action{{Label: title, Key: "g", Disabled: has || !p.GetGrantable(), Confirm: prompts, Run: grant(p.GetName(), title)}}
					},
				}),
				detail,
				facts(p.GetFacts()),
			)
		}),
	)
})

// driversTab lists the drivers that the profile can select.
var driversTab = component.New(func(c *state.Ctx, props computerProps) element.Node {
	listed := kit.UseQuery(c, func(ctx context.Context) (*computerusev1.DriversResponse, error) {
		return props.client.Drivers(ctx, &computerusev1.DriversRequest{Profile: props.profile})
	}, props.profile)
	useChanged(c, props.stamp, listed.Reload)
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("All drivers"), Actions: []kit.Action{
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		{Label: kit.T("Find extensions"), Key: "f", Do: func() { props.env.Open("extensions", "") }},
	}},
		kit.Load(listed, func(r *computerusev1.DriversResponse) element.Node {
			var problem element.Node
			if r.GetProblem() != "" {
				problem = kit.Banner(style.Danger, r.GetProblem())
			}
			return column(
				problem,
				kit.Table(kit.TableProps[*computerusev1.DriverInfo]{
					Label: kit.T("Drivers"), Items: r.GetDrivers(), Key: (*computerusev1.DriverInfo).GetName,
					Empty: kit.T("There are no drivers for computer use."),
					Columns: []kit.Column[*computerusev1.DriverInfo]{
						{Title: kit.T("In use"), Width: 9, Text: func(i *computerusev1.DriverInfo) string { return yes(i.GetName() == r.GetSelected()) },
							Tone: func(*computerusev1.DriverInfo) style.Tone { return style.Success }},
						{Title: kit.T("Driver"), Width: style.Fr(1), Text: func(i *computerusev1.DriverInfo) string { return kit.Or(i.GetTitle(), i.GetName()) }},
						{Title: kit.T("Can run"), Width: 10, Text: func(i *computerusev1.DriverInfo) string { return yesNo(i.GetAvailable()) },
							Tone: func(i *computerusev1.DriverInfo) style.Tone { return good(i.GetAvailable()) }},
						{Title: kit.T("Checks"), Width: 9, Text: func(i *computerusev1.DriverInfo) string { return yesNo(i.GetDoctor()) }},
						{Title: kit.T("From"), Width: 14, Text: func(i *computerusev1.DriverInfo) string {
							if i.GetBuiltin() {
								return kit.T("Built in")
							}
							return i.GetExtension()
						}},
						{Title: kit.T("Description"), Width: style.Fr(2), Quiet: true, Text: (*computerusev1.DriverInfo).GetAbout},
					},
					Actions: func(i *computerusev1.DriverInfo) []kit.Action {
						return []kit.Action{{Label: kit.T("Use this driver"), Key: "u", Disabled: i.GetName() == r.GetSelected(),
							Run: func(ctx context.Context) error {
								return props.save(ctx, kit.Or(i.GetTitle(), i.GetName()), listed.Reload,
									icebath.SettingValue{Key: driverSetting, Value: i.GetName()})
							}}}
					},
				}),
			)
		}),
	)
})
