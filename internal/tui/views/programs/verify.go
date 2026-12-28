package programs

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1/verifyv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// verifySettings is the settings section for project verification.
const verifySettings = "tools.verify"

// steps are the verification steps in order.
var steps = []string{"bootstrap", "build", "test", "start"}

// stepName returns the label for a verification step.
func stepName(step string) string {
	switch step {
	case "bootstrap":
		return kit.T("Set up")
	case "build":
		return kit.T("Build")
	case "test":
		return kit.T("Test")
	case "start":
		return kit.T("Start")
	}
	return kit.Humanize(step)
}

// sameComputer reports whether the server runs on this computer, so that both have the same folders.
func sameComputer(env *kit.Env) bool {
	return icebath.SameComputer(env.Client.Reach().Server)
}

// workFolder returns the initial working folder. This is the chat session's folder, if any. Otherwise it is the folder where the
// program was started, provided that the server is on the same computer.
func workFolder(env *kit.Env, session kit.Session) string {
	if session.Folder != "" {
		return session.Folder
	}
	if sameComputer(env) {
		return env.Folder
	}
	return ""
}

// located returns the full path to a folder that the user typed. A relative path is resolved against base.
func located(env *kit.Env, base, typed string) string {
	typed = strings.TrimSpace(typed)
	switch {
	case typed == "":
		return base
	case !sameComputer(env) || filepath.IsAbs(typed):
		return typed
	case typed[0] == '~' || base == "":
		return env.ExpandPath(typed)
	}
	return filepath.Join(base, typed)
}

// verifyRequest reads the argument to /verify: a folder, the steps to run and the options for running them.
func verifyRequest(arg string) *verifyv1.RunRequest {
	profile, words := aim(arg)
	request := &verifyv1.RunRequest{Profile: profile}
	for i := 0; i < len(words); i++ {
		word, value, given := strings.Cut(words[i], "=")
		if !strings.HasPrefix(word, "--") {
			word, given = words[i], false
		}
		// next returns an option's value, which follows the option after a space or a "=".
		next := func() string {
			if !given && i+1 < len(words) {
				i++
				value = words[i]
			}
			return value
		}
		switch step := strings.ToLower(word); {
		case step == "status" && i == 0:
		case step == "--detect":
			request.DetectOnly = true
		case step == "--save":
			request.Save = true
		case step == "--skip-start":
			request.SkipStart = true
		case step == "--port":
			port, _ := strconv.ParseInt(next(), 10, 32)
			request.Port = int32(port)
		case step == "--limit":
			request.Timeout, _ = strconv.ParseFloat(next(), 64)
		case step == "--wait":
			request.ReadyTimeout, _ = strconv.ParseFloat(next(), 64)
		case slices.Contains(steps, step):
			request.Phases = append(request.Phases, step)
		case request.GetFolder() == "":
			request.Folder = word
		}
	}
	return request
}

