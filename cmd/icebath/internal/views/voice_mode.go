package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// voiceTalk draws voice mode: this window's conversation, live while it runs, with the ways to start, talk, hush and stop it, the
// voice mode settings, the live voice service, voice mode on the server's computer, and every open conversation in the profile.
var voiceTalk = m.Component(func(c *m.Ctx, p voiceProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	voice := m.UseStore(c, app.Voice)
	talk := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.TalkReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Talk(ctx, &speechv1.TalkRequest{Profile: p.profile})
	}, nil, p.profile, p.tick)
	here := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.HereState, error) {
		return speechv1connect.NewVoiceServiceClient(conn).HereStatus(ctx, &speechv1.HereStatusRequest{Profile: p.profile})
	}, nil, p.profile, p.tick)
	conversations := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*speechv1.Conversation, error) {
		answer, err := speechv1connect.NewVoiceServiceClient(conn).Conversations(ctx, &speechv1.ConversationsRequest{Profile: p.profile})
		return answer.GetConversations(), err
	}, nil, p.profile, voice.Mode, voice.Starting, p.tick)
	direct := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.DirectReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Direct(ctx, &speechv1.DirectRequest{Profile: p.profile})
	}, nil, p.profile, p.tick)
	conversation := here.Value.GetConversation()
	hereStage, followed := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(speechv1.VoiceStage)) func() {
		client := app.Client()
		if client == nil || conversation == "" {
			return nil
		}
		return client.FollowConversation(ctx, conversation, func(event *speechv1.DuplexEvent) {
			switch {
			case event.GetState() != nil:
				each(event.GetState().GetStage())
			case event.GetEnded() != nil:
				here.Reload()
				conversations.Reload()
			}
		}, icebath.FollowOptions{}).Stop
	}, conversation)

	reload := p.reload
	mode := p.reply.Value.GetMode()
	on := voice.On()
	pressed := voice.Stage == speechv1.VoiceStage_VOICE_STAGE_LISTENING || voice.Stage == speechv1.VoiceStage_VOICE_STAGE_HEARING
	start := kit.Action{Key: "space", Title: w.T("start"), Main: !on, Run: func() { app.Talk(core.VoicePush) }}
	if on {
		start = kit.Action{Key: "space", Title: w.T("stop"), Run: app.StopVoice}
	}
	speakTitle := w.T("read replies aloud")
	if mode.GetSpeak() {
		speakTitle = w.T("stop reading aloud")
	}
	liveTitle := w.T("live voice style")
	if mode.GetChatMode() == "live" {
		liveTitle = w.T("step by step style")
	}
	setting := func(key string, value any) func() {
		return func() {
			run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
				said, err := voiceSet(ctx, conn, p.profile, key, value)
				voiceSaid(app, said)
				return err
			}, reload)
		}
	}
	nextStyle := "live"
	if mode.GetChatMode() == "live" {
		nextStyle = "chained"
	}
	// While voice mode is off, the buttons start it in each way it hears you. While it is on, they talk, hush and stop, and switching
	// how it hears you stays a key away. The settings of voice mode stay a key away too, and in the list of everything the view can do.
	actions := []kit.Action{
		start,
		{Key: "enter", Title: w.T("talk"), Main: on && voice.Mode == core.VoicePush, Run: app.Press, Quiet: !on,
			Off: off(!on || voice.Mode != core.VoicePush || voice.Starting, w.T("Start push to talk first."))},
		{Key: "p", Title: w.T("push to talk"), Quiet: true, Off: off(voice.Mode == core.VoicePush, w.T("Push to talk runs already.")),
			Run: func() { app.Talk(core.VoicePush) }},
		{Key: "h", Title: w.T("hands-free"), Quiet: on, Off: off(voice.Mode == core.VoiceOpen, w.T("Hands-free talk runs already.")),
			Run: func() { app.Talk(core.VoiceOpen) }},
		{Key: "w", Title: w.T("wake word"), Quiet: on, Off: off(voice.Mode == core.VoiceWake, w.T("The wake word listens already.")),
			Run: func() { app.Talk(core.VoiceWake) }},
		{Key: "x", Title: w.T("hush"), Run: app.Hush, Quiet: voice.Stage != speechv1.VoiceStage_VOICE_STAGE_SPEAKING,
			Off: off(voice.Stage != speechv1.VoiceStage_VOICE_STAGE_SPEAKING, w.T("Nothing is read aloud right now."))},
		{Key: "a", Title: speakTitle, Quiet: true, Run: setting(voiceSpeakReplies, !mode.GetSpeak())},
		{Key: "l", Title: liveTitle, Quiet: true, Run: setting(voiceChatMode, nextStyle)},
		{Key: "v", Title: w.T("live service"), Quiet: true, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return voiceChooser(voiceChooserProps{profile: p.profile, kind: speechv1.Kind_KIND_TALKER, services: p.services.Value.GetTalkers(),
					chosen: p.services.Value.GetTalker(), automatic: p.services.Value.GetTalking(), done: reload, close: close})
			})
		}},
		{Key: "t", Title: w.T("check a stop phrase"), Quiet: true, Run: func() { voiceCheckPhrase(nav, app, w, p.profile) }},
	}
	if pressed && voice.Mode == core.VoicePush {
		actions[1] = kit.Action{Key: "enter", Title: w.T("done talking"), Main: true, Run: app.Release}
	}
	page := p.frame(w, nav, "voice", run.Busy, actions...)
	if !p.reply.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: p.reply.Problem == "", Problem: p.reply.Problem}))
	}

	stage := voiceStage(w, voice.Stage)
	if voice.Starting {
		stage = w.T("Starting")
	}
	heading := kit.Heading(th, w.T("Voice mode is off"),
		w.T("Talk with the agent in the session this window shows: push to talk, talk hands-free, or wake it with the phrase."))
	if on {
		heading = kit.Heading(th, w.T("Voice mode is on"), cmp.Or(stage, voiceModeWord(w, voice.Mode)))
	}
	// The page's sheets share one name column, so their values start in one column. The facts about this window's conversation show
	// only while it has something to say.
	now := []kit.Fact{
		{Name: w.T("Hears you"), Value: voiceModeWord(w, voice.Mode)},
		{Name: w.T("Now"), Value: stage},
		{Name: w.T("Heard"), Value: kit.OneLine(voice.Hearing), Code: true},
		{Name: w.T("Wake phrase"), Value: voice.Phrase},
		{Name: w.T("Last said"), Value: voice.Said},
	}
	settings := voiceModeFacts(w, mode, direct.Value)
	width := kit.FactsWidth(now, settings)
	parts := []m.Node{heading}
	if slices.ContainsFunc(now, func(fact kit.Fact) bool { return strings.TrimSpace(fact.Value) != "" }) {
		parts = append(parts, kit.FactsWide(now, width))
	}
	parts = append(parts,
		kit.Buttons("voice-talk-act", actions...),
		kit.Part(th, w.T("How voice mode runs"), kit.FactsWide(settings, width)),
		kit.Part(th, w.T("Live voice"), voiceLivePart(voiceLiveProps{talk: talk, services: p.services.Value, width: width})),
		voiceHerePart(voiceHereProps{profile: p.profile, here: here, stage: hereStage, followed: followed, done: reload, width: width}),
	)
	if lines := voiceConversationLines(conversations.Value, conversations.Reload); len(lines) > 0 {
		parts = append(parts, kit.Part(th, w.T("Open conversations"), lines...))
	}
	return kit.Page(page, kit.Scroll("voice-talk", parts...))
})

