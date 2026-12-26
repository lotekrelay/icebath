package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	verifyv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/verify/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/verify/v1/verifyv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// verifySteps are the steps a verification runs, in order, by their names in RunRequest.phases.
var verifySteps = []string{"bootstrap", "build", "test", "start"}

// verifyView builds, tests and starts the project in the session's folder, and shows what the last checks found.
func verifyView() View {
	return View{
		Target: "verify", Title: "Verify", About: "Build, test and start the project in this folder, and see what the last check found",
		Group: GroupWorkspace, Words: "build test check start ci recipe evidence",
		Render: func(open Open) m.Node { return verifyPage(open) },
	}
}

// verifyAsked is the argument the view opens with, which uses the same words as the /verify command.
type verifyAsked struct {
	// profile is the profile an "@profile" word chose, or empty to use the window's profile
	profile string
	// status says the user asked only for the last check's evidence
	status bool
	// folder is the project folder the argument gives, or empty to use the session's folder
	folder string
	// request holds the steps and options the argument gives, and runs says the argument asks for a run
	request *verifyv1.RunRequest
	runs    bool
}

// verifyRead reads the argument the view opens with: an optional "@profile", then "status" and a folder, or a folder with the steps
// and options /verify takes.
func verifyRead(argument string) verifyAsked {
	words := diskCleanupWords(argument)
	asked := verifyAsked{request: &verifyv1.RunRequest{}}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) > 0 && strings.EqualFold(words[0], "status") {
		asked.status = true
		if len(words) > 1 {
			asked.folder = words[1]
		}
		return asked
	}
	for n := 0; n < len(words); n++ {
		word := words[n]
		value := ""
		if n+1 < len(words) {
			value = words[n+1]
		}
		switch strings.ToLower(word) {
		case "--detect":
			asked.request.DetectOnly, asked.runs = true, true
		case "--save":
			asked.request.Save, asked.runs = true, true
		case "--skip-start":
			asked.request.SkipStart, asked.runs = true, true
		case "--port":
			if port, err := strconv.Atoi(value); err == nil && port > 0 && port < 65536 {
				asked.request.Port, asked.runs = int32(port), true
			}
			n++
		case "--limit":
			if seconds, err := strconv.ParseFloat(value, 64); err == nil && seconds > 0 {
				asked.request.Timeout, asked.runs = seconds, true
			}
			n++
		case "--wait":
			if seconds, err := strconv.ParseFloat(value, 64); err == nil && seconds > 0 {
				asked.request.ReadyTimeout, asked.runs = seconds, true
			}
			n++
		default:
			step := strings.ToLower(word)
			switch {
			case slices.Contains(verifySteps, step):
				if !slices.Contains(asked.request.Phases, step) {
					asked.request.Phases = append(asked.request.Phases, step)
				}
				asked.runs = true
			case asked.folder == "":
				asked.folder = word
			}
		}
	}
	return asked
}

// verifyQuoted returns a folder as a single word in the view's argument, in quote marks that do not appear in its path.
func verifyQuoted(folder string) string {
	if !strings.Contains(folder, `"`) {
		return `"` + folder + `"`
	}
	return "'" + folder + "'"
}

// verifyStatus says in a sentence what the evidence status of a workspace means.
func verifyStatus(w *lang.Language, status string) (string, core.Tone) {
	switch status {
	case "disabled":
		return w.T("Verification tracking is off for this profile."), core.ToneInfo
	case "not_applicable":
		return w.T("This folder is in no project workspace."), core.ToneInfo
	case "unverified":
		return w.T("Nothing checked this workspace yet."), core.ToneWarn
	case "stale":
		return w.T("Files changed since the last check."), core.ToneWarn
	case "passed":
		return w.T("The last check passed."), core.ToneGood
	case "failed":
		return w.T("The last check failed."), core.ToneError
	}
	return status, core.ToneInfo
}

// verifyTook returns a length in seconds in its shortest form.
func verifyTook(seconds float64) string {
	return kit.Took(time.Duration(seconds * float64(time.Second)))
}

