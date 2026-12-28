package voice

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// talking is the state of this program's conversation.
type talking struct {
	call    *icebath.Conversation // Nil until the first conversation is open
	opening bool                  // A conversation is being opened
	on      bool                  // The conversation is running
	pressed bool                  // The user has started talking and is not done yet
	failed  string                // Why the latest conversation did not open, or broke off
	tale    tale
}

// begin opens a conversation in a talk mode.
func (r *rig) begin(d desk, trigger speechv1.Trigger) {
	if now := r.talking.Get(); now.opening || now.on {
		return
	}
	r.talking.Set(talking{opening: true})
	set := r.setup.Get()
	start := set.start
	opts := icebath.VoiceOptions{
		Profile: d.profile, Session: d.session(), Microphone: set.microphone.value, Speaker: set.speaker.value,
		Speak: start.Speak, Continuous: start.Continuous, Fresh: start.Fresh, SpeakScope: start.GetSpeakScope(), ClientVAD: start.GetClientVad(),
		Endpointing: start.GetEndpointing(), Barging: start.GetBarging(), Transport: set.transport,
		Events: r.told,
	}
	open := r.env.Client.PushToTalk
	switch trigger {
	case speechv1.Trigger_TRIGGER_OPEN:
		open = r.env.Client.HandsFree
	case speechv1.Trigger_TRIGGER_WAKE_SERVER:
		open = r.env.Client.WakeWord
	}
	go func() {
		call, err := open(r.env.Life(), opts)
		if err != nil {
			r.talking.Update(func(t talking) talking { return talking{failed: kit.Said(err), tale: t.tale} })
			return
		}
		r.talking.Update(func(t talking) talking { t.call, t.opening, t.on = call, false, true; return t })
		<-call.Done()
		r.talking.Update(func(t talking) talking {
			t.on, t.pressed, t.failed = false, false, kit.Said(call.Err())
			return t
		})
		if ended := call.Ended(); ended != nil {
			words, tone := ending(ended)
			r.notify(tone, kit.T("Voice conversation"), words)
		} else if err := call.Err(); err != nil {
			r.notify(style.Danger, kit.T("Voice conversation"), kit.Said(err))
		}
	}()
}

// told handles a conversation event.
func (r *rig) told(e *speechv1.DuplexEvent) {
	if e.GetAudio() != nil {
		return
	}
	now := r.talking.Update(func(t talking) talking {
		t.tale = t.tale.tell(e)
		if e.GetState() != nil && !hears(t.tale.stage) {
			t.pressed = false
		}
		return t
	})
	if s := e.GetSubmitted(); s != nil {
		r.follow(s.GetSessionId(), now.tale.ready.GetProfile())
	}
}

// control sends the conversation a command.
func (r *rig) control(title string, do func(*icebath.Conversation) error) {
	if call := r.talking.Get().call; call != nil {
		r.ask(title, func() error {
			if err := do(call); err != nil && !errors.Is(err, icebath.ErrVoiceEnded) {
				return err
			}
			return nil
		})
	}
}

// press starts listening, and release stops listening and lets the server transcribe and answer the user's words.
func (r *rig) press() {
	r.talking.Update(func(t talking) talking { t.pressed = true; return t })
	r.control(kit.T("Talk"), (*icebath.Conversation).Press)
}

func (r *rig) release() {
	r.talking.Update(func(t talking) talking { t.pressed = false; return t })
	r.control(kit.T("Talk"), (*icebath.Conversation).Release)
}

// toggle starts or stops listening.
func (r *rig) toggle() {
	if t := r.talking.Get(); t.pressed || hears(t.tale.stage) {
		r.release()
	} else {
		r.press()
	}
}

// talkProps are the props of talkTab.
type talkProps struct {
	desk desk
	rig  *rig
}

