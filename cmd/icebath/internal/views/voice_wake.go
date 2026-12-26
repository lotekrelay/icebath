package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// voiceWakeItem is one row in the wake word list: the wake word itself, or one engine that hears it.
type voiceWakeItem struct {
	// engine is the engine, nil in the row about the wake word itself
	engine *speechv1.WakeEngine
}

// voiceWake lists the wake word and the engines that hear it, and turns the wake word on and off, sets its phrase and engine, installs
// an engine, saves its key and tries listening for the phrase.
var voiceWake = m.Component(func(c *m.Ctx, p voiceProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.WakeStatusReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).WakeStatus(ctx, &speechv1.WakeStatusRequest{Profile: p.profile})
	}, nil, p.profile, p.tick)
	wake := p.reply.Value.GetWake()
	engines := p.services.Value.GetEngines()
	done := p.reload
	setWake := func(provider, phrase *string) {
		run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
			answer, err := speechv1connect.NewSpeechServiceClient(conn).SetWake(ctx, &speechv1.SetWakeRequest{Profile: p.profile, Provider: provider,
				Phrase: phrase})
			if err == nil {
				voiceSaid(app, w.T("The wake word listens for \"%s\" with %s.", answer.GetPhrase(), answer.GetProvider()))
			}
			return err
		}, done)
	}
	try := func() {
		nav.Ask(func(close func()) m.Node { return voiceListen(voiceListenProps{profile: p.profile, close: close}) })
	}
	page := p.frame(w, nav, "wake_word", run.Busy || status.Loading && status.Ready,
		kit.Action{Key: "p", Title: w.T("phrase"), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Prompt(kit.PromptProps{Title: w.T("Wake phrase"), Value: wake.GetPhrase(), Action: w.T("Save"), Close: close,
					About: w.T("Say it to start talking with the agent. Leave it blank for the default phrase."),
					Submit: func(ctx context.Context, typed string) error {
						phrase := strings.TrimSpace(typed)
						_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.SetWakeResponse, error) {
							return speechv1connect.NewSpeechServiceClient(conn).SetWake(ctx, &speechv1.SetWakeRequest{Profile: p.profile, Phrase: &phrase})
						})
						if err == nil {
							done()
						}
						return err
					}})
			})
		}},
	)
	if !p.reply.Ready || !p.services.Ready {
		problem := cmp.Or(p.reply.Problem, p.services.Problem)
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: problem == "", Problem: problem}))
	}
	items := []voiceWakeItem{{}}
	for _, engine := range engines {
		items = append(items, voiceWakeItem{engine: engine})
	}
	auto := wake.GetProvider() == "" || strings.EqualFold(wake.GetProvider(), "auto")

	return kit.Browse(kit.BrowseProps[voiceWakeItem]{
		Page:  page,
		ID:    "voice-wake",
		Items: items,
		Row: func(item voiceWakeItem) kit.Row {
			if item.engine == nil {
				row := kit.Row{Key: "wake", Title: w.T("\"%s\"", wake.GetPhrase()), Note: w.T("the wake word"), Badge: w.T("off"), Plain: true}
				if wake.GetEnabled() {
					row.Plain, row.Badge, row.Tone = false, w.T("on"), core.ToneGood
					if status.Ready && !status.Value.GetAvailable() {
						row.Tone = core.ToneWarn
					}
				}
				return row
			}
			engine := item.engine
			row := kit.Row{Key: "engine:" + engine.GetName(), Title: kit.OneLine(cmp.Or(engine.GetTitle(), engine.GetName())), Note: engine.GetState(),
				Group: w.T("Engines"), Tone: voiceStateTone(engine.GetReady(), false), Dim: !engine.GetSupported(),
				Find: engine.GetName() + " " + engine.GetAbout() + " " + strings.Join(engine.GetAliases(), " ")}
			switch {
			case engine.GetInUse():
				row.Badge = w.T("in use")
			case !auto && strings.EqualFold(engine.GetName(), wake.GetProvider()):
				row.Badge = w.T("chosen")
			}
			return row
		},
		Detail: func(item voiceWakeItem) m.Node {
			if item.engine == nil {
				return voiceWakeDetail(voiceWakeDetailProps{wake: wake, status: status, waking: p.services.Value.GetWaking()})
			}
			return voiceEngineDetail(item.engine)
		},
		Actions: func(item voiceWakeItem) []kit.Action {
			if item.engine == nil {
				turn := w.T("turn on")
				if wake.GetEnabled() {
					turn = w.T("turn off")
				}
				on := !wake.GetEnabled()
				fix := status.Value.GetReadiness().GetSetting()
				automatic := "auto"
				toggle := kit.Action{Key: "space", Title: turn, Run: func() {
					run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
						said, err := voiceSet(ctx, conn, p.profile, voiceWakeEnabled, on)
						voiceSaid(app, said)
						return err
					}, done)
				}}
				// A wake word that is off is turned on first, and one that is on is tried, so enter does the step that comes next.
				trial := kit.Action{Key: "t", Title: w.T("try"), Run: try, Off: off(!wake.GetEnabled(), w.T("Turn the wake word on first."))}
				if wake.GetEnabled() {
					trial.Key, trial.Also, trial.Main = "enter", []string{"t"}, true
				} else {
					toggle.Key, toggle.Also, toggle.Main = "enter", []string{"space"}, true
				}
				return []kit.Action{
					trial,
					toggle,
					{Key: "a", Title: w.T("automatic engine"), Quiet: auto, Off: off(auto, w.T("icebath already picks the engine.")),
						Run: func() { setWake(&automatic, nil) }},
					{Key: "e", Title: w.T("fix setting"), Quiet: fix == "", Off: off(fix == "", w.T("No setting needs fixing.")), Run: func() { nav.Setting(fix) }},
				}
			}
			engine := item.engine
			name, title := engine.GetName(), kit.OneLine(cmp.Or(engine.GetTitle(), engine.GetName()))
			installable := engine.GetExtra() != "" || engine.GetFetches()
			return []kit.Action{
				{Key: "enter", Title: w.T("use"), Main: true, Off: off(engine.GetInUse(), w.T("The wake word uses this engine already.")),
					Run: func() { setWake(&name, nil) }},
				{Key: "i", Title: w.T("install"), Quiet: !installable || engine.GetInstalled(),
					Off: cmp.Or(off(!engine.GetSupported(), cmp.Or(engine.GetCause(), w.T("This engine has no build for this computer."))),
						off(!installable, w.T("This engine needs nothing installed."))), Run: func() {
						// The install puts programs on the server's computer and may download them, so the user agrees to it first.
						about := w.T("icebath installs what this engine needs on the server's computer.")
						if engine.GetFetches() {
							about = w.T("icebath downloads what this engine needs and installs it on the server's computer.")
						}
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Install %s?", title), Detail: engine.GetExtra(), About: about, Action: w.T("Install"),
								Close: close,
								Run: func(context.Context) error {
									nav.Ask(func(close func()) m.Node {
										return kit.Task(kit.TaskProps{Title: w.T("Install %s", title), Close: close, Done: done,
											Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
												return voiceInstallEngine(ctx, conn, w, p.profile, app.Shown.Get().ID, name, title, tell)
											}})
									})
									return nil
								}})
						})
					}},
				{Key: "e", Title: w.T("access key"), Quiet: engine.GetKeyEnv() == "", Off: off(engine.GetKeyEnv() == "", w.T("This engine works without an access key.")),
					Run: func() { voiceAskKey(nav, app, w, p.profile, engine.GetKeyEnv(), engine.GetKeyLink(), done) }},
				{Key: "o", Title: w.T("get a key"), Quiet: engine.GetKeyLink() == "",
					Off: off(engine.GetKeyLink() == "", w.T("This engine does not give a website for its key.")), Run: func() { nav.Link(engine.GetKeyLink()) }},
				{Key: "m", Title: w.T("model file"), Quiet: !engine.GetModelNeeded(), Off: off(!engine.GetModelNeeded(), w.T("This engine works without a model file.")),
					Run: func() { nav.Setting(engine.GetModelSetting()) }},
				{Title: w.T("engine settings"), Quiet: engine.GetSection() == "", Off: off(engine.GetSection() == "", w.T("This engine has no settings section.")),
					Run: func() { nav.Setting(engine.GetSection()) }},
			}
		},
	})
})