// verifyOutcome says how one command in a run's step ended, and returns its tone.
func verifyOutcome(w *lang.Language, phase *verifyv1.Phase) (string, core.Tone) {
	took := verifyTook(phase.GetSeconds())
	switch {
	case phase.GetOk():
		return w.T("%s passed in %s", phase.GetCommand(), took), core.ToneGood
	case phase.GetTimedOut():
		return w.T("%s ran out of time after %s", phase.GetCommand(), took), core.ToneError
	case phase.ExitCode != nil:
		return w.T("%s failed with exit code %d after %s", phase.GetCommand(), phase.GetExitCode(), took), core.ToneError
	}
	return w.T("%s failed after %s", phase.GetCommand(), took), core.ToneError
}

// verifySummary says in a sentence how a run ended.
func verifySummary(w *lang.Language, report *verifyv1.Report) string {
	if report.GetOk() {
		return w.T("Every step passed.")
	}
	for _, phase := range report.GetPhases() {
		if !phase.GetOk() {
			return w.T("The %s step failed.", phase.GetPhase())
		}
	}
	if ready := report.GetReadiness(); ready != nil && !ready.GetReady() {
		return w.T("The app did not answer at %s.", ready.GetUrl())
	}
	return w.T("The check failed.")
}

// verifyStream runs one verification and tells each progress line, and returns the report it ended with.
func verifyStream(ctx context.Context, conn core.Conn, w *lang.Language, request *verifyv1.RunRequest, tell func(string)) (*verifyv1.Report,
	error) {
	stream, err := verifyv1connect.NewVerifyServiceClient(conn).Run(ctx, request)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var report *verifyv1.Report
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if status := event.GetStatus(); status != "" && tell != nil {
			tell(status)
		}
		if got := event.GetReport(); got != nil {
			report = got
		}
	}
	if report == nil {
		return nil, errors.New(w.T("The server stopped before the check finished."))
	}
	return report, nil
}

