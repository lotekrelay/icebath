package views

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// checksTab shows the read-only checks on the programs: newer versions upstream, whether the installed files are intact, the
// environment the programs need outside icebath, and where a command is found.
func (s programsScope) checksTab() m.Node {
	w, th := s.w, s.th
	// The keys match the program list: t checks and v shows variables there too.
	actions := []kit.Action{
		{Key: "l", Title: w.T("look for updates"), Main: true, Run: func() { s.look(nil) }},
		{Key: "t", Title: w.T("verify"), Run: func() { s.verify(false) }},
		{Key: "v", Title: w.T("show variables"), Run: s.envAll},
		{Key: "w", Title: w.T("find a command"), Run: func() { s.resolveForm(s.checks.command, "") }},
	}
	return kit.Page(s.frame(actions...), kit.Scroll("program-checks",
		kit.Heading(th, w.T("Questions that change nothing"),
			w.T("Ask upstream for newer versions, check the installed files against their pins, and see what the programs need to run outside icebath.")),
		s.updatesPart(actions[0]),
		s.verifyPart(actions[1]),
		s.envPart(actions[2]),
		s.resolvePart(actions[3]),
	))
}

// updatesPart shows what the last look for newer versions found, and what an update would change.
func (s programsScope) updatesPart(look kit.Action) m.Node {
	w, th := s.w, s.th
	answer := s.checks.updates
	if answer == nil {
		return kit.Part(th, w.T("Newer versions"), kit.Quiet(th, w.T("Not looked for yet. Looking asks upstream and changes nothing.")),
			kit.Buttons("checks-look", look))
	}
	var newer, failed []string
	for _, one := range answer.GetPrograms() {
		switch {
		case one.GetFailure() != "":
			failed = append(failed, w.T("%s: %s", one.GetName(), one.GetFailure()))
		case one.GetRebuilt():
			newer = append(newer, w.T("%s %s was published again with other downloads", one.GetName(), one.GetPinned()))
		default:
			newer = append(newer, w.T("%s %s to %s", one.GetName(), cmp.Or(one.GetPinned(), w.T("unpinned")), one.GetNewest()))
		}
	}
	changes := len(newer) > 0 || len(answer.GetSets()) > 0 || len(answer.GetEnvironments()) > 0 || len(answer.GetNode()) > 0
	var summary m.Node
	if !changes && len(failed) == 0 {
		summary = kit.Items(th, core.ToneGood, w.T("Every program is at its newest version."))
	}
	var lists []string
	if sets := answer.GetSets(); len(sets) > 0 {
		lists = append(lists, w.T("Python sets an update resolves again or reinstalls: %s.", w.List(sets...)))
	}
	if packages := answer.GetEnvironments(); len(packages) > 0 {
		lists = append(lists, w.T("Python packages in this profile's environments that an update upgrades: %s.", w.List(packages...)))
	}
	if packages := answer.GetNode(); len(packages) > 0 {
		lists = append(lists, w.T("Node packages in this profile's folders that an update upgrades: %s.", w.List(packages...)))
	}
	if held := answer.GetHeld(); len(held) > 0 {
		lists = append(lists, w.T("Held back because they were published too recently: %s.", w.List(held...)))
	}
	buttons := []kit.Action{{Title: w.T("refresh"), Run: look.Run}}
	if changes {
		buttons = append([]kit.Action{{Title: w.T("update all"), Main: true, Run: s.updateAll}}, buttons...)
	}
	return kit.Part(th, w.T("Newer versions"),
		summary,
		kit.Items(th, core.ToneWarn, newer...),
		kit.Items(th, core.ToneError, failed...),
		kit.Items(th, core.ToneInfo, lists...),
		kit.Buttons("checks-updates", buttons...),
	)
}

