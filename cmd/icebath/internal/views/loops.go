package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	loopsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// loopsView lists the loops and idle heartbeats on the profile's sessions: prompts that wake a session again and again.
func loopsView() View {
	return View{
		Target: "loops", Title: "Loops and heartbeats", About: "Prompts that wake a session on an interval, or whenever it sits idle",
		Group: GroupAutomate, Words: "loop heartbeat repeat wake idle interval recurring",
		Render: func(open Open) m.Node { return loopsPage(open) },
	}
}

// loopsKey returns what tells one loop or heartbeat from every other: its session and its kind.
func loopsKey(loop *loopsv1.Loop) string {
	return loop.GetSession() + "/" + loop.GetKind()
}

// loopsKind says what kind of entry a loop is, in the window's language.
func loopsKind(w *lang.Language, kind string) string {
	if kind == "heartbeat" {
		return w.T("Heartbeat")
	}
	return w.T("Loop")
}

// loopsState says in a word how a loop is doing, and the tone for its mark.
func loopsState(w *lang.Language, loop *loopsv1.Loop) (string, core.Tone) {
	switch {
	case loop.GetRunning():
		return w.T("awake"), core.ToneGood
	case loop.GetState() == "paused":
		return w.T("paused"), core.ToneInfo
	case loop.GetState() == "done":
		return w.T("ended"), core.ToneInfo
	case loop.GetDeferred():
		return w.T("waiting on its goal"), core.ToneWarn
	}
	return cronFrom(w, loop.GetNext()), core.ToneGood
}