// verifyPage draws the session's verification evidence, the recipe a check runs, and the report of the last run made in this window.
// It runs every step or the chosen steps, and saves the recipe.
var verifyPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	asked := verifyRead(open.Argument)
	profile := asked.profile
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	here := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string {
		if s.T != nil && s.T.State().GetDirectory() != "" {
			return s.T.State().GetDirectory()
		}
		return ""
	})
	if here == "" && (link.Reach.Local || link.Reach.Server == "") {
		here = app.Folder
	}
	chosen, setChosen := m.UseState(c, asked.folder)
	last, setLast := m.UseState(c, (*verifyv1.Report)(nil))
	folder := cmp.Or(chosen, here)
	if folder != "" && !filepath.IsAbs(folder) && !strings.HasPrefix(folder, "~") && here != "" {
		folder = filepath.Join(here, folder)
	}

	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*verifyv1.StatusResponse, error) {
		return verifyv1connect.NewVerifyServiceClient(conn).Status(ctx, &verifyv1.StatusRequest{Profile: profile, SessionId: session,
			Cwd: folder})
	}, nil, folder, session, profile)
	recipe := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*verifyv1.Report, error) {
		if folder == "" {
			return nil, nil
		}
		return verifyStream(ctx, conn, w, &verifyv1.RunRequest{Profile: profile, Folder: folder, SessionId: session, DetectOnly: true}, nil)
	}, nil, folder, session, profile)

	start := func(request *verifyv1.RunRequest) {
		request.Profile, request.Folder, request.SessionId = profile, folder, session
		name := filepath.Base(folder)
		nav.Ask(func(close func()) m.Node {
			return workspaceTask(workspaceTaskProps{title: w.T("Verify %s", name), close: close,
				run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					report, err := verifyStream(ctx, conn, w, request, tell)
					status.Reload()
					if err != nil {
						return "", err
					}
					recipe.Reload()
					if request.GetDetectOnly() {
						if saved := report.GetRecipe().GetSaved(); saved != "" {
							return w.T("Saved the recipe to %s.", saved), nil
						}
						return w.T("Detected the recipe without running it."), nil
					}
					setLast(report)
					for _, phase := range report.GetPhases() {
						said, _ := verifyOutcome(w, phase)
						tell(phase.GetPhase() + ": " + said)
					}
					if !report.GetOk() {
						return "", errors.New(verifySummary(w, report))
					}
					return verifySummary(w, report), nil
				}})
		})
	}
	choose := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Verify with options"), Action: w.As("verb", "Verify"), Close: close,
				About: w.T("Each command runs through this session's approvals."),
				Fields: []kit.Field{
					{Key: "bootstrap", Label: w.T("Set up the project"), Kind: kit.FieldToggle, Value: "true"},
					{Key: "build", Label: w.As("verb", "Build"), Kind: kit.FieldToggle, Value: "true"},
					{Key: "test", Label: w.T("Run the tests"), Kind: kit.FieldToggle, Value: "true"},
					{Key: "start", Label: w.T("Start the app and wait for it to answer"), Kind: kit.FieldToggle, Value: "true"},
					{Key: "port", Label: w.T("Port to check"), Hint: w.T("The recipe's port"),
						Help: w.T("The port the started app answers on, from 1 to 65535.")},
					{Key: "limit", Label: w.T("Time limit per command, in seconds"), Hint: w.T("The default limit")},
					{Key: "wait", Label: w.T("Time to wait for the app, in seconds"), Hint: w.T("The default wait")},
					{Key: "save", Label: w.T("Save the recipe to .icebath/environment.json"), Kind: kit.FieldToggle, Value: "false"},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					request := &verifyv1.RunRequest{Save: values["save"] == "true", SkipStart: values["start"] != "true"}
					for _, step := range verifySteps {
						if values[step] == "true" {
							request.Phases = append(request.Phases, step)
						}
					}
					if len(request.GetPhases()) == 0 {
						return errors.New(w.T("Choose at least one step."))
					}
					if text := strings.TrimSpace(values["port"]); text != "" {
						port, err := strconv.Atoi(text)
						if err != nil || port < 1 || port > 65535 {
							return errors.New(w.T("The port is a number from 1 to 65535."))
						}
						request.Port = int32(port)
					}
					for key, field := range map[string]*float64{"limit": &request.Timeout, "wait": &request.ReadyTimeout} {
						if text := strings.TrimSpace(values[key]); text != "" {
							seconds, err := strconv.ParseFloat(text, 64)
							if err != nil || seconds <= 0 {
								return errors.New(w.T("A time is a number of seconds above 0."))
							}
							*field = seconds
						}
					}
					start(request)
					return nil
				},
			})
		})
	}
	pick := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Verify another folder"), Value: folder, Action: w.T("Choose"), Close: close,
				About: w.T("A folder on the server's computer. A relative path starts in the session's folder."),
				Submit: func(_ context.Context, value string) error {
					setChosen(strings.TrimSpace(value))
					return nil
				}})
		})
	}

	// A run the argument asks for starts once, when the view opens.
	m.UseEffect(c, func() m.Cleanup {
		if asked.runs && folder != "" {
			start(asked.request)
		}
		return nil
	}, m.OnMount)

	// When the server cannot work out a folder's recipe, there is nothing to run, and the reason says which file to write.
	none := cmp.Or(off(folder == "", w.T("There is no folder to verify. Choose a folder first.")),
		off(recipe.Problem != "" && !recipe.Loading, recipe.Problem))
	// The recipe part says why a recipe could not be worked out, so the buttons do not say it a second time.
	actions := []kit.Action{
		{Key: "t", Title: w.T("verify"), Main: recipe.Problem == "", Off: none, Run: func() { start(&verifyv1.RunRequest{}) }},
		{Key: "p", Title: w.T("options"), Off: none, Run: choose},
		{Key: "w", Title: w.T("save recipe"), Off: none, Run: func() { start(&verifyv1.RunRequest{DetectOnly: true, Save: true}) }},
		{Key: "f", Title: w.T("folder"), Run: pick},
		{Key: "R", Title: w.T("refresh"), Run: func() { status.Reload(); recipe.Reload() }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.verify") }},
	}
	note := kit.Tilde(folder)
	if profile != "" {
		note = strings.TrimSpace(w.T("Profile %s", profile) + "  " + note)
	}
	page := kit.PageProps{Title: w.As("noun", "Verify"), Note: note, Close: open.Close, Actions: actions,
		Busy: run.Busy || (status.Loading && status.Ready) || (recipe.Loading && recipe.Ready)}
	if !status.Ready && !recipe.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "" && recipe.Problem == "",
			Problem: cmp.Or(status.Problem, recipe.Problem)}))
	}

	parts := []m.Node{}
	said, tone := verifyStatus(w, status.Value.GetStatus())
	if status.Problem != "" {
		said, tone = status.Problem, core.ToneError
	}
	evidence := status.Value.GetEvidence()
	checked := ""
	if at, err := time.Parse(time.RFC3339Nano, evidence.GetCreatedAt()); err == nil {
		checked = w.When(at.Local()) + "  " + kit.Since(w, at)
	}
	result := evidence.GetStatus()
	if evidence != nil && evidence.GetExitCode() != 0 {
		result = w.T("%s with exit code %d", result, evidence.GetExitCode())
	}
	resultTone := core.ToneGood
	if evidence.GetStatus() != "passed" {
		resultTone = core.ToneError
	}
	facts := []kit.Fact{
		{Name: w.T("Workspace"), Value: cmp.Or(status.Value.GetRoot(), recipe.Value.GetRoot()), Code: true},
		{Name: w.T("Last check"), Value: evidence.GetCommand(), Code: true},
		{Name: w.T("Project check"), Value: evidence.GetCanonicalCommand(), Code: true},
		{Name: w.T("Kind"), Value: strings.TrimSpace(evidence.GetKind() + " " + evidence.GetScope())},
		{Name: w.T("Result"), Value: result, Tone: resultTone},
		{Name: w.T("When"), Value: checked},
		{Name: w.T("Ran in"), Value: evidence.GetCwd(), Code: true},
	}
	// The evidence and the recipe share one name column, so their values and the recipe's commands line up.
	width := max(kit.FactsWidth(facts, verifyRecipeFacts(w, recipe.Value.GetRecipe())), verifyStepWidth(w))
	parts = append(parts,
		m.Text(said, m.NewStyle().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord)),
		trajectoryFacts(facts, width),
		kit.Block(th, evidence.GetOutputSummary()),
	)
	if changed := status.Value.GetChangedPaths(); len(changed) > 0 {
		shown := changed[:min(len(changed), 30)]
		lines := append([]string(nil), shown...)
		if len(changed) > len(shown) {
			lines = append(lines, w.T("and %d more", len(changed)-len(shown)))
		}
		parts = append(parts, kit.Part(th, w.T("Changed since the last check"), kit.Items(th, core.ToneWarn, lines...)))
	}
	parts = append(parts, verifyRecipe(th, w, recipe, width))
	if last != nil {
		parts = append(parts, verifyReport(th, w, last))
	}
	// The buttons are the view's own actions, and reading again and the settings stay in the footer.
	parts = append(parts, kit.Buttons("verify-actions", actions[:4]...))
	return kit.Page(page, kit.Scroll("verify-scroll", parts...))
})