// talkTab is a conversation on this computer's microphone and speaker.
var talkTab = component.New(func(c *state.Ctx, props talkProps) element.Node {
	now := state.Use(c, props.rig.talking)
	if now.on || now.opening {
		return live(props)
	}
	return prepare(props)
})

// prepare is the tab's content while no conversation is running: the ways to start a conversation, whether speech is ready, and how the
// last conversation went.
var prepare = component.New(func(c *state.Ctx, props talkProps) element.Node {
	d, r := props.desk, props.rig
	now := state.Use(c, r.talking)
	set := state.Use(c, r.setup)
	session := kit.UseSession(c)
	voice := useVoice(c, d, useChanges(c, d))
	mode := voice.Value.GetMode()

	actions := []kit.Action{
		{Label: kit.T("Push to talk"), Key: "p", Primary: true, Do: func() { r.begin(d, speechv1.Trigger_TRIGGER_PUSH) }},
		{Label: kit.T("Hands-free"), Key: "h", Primary: true, Do: func() { r.begin(d, speechv1.Trigger_TRIGGER_OPEN) }},
		{Label: kit.T("Wake word"), Key: "w", Primary: true, Do: func() { r.begin(d, speechv1.Trigger_TRIGGER_WAKE_SERVER) }},
		{Label: kit.T("Microphone"), Key: "m", Do: r.chooseMicrophone},
		{Label: kit.T("Speaker"), Key: "s", Do: r.chooseSpeaker},
		{Label: kit.T("Options"), Key: "o", Do: r.options},
		{Label: kit.T("Fine tuning"), Key: "f", Do: r.tune},
		{Label: kit.T("Connection"), Key: "n", Do: r.connection},
	}
	if voice.Loaded {
		actions = append(actions,
			d.flip(kit.T("Read replies aloud"), kit.T("Do not read replies aloud"), "a", keySpeak, mode.GetSpeak()),
			d.flip(kit.T("Listen again after a reply"), kit.T("Do not listen again after a reply"), "l", keyHandsFree, mode.GetHandsFree()),
			d.flip(kit.T("Let me interrupt replies"), kit.T("Do not let me interrupt replies"), "b", keyBargeIn, mode.GetBargeIn()))
	}
	actions = append(actions, d.settings("voice"))

	where := kit.T("Your first words start a new session because no session is open in the chat.")
	if d.session() != "" {
		where = kit.T("You are talking in the session open in the chat: %s.", kit.Or(session.Title, session.ID))
	}
	var failed, last element.Node
	if now.failed != "" {
		failed = kit.Banner(style.Danger, now.failed)
	}
	if len(now.tale.lines) > 0 {
		last = component.Col(component.Props{Style: kit.Fill}, kit.Strong(kit.T("The last conversation")), taleView(now.tale))
	}
	microphone, speaker := set.devices()
	return stack(toolbar(actions), kit.Quiet(where), failed,
		kit.Load(voice, func(v *speechv1.VoiceReply) element.Node {
			facts := append(readiness(v),
				kit.Fact{Label: kit.T("Microphone"), Value: microphone},
				kit.Fact{Label: kit.T("Speaker"), Value: speaker},
				kit.Fact{Label: kit.T("Options"), Value: set.words()})
			if last != nil {
				return stack(kit.Facts(facts...), last)
			}
			return scroll(kit.Facts(facts...), kit.Section(kit.T("How it listens"), kit.Facts(manners(v.GetMode())...)))
		}))
})