// voiceModeWord says how this window's voice conversation hears the user.
func voiceModeWord(w *lang.Language, mode string) string {
	switch mode {
	case core.VoicePush:
		return w.T("Push to talk")
	case core.VoiceOpen:
		return w.T("Hands-free")
	case core.VoiceWake:
		return w.T("After the wake phrase")
	}
	return ""
}

// voiceModeFacts lists the settings voice mode runs with, and whether this window calls the speech services itself.
func voiceModeFacts(w *lang.Language, mode *speechv1.Mode, direct *speechv1.DirectReply) []kit.Fact {
	scope := w.T("Every reply")
	if mode.GetSpeakScope() == "voice_only" {
		scope = w.T("Replies to what you said aloud")
	}
	style := w.T("Step by step: record, transcribe, reply, read aloud")
	if mode.GetChatMode() == "live" {
		style = w.T("A live voice model talks with you")
	}
	barge := w.OnOff(mode.GetBargeIn())
	if mode.GetBargeIn() {
		barge = w.T("On, %s seconds after a reply starts, at %s times the background noise", w.Number(mode.GetBargeInGrace()),
			w.Number(mode.GetBargeInMultiplier()))
	}
	longest := w.T("No limit")
	if most := mode.GetMaxRecording(); most > 0 {
		longest = w.T("%s seconds", w.Number(most))
	}
	return []kit.Fact{
		{Name: w.As("noun", "Read aloud"), Value: w.OnOff(mode.GetSpeak())},
		{Name: w.T("Which replies"), Value: scope},
		{Name: w.T("Style"), Value: style},
		{Name: w.T("Hands-free"), Value: w.OnOff(mode.GetHandsFree())},
		{Name: w.T("Talking over a reply"), Value: barge},
		{Name: w.T("Silence that ends talk"), Value: w.T("%s seconds", w.Number(mode.GetSilenceDuration()))},
		{Name: w.T("Counts as silence below"), Value: w.Number(mode.GetSilenceThreshold())},
		{Name: w.T("Longest recording"), Value: longest},
		{Name: w.T("Silent tries that end it"), Value: w.Number(mode.GetSilentLimit())},
		{Name: w.T("Stop phrases"), Value: w.List(mode.GetStopPhrases()...)},
		{Name: w.T("Transcripts in the chat"), Value: w.OnOff(mode.GetEchoTranscripts())},
		{Name: w.T("Apps call services"), Value: voiceDirectWord(w, mode.GetClientDirect())},
		{Name: w.T("This window transcribes"), Value: voiceRoute(w, direct.GetRecognition())},
		{Name: w.T("This window reads aloud"), Value: voiceRoute(w, direct.GetSpeaking())},
	}
}