// verifyPart shows what the last verification found in the installed programs and the shared uv cache.
func (s programsScope) verifyPart(verify kit.Action) m.Node {
	w, th := s.w, s.th
	answer := s.checks.verified
	if answer == nil {
		return kit.Part(th, w.T("Verification"),
			kit.Quiet(th, w.T("Not verified yet. Verifying checks every pinned program against its pin and the checksum recorded when it was installed, and checks the shared uv cache, without changing anything.")),
			kit.Buttons("checks-verify", verify))
	}
	summary := kit.Items(th, core.ToneGood, w.T("Every program and the shared uv cache check out."))
	if !answer.GetOk() {
		summary = kit.Items(th, core.ToneError, w.T("Some programs or the shared uv cache need attention."))
	}
	// The needed programs that are not installed make one line, the optional programs that are not installed make another, and every
	// other finding has its own line with its detail.
	var bad, warn, quiet, needed, optional []string
	fine := 0
	for _, one := range answer.GetPrograms() {
		line := w.T("%s: %s", one.GetName(), programsVerdict(w, one.GetVerdict()))
		if one.GetVersion() != "" {
			line = w.T("%s %s: %s", one.GetName(), one.GetVersion(), programsVerdict(w, one.GetVerdict()))
		}
		if detail := kit.OneLine(one.GetDetail()); detail != "" {
			line += ". " + detail
		}
		line = programsSentence(line)
		switch one.GetVerdict() {
		case packagesv1.Verdict_VERDICT_OK:
			fine++
		case packagesv1.Verdict_VERDICT_BROKEN, packagesv1.Verdict_VERDICT_TAMPERED, packagesv1.Verdict_VERDICT_UNREADABLE:
			bad = append(bad, line)
		case packagesv1.Verdict_VERDICT_ABSENT:
			if one.GetOptional() {
				optional = append(optional, one.GetName())
			} else {
				needed = append(needed, one.GetName())
			}
		case packagesv1.Verdict_VERDICT_OUTDATED:
			if one.GetOptional() {
				quiet = append(quiet, line)
			} else {
				warn = append(warn, line)
			}
		default:
			quiet = append(quiet, line)
		}
	}
	// A check repairs what is broken or outdated, and an install brings what is missing, so each is offered for what it mends.
	repairs := len(bad) + len(warn)
	if len(needed) > 0 {
		warn = append([]string{w.T("Not installed: %s.", w.List(needed...))}, warn...)
	}
	if len(optional) > 0 {
		quiet = append([]string{w.T("Not installed, and installed only when a feature needs them: %s.", w.List(optional...))}, quiet...)
	}
	buttons := []kit.Action{{Title: w.T("verify again"), Run: verify.Run}}
	if len(answer.GetCorrupt()) > 0 {
		buttons = append([]kit.Action{{Title: w.T("repair the cache"), Danger: true, Run: s.repairCache}}, buttons...)
	}
	// The tab's main action is looking for updates, so these buttons stay plain and the accent marks one button on the page.
	if len(needed) > 0 {
		buttons = append([]kit.Action{{Title: w.T("install all"), Run: s.installAll}}, buttons...)
	}
	if repairs > 0 {
		buttons = append([]kit.Action{{Title: w.T("check all"), Run: func() { s.checkAsk(nil) }}}, buttons...)
	}
	return kit.Part(th, w.T("Verification"),
		summary,
		kit.Items(th, core.ToneError, bad...),
		kit.Items(th, core.ToneWarn, warn...),
		kit.Items(th, core.ToneInfo, quiet...),
		kit.Facts([]kit.Fact{
			{Name: w.T("Programs that check out"), Value: programsCount(w, int64(fine))},
			{Name: w.T("uv cache"), Value: kit.Tilde(answer.GetCache()), Code: true},
			{Name: w.T("Corrupt entries"), Value: w.List(answer.GetCorrupt()...), Tone: core.ToneError},
			{Name: w.T("Repaired"), Value: w.List(answer.GetRepaired()...), Tone: core.ToneGood},
			{Name: w.T("Cache problem"), Value: answer.GetCacheError(), Tone: core.ToneError},
		}),
		kit.Buttons("checks-verified", buttons...),
	)
}