// readiness shows whether speech is ready in both directions, and what is missing.
func readiness(v *speechv1.VoiceReply) []kit.Fact {
	heard, spoken := v.GetRecognition(), v.GetSpeaking()
	recognizer := kit.Or(heard.GetTitle(), heard.GetProvider())
	if recognizer == "" || recognizer == "none" {
		recognizer = kit.T("None")
	}
	if !heard.GetEnabled() {
		recognizer = kit.T("Off")
	} else if heard.GetState() != "" {
		recognizer = kit.T("%s: %s", recognizer, heard.GetState())
	}
	speaker := kit.Or(spoken.GetTitle(), spoken.GetVoice())
	if speaker == "" || speaker == "none" {
		speaker = kit.T("None")
	}
	if spoken.GetState() != "" {
		speaker = kit.T("%s: %s", speaker, spoken.GetState())
	}
	return []kit.Fact{
		{Label: kit.T("Understands you with"), Value: recognizer, Tone: good(heard.GetEnabled() && heard.GetHindrance() == nil)},
		{Label: kit.T("Missing"), Value: hindranceWords(heard.GetHindrance()), Tone: style.Warning},
		{Label: kit.T("Speaks with"), Value: speaker, Tone: good(spoken.GetReady())},
		{Label: kit.T("Missing"), Value: hindranceWords(spoken.GetHindrance()), Tone: style.Warning},
	}
}

// hindranceWords explains what keeps a service from working, with the command that installs the missing part.
func hindranceWords(h *speechv1.Hindrance) string {
	if h.GetInstall() == "" {
		return h.GetCause()
	}
	return kit.T("%s (%s)", h.GetCause(), h.GetInstall())
}

// manners lists how a conversation listens and answers under the current settings.
func manners(m *speechv1.Mode) []kit.Fact {
	longest := kit.T("No limit")
	if m.GetMaxRecording() > 0 {
		longest = seconds(m.GetMaxRecording())
	}
	scope := kit.T("Every reply in the session")
	if m.GetSpeakScope() == "voice_only" {
		scope = kit.T("Replies to spoken messages")
	}
	return []kit.Fact{
		{Label: kit.T("Replies are read aloud"), Value: yesNo(m.GetSpeak())},
		{Label: kit.T("Which replies"), Value: scope},
		{Label: kit.T("Listens again after a reply"), Value: yesNo(m.GetHandsFree())},
		{Label: kit.T("You can interrupt replies"), Value: yesNo(m.GetBargeIn())},
		{Label: kit.T("Silence that ends your turn"), Value: seconds(m.GetSilenceDuration())},
		{Label: kit.T("Longest recording"), Value: longest},
		{Label: kit.T("Silent recordings before it ends"), Value: kit.Number(m.GetSilentLimit())},
		{Label: kit.T("Stop phrases"), Value: strings.Join(m.GetStopPhrases(), ", ")},
		{Label: kit.T("Post voice message transcripts"), Value: yesNo(m.GetEchoTranscripts())},
	}
}

// options asks how the next conversations differ from the settings.
func (r *rig) options() {
	r.env.Ask(kit.T("Options for the next conversations"), kit.FormProps{
		Message: r.setup.Get().start, Only: []string{"continuous", "speak", "speak_scope", "fresh", "client_vad"},
		Yes: kit.T("Apply"),
		Labels: map[string]string{
			"continuous": kit.T("Listen again after a reply"), "speak": kit.T("Read replies aloud"), "speak_scope": kit.T("Which replies"),
			"fresh": kit.T("A wake phrase starts a new session"), "client_vad": kit.T("Only the talk key ends my turn"),
		},
		Hints: map[string]string{
			"continuous": kit.T("If you do not set this, the settings decide."), "speak": kit.T("If you do not set this, the settings decide."),
			"fresh":      kit.T("If you do not set this, the settings decide."),
			"client_vad": kit.T("The server then does not detect the end of speech on its own. This is for push to talk."),
		},
		Choices: map[string][]kit.Choice{"speak_scope": {
			{Value: "all", Label: kit.T("Every reply in the session")}, {Value: "voice_only", Label: kit.T("Replies to spoken messages")},
		}},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			r.setup.Update(func(s setup) setup { s.start = m.(*speechv1.VoiceStart); return s })
			return nil
		},
	})
}