// voiceDirectWord says whether apps may call the online speech services themselves with the profile's keys.
func voiceDirectWord(w *lang.Language, direct bool) string {
	if direct {
		return w.T("Directly, with the profile's keys")
	}
	return w.T("Through the server")
}

// voiceRoute says how this window reaches one speech direction: directly or through the server, and why.
func voiceRoute(w *lang.Language, route *speechv1.Route) string {
	switch {
	case route == nil:
		return ""
	case route.GetDirect():
		return w.T("Directly with %s", cmp.Or(route.GetProvider(), route.GetBaseUrl()))
	case route.GetReason() != "":
		return w.T("Through the server. %s", route.GetReason())
	}
	return w.T("Through the server")
}

// voiceLiveProps configure the part about the live voice service.
type voiceLiveProps struct {
	// talk is the live voice report, and services are the speech services, including live voice services
	talk     kit.Load[*speechv1.TalkReply]
	services *speechv1.ServicesReply
	// width is the room its facts' names take, so they line up with the page's other facts
	width int
}

// voiceLivePart draws the live voice service: which one answers, its model and voice, and what keeps a live session from opening.
var voiceLivePart = m.Component(func(c *m.Ctx, p voiceLiveProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	talk := p.talk.Value
	if !p.talk.Ready {
		if p.talk.Problem != "" {
			return m.Text(p.talk.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
		}
		return m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	}
	opens := w.T("yes")
	if !talk.GetAvailable() {
		opens = cmp.Or(talk.GetReason(), w.T("no"))
	}
	var service *speechv1.Service
	for _, talker := range p.services.GetTalkers() {
		if talker.GetName() == talk.GetService() {
			service = talker
		}
	}
	// The reason a live session cannot open says what stops it, so the cause only shows on its own when that reason is missing.
	held := ""
	if talk.GetReason() == "" {
		held = talk.GetHindrance().GetCause()
	}
	nodes := []m.Node{kit.FactsWide([]kit.Fact{
		{Name: w.T("Service"), Value: cmp.Or(talk.GetTitle(), talk.GetService())},
		{Name: w.T("Can open"), Value: opens, Tone: llamacppToneIf(!talk.GetAvailable(), core.ToneWarn)},
		{Name: w.T("Model"), Value: talk.GetModel(), Code: true},
		{Name: w.As("speaking voice", "Voice"), Value: talk.GetVoice()},
		{Name: w.T("Held back by"), Value: held, Tone: core.ToneWarn},
	}, p.width)}
	if talk.GetHindrance() != nil {
		fix := voiceFix(voiceFixProps{nav: nav, app: app, w: w, run: run, copy: clip.Copy, kind: speechv1.Kind_KIND_TALKER, section: service.GetSection(),
			title: kit.OneLine(cmp.Or(talk.GetTitle(), talk.GetService())), setup: service.GetSetup(), hindrance: talk.GetHindrance(), done: p.talk.Reload})
		fix.Key = ""
		if fix.Run != nil {
			nodes = append(nodes, kit.Buttons("voice-live-fix", fix))
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// voiceHereProps configure the part about voice mode on the server's computer.
type voiceHereProps struct {
	// profile is the profile the view shows, empty when the view shows the window's profile
	profile string
	// here is the report on voice mode on the server's computer, stage is the stage its conversation reports, and followed says the
	// conversation reported a stage
	here     kit.Load[*speechv1.HereState]
	stage    speechv1.VoiceStage
	followed bool
	// done hears that voice mode here started or stopped
	done func()
	// width is the room its facts' names take, so they line up with the page's other facts
	width int
}

// voiceHerePart draws voice mode on the server's own microphone and speakers: whether it runs and where, its stage live, what keeps it
// from running, and the ways to start, steer and stop it.
var voiceHerePart = m.Component(func(c *m.Ctx, p voiceHereProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	here := p.here.Value
	if !p.here.Ready {
		if p.here.Problem != "" {
			return kit.Part(th, w.T("Voice mode on the server's computer"), m.Text(p.here.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
		}
		return nil
	}
	stage := here.GetStage()
	if p.followed {
		stage = p.stage
	}
	running := here.GetRunning()
	conversation := here.GetConversation()
	control := func(kind speechv1.ControlKind) func() {
		return func() {
			run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error { return voicePush(ctx, conn, w, conversation, kind) }, p.here.Reload)
		}
	}
	var actions []kit.Action
	if running {
		if here.GetTrigger() == speechv1.Trigger_TRIGGER_PUSH {
			actions = append(actions,
				kit.Action{Title: w.T("listen there"), Main: true, Run: control(speechv1.ControlKind_CONTROL_KIND_BEGIN)},
				kit.Action{Title: w.T("done there"), Run: control(speechv1.ControlKind_CONTROL_KIND_END)},
			)
		}
		if stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED {
			actions = append(actions, kit.Action{Title: w.T("resume there"), Run: control(speechv1.ControlKind_CONTROL_KIND_RESUME)})
		} else {
			actions = append(actions, kit.Action{Title: w.T("pause there"), Run: control(speechv1.ControlKind_CONTROL_KIND_PAUSE)})
		}
		actions = append(actions, kit.Action{Title: w.T("stop there"), Danger: true, Run: func() {
			nav.Ask(func(close func()) m.Node { return voiceHereStop(voiceHereStopProps{done: p.done, close: close}) })
		}})
	} else {
		actions = append(actions, kit.Action{Title: w.T("start there"), Main: true, Off: off(!here.GetAvailable(), cmp.Or(here.GetHint(),
			w.T("Voice mode cannot run on the server's computer with the current settings."))), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return voiceHereStart(voiceHereStartProps{profile: p.profile, done: p.done, close: close})
			})
		}})
	}
	if session := here.GetSessionId(); session != "" {
		actions = append(actions, kit.Action{Title: w.T("show its session"), Run: func() { nav.Session(session) }})
	}
	state := w.T("Not running")
	if running {
		state = cmp.Or(voiceStage(w, stage), w.T("Running"))
	}
	silent := ""
	if here.GetSilent() {
		silent = w.T("The microphone hears only silence.")
	}
	var problems []string
	for _, problem := range here.GetProblems() {
		problems = append(problems, strings.TrimSpace(problem.GetCause()+". "+problem.GetFix()))
	}
	nodes := []m.Node{
		kit.FactsWide([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: llamacppToneIf(running, core.ToneGood)},
			{Name: w.T("What to fix"), Value: here.GetHint(), Tone: core.ToneWarn},
			{Name: w.T("Microphone"), Value: voiceDeviceWord(w, here.GetInput().GetName(), here.GetInput().GetError(), w.T("The default microphone"))},
			{Name: w.T("Speaker"), Value: voiceDeviceWord(w, here.GetOutput().GetName(), here.GetOutput().GetError(), w.T("The default speaker"))},
			{Name: w.T("Listens"), Value: voiceTrigger(w, here.GetTrigger())},
			{Name: w.T("Wake phrase"), Value: here.GetPhrase()},
			{Name: w.T("Silence"), Value: silent, Tone: core.ToneWarn},
			{Name: w.T("Profile"), Value: here.GetProfile()},
			{Name: w.T("Starts with the server"), Value: w.OnOff(here.GetEnabled())},
		}, p.width),
	}
	if items := kit.Items(th, core.ToneWarn, problems...); items != nil {
		nodes = append(nodes, items)
	}
	if items := kit.Items(th, core.ToneInfo, here.GetNotices()...); items != nil {
		nodes = append(nodes, items)
	}
	nodes = append(nodes, kit.Buttons("voice-here-act", actions...))
	return kit.Part(th, w.T("Voice mode on the server's computer"), nodes...)
})

// voiceDeviceWord returns the device a listener resolved, why the device could not be resolved, or fallback when the system default
// is in use.
func voiceDeviceWord(w *lang.Language, name, failed, fallback string) string {
	switch {
	case failed != "":
		return w.T("%s. %s", cmp.Or(name, fallback), failed)
	case name != "":
		return name
	}
	return fallback
}

// voicePush sends one control into the open conversation id, and says why the conversation did not take it.
func voicePush(ctx context.Context, conn core.Conn, w *lang.Language, id string, kind speechv1.ControlKind) error {
	answer, err := speechv1connect.NewVoiceServiceClient(conn).Push(ctx, &speechv1.PushRequest{Conversation: id,
		Request: &speechv1.DuplexRequest{Part: &speechv1.DuplexRequest_Control{Control: &speechv1.Control{Kind: kind}}}})
	if err != nil {
		return err
	}
	switch {
	case answer.GetOk():
		return nil
	case answer.GetRefusal() == speechv1.PushRefusal_PUSH_REFUSAL_ENDED:
		return errors.New(w.T("The conversation ended."))
	case answer.GetRefusal() == speechv1.PushRefusal_PUSH_REFUSAL_UNKNOWN:
		return errors.New(w.T("The server no longer knows the conversation."))
	}
	return errors.New(w.T("The conversation did not take the control."))
}

// voiceHereStartProps configure the form that starts voice mode on the server's computer.
type voiceHereStartProps struct {
	// profile is the profile voice mode uses there, empty to use the window's profile
	profile string
	// done hears that it started, and close closes the form
	done, close func()
}

// voiceHereStart asks how voice mode on the server's computer runs, from its microphones and speakers, and starts it.
var voiceHereStart = m.Component(func(c *m.Ctx, p voiceHereStartProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	devices := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (voiceServerDevices, error) {
		return voiceReadDevices(ctx, conn, p.profile)
	}, nil)
	microphones := []kit.Option{{Value: "", Title: w.T("As the settings say")}}
	for _, microphone := range devices.Value.microphones.GetMicrophones() {
		microphones = append(microphones, kit.Option{Value: microphone.GetValue(), Title: cmp.Or(microphone.GetName(), microphone.GetValue()),
			About: microphone.GetHost(), Badge: voiceIf(microphone.GetDefault(), w.T("default"))})
	}
	speakers := []kit.Option{{Value: "", Title: w.T("As the settings say")}}
	for _, speaker := range devices.Value.speakers.GetSpeakers() {
		speakers = append(speakers, kit.Option{Value: speaker.GetValue(), Title: cmp.Or(speaker.GetName(), speaker.GetValue()),
			About: speaker.GetHost(), Badge: voiceIf(speaker.GetDefault(), w.T("default"))})
	}
	sessions := []kit.Option{{Value: "", Title: w.T("As the settings say")}}
	if shown != "" {
		sessions = append(sessions, kit.Option{Value: shown, Title: w.T("The session this window shows")})
	}
	return kit.Form(kit.FormProps{
		Title: w.T("Start voice mode on the server's computer"), Action: w.T("Start"), Close: p.close,
		About: w.T("Voice mode there hears the server's own microphone and plays on its own speaker, with no client. " +
			"Loading the wake word engine can take minutes."),
		Fields: []kit.Field{
			{Key: "trigger", Label: w.T("Listens"), Kind: kit.FieldChoice, Options: []kit.Option{
				{Value: "", Title: w.T("As the settings say")},
				{Value: "wake", Title: w.T("After the wake phrase")},
				{Value: "open", Title: w.T("Always listening")},
				{Value: "push", Title: w.T("When a client tells it to")},
			}},
			{Key: "microphone", Label: w.T("Microphone"), Kind: kit.FieldChoice, Options: microphones},
			{Key: "speaker", Label: w.T("Speaker"), Kind: kit.FieldChoice, Options: speakers},
			{Key: "session", Label: w.T("Session"), Kind: kit.FieldChoice, Options: sessions},
			{Key: "persist", Label: w.T("Start it with the server from now on, with these choices"), Kind: kit.FieldToggle, Value: "true"},
		},
		Submit: func(ctx context.Context, values map[string]string) error {
			trigger := speechv1.Trigger_TRIGGER_UNSPECIFIED
			switch values["trigger"] {
			case "wake":
				trigger = speechv1.Trigger_TRIGGER_WAKE_SERVER
			case "open":
				trigger = speechv1.Trigger_TRIGGER_OPEN
			case "push":
				trigger = speechv1.Trigger_TRIGGER_PUSH
			}
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.HereState, error) {
				return speechv1connect.NewVoiceServiceClient(conn).StartHere(ctx, &speechv1.HereStartRequest{Profile: p.profile, Trigger: trigger,
					InputDevice: values["microphone"], OutputDevice: values["speaker"], SessionId: values["session"], Persist: values["persist"] == "true",
					RequestId: uuid.NewString()})
			})
			if err == nil {
				p.done()
			}
			return err
		},
	})
})

