package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// programsView lists the programs icebath installs and runs on this host, the runs that changed them, and read-only checks.
func programsView() View {
	return View{
		Target: "programs", Title: "Programs", About: "Install, check, update and remove the programs icebath manages on this host",
		Group: GroupSystem, Words: "packages install update upgrade pin verify python node uv environment binaries tools on path",
		Render: func(open Open) m.Node { return programsPage(open) },
	}
}

// The programs view's tabs.
const (
	// programsTabList lists the programs
	programsTabList = "programs"
	// programsTabRuns lists the profile's runs
	programsTabRuns = "runs"
	// programsTabChecks holds the questions that change nothing
	programsTabChecks = "checks"
)

// programsStream is the event stream that one PackageService run sends.
type programsStream interface {
	// Receive returns the next event, and io.EOF once the stream ended
	Receive() (*packagesv1.Event, error)
	// Close ends the stream
	Close() error
}

// programsOpen opens one run's stream.
type programsOpen func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error)

// programsChecks are the answers to the questions about the programs that change nothing, as last asked.
type programsChecks struct {
	// updates answers the last look for newer versions of every program, nil before the first
	updates *packagesv1.UpdatesResponse
	// newer is what the looks for newer versions found, by program name, and looked the names they covered
	newer  map[string]*packagesv1.Newer
	looked map[string]bool
	// verified answers the last verification, nil before the first
	verified *packagesv1.VerifyResponse
	// env answers the last ask for every program's environment variables, nil before the first
	env *packagesv1.EnvResponse
	// resolved answers the last ask where command is found, nil before the first
	resolved *packagesv1.ResolveResponse
	command  string
}

// programsScope is the data and helpers that the programs view's tabs use for one draw.
type programsScope struct {
	// app, w, th, nav and run are the window, its words, its theme, the way around it and the way to act on the server
	app *core.App
	w   *lang.Language
	th  m.Theme
	nav kit.Nav
	run kit.Run
	// profile is the profile an "@profile" argument named, empty to mean the window's profile
	profile string
	// listed are the programs, history the runs, and checks the answers to the questions asked last
	listed    kit.Load[*packagesv1.ListResponse]
	history   kit.Load[*packagesv1.HistoryResponse]
	checks    programsChecks
	setChecks func(func(programsChecks) programsChecks)
	// frame returns the view's frame for the tab that shows, with that tab's actions before the actions common to every tab
	frame func(actions ...kit.Action) kit.PageProps
	// choose is the program or the run to choose when a tab opens
	choose string
	// toTab shows another tab
	toTab func(id string)
}

// programsPage draws the profile's managed programs, the runs that changed them and the questions that change nothing, and runs every
// PackageService operation with its progress.
var programsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	profile, words := programsWords(open.Argument)
	verb, rest := "", []string(nil)
	if len(words) > 0 {
		verb, rest = strings.ToLower(words[0]), words[1:]
	}
	tab, setTab := m.UseState(c, programsTabOf(verb, rest))
	checks, setChecks := m.UseUpdater(c, programsChecks{})
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*packagesv1.ListResponse, error) {
		return packagesv1connect.NewPackageServiceClient(conn).List(ctx, &packagesv1.ListRequest{Profile: profile})
	}, nil, profile)
	history := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*packagesv1.HistoryResponse, error) {
		return packagesv1connect.NewPackageServiceClient(conn).History(ctx, &packagesv1.HistoryRequest{Profile: profile})
	}, nil, profile)

	s := programsScope{app: app, w: w, th: th, nav: nav, run: run, profile: profile, listed: listed, history: history, checks: checks,
		setChecks: setChecks, choose: programsChoice(verb, rest), toTab: setTab}
	running := 0
	for _, one := range history.Value.GetRuns() {
		if one.GetRunning() {
			running++
		}
	}
	tabs := []kit.Tab{
		{ID: programsTabList, Title: w.T("Programs"), Count: len(listed.Value.GetPrograms())},
		{ID: programsTabRuns, Title: w.As("noun", "Runs"), Count: running},
		{ID: programsTabChecks, Title: w.T("Checks")},
	}
	note := ""
	if profile != "" && profile != app.Profile() {
		note = w.T("for profile %s", profile)
	}
	s.frame = func(actions ...kit.Action) kit.PageProps {
		common := []kit.Action{
			{Key: "I", Title: w.T("install all"), Run: s.installAll},
			{Key: "T", Title: w.T("check all"), Run: func() { s.checkAsk(nil) }},
			{Key: "U", Title: w.T("update all"), Run: s.updateAll},
			{Key: "C", Title: w.T("clean"), Run: s.clean},
			{Key: "E", Title: w.T("prepare environment"), Run: func() { s.environmentForm(nil) }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("packages") }},
			{Key: "R", Title: w.T("refresh"), Run: s.reread},
		}
		return kit.PageProps{Title: w.T("Programs"), Note: note, Tabs: tabs, Tab: tab, OnTab: setTab, Close: open.Close,
			Busy: run.Busy || (listed.Loading && listed.Ready) || (history.Loading && history.Ready), Actions: append(actions, common...)}
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || (!listed.Ready && listed.Problem == "") || (!history.Ready && history.Problem == "") {
			return nil
		}
		acted.Current = true
		s.act(verb, rest)
		return nil
	}, listed.Ready, listed.Problem, history.Ready, history.Problem)

	switch tab {
	case programsTabRuns:
		return s.runsTab()
	case programsTabChecks:
		return s.checksTab()
	}
	return s.programsTab()
})

