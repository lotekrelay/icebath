package skills

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1/curatorv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the curator view.
const (
	tabTended    = "skills"
	tabRuns      = "runs"
	tabLedger    = "changes"
	tabSnapshots = "snapshots"
)

// curatorPlace is the user's place in the curator view.
type curatorPlace struct {
	Tab     string // Initial tab
	Ref     string // Skill, run, change or snapshot to select first
	Skill   string // Skill to list changes for, or empty for all skills
	Compare bool   // Shows the changes since the snapshot in Ref instead of the tabs
}

// parseCurator reads the /curator argument: a verb with its parameters, or a skill name. A verb that changes something only opens
// the place to make that change.
func parseCurator(arg string) curatorPlace {
	words, _ := split(arg)
	if len(words) == 0 {
		return curatorPlace{Tab: tabTended}
	}
	ref := ""
	if len(words) > 1 {
		ref = words[1]
	}
	switch strings.ToLower(words[0]) {
	case "status", "skills", "run", "preview", "stop", "pause", "resume", "prune", "purge":
		return curatorPlace{Tab: tabTended}
	case "runs", "undo":
		return curatorPlace{Tab: tabRuns, Ref: ref}
	case "changes":
		return curatorPlace{Tab: tabLedger, Skill: ref}
	case "revert":
		return curatorPlace{Tab: tabLedger, Ref: ref}
	case "pin", "unpin", "lock", "unlock", "adopt", "archive", "restore":
		return curatorPlace{Tab: tabTended, Ref: ref}
	case "compare":
		return curatorPlace{Tab: tabSnapshots, Ref: ref, Compare: ref != ""}
	case "snapshots", "drop", "rollback":
		return curatorPlace{Tab: tabSnapshots, Ref: ref}
	case "backup":
		return curatorPlace{Tab: tabSnapshots}
	}
	return curatorPlace{Tab: tabTended, Ref: words[0]}
}

// curating returns a client for the server's curator.
func curating(env *kit.Env) curatorv1connect.CuratorServiceClient {
	return curatorv1connect.NewCuratorServiceClient(env.Conn())
}

// runningEvery is how often the view checks on a run that it did not start.
const runningEvery = 5 * time.Second

// curatorRoot is the curator view.
var curatorRoot = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at := parseCurator(arg)
	compares, setCompares := state.UseState(c, at.Compare)
	now := useAsk(c, func(ctx context.Context) (*curatorv1.StateResponse, error) {
		return curating(env).State(ctx, &curatorv1.StateRequest{})
	})
	useSignals(c)
	s := now.Value
	state.UseInterval(c, runningEvery, func() {
		if s.GetRunning() {
			touch()
		}
	})
	if compares {
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
			{Label: kit.T("Open the curator"), Key: "b", Do: func() { setCompares(false) }},
		}}, comparePage(at.Ref))
	}
	pause := kit.Action{Label: kit.T("Pause"), Key: "p", Run: func(ctx context.Context) error { return paused(ctx, env, true) }}
	if s.GetPaused() {
		pause = kit.Action{Label: kit.T("Resume"), Key: "p", Run: func(ctx context.Context) error { return paused(ctx, env, false) }}
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Tidy up now"), Key: "g", Primary: true, Disabled: s.GetRunning(),
			Confirm: kit.T("Let the curator tidy up the skills now? It archives unused skills, and you can undo the run."),
			Run: func(context.Context) error {
				curate(env, false)
				return nil
			}},
		{Label: kit.T("Preview"), Key: "v", Disabled: s.GetRunning(), Do: func() { curate(env, true) }},
		{Label: kit.T("Stop the run"), Key: "x", Tone: style.Danger, Hidden: !s.GetRunning(), Run: func(ctx context.Context) error {
			return done(env, kit.T("Stop the run"))(curating(env).Stop(ctx, &curatorv1.StopRequest{RequestId: uuid.NewString()}))
		}},
		pause,
		{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "curator") }},
	}}, kit.Load(now, func(r *curatorv1.StateResponse) element.Node {
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			curatorStanding(r),
			kit.Tabs(at.Tab,
				kit.Tab{ID: tabTended, Label: kit.T("Skills"), Badge: count(len(r.GetSkills())),
					Content: tendedTab(tendedProps{state: r, ref: at.Ref})},
				kit.Tab{ID: tabRuns, Label: kit.T("Runs"), Badge: count(len(r.GetHistory())), Content: runsTab(runsProps{state: r, ref: at.Ref})},
				kit.Tab{ID: tabLedger, Label: kit.T("Changes"), Content: ledgerTab(ledgerProps{logged: r.GetLogged(), skill: at.Skill, ref: at.Ref})},
				kit.Tab{ID: tabSnapshots, Label: kit.T("Snapshots"), Content: snapshotsTab(at.Ref)},
			))
	}))
})