// programsVerdict says a verification verdict in words.
func programsVerdict(w *lang.Language, verdict packagesv1.Verdict) string {
	switch verdict {
	case packagesv1.Verdict_VERDICT_OK:
		return w.T("works and matches its pin")
	case packagesv1.Verdict_VERDICT_ABSENT:
		return w.T("not installed")
	case packagesv1.Verdict_VERDICT_OUTDATED:
		return w.T("at a different version or download from its pin")
	case packagesv1.Verdict_VERDICT_BROKEN:
		return w.T("broken")
	case packagesv1.Verdict_VERDICT_TAMPERED:
		return w.T("changed since it was installed")
	case packagesv1.Verdict_VERDICT_UNREADABLE:
		return w.T("its files cannot be read")
	case packagesv1.Verdict_VERDICT_UNSUPPORTED:
		return w.T("unsupported on this host")
	case packagesv1.Verdict_VERDICT_PROVIDED:
		return w.T("supplied by the Nix package that installed icebath")
	case packagesv1.Verdict_VERDICT_SYSTEM:
		return w.T("system-installed copy")
	case packagesv1.Verdict_VERDICT_STAGED:
		return w.T("files verify, but this host's glibc is older than required")
	}
	return w.T("not known")
}

// envPart shows the environment variables every installed pinned program sets, as last read.
func (s programsScope) envPart(read kit.Action) m.Node {
	w, th := s.w, s.th
	answer := s.checks.env
	if answer == nil {
		return kit.Part(th, w.T("Environment variables"),
			kit.Quiet(th, w.T("The variables that the installed programs need to run outside icebath, such as in your own shell.")),
			kit.Buttons("checks-env", read))
	}
	env := answer.GetEnv()
	if len(env) == 0 {
		return kit.Part(th, w.T("Environment variables"), kit.Quiet(th, w.T("The installed programs do not set any environment variables.")),
			kit.Buttons("checks-env", kit.Action{Title: w.T("refresh"), Run: read.Run}))
	}
	facts := make([]kit.Fact, 0, len(env))
	for _, name := range slices.Sorted(maps.Keys(env)) {
		facts = append(facts, kit.Fact{Name: name, Value: env[name], Code: true})
	}
	return kit.Part(th, w.T("Environment variables"), kit.Facts(facts),
		kit.Buttons("checks-env", kit.Action{Title: w.T("refresh"), Run: read.Run}))
}

// resolvePart shows where the command asked last is found for the profile, and every place that was checked.
func (s programsScope) resolvePart(find kit.Action) m.Node {
	w, th := s.w, s.th
	answer := s.checks.resolved
	if answer == nil {
		return kit.Part(th, w.T("Where a command is found"),
			kit.Quiet(th, w.T("Ask where a command resolves for this profile, without installing or starting anything.")),
			kit.Buttons("checks-resolve", find))
	}
	found, tone := programsFound(w, answer.GetFound()), core.ToneGood
	if answer.GetFound() == packagesv1.Found_FOUND_MISSING {
		tone = core.ToneError
	}
	// The places that have the command come first, each with how it was looked up there. The places without it follow in one quiet
	// list, each place once.
	rows := make([]m.Node, 0, len(answer.GetCandidates()))
	var absent []string
	for n, candidate := range answer.GetCandidates() {
		place := kit.Clean(kit.Tilde(candidate.GetValue()))
		if !candidate.GetPresent() {
			if !slices.Contains(absent, place) {
				absent = append(absent, place)
			}
			continue
		}
		mark, about := core.ToneGood, programsSource(w, candidate.GetSource())
		if excluded := candidate.GetExcluded(); excluded != "" {
			mark, about = core.ToneWarn, w.T("%s, %s", about, kit.OneLine(excluded))
		}
		rows = append(rows, m.Row(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, mark),
			m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0)},
				m.Text(place, m.NewStyle().FGColor(th.FG).WrapMode(m.WrapChar)),
				m.Text(about, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
			),
		))
	}
	var places m.Node
	if len(rows) > 0 {
		places = m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
	}
	return kit.Part(th, w.T("Where a command is found"),
		kit.Facts([]kit.Fact{
			{Name: w.T("Command"), Value: s.checks.command, Code: true},
			{Name: w.T("Found"), Value: found, Tone: tone},
			{Name: w.T("Path"), Value: kit.Tilde(answer.GetPath()), Code: true},
		}),
		places,
		kit.Part(th, w.T("Not found in these places"), kit.Items(th, core.ToneInfo, absent...)),
		kit.Buttons("checks-resolved", kit.Action{Title: w.T("find another"), Run: find.Run}),
	)
}

