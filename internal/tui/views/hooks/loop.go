package hooks

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// modeFolders shows the editor for a loop's writable folders.
const modeFolders = "folders"

// chatLoopProps are the props for chatLoop.
type chatLoopProps struct {
	kind string // kindLoop or kindHeartbeat
	arg  string // The view's argument
}

// chatLoop shows the loop or the heartbeat for the session in the chat.
var chatLoop = component.New(func(c *state.Ctx, props chatLoopProps) element.Node {
	env := kit.Use(c)
	here := kit.UseSession(c)
	if here.ID == "" {
		about := kit.T("A loop runs a prompt repeatedly in a chat.")
		if props.kind == kindHeartbeat {
			about = kit.T("A heartbeat runs a prompt whenever a chat is idle.")
		}
		return kit.Body(kit.BodyProps{About: about}, kit.Empty(kit.T("This chat has no session yet. Send a message first, or open another chat."),
			kit.Action{Label: kit.T("Loops in every session"), Key: "l", Do: func() { env.Open("loops", "") }}))
	}
	mode, start := parseLoop(props.kind, props.arg)
	// The key resets the page when the chat shows another session.
	return component.Col(component.Props{Key: here.ID, Style: kit.Fill}, loopPage(loopPageProps{
		desk: desk{env: env, profile: here.Profile}, session: here.ID, kind: props.kind, mode: mode, start: start,
	}))
})

// loopDraft is the editor's draft for a loop or a heartbeat. A heartbeat uses only Every, Prompt and Folders.
type loopDraft struct {
	Every, Prompt, Times, Until string
	Later, Forever              bool
	Folders                     string // One per line
}

// loopTimes and loopUntil match the /loop flags that take a value. loopEvery matches the interval at the start of an argument.
var (
	loopTimes = regexp.MustCompile(`(?:^|\s)--times\s+(\S+)`)
	loopUntil = regexp.MustCompile(`(?s)(?:^|\s)--until\s+(.+)$`)
	loopEvery = regexp.MustCompile(`(?i)^(?:every\s+)?(\d+(?:\.\d+)?[a-z][a-z0-9.]*|\d+(?:\.\d+)?\s+(?:seconds?|minutes?|hours?|days?))\s+`)
)

// parseLoop reads the argument to /loop or /heartbeat. The argument is either a verb for the existing loop or heartbeat, or the interval
// and prompt to start with.
func parseLoop(kind, arg string) (mode string, start loopDraft) {
	arg = strings.TrimSpace(arg)
	switch verb, _, _ := strings.Cut(strings.ToLower(arg), " "); verb {
	case "", "status", "pause", "resume", "stop", "remove", "help":
		return modeShow, start
	case "writable":
		return modeFolders, start
	}
	if kind == kindLoop {
		if m := loopUntil.FindStringSubmatchIndex(arg); m != nil {
			start.Until, arg = strings.TrimSpace(arg[m[2]:m[3]]), arg[:m[0]]
		}
		if m := loopTimes.FindStringSubmatchIndex(arg); m != nil {
			start.Times, arg = arg[m[2]:m[3]], arg[:m[0]]+arg[m[1]:]
		}
		var words []string
		for word := range strings.SplitSeq(arg, " ") {
			switch word {
			case "--later":
				start.Later = true
			case "--forever":
				start.Forever = true
			default:
				words = append(words, word)
			}
		}
		arg = strings.TrimSpace(strings.Join(words, " "))
	}
	if m := loopEvery.FindStringSubmatchIndex(arg); m != nil {
		start.Every, arg = arg[m[2]:m[3]], arg[m[1]:]
	}
	start.Prompt = strings.TrimSpace(arg)
	return modeEdit, start
}

// draftOfLoop returns a draft with the current values from a loop or a heartbeat.
func draftOfLoop(l *loopsv1.Loop) loopDraft {
	d := loopDraft{Every: intervalText(l.GetIntervalSeconds()), Prompt: l.GetPrompt(), Until: l.GetUntil(), Folders: joinLines(l.GetWritable())}
	if l.GetKind() == kindLoop {
		// A limit from the settings was not the user's choice, so the draft leaves it out. Running without a limit was the user's choice.
		switch {
		case l.GetTimes() == 0:
			d.Forever = true
		case !l.GetBudget():
			d.Times = numberText(l.GetTimes())
		}
	}
	return d
}

// joinLines joins texts with line breaks.
func joinLines(all []string) string { return strings.Join(all, "\n") }

