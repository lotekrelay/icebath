package tasks

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1/verifyv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// phase is one of the four parts of a recipe.
type phase struct{ key, title, about string }

var phases = []phase{{"bootstrap", "Get ready", "fetches what the project needs"}, {"build", "Build", ""}, {"test", "Test", ""}, {"start", "Start it", "starts the app, waits until it answers, and stops it again"}}

// commandsOf returns what a recipe runs in a phase.
func commandsOf(r *verifyv1.Recipe, key string) []string {
	switch key {
	case "bootstrap":
		return r.GetBootstrap()
	case "build":
		return r.GetBuild()
	case "test":
		return r.GetTest()
	}
	return some(r.GetStart())
}

// checking is a run of a project's commands: which phases in which folder, with what the person said about it.
type checking struct {
	folder, phases, session string
	limit                   time.Duration // The longest one command may take. Zero is what the server says.
}

// usual are the phases that run when nothing is chosen. Starting the app is asked for, since it takes a port and shows on the screen.
const usual = "bootstrap build test"

// step is one thing a run did.
type step struct {
	at   time.Time
	text string
}

// check is how a run stands, or how the last one in a folder ended.
type check struct {
	of      checking
	steps   []step
	report  *verifyv1.Report
	began   time.Time
	ended   time.Time
	outcome link.Outcome
	over    bool
}

// checks are the runs of the page: the one under way, and the last one of each folder.
type checks struct {
	run  link.Doing[checking, check]
	last map[string]check
}

// useChecks is a hook that runs a project's commands to their end, however long the server lets them take. It belongs to the page, so a run
// goes on while the person looks at another project, and its result is there when they come back.
func useChecks(c *state.Ctx) checks {
	drained := link.Drain(
		func(ctx context.Context, conn link.Conn, k checking) (icebath.Stream[verifyv1.RunEvent], error) {
			return verifyv1connect.NewVerifyServiceClient(conn).Run(ctx, &verifyv1.RunRequest{Folder: k.folder, Phases: strings.Fields(k.phases), SkipStart: !strings.Contains(k.phases, "start"),
				SessionId: k.session, Timeout: k.limit.Seconds()})
		},
		func(k checking, now check, message *verifyv1.RunEvent) (check, *link.Outcome) {
			now.of = k
			if text := message.GetStatus(); text != "" {
				now.steps = append(slices.Clone(now.steps), step{time.Now(), text})
			}
			if message.GetReport() == nil {
				return now, nil
			}
			now.report = message.GetReport()
			out := verdict(now.report)
			return now, &out
		})
	run := link.Task(c, link.Job[checking, check]{Name: "Build and test", Inline: true, Run: func(ctx context.Context, w *icebath.Client, k checking, tell func(check)) (link.Outcome, error) {
		tell(check{of: k}) // A run that fails before its first message still belongs to this folder, and not to the one before.
		return drained(ctx, w, k, tell)
	}})
	last := state.UseRef(c, map[string]check{})
	out, over := run.Outcome()
	on, going := run.On()
	if now := run.State(); now.of.folder != "" && (over || going && on == now.of) {
		was := last.Current[now.of.folder]
		if now.began, now.outcome, now.over = run.Began(), out, over; !over || !was.over || !was.began.Equal(now.began) {
			if over {
				now.ended = time.Now()
			}
			last.Current[now.of.folder] = now
		}
	}
	return checks{run, last.Current}
}

// verdict is what a finished run came to. A run that ran nothing passed nothing.
func verdict(r *verifyv1.Report) link.Outcome {
	for _, p := range r.GetPhases() {
		if !p.GetOk() {
			return link.Outcome{Tone: link.Broke, Said: flat(p.GetCommand()) + " " + failed(p) + "."}
		}
	}
	switch ready := r.GetReadiness(); {
	case ready != nil && !ready.GetReady():
		return link.Outcome{Tone: link.Broke, Said: "The app did not answer at " + ready.GetUrl() + ".", Detail: safe(ready.GetError())}
	case !r.GetOk():
		return link.Outcome{Tone: link.Broke, Said: "The server says that it did not pass, and not why."}
	case len(r.GetPhases()) == 0 && ready == nil:
		return link.Outcome{Tone: link.Warned, Said: "There was nothing to run, so nothing was checked."}
	}
	return link.Did("Everything passed.")
}

func failed(p *verifyv1.Phase) string {
	switch {
	case p.GetTimedOut():
		return "ran out of time"
	case p.ExitCode == nil:
		return "did not run to its end"
	}
	return "failed with exit code " + strconv.Itoa(int(p.GetExitCode()))
}