// voiceWakeDetailProps configure the wake word's detail.
type voiceWakeDetailProps struct {
	// wake is the wake word's settings, status is the listener's report, and waking is the engine Automatic picks
	wake   *speechv1.Wake
	status kit.Load[*speechv1.WakeStatusReply]
	waking string
}

// voiceWakeDetail draws the wake word: its phrase and engine, who may hold its listener and where the listener hears, the listener's
// report, and each thing the wake word needs.
var voiceWakeDetail = m.Component(func(c *m.Ctx, p voiceWakeDetailProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	wake := p.wake
	status := p.status.Value
	engine := wake.GetProvider()
	if engine == "" || strings.EqualFold(engine, "auto") {
		engine = w.T("Automatic")
		if p.waking != "" {
			engine = w.T("Automatic, now %s", p.waking)
		}
	}
	// The part about what the wake word needs says why it cannot listen and the fix, so the fact only repeats the hint without it.
	ready := status.GetReadiness()
	can := w.T("yes")
	switch {
	case !p.status.Ready:
		can = p.status.Problem
	case !status.GetAvailable() && ready != nil:
		can = w.T("no")
	case !status.GetAvailable():
		can = cmp.Or(status.GetHint(), w.T("no"))
	}
	microphone := status.GetInputDevice()
	heard := voiceDeviceWord(w, microphone.GetName(), microphone.GetError(), w.T("The default microphone"))
	if microphone.GetSelector() == "client" {
		heard = w.T("The microphone on the client that holds the listener")
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: w.OnOff(wake.GetEnabled()), Tone: llamacppToneIf(wake.GetEnabled(), core.ToneGood)},
		{Name: w.T("Phrase"), Value: wake.GetPhrase()},
		{Name: w.T("Engine"), Value: cmp.Or(status.GetProvider(), engine)},
		{Name: w.T("Can listen"), Value: can, Tone: llamacppToneIf(!status.GetAvailable(), core.ToneWarn)},
		{Name: w.T("Held by"), Value: status.GetOwnerSurface()},
		{Name: w.T("Who may hold it"), Value: voiceSurfaceWord(w, wake.GetSurface())},
		{Name: w.T("Hears"), Value: heard},
		{Name: w.T("Audio from"), Value: voiceCaptureWord(w, cmp.Or(status.GetCapture(), wake.GetCapture()))},
		{Name: w.T("Silence"), Value: voiceIf(status.GetAudioSilent(), w.T("The microphone hears only silence.")), Tone: core.ToneWarn},
		{Name: w.T("Sensitivity"), Value: w.T("%s of 1", w.Number(wake.GetSensitivity()))},
		{Name: w.T("Frames to trigger"), Value: w.Number(wake.GetFrames())},
		{Name: w.T("New session each time"), Value: w.OnOff(wake.GetNewSession())},
		{Name: w.T("Other profiles' phrases"), Value: w.OnOff(wake.GetRouting())},
		{Name: w.T("Keys set"), Value: w.List(wake.GetKeys()...), Code: true},
	}
	needs := []kit.Fact{
		{Name: w.T("Why not"), Value: ready.GetCause(), Tone: core.ToneWarn},
		{Name: w.T("Fix"), Value: ready.GetFix()},
		{Name: w.T("Setting"), Value: ready.GetSetting(), Code: true},
	}
	var phrases []kit.Fact
	for _, phrase := range wake.GetProfiles() {
		phrases = append(phrases, kit.Fact{Name: phrase.GetProfile(), Value: phrase.GetPhrase()})
	}
	// The detail's sheets share one name column, so their values start in one column.
	width := kit.FactsWidth(facts, needs, phrases)
	nodes := []m.Node{
		kit.Heading(th, w.T("The wake word"), w.T("Say the phrase to start talking with the agent, without touching a key.")),
		kit.FactsWide(facts, width),
	}
	if ready != nil {
		// The missing needs come first in amber, and the needs that are met follow in green.
		var missing, met []string
		for _, need := range []struct {
			ok      bool
			yes, no string
		}{
			{ready.GetInstalled(), w.T("The engine is installed"), w.T("The engine is not installed")},
			{ready.GetAudio(), w.T("The sound system loads"), w.T("The sound system does not load")},
			{ready.GetInput(), w.T("A microphone is there"), w.T("No microphone is there")},
			{ready.GetKey(), w.T("The engine has its key"), w.T("The engine needs its key")},
			{ready.GetStt(), w.T("Transcription is ready"), w.T("Transcription is not ready")},
			{ready.GetTts(), w.T("Reading aloud is ready"), w.T("Reading aloud is not ready")},
		} {
			if need.ok {
				met = append(met, need.yes)
			} else {
				missing = append(missing, need.no)
			}
		}
		nodes = append(nodes, kit.Part(th, w.T("Needs"),
			kit.Items(th, core.ToneWarn, missing...),
			kit.Items(th, core.ToneGood, met...),
			kit.FactsWide(needs, width),
		))
	}
	if len(phrases) > 0 {
		nodes = append(nodes, kit.Part(th, w.T("Profile phrases"), kit.FactsWide(phrases, width)))
	}
	// The facts above show the common wake word settings, so this part lists only the others, such as an engine's settings, by their
	// names under wake_word.
	settings := wake.GetSettings()
	var set []kit.Fact
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		name := strings.TrimPrefix(key, "wake_word.")
		if !voiceWakeShown(name) && strings.TrimSpace(settings[key]) != "" {
			set = append(set, kit.Fact{Name: name, Value: settings[key], Code: true})
		}
	}
	if len(set) > 0 {
		nodes = append(nodes, kit.Part(th, w.T("More settings"), kit.Facts(set)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// voiceWakeShown reports whether the wake word's facts show the wake word setting name, given without its wake_word prefix, already.
func voiceWakeShown(name string) bool {
	switch name {
	case "enabled", "surface", "input_device", "provider", "phrase", "sensitivity", "confirmation_frames", "start_new_session",
		"profile_routing", "capture":
		return true
	}
	return false
}

// voiceSurfaceWord says which clients may hold the wake word's listener.
func voiceSurfaceWord(w *lang.Language, surface string) string {
	switch surface {
	case "", "auto":
		return w.T("Any client, or the server's computer")
	case "local", "here":
		return w.T("Only voice mode on the server's computer")
	}
	return w.T("Only %s clients", surface)
}

// voiceCaptureWord says where a listener the server hosts hears audio.
func voiceCaptureWord(w *lang.Language, capture string) string {
	switch capture {
	case "local":
		return w.T("The server's microphone")
	case "client":
		return w.T("The client's microphone")
	case "", "auto":
		return w.T("The server's microphone when it has a microphone, otherwise the client's microphone")
	}
	return capture
}

// voiceEngineDetail draws one wake word engine: how ready it is, why it cannot run and the fix, and the things it needs.
var voiceEngineDetail = m.Component(func(c *m.Ctx, engine *speechv1.WakeEngine) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	key := ""
	if env := engine.GetKeyEnv(); env != "" {
		key = w.T("%s, not set", env)
		if engine.GetKeyed() {
			key = w.T("%s, set", env)
		}
	}
	model := ""
	if engine.GetModelNeeded() {
		model = w.T("needed, not set")
		if engine.GetModel() {
			model = w.As("state", "set")
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(cmp.Or(engine.GetTitle(), engine.GetName())), engine.GetAbout()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: engine.GetState(), Tone: voiceStateTone(engine.GetReady(), false)},
			{Name: w.T("Why not"), Value: engine.GetCause(), Tone: core.ToneWarn},
			{Name: w.T("Fix"), Value: engine.GetFix()},
			{Name: w.T("Runs here"), Value: w.OnOff(engine.GetSupported())},
			{Name: w.T("Installed"), Value: w.OnOff(engine.GetInstalled())},
			{Name: w.T("Access key"), Value: key, Code: true},
			{Name: w.T("Get a key at"), Value: engine.GetKeyLink(), Code: true},
			{Name: w.T("Model file"), Value: model},
			{Name: w.T("Any phrase"), Value: voiceIf(engine.GetOpen(), w.T("It listens for any phrase, with no trained model."))},
			{Name: w.T("Python packages"), Value: engine.GetExtra(), Code: true},
			{Name: w.T("Downloads"), Value: voiceIf(engine.GetFetches(), w.T("Installing it downloads what it needs."))},
			{Name: w.T("Other names"), Value: strings.Join(engine.GetAliases(), ", ")},
			{Name: w.T("Engine"), Value: engine.GetName(), Code: true},
		}),
	)
})