// programsTabOf returns the tab a /programs verb with the words after it belongs to.
func programsTabOf(verb string, rest []string) string {
	switch verb {
	case "history", "runs", "log":
		return programsTabRuns
	case "updates", "verify", "resolve", "which":
		return programsTabChecks
	case "env", "variables":
		if len(rest) == 0 {
			return programsTabChecks
		}
	}
	return programsTabList
}

// programsChoice returns the program that a /programs verb and the words after it choose: the first word after a verb that acts on a
// program, the verb itself when it is a program's name, and empty otherwise.
func programsChoice(verb string, rest []string) string {
	switch verb {
	case "", "list", "ls", "history", "runs", "log", "updates", "verify", "resolve", "which", "clean", "environment", "env", "variables":
		return ""
	case "show", "install", "remove", "uninstall", "check", "repair", "update", "upgrade", "pin", "reset":
		if len(rest) > 0 {
			return rest[0]
		}
		return ""
	}
	return verb
}

// reread reloads the programs and run history.
func (s programsScope) reread() {
	s.listed.Reload()
	s.history.Reload()
}

// verbs returns the command line of /programs that runs verb with the words after it, for the profile the view shows.
func (s programsScope) verbs(verb string, words ...string) string {
	line := "/programs "
	if s.profile != "" {
		line += "@" + s.profile + " "
	}
	return strings.TrimSpace(line + strings.Join(append([]string{verb}, words...), " "))
}

// start opens the dialog that follows one run to its end, and reloads the programs and history once it finishes.
func (s programsScope) start(title string, opening programsOpen) {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return programsTask(programsTaskProps{Title: title, Close: close, Ended: s.reread,
			Run: func(ctx context.Context, conn core.Conn, told programsTold) (string, error) {
				return programsFollow(ctx, conn, w, opening, told)
			}})
	})
}

// confirm asks the user whether to go ahead, and calls then when they do.
func (s programsScope) confirm(title, about, action string, danger bool, then func()) {
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: action, Danger: danger, Close: close,
			Run: func(context.Context) error {
				then()
				return nil
			}})
	})
}

// install runs Install: the named programs, or the required programs and the defaults outside without when names is empty, staged for
// target when it is set.
func (s programsScope) install(names, without []string, target string, trust bool) {
	title := s.w.T("Install the required programs and defaults")
	switch {
	case target != "":
		title = s.w.T("Stage %s for %s", s.w.List(names...), target)
	case len(names) > 0:
		title = s.w.T("Install %s", s.w.List(names...))
	}
	s.start(title, func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
		return service.Install(ctx, &packagesv1.InstallRequest{Profile: s.profile, Names: names, Without: without, Target: target, Trust: trust})
	})
}

// check runs Check on the named programs, or on every program when names is empty.
func (s programsScope) check(names []string) {
	title := s.w.T("Check every program")
	if len(names) > 0 {
		title = s.w.T("Check %s", s.w.List(names...))
	}
	s.start(title, func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
		return service.Check(ctx, &packagesv1.CheckRequest{Profile: s.profile, Names: names})
	})
}