// verify is the project verification view. It shows the last check's results and the actions for running a check.
var verify = component.New(func(c *state.Ctx, arg string) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	client := verifyv1connect.NewVerifyServiceClient(env.Conn())
	asked, setAsked := state.UseStateFunc(c, func() *verifyv1.RunRequest { return verifyRequest(arg) })
	report, setReport := state.UseState[*verifyv1.Report](c, nil)
	folder := located(env, workFolder(env, session), asked.GetFolder())
	// The chat's session only applies to its own profile.
	profile := kit.Or(asked.GetProfile(), session.Profile)
	if asked.GetProfile() != "" && profile != kit.Or(session.Profile, env.Profile()) {
		session.ID = ""
	}
	status := kit.UseQuery(c, func(ctx context.Context) (*verifyv1.StatusResponse, error) {
		if folder == "" && session.ID == "" {
			return nil, nil
		}
		return client.Status(ctx, &verifyv1.StatusRequest{Profile: profile, SessionId: session.ID, Cwd: folder})
	}, folder, session.ID, profile)

	// change edits a copy of the request, because the displayed request must not be modified.
	change := func(edit func(r *verifyv1.RunRequest)) {
		next := proto.Clone(asked).(*verifyv1.RunRequest)
		edit(next)
		setAsked(next)
	}
	run := func(title string, edit func(r *verifyv1.RunRequest)) {
		request := proto.Clone(asked).(*verifyv1.RunRequest)
		request.Profile, request.Folder, request.SessionId, request.DetectOnly = profile, folder, session.ID, false
		if edit != nil {
			edit(request)
		}
		env.Task(kit.Task{Title: title, Done: func(error) { status.Reload() }, Run: func(ctx context.Context, log *kit.Log) error {
			found, err := verifyRun(ctx, client, request, log)
			if found != nil {
				setReport(found)
			}
			return err
		}})
	}
	none := folder == ""
	return kit.Body(kit.BodyProps{
		About: kit.T("Builds, tests and starts the project in a folder on the server's computer. The session's approvals apply to each command."),
		Actions: []kit.Action{
			{Label: kit.T("Verify"), Key: "v", Primary: true, Disabled: none, Do: func() { run(kit.T("Verify the project"), nil) }},
			{Label: kit.T("Show the recipe"), Key: "s", Disabled: none, Do: func() {
				run(kit.T("Project recipe"), func(r *verifyv1.RunRequest) { r.DetectOnly, r.Save = true, false })
			}},
			{Label: kit.T("Save the recipe"), Key: "w", Disabled: none,
				Confirm: kit.T("Write the recipe to .icebath/environment.json in %s? This replaces any existing recipe.", folder),
				Do: func() {
					run(kit.T("Save the recipe"), func(r *verifyv1.RunRequest) { r.DetectOnly, r.Save = true, true })
				}},
			{Label: kit.T("Options"), Key: "o", Do: func() { verifyOptions(env, asked, setAsked) }},
			{Label: kit.T("Folder"), Key: "f", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Project folder"), Label: kit.T("Folder"), Value: folder, Yes: kit.T("Use"),
					Hint: kit.T("A folder on the server's computer."),
					Submit: func(_ context.Context, typed string) error {
						change(func(r *verifyv1.RunRequest) { r.Folder = located(env, folder, typed) })
						setReport(nil)
						return nil
					},
				})
			}},
			{Label: kit.T("Browse"), Key: "b", Hidden: !sameComputer(env), Do: func() {
				env.PickFile(kit.FilePick{Title: kit.T("Project folder"), Folder: true, Start: folder,
					Pick: func(_ context.Context, path string) error {
						change(func(r *verifyv1.RunRequest) { r.Folder = path })
						setReport(nil)
						return nil
					}})
			}},
			{Label: kit.T("Settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, verifySettings) }},
			{Label: kit.T("Reload"), Key: "r", Do: status.Reload},
		},
	},
		profileNote(asked.GetProfile()),
		stepChoice(asked, change),
		kit.Load(status, func(s *verifyv1.StatusResponse) element.Node {
			if none {
				return kit.Empty(kit.T("Choose the project's folder with \"Folder\"."))
			}
			var last element.Node
			if report != nil {
				last = kit.Section(kit.T("This check"), reportNode(env, report))
			}
			return scroll(kit.Facts(append([]kit.Fact{{Label: kit.T("Folder"), Value: folder}}, optionFacts(asked)...)...),
				last, statusNode(s))
		}),
	)
})

