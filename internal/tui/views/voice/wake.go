package voice

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// waking is the state of this program's wake-word listener.
type waking struct {
	call    *icebath.WakeListener
	opening bool
	on      bool
	paused  bool // The listener does not listen until it is resumed. Hearing a phrase also pauses it.
	server  bool // The server computer's microphone is preferred
	problem string
	hints   *speechv1.WakeReadiness // Ready and missing parts, set after the server refuses to listen
	heard   []woken
}

// woken is a phrase the listener heard.
type woken struct {
	at      time.Time
	phrase  string
	profile string
	fresh   bool
}

// arm starts listening for the wake phrase outside a conversation.
func (r *rig) arm(d desk, persist bool) {
	if now := r.waking.Get(); now.opening || now.on {
		return
	}
	now := r.waking.Update(func(w waking) waking { w.opening, w.problem, w.hints = true, "", nil; return w })
	go func() {
		call, err := r.env.Client.ListenForWake(r.env.Life(), icebath.WakeOptions{
			Profile: d.profile, Session: d.session(), Persist: persist, ServerMicrophone: now.server,
			Microphone: r.setup.Get().microphone.value, Events: r.woke,
		})
		if err != nil {
			r.waking.Update(func(w waking) waking {
				w.opening, w.problem = false, kit.Said(err)
				if refused, ok := errors.AsType[*icebath.WakeRefusal](err); ok {
					w.hints = refused.Arming.GetReadiness()
				}
				return w
			})
			return
		}
		r.waking.Update(func(w waking) waking { w.call, w.opening, w.on, w.paused = call, false, true, false; return w })
		<-call.Done()
		r.waking.Update(func(w waking) waking {
			w.on, w.paused, w.problem = false, false, kit.Said(call.Err())
			if w.problem == "" {
				w.problem = stoppedWords(call.Stopped().GetReason())
			}
			return w
		})
	}()
}

// stoppedWords explains why a listener stopped on its own. It returns an empty string if the user stopped it.
func stoppedWords(reason string) string {
	switch reason {
	case "failed":
		return kit.T("The microphone failed, so nothing is listening for the wake phrase.")
	case "replaced":
		return kit.T("Another program took over the wake-word listener.")
	}
	return ""
}

// woke handles a listener event.
func (r *rig) woke(e *speechv1.Armed) {
	heard := e.GetDetected()
	if heard == nil {
		return
	}
	r.waking.Update(func(w waking) waking {
		w.paused = true
		w.heard = append([]woken{{
			at: time.Now(), phrase: heard.GetPhrase(), profile: heard.GetProfile(), fresh: heard.GetNewSession(),
		}}, w.heard...)
		if len(w.heard) > 50 {
			w.heard = w.heard[:50:50]
		}
		return w
	})
	r.env.Notify(style.Success, kit.T("Heard \"%s\"", heard.GetPhrase()), kit.T("The listener is paused until you resume it under \"Wake word\"."))
}

// listener returns work that calls the wake-word listener and, if the call succeeds, updates the state with after.
func (r *rig) listener(do func(ctx context.Context, call *icebath.WakeListener) error, after func(w waking) waking) func(context.Context) error {
	return func(ctx context.Context) error {
		call := r.waking.Get().call
		if call == nil {
			return nil
		}
		err := do(ctx, call)
		if err == nil && after != nil {
			r.waking.Update(after)
		}
		return err
	}
}

// wakeProps are the props of wakeTab.
type wakeProps struct {
	desk desk
	rig  *rig
}