// programsFound says where a command was found, in words.
func programsFound(w *lang.Language, found packagesv1.Found) string {
	switch found {
	case packagesv1.Found_FOUND_EXPLICIT:
		return w.T("At the path given")
	case packagesv1.Found_FOUND_PATH:
		return w.T("On this profile's PATH")
	case packagesv1.Found_FOUND_STORE:
		return w.T("In the program store")
	case packagesv1.Found_FOUND_KNOWN_DIR:
		return w.T("In a folder where tools install outside PATH")
	case packagesv1.Found_FOUND_MISSING:
		return w.T("Nowhere")
	}
	return w.T("Not known")
}

// programsSource says where a place that was checked for a command is: the path as given, the profile's PATH, the program store, or a
// folder where tools install.
func programsSource(w *lang.Language, source string) string {
	switch {
	case source == "explicit":
		return w.T("as given")
	case source == "PATH":
		return w.T("on PATH")
	case source == "store":
		return w.T("in the program store")
	case strings.HasPrefix(source, "known_dir:"):
		return w.As("place", "in %s", kit.Tilde(strings.TrimPrefix(source, "known_dir:")))
	}
	return kit.OneLine(source)
}

// look asks upstream whether the named programs, or every program when names is empty, have newer versions, and keeps the answer.
func (s programsScope) look(names []string) {
	w, app, profile, setChecks := s.w, s.app, s.profile, s.setChecks
	covered := names
	if len(names) == 0 {
		for _, program := range s.listed.Value.GetPrograms() {
			if program.GetPinned() != "" {
				covered = append(covered, program.GetName())
			}
		}
	}
	s.run.Do(w.T("Programs"), func(ctx context.Context, conn core.Conn) error {
		answer, err := packagesv1connect.NewPackageServiceClient(conn).Updates(ctx, &packagesv1.UpdatesRequest{Profile: profile, Names: names})
		if err != nil {
			return err
		}
		setChecks(func(held programsChecks) programsChecks {
			newer, looked := maps.Clone(held.newer), maps.Clone(held.looked)
			if newer == nil || len(names) == 0 {
				newer = map[string]*packagesv1.Newer{}
			}
			if looked == nil || len(names) == 0 {
				looked = map[string]bool{}
			}
			if len(names) == 0 {
				held.updates = answer
			}
			for _, name := range covered {
				looked[name] = true
				delete(newer, name)
			}
			for _, one := range answer.GetPrograms() {
				newer[one.GetName()] = one
				looked[one.GetName()] = true
			}
			held.newer, held.looked = newer, looked
			return held
		})
		if len(names) == 1 {
			name := names[0]
			switch found := programsNewer(answer, name); {
			case found == nil:
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Programs"), Text: w.T("%s is at its newest version.", name), Key: "programs-newer"})
			case found.GetFailure() != "":
				app.Notify(core.Note{Tone: core.ToneError, Title: w.T("Programs"), Text: found.GetFailure(), Key: "programs-newer"})
			default:
				app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Programs"), Text: w.T("%s has a newer version: %s.", name, found.GetNewest()),
					Key: "programs-newer"})
			}
		}
		return nil
	})
}