// voiceHereStopProps configure the form that stops voice mode on the server's computer.
type voiceHereStopProps struct {
	// done hears that it stopped, and close closes the form
	done, close func()
}

// voiceHereStop asks whether voice mode on the server's computer stops for good, and stops it.
var voiceHereStop = m.Component(func(c *m.Ctx, p voiceHereStopProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	return kit.Form(kit.FormProps{
		Title: w.T("Stop voice mode on the server's computer?"), Action: w.T("Stop"), Close: p.close,
		About:  w.T("The conversation there ends. It starts again with the server unless you keep it from doing so."),
		Fields: []kit.Field{{Key: "persist", Label: w.T("Keep it from starting with the server"), Kind: kit.FieldToggle, Value: "true"}},
		Submit: func(ctx context.Context, values map[string]string) error {
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.HereState, error) {
				return speechv1connect.NewVoiceServiceClient(conn).StopHere(ctx, &speechv1.HereStopRequest{Persist: values["persist"] == "true",
					RequestId: uuid.NewString()})
			})
			if err == nil {
				p.done()
			}
			return err
		},
	})
})

// voiceConversationLines draws each open conversation in the profile, with the ways to show its session and to stop it. done hears
// that one was stopped.
func voiceConversationLines(conversations []*speechv1.Conversation, done func()) []m.Node {
	lines := make([]m.Node, 0, len(conversations))
	for _, conversation := range conversations {
		lines = append(lines, voiceConversationLine(voiceConversationProps{conversation: conversation, done: done}).Key(conversation.GetId()))
	}
	return lines
}