// voiceInstallEngine installs what a wake word engine needs on the server's computer, telling each step, and says how it ended.
// session is the session an approval to install asks in.
func voiceInstallEngine(ctx context.Context, conn core.Conn, w *lang.Language, profile, session, engine, title string,
	tell func(string)) (string, error) {
	stream, err := speechv1connect.NewSpeechServiceClient(conn).InstallEngine(ctx, &speechv1.InstallEngineRequest{Profile: profile, Engine: engine,
		Session: session})
	if err != nil {
		return "", err
	}
	defer stream.Close()
	for {
		event, err := stream.Receive()
		switch {
		case errors.Is(err, io.EOF):
			return "", nil
		case err != nil:
			return "", err
		case event.GetStep() != "":
			tell(event.GetStep())
		case event.GetInstall() != nil:
			tell(w.T("You declined to install %s. %s", event.GetInstall().GetProgram(), event.GetInstall().GetAbout()))
		case event.GetError() != "":
			return "", errors.New(event.GetError())
		case event.GetDone():
			return w.T("%s is installed.", title), nil
		}
	}
}

// voiceListenProps configure the wake word trial.
type voiceListenProps struct {
	// profile is the profile with the wake word that listens, empty to use the window's profile
	profile string
	// close closes the trial, which releases the listener
	close func()
}