// wakeTab shows the wake word: whether it can listen, its phrase and its engines, and a listener for use outside conversations.
var wakeTab = component.New(func(c *state.Ctx, props wakeProps) element.Node {
	d, r := props.desk, props.rig
	now := state.Use(c, r.waking)
	changes := useChanges(c, d)
	holder := ""
	if now.on {
		holder = now.call.Holder()
	}
	status := kit.UseQuery(c, func(ctx context.Context) (*speechv1.WakeStatusReply, error) {
		return d.speech().WakeStatus(ctx, &speechv1.WakeStatusRequest{Profile: d.profile, Holder: holder, ClientCapture: !now.server})
	}, d.profile, holder, now.paused, now.server, changes)
	voice := useVoice(c, d, changes)
	listed := useServices(c, d, changes)
	reload := func() {
		status.Reload()
		voice.Reload()
		listed.Reload()
	}
	wake := voice.Value.GetWake()

	listen := kit.Action{Label: kit.T("Listen now"), Key: "l", Primary: true, Disabled: now.opening, Do: func() { r.arm(d, false) }}
	if status.Loaded && !status.Value.GetEnabled() {
		listen.Label = kit.T("Turn it on and listen")
		listen.Do = func() { r.arm(d, true) }
	}
	where := kit.T("Prefer the server's microphone")
	if now.server {
		where = kit.T("Prefer this window's microphone")
	}
	actions := []kit.Action{listen}
	if now.on {
		pause := kit.Action{Label: kit.T("Pause"), Key: "p", Run: r.listener(func(ctx context.Context, call *icebath.WakeListener) error {
			return call.Pause(ctx)
		}, func(w waking) waking { w.paused = true; return w })}
		if now.paused {
			pause = kit.Action{Label: kit.T("Resume"), Key: "p", Primary: true, Run: r.listener(func(ctx context.Context, call *icebath.WakeListener) error {
				return call.Resume(ctx)
			}, func(w waking) waking { w.paused = false; return w })}
		}
		actions = []kit.Action{pause,
			{Label: kit.T("Stop listening"), Key: "l", Run: r.listener(func(ctx context.Context, call *icebath.WakeListener) error {
				return call.Disarm(ctx, false)
			}, nil)},
			{Label: kit.T("Stop and turn it off"), Key: "x", Tone: style.Danger, Run: r.listener(func(ctx context.Context, call *icebath.WakeListener) error {
				return call.Disarm(ctx, true)
			}, nil)}}
	}
	actions = append(actions,
		d.flip(kit.T("Turn the wake word on"), kit.T("Turn the wake word off"), "o", keyWake, status.Value.GetEnabled()),
		kit.Action{Label: kit.T("Phrase and engine"), Key: "e", Disabled: !voice.Loaded || !listed.Loaded, Do: func() { d.setWake(wake, listed.Value, reload) }},
		kit.Action{Label: where, Key: "w", Disabled: now.on || now.opening,
			Do: func() { r.waking.Update(func(w waking) waking { w.server = !w.server; return w }) }},
		kit.Action{Label: kit.T("Microphone"), Key: "m", Do: r.chooseMicrophone},
		d.settings("wake_word"), kit.Action{Label: kit.T("Reload"), Key: "r", Do: reload})

	return stack(toolbar(actions), listening(now), kit.Load(status, func(s *speechv1.WakeStatusReply) element.Node {
		ready := s.GetReadiness()
		if now.hints != nil {
			ready = now.hints
		}
		return scroll(wakeStanding(s), wakeFacts(s, wake), wakeReadiness(ready), engines(d, listed.Value, reload), heardBefore(now.heard))
	}))
})

// listening shows the state of this program's listener.
func listening(now waking) element.Node {
	switch {
	case now.opening:
		return kit.Banner(style.Neutral, kit.T("Getting the wake-word engine ready"))
	case now.on && now.paused:
		return kit.Banner(style.Warning, kit.T("The listener is paused. Resume it to listen for \"%s\" again.", now.call.Arming().GetPhrase()))
	case now.on:
		said := kit.T("Listening for \"%s\" on this window's microphone.", now.call.Arming().GetPhrase())
		if now.call.Arming().GetCapture() == "local" {
			said = kit.T("Listening for \"%s\" on the server computer's microphone.", now.call.Arming().GetPhrase())
		}
		return kit.Banner(style.Success, said)
	case now.problem != "":
		return kit.Banner(style.Danger, now.problem)
	}
	return nil
}