// evidence are the words for how the last check of a folder stands, by the status the server gives.
var evidence = map[string]struct {
	at   ui.State
	word string
}{"passed": {ui.Good, "passed"}, "failed": {ui.Failed, "failed"}, "stale": {ui.Attention, "is out of date, since files changed"}, "unverified": {ui.Off, "never ran"}}

// useRecipe is a hook that reads what the server finds to run in a folder. It runs nothing of it.
func useRecipe(c *state.Ctx, folder string) link.Doing[string, *verifyv1.Recipe] {
	look := link.Task(c, link.Job[string, *verifyv1.Recipe]{Name: "Look for what to run", Inline: true, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, folder string) (icebath.Stream[verifyv1.RunEvent], error) {
			return verifyv1connect.NewVerifyServiceClient(conn).Run(ctx, &verifyv1.RunRequest{Folder: folder, DetectOnly: true})
		},
		func(_ string, _ *verifyv1.Recipe, message *verifyv1.RunEvent) (*verifyv1.Recipe, *link.Outcome) {
			if message.GetReport() == nil {
				return nil, nil
			}
			return message.GetReport().GetRecipe(), &link.Outcome{}
		})})
	state.UseEffect(c, func() state.Cleanup {
		look.Run(folder)
		return look.Cancel
	}, state.On(folder))
	return look
}

type checkProps struct {
	folder string
	checks checks
	words  *lang.Language
}

// checkView is whether a folder builds and passes its tests: what the server found to run, the run under way, and how the last one went.
var checkView = component.New(func(c *state.Ctx, p checkProps) element.Node {
	words, folder := p.words, p.folder
	look := useRecipe(c, folder)
	now, ran := p.checks.last[folder]
	on, going := p.checks.run.On()
	going = going && on.folder == folder
	stood := link.Load(c, func(ctx context.Context, conn link.Conn) (*verifyv1.StatusResponse, error) {
		return verifyv1connect.NewVerifyServiceClient(conn).Status(ctx, &verifyv1.StatusRequest{Cwd: folder})
	}, folder, going)
	tick, again := state.UseState(c, 0)
	state.UseInterval(c, time.Second, func() {
		if going {
			again(tick + 1)
		}
	})

	recipe := look.State()
	if ran && now.report != nil {
		recipe = now.report.GetRecipe()
	}
	var parts []element.Node
	add := func(node element.Node) { parts = append(parts, node) }
	if got, _ := stood.Value(); got != nil && !ran {
		if e, known := evidence[got.GetStatus()]; known {
			said := "The last check " + e.word
			if last := got.GetEvidence(); last != nil {
				said += ": " + flat(last.GetCommand())
				if at, err := time.Parse(time.RFC3339Nano, last.GetCreatedAt()); err == nil {
					said += ", " + words.Ago(time.Since(at))
				}
			}
			add(ui.Status(e.at, said+"."))
		} else if got.GetStatus() == "disabled" {
			add(ui.Quiet("The server keeps no results of checks. Reminders on the Settings tab turns that on.", ui.Prose))
		}
	}
	if stood.Phase() == link.Broken {
		add(ui.Status(ui.Failed, "The last check could not be read. "+link.Sentence(stood.Err())))
	}
	switch {
	case going:
		doing := "Starts"
		if n := len(now.steps); n > 0 && now.of == on && !now.over {
			doing = flat(now.steps[n-1].text)
		}
		add(ui.Status(ui.Working, doing+", for "+words.Span(time.Since(p.checks.run.Began()).Round(time.Second))+"."))
	case ran && now.over:
		at := ui.StateOf(now.outcome.Tone)
		said := now.outcome.Text()
		if errors.Is(now.outcome.Err, context.Canceled) || now.outcome.Tone == link.Note {
			at, said = ui.Attention, "You stopped it, so nothing says whether it passes."
		}
		add(ui.Status(at, said+" It took "+words.Span(now.ended.Sub(now.began).Round(time.Second))+"."))
	}
	if out, over := look.Outcome(); recipe == nil && over && !out.OK() {
		add(ui.Status(ui.Attention, out.Text()))
	} else if recipe == nil {
		add(ui.Status(ui.Working, "Looks for what to run."))
	}
	if recipe != nil {
		from := "found in the folder"
		if recipe.GetManifest() {
			from = "from the project's own list"
		}
		add(ui.Quiet(flat(recipe.GetName())+", "+from, ui.Line))
		for _, ph := range phases {
			for _, command := range commandsOf(recipe, ph.key) {
				add(commandLine(words, ph, command, now, going && now.of == on))
			}
		}
	}
	if ran && !going {
		for _, note := range now.report.GetNotes() {
			add(ui.Quiet(safe(note), ui.Prose))
		}
		for _, ph := range now.report.GetPhases() {
			if tail := strings.TrimRight(ph.GetTail(), "\n"); tail != "" && (!ph.GetOk() || len(now.report.GetPhases()) == 1) {
				add(spaced(section("What "+flat(ph.GetCommand())+" wrote", component.Text(safe(tail)))))
			}
		}
		if tail := strings.TrimRight(now.report.GetReadiness().GetTail(), "\n"); tail != "" {
			add(spaced(section("What the app wrote", component.Text(safe(tail)))))
		}
	}
	return section("Build and test", parts...)
})