// loopPageProps are the props for loopPage.
type loopPageProps struct {
	desk
	session string
	kind    string // kindLoop or kindHeartbeat
	mode    string
	start   loopDraft // Initial values for a new loop or heartbeat
	pushed  bool      // The page was opened with Push, so canceling its editor goes back
}

// loopPage shows a session's loop or heartbeat, follows its progress and also shows its editor. If the session does not have a loop or
// a heartbeat yet, the page opens the editor right away.
var loopPage = component.New(func(c *state.Ctx, props loopPageProps) element.Node {
	mode, setMode := state.UseState(c, props.mode)
	start, setStart := state.UseState(c, props.start)
	listed := useLoops(c, props.desk)
	var entry *loopsv1.Loop
	for _, l := range listed.Value.GetLoops() {
		if l.GetSession() == props.session && l.GetKind() == props.kind {
			entry = l
		}
	}
	// The server's text includes the time until the next run, so the page requests it again regularly.
	minute, tick := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	state.UseInterval(c, 30*time.Second, func() { tick(struct{}{}) })
	mark := ""
	if entry != nil {
		mark = kit.JSON(entry)
	}
	status := kit.UseQuery(c, func(ctx context.Context) (*loopsv1.StatusResponse, error) {
		return props.loops().Status(ctx, &loopsv1.LoopRequest{Profile: props.profile, Session: props.session, Kind: props.kind})
	}, props.session, props.kind, mark, minute)
	return kit.Load(status, func(r *loopsv1.StatusResponse) element.Node {
		if entry == nil && len(r.GetLoops()) > 0 && !listed.Loaded {
			entry = r.GetLoops()[0]
		}
		show := func() {
			// The page's initial values are only for its first editor.
			setStart(loopDraft{})
			setMode(modeShow)
		}
		cancel := show
		if props.pushed && props.mode != modeShow {
			cancel = func() { props.env.Back() }
		}
		switch {
		case entry == nil && len(r.GetLoops()) > 0:
			return kit.Loading("")
		case entry == nil:
			return loopEditor(loopEditorProps{desk: props.desk, session: props.session, kind: props.kind, start: start, done: show})
		case mode == modeEdit:
			return loopEditor(loopEditorProps{desk: props.desk, session: props.session, kind: props.kind, start: start, entry: entry,
				done: show, cancel: cancel})
		case mode == modeFolders:
			return loopFolders(loopEditorProps{desk: props.desk, session: props.session, kind: props.kind, entry: entry, done: show, cancel: cancel})
		}
		words, tone := loopState(entry)
		return kit.Body(kit.BodyProps{Group: kindTitle(props.kind), Actions: loopActions(props.desk, entry, setMode, true)}, scroll(
			component.Row(component.Props{Gap: 1}, kit.Strong(kindTitle(props.kind)), kit.Badge(words, tone), kit.Quiet(entry.GetCadence())),
			kit.Section(kit.T("Prompt"), component.Text(entry.GetPrompt())),
			kit.Facts(loopFacts(entry)...),
			kit.Quiet(r.GetMessage()),
		))
	})
})

// loopEditorProps are the props for loopEditor and loopFolders.
type loopEditorProps struct {
	desk
	session string
	kind    string
	start   loopDraft     // Initial values for a new loop or heartbeat
	entry   *loopsv1.Loop // Existing loop or heartbeat, which a save replaces. Nil if the session does not have it yet.
	done    func()        // Called after a save
	cancel  func()        // Called to leave without saving. Nil hides the cancel button.
}