// checkAsk asks before it checks the named programs, or every program when names is empty, since a check reinstalls what it finds
// broken, and checks them.
func (s programsScope) checkAsk(names []string) {
	w := s.w
	title := w.T("Check every program?")
	if len(names) > 0 {
		title = w.T("Check %s?", w.List(names...))
	}
	s.confirm(title, w.T("Reinstalls what is broken, outdated or changed since it was installed."), w.T("Check"), false,
		func() { s.check(names) })
}

// update runs Update on the named programs, or on every program when names is empty.
func (s programsScope) update(names []string) {
	title := s.w.T("Update every program")
	if len(names) > 0 {
		title = s.w.T("Update %s", s.w.List(names...))
	}
	s.start(title, func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
		return service.Update(ctx, &packagesv1.UpdateRequest{Profile: s.profile, Names: names})
	})
}

// pinTo runs Pin for name and version, which resets the program to the build's pin when version is empty.
func (s programsScope) pinTo(name, version string) {
	title := s.w.T("Reset %s to the build's pin", name)
	if version != "" {
		title = s.w.T("Pin %s to %s", name, version)
	}
	s.start(title, func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
		return service.Pin(ctx, &packagesv1.PinRequest{Profile: s.profile, Name: name, Version: version})
	})
}

// remove runs Remove on the named programs.
func (s programsScope) remove(names []string) {
	s.start(s.w.T("Remove %s", s.w.List(names...)), func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
		return service.Remove(ctx, &packagesv1.RemoveRequest{Profile: s.profile, Names: names})
	})
}

// installAll asks which defaults to install with the required programs, and installs them.
func (s programsScope) installAll() {
	w := s.w
	var fields []kit.Field
	for _, program := range s.listed.Value.GetPrograms() {
		if !program.GetDefault() || program.GetRemoved() {
			continue
		}
		fields = append(fields, kit.Field{Key: program.GetName(), Label: cmp.Or(program.GetTitle(), program.GetName()), Kind: kit.FieldToggle,
			Value: "true", Help: programsSentence(kit.OneLine(cmp.Or(program.GetAbout(), program.GetFeature())))})
	}
	fields = append(fields, kit.Field{Key: "-trust", Label: w.T("Skip checking programs that are already installed"), Kind: kit.FieldToggle,
		Value: "false", Help: w.T("Trusts the checksums recorded when they were installed instead of reading their files again, which is faster.")})
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Install the required programs"), Action: w.T("Install"), Close: close, Fields: fields,
			About: w.T("Installs every program icebath needs and the defaults you keep on. A default you turn off is left out of this and later installs, until you install it by name."),
			Submit: func(_ context.Context, values map[string]string) error {
				var without []string
				for _, field := range fields {
					if field.Key != "-trust" && values[field.Key] != "true" {
						without = append(without, field.Key)
					}
				}
				s.install(nil, without, "", values["-trust"] == "true")
				return nil
			}})
	})
}

// updateAll asks before it updates every program, since an update moves every profile's pins.
func (s programsScope) updateAll() {
	w := s.w
	s.confirm(w.T("Update every program?"),
		w.T("Pins the newest version of every pinned program for every profile on this host and installs it where already installed, then updates the Python sets, this profile's Python environments and its Node folders."),
		w.T("Update"), false, func() { s.update(nil) })
}

// clean asks before it deletes what no program uses, and runs Clean.
func (s programsScope) clean() {
	w := s.w
	s.confirm(w.T("Delete unused downloads?"),
		w.T("Deletes downloads that no pin keeps, old partial downloads and Python environments that are no longer used. Installed programs stay."),
		w.T("Delete"), true, func() {
			s.start(w.T("Clean the program store"), func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
				return service.Clean(ctx, &packagesv1.CleanRequest{Profile: s.profile})
			})
		})
}

// does runs a verb the server offers for program, asking first when the server gives a question to ask or the verb deletes files.
func (s programsScope) does(program *packagesv1.Program, action *packagesv1.Action) {
	w := s.w
	name, title := program.GetName(), cmp.Or(program.GetTitle(), program.GetName())
	question, about := action.GetConfirm(), programsSentence(action.GetAbout())
	asked := func(label string, then func()) {
		if question == "" {
			then()
			return
		}
		s.confirm(question, about, label, false, then)
	}
	switch action.GetVerb() {
	case "install":
		asked(w.T("Install"), func() { s.install([]string{name}, nil, "", false) })
	case "check":
		asked(w.T("Check"), func() { s.check([]string{name}) })
	case "update":
		asked(w.T("Update"), func() { s.update([]string{name}) })
	case "reset":
		asked(w.T("Reset"), func() { s.pinTo(name, "") })
	case "remove":
		s.confirm(cmp.Or(question, w.T("Remove %s?", title)), programsRemoving(w, program, about), w.T("Remove"), true,
			func() { s.remove([]string{name}) })
	case "pin":
		s.pin(name, title, program.GetPinned(), program.GetBuild(), question)
	case "env":
		s.variables([]string{name}, title)
	default:
		s.nav.Command(s.verbs(action.GetVerb(), name))
	}
}

