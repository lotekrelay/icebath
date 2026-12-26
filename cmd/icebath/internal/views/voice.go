package views

import (
	"cmp"
	"context"
	"errors"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// voiceView shows the speech services, voice mode and the wake word.
func voiceView() View {
	return View{
		Target: "voice", Also: []string{"speech", "recognition", "wake"}, Title: "Voice",
		About: "Talk with the agent, and choose the services that read aloud, transcribe and hear the wake word", Group: GroupModels,
		Words:  "speech speak talk listen dictate microphone speaker tts stt transcribe wake word hands-free read aloud",
		Render: func(open Open) m.Node { return voicePage(open) },
	}
}

// The parts of the voice view, in the order it shows them.
const (
	voiceTalkTab      = "talk"
	voiceSpeakingTab  = "speaking"
	voiceListeningTab = "listening"
	voiceWakeTab      = "wake"
	voiceDevicesTab   = "devices"
)

// The settings the voice view changes in place, besides the settings sections it opens.
const (
	voiceSpeakReplies = "voice.speak_replies"
	voiceChatMode     = "voice.chat_mode"
	voiceSTTEnabled   = "stt.enabled"
	voiceWakeEnabled  = "wake_word.enabled"
	voiceWakeInput    = "wake_word.input_device"
	voiceHereInput    = "voice.here.input_device"
	voiceHereOutput   = "voice.here.output_device"
)

// voiceOpening says where the argument given to /voice, /speech, /recognition or /wake opens the view.
type voiceOpening struct {
	// profile is the profile after an "@", empty to show the window's profile
	profile string
	// tab is the part to show
	tab string
}

// voiceOpened reads the command name and argument the view was opened with: an "@profile", then the part of voice it is about.
func voiceOpened(name, argument string) voiceOpening {
	words := strings.Fields(argument)
	opening := voiceOpening{tab: voiceTalkTab}
	switch strings.ToLower(strings.TrimPrefix(name, "/")) {
	case "speech":
		opening.tab = voiceSpeakingTab
	case "recognition":
		opening.tab = voiceListeningTab
	case "wake":
		opening.tab = voiceWakeTab
	}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		opening.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return opening
	}
	switch strings.ToLower(words[0]) {
	case "speech", "speaking", "tts":
		opening.tab = voiceSpeakingTab
	case "recognition", "listening", "stt":
		opening.tab = voiceListeningTab
	case "wake":
		opening.tab = voiceWakeTab
	case "devices", "microphone", "speaker":
		opening.tab = voiceDevicesTab
	}
	return opening
}

// voiceProps configure each part of the voice view.
type voiceProps struct {
	// open closes the view and gives the argument it opened with, and profile is the profile it shows, empty to show the window's profile
	open    Open
	profile string
	// tabs are the parts of the view, tab the one that shows, and onTab switches to another
	tabs  []kit.Tab
	tab   string
	onTab func(id string)
	// services are the speech services and how ready each is, and reply is the voice settings and how ready each part is
	services kit.Load[*speechv1.ServicesReply]
	reply    kit.Load[*speechv1.VoiceReply]
	// tick increments on every explicit reload so tab-local loads refresh once without double-fetching on mount
	tick uint64
	// reload reads everything again
	reload func()
}

// frame returns a part's frame with the part's own actions and busy state, and the action that opens the part's settings section.
func (p voiceProps) frame(w *lang.Language, nav kit.Nav, section string, busy bool, actions ...kit.Action) kit.PageProps {
	actions = append(actions,
		kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(section) }},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: p.reload},
	)
	note := ""
	if p.profile != "" {
		note = w.T("profile %s", p.profile)
	}
	return kit.PageProps{Title: w.T("Voice"), Note: note, Tabs: p.tabs, Tab: p.tab, OnTab: p.onTab, Close: p.open.Close, Actions: actions,
		Busy: busy || p.services.Loading && p.services.Ready || p.reply.Loading && p.reply.Ready}
}

