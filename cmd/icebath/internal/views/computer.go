package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	computerusev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/computeruse/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/computeruse/v1/computerusev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Where the profile's settings keep computer use: its section, which the program that drives the apps also names, and the setting
// that selects the driver.
const (
	computerSection   = "tools.computer_use"
	computerDriverKey = computerSection + ".backend"
)

// The computer use view's tabs.
const (
	computerTabDriver  = "driver"
	computerTabDrivers = "drivers"
	computerTabHealth  = "health"
)

// computerView shows whether the agent can use the apps on the host: the driver, its programs, its permissions and its health checks.
func computerView() View {
	return View{
		Target: "computer", Title: "Computer use", About: "The driver that lets the agent use apps on the host, and its health",
		Group: GroupWorkspace, Words: "computer use cua driver accessibility permissions apps mouse keyboard",
		Render: func(open Open) m.Node { return computerPage(open) },
	}
}

// computerMark is one line of a detail that has its own tone.
type computerMark struct {
	// text is the line
	text string
	// tone is how the line is meant
	tone core.Tone
}

// computerMarks draws lines as a list, each with a mark in the color its own tone asks for.
func computerMarks(th m.Theme, marks ...computerMark) m.Node {
	rows := make([]m.Node, 0, len(marks))
	for n, mark := range marks {
		if strings.TrimSpace(mark.text) == "" {
			continue
		}
		rows = append(rows, m.Row(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(1)},
			m.Text("·", m.NewStyle().W(1).Fixed().FGColor(kit.Tone(th, mark.tone))),
			m.Text(kit.Clean(mark.text), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)),
		))
	}
	if len(rows) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// computerPage draws the selected driver with its program, servers and permissions, the drivers a profile can select, and what the