// curatorStanding describes the curator's current state in one line.
func curatorStanding(r *curatorv1.StateResponse) element.Node {
	last := kit.T("It has not run yet.")
	if r.GetLastRun() != nil {
		last = kit.T("It ran %s.", kit.Ago(local(r.GetLastRun())))
	}
	switch {
	case r.GetRunning():
		return kit.Banner(style.Primary, kit.T("The curator is tidying up."))
	case !r.GetEnabled():
		return kit.Banner(style.Neutral, kit.T("The curator is off, so it runs only when you start it.")+" "+last)
	case r.GetPaused():
		return kit.Banner(style.Warning, kit.T("The curator is paused.")+" "+last)
	case r.GetNextRun() != nil && local(r.GetNextRun()).After(time.Now()):
		return kit.Banner(style.Success, last+" "+kit.T("The next run is due %s.", when(r.GetNextRun())))
	}
	return kit.Banner(style.Success, last+" "+kit.T("The next run starts when you are away."))
}

// done returns a function that handles the answer to a curator change. It shows the server's message in a toast and refreshes the
// views.
func done(env *kit.Env, title string) func(*curatorv1.ChangeResponse, error) error {
	return func(r *curatorv1.ChangeResponse, err error) error {
		if err != nil {
			return err
		}
		touch()
		env.Notify(style.Success, title, r.GetMessage())
		return nil
	}
}

// paused pauses or resumes the curator's automatic runs.
func paused(ctx context.Context, env *kit.Env, on bool) error {
	return done(env, kit.T("Skill curator"))(curating(env).Pause(ctx, &curatorv1.PauseRequest{Paused: on}))
}

// pinned pins or unpins a skill. The curator does not change a pinned skill.
func pinned(ctx context.Context, env *kit.Env, name string, on bool) error {
	return done(env, name)(curating(env).Pin(ctx, &curatorv1.PinRequest{Name: name, Pinned: on}))
}

// locked locks or unlocks a skill. The agent cannot change a locked skill.
func locked(ctx context.Context, env *kit.Env, name string, on bool) error {
	return done(env, name)(curating(env).Lock(ctx, &curatorv1.LockRequest{Name: name, Locked: on}))
}

// curate runs the curator as a task, or previews a run.
func curate(env *kit.Env, preview bool) {
	title := kit.T("Tidy up the skills")
	if preview {
		title = kit.T("Preview of the cleanup")
	}
	env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		// The run continues on the server after this task stops, so the server is asked to stop it as well.
		ended := context.AfterFunc(ctx, func() {
			env.Go(kit.T("Stop the run"), func(ctx context.Context) error {
				_, err := curating(env).Stop(ctx, &curatorv1.StopRequest{RequestId: uuid.NewString()})
				touch()
				return err
			})
		})
		defer ended()
		log.Progress(kit.T("Checking the skills"), 0, 0)
		stream, err := curating(env).Run(ctx, &curatorv1.RunRequest{Preview: preview, RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		touch()
		var run *curatorv1.Run
		err = kit.Each(stream, func(e *curatorv1.RunEvent) {
			switch kind := e.GetKind().(type) {
			case *curatorv1.RunEvent_Line:
				log.Say(lineTone(kind.Line.GetTone()), kind.Line.GetText())
			case *curatorv1.RunEvent_Status:
				log.Progress(kind.Status, 0, 0)
			case *curatorv1.RunEvent_Done:
				run = kind.Done
			}
		})
		touch()
		switch {
		case err != nil:
			return err
		case run == nil:
			return errCut()
		case run.GetFailure() != "":
			return errors.New(run.GetFailure())
		}
		log.Say(style.Success, run.GetSummary())
		if run.GetWords() != "" {
			log.Line(run.GetWords())
		}
		return nil
	}})
}

// lineTone returns the tone for a line of curator output.
func lineTone(t curatorv1.Tone) style.Tone {
	switch t {
	case curatorv1.Tone_TONE_GOOD:
		return style.Success
	case curatorv1.Tone_TONE_WARN:
		return style.Warning
	case curatorv1.Tone_TONE_BAD:
		return style.Danger
	}
	return style.ToneAuto
}