// voicePage draws the voice view: the part the user switched to, over the speech services and voice settings the server reports.
var voicePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	opening := m.UseMemo(c, func() voiceOpening { return voiceOpened(open.Name, open.Argument) }, open.Name, open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	tick, setTick := m.UseUpdater(c, uint64(0))
	services := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.ServicesReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Services(ctx, &speechv1.ServicesRequest{Profile: opening.profile})
	}, nil, opening.profile)
	reply := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.VoiceReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Voice(ctx, &speechv1.VoiceRequest{Profile: opening.profile})
	}, nil, opening.profile)
	reload := m.UseCallback(c, func() {
		services.Reload()
		reply.Reload()
		setTick(func(n uint64) uint64 { return n + 1 })
	})
	// Counts stay off the tabs, since how many services the server knows says nothing about how voice is doing.
	tabs := []kit.Tab{
		{ID: voiceTalkTab, Title: w.T("Voice mode")},
		{ID: voiceSpeakingTab, Title: w.T("Speaking")},
		{ID: voiceListeningTab, Title: w.As("noun", "Listening")},
		{ID: voiceWakeTab, Title: w.T("Wake word")},
		{ID: voiceDevicesTab, Title: w.T("Devices")},
	}
	props := voiceProps{open: open, profile: opening.profile, tabs: tabs, tab: tab, onTab: setTab, services: services, reply: reply, tick: tick, reload: reload}
	switch tab {
	case voiceSpeakingTab:
		return voiceServices(voiceServicesProps{voiceProps: props, kind: speechv1.Kind_KIND_VOICE}).Key(voiceSpeakingTab)
	case voiceListeningTab:
		return voiceServices(voiceServicesProps{voiceProps: props, kind: speechv1.Kind_KIND_RECOGNIZER}).Key(voiceListeningTab)
	case voiceWakeTab:
		return voiceWake(props)
	case voiceDevicesTab:
		return voiceDevicesPart(props)
	}
	return voiceTalk(props)
})

// voiceChoice is the microphone and the speaker on this computer that the window hears and plays on, empty to use the system default.
type voiceChoice struct {
	// microphone and speaker select the devices, in the form icebath.AudioDevice.Value gives
	microphone, speaker string
}

// voiceChosen reads the devices the window uses from the client's own settings.
func voiceChosen(prefs core.Prefs) voiceChoice {
	return voiceChoice{microphone: prefs.Microphone, speaker: prefs.Speaker}
}

// voiceSet saves value to the setting key of profile, the window's when empty, and returns what the server said about the change.
func voiceSet(ctx context.Context, conn core.Conn, profile, key string, value any) (string, error) {
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return "", err
	}
	answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: key, Value: encoded, Profile: profile})
	return answer.GetNote(), err
}

// voiceSaid tells the user what a change of voice said it did.
func voiceSaid(app *core.App, said string) {
	if strings.TrimSpace(said) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Voice"), Text: said})
	}
}

// voiceFixProps configure the action that removes what keeps a speech service from running.
type voiceFixProps struct {
	// nav, app, w and run belong to the window, and copy puts text on the clipboard
	nav  kit.Nav
	app  *core.App
	w    *lang.Language
	run  kit.Run
	copy func(text string)
	// profile is the service's profile, empty when the service belongs to the window's profile
	profile string
	// kind is what the service is, and title its name
	kind  speechv1.Kind
	title string
	// section is the service's settings section, and setup what it needs
	section string
	setup   *speechv1.Setup
	// hindrance is what keeps the service from running
	hindrance *speechv1.Hindrance
	// done hears that the fix changed something on the server
	done func()
}