// loopEditor sets a session's loop or heartbeat and replaces the existing loop or heartbeat.
var loopEditor = component.New(func(c *state.Ctx, props loopEditorProps) element.Node {
	was := state.UseMemo(c, func() loopDraft { return draftOfLoop(props.entry) }, state.OnMount)
	start := was
	switch {
	case props.start != loopDraft{}:
		start = props.start
	case props.entry == nil:
		start = loopDraft{}
	}
	draft := state.UseBinding(c, state.Default(start))
	saves := useSaving(c)
	d := draft.Get()
	beat := props.kind == kindHeartbeat
	save := func() {
		saves.run(func(ctx context.Context) error {
			var answer *loopsv1.ChangeResponse
			var err error
			if beat {
				answer, err = props.loops().SetHeartbeat(ctx, &loopsv1.SetHeartbeatRequest{Profile: props.profile, Session: props.session,
					Every: d.Every, Prompt: d.Prompt, Writable: lines(d.Folders), RequestId: uuid.NewString()})
			} else {
				var times int32
				if times, err = whole(kit.T("Number of runs"), d.Times); err != nil {
					return err
				}
				answer, err = props.loops().SetLoop(ctx, &loopsv1.SetLoopRequest{Profile: props.profile, Session: props.session,
					Every: d.Every, Prompt: d.Prompt, Times: times, Until: d.Until, Later: d.Later, Forever: d.Forever,
					Writable: lines(d.Folders), RequestId: uuid.NewString()})
			}
			if err == nil {
				props.env.Notify(style.Success, kindTitle(props.kind), answer.GetMessage())
			}
			return err
		}, props.done)
	}
	f := form[loopDraft]{desk: props.desk, draft: draft}
	about, label := kit.T("A loop runs a prompt repeatedly in this chat."), kit.T("Start the loop")
	every := f.text(kit.T("Every"),
		kit.T("How often it runs, such as 5m or 1.5h. If you leave it empty, the loop sets its own pace and waits longer while nothing changes."),
		"5m", func(d *loopDraft) *string { return &d.Every })
	prompt := f.lines(kit.T("Prompt"), kit.T("Instructions for each run. A slash command works too."), 3,
		func(d *loopDraft) *string { return &d.Prompt })
	var times, until, later, forever, replaces element.Node
	if beat {
		about, label = kit.T("A heartbeat runs a prompt whenever this chat has been idle for a while."), kit.T("Start the heartbeat")
		every = f.text(kit.T("After"), kit.T("How long the chat has to be idle, such as 10m. The minimum is one minute."), "10m",
			func(d *loopDraft) *string { return &d.Every })
	} else {
		times = f.text(kit.T("Number of runs"), kit.T("The loop ends after this many runs. If you leave it empty, it pauses at the limit from the settings."), "",
			func(d *loopDraft) *string { return &d.Times })
		until = f.text(kit.T("Ends when"), kit.T("A condition in plain words. It is checked after each run."), "",
			func(d *loopDraft) *string { return &d.Until })
		later = f.toggle(kit.T("Wait first"), kit.T("The first run starts after one interval instead of right away."),
			func(d *loopDraft) *bool { return &d.Later })
		forever = f.toggle(kit.T("No limit"), kit.T("The loop ignores the limit from the settings and runs until you stop it."),
			func(d *loopDraft) *bool { return &d.Forever })
	}
	if props.entry != nil {
		replaces = kit.Banner(style.Warning, kit.T("Saving starts it over with these values. Its number of runs starts at zero again."))
		label = kit.T("Start over")
	}
	return kit.Body(kit.BodyProps{About: about, Group: kindTitle(props.kind),
		Actions: saves.actions(label, !reflect.DeepEqual(d, was), save, props.cancel)},
		replaces, saves.status(),
		scroll(prompt, every, times, forever, until, later,
			f.folders(kit.T("May write to"), kit.T("Folders that its runs can write to without asking, in addition to the session's folder."),
				func(d *loopDraft) *string { return &d.Folders })))
})

// loopFolders changes the writable folders for a loop or a heartbeat and leaves everything else unchanged.
var loopFolders = component.New(func(c *state.Ctx, props loopEditorProps) element.Node {
	was := state.UseMemo(c, func() loopDraft { return draftOfLoop(props.entry) }, state.OnMount)
	draft := state.UseBinding(c, state.Default(was))
	saves := useSaving(c)
	d := draft.Get()
	save := func() {
		saves.run(func(ctx context.Context) error {
			answer, err := props.loops().SetWritable(ctx, &loopsv1.SetWritableRequest{
				Profile: props.profile, Session: props.session, Kind: props.kind, Writable: lines(d.Folders),
			})
			if err == nil {
				props.env.Notify(style.Success, kindTitle(props.kind), answer.GetMessage())
			}
			return err
		}, props.done)
	}
	f := form[loopDraft]{desk: props.desk, draft: draft}
	return kit.Body(kit.BodyProps{Group: kindTitle(props.kind), Actions: saves.actions(kit.T("Save"), d != was, save, props.cancel),
		About: kit.T("Its runs can write to these folders without asking. The schedule and the number of runs stay the same.")},
		saves.status(),
		scroll(f.folders(kit.T("May write to"), kit.T("Full paths on the server's computer. If you leave it empty, its runs can write to the folders that the profile allows for every run."),
			func(d *loopDraft) *string { return &d.Folders })))
})