// wakeStanding shows whether the wake word can listen.
func wakeStanding(s *speechv1.WakeStatusReply) element.Node {
	switch {
	case !s.GetAvailable():
		return kit.Banner(style.Warning, joined(kit.T("The wake word cannot listen."), s.GetHint()))
	case s.GetAudioSilent():
		return kit.Banner(style.Warning, kit.T("The microphone is open, but it picks up only silence."))
	case !s.GetEnabled():
		return kit.Banner(style.Neutral, joined(kit.T("The wake word can listen, but it is off."), s.GetHint()))
	}
	return kit.Banner(style.Success, joined(kit.T("The wake word is on and can listen."), s.GetHint()))
}

// surfaceWords describes which programs may run the listener.
func surfaceWords(surface string) string {
	switch surface {
	case "", "auto":
		return kit.T("Any program")
	case "local", "here":
		return kit.T("Voice mode on the server's computer")
	}
	return kit.T("Any %s program", surface)
}

// wakeFacts lists the wake word's setup and its current listener.
func wakeFacts(s *speechv1.WakeStatusReply, w *speechv1.Wake) element.Node {
	owner := kit.T("Nobody")
	switch {
	case s.GetOwnedByCaller():
		owner = kit.T("This window")
	case s.GetOwnerSurface() != "":
		owner = surfaceWords(s.GetOwnerSurface())
	}
	hears := kit.T("The server computer's microphone")
	if s.GetCapture() == "client" {
		hears = kit.T("This window's microphone")
	}
	var others []string
	for _, p := range w.GetProfiles() {
		others = append(others, kit.T("%s: \"%s\"", p.GetProfile(), p.GetPhrase()))
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Phrase"), Value: s.GetPhrase()},
		kit.Fact{Label: kit.T("Engine"), Value: s.GetProvider()},
		kit.Fact{Label: kit.T("Who listens"), Value: owner},
		kit.Fact{Label: kit.T("Who may listen"), Value: surfaceWords(s.GetConfiguredSurface())},
		kit.Fact{Label: kit.T("Listens on"), Value: hears},
		kit.Fact{Label: kit.T("Microphone"), Value: kit.Or(s.GetInputDevice().GetName(), s.GetInputDevice().GetSelector())},
		kit.Fact{Label: kit.T("Microphone problem"), Value: s.GetInputDevice().GetError(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Sensitivity"), Value: kit.Number(w.GetSensitivity())},
		kit.Fact{Label: kit.T("Starts a new session"), Value: yesNo(w.GetNewSession())},
		kit.Fact{Label: kit.T("Profile phrases"), Value: strings.Join(others, ", ")},
	)
}

// wakeReadiness lists which parts of the wake word are ready, and how to fix the first missing part.
func wakeReadiness(w *speechv1.WakeReadiness) element.Node {
	if w == nil || w.GetCause() == "" {
		return nil
	}
	part := func(label string, ready bool) kit.Fact {
		value := kit.T("Ready")
		if !ready {
			value = kit.T("Missing")
		}
		return kit.Fact{Label: label, Value: value, Tone: good(ready)}
	}
	return kit.Section(kit.T("Requirements"), kit.Facts(
		kit.Fact{Label: kit.T("Problem"), Value: w.GetCause(), Tone: style.Warning},
		kit.Fact{Label: kit.T("What to do"), Value: w.GetFix()},
		part(kit.T("Engine"), w.GetInstalled()), part(kit.T("Access key"), w.GetKey()), part(kit.T("Sound system"), w.GetAudio()),
		part(kit.T("Microphone"), w.GetInput()), part(kit.T("Speech to text"), w.GetStt()), part(kit.T("Text to speech"), w.GetTts()),
	))
}

// heardBefore lists the phrases the listener has heard.
func heardBefore(heard []woken) element.Node {
	if len(heard) == 0 {
		return nil
	}
	return kit.Section(kit.T("Heard so far"), kit.Table(kit.TableProps[woken]{
		Label: kit.T("Heard so far"), Items: heard, Rows: 6, NoSort: true,
		Columns: []kit.Column[woken]{
			{Title: kit.T("When"), Width: 14, Text: func(w woken) string { return kit.Short(w.at) }},
			{Title: kit.T("Phrase"), Width: style.Fr(1), Text: func(w woken) string { return w.phrase }},
			{Title: kit.T("Profile"), Width: 16, Text: func(w woken) string { return w.profile }},
			{Title: kit.T("New session"), Width: 12, Text: func(w woken) string { return yesNo(w.fresh) }},
		},
	}))
}

// setWake asks for the wake phrase and the engine that listens for it.
func (d desk) setWake(w *speechv1.Wake, listed *speechv1.ServicesReply, done func()) {
	provider, phrase := kit.Or(w.GetProvider(), "auto"), w.GetPhrase()
	options := []kit.Choice{{Value: "auto", Label: kit.T("Automatic"), About: kit.T("The first engine that is ready")}}
	for _, e := range listed.GetEngines() {
		options = append(options, kit.Choice{Value: e.GetName(), Label: e.GetTitle(), About: e.GetAbout(), Badge: e.GetState(), Disabled: !e.GetSupported()})
	}
	d.env.Ask(kit.T("Phrase and engine"), kit.FormProps{
		Message: &speechv1.SetWakeRequest{Profile: d.profile, Provider: &provider, Phrase: &phrase}, Yes: kit.T("Save"),
		Labels:  map[string]string{"provider": kit.T("Engine"), "phrase": kit.T("Phrase")},
		Hints:   map[string]string{"phrase": kit.T("Say this to wake icebath up. Leave it empty to use the standard phrase.")},
		Choices: map[string][]kit.Choice{"provider": options},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*speechv1.SetWakeRequest)
			if request.Phrase == nil {
				request.Phrase = proto.String("")
			}
			return d.saveWake(ctx, request, done)
		},
	})
}