// loopsPage draws the loops view: every loop and heartbeat under the session it wakes, what it does and when it wakes next, and the
// controls that set, pause, resume and stop them.
var loopsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	sessions := m.UseStore(c, app.Sessions)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	chosen, setChosen := m.UseState(c, "")
	seq, bump := m.UseUpdater(c, 0)
	ended, hear := cronEnded(c)
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*loopsv1.ListResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowLoops(ctx, &loopsv1.ListRequest{}, each, icebath.FollowOptions{Events: hear}).Stop
	})
	loops := listed.GetLoops()

	choose := ""
	if argument := strings.TrimSpace(open.Argument); argument != "" {
		for _, loop := range loops {
			if choose == "" && (loop.GetSession() == argument || loopsKey(loop) == argument) {
				choose = loopsKey(loop)
			}
		}
	}
	sessionOptions := make([]kit.Option, 0, len(sessions.Rows))
	for _, session := range sessions.Rows {
		sessionOptions = append(sessionOptions, kit.Option{Value: session.GetId(),
			Title: kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), session.GetId())),
			About: kit.Tilde(cmp.Or(session.GetWorkspace(), session.GetDirectory())), Group: kit.Day(w, kit.At(session.GetUpdated()))})
	}
	edit := func(loop *loopsv1.Loop) {
		kind, session := "loop", shown
		values := map[string]string{"times": "", "forever": "false", "later": "false", "until": "", "every": "", "prompt": "", "writable": ""}
		if loop != nil {
			kind, session = loop.GetKind(), loop.GetSession()
			values["every"] = cronLength(int64(loop.GetIntervalSeconds()))
			values["prompt"], values["until"], values["writable"] = loop.GetPrompt(), loop.GetUntil(), strings.Join(loop.GetWritable(), ", ")
			switch {
			case loop.GetTimes() == 0:
				values["forever"] = "true"
			case !loop.GetBudget():
				values["times"] = strconv.Itoa(int(loop.GetTimes()))
			}
		}
		isLoop := func(values map[string]string) bool { return values["kind"] == "loop" }
		isBeat := func(values map[string]string) bool { return values["kind"] == "heartbeat" }
		fields := []cronField{
			{Field: kit.Field{Key: "kind", Label: w.T("Kind"), Kind: kit.FieldChoice, Value: kind, Options: []kit.Option{
				{Value: "loop", Title: w.T("Loop"), About: w.T("Wakes the session on an interval, or at a pace the agent sets")},
				{Value: "heartbeat", Title: w.T("Heartbeat"), About: w.T("Wakes the session whenever it sits idle for a while")},
			}}},
			{Field: kit.Field{Key: "session", Label: w.T("Session"), Kind: kit.FieldChoice, Value: session, Options: sessionOptions, Needed: true,
				Hint: w.T("Pick a session")}, Custom: true},
			{Field: kit.Field{Key: "every", Label: w.T("Every"), Value: values["every"], Hint: "10m",
				Help: w.T("Leave it blank to let the agent set the pace.")}, When: isLoop},
			{Field: kit.Field{Key: "idle", Label: w.T("Idle for"), Value: values["every"], Hint: "10m", Needed: true,
				Help: w.T("How long the session sits idle before each wakeup.")}, When: isBeat},
			{Field: kit.Field{Key: "prompt", Label: w.T("Prompt"), Kind: kit.FieldLong, Value: values["prompt"], Needed: true,
				Hint: w.T("Check the build and fix what broke")}},
			{Field: kit.Field{Key: "until", Label: w.T("Stop when"), Value: values["until"], Hint: w.T("the tests pass"),
				Help: w.T("A condition checked after each wakeup. The loop ends once it is true.")}, When: isLoop},
			{Field: kit.Field{Key: "times", Label: w.T("Wakeups at most"), Value: values["times"], Hint: w.T("The profile's run limit"),
				Help: w.T("The loop ends after this many wakeups.")}, When: isLoop},
			{Field: kit.Field{Key: "forever", Label: w.T("Run past the profile's run limit until it is stopped or ends itself"), Kind: kit.FieldToggle,
				Value: values["forever"]}, When: isLoop},
			{Field: kit.Field{Key: "later", Label: w.T("Wait one interval before the first wakeup"), Kind: kit.FieldToggle, Value: values["later"]},
				When: isLoop},
			{Field: kit.Field{Key: "writable", Label: w.T("Writable folders"), Value: values["writable"], Hint: "/home/me/notes, /home/me/drafts",
				Help: w.T("Absolute folders wakeups may change without asking, besides the session folder, separated by commas.")}},
		}
		title, about, action := w.T("New loop or heartbeat"), w.T("Setting one replaces the loop or heartbeat the session has."), w.T("Create")
		if loop != nil {
			title, about, action = w.T("Edit the %s", strings.ToLower(loopsKind(w, loop.GetKind()))),
				w.T("Saving sets it again, and its wakeups count from zero."), w.T("Save")
		}
		nav.Ask(func(close func()) m.Node {
			return cronForm(cronFormProps{Title: title, About: about, Fields: fields, Action: action, Close: close,
				Submit: func(_ context.Context, values map[string]string) error {
					session, every := strings.TrimSpace(values["session"]), strings.TrimSpace(values["every"])
					writable := cronSplit(values["writable"])
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*loopsv1.ChangeResponse, error) {
						service := loopsv1connect.NewLoopsServiceClient(conn)
						if values["kind"] == "heartbeat" {
							return service.SetHeartbeat(ctx, &loopsv1.SetHeartbeatRequest{Session: session, Every: strings.TrimSpace(values["idle"]),
								Prompt: values["prompt"], Writable: writable, RequestId: uuid.NewString()})
						}
						times := 0
						if given := strings.TrimSpace(values["times"]); given != "" {
							n, err := strconv.Atoi(given)
							if err != nil || n < 0 {
								return nil, errors.New(w.T("Wakeups at most takes a whole number, such as 20."))
							}
							times = n
						}
						return service.SetLoop(ctx, &loopsv1.SetLoopRequest{Session: session, Every: every, Prompt: values["prompt"], Times: int32(times),
							Until: strings.TrimSpace(values["until"]), Writable: writable, Later: values["later"] == "true",
							Forever: values["forever"] == "true", RequestId: uuid.NewString()})
					})
					if err == nil {
						cronSaid(app, w.T("Loops"), answer.GetMessage())
						setChosen(session + "/" + values["kind"])
						bump(func(n int) int { return n + 1 })
					}
					return err
				}})
		})
	}
	change := func(loop *loopsv1.Loop, fn func(ctx context.Context, service loopsv1connect.LoopsServiceClient, request *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error)) {
		request := &loopsv1.LoopRequest{Session: loop.GetSession(), Kind: loop.GetKind()}
		run.Do(w.T("Loops"), func(ctx context.Context, conn core.Conn) error {
			answer, err := fn(ctx, loopsv1connect.NewLoopsServiceClient(conn), request)
			if err == nil {
				cronSaid(app, w.T("Loops"), answer.GetMessage())
			}
			return err
		})
	}

	// The note counts each kind, and says what went wrong instead of the counts when the server could not read every entry.
	beats := 0
	for _, loop := range loops {
		if loop.GetKind() == "heartbeat" {
			beats++
		}
	}
	counts := []string{}
	if n := len(loops) - beats; n > 0 {
		counts = append(counts, w.N(n, "%d loop", "%d loops", n))
	}
	if beats > 0 {
		counts = append(counts, w.N(beats, "%d heartbeat", "%d heartbeats", beats))
	}
	page := kit.PageProps{Title: w.T("Loops and heartbeats"), Close: open.Close, Busy: run.Busy,
		Note: cmp.Or(listed.GetProblem(), cronJoin(counts...)),
		Actions: []kit.Action{
			{Key: "n", Title: w.T("new loop or heartbeat"), Run: func() { edit(nil) }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("loops") }},
		}}
	if !ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: ended == "", Problem: ended}))
	}
	return m.Box(m.Props{Key: "loops-" + strconv.Itoa(seq), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*loopsv1.Loop]{
		Page: page, ID: "loops", Items: loops, Choose: cmp.Or(chosen, choose),
		Chosen: func(loop *loopsv1.Loop) { setChosen(loopsKey(loop)) },
		Empty: kit.EmptyProps{Title: w.T("No loops or heartbeats"),
			About: w.T("A loop sends a session the same prompt again and again, and a heartbeat wakes a session that sits idle. " +
				"Set them up here, or with /loop and /heartbeat in a conversation."),
			Action: &kit.Action{Title: w.T("New loop or heartbeat"), Run: func() { edit(nil) }}},
		Row: func(loop *loopsv1.Loop) kit.Row {
			state, tone := loopsState(w, loop)
			return kit.Row{Key: loopsKey(loop), Title: cronJoin(loopsKind(w, loop.GetKind()), kit.OneLine(loop.GetCadence())),
				Note: kit.OneLine(loop.GetPrompt()), Badge: state, Tone: tone, Busy: loop.GetRunning(), Dim: loop.GetState() != "active",
				Group: kit.OneLine(cmp.Or(loop.GetTitle(), loop.GetSession())), Find: loop.GetSession() + " " + loop.GetUntil()}
		},
		Detail: func(loop *loopsv1.Loop) m.Node {
			// An active entry's row ends with when it wakes next. Its detail calls it active and shows that time as a separate fact.
			state, tone := loopsState(w, loop)
			if loop.GetState() == "active" && !loop.GetRunning() && !loop.GetDeferred() {
				state = w.T("active")
			}
			mode := ""
			switch loop.GetMode() {
			case "paced":
				mode = w.T("The agent sets the pace")
			case "interval":
				mode = w.T("A fixed interval")
			}
			runs := w.Number(loop.GetRuns())
			switch {
			case loop.GetTimes() > 0 && loop.GetBudget():
				runs = w.T("%[1]s of %[2]s, then it pauses at the profile's run limit", w.Number(loop.GetRuns()), w.Number(loop.GetTimes()))
			case loop.GetTimes() > 0:
				runs = w.T("%[1]s of %[2]s", w.Number(loop.GetRuns()), w.Number(loop.GetTimes()))
			}
			// A heartbeat's interval is how long the session sits idle, and its fact is named for that.
			interval, delay, beat := "", "", ""
			if loop.GetKind() == "heartbeat" {
				beat = w.T("Idle for")
			}
			if seconds := loop.GetIntervalSeconds(); seconds > 0 {
				interval = w.Span(time.Duration(seconds * float64(time.Second)).Round(time.Second))
			}
			// A loop on a fixed interval waits that interval after each wakeup, so the pause shows only when it differs.
			if seconds := loop.GetDelaySeconds(); seconds > 0 && seconds != loop.GetIntervalSeconds() {
				delay = w.Span(time.Duration(seconds * float64(time.Second)).Round(time.Second))
			}
			quiet := ""
			if loop.GetQuiet() {
				quiet = w.T("Each wakeup sends only its final reply to a linked chat")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cronJoin(loopsKind(w, loop.GetKind()), kit.OneLine(cmp.Or(loop.GetTitle(), loop.GetSession()))), w.Capital(loop.GetCadence())),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: w.Capital(state), Tone: tone},
					{Name: w.T("Why"), Value: loop.GetReason()},
					{Name: w.T("Schedule"), Value: mode},
					{Name: cmp.Or(beat, w.T("Interval")), Value: interval},
					{Name: w.T("Pause after a wakeup"), Value: delay},
					{Name: w.T("Wakeups"), Value: runs},
					{Name: w.T("Stops when"), Value: loop.GetUntil()},
					{Name: w.T("Next wakeup"), Value: cronAt(w, loop.GetNext())},
					{Name: w.T("Last wakeup"), Value: cronAt(w, loop.GetLast())},
					{Name: w.T("Delivery"), Value: quiet},
					{Name: w.T("Set by"), Value: loop.GetSetBy()},
					{Name: w.T("Writable"), Value: strings.Join(loop.GetWritable(), ", "), Code: true},
					{Name: w.As("time", "Set"), Value: cronAt(w, loop.GetCreated())},
					{Name: w.T("Session"), Value: loop.GetSession(), Code: true},
				}),
				kit.Part(th, w.T("Prompt"), kit.Quiet(th, loop.GetPrompt())),
			)
		},
		Actions: func(loop *loopsv1.Loop) []kit.Action {
			session, kind := loop.GetSession(), loopsKind(w, loop.GetKind())
			acts := []kit.Action{
				{Key: "enter", Title: w.T("open the session"), Main: true, Run: func() { nav.Session(session) }},
				{Key: "e", Title: w.T("edit"), Run: func() { edit(loop) }},
			}
			for _, verb := range loop.GetActions() {
				switch verb {
				case "pause":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("pause"), Run: func() {
						change(loop, func(ctx context.Context, service loopsv1connect.LoopsServiceClient, request *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error) {
							return service.Pause(ctx, request)
						})
					}})
				case "resume":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("resume"), Run: func() {
						change(loop, func(ctx context.Context, service loopsv1connect.LoopsServiceClient, request *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error) {
							return service.Resume(ctx, request)
						})
					}})
				case "writable":
					folders := strings.Join(loop.GetWritable(), ", ")
					acts = append(acts, kit.Action{Key: "w", Title: w.T("writable folders"), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Prompt(kit.PromptProps{Title: w.T("Writable folders for the %s", strings.ToLower(kind)), Value: folders, Action: w.T("Save"),
								Close: close, Hint: "/home/me/notes, /home/me/drafts",
								About: w.T("Absolute folders its wakeups may change without asking, separated by commas. " +
									"Leave the field blank to use the profile's writable folders."),
								Submit: func(_ context.Context, typed string) error {
									answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*loopsv1.ChangeResponse, error) {
										return loopsv1connect.NewLoopsServiceClient(conn).SetWritable(ctx, &loopsv1.SetWritableRequest{Session: session,
											Kind: loop.GetKind(), Writable: cronSplit(typed)})
									})
									if err == nil {
										cronSaid(app, w.T("Loops"), answer.GetMessage())
									}
									return err
								}})
						})
					}})
				case "stop":
					acts = append(acts, kit.Action{Key: "x", Title: w.T("stop"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop the %s?", strings.ToLower(kind)), Danger: true, Action: w.T("Stop"), Close: close,
								Detail: kit.OneLine(cmp.Or(loop.GetTitle(), session)),
								About:  w.T("It stops for good and leaves the list, and a wakeup in progress is canceled. To resume it later, pause it instead."),
								Run: func(context.Context) error {
									answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*loopsv1.ChangeResponse, error) {
										return loopsv1connect.NewLoopsServiceClient(conn).Stop(ctx, &loopsv1.LoopRequest{Session: session, Kind: loop.GetKind()})
									})
									if err == nil {
										cronSaid(app, w.T("Loops"), answer.GetMessage())
									}
									return err
								}})
						})
					}})
				}
			}
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy the session ID"), Quiet: true, Run: func() {
				clip.Copy(session)
				cronSaid(app, w.T("Copied"), w.T("Copied session ID %s.", session))
			}})
			return acts
		},
	}))
})