// stepChoice shows a checkbox for each step that sets whether the step runs.
func stepChoice(asked *verifyv1.RunRequest, change func(edit func(r *verifyv1.RunRequest))) element.Node {
	runs := func(step string) bool {
		if step == "start" && asked.GetSkipStart() {
			return false
		}
		return len(asked.GetPhases()) == 0 || slices.Contains(asked.GetPhases(), step)
	}
	row := []element.Node{kit.Quiet(kit.T("Steps"))}
	for _, step := range steps {
		row = append(row, component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Key: step, Label: stepName(step), Style: style.Style{FlexShrink: style.Off}},
			Value: state.Bind(runs(step), func(on bool) {
				change(func(r *verifyv1.RunRequest) {
					var next []string
					for _, one := range steps {
						if one == step && on || one != step && runs(one) {
							next = append(next, one)
						}
					}
					// Without a list, the server runs all steps. An empty list therefore also means all steps.
					if len(next) == len(steps) {
						next = nil
					}
					r.Phases, r.SkipStart = next, false
				})
			}),
		}}))
	}
	return component.Row(component.Props{Gap: 3, FlexShrink: style.Off}, row...)
}

// optionFacts lists the options that differ from the server's defaults.
func optionFacts(r *verifyv1.RunRequest) []kit.Fact {
	var facts []kit.Fact
	if r.GetPort() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Port"), Value: strconv.Itoa(int(r.GetPort()))})
	}
	if r.GetTimeout() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Time limit per command"), Value: seconds(r.GetTimeout())})
	}
	if r.GetReadyTimeout() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Wait for the app"), Value: seconds(r.GetReadyTimeout())})
	}
	return append(facts, kit.Fact{Label: kit.T("Saves the recipe"), Value: yes(r.GetSave())})
}

// verifyOptions asks for a check's options.
func verifyOptions(env *kit.Env, asked *verifyv1.RunRequest, set func(*verifyv1.RunRequest)) {
	env.Ask(kit.T("Check options"), kit.FormProps{
		Message: asked, Only: []string{"skip_start", "save", "port", "timeout", "ready_timeout"}, Yes: kit.T("Use"),
		Labels: map[string]string{
			"skip_start": kit.T("Do not start the app"), "save": kit.T("Save the recipe"), "port": kit.T("Port"),
			"timeout": kit.T("Time limit per command in seconds"), "ready_timeout": kit.T("Wait for the app in seconds"),
		},
		Hints: map[string]string{
			"skip_start":    kit.T("Builds and tests the project without starting it."),
			"save":          kit.T("Writes the recipe used for the check to .icebath/environment.json in the project."),
			"port":          kit.T("The port to check for a response from the started app. Leave it empty to use the recipe's port."),
			"timeout":       kit.T("Leave it empty to use the server's limit."),
			"ready_timeout": kit.T("Leave it empty to use the server's limit."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			set(m.(*verifyv1.RunRequest))
			return nil
		},
	})
}

// verifyRun runs a check, logs its progress and returns its report.
func verifyRun(ctx context.Context, client verifyv1connect.VerifyServiceClient, request *verifyv1.RunRequest, log *kit.Log) (*verifyv1.Report, error) {
	stream, err := client.Run(ctx, request)
	if err != nil {
		return nil, err
	}
	var report *verifyv1.Report
	err = kit.Each(stream, func(e *verifyv1.RunEvent) {
		switch kind := e.GetKind().(type) {
		case *verifyv1.RunEvent_Status:
			log.Quiet(clean(kind.Status))
			log.Progress(clean(kind.Status), 0, 0)
		case *verifyv1.RunEvent_Report:
			report = kind.Report
		}
	})
	if err != nil {
		return nil, err
	}
	if report == nil {
		return nil, errors.New(kit.T("The connection ended before the check finished."))
	}
	log.Progress("", 0, 0)
	sayRecipe(log, report.GetRecipe(), request.GetDetectOnly())
	if request.GetDetectOnly() {
		return report, nil
	}
	for _, p := range report.GetPhases() {
		words, tone := phaseEnd(p)
		log.Say(tone, kit.T("%s: %s %s", stepName(p.GetPhase()), clean(p.GetCommand()), words))
		if !p.GetOk() {
			sayTail(log, p.GetTail())
		}
	}
	if ready := report.GetReadiness(); ready != nil {
		words, tone := readyWords(ready)
		log.Say(tone, words)
		if !ready.GetReady() {
			sayTail(log, ready.GetTail())
		}
	}
	for _, note := range report.GetNotes() {
		log.Say(style.Warning, clean(note))
	}
	if !report.GetOk() {
		return report, errors.New(kit.T("The project did not pass the check."))
	}
	log.Say(style.Success, kit.T("The project passed the check."))
	return report, nil
}

// sayTail writes the end of a command's output to a log.
func sayTail(log *kit.Log, tail string) {
	if tail = clean(tail); strings.TrimSpace(tail) == "" {
		return
	}
	for _, line := range strings.Split(tail, "\n") {
		log.Quiet("  " + line)
	}
}

// sayRecipe logs a recipe's name and origin. If all is set, it also logs the recipe's commands.
func sayRecipe(log *kit.Log, r *verifyv1.Recipe, all bool) {
	from := kit.T("detected from the project")
	if r.GetManifest() {
		from = kit.T("from .icebath/environment.json")
	}
	log.Say(style.Primary, kit.T("%s, %s", clean(r.GetName()), from))
	if r.GetSaved() != "" {
		log.Say(style.Success, kit.T("The recipe was saved to %s.", clean(r.GetSaved())))
	}
	if !all {
		return
	}
	for _, f := range recipeFacts(r) {
		log.Line(kit.T("%s: %s", f.Label, strings.ReplaceAll(f.Value, "\n", ", ")))
	}
}

// recipeFacts lists a recipe's commands and the evidence for them.
func recipeFacts(r *verifyv1.Recipe) []kit.Fact {
	var facts []kit.Fact
	add := func(step string, commands ...string) {
		if said := clean(strings.Join(commands, "\n")); said != "" {
			facts = append(facts, kit.Fact{Label: stepName(step), Value: said})
		}
	}
	add("bootstrap", r.GetBootstrap()...)
	add("build", r.GetBuild()...)
	add("test", r.GetTest()...)
	add("start", r.GetStart())
	if r.GetStart() != "" && r.GetPort() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Ready when"),
			Value: kit.T("port %d answers at %s", r.GetPort(), kit.Or(r.GetReadinessPath(), "/"))})
	}
	if len(r.GetEvidence()) > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Detected from"), Value: clean(strings.Join(r.GetEvidence(), "\n"))})
	}
	return facts
}