// programsRemoving says what removing program loses.
func programsRemoving(w *lang.Language, program *packagesv1.Program, about string) string {
	said := cmp.Or(about, w.T("This profile stops using it, and its files are deleted when no other profile uses them."))
	switch {
	case len(program.GetNeededBy()) > 0:
		said += " " + w.T("It stays while %s needs it.", w.List(program.GetNeededBy()...))
	case program.GetShared():
		said += " " + w.T("Another profile uses it, so its files stay.")
	case program.GetKept():
		said += " " + w.T("Its feature downloads the files again when it needs them.")
	}
	return said
}

// programsSentence returns a sentence the server sent without its final period with one.
func programsSentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return text + "."
}

// pin asks for the version to pin name to, and pins it.
func (s programsScope) pin(name, title, pinned, build, question string) {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Pin %s", title), Value: pinned, Hint: build, Action: w.T("Pin"), Close: close,
			About: cmp.Or(question, w.T("Pins the version for every profile on this host, and installs it when the program is installed.")),
			Submit: func(_ context.Context, version string) error {
				version = strings.TrimSpace(version)
				if version == "" {
					return errors.New(w.T("Give the version to pin. Reset goes back to the build's pin."))
				}
				s.pinTo(name, version)
				return nil
			}})
	})
}

// variables shows the environment variables the named programs set, under title.
func (s programsScope) variables(names []string, title string) {
	w, nav := s.w, s.nav
	s.run.Do(w.T("Programs"), func(ctx context.Context, conn core.Conn) error {
		answer, err := packagesv1connect.NewPackageServiceClient(conn).Env(ctx, &packagesv1.EnvRequest{Names: names})
		if err != nil {
			return err
		}
		text := programsEnvText(answer.GetEnv())
		if text == "" {
			text = w.T("These programs do not set environment variables, or are not installed.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Environment variables for %s", title), Text: text, Close: close})
		})
		return nil
	})
}

// programsEnvText writes environment variables as lines of NAME=value, sorted by name.
func programsEnvText(env map[string]string) string {
	names := slices.Sorted(maps.Keys(env))
	lines := make([]string, 0, len(names))
	for _, name := range names {
		lines = append(lines, name+"="+env[name])
	}
	return strings.Join(lines, "\n")
}

// readLog shows the failure log at path, which a run's step gave, under title.
func (s programsScope) readLog(title, path string) {
	w, nav, profile := s.w, s.nav, s.profile
	s.run.Do(w.T("Programs"), func(ctx context.Context, conn core.Conn) error {
		answer, err := packagesv1connect.NewPackageServiceClient(conn).Log(ctx, &packagesv1.LogRequest{Profile: profile, Path: path})
		if err != nil {
			return err
		}
		text := answer.GetText()
		if strings.TrimSpace(text) == "" {
			text = w.T("The log is empty.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: title, Text: text, Failed: true, Close: close})
		})
		return nil
	})
}

// stage asks for the system to stage program for, and stages it.
func (s programsScope) stage(program *packagesv1.Program) {
	w := s.w
	name, title := program.GetName(), cmp.Or(program.GetTitle(), program.GetName())
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Stage %s for another system", title), Action: w.T("Stage"), Close: close,
			About: w.T("Downloads the program and its dependencies for another system without installing them on this host."),
			Fields: []kit.Field{{Key: "target", Label: w.T("System"), Hint: "linux-arm64", Needed: true,
				Help: w.T("The system it runs on, such as linux-x64, linux-arm64-musl, darwin-arm64 or win32-x64.")}},
			Submit: func(_ context.Context, values map[string]string) error {
				s.install([]string{name}, nil, strings.TrimSpace(values["target"]), false)
				return nil
			}})
	})
}