// saveWake changes the wake word's engine or phrase and shows the resulting values in a toast.
func (d desk) saveWake(ctx context.Context, request *speechv1.SetWakeRequest, done func()) error {
	answer, err := d.speech().SetWake(ctx, request)
	if err == nil {
		engine := answer.GetProvider()
		if engine == "auto" {
			engine = kit.T("picked automatically")
		}
		d.env.Notify(style.Success, kit.T("Wake word"), kit.T("Say \"%s\". The engine is %s.", answer.GetPhrase(), engine))
		done()
	}
	return err
}

// engines lists the wake-word engines and their state on the server's computer.
func engines(d desk, r *speechv1.ServicesReply, done func()) element.Node {
	if r == nil {
		return kit.Loading("")
	}
	return kit.Section(kit.T("Engines"), kit.Table(kit.TableProps[*speechv1.WakeEngine]{
		Label: kit.T("Wake-word engines"), Items: r.GetEngines(), Key: (*speechv1.WakeEngine).GetName, Rows: 6,
		Empty: kit.T("The server has no wake-word engine."),
		Columns: []kit.Column[*speechv1.WakeEngine]{
			{Title: kit.T("Engine"), Width: 18, Text: (*speechv1.WakeEngine).GetTitle},
			{Title: kit.T("State"), Width: 20, Text: (*speechv1.WakeEngine).GetState, Tone: func(e *speechv1.WakeEngine) style.Tone {
				switch {
				case e.GetInUse():
					return style.Success
				case e.GetReady():
					return style.Primary
				}
				return style.Neutral
			}},
			{Title: kit.T("What to do"), Width: style.Fr(1), Quiet: true, Text: func(e *speechv1.WakeEngine) string {
				return kit.Or(e.GetFix(), e.GetAbout())
			}},
		},
		OnOpen:  func(e *speechv1.WakeEngine) { d.env.Show(e.GetTitle(), engineFacts(e, r)) },
		Actions: func(e *speechv1.WakeEngine) []kit.Action { return d.engineActions(e, r.GetEngine(), done) },
	}))
}