// voiceConversationProps configure one open conversation's line.
type voiceConversationProps struct {
	// conversation is the conversation
	conversation *speechv1.Conversation
	// done hears that it was stopped
	done func()
}

// voiceConversationLine draws one open conversation: where it runs, its stage and how long it runs, with its session and a way to stop it.
var voiceConversationLine = m.Component(func(c *m.Ctx, p voiceConversationProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	conv := p.conversation
	where := cmp.Or(conv.GetSurface(), w.T("A client"))
	if conv.GetHere() {
		where = w.T("The server's computer")
	}
	var words []string
	for _, part := range []string{voiceStage(w, conv.GetStage()), voiceTrigger(w, conv.GetTrigger()), conv.GetProfile()} {
		if part != "" {
			words = append(words, part)
		}
	}
	if started := conv.GetStartedMs(); started > 0 {
		words = append(words, w.T("since %s", kit.Since(w, time.UnixMilli(started))))
	}
	if conv.GetParked() {
		words = append(words, w.T("waiting for its client to come back"))
	}
	actions := []kit.Action{{Title: w.T("stop"), Danger: true, Run: func() {
		run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
			return voicePush(ctx, conn, w, conv.GetId(), speechv1.ControlKind_CONTROL_KIND_STOP)
		}, p.done)
	}}}
	if session := conv.GetSessionId(); session != "" {
		actions = append([]kit.Action{{Title: w.T("show session"), Run: func() { nav.Session(session) }}}, actions...)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).MarginTRBL(0, 0, 1, 0)},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text(where, kit.Line().FGColor(th.FG).Shrink(1).MinW(8)),
			m.Text(strings.Join(words, ", "), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		),
		kit.Buttons("voice-conversation-"+conv.GetId(), actions...),
	)
})