// commandLine is a command of the recipe with how it went in the run that shows.
func commandLine(words *lang.Language, ph phase, command string, now check, going bool) element.Node {
	at, how := ui.Plain, ""
	for _, p := range now.report.GetPhases() {
		if p.GetPhase() == ph.key && p.GetCommand() == command {
			at, how = ui.Good, "passed"
			if !p.GetOk() {
				at, how = ui.Failed, failed(p)
			}
			how += " in " + words.Span(time.Duration(p.GetSeconds()*float64(time.Second)).Round(100*time.Millisecond))
		}
	}
	if ready := now.report.GetReadiness(); ready != nil && ph.key == "start" {
		if at, how = ui.Good, "answered at "+ready.GetUrl(); !ready.GetReady() {
			at, how = ui.Failed, "did not answer"
		}
	}
	if going {
		at, how = ui.Off, ""
		for i, s := range now.steps {
			if strings.HasSuffix(s.text, command) {
				if at, how = ui.Working, "runs"; i < len(now.steps)-1 {
					at, how = ui.Good, "done" // A command that fails ends the run, so what is behind it passed.
				}
			}
		}
	}
	var said element.Node
	if how != "" {
		said = ui.Quiet(how)
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(at), ui.Quiet(ph.title, ui.Line, style.Style{Width: 9, FlexShrink: style.Off}), component.Col(component.Props{Style: ui.Fill}, component.Text(flat(command)), said))
}

// wantedCheck is what the person chooses about a run.
type wantedCheck struct {
	ready, build, test, start bool
	minutes, session          string
}

type choosingProps struct {
	folder string
	recipe *verifyv1.Recipe
	run    func(checking)
	shut   func()
}

// chooseCheck asks which phases run, how long a command may take, and where a command that needs approval asks for it.
func chooseCheck(p choosingProps) element.Node {
	return dialog(dialogProps[wantedCheck]{title: "Build and test " + p.folder, about: "The commands run on the server's computer, in this folder.", yes: "Run it", start: wantedCheck{ready: true, build: true, test: true}, shut: p.shut,
		submit: func(_ context.Context, w wantedCheck) error {
			var keys []string
			for i, on := range []bool{w.ready, w.build, w.test, w.start} {
				if on && len(commandsOf(p.recipe, phases[i].key)) > 0 {
					keys = append(keys, phases[i].key)
				}
			}
			if len(keys) == 0 {
				return errors.New("Choose at least one thing to run.")
			}
			limit, err := minutes(w.minutes)
			if err != nil {
				return err
			}
			p.shut()
			p.run(checking{folder: p.folder, phases: strings.Join(keys, " "), session: w.session, limit: limit})
			return nil
		},
		fields: func(w state.Binding[wantedCheck]) element.Node {
			fields := []func(*wantedCheck) *bool{func(w *wantedCheck) *bool { return &w.ready }, func(w *wantedCheck) *bool { return &w.build }, func(w *wantedCheck) *bool { return &w.test }, func(w *wantedCheck) *bool { return &w.start }}
			var parts []element.Node
			for i, ph := range phases {
				if all := commandsOf(p.recipe, ph.key); len(all) > 0 {
					parts = append(parts, flag(ph.title+": "+flat(strings.Join(all, ", ")), ph.about, w.Field(fields[i])))
				}
			}
			return component.Col(component.Props{Gap: 1}, component.Col(component.Props{}, parts...),
				entry{label: "A command may take, in minutes", example: "What the server says", check: func(text string) error { _, err := minutes(text); return err }}.draw(w.Field(func(w *wantedCheck) *string { return &w.minutes })),
				conversation(conversationProps{label: "A risky command asks in", hint: "Without a conversation such a command is refused.", none: "No conversation", value: w.Field(func(w *wantedCheck) *string { return &w.session })}))
		}})
}

// minutes reads a time limit the person typed, where nothing means what the server says.
func minutes(text string) (time.Duration, error) {
	if text = strings.TrimSpace(text); text == "" {
		return 0, nil
	}
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || n <= 0 || n > 24*60 {
		return 0, errors.New("Write a number of minutes, such as 20.")
	}
	return time.Duration(n * float64(time.Minute)), nil
}