// lastFailure returns the newest failed step in the profile's runs that acted on program and left a log, nil when none did.
func (s programsScope) lastFailure(program *packagesv1.Program) *packagesv1.Step {
	for _, one := range s.history.Value.GetRuns() {
		for _, step := range one.GetSteps() {
			if !step.GetOk() && step.GetLog() != "" && (step.GetName() == program.GetName() || step.GetName() == program.GetTitle()) {
				return step
			}
		}
	}
	return nil
}

// programsTab lists every program, Python set and kept file by feature, and the actions the user can take on the chosen one.
func (s programsScope) programsTab() m.Node {
	w := s.w
	listed := s.listed
	return kit.Browse(kit.BrowseProps[*packagesv1.Program]{
		Page:   s.frame(),
		ID:     "programs",
		Items:  listed.Value.GetPrograms(),
		Choose: s.choose,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No managed programs"),
			About:  w.T("The programs icebath downloads and runs for its features show here once the server lists them."),
			Action: &kit.Action{Title: w.T("refresh"), Run: s.reread}},
		Row: func(program *packagesv1.Program) kit.Row {
			return programsRow(w, program)
		},
		Detail: func(program *packagesv1.Program) m.Node {
			return s.programDetail(program)
		},
		Actions: func(program *packagesv1.Program) []kit.Action {
			return s.programActions(program)
		},
	})
}

// programsRow says how one program reads in the list: its name, its version or what it is, and a badge for a state that needs a look.
func programsRow(w *lang.Language, program *packagesv1.Program) kit.Row {
	row := kit.Row{Key: program.GetName(), Title: cmp.Or(program.GetTitle(), program.GetName()), Group: program.GetFeature(),
		Find: program.GetName() + " " + program.GetAbout(), Tone: programsTone(program)}
	switch {
	case program.GetKept():
		row.Note = cmp.Or(programsSize(w, program.GetSize()), w.T("Kept files"))
	case program.GetVersion() != "":
		row.Note = program.GetVersion()
	case program.GetPython():
		row.Note = w.T("Python set")
	}
	switch program.GetState() {
	case packagesv1.State_STATE_OUTDATED:
		row.Badge = w.T("outdated")
	case packagesv1.State_STATE_BROKEN:
		row.Badge = w.T("broken")
	case packagesv1.State_STATE_UNSUPPORTED:
		row.Badge, row.Dim = w.T("unsupported"), true
	case packagesv1.State_STATE_ABSENT:
		row.Badge, row.Dim = w.T("not installed"), !program.GetUsed()
	case packagesv1.State_STATE_SYSTEM:
		row.Badge = w.T("from the system")
		if program.GetSystem() == "" {
			row.Badge = w.T("not on this host")
		}
	}
	switch {
	case program.GetProvided():
		row.Badge = w.T("provided")
	case program.GetRemoved():
		row.Badge, row.Dim = w.T("removed"), true
	}
	return row
}

// programsTone returns the tone for drawing a program's state. A system copy is healthy, and a missing one needs attention.
func programsTone(program *packagesv1.Program) core.Tone {
	switch program.GetState() {
	case packagesv1.State_STATE_SYSTEM:
		if program.GetSystem() == "" {
			return core.ToneWarn
		}
		return core.ToneGood
	case packagesv1.State_STATE_CURRENT:
		return core.ToneGood
	case packagesv1.State_STATE_OUTDATED:
		return core.ToneWarn
	case packagesv1.State_STATE_BROKEN:
		return core.ToneError
	}
	return core.ToneInfo
}

// programsState says a program's state in words.
func programsState(w *lang.Language, program *packagesv1.Program) string {
	switch program.GetState() {
	case packagesv1.State_STATE_ABSENT:
		return w.T("Not installed")
	case packagesv1.State_STATE_CURRENT:
		if program.GetKept() {
			return w.T("On this host")
		}
		return w.T("Installed at its pin")
	case packagesv1.State_STATE_OUTDATED:
		if program.GetPython() {
			return w.T("Built with older package versions than its pin")
		}
		return w.T("Installed at a different version or download from its pin")
	case packagesv1.State_STATE_BROKEN:
		return w.T("Broken: files it needs are missing, or its program does not run")
	case packagesv1.State_STATE_UNSUPPORTED:
		return w.T("Unsupported on this host")
	case packagesv1.State_STATE_SYSTEM:
		if program.GetSystem() == "" {
			return w.T("Not installed on this host, which requires its own copy")
		}
		return w.T("System-installed copy that icebath does not manage")
	}
	return ""
}