// driver's health checks find. The argument narrows it in the same way as an argument to /computer: an "@profile" first, then drivers
// or health with the names of the checks to run.
var computerPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	profile, rest := desktopSplit(open.Argument)
	words := strings.Fields(rest)
	verb := ""
	if len(words) > 0 {
		verb = strings.ToLower(words[0])
	}
	first := computerTabDriver
	switch verb {
	case "drivers":
		first = computerTabDrivers
	case "health":
		first = computerTabHealth
	}
	tab, setTab := m.UseState(c, first)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*computerusev1.DriverStatus, error) {
		return computerusev1connect.NewComputerUseServiceClient(conn).Status(ctx, &computerusev1.StatusRequest{Profile: profile})
	}, nil, profile)
	perms := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*computerusev1.DriverPermissions, error) {
		return computerusev1connect.NewComputerUseServiceClient(conn).Permissions(ctx, &computerusev1.PermissionsRequest{Profile: profile})
	}, nil, profile)
	drivers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*computerusev1.DriversResponse, error) {
		return computerusev1connect.NewComputerUseServiceClient(conn).Drivers(ctx, &computerusev1.DriversRequest{Profile: profile})
	}, nil, profile)
	programs := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*packagesv1.Program, error) {
		listed, err := packagesv1connect.NewPackageServiceClient(conn).List(ctx, &packagesv1.ListRequest{Profile: profile})
		if err != nil {
			return nil, err
		}
		var own []*packagesv1.Program
		for _, program := range listed.GetPrograms() {
			if program.GetSection() == computerSection {
				own = append(own, program)
			}
		}
		return own, nil
	}, nil, profile)
	report, setReport := m.UseUpdater(c, (*computerusev1.DoctorResponse)(nil))
	checking, setChecking := m.UseState(c, false)
	unchecked, setUnchecked := m.UseState(c, "")
	life := m.UseRef[context.Context](c, nil)
	checkSeq := m.UseMemo(c, func() *atomic.Uint64 { return &atomic.Uint64{} }, m.OnMount)
	started := m.UseRef(c, false)

	// check runs the driver's health checks, only those names gives when it gives any, and folds them into the report shown.
	check := func(names []string) {
		base := life.Current
		if base == nil {
			base = app.Context()
		}
		seq := checkSeq.Add(1)
		setChecking(true)
		go func() {
			conn, err := app.Conn()
			var got *computerusev1.DoctorResponse
			if err == nil {
				got, err = computerusev1connect.NewComputerUseServiceClient(conn).Doctor(base, &computerusev1.DoctorRequest{Profile: profile,
					Include: names})
			}
			if base.Err() != nil {
				return
			}
			latest := checkSeq.Load() == seq
			if latest {
				setChecking(false)
			}
			if err != nil {
				if latest {
					setUnchecked(app.Say(err))
				}
				return
			}
			if latest {
				setUnchecked("")
			}
			if len(names) == 0 && !latest {
				return
			}
			setReport(func(held *computerusev1.DoctorResponse) *computerusev1.DoctorResponse {
				if len(names) == 0 {
					return got
				}
				return computerMerge(held, got)
			})
		}()
	}
	m.UseEffect(c, func() m.Cleanup {
		if link.Phase != core.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		checkSeq.Add(1)
		setChecking(false)
		setUnchecked("")
		setReport(func(*computerusev1.DoctorResponse) *computerusev1.DoctorResponse { return nil })
		if !started.Current {
			started.Current = true
			if first == computerTabHealth {
				check(words[1:])
			}
		} else if tab == computerTabHealth {
			check(nil)
		}
		return cancel
	}, link.Epoch, link.Phase, profile)
	again := func() {
		status.Reload()
		perms.Reload()
		drivers.Reload()
		programs.Reload()
		if report != nil {
			check(nil)
		}
	}

	st := status.Value
	p := perms.Value
	allPrograms := programs.Value
	var absent, broken, updatable, unsupported []*packagesv1.Program
	for _, prog := range allPrograms {
		switch prog.GetState() {
		case packagesv1.State_STATE_ABSENT:
			absent = append(absent, prog)
		case packagesv1.State_STATE_BROKEN:
			broken = append(broken, prog)
			updatable = append(updatable, prog)
		case packagesv1.State_STATE_UNSUPPORTED:
			unsupported = append(unsupported, prog)
		default:
			updatable = append(updatable, prog)
		}
	}
	tabs := []kit.Tab{
		{ID: computerTabDriver, Title: w.T("Driver")},
		{ID: computerTabDrivers, Title: w.T("Drivers"), Count: len(drivers.Value.GetDrivers())},
		{ID: computerTabHealth, Title: w.T("Health"), Count: computerFailing(report)},
	}
	onTab := func(id string) {
		setTab(id)
		if id == computerTabHealth && report == nil && !checking {
			check(nil)
		}
	}
	note := computerVerdict(w, report)
	if tab != computerTabHealth || note == "" {
		note = ""
		if status.Ready {
			note = computerState(w, st)
		}
	}
	if profile != "" {
		note = strings.TrimSpace(w.T("profile %s", profile) + "  " + note)
	}
	page := kit.PageProps{Title: w.T("Computer use"), Note: note, Tabs: tabs, Tab: tab, OnTab: onTab, Close: open.Close,
		Busy: run.Busy || checking || (status.Loading && status.Ready)}

	// packaged runs PackageService streams that install, repair or update the driver's programs, and shows them as one task.
	packaged := func(title string, start func(ctx context.Context, service packagesv1connect.PackageServiceClient, tell func(string)) (string, error)) {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: title, Close: close, Done: again,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					return start(ctx, packagesv1connect.NewPackageServiceClient(conn), tell)
				}})
		})
	}
	programNames := func(list []*packagesv1.Program) []string {
		out := make([]string, 0, len(list))
		for _, prog := range list {
			out = append(out, prog.GetName())
		}
		return out
	}
	programDetail := func(list []*packagesv1.Program) string {
		lines := make([]string, 0, len(list))
		for _, prog := range list {
			lines = append(lines, strings.TrimSpace(cmp.Or(prog.GetTitle(), prog.GetName())+" "+prog.GetVersion()))
		}
		return strings.Join(lines, "\n")
	}
	programLabel := func(list []*packagesv1.Program) string {
		if len(list) == 1 {
			return cmp.Or(list[0].GetTitle(), list[0].GetName())
		}
		return w.N(len(list), "%d program", "%d programs", len(list))
	}
	// confirmed asks before installing, repairing or updating programs changes the host, and then goes ahead.
	confirmed := func(title, detail, action, about string, then func()) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: detail, About: about, Action: action, Close: close,
				Run: func(context.Context) error {
					then()
					return nil
				}})
		})
	}
	install := func() {
		targets := append(slices.Clone(absent), broken...)
		if len(targets) == 0 {
			return
		}
		named, detail := programLabel(targets), programDetail(targets)
		absentNames, brokenNames := programNames(absent), programNames(broken)
		switch {
		case len(absent) == 0:
			confirmed(w.T("Repair %s?", named), detail, w.T("Repair"),
				w.T("icebath reinstalls the program on the host and shows each step while it runs."), func() {
					packaged(w.T("Repair %s", named),
						func(ctx context.Context, service packagesv1connect.PackageServiceClient, tell func(string)) (string, error) {
							stream, err := service.Check(ctx, &packagesv1.CheckRequest{Profile: profile, Names: brokenNames})
							if err != nil {
								return "", err
							}
							defer stream.Close()
							return computerFollow(w, stream, tell)
						})
				})
		default:
			confirmed(w.T("Install %s?", named), detail, w.T("Install"),
				w.T("icebath downloads and installs the required programs on the host and shows each step while it runs."), func() {
					packaged(w.T("Install %s", named),
						func(ctx context.Context, service packagesv1connect.PackageServiceClient, tell func(string)) (string, error) {
							var last string
							if len(absentNames) > 0 {
								stream, err := service.Install(ctx, &packagesv1.InstallRequest{Profile: profile, Names: absentNames})
								if err != nil {
									return "", err
								}
								last, err = computerFollow(w, stream, tell)
								stream.Close()
								if err != nil {
									return "", err
								}
							}
							if len(brokenNames) > 0 {
								stream, err := service.Check(ctx, &packagesv1.CheckRequest{Profile: profile, Names: brokenNames})
								if err != nil {
									return "", err
								}
								last, err = computerFollow(w, stream, tell)
								stream.Close()
								if err != nil {
									return "", err
								}
							}
							return last, nil
						})
				})
		}
	}
	update := func() {
		if len(updatable) == 0 {
			return
		}
		names := programNames(updatable)
		named := programLabel(updatable)
		confirmed(w.T("Update %s?", named), programDetail(updatable), w.T("Update"),
			w.T("icebath downloads the newest version, installs it on the host and shows each step while it runs."),
			func() {
				packaged(w.T("Update %s", named),
					func(ctx context.Context, service packagesv1connect.PackageServiceClient, tell func(string)) (string, error) {
						stream, err := service.Update(ctx, &packagesv1.UpdateRequest{Profile: profile, Names: names})
						if err != nil {
							return "", err
						}
						defer stream.Close()
						return computerFollow(w, stream, tell)
					})
			})
	}
	grant := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Ask macOS for the permissions?"), Action: w.T("Ask macOS"), Close: close,
				Detail: w.T("The driver asks for each permission it lacks: Accessibility to operate controls in other apps, and Screen " +
					"Recording to see their windows."),
				About: w.T("macOS shows its prompts on the host, where someone approves them."),
				Run: func(ctx context.Context) error {
					got, err := core.Call(app, func(_ context.Context, conn core.Conn) (*computerusev1.DriverPermissions, error) {
						return computerusev1connect.NewComputerUseServiceClient(conn).Grant(ctx, &computerusev1.GrantRequest{Profile: profile,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					perms.Reload()
					status.Reload()
					switch {
					case got.GetProblem() != "":
						app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Computer use"), Text: got.GetProblem(), Key: "computer"})
					case computerGranted(got):
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Computer use"), Text: w.T("The driver has both permissions now."),
							Key: "computer"})
					default:
						app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Computer use"), Key: "computer",
							Text: cmp.Or(strings.Join(got.GetFixes(), " "), w.T("macOS has not granted every permission yet."))})
					}
					return nil
				}})
		})
	}
	selectDriver := func(name string) {
		run.Do(w.T("Computer use"), func(ctx context.Context, conn core.Conn) error {
			encoded, err := icebath.EncodeValue(name)
			if err != nil {
				return err
			}
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: computerDriverKey, Value: encoded,
				Profile: profile})
			if err != nil {
				return err
			}
			if said := saved.GetNote(); said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Computer use"), Text: said, Key: "computer"})
			}
			return nil
		}, again)
	}

	installTitle := w.T("install")
	if len(absent) == 0 && len(broken) > 0 {
		installTitle = w.T("repair")
	}
	installOff := ""
	switch {
	case len(allPrograms) == 0:
		installOff = w.T("No program for computer use is known to this server.")
	case len(absent) == 0 && len(broken) == 0 && len(unsupported) == len(allPrograms):
		installOff = cmp.Or(unsupported[0].GetUnsupported(), w.T("No build is available for this host."))
	case len(absent) == 0 && len(broken) == 0 && len(allPrograms) == 1:
		installOff = w.T("The program is installed.")
	case len(absent) == 0 && len(broken) == 0:
		installOff = w.T("All programs are installed.")
	}
	// The driver tab and the health tab both install or repair the driver's programs, since the health checks fail without them.
	installAct := kit.Action{Key: "i", Title: installTitle, Main: !st.GetInstalled(), Run: install, Off: installOff}

	switch tab {
	case computerTabDrivers:
		listed := drivers.Value
		for _, driver := range listed.GetDrivers() {
			if selected := listed.GetSelected(); selected != "" && driver.GetName() == selected {
				page.Note = w.T("selected %s", cmp.Or(driver.GetTitle(), selected))
			}
		}
		page.Actions = []kit.Action{
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(computerSection) }},
			{Key: "R", Title: w.T("refresh"), Run: again},
		}
		choose := ""
		if len(words) > 1 && verb == "drivers" {
			choose = words[1]
		}
		// The list mounts once the drivers are read, so it opens on the driver the profile selected.
		if !drivers.Ready {
			return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: drivers.Problem == "", Problem: drivers.Problem}))
		}
		return kit.Browse(kit.BrowseProps[*computerusev1.DriverInfo]{
			Page:   page,
			ID:     "computer-drivers",
			Items:  listed.GetDrivers(),
			Choose: cmp.Or(choose, listed.GetSelected()),
			Empty: kit.EmptyProps{Loading: !drivers.Ready && drivers.Problem == "", Problem: drivers.Problem, Title: w.T("No drivers"),
				About: w.T("A driver lets the agent see and operate apps on the host. Extensions add drivers beside the " +
					"built-in one.")},
			Row: func(driver *computerusev1.DriverInfo) kit.Row {
				row := kit.Row{Key: driver.GetName(), Title: cmp.Or(driver.GetTitle(), driver.GetName()), Note: kit.OneLine(driver.GetAbout()),
					Tone: core.ToneGood, Dim: !driver.GetAvailable(), Group: w.T("Built in")}
				if !driver.GetAvailable() {
					row.Tone = core.ToneWarn
				}
				if !driver.GetBuiltin() {
					row.Group = w.T("From extensions")
				}
				if driver.GetName() == listed.GetSelected() {
					row.Badge = w.T("selected")
				}
				return row
			},
			Detail: func(driver *computerusev1.DriverInfo) m.Node {
				from := w.T("Built into icebath")
				if !driver.GetBuiltin() {
					from = w.T("The %s extension", driver.GetExtension())
				}
				runs, tone := w.T("Yes"), core.ToneGood
				if !driver.GetAvailable() {
					runs, tone = w.T("Not right now"), core.ToneWarn
				}
				checks := w.T("No")
				if driver.GetDoctor() {
					checks = w.T("Yes")
				}
				problem := ""
				if driver.GetName() == listed.GetSelected() {
					problem = listed.GetProblem()
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(driver.GetTitle(), driver.GetName()), driver.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: driver.GetName(), Code: true},
						{Name: w.T("From"), Value: from},
						{Name: w.T("Can run"), Value: runs, Tone: tone},
						{Name: w.T("Health checks"), Value: checks},
						{Name: w.T("Cannot be used"), Value: problem, Tone: core.ToneError},
					}),
				)
			},
			Actions: func(driver *computerusev1.DriverInfo) []kit.Action {
				name := driver.GetName()
				acts := []kit.Action{{Key: "enter", Title: w.T("select"), Main: true,
					Off: off(name == listed.GetSelected(), w.T("The profile selected this driver already.")), Run: func() { selectDriver(name) }}}
				if !driver.GetBuiltin() && driver.GetExtension() != "" {
					extension := driver.GetExtension()
					acts = append(acts, kit.Action{Key: "o", Title: w.T("extension"), Run: func() { nav.Open("extensions", extension) }})
				}
				return acts
			},
		})

	case computerTabHealth:
		page.Actions = []kit.Action{
			{Key: "t", Title: w.T("check all"), Main: true, Run: func() { check(nil) }},
			{Key: "m", Title: w.T("check some"), Off: off(len(report.GetChecks()) == 0, w.T("Run every check once first.")), Run: func() {
				options := make([]kit.Option, 0, len(report.GetChecks()))
				for _, one := range report.GetChecks() {
					options = append(options, kit.Option{Value: one.GetName(), Title: one.GetName(), About: kit.OneLine(one.GetDetail())})
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Many(kit.ManyProps{Title: w.T("Checks to run"), Options: options, Action: w.T("Check"), Close: close,
						About: w.T("Select the checks to run."),
						Submit: func(_ context.Context, values []string) error {
							if len(values) == 0 {
								return lang.Errorf("Mark at least one check.")
							}
							check(values)
							return nil
						}})
				})
			}},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(computerSection) }},
		}
		if installOff == "" {
			page.Actions[0].Main = false
			page.Actions = append([]kit.Action{installAct}, page.Actions...)
		}
		if report.GetVerdict() == computerusev1.Verdict_VERDICT_UNAVAILABLE {
			rows := []m.Node{
				kit.Heading(th, cmp.Or(st.GetTitle(), st.GetName(), report.GetDriver()), report.GetProblem()),
				kit.Part(th, w.T("How to fix it"), kit.Items(th, core.ToneWarn, report.GetFixes()...)),
				kit.Buttons("computer-health-act", page.Actions...),
			}
			return kit.Page(page, kit.Scroll("computer-health", rows...))
		}
		empty := kit.EmptyProps{Loading: report == nil && unchecked == "", Problem: unchecked, Title: w.T("No checks"),
			About:  w.T("This driver has no health checks."),
			Action: &kit.Action{Title: w.T("Recheck"), Run: func() { check(nil) }}}
		return kit.Browse(kit.BrowseProps[*computerusev1.Check]{
			Page:   page,
			ID:     "computer-health",
			Items:  report.GetChecks(),
			Choose: strings.Join(words[min(1, len(words)):min(2, len(words))], ""),
			Empty:  empty,
			Row: func(one *computerusev1.Check) kit.Row {
				word, tone := computerCheck(w, one)
				return kit.Row{Key: one.GetName(), Title: one.GetName(), Note: kit.OneLine(one.GetDetail()), Badge: word, Tone: tone,
					Dim: one.GetStatus() == computerusev1.CheckStatus_CHECK_STATUS_SKIP}
			},
			Detail: func(one *computerusev1.Check) m.Node {
				word, tone := computerCheck(w, one)
				facts := []kit.Fact{{Name: w.T("Result"), Value: word, Tone: tone}, {Name: w.T("How to fix it"), Value: one.GetFix()}}
				data := one.GetData()
				for _, key := range slices.Sorted(maps.Keys(data)) {
					facts = append(facts, kit.Fact{Name: key, Value: data[key], Code: true})
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, one.GetName(), one.GetDetail()),
					kit.Facts(facts),
					kit.Part(th, w.T("This run"), computerRun(w, th, report)),
				)
			},
			Actions: func(one *computerusev1.Check) []kit.Action {
				name := one.GetName()
				return []kit.Action{{Key: "enter", Title: w.T("recheck"), Main: true, Run: func() { check([]string{name}) }}}
			},
		})
	}

	// The driver tab reports the selected driver as one sheet.
	builtin := st.GetBuiltin() && st.GetProblem() == ""
	needed := p.GetAccessibility() != computerusev1.PermissionState_PERMISSION_STATE_NOT_NEEDED &&
		p.GetAccessibility() != computerusev1.PermissionState_PERMISSION_STATE_UNSPECIFIED
	updateOff := ""
	switch {
	case len(updatable) == 0 && len(allPrograms) == 1:
		updateOff = w.T("The program is not installed.")
	case len(updatable) == 0:
		updateOff = w.T("No programs are installed.")
	case st.GetCustom():
		updateOff = w.T("Your settings choose this program, so icebath does not update it.")
	}
	grantOff := ""
	switch {
	case !builtin:
		grantOff = w.T("Only the built-in driver asks macOS for permissions.")
	case !needed:
		grantOff = w.T("This host does not use these permissions.")
	case computerGranted(p):
		grantOff = w.T("The driver has both permissions.")
	}
	page.Actions = []kit.Action{
		installAct,
		{Key: "u", Title: w.T("update"), Run: update, Off: updateOff},
		{Key: "p", Title: w.T("ask for permissions"), Run: grant, Off: grantOff},
		{Key: "t", Title: w.T("recheck"), Run: again},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(computerSection) }},
	}
	if !status.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "", Problem: status.Problem}))
	}
	// The tab's sheets share one name column, so their values start in one place.
	facts := computerFacts(w, st)
	sheets := make([][]kit.Fact, 0, len(allPrograms)+2)
	sheets = append(sheets, facts, computerPermissionFacts(w, p))
	for _, prog := range allPrograms {
		sheets = append(sheets, computerProgramFacts(w, prog))
	}
	wide := kit.FactsWidth(sheets...)
	programHeading := w.T("Program")
	if len(allPrograms) > 1 {
		programHeading = w.T("Programs")
	}
	return kit.Page(page, kit.Scroll("computer-driver",
		kit.Heading(th, cmp.Or(st.GetTitle(), st.GetName(), w.T("No driver")), computerHeadline(w, st)),
		kit.FactsWide(facts, wide),
		kit.Part(th, programHeading, computerPrograms(w, th, allPrograms, wide)),
		kit.Part(th, w.T("Background services"), computerDaemons(w, th, st.GetDaemons())),
		kit.Part(th, w.T("Permissions"), computerPermissions(w, th, p, perms.Problem, wide)),
		kit.Part(th, w.T("Checks that did not pass"), computerFound(th, report)),
		kit.Buttons("computer-act", page.Actions...),
	))
})