// programsNewer returns what an answer about newer versions says about name, nil when it says nothing.
func programsNewer(answer *packagesv1.UpdatesResponse, name string) *packagesv1.Newer {
	for _, one := range answer.GetPrograms() {
		if one.GetName() == name {
			return one
		}
	}
	return nil
}

// verify checks every pinned program against its pin and the recorded digest and checks the shared uv cache, deleting its corrupt
// entries when repair is set, and keeps the answer.
func (s programsScope) verify(repair bool) {
	profile, setChecks := s.profile, s.setChecks
	s.run.Do(s.w.T("Programs"), func(ctx context.Context, conn core.Conn) error {
		answer, err := packagesv1connect.NewPackageServiceClient(conn).Verify(ctx, &packagesv1.VerifyRequest{Profile: profile, Repair: repair})
		if err != nil {
			return err
		}
		setChecks(func(held programsChecks) programsChecks {
			held.verified = answer
			return held
		})
		return nil
	})
}

// repairCache asks before it deletes corrupt entries from the shared uv cache, and verifies again with repair.
func (s programsScope) repairCache() {
	w := s.w
	s.confirm(w.T("Repair the shared uv cache?"),
		w.T("Deletes corrupt entries from the uv cache shared by every profile on this host, so they are downloaded again when needed."),
		w.T("Repair"), true, func() { s.verify(true) })
}

// envAll reads the environment variables every installed pinned program sets, and keeps the answer.
func (s programsScope) envAll() {
	setChecks := s.setChecks
	s.run.Do(s.w.T("Programs"), func(ctx context.Context, conn core.Conn) error {
		answer, err := packagesv1connect.NewPackageServiceClient(conn).Env(ctx, &packagesv1.EnvRequest{})
		if err != nil {
			return err
		}
		setChecks(func(held programsChecks) programsChecks {
			held.env = answer
			return held
		})
		return nil
	})
}

// resolve asks where command resolves for the profile, through program when it is set, and keeps the answer.
func (s programsScope) resolve(ctx context.Context, command, program string) error {
	profile, setChecks := s.profile, s.setChecks
	answer, err := core.Call(s.app, func(_ context.Context, conn core.Conn) (*packagesv1.ResolveResponse, error) {
		return packagesv1connect.NewPackageServiceClient(conn).Resolve(ctx, &packagesv1.ResolveRequest{Profile: profile, Command: command,
			Program: program})
	})
	if err != nil {
		return err
	}
	setChecks(func(held programsChecks) programsChecks {
		held.resolved, held.command = answer, command
		return held
	})
	s.toTab(programsTabChecks)
	return nil
}

// resolveForm asks for the command to find, and finds it.
func (s programsScope) resolveForm(command, program string) {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Find a command"), Action: w.T("Find"), Close: close,
			About: w.T("Checks this profile's PATH, the program store and the folders where tools install outside PATH, in that order."),
			Fields: []kit.Field{
				{Key: "command", Label: w.T("Command"), Hint: "git", Value: command, Needed: true, Help: w.T("A command name, or an absolute path.")},
				{Key: "program", Label: w.T("Program"), Value: program, Help: w.T("The managed program that provides it, when its name differs from the command name.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				return s.resolve(ctx, strings.TrimSpace(values["command"]), strings.TrimSpace(values["program"]))
			}})
	})
}