// voiceCheckPhrase asks for text and says whether it is one of the profile's stop phrases, which end voice mode when said alone.
func voiceCheckPhrase(nav kit.Nav, app *core.App, w *lang.Language, profile string) {
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Check a stop phrase"), Action: w.T("Check"), Close: close,
			About: w.T("A stop phrase said or typed on its own ends voice mode."),
			Submit: func(ctx context.Context, typed string) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.StopPhraseReply, error) {
					return speechv1connect.NewVoiceServiceClient(conn).StopPhrase(ctx, &speechv1.StopPhraseRequest{Profile: profile, Text: typed,
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				text := w.T("\"%s\" is not a stop phrase.", strings.TrimSpace(typed))
				if answer.GetStop() {
					text = w.T("\"%s\" is a stop phrase: said or typed alone, it ends voice mode.", strings.TrimSpace(typed))
				}
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Voice"), Text: text})
				return nil
			}})
	})
}

// voiceChooserProps configure the picker for a speech service.
type voiceChooserProps struct {
	// profile is the profile to change the choice in, empty to change the window's profile
	profile string
	// kind is what the services do, services lists them, chosen is the service in the settings, and automatic is Automatic's pick
	kind      speechv1.Kind
	services  []*speechv1.Service
	chosen    string
	automatic string
	// done hears that the choice changed, and close closes the picker
	done, close func()
}