// computerStream is a PackageService stream of events: what Install, Check and Update return.
type computerStream interface {
	// Receive returns the next event, and io.EOF after the last one
	Receive() (*packagesv1.Event, error)
	// Close ends the stream
	Close() error
}

// computerFollow tells each line a PackageService stream sends, and returns what the run said at its end.
func computerFollow(w *lang.Language, stream computerStream, tell func(string)) (string, error) {
	shown := ""
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return "", lang.Errorf("The run ended before it said how it went.")
		}
		if err != nil {
			return "", err
		}
		switch {
		case event.GetLine() != nil:
			tell(event.GetLine().GetText())
		case event.GetProgress() != nil:
			step := event.GetProgress()
			if said := step.GetProgram() + "\x00" + step.GetStage().String(); step.GetText() != "" && said != shown {
				shown = said
				tell(step.GetText())
			}
		case event.GetStep() != nil:
			step := event.GetStep()
			if step.GetOk() {
				tell(strings.TrimSpace(w.T("%s is done.", step.GetName()) + " " + step.GetDetail()))
			} else {
				tell(strings.TrimSpace(w.T("%s failed.", step.GetName()) + " " + step.GetDetail()))
				if tail := step.GetLogTail(); tail != "" {
					tell(tail)
				}
			}
		case event.GetWarning() != "":
			tell(w.T("Warning: %s", event.GetWarning()))
		case event.GetRefusal() != "":
			tell(event.GetRefusal())
		case event.GetDone() != nil:
			done := event.GetDone()
			if done.GetOk() {
				return done.GetResult(), nil
			}
			why := done.GetError()
			for _, step := range done.GetFailed() {
				why = cmp.Or(why, step.GetDetail())
			}
			return "", errors.New(cmp.Or(why, w.T("The run failed.")))
		}
	}
}