// environmentForm asks what goes into an isolated Python environment for the profile, starting from prefill, and prepares it.
func (s programsScope) environmentForm(prefill map[string]string) {
	w := s.w
	var sets []string
	for _, program := range s.listed.Value.GetPrograms() {
		if program.GetPython() {
			sets = append(sets, program.GetName())
		}
	}
	setsHelp := w.T("Names of Python sets, separated by spaces.")
	if len(sets) > 0 {
		setsHelp = w.T("Names of Python sets, separated by spaces: %s.", w.List(sets...))
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Prepare a Python environment"), Action: w.T("Prepare"), Close: close,
			About: w.T("Prepares an isolated Python environment for this profile, or reuses it when nothing changed, and says where its interpreter is. It installs Python sets and requirements, or a project's locked dependencies."),
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Name"), Hint: "analysis", Value: prefill["name"], Needed: true,
					Help: w.T("Letters, digits, dots, dashes and underscores, starting with a letter or a digit.")},
				{Key: "sets", Label: w.T("Python sets"), Value: prefill["sets"], Help: setsHelp},
				{Key: "requirements", Label: w.T("Requirements"), Hint: "requests>=2", Value: prefill["requirements"],
					Help: w.T("Python requirements, separated by spaces.")},
				{Key: "project", Label: w.T("Project folder"), Value: prefill["project"],
					Help: w.T("A folder on the server host with pyproject.toml and uv.lock, instead of sets and requirements.")},
				{Key: "extras", Label: w.T("Project extras"), Value: prefill["extras"], Help: w.T("Separated by spaces.")},
				{Key: "groups", Label: w.T("Project dependency groups"), Value: prefill["groups"], Help: w.T("Separated by spaces.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				request := &packagesv1.EnvironmentRequest{Profile: s.profile, Name: strings.TrimSpace(values["name"]),
					Sets: strings.Fields(values["sets"]), Requirements: strings.Fields(values["requirements"]),
					Project: strings.TrimSpace(values["project"]), Extras: strings.Fields(values["extras"]), Groups: strings.Fields(values["groups"])}
				s.start(w.T("Python environment %s", request.GetName()),
					func(ctx context.Context, service packagesv1connect.PackageServiceClient) (programsStream, error) {
						return service.Environment(ctx, request)
					})
				return nil
			}})
	})
}

// act does what the /programs verb the view was opened with asks, with the words after it. A verb that changes programs asks first.
func (s programsScope) act(verb string, rest []string) {
	w := s.w
	switch verb {
	case "install":
		names, without, target, trust := programsInstalling(rest)
		title := w.T("Install the required programs and defaults?")
		switch {
		case target != "":
			title = w.T("Stage %s for %s?", w.List(names...), target)
		case len(names) > 0:
			title = w.T("Install %s?", w.List(names...))
		}
		s.confirm(title, w.T("Downloads and installs what is missing, and keeps what is already installed at its pin."), w.T("Install"), false,
			func() { s.install(names, without, target, trust) })
	case "remove", "uninstall":
		if len(rest) > 0 {
			s.confirm(w.T("Remove %s?", w.List(rest...)),
				w.T("This profile stops using them, and their files are deleted when no other profile uses them."), w.T("Remove"), true,
				func() { s.remove(rest) })
		}
	case "check", "repair":
		s.checkAsk(rest)
	case "update", "upgrade":
		if len(rest) == 0 {
			s.updateAll()
			return
		}
		s.confirm(w.T("Update %s?", w.List(rest...)), w.T("Pins the newest version for every profile on this host and installs it."),
			w.T("Update"), false, func() { s.update(rest) })
	case "pin":
		switch {
		case len(rest) >= 2:
			s.confirm(w.T("Pin %s to %s?", rest[0], rest[1]),
				w.T("Pins the version for every profile on this host, and installs it when the program is installed."), w.T("Pin"), false,
				func() { s.pinTo(rest[0], rest[1]) })
		case len(rest) == 1:
			pinned, build := "", ""
			for _, program := range s.listed.Value.GetPrograms() {
				if program.GetName() == rest[0] {
					pinned, build = program.GetPinned(), program.GetBuild()
				}
			}
			s.pin(rest[0], rest[0], pinned, build, "")
		}
	case "reset":
		if len(rest) > 0 {
			s.confirm(w.T("Reset %s to the build's pin?", rest[0]), w.T("Changes the program for every profile on this host."),
				w.T("Reset"), false, func() { s.pinTo(rest[0], "") })
		}
	case "clean":
		s.clean()
	case "updates":
		s.look(rest)
	case "env", "variables":
		if len(rest) > 0 {
			s.variables(rest, w.List(rest...))
			return
		}
		s.envAll()
	case "verify":
		if len(rest) > 0 && strings.EqualFold(rest[0], "repair") {
			s.repairCache()
			return
		}
		s.verify(false)
	case "resolve", "which":
		switch len(rest) {
		case 0:
			s.resolveForm("", "")
		case 1:
			s.findNow(rest[0], "")
		default:
			s.findNow(rest[0], rest[1])
		}
	case "log":
		if len(rest) > 0 {
			s.readLog(w.T("Failure log"), rest[0])
			return
		}
		for _, one := range s.history.Value.GetRuns() {
			for _, step := range one.GetSteps() {
				if !step.GetOk() && step.GetLog() != "" {
					s.readLog(w.T("Log for %s", step.GetName()), step.GetLog())
					return
				}
			}
		}
		s.app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Programs"), Text: w.T("No run in this profile left a failure log."), Key: "programs-log"})
	case "environment":
		s.environmentForm(s.environmentWords(rest))
	}
}