// voiceListen holds the wake word's listener for this window and shows each time it hears the phrase, with the ways to pause, resume
// and release it. Closing the dialog releases the listener.
var voiceListen = m.Component(func(c *m.Ctx, p voiceListenProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	mountCtx := viewMountContext(c)
	devices := m.UseStoreSelect(c, app.Prefs, voiceChosen)
	arming, setArming := m.UseState(c, (*speechv1.Arming)(nil))
	heard, setHeard := m.UseUpdater(c, []string(nil))
	waiting, setWaiting := m.UseState(c, false)
	ended, setEnded := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	busy, setBusy := m.UseState(c, false)
	listener, setListener := m.UseState(c, (*icebath.WakeListener)(nil))
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			client := app.Client()
			if client == nil {
				setProblem(app.Say(core.ErrOffline))
				return
			}
			held, err := client.ListenForWake(ctx, icebath.WakeOptions{Profile: p.profile, Session: app.Shown.Get().ID, Microphone: devices.microphone,
				Events: func(event *speechv1.Armed) {
					switch {
					case event.GetStarted() != nil:
						setArming(event.GetStarted())
					case event.GetDetected() != nil:
						found := event.GetDetected()
						line := w.T("Heard \"%s\" at %s", found.GetPhrase(), w.Clock(time.Now()))
						if found.GetProfile() != "" {
							line = w.T("Heard \"%s\", the %s profile's phrase, at %s", found.GetPhrase(), found.GetProfile(), w.Clock(time.Now()))
						}
						setHeard(func(lines []string) []string { return append(append([]string(nil), lines...), line) })
						setWaiting(true)
					case event.GetStopped() != nil:
						setEnded(event.GetStopped().GetReason())
					}
				}})
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				var refusal *icebath.WakeRefusal
				if errors.As(err, &refusal) {
					setArming(refusal.Arming)
				}
				setProblem(app.Say(err))
				return
			}
			setListener(held)
			<-held.Done()
			if ctx.Err() == nil && held.Err() != nil {
				setProblem(app.Say(held.Err()))
			}
			setEnded(cmp.Or(held.Stopped().GetReason(), "stopped"))
		}()
		return cancel
	}, m.OnMount)
	act := func(fn func(ctx context.Context, held *icebath.WakeListener) error, paused bool) func() {
		return func() {
			held := listener
			if held == nil || busy {
				return
			}
			ctx := mountCtx()
			setBusy(true)
			go func() {
				err := fn(ctx, held)
				if ctx.Err() != nil {
					return
				}
				setBusy(false)
				if err != nil {
					setProblem(app.Say(err))
					return
				}
				setWaiting(paused)
			}()
		}
	}

	state := w.T("Arming the listener")
	switch {
	case ended != "":
		state = voiceUnarmedWord(w, ended)
	case problem != "" && listener == nil:
		state = w.T("The listener did not start")
	case waiting:
		state = w.T("Paused. Resume to listen again.")
	case arming.GetStarted():
		state = w.T("Listening for \"%s\"", arming.GetPhrase())
	}
	rows := []m.Node{m.Text(state, m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord))}
	rows = append(rows, kit.Facts([]kit.Fact{
		{Name: w.T("Engine"), Value: arming.GetProvider()},
		{Name: w.T("Audio from"), Value: voiceCaptureWord(w, arming.GetCapture())},
		{Name: w.T("Held by"), Value: arming.GetOwnerSurface()},
		{Name: w.T("Why not"), Value: voiceArmingWord(w, arming.GetReason()), Tone: core.ToneWarn},
		{Name: w.T("Fix"), Value: cmp.Or(arming.GetHint(), arming.GetReadiness().GetFix())},
	}))
	if items := kit.Items(th, core.ToneGood, heard...); items != nil {
		rows = append(rows, items)
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	footer := []m.Node{m.Spacer()}
	if listener != nil && ended == "" {
		if waiting {
			footer = append(footer, m.Button(m.ButtonProps{ID: "voice-listen-resume", Label: w.T("Resume"), Variant: m.ButtonFlat, Compact: true,
				Loading: busy, OnClick: act(func(ctx context.Context, held *icebath.WakeListener) error { return held.Resume(ctx) }, false)}))
		} else {
			footer = append(footer, m.Button(m.ButtonProps{ID: "voice-listen-pause", Label: w.T("Pause"), Variant: m.ButtonFlat, Compact: true,
				Loading: busy, OnClick: act(func(ctx context.Context, held *icebath.WakeListener) error { return held.Pause(ctx) }, true)}))
		}
		footer = append(footer, m.Button(m.ButtonProps{ID: "voice-listen-off", Label: w.T("Turn the wake word off"), Variant: m.ButtonFlat,
			Role: m.RoleDanger, Compact: true, Loading: busy,
			OnClick: act(func(ctx context.Context, held *icebath.WakeListener) error { return held.Disarm(ctx, true) }, false)}))
	}
	footer = append(footer, m.Button(m.ButtonProps{ID: "voice-listen-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
		OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Try the wake word"), Width: kit.DialogWidth(win.W, 72), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, footer...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// voiceUnarmedWord says why the wake word's listener ended.
func voiceUnarmedWord(w *lang.Language, reason string) string {
	switch reason {
	case "failed":
		return w.T("The listener ended: the microphone could not recover.")
	case "replaced":
		return w.T("The listener ended: another listener took over.")
	}
	return w.T("The listener stopped.")
}

// voiceArmingWord says why the server did not start the wake word's listener.
func voiceArmingWord(w *lang.Language, reason string) string {
	switch reason {
	case "":
		return ""
	case "unavailable":
		return w.T("The wake word cannot listen with the current settings and devices.")
	case "disabled":
		return w.T("The wake word is off.")
	case "disabled_for_surface":
		return w.T("The wake word does not listen for this kind of client.")
	case "owned":
		return w.T("Another client holds the listener.")
	}
	return reason
}