// computerMerge returns full with each check some ran again put in its place, after a run that checked only a few.
func computerMerge(full, some *computerusev1.DoctorResponse) *computerusev1.DoctorResponse {
	if full == nil || some.GetVerdict() == computerusev1.Verdict_VERDICT_UNAVAILABLE {
		return some
	}
	fresh := map[string]*computerusev1.Check{}
	for _, one := range some.GetChecks() {
		fresh[one.GetName()] = one
	}
	checks := make([]*computerusev1.Check, 0, len(full.GetChecks()))
	for _, one := range full.GetChecks() {
		if got, ok := fresh[one.GetName()]; ok {
			one = got
			delete(fresh, one.GetName())
		}
		checks = append(checks, one)
	}
	for _, one := range some.GetChecks() {
		if _, ok := fresh[one.GetName()]; ok {
			checks = append(checks, one)
		}
	}
	return &computerusev1.DoctorResponse{Driver: full.GetDriver(), Verdict: full.GetVerdict(), Reported: full.GetReported(), Checks: checks,
		Problem: full.GetProblem(), Fixes: full.GetFixes(), Platform: full.GetPlatform(), ProgramVersion: full.GetProgramVersion(),
		ReportVersion: full.GetReportVersion(), Program: full.GetProgram(), VersionMismatch: full.GetVersionMismatch(),
		Synthesized: full.GetSynthesized(), SynthesizedReason: full.GetSynthesizedReason(), Environment: full.GetEnvironment()}
}