// voiceFix returns the action that removes what keeps a speech service from running, by the hindrance's lack: an install, a key, a
// sign-in, a setting or a switch. When no client action removes the hindrance, the action is off and says why.
func voiceFix(p voiceFixProps) kit.Action {
	w := p.w
	h := p.hindrance
	action := kit.Action{Title: w.T("set up")}
	if h == nil {
		action.Off = w.T("This service is ready to run.")
		return action
	}
	switch h.GetLack() {
	case speechv1.Lack_LACK_INSTALL:
		action.Key, action.Title = "i", w.T("install")
		action.Off = off(h.GetInstall() == "", h.GetCause())
		// The install downloads and installs on the server's computer, so the user sees what runs before it does.
		action.Run = func() {
			p.nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Install %s?", cmp.Or(p.title, w.T("the service"))), Detail: h.GetInstall(),
					About:  w.T("icebath runs this command, which downloads what the service needs and installs it on the server's computer."),
					Action: w.T("Install"),
					Close:  close,
					Run: func(context.Context) error {
						p.nav.Command(h.GetInstall())
						return nil
					}})
			})
		}
	case speechv1.Lack_LACK_PROGRAM:
		action.Key, action.Title = "c", w.T("copy install command")
		action.Off = off(h.GetInstall() == "", h.GetCause())
		action.Run = func() {
			p.copy(h.GetInstall())
			p.app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Copied"),
				Text: w.T("Copied install command to clipboard. Run it on the server's computer.")})
		}
	case speechv1.Lack_LACK_KEY:
		keys := p.setup.GetKeys()
		action.Key, action.Title = "e", w.T("add key")
		action.Off = off(len(keys) == 0, h.GetCause())
		action.Run = func() { voiceAskKey(p.nav, p.app, w, p.profile, keys[0], p.setup.GetLink(), p.done) }
	case speechv1.Lack_LACK_SIGN_IN:
		action.Key, action.Title = "a", w.T("sign in")
		action.Run = func() { p.nav.Open("providers", cmp.Or(p.setup.GetSignInProvider(), p.setup.GetSignIn())) }
	case speechv1.Lack_LACK_SETUP:
		action.Off = off(p.section == "", h.GetCause())
		action.Run = func() { p.nav.Setting(p.section) }
	case speechv1.Lack_LACK_SWITCH:
		action.Title = w.T("turn the service on")
		if p.kind == speechv1.Kind_KIND_RECOGNIZER {
			action.Run = func() {
				p.run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
					said, err := voiceSet(ctx, conn, p.profile, voiceSTTEnabled, true)
					voiceSaid(p.app, said)
					return err
				}, p.done)
			}
		} else {
			action.Off = off(p.section == "", h.GetCause())
			action.Run = func() { p.nav.Setting(p.section) }
		}
	default:
		action.Off = h.GetCause()
	}
	return action
}

// voiceAskKey asks for the key a speech service reads from the profile variable named key, and saves it there. link is where the key
// is made, and done hears that it was saved.
func voiceAskKey(nav kit.Nav, app *core.App, w *lang.Language, profile, key, link string, done func()) {
	about := w.T("icebath keeps the key in the profile's variable %s, away from the settings file.", key)
	if link != "" {
		about = w.T("icebath keeps the key in the profile's variable %s, away from the settings file. You make a key at %s.", key, link)
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Key %s", key), About: about, Secret: true, Action: w.T("Save"), Close: close,
			Submit: func(ctx context.Context, typed string) error {
				typed = strings.TrimSpace(typed)
				if typed == "" {
					return errors.New(w.T("Paste the key first."))
				}
				said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
					return voiceSet(ctx, conn, profile, key, typed)
				})
				if err == nil {
					voiceSaid(app, said)
					if done != nil {
						done()
					}
				}
				return err
			}})
	})
}

// voiceStage says what a voice conversation does at a stage.
func voiceStage(w *lang.Language, stage speechv1.VoiceStage) string {
	switch stage {
	case speechv1.VoiceStage_VOICE_STAGE_IDLE:
		return w.T("Waiting for you to talk")
	case speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		return w.T("Waiting for the wake phrase")
	case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
		return w.T("Listening")
	case speechv1.VoiceStage_VOICE_STAGE_HEARING:
		return w.T("Hearing you")
	case speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING:
		return w.T("Transcribing")
	case speechv1.VoiceStage_VOICE_STAGE_THINKING:
		return w.T("Thinking about the reply")
	case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		return w.T("Reading the reply aloud")
	case speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		return w.T("Paused")
	}
	return ""
}

// voiceTrigger says what starts listening in a voice conversation.
func voiceTrigger(w *lang.Language, trigger speechv1.Trigger) string {
	switch trigger {
	case speechv1.Trigger_TRIGGER_OPEN:
		return w.T("Always listening")
	case speechv1.Trigger_TRIGGER_WAKE_SERVER, speechv1.Trigger_TRIGGER_WAKE_CLIENT:
		return w.T("After the wake phrase")
	case speechv1.Trigger_TRIGGER_PUSH, speechv1.Trigger_TRIGGER_UNSPECIFIED:
		return w.T("Push to talk")
	}
	return ""
}

// voiceStateTone returns the tone for how ready a speech service is.
func voiceStateTone(ready, inUse bool) core.Tone {
	if ready || inUse {
		return core.ToneGood
	}
	return core.ToneWarn
}

// voiceIf returns word when holds is set, and nothing otherwise.
func voiceIf(holds bool, word string) string {
	if holds {
		return word
	}
	return ""
}