// phaseEnd describes the result of one of a check's commands.
func phaseEnd(p *verifyv1.Phase) (string, style.Tone) {
	switch {
	case p.GetOk():
		return kit.T("passed in %s", seconds(p.GetSeconds())), style.Success
	case p.GetTimedOut():
		return kit.T("timed out after %s", seconds(p.GetSeconds())), style.Danger
	case p.ExitCode != nil:
		return kit.T("failed with exit code %d", p.GetExitCode()), style.Danger
	}
	return kit.T("failed"), style.Danger
}

// readyWords describes whether the started app answered.
func readyWords(r *verifyv1.Readiness) (string, style.Tone) {
	switch {
	case r.GetReady() && r.Status != nil:
		return kit.T("The app answered at %s with status %d after %s.", r.GetUrl(), r.GetStatus(), seconds(r.GetSeconds())), style.Success
	case r.GetReady():
		return kit.T("The app answered at %s after %s.", r.GetUrl(), seconds(r.GetSeconds())), style.Success
	case r.GetError() != "":
		return kit.T("The app did not answer at %s: %s", r.GetUrl(), clean(r.GetError())), style.Danger
	}
	return kit.T("The app did not answer at %s within %s.", r.GetUrl(), seconds(r.GetSeconds())), style.Danger
}