// tune asks how the server detects speech, and when talking interrupts a reply, in the next conversations.
func (r *rig) tune() {
	r.env.Ask(kit.T("Fine tuning for the next conversations"), kit.FormProps{
		Message: r.setup.Get().start, Only: []string{"endpointing", "barging"}, Yes: kit.T("Apply"),
		Labels: map[string]string{
			"endpointing": kit.T("Where speech ends"), "barging": kit.T("Interrupting a reply"),
			"endpointing.silence_threshold": kit.T("Loudness that counts as speech"), "endpointing.silence_seconds": kit.T("Silence that ends speech"),
			"endpointing.max_seconds": kit.T("Longest recording"), "endpointing.confirm_seconds": kit.T("Speech that confirms you are talking"),
			"endpointing.dip_seconds": kit.T("Gap that restarts the check"), "endpointing.wait_seconds": kit.T("Wait for the first word"),
			"endpointing.shortest_seconds": kit.T("Shortest recording"), "endpointing.silent_limit": kit.T("Silent recordings before it ends"),
			"endpointing.recognizer_endpoint": kit.T("The recognizer may end speech"),
			"barging.enabled":                 kit.T("Talking interrupts the reply"), "barging.grace_seconds": kit.T("Time without interruptions at the start"),
			"barging.multiplier": kit.T("Loudness above the noise"), "barging.calibration_ms": kit.T("Time to measure the noise"),
			"barging.trip_ms": kit.T("Speech that interrupts"), "barging.preroll_ms": kit.T("Speech kept from before the interruption"),
			"barging.closing_ms": kit.T("Silence that ends speech"), "barging.limit_seconds": kit.T("Longest recording"),
			"barging.playback_trigger": kit.T("Lowest loudness that interrupts"), "barging.trigger_ceiling": kit.T("Highest loudness needed"),
			"barging.echo_similarity": kit.T("Similarity that counts as an echo"),
		},
		Hints: map[string]string{
			"endpointing": kit.T("Anything you leave empty follows the settings."), "barging": kit.T("Anything you leave empty follows the settings."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			r.setup.Update(func(s setup) setup { s.start = m.(*speechv1.VoiceStart); return s })
			return nil
		},
	})
}

// connection asks how the next conversations send audio to the server.
func (r *rig) connection() {
	r.env.Choose(kit.Choosing{Title: kit.T("How audio reaches the server"), Options: []kit.Choice{
		{Value: strconv.Itoa(int(icebath.VoiceAuto)), Label: kit.T("Automatic"), About: kit.T("One stream, or single requests if that fails")},
		{Value: strconv.Itoa(int(icebath.VoiceDuplex)), Label: kit.T("One stream"), About: kit.T("Both directions on one connection")},
		{Value: strconv.Itoa(int(icebath.VoicePush)), Label: kit.T("Single requests"), About: kit.T("For a proxy that delays streams")},
	}, Pick: func(_ context.Context, value string) error {
		n, err := strconv.Atoi(value)
		if err == nil {
			r.setup.Update(func(s setup) setup { s.transport = icebath.VoiceTransport(n); return s })
		}
		return err
	}})
}

// overrides reports whether the user has overridden any settings. A form leaves its groups in the message even when nothing in them is
// set.
func (s setup) overrides() bool {
	rest := proto.Clone(s.start).(*speechv1.VoiceStart)
	ends, cuts := proto.Size(rest.GetEndpointing()), proto.Size(rest.GetBarging())
	rest.Endpointing, rest.Barging = nil, nil
	return proto.Size(rest)+ends+cuts > 0
}

// words summarizes the user's overrides.
func (s setup) words() string {
	said := kit.T("From the settings")
	if s.overrides() {
		said = kit.T("Custom")
	}
	switch s.transport {
	case icebath.VoiceDuplex:
		return kit.T("%s, with one stream", said)
	case icebath.VoicePush:
		return kit.T("%s, with single requests", said)
	}
	return said
}

// live shows the running conversation with its controls.
var live = component.New(func(c *state.Ctx, props talkProps) element.Node {
	env, r := props.desk.env, props.rig
	now := state.Use(c, r.talking)
	session := kit.UseSession(c)
	voice := useVoice(c, props.desk, useChanges(c, props.desk))
	stage := now.tale.stage
	paused := stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED
	talk := kit.T("Talk")
	if now.pressed || hears(stage) {
		talk = kit.T("Done talking")
	}
	pause := kit.Action{Label: kit.T("Pause"), Key: "p", Disabled: !now.on,
		Do: func() { r.control(kit.T("Pause"), (*icebath.Conversation).Pause) }}
	if paused {
		pause = kit.Action{Label: kit.T("Resume"), Key: "p", Primary: true,
			Do: func() { r.control(kit.T("Resume"), (*icebath.Conversation).Resume) }}
	}
	other := now.tale.session != "" && now.tale.session != session.ID
	actions := []kit.Action{
		{Label: talk, Key: "t", Primary: !paused, Disabled: !now.on || paused, Do: r.toggle},
		{Label: kit.T("Discard"), Key: "x", Disabled: !hears(stage), Do: func() {
			r.talking.Update(func(t talking) talking { t.pressed = false; return t })
			r.control(kit.T("Discard"), (*icebath.Conversation).Cancel)
		}},
		{Label: kit.T("Hush"), Key: "h", Disabled: stage != speechv1.VoiceStage_VOICE_STAGE_SPEAKING && stage != speechv1.VoiceStage_VOICE_STAGE_THINKING,
			Do: func() { r.control(kit.T("Hush"), (*icebath.Conversation).Hush) }},
		pause,
		{Label: kit.T("End"), Key: "e", Tone: style.Danger, Disabled: !now.on,
			Do: func() { r.control(kit.T("End"), (*icebath.Conversation).Stop) }},
		{Label: kit.T("Type a stop phrase"), Key: "y", Disabled: !now.on, Do: func() { r.stopPhrase() }},
		{Label: kit.T("Show the session"), Key: "o", Hidden: !other,
			Do: func() { env.OpenSession(now.tale.session, now.tale.ready.GetProfile()) }},
		{Label: kit.T("Details"), Key: "i", Disabled: now.tale.ready == nil, Do: func() { env.Show(kit.T("Conversation"), terms(now.tale)) }},
	}
	// The server opens a conversation even without a transcription service, and then refuses the user's words.
	var deaf element.Node
	if h := voice.Value.GetRecognition().GetHindrance(); h != nil {
		deaf = kit.Banner(style.Warning, kit.T("The server cannot understand you yet: %s", hindranceWords(h)))
	}
	return stack(toolbar(actions), deaf, pad(padProps{rig: r, now: now}), taleView(now.tale))
})

// stopPhrase asks for a phrase and ends the conversation if it is a stop phrase.
func (r *rig) stopPhrase() {
	call := r.talking.Get().call
	if call == nil {
		return
	}
	r.env.Prompt(kit.Prompt{
		Title: kit.T("Type a stop phrase"), Label: kit.T("Phrase"), Yes: kit.T("Say it"),
		Hint: kit.T("A phrase such as \"stop\" ends the conversation as if you had spoken it. Any other text does nothing."),
		Submit: func(ctx context.Context, text string) error {
			stop, stopped, err := call.StopPhrase(ctx, text)
			if err == nil {
				phraseTold(r.env, text, stop, stopped)
			}
			return err
		},
	})
}

// phraseTold shows in a toast whether a text is a stop phrase, and whether it ended the conversation.
func phraseTold(env *kit.Env, text string, stop, stopped bool) {
	switch {
	case stopped:
		env.Notify(style.Success, kit.T("The conversation is ending"), "")
	case stop:
		env.Notify(style.Success, kit.T("\"%s\" is a stop phrase", text), "")
	default:
		env.Notify(style.Neutral, kit.T("\"%s\" is not a stop phrase", text), "")
	}
}

// releases reports whether the terminal reports key releases.
func releases(env *kit.Env) bool {
	p := env.Program()
	return p == nil || p.Capabilities().KittyKeyboard
}

// padProps are the props of pad.
type padProps struct {
	rig *rig
	now talking
}

// tapMost is the longest press on the talk key that counts as a tap. In a terminal that does not report repeats, a press within
// repeatGap after the last press counts as a repeat from a held key.
const (
	tapMost   = 400 * time.Millisecond
	repeatGap = 600 * time.Millisecond
)

// pad shows the conversation's stage and works as the talk key. Holding it listens until it is released, and tapping it listens until
// the next tap. The space bar works while the pad has the focus, and the mouse works the same way.
var pad = component.New(func(c *state.Ctx, props padProps) element.Node {
	r, now := props.rig, props.now
	theme := state.Use(c, app.Theme)
	started, latest := state.UseRef(c, time.Time{}), state.UseRef(c, time.Time{})
	down := func() {
		if !now.on || now.tale.stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED {
			return
		}
		if t := r.talking.Get(); t.pressed || hears(t.tale.stage) {
			started.Current = time.Time{}
			r.release()
			return
		}
		started.Current = time.Now()
		r.press()
	}
	up := func() {
		if !started.Current.IsZero() && time.Since(started.Current) > tapMost {
			r.release()
		}
		started.Current = time.Time{}
	}
	words, tone := stageWords(now.tale.stage)
	if now.opening {
		words = kit.T("Opening the conversation")
	}
	hint := kit.T("Hold the space bar to talk, or tap it to start and tap it again when you are done.")
	if !releases(r.env) {
		hint = kit.T("Tap the space bar to talk, and tap it again when you are done. With the mouse, you can also hold this button down.")
	}
	switch {
	case now.opening:
		hint = kit.T("The server is getting its services ready.")
	case now.pressed || hears(now.tale.stage):
		hint = kit.T("Release or tap the space bar when you are done. Silence also ends your turn.")
	case now.tale.stage == speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		hint = kit.T("Say \"%s\", or use the space bar to talk without it.", now.tale.ready.GetPhrase())
	case now.tale.stage == speechv1.VoiceStage_VOICE_STAGE_SPEAKING && now.tale.ready.GetBarging().GetEnabled():
		hint = kit.T("Start talking to interrupt the reply.")
	case now.tale.stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		hint = kit.T("Listening and speaking are paused until you resume.")
	}
	// The terminal reports key releases only on request.
	return app.Window(app.WindowProps{Modes: app.Modes{
		Keyboard: app.KeyboardReleases | app.KeyboardAlternates | app.KeyboardText | app.KeyboardAll,
	}}, component.Col(component.Props{
		ID: "talk-pad", Label: words, Role: "button", Focusable: true, AutoFocus: true,
		Style: style.Style{
			Padding: style.XY(2, 0), FlexShrink: style.Off, AlignItems: style.Center,
			Surface: style.Surface{Material: style.Tint, Tone: tone},
			Border:  style.Border{Frame: style.FrameRounded},
			When:    style.When{style.Focused: {Border: style.Border{Color: theme.BorderFocused}}},
		},
		Listeners: event.Listeners{Handlers: event.Handlers{
			OnKeyDown: func(ev *event.KeyEvent) {
				if !ev.Matches("space") {
					return
				}
				ev.StopPropagation()
				ev.PreventDefault()
				held := ev.Repeat
				if !releases(r.env) {
					held = time.Since(latest.Current) < repeatGap
				}
				latest.Current = time.Now()
				if !held {
					down()
				}
			},
			OnKeyUp: func(ev *event.KeyEvent) {
				if ev.Matches("space") {
					ev.StopPropagation()
					up()
				}
			},
			OnMouseDown: func(*event.MouseEvent) { down() },
			OnMouseUp:   func(*event.MouseEvent) { up() },
		}},
	}, kit.Strong(words), kit.Quiet(hint)))
})