// computerFailing counts the checks of report that did not pass, which the health tab shows beside its title.
func computerFailing(report *computerusev1.DoctorResponse) int {
	count := 0
	for _, one := range report.GetChecks() {
		switch one.GetStatus() {
		case computerusev1.CheckStatus_CHECK_STATUS_WARN, computerusev1.CheckStatus_CHECK_STATUS_FAIL:
			count++
		}
	}
	return count
}

// computerVerdict says in a few words how the driver fares across its checks, and nothing before they ran.
func computerVerdict(w *lang.Language, report *computerusev1.DoctorResponse) string {
	if report == nil {
		return ""
	}
	switch report.GetVerdict() {
	case computerusev1.Verdict_VERDICT_OK:
		return w.T("working")
	case computerusev1.Verdict_VERDICT_DEGRADED:
		return w.T("partly working")
	case computerusev1.Verdict_VERDICT_FAILED:
		return w.T("not working")
	case computerusev1.Verdict_VERDICT_UNAVAILABLE:
		return w.T("the checks could not run")
	}
	return report.GetReported()
}

// computerCheck returns the word for how one check came out and its tone.
func computerCheck(w *lang.Language, one *computerusev1.Check) (string, core.Tone) {
	switch one.GetStatus() {
	case computerusev1.CheckStatus_CHECK_STATUS_PASS:
		return w.T("passed"), core.ToneGood
	case computerusev1.CheckStatus_CHECK_STATUS_WARN:
		return w.T("warning"), core.ToneWarn
	case computerusev1.CheckStatus_CHECK_STATUS_FAIL:
		return w.T("failed"), core.ToneError
	case computerusev1.CheckStatus_CHECK_STATUS_SKIP:
		return w.T("skipped"), core.ToneInfo
	}
	return one.GetReported(), core.ToneInfo
}