// verifyRecipeFacts returns what kind of project a recipe is for, where it comes from and where it was saved, as facts.
func verifyRecipeFacts(w *lang.Language, found *verifyv1.Recipe) []kit.Fact {
	if found == nil {
		return nil
	}
	from := w.T("Detected")
	if found.GetManifest() {
		from = w.T("From .icebath/environment.json")
	}
	return []kit.Fact{
		{Name: w.T("Project"), Value: strings.TrimSpace(found.GetName() + "  " + found.GetKind())},
		{Name: w.T("Recipe"), Value: from},
		{Name: w.T("Saved to"), Value: found.GetSaved(), Code: true},
	}
}

// verifyStepWidth returns how wide the names of a recipe's steps are, in cells.
func verifyStepWidth(w *lang.Language) int {
	width := 0
	for _, name := range []string{w.As("step", "Set up"), w.As("step", "Build"), w.T("Test"), w.As("step", "Start")} {
		width = max(width, m.StringWidth(name))
	}
	return width
}

// verifyRecipe draws the recipe a check runs in the folder: the kind of project, each step's commands, how the started app is checked,
// and why the server chose the recipe. Its names take width cells, the same room the page's other sheets give their names.
func verifyRecipe(th m.Theme, w *lang.Language, recipe kit.Load[*verifyv1.Report], width int) m.Node {
	if recipe.Problem != "" {
		return kit.Part(th, w.T("Recipe"), m.Text(recipe.Problem, m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	found := recipe.Value.GetRecipe()
	if found == nil {
		return nil
	}
	rows := []m.Node{kit.FactsWide(verifyRecipeFacts(w, found), width)}
	steps := []struct {
		name     string
		commands []string
	}{{w.As("step", "Set up"), found.GetBootstrap()}, {w.As("step", "Build"), found.GetBuild()}, {w.T("Test"), found.GetTest()}}
	for _, step := range steps {
		for n, command := range step.commands {
			rows = append(rows, m.Row(m.Props{Key: step.name + strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(2)},
				m.Text(step.name, m.NewStyle().W(width).Fixed().FGColor(th.FGSecondary).NoWrapText()),
				m.Text(kit.Clean(command), m.NewStyle().Flex(1).MinW(0).FGColor(th.FGHighlight).WrapMode(m.WrapChar))))
		}
	}
	if command := found.GetStart(); command != "" {
		ready := w.T("ready when port %d answers at %s", found.GetPort(), cmp.Or(found.GetReadinessPath(), "/"))
		rows = append(rows, m.Row(m.Props{Key: "start", Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text(w.As("step", "Start"), m.NewStyle().W(width).Fixed().FGColor(th.FGSecondary).NoWrapText()),
			m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0)},
				m.Text(kit.Clean(command), m.NewStyle().WPct(100).FGColor(th.FGHighlight).WrapMode(m.WrapChar)),
				m.Text(ready, m.NewStyle().WPct(100).FGColor(th.FGSecondary).WrapMode(m.WrapWord)))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Part(th, w.T("Recipe"), rows...),
		kit.Part(th, w.T("Why this recipe"), kit.Items(th, core.ToneInfo, found.GetEvidence()...)),
	)
}

// verifyReport draws the report of a run made in this window: how each step's commands ended, a failed command's last output lines,
// whether the started app answered, and the approval notes.
func verifyReport(th m.Theme, w *lang.Language, report *verifyv1.Report) m.Node {
	rows := []m.Node{m.Text(verifySummary(w, report), m.NewStyle().FGColor(kit.Tone(th, verifyTone(report.GetOk()))).WrapMode(m.WrapWord))}
	for n, phase := range report.GetPhases() {
		said, tone := verifyOutcome(w, phase)
		row := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, tone),
			m.Text(phase.GetPhase(), m.NewStyle().FGColor(th.FGSecondary).NoWrapText()),
			m.Text(kit.Clean(said), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)))}
		if tail := strings.TrimSpace(phase.GetTail()); tail != "" && !phase.GetOk() {
			row = append(row, kit.Block(th, tail))
		}
		rows = append(rows, m.Col(m.Props{Key: "phase" + strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, row...))
	}
	if ready := report.GetReadiness(); ready != nil {
		took := verifyTook(ready.GetSeconds())
		var said string
		switch {
		case ready.GetReady() && ready.Status != nil:
			said = w.T("The app answered %s with status %d in %s.", ready.GetUrl(), ready.GetStatus(), took)
		case ready.GetReady():
			said = w.T("The app answered %s in %s.", ready.GetUrl(), took)
		default:
			said = strings.TrimSpace(w.T("The app did not answer at %s.", ready.GetUrl()) + " " + ready.GetError())
		}
		rows = append(rows, kit.Items(th, verifyTone(ready.GetReady()), said))
		if tail := strings.TrimSpace(ready.GetTail()); tail != "" && !ready.GetReady() {
			rows = append(rows, kit.Block(th, tail))
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Part(th, w.T("Last run in this window"), rows...),
		kit.Part(th, w.T("Approval notes"), kit.Items(th, core.ToneWarn, report.GetNotes()...)),
	)
}

// verifyTone returns a passed or failed step's tone.
func verifyTone(ok bool) core.Tone {
	if ok {
		return core.ToneGood
	}
	return core.ToneError
}