// findNow asks where command resolves through program, and tells the user when that fails.
func (s programsScope) findNow(command, program string) {
	s.run.Do(s.w.T("Programs"), func(ctx context.Context, _ core.Conn) error { return s.resolve(ctx, command, program) })
}

// programsInstalling reads the words after /programs install: the programs, the defaults after without, the system after for, and
// trusted.
func programsInstalling(words []string) (names, without []string, target string, trust bool) {
	into := &names
	for n := 0; n < len(words); n++ {
		switch strings.ToLower(words[n]) {
		case "without":
			into = &without
		case "for":
			if n+1 < len(words) {
				target = words[n+1]
				n++
			}
		case "trusted":
			trust = true
		default:
			*into = append(*into, words[n])
		}
	}
	return names, without, target, trust
}

// environmentWords reads the words after /programs environment into the values of the form that prepares an environment: the name,
// then Python sets and requirements, a project after project, and its extras and groups.
func (s programsScope) environmentWords(words []string) map[string]string {
	values := map[string]string{}
	if len(words) == 0 {
		return values
	}
	values["name"] = words[0]
	known := map[string]bool{}
	for _, program := range s.listed.Value.GetPrograms() {
		if program.GetPython() {
			known[programsSetKey(program.GetName())] = true
		}
	}
	var sets, requirements, extras, groups []string
	into := ""
	for n := 1; n < len(words); n++ {
		word := words[n]
		switch strings.ToLower(word) {
		case "project":
			if n+1 < len(words) {
				values["project"] = words[n+1]
				n++
			}
			into = ""
			continue
		case "extras":
			into = "extras"
			continue
		case "groups":
			into = "groups"
			continue
		}
		switch {
		case into == "extras":
			extras = append(extras, word)
		case into == "groups":
			groups = append(groups, word)
		case known[programsSetKey(word)]:
			sets = append(sets, word)
		default:
			requirements = append(requirements, word)
		}
	}
	values["sets"], values["requirements"] = strings.Join(sets, " "), strings.Join(requirements, " ")
	values["extras"], values["groups"] = strings.Join(extras, " "), strings.Join(groups, " ")
	return values
}

// programsSetKey returns a Python set's name in canonical form, so that different spellings match: lower case, with underscores and
// dots turned into dashes.
func programsSetKey(name string) string {
	return strings.NewReplacer("_", "-", ".", "-").Replace(strings.ToLower(name))
}