// computerSystem returns the common name of an operating system in Go's spelling.
func computerSystem(platform string) string {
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

// computerGranted reports whether the driver has both macOS permissions.
func computerGranted(p *computerusev1.DriverPermissions) bool {
	return p.GetAccessibility() == computerusev1.PermissionState_PERMISSION_STATE_GRANTED &&
		p.GetScreenRecording() == computerusev1.PermissionState_PERMISSION_STATE_GRANTED
}

// computerHeadline says in one sentence whether the selected driver can be used, and what keeps it from working.
func computerHeadline(w *lang.Language, st *computerusev1.DriverStatus) string {
	switch {
	case st.GetProblem() != "":
		return st.GetProblem()
	case !st.GetBuiltin() && st.GetReady():
		return w.T("The %s extension provides this driver, and it can run.", st.GetExtensionTitle())
	case !st.GetBuiltin():
		return w.T("The %s extension provides this driver, and it cannot run right now.", st.GetExtensionTitle())
	case !st.GetSupported():
		return w.T("Computer use does not work on %s.", computerSystem(st.GetPlatform()))
	case st.GetSandboxed():
		return w.T("This profile's sessions run the driver inside its sandboxed desktop, which brings its own copy.")
	case !st.GetInstalled():
		return w.T("The driver's program is not installed on the host.")
	case st.GetReady():
		return w.T("Ready. The agent can use apps on the host.")
	}
	return w.T("Installed, but not ready yet.")
}

// computerState says in a few words whether the selected driver can be used, for the view's header.
func computerState(w *lang.Language, st *computerusev1.DriverStatus) string {
	switch {
	case st.GetProblem() != "":
		return w.T("cannot be used")
	case !st.GetBuiltin() && st.GetReady():
		return w.T("ready")
	case !st.GetBuiltin():
		return w.T("not ready")
	case !st.GetSupported():
		return w.T("not supported here")
	case st.GetSandboxed():
		return w.T("runs in the sandbox")
	case !st.GetInstalled():
		return w.T("not installed")
	case st.GetReady():
		return w.T("ready")
	}
	return w.T("not ready yet")
}

// computerFacts returns what a user reads first about the selected driver: where it comes from, its program and whether its server
// answers.
func computerFacts(w *lang.Language, st *computerusev1.DriverStatus) []kit.Fact {
	ready, tone := w.T("Yes"), core.ToneGood
	if !st.GetReady() {
		ready, tone = w.T("No"), core.ToneWarn
	}
	from := w.T("Built into icebath")
	if !st.GetBuiltin() {
		from = w.T("The %s extension", cmp.Or(st.GetExtensionTitle(), st.GetExtension()))
	}
	managed := ""
	if st.GetProgram() != "" {
		managed = w.T("icebath")
		if st.GetCustom() {
			managed = w.T("You, in the settings")
		}
	}
	contract, contractTone := "", core.ToneInfo
	if c := st.GetContract(); c != nil {
		contract, contractTone = w.T("Met. It needs version %s or newer.", c.GetMinimum()), core.ToneGood
		if !c.GetMet() {
			contract, contractTone = cmp.Or(c.GetReason(), w.T("Not met")), core.ToneError
		}
	}
	serving, servingTone := computerServing(w, st.GetRunning())
	sandboxed := ""
	if st.GetSandboxed() {
		sandboxed = w.T("Yes. The program facts describe the host, and sessions do not use it.")
	}
	return []kit.Fact{
		{Name: w.T("Ready"), Value: ready, Tone: tone},
		{Name: w.T("Driver"), Value: st.GetName(), Code: true},
		{Name: w.T("From"), Value: from},
		{Name: w.T("System"), Value: computerSystem(st.GetPlatform())},
		{Name: w.T("In the sandbox"), Value: sandboxed},
		{Name: w.T("Program"), Value: st.GetProgram(), Code: true},
		{Name: w.T("Updated by"), Value: managed},
		{Name: w.T("Version"), Value: st.GetVersion()},
		{Name: w.T("Contract"), Value: contract, Tone: contractTone},
		{Name: w.T("Driver server"), Value: serving, Tone: servingTone},
	}
}

// computerServing returns the words for whether a driver server answers, and their tone.
func computerServing(w *lang.Language, state computerusev1.Serving) (string, core.Tone) {
	switch state {
	case computerusev1.Serving_SERVING_UP:
		return w.T("Answers"), core.ToneGood
	case computerusev1.Serving_SERVING_DOWN:
		return w.T("Does not answer"), core.ToneWarn
	case computerusev1.Serving_SERVING_UNKNOWN:
		return w.T("Not known"), core.ToneWarn
	}
	return "", core.ToneInfo
}

// computerPrograms draws every managed program that drives apps: its version, its state and what to do about it, with the names of
// each sheet wide cells wide.
func computerPrograms(w *lang.Language, th m.Theme, programs []*packagesv1.Program, wide int) m.Node {
	if len(programs) == 0 {
		return nil
	}
	rows := make([]m.Node, 0, len(programs))
	for n, prog := range programs {
		rows = append(rows, m.Col(m.Props{Key: cmp.Or(prog.GetName(), strconv.Itoa(n)), Style: m.NewStyle().WPct(100)},
			kit.FactsWide(computerProgramFacts(w, prog), wide), kit.Quiet(th, prog.GetNote())))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)
}

// computerProgramFacts returns the sheet about a managed program: its name, its state and its version.
func computerProgramFacts(w *lang.Language, program *packagesv1.Program) []kit.Fact {
	if program == nil {
		return nil
	}
	state, tone := "", core.ToneInfo
	switch program.GetState() {
	case packagesv1.State_STATE_ABSENT:
		state, tone = w.T("Not installed"), core.ToneWarn
	case packagesv1.State_STATE_CURRENT:
		state, tone = w.T("Installed"), core.ToneGood
	case packagesv1.State_STATE_OUTDATED:
		state, tone = w.T("Installed at another version"), core.ToneWarn
	case packagesv1.State_STATE_BROKEN:
		state, tone = w.T("Broken"), core.ToneError
	case packagesv1.State_STATE_UNSUPPORTED:
		state, tone = cmp.Or(program.GetUnsupported(), w.T("No build for this system")), core.ToneError
	}
	return []kit.Fact{
		{Name: w.T("Name"), Value: cmp.Or(program.GetTitle(), program.GetName()), Code: true},
		{Name: w.T("State"), Value: state, Tone: tone},
		{Name: w.T("Version"), Value: program.GetVersion()},
	}
}

// computerDaemons draws the background services that run a driver server on Linux, and whether each answers.
func computerDaemons(w *lang.Language, th m.Theme, daemons []*computerusev1.Daemon) m.Node {
	marks := make([]computerMark, 0, len(daemons))
	for _, daemon := range daemons {
		where := cmp.Or(daemon.GetSocket(), w.T("the default socket"))
		said, tone := computerServing(w, daemon.GetState())
		text := w.T("%s, a %s at %s: %s on %s", daemon.GetUnit(), daemon.GetKind(), kit.Tilde(daemon.GetPath()), strings.ToLower(said), where)
		if said == "" {
			text = w.T("%s, a %s at %s", daemon.GetUnit(), daemon.GetKind(), kit.Tilde(daemon.GetPath()))
		}
		marks = append(marks, computerMark{text: text, tone: tone})
	}
	return computerMarks(th, marks...)
}

// computerPermissions draws whether the driver has the macOS privacy permissions, and how to get the ones it lacks, with the names
// of its sheet wide cells wide.
func computerPermissions(w *lang.Language, th m.Theme, p *computerusev1.DriverPermissions, problem string, wide int) m.Node {
	if problem != "" {
		return kit.Quiet(th, problem)
	}
	if p.GetAccessibility() == computerusev1.PermissionState_PERMISSION_STATE_NOT_NEEDED {
		return kit.Quiet(th, w.T("The server's system does not use permissions like these, so the driver needs neither."))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.FactsWide(computerPermissionFacts(w, p), wide),
		kit.Quiet(th, p.GetProblem()),
		kit.Items(th, core.ToneWarn, p.GetFixes()...),
	)
}

// computerPermissionFacts returns the sheet about the macOS privacy permissions, and none where the server's system does not use them.
func computerPermissionFacts(w *lang.Language, p *computerusev1.DriverPermissions) []kit.Fact {
	if p.GetAccessibility() == computerusev1.PermissionState_PERMISSION_STATE_NOT_NEEDED {
		return nil
	}
	state := func(s computerusev1.PermissionState) (string, core.Tone) {
		switch s {
		case computerusev1.PermissionState_PERMISSION_STATE_GRANTED:
			return w.T("Granted"), core.ToneGood
		case computerusev1.PermissionState_PERMISSION_STATE_DENIED:
			return w.T("Not granted"), core.ToneError
		case computerusev1.PermissionState_PERMISSION_STATE_UNKNOWN:
			return w.T("Not known"), core.ToneWarn
		}
		return "", core.ToneInfo
	}
	access, accessTone := state(p.GetAccessibility())
	record, recordTone := state(p.GetScreenRecording())
	capture, captureTone := state(p.GetCapture())
	source := make([]string, 0, len(p.GetSource()))
	for _, key := range slices.Sorted(maps.Keys(p.GetSource())) {
		source = append(source, key+" "+p.GetSource()[key])
	}
	return []kit.Fact{
		{Name: w.T("Accessibility"), Value: access, Tone: accessTone},
		{Name: w.T("Screen Recording"), Value: record, Tone: recordTone},
		{Name: w.T("Window capture"), Value: capture, Tone: captureTone},
		{Name: w.T("Granted to"), Value: p.GetApp(), Code: true},
		{Name: w.T("Read from"), Value: strings.Join(source, ", ")},
	}
}

// computerFound draws the checks that did not pass in the last health run, and nothing before one ran.
func computerFound(th m.Theme, report *computerusev1.DoctorResponse) m.Node {
	if report == nil {
		return nil
	}
	if report.GetVerdict() == computerusev1.Verdict_VERDICT_UNAVAILABLE {
		marks := []computerMark{{text: report.GetProblem(), tone: core.ToneError}}
		for _, fix := range report.GetFixes() {
			marks = append(marks, computerMark{text: fix, tone: core.ToneWarn})
		}
		return computerMarks(th, marks...)
	}
	var marks []computerMark
	for _, one := range report.GetChecks() {
		switch one.GetStatus() {
		case computerusev1.CheckStatus_CHECK_STATUS_WARN:
			marks = append(marks, computerMark{text: one.GetName() + ": " + one.GetDetail(), tone: core.ToneWarn})
		case computerusev1.CheckStatus_CHECK_STATUS_FAIL:
			marks = append(marks, computerMark{text: one.GetName() + ": " + one.GetDetail(), tone: core.ToneError})
		}
	}
	return computerMarks(th, marks...)
}

// computerRun draws what a health run ran with: the program, its versions, where it ran and whether the driver gave the report.
func computerRun(w *lang.Language, th m.Theme, report *computerusev1.DoctorResponse) m.Node {
	version := cmp.Or(report.GetProgramVersion(), report.GetReportVersion())
	if report.GetVersionMismatch() {
		version = w.T("%s, and its health report says %s", report.GetProgramVersion(), report.GetReportVersion())
	}
	where := ""
	if env := report.GetEnvironment(); env != nil {
		where = w.T("Inside the icebath server, on the Wayland display %s", env.GetWaylandDisplay())
		if x := env.GetX11Display(); x != "" {
			where += ", " + w.T("with the X11 display %s", x)
		}
		if env.GetNativeWayland() {
			where += ", " + w.T("talking to Wayland directly")
		}
	}
	made := ""
	if report.GetSynthesized() {
		made = cmp.Or(report.GetSynthesizedReason(), w.T("The driver did not give a health report, so icebath built these checks from its other answers."))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)},
		kit.Facts([]kit.Fact{
			{Name: w.T("Driver"), Value: report.GetDriver(), Code: true},
			{Name: w.T("System"), Value: computerSystem(report.GetPlatform())},
			{Name: w.T("Program"), Value: report.GetProgram(), Code: true},
			{Name: w.T("Version"), Value: version},
			{Name: w.T("Ran"), Value: where},
			{Name: w.T("Built by icebath"), Value: made},
		}),
	)
}