// engineFacts lists a wake-word engine's details.
func engineFacts(e *speechv1.WakeEngine, r *speechv1.ServicesReply) element.Node {
	picked := ""
	switch e.GetName() {
	case r.GetEngine():
		picked = kit.T("By you")
	case r.GetWaking():
		picked = kit.T("Automatically")
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("About"), Value: e.GetAbout()},
		kit.Fact{Label: kit.T("State"), Value: e.GetState()},
		kit.Fact{Label: kit.T("Picked"), Value: picked},
		kit.Fact{Label: kit.T("Problem"), Value: e.GetCause(), Tone: style.Warning},
		kit.Fact{Label: kit.T("What to do"), Value: e.GetFix()},
		kit.Fact{Label: kit.T("Runs on this computer"), Value: yesNo(e.GetSupported()), Hint: kit.T("This means the server's computer.")},
		kit.Fact{Label: kit.T("Installed"), Value: yesNo(e.GetInstalled())},
		kit.Fact{Label: kit.T("Accepts any phrase"), Value: yesNo(e.GetOpen())},
		kit.Fact{Label: kit.T("Access key"), Value: e.GetKeyEnv()},
		kit.Fact{Label: kit.T("Get a key at"), Value: e.GetKeyLink()},
		kit.Fact{Label: kit.T("Packages"), Value: e.GetExtra()},
		kit.Fact{Label: kit.T("Model file setting"), Value: e.GetModelSetting()},
		kit.Fact{Label: kit.T("Other names"), Value: strings.Join(e.GetAliases(), ", ")},
	)
}

// engineActions returns a wake-word engine's actions.
func (d desk) engineActions(e *speechv1.WakeEngine, chosen string, done func()) []kit.Action {
	installs := e.GetSupported() && (e.GetFetches() || e.GetExtra() != "")
	return []kit.Action{
		{Label: kit.T("Use it"), Key: "a", Primary: true, Disabled: chosen == e.GetName() || !e.GetSupported(), Run: func(ctx context.Context) error {
			return d.saveWake(ctx, &speechv1.SetWakeRequest{Profile: d.profile, Provider: proto.String(e.GetName())}, done)
		}},
		{Label: kit.T("Install"), Key: "i", Hidden: !installs, Do: func() { d.installEngine(e, done) }},
		{Label: kit.T("Set the key"), Key: "k", Hidden: e.GetKeyEnv() == "", Do: func() { d.setKey([]string{e.GetKeyEnv()}, e.GetKeyLink(), done) }},
		{Label: kit.T("Set the model file"), Key: "f", Hidden: e.GetModelSetting() == "", Do: d.settings(e.GetModelSetting()).Do},
		{Label: kit.T("Engine options"), Key: "s", Hidden: e.GetSection() == "", Do: d.settings(e.GetSection()).Do},
	}
}

// installEngine installs what a wake-word engine needs on the server's computer.
func (d desk) installEngine(e *speechv1.WakeEngine, done func()) {
	d.env.Task(kit.Task{Title: kit.T("Install %s", e.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The server is installing the engine's requirements"), 0, 0)
		stream, err := d.speech().InstallEngine(ctx, &speechv1.InstallEngineRequest{
			Profile: d.profile, Engine: e.GetName(), Session: d.session(), Surface: kit.Surface,
		})
		if err != nil {
			return err
		}
		var failed error
		err = kit.Each(stream, func(event *speechv1.InstallEngineEvent) {
			switch event := event.GetEvent().(type) {
			case *speechv1.InstallEngineEvent_Step:
				log.Line(event.Step)
			case *speechv1.InstallEngineEvent_Install:
				log.Say(style.Warning, declined(event.Install))
			case *speechv1.InstallEngineEvent_Error:
				failed = errors.New(event.Error)
			case *speechv1.InstallEngineEvent_Done:
				log.Say(style.Success, kit.T("The engine is installed."))
			}
		})
		if err != nil {
			return err
		}
		return failed
	}, Done: func(error) { done() }})
}