// reportNode shows a check's report. Pressing Enter on a command shows the end of its output.
func reportNode(env *kit.Env, r *verifyv1.Report) element.Node {
	recipe := r.GetRecipe()
	facts := []kit.Fact{
		{Label: kit.T("Project"), Value: kit.T("%s in %s", clean(recipe.GetName()), clean(r.GetRoot()))},
		{Label: kit.T("Recipe saved to"), Value: clean(recipe.GetSaved())},
	}
	if ready := r.GetReadiness(); ready != nil {
		words, tone := readyWords(ready)
		facts = append(facts, kit.Fact{Label: kit.T("App"), Value: words, Tone: tone})
	}
	for _, note := range r.GetNotes() {
		facts = append(facts, kit.Fact{Label: kit.T("Note"), Value: clean(note), Tone: style.Warning})
	}
	var ran element.Node
	switch phases := r.GetPhases(); {
	case len(phases) > 0:
		ran = kit.Table(kit.TableProps[*verifyv1.Phase]{
			Label: kit.T("Commands"), Items: phases, Rows: 6, NoSort: true,
			Columns: []kit.Column[*verifyv1.Phase]{
				{Title: kit.T("Step"), Width: 9, Text: func(p *verifyv1.Phase) string { return stepName(p.GetPhase()) }},
				{Title: kit.T("Command"), Width: style.Fr(1), Text: func(p *verifyv1.Phase) string { return clean(p.GetCommand()) }},
				{Title: kit.T("Result"), Width: 32, Text: func(p *verifyv1.Phase) string { return first(phaseEnd(p)) },
					Tone: func(p *verifyv1.Phase) style.Tone { return second(phaseEnd(p)) }},
			},
			OnOpen: func(p *verifyv1.Phase) {
				env.Push(clean(p.GetCommand()), kit.Body(kit.BodyProps{}, output(kit.T("Output"), p.GetTail())))
			},
		})
	case r.GetReadiness() == nil:
		facts = append(facts, recipeFacts(recipe)...)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Facts(facts...), ran)
}

// statusNode shows the project's status according to its checks, including checks that the agent ran.
func statusNode(s *verifyv1.StatusResponse) element.Node {
	var said string
	tone := style.Neutral
	switch s.GetStatus() {
	case "disabled":
		said = kit.T("This profile does not track project checks.")
	case "not_applicable":
		said = kit.T("This folder is not in a project.")
	case "unverified":
		said = kit.T("This project has not been checked yet.")
	case "stale":
		said, tone = kit.T("The project has changed since its last check."), style.Warning
	case "passed":
		said, tone = kit.T("The project's last check passed."), style.Success
	case "failed":
		said, tone = kit.T("The project's last check failed."), style.Danger
	default:
		said = kit.Humanize(s.GetStatus())
	}
	facts := []kit.Fact{{Label: kit.T("Project"), Value: clean(s.GetRoot())}}
	var tail element.Node
	if e := s.GetEvidence(); e != nil {
		scope := kit.T("part of the project")
		if e.GetScope() == "full" {
			scope = kit.T("the whole project")
		}
		ended, endTone := kit.T("Passed"), style.Success
		if e.GetStatus() != "passed" {
			ended, endTone = kit.T("Failed with exit code %d", e.GetExitCode()), style.Danger
		}
		when := e.GetCreatedAt()
		if t, err := time.Parse(time.RFC3339Nano, when); err == nil {
			when = kit.When(t.Local())
		}
		facts = append(facts,
			kit.Fact{Label: kit.T("Last check"), Value: clean(e.GetCommand())},
			kit.Fact{Label: kit.T("Kind"), Value: kit.T("%s of %s", kit.Humanize(e.GetKind()), scope)},
			kit.Fact{Label: kit.T("Result"), Value: ended, Tone: endTone},
			kit.Fact{Label: kit.T("When"), Value: when},
			kit.Fact{Label: kit.T("Check folder"), Value: clean(e.GetCwd())},
		)
		if summary := clean(e.GetOutputSummary()); strings.TrimSpace(summary) != "" {
			tail = kit.Section(kit.T("End of the output"), component.Text(summary))
		}
	}
	facts = append(facts, kit.Fact{Label: kit.T("Changed since"), Value: clean(strings.Join(s.GetChangedPaths(), "\n")), Tone: style.Warning})
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Banner(tone, said), kit.Facts(facts...), tail)
}