// voiceChooser lists one kind's services with Automatic first, and chooses the service the user picks.
var voiceChooser = m.Component(func(c *m.Ctx, p voiceChooserProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	automatic := w.T("The first service that is ready")
	if p.automatic != "" {
		automatic = w.T("Now %s", p.automatic)
	}
	options := []kit.Option{{Value: "", Title: w.T("Automatic"), About: automatic}}
	for _, service := range p.services {
		badge := service.GetState()
		options = append(options, kit.Option{Value: service.GetName(), Title: kit.OneLine(cmp.Or(service.GetTitle(), service.GetName())),
			About: kit.OneLine(service.GetAbout()), Badge: badge})
	}
	title := w.T("Live voice service")
	switch p.kind {
	case speechv1.Kind_KIND_VOICE:
		title = w.T("Voice that reads aloud")
	case speechv1.Kind_KIND_RECOGNIZER:
		title = w.T("Transcription service")
	}
	return kit.Pick(kit.PickProps{
		Title: title, Options: options, Current: p.chosen, Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.ChooseResponse, error) {
				return speechv1connect.NewSpeechServiceClient(conn).Choose(ctx, &speechv1.ChooseRequest{Profile: p.profile, Kind: p.kind, Service: value})
			})
			if err == nil {
				p.done()
			}
			return err
		},
	})
})