// programDetail says what a program is, its state, what it is for and what the user can do to it.
func (s programsScope) programDetail(program *packagesv1.Program) m.Node {
	w, th := s.w, s.th
	kind := w.T("Program")
	switch {
	case program.GetKept():
		kind = w.T("Files kept for a feature")
	case program.GetPython():
		kind = w.T("Python package set")
	}
	// icebath does not install system-managed copies, so leave the install rule blank.
	installs := ""
	switch {
	case program.GetState() == packagesv1.State_STATE_SYSTEM:
	case program.GetRemoved():
		installs = w.T("A default this profile removed")
	case program.GetDefault():
		installs = w.T("With the required programs")
	case program.GetOptional():
		installs = w.T("On demand or by name")
	}
	used := w.T("Does not use it")
	if program.GetUsed() {
		used = w.T("Uses it")
	}
	facts := []kit.Fact{
		{Name: w.T("Name"), Value: program.GetName(), Code: true},
		{Name: w.T("State"), Value: programsState(w, program), Tone: programsTone(program)},
		{Name: w.T("Found at"), Value: kit.Tilde(program.GetSystem()), Code: true},
		{Name: w.T("Kind"), Value: kind},
		{Name: w.T("Feature"), Value: program.GetFeature()},
		{Name: w.T("Version"), Value: program.GetVersion()},
		{Name: w.As("version", "Pinned"), Value: program.GetPinned()},
		{Name: w.T("Build pin"), Value: off(program.GetBuild() != program.GetPinned(), program.GetBuild())},
		{Name: w.T("Size"), Value: programsSize(w, program.GetSize())},
		{Name: w.T("Installs"), Value: installs},
		{Name: w.T("This profile"), Value: used},
		{Name: w.T("Other profiles"), Value: off(program.GetShared(), w.T("Another profile uses it"))},
		{Name: w.T("Needed by"), Value: w.List(program.GetNeededBy()...)},
		{Name: w.T("Packages"), Value: off(program.GetUpdated(), w.T("Resolved to newer packages than the build pins"))},
		{Name: w.T("Supplied by"), Value: off(program.GetProvided(), w.T("The Nix package that installed icebath"))},
		{Name: w.T("Cannot run here"), Value: program.GetUnsupported(), Tone: core.ToneError},
	}
	if s.checks.looked[program.GetName()] {
		newer := s.checks.newer[program.GetName()]
		switch {
		case newer == nil:
			facts = append(facts, kit.Fact{Name: w.T("Newest"), Value: w.T("No newer version"), Tone: core.ToneGood})
		case newer.GetFailure() != "":
			facts = append(facts, kit.Fact{Name: w.T("Newest"), Value: newer.GetFailure(), Tone: core.ToneError})
		case newer.GetRebuilt():
			facts = append(facts, kit.Fact{Name: w.T("Newest"), Value: w.T("%s, published again with other downloads", newer.GetNewest()), Tone: core.ToneWarn})
		default:
			facts = append(facts, kit.Fact{Name: w.T("Newest"), Value: newer.GetNewest(), Tone: core.ToneWarn})
		}
	}
	var abouts []string
	for _, action := range program.GetActions() {
		if about := programsSentence(action.GetAbout()); about != "" {
			abouts = append(abouts, about)
		}
	}
	var failed m.Node
	if step := s.lastFailure(program); step != nil {
		failed = kit.Part(th, w.T("Last failure"), kit.Items(th, core.ToneError, step.GetDetail()),
			kit.Quiet(th, programsWhen(w, programsAt(step.GetAt()))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(program.GetTitle(), program.GetName()), program.GetAbout()),
		kit.Facts(facts),
		kit.Part(th, w.T("Needs attention"), kit.Items(th, core.ToneWarn, program.GetNote())),
		kit.Part(th, w.T("What you can do"), kit.Items(th, core.ToneInfo, abouts...)),
		failed,
	)
}

// programActions returns what the user can do to program: the verbs the server offers in its order, the first one also on Enter, then
// what the view adds.
func (s programsScope) programActions(program *packagesv1.Program) []kit.Action {
	w := s.w
	var acts []kit.Action
	// The first verb the server offers is the main one, which enter runs too.
	for n, action := range program.GetActions() {
		key, title := programsVerb(w, action.GetVerb())
		one := kit.Action{Key: key, Title: title, Main: n == 0, Danger: action.GetVerb() == "remove", Run: func() { s.does(program, action) }}
		if n == 0 {
			one.Also = []string{"enter"}
		}
		acts = append(acts, one)
	}
	if step := s.lastFailure(program); step != nil {
		title := w.T("Log for %s", cmp.Or(program.GetTitle(), program.GetName()))
		acts = append(acts, kit.Action{Key: "o", Title: w.T("open log"), Run: func() { s.readLog(title, step.GetLog()) }})
	}
	// Unsupported programs, system-managed copies and kept files do not have managed updates.
	if state := program.GetState(); state != packagesv1.State_STATE_UNSUPPORTED && state != packagesv1.State_STATE_SYSTEM && !program.GetKept() {
		acts = append(acts, kit.Action{Title: w.T("look for a newer version"), Run: func() { s.look([]string{program.GetName()}) }})
	}
	if !program.GetPython() && !program.GetKept() {
		acts = append(acts, kit.Action{Title: w.T("stage for another system"), Run: func() { s.stage(program) }})
	}
	if section := program.GetSection(); section != "" {
		acts = append(acts, kit.Action{Title: w.T("feature settings"), Run: func() { s.nav.Setting(section) }})
	}
	return acts
}

// programsVerb returns the key and the title of a /programs verb the server offers for a program. A verb the view does not know has
// no key and keeps the server's word.
func programsVerb(w *lang.Language, verb string) (string, string) {
	switch verb {
	case "install":
		return "i", w.T("install")
	case "check":
		return "t", w.T("check")
	case "update":
		return "u", w.T("update")
	case "pin":
		return "p", w.As("version", "pin")
	case "reset":
		return "b", w.T("reset")
	case "remove":
		return "d", w.T("remove")
	case "env":
		return "v", w.T("show variables")
	}
	return "", verb
}

// programsFollow follows one PackageService run to its end: it tells each line in its tone, the progress, the refusals and the end of
// each failed step's log, and returns how the run ended.
func programsFollow(ctx context.Context, conn core.Conn, w *lang.Language, open programsOpen, told programsTold) (string, error) {
	stream, err := open(ctx, packagesv1connect.NewPackageServiceClient(conn))
	if err != nil {
		return "", err
	}
	defer stream.Close()
	shown := map[string]bool{}
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return "", errors.New(w.T("The run ended before it said how it went. Its record under Runs shows how far it got."))
		}
		if err != nil {
			return "", err
		}
		switch event.GetKind().(type) {
		case *packagesv1.Event_Line:
			told.Line(event.GetLine().GetText(), programsLineInk(event.GetLine().GetTone()))
		case *packagesv1.Event_Progress:
			progress := event.GetProgress()
			share := -1.0
			if progress.GetTotal() > 0 {
				share = float64(progress.GetDone()) / float64(progress.GetTotal())
			}
			told.Progress(progress.GetText(), share)
		case *packagesv1.Event_Step:
			step := event.GetStep()
			if !step.GetOk() {
				shown[step.GetName()] = true
				if tail := strings.TrimSpace(step.GetLogTail()); tail != "" {
					told.Line(tail, programsQuiet)
				}
			}
		case *packagesv1.Event_Refusal:
			told.Line(event.GetRefusal(), programsBad)
		case *packagesv1.Event_Done:
			done := event.GetDone()
			for _, step := range done.GetFailed() {
				if shown[step.GetName()] {
					continue
				}
				told.Line(w.T("%s: %s", step.GetName(), step.GetDetail()), programsBad)
				if tail := strings.TrimSpace(step.GetLogTail()); tail != "" {
					told.Line(tail, programsQuiet)
				}
			}
			if done.GetOk() {
				if result := done.GetResult(); result != "" {
					return w.T("The interpreter is %s.", result), nil
				}
				return "", nil
			}
			return "", errors.New(cmp.Or(done.GetError(), w.T("The run failed. The lines above say why, and its record stays under Runs.")))
		}
	}
}

// programsLineInk returns the ink for drawing one line of a run.
func programsLineInk(tone packagesv1.Tone) programsInk {
	switch tone {
	case packagesv1.Tone_TONE_STEP:
		return programsHead
	case packagesv1.Tone_TONE_GOOD:
		return programsGood
	case packagesv1.Tone_TONE_WARN:
		return programsWarn
	case packagesv1.Tone_TONE_BAD:
		return programsBad
	case packagesv1.Tone_TONE_DETAIL:
		return programsQuiet
	}
	return programsPlain
}
