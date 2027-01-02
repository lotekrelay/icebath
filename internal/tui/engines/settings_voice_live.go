package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// voiceDevice is a microphone or speaker of the server's computer.
type voiceDevice interface {
	GetName() string
	GetHost() string
	GetValue() string
	GetDefault() bool
	GetSelected() bool
}

// voiceDeviceRow renders one device setting as a select, with the server's warning about it.
func voiceDeviceRow[D voiceDevice](t style.Theme, id, title string, devices []D, selector, warning, errMsg string, onPick func(string)) element.Node {
	opts := []component.Choice[string]{{Item: component.Item{Label: "System default"}, Value: ""}}
	cur := selector
	found := selector == ""
	for _, d := range devices {
		if d.GetValue() == "" {
			continue
		}
		desc := d.GetHost()
		if d.GetDefault() {
			desc = strings.TrimPrefix(desc+" · default", " · ")
		}
		if selector != "" && d.GetSelected() {
			cur, found = d.GetValue(), true
		}
		opts = append(opts, component.Choice[string]{Item: component.Item{Label: d.GetName(), Description: desc}, Value: d.GetValue()})
	}
	if !found {
		opts = append(opts, component.Choice[string]{Item: component.Item{Label: selector}, Value: selector})
	}
	desc := warning
	if errMsg != "" {
		desc = errMsg
	}
	return kit.SettingRow(t, title, "", desc, kit.MarkTall(component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{ID: id, Width: style.Cells(30), Elevation: style.Flat},
			Value: state.Bind(cur, onPick),
		},
		Choices: component.Choices[string]{Options: opts, Filter: component.Filter{Show: len(opts) > 8, Placeholder: "Search..."}},
	})), false)
}

type voiceWakeProps struct {
	Runtime   *rt.Runtime
	Snap      voiceSnapshot
	OnClose   func()
	OnChanged func()
	OnNotice  func(string)
	OnInstall func(title string, packages []string, engine string)
	OnSave    func(key string, val any)
}

// voiceWakeDialog configures the wake word: on or off, phrase, microphone, and engine.
var voiceWakeDialog = component.New(func(c *state.Ctx, p voiceWakeProps) element.Node {
	t := state.Use(c, app.Theme)
	w := p.Snap.Wake
	phrase, setPhrase := state.UseState(c, w.GetPhrase())
	lastPhraseRef := state.UseRef(c, w.GetPhrase())
	editEngine, setEditEngine := state.UseState(c, "")
	editKind, setEditKind := state.UseState(c, "") // "key" or "model"
	editVal, setEditVal := state.UseState(c, "")
	editReveal, setEditReveal := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		cur := w.GetPhrase()
		if cur != lastPhraseRef.Current {
			lastPhraseRef.Current = cur
			setPhrase(cur)
		}
		return nil
	}, state.On(w.GetPhrase()))

	setWake := func(req *speechv1.SetWakeRequest) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Speech == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Speech.SetWake(bg, req)
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			setPhrase(resp.GetPhrase())
			p.OnNotice(fmt.Sprintf("Wake word: %q · %s", resp.GetPhrase(), resp.GetProvider()))
			p.Runtime.Voice.ReleaseWake()
			p.OnChanged()
		}()
	}
	savePhrase := func() {
		text := strings.TrimSpace(phrase)
		setWake(&speechv1.SetWakeRequest{Phrase: &text})
	}

	statusDesc := setVoiceCleanCLIHint(w.GetHint())
	if statusDesc == "" {
		statusDesc = setVoiceCleanCLIHint(w.GetReadiness().GetFix())
	}
	if w.GetAudioSilent() {
		statusDesc = "Microphone input is silent."
	}
	statusMeta := w.GetProvider()
	if w.GetOwnerSurface() != "" {
		statusMeta = strings.TrimPrefix(statusMeta+" · held by "+setVoiceSurfaceLabel(w.GetOwnerSurface()), " · ")
	}
	settingRows := []element.Node{
		kit.SettingRow(t, "Listen for wake word", statusMeta, statusDesc, component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "voice-wake-on"},
				Value: state.Bind(w.GetEnabled(), func(on bool) { p.OnSave("wake_word.enabled", on) }),
			},
		}), false),
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End},
			voiceField(t, "voice-wake-phrase", "Phrase", "hey icebath", phrase, setPhrase, false, savePhrase),
			kit.SecondaryBtn("voice-wake-save", "Save", style.Primary, savePhrase),
		),
	}
	if m := p.Snap.WakeMics; m != nil {
		settingRows = append(settingRows, voiceDeviceRow(t, "voice-wake-mic", "Server microphone", m.GetMicrophones(), m.GetSelector(), m.GetWarning(), m.GetError(),
			func(v string) { p.OnSave("wake_word.input_device", v) }))
	}

	var engineRows []element.Node
	engine := p.Snap.Services.GetEngine()
	autoMeta := ""
	for _, e := range p.Snap.Services.GetEngines() {
		if e.GetName() == p.Snap.Services.GetWaking() {
			autoMeta = e.GetTitle()
		}
	}
	provider := func(name string) func() {
		return func() { setWake(&speechv1.SetWakeRequest{Provider: &name}) }
	}
	if engine == "" {
		engineRows = append(engineRows, kit.DotListRow(t, t.Success, "Automatic", autoMeta, ""))
	} else {
		engineRows = append(engineRows, kit.DotListRow(t, t.FGDisabled, "Automatic", autoMeta, "",
			kit.SecondaryBtn("voice-engine-auto", "Use", style.Primary, provider("auto"))))
	}
	for _, en := range p.Snap.Services.GetEngines() {
		e := en
		dot := t.FGDisabled
		if e.GetName() == engine {
			dot = t.Warning
		}
		if e.GetInUse() {
			dot = t.Success
		}
		desc := e.GetAbout()
		if e.GetCause() != "" {
			fix := setVoiceCleanCLIHint(e.GetFix())
			if ms := e.GetModelSetting(); ms != "" {
				fix = strings.ReplaceAll(fix, "Set its model file in "+ms+", or", "Use Set model or")
				fix = strings.ReplaceAll(fix, "Set its model file in "+ms, "Use Set model")
			}
			desc = strings.TrimSpace(e.GetCause() + ". " + fix)
			if e.GetKeyLink() != "" && !e.GetKeyed() {
				desc += " " + e.GetKeyLink()
			}
		}
		var right []element.Node
		if e.GetKeyEnv() != "" && p.OnSave != nil {
			keyLbl := "Set key"
			if e.GetKeyed() {
				keyLbl = "Update key"
			}
			right = append(right, kit.SecondaryBtn("voice-engine-key-"+e.GetName(), keyLbl, style.ToneAuto, func() {
				setEditEngine(e.GetName())
				setEditKind("key")
				setEditVal("")
				setEditReveal(false)
			}))
		}
		if e.GetModelSetting() != "" && p.OnSave != nil {
			modelLbl := "Set model"
			if e.GetModel() {
				modelLbl = "Model"
			}
			right = append(right, kit.SecondaryBtn("voice-engine-model-"+e.GetName(), modelLbl, style.ToneAuto, func() {
				setEditEngine(e.GetName())
				setEditKind("model")
				setEditVal("")
				setEditReveal(false)
			}))
		}
		if e.GetSupported() && !e.GetReady() && (e.GetFetches() || e.GetExtra() != "") {
			right = append(right, kit.SecondaryBtn("voice-engine-install-"+e.GetName(), "Install", style.ToneAuto, func() {
				var packages []string
				if e.GetExtra() != "" && !e.GetInstalled() {
					packages = []string{e.GetExtra()}
				}
				p.OnInstall(e.GetTitle(), packages, e.GetName())
			}))
		}
		if e.GetName() != engine {
			right = append(right, kit.SecondaryBtn("voice-engine-use-"+e.GetName(), "Use", style.Primary, provider(e.GetName())))
		}
		engineRows = append(engineRows, kit.DotListRow(t, dot, e.GetTitle(), voiceState(e.GetState()), desc, right...))

		if editEngine == e.GetName() && p.OnSave != nil {
			targetKey := e.GetKeyEnv()
			titleLbl := "Access key (" + targetKey + ")"
			placeholder := "Paste access key..."
			isSecret := true
			if editKind == "model" {
				targetKey = e.GetModelSetting()
				titleLbl = "Model file (" + targetKey + ")"
				placeholder = "/path/to/model"
				isSecret = false
			}
			saveEdit := func() {
				v := strings.TrimSpace(editVal)
				if v == "" {
					p.OnNotice("Enter a value first")
					return
				}
				p.OnSave(targetKey, v)
				setEditEngine("")
				setEditVal("")
			}
			mask := rune(0)
			if isSecret && !editReveal {
				mask = '•'
			}
			rowActs := []element.Node{
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "voice-engine-edit-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(editVal, setEditVal),
						},
						Placeholder: placeholder,
						OnSubmit:    func(string) { saveEdit() },
					},
					Mask: mask,
				}),
			}
			if isSecret {
				revLbl := "Show"
				if editReveal {
					revLbl = "Hide"
				}
				rowActs = append(rowActs, kit.SecondaryBtn("voice-engine-edit-reveal", revLbl, style.ToneAuto, func() { setEditReveal(!editReveal) }))
			}
			rowActs = append(rowActs,
				kit.PrimaryBtn("voice-engine-edit-save", "Save", style.Primary, saveEdit),
				kit.SecondaryBtn("voice-engine-edit-cancel", "Cancel", style.ToneAuto, func() { setEditEngine("") }),
			)
			panelNodes := []element.Node{
				component.Text(titleLbl, style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, rowActs...),
			}
			if isSecret && e.GetKeyLink() != "" {
				panelNodes = append(panelNodes, component.Text("Get a key: "+e.GetKeyLink(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			engineRows = append(engineRows, kit.TintPanel(t, style.Primary, 2, 1, panelNodes...))
		}
	}

	body := voiceInstallNodes(t, p.Snap)
	body = append(body,
		kit.GroupCard(t, "", "", nil, settingRows...),
		kit.GroupCard(t, "Engine", "", nil, engineRows...),
	)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-wake-dialog",
		Title:    "Wake word",
		MaxWidth: 88,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("voice-wake-done", "Close", style.ToneAuto, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type voiceServerProps struct {
	Runtime   *rt.Runtime
	Snap      voiceSnapshot
	Open      func(voiceDialog)
	OnClose   func()
	OnChanged func()
	OnNotice  func(string)
	OnSave    func(key string, val any)
}

// voiceServerDialog starts and stops voice mode on the server's own microphone and speakers.
var voiceServerDialog = component.New(func(c *state.Ctx, p voiceServerProps) element.Node {
	t := state.Use(c, app.Theme)
	here := p.Snap.Here
	trigger, setTrigger := state.UseState(c, here.GetTrigger())
	autostart, setAutostart := state.UseState(c, here.GetEnabled())
	lastTrigRef := state.UseRef(c, here.GetTrigger())
	lastAutoRef := state.UseRef(c, here.GetEnabled())
	busy, setBusy := state.UseState(c, "")
	busyRef := state.UseRef(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		if here == nil {
			return nil
		}
		if here.GetTrigger() != lastTrigRef.Current {
			lastTrigRef.Current = here.GetTrigger()
			setTrigger(here.GetTrigger())
		}
		if here.GetEnabled() != lastAutoRef.Current {
			lastAutoRef.Current = here.GetEnabled()
			setAutostart(here.GetEnabled())
		}
		return nil
	}, state.On(here.GetTrigger(), here.GetEnabled()))

	run := func(label, done string, fn func(context.Context, *rt.Services) (*speechv1.HereState, error)) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Voice == nil || busyRef.Current {
			return
		}
		busyRef.Current = true
		setBusy(label)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
			defer cancel()
			resp, err := fn(bg, svcs)
			busyRef.Current = false
			setBusy("")
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
			} else {
				setAutostart(resp.GetEnabled())
				p.OnNotice(done)
			}
			p.OnChanged()
		}()
	}
	start := func() {
		run("Starting voice...", "Server voice started", func(ctx context.Context, svcs *rt.Services) (*speechv1.HereState, error) {
			return svcs.Voice.StartHere(ctx, &speechv1.HereStartRequest{
				SessionId: p.Runtime.ActiveSessionID(),
				Trigger:   trigger,
				Persist:   autostart,
				RequestId: rand.Text(),
			})
		})
	}
	stop := func() {
		run("Stopping voice...", "Server voice stopped", func(ctx context.Context, svcs *rt.Services) (*speechv1.HereState, error) {
			return svcs.Voice.StopHere(ctx, &speechv1.HereStopRequest{Persist: !autostart, RequestId: rand.Text()})
		})
	}

	dot, status := t.FGDisabled, "Stopped"
	if here.GetRunning() {
		dot, status = t.Success, voiceStageLabel(here.GetStage())
	}
	var metaParts []string
	if here.GetRunning() {
		metaParts = append(metaParts, here.GetProfile())
		if here.GetSessionId() != "" {
			metaParts = append(metaParts, "session "+here.GetSessionId())
		}
	}
	trigVal := map[speechv1.Trigger]string{
		speechv1.Trigger_TRIGGER_WAKE_SERVER: "wake",
		speechv1.Trigger_TRIGGER_OPEN:        "open",
		speechv1.Trigger_TRIGGER_PUSH:        "push",
	}[trigger]
	var statusActs []element.Node
	rawHint := here.GetHint()
	if !here.GetRunning() && p.Open != nil && (strings.Contains(strings.ToLower(rawHint), "wake") || (!here.GetAvailable() && trigger == speechv1.Trigger_TRIGGER_WAKE_SERVER)) {
		statusActs = append(statusActs, kit.SecondaryBtn("voice-server-open-wake", "Wake word settings", style.Primary, func() {
			p.Open(voiceDialog{Name: "wake"})
		}))
	}
	rows := []element.Node{
		kit.DotListRow(t, dot, status, strings.Join(metaParts, " · "), setVoiceCleanCLIHint(rawHint), statusActs...),
		kit.SettingRow(t, "Listen", "", "", kit.SegmentedBar("voice-server-trigger", []kit.SegmentOption{
			{Label: "Wake word", Value: "wake"},
			{Label: "Hands-free", Value: "open"},
			{Label: "Push to talk", Value: "push"},
		}, trigVal, func(v string) {
			switch v {
			case "open":
				setTrigger(speechv1.Trigger_TRIGGER_OPEN)
			case "push":
				setTrigger(speechv1.Trigger_TRIGGER_PUSH)
			default:
				setTrigger(speechv1.Trigger_TRIGGER_WAKE_SERVER)
			}
		}), false),
		kit.SettingRow(t, "Start with server", "", "Saved when you start or stop voice", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "voice-server-auto"},
				Value: state.Bind(autostart, setAutostart),
			},
		}), false),
	}
	if m := p.Snap.HereMics; m != nil {
		rows = append(rows, voiceDeviceRow(t, "voice-server-mic", "Microphone", m.GetMicrophones(), m.GetSelector(), m.GetWarning(), m.GetError(),
			func(v string) { p.OnSave("voice.here.input_device", v) }))
	}
	if s := p.Snap.Speakers; s != nil {
		rows = append(rows, voiceDeviceRow(t, "voice-server-speaker", "Speaker", s.GetSpeakers(), s.GetSelector(), s.GetWarning(), s.GetError(),
			func(v string) { p.OnSave("voice.here.output_device", v) }))
	}
	body := []element.Node{kit.GroupCard(t, "", "", nil, rows...)}

	if env := p.Snap.Env; env != nil {
		var envRows []element.Node
		for _, pr := range env.GetProblems() {
			desc := pr.GetFix()
			if d := strings.TrimSpace(pr.GetDetail()); d != "" {
				desc = strings.TrimSpace(desc + "\n" + d)
			}
			envRows = append(envRows, kit.DotListRow(t, t.Warning, pr.GetCause(), "", desc))
		}
		for _, n := range env.GetNotices() {
			envRows = append(envRows, kit.StatusRow(t.FGSecondary, t.FGSecondary, n))
		}
		if len(envRows) == 0 {
			players := "Audio input and output work"
			if len(env.GetPlayers()) > 0 {
				players += " · " + strings.Join(env.GetPlayers(), ", ")
			}
			envRows = append(envRows, kit.StatusRow(t.Success, t.FG, players))
		}
		body = append(body, kit.GroupCard(t, "Audio check", "", nil, envRows...))
	}
	if busy != "" {
		body = append(body, kit.LoadingRow(t, busy))
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	actions := []element.Node{kit.SecondaryBtn("voice-server-done", "Close", style.ToneAuto, p.OnClose)}
	if here.GetRunning() {
		actions = append(actions, setActionBtn("voice-server-stop", "Stop", true, style.Danger, busy != "", stop))
	} else {
		disabled := busy != "" || (here != nil && !here.GetAvailable())
		actions = append(actions, setActionBtn("voice-server-start", "Start", true, style.Primary, disabled, start))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-server-dialog",
		Title:    "Server voice",
		Subtitle: "Voice mode on the server's microphone and speakers",
		MaxWidth: 80,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type voiceTestProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// voiceTestDialog speaks a text, transcribes a recording or the microphone, and checks a stop phrase.
var voiceTestDialog = component.New(func(c *state.Ctx, p voiceTestProps) element.Node {
	t := state.Use(c, app.Theme)
	voiceSnap := state.Use(c, p.Runtime.Voice.Store)
	speakCancel := state.UseRef[context.CancelFunc](c, nil)
	recordCancel := state.UseRef[context.CancelFunc](c, nil)
	text, setText := state.UseState(c, "The quick brown fox jumps over the lazy dog.")
	path, setPath := state.UseState(c, "")
	phrase, setPhrase := state.UseState(c, "")
	speaking, setSpeaking := state.UseState(c, false)
	speakMsg, setSpeakMsg := state.UseState(c, "")
	recording, setRecording := state.UseState(c, false)
	reading, setReading := state.UseState(c, false)
	heard, setHeard := state.UseState[*speechv1.Transcript](c, nil)
	heardErr, setHeardErr := state.UseState(c, "")
	phraseMsg, setPhraseMsg := state.UseState(c, "")

	// Closing the dialog stops playback and recording.
	state.UseEffect(c, func() state.Cleanup {
		return func() {
			if speakCancel.Current != nil {
				speakCancel.Current()
			}
			if recordCancel.Current != nil {
				recordCancel.Current()
			}
		}
	}, state.On(p.Runtime))

	speak := func() {
		if speaking {
			if speakCancel.Current != nil {
				speakCancel.Current()
			}
			return
		}
		cli := p.Runtime.Client()
		if cli == nil || strings.TrimSpace(text) == "" {
			return
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		speakCancel.Current = cancel
		setSpeaking(true)
		setSpeakMsg("")
		go func() {
			defer cancel()
			speech, err := cli.ReadAloud(ctx, strings.TrimSpace(text), icebath.SpeechOptions{
				Session: p.Runtime.ActiveSessionID(),
				Surface: icebath.KindTUI,
			})
			if err == nil {
				<-speech.Done()
				err = speech.Err()
			}
			setSpeaking(false)
			if err != nil && !errors.Is(err, context.Canceled) {
				setSpeakMsg(rt.DescribeError(err).Message)
			}
		}()
	}

	transcribe := func() {
		svcs := p.Runtime.Services()
		file := strings.TrimSpace(path)
		if svcs == nil || svcs.Speech == nil || file == "" || reading {
			return
		}
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(file, "~/") {
			file = filepath.Join(home, file[2:])
		}
		setReading(true)
		setHeard(nil)
		setHeardErr("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
			defer cancel()
			defer setReading(false)
			audio, err := os.ReadFile(file)
			if err != nil {
				setHeardErr(err.Error())
				return
			}
			resp, err := svcs.Speech.Transcribe(bg, &speechv1.TranscribeRequest{
				Audio:     audio,
				Format:    strings.TrimPrefix(filepath.Ext(file), "."),
				Session:   p.Runtime.ActiveSessionID(),
				Surface:   icebath.KindTUI,
				RequestId: rand.Text(),
			})
			if err != nil {
				setHeardErr(rt.DescribeError(err).Message)
				return
			}
			setHeard(resp)
		}()
	}

	record := func() {
		if recording {
			p.Runtime.Voice.FinishDictation()
			return
		}
		cli := p.Runtime.Client()
		if cli == nil {
			return
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		recordCancel.Current = cancel
		setRecording(true)
		setHeard(nil)
		setHeardErr("")
		done := func(tr *speechv1.Transcript, err error) {
			cancel()
			setRecording(false)
			setHeard(tr)
			if err != nil && !errors.Is(err, context.Canceled) {
				setHeardErr(rt.DescribeError(err).Message)
			}
		}
		go func() {
			if err := p.Runtime.Voice.Dictate(ctx, cli, "", p.Runtime.ActiveSessionID(), done); err != nil {
				done(nil, err)
			}
		}()
	}

	checkPhrase := func() {
		svcs := p.Runtime.Services()
		said := strings.TrimSpace(phrase)
		if svcs == nil || svcs.Voice == nil || said == "" {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Voice.StopPhrase(bg, &speechv1.StopPhraseRequest{Text: said, RequestId: rand.Text()})
			switch {
			case err != nil:
				setPhraseMsg(rt.DescribeError(err).Message)
			case resp.GetStop():
				setPhraseMsg(fmt.Sprintf("%q stops voice", said))
			default:
				setPhraseMsg(fmt.Sprintf("%q is not a stop phrase", said))
			}
		}()
	}

	speakLbl := "Play"
	if speaking {
		speakLbl = "Stop"
	}
	speakRows := []element.Node{component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
		voiceAutoField(t, "voice-test-text", "Text", "Text to speak...", text, setText, 1, 4, true, speak),
		kit.SecondaryBtn("voice-test-speak", speakLbl, style.Primary, speak),
	)}
	if speakMsg != "" {
		speakRows = append(speakRows, kit.StatusRow(t.Danger, t.Danger, speakMsg))
	}

	recordLbl := "Record"
	if recording {
		recordLbl = "Finish"
	}
	hearRows := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			voiceAutoField(t, "voice-test-file", "Audio file", "~/recording.wav", path, setPath, 1, 3, false, transcribe),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off},
				kit.SecondaryBtn("voice-test-transcribe", "Transcribe", style.Primary, transcribe),
				kit.SecondaryBtn("voice-test-record", recordLbl, style.ToneAuto, record),
			),
		),
	}
	switch {
	case reading:
		hearRows = append(hearRows, kit.LoadingRow(t, "Transcribing..."))
	case recording:
		line := voiceSnap.Transcript
		if line == "" {
			line = "Listening..."
		}
		hearRows = append(hearRows, kit.LoadingRow(t, line))
	case heardErr != "":
		hearRows = append(hearRows, kit.StatusRow(t.Danger, t.Danger, heardErr))
	case heard != nil:
		switch {
		case heard.GetInstall().GetProgram() != "":
			hearRows = append(hearRows, kit.StatusRow(t.Danger, t.Danger, heard.GetInstall().GetProgram()+" is not installed. "+heard.GetError()))
		case !heard.GetSuccess():
			hearRows = append(hearRows, kit.StatusRow(t.Danger, t.Danger, heard.GetError()))
		case heard.GetText() == "":
			hearRows = append(hearRows, kit.StatusRow(t.Warning, t.FGSecondary, "No speech detected"))
		default:
			meta := heard.GetProvider()
			if heard.GetStopPhrase() {
				meta += " · stop phrase"
			}
			hearRows = append(hearRows, kit.DotListRow(t, t.Success, heard.GetText(), meta, ""))
		}
	}

	phraseRows := []element.Node{component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
		voiceField(t, "voice-test-phrase", "Phrase", "stop listening", phrase, setPhrase, false, checkPhrase),
		kit.SecondaryBtn("voice-test-check", "Check", style.ToneAuto, checkPhrase),
	)}
	if phraseMsg != "" {
		phraseRows = append(phraseRows, component.Text(phraseMsg, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-test-dialog",
		Title:    "Test speech",
		MaxWidth: 80,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("voice-test-done", "Close", style.ToneAuto, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		kit.GroupCard(t, "Text to speech", "", nil, speakRows...),
		kit.GroupCard(t, "Speech to text", "", nil, hearRows...),
		kit.GroupCard(t, "Stop phrase", "", nil, phraseRows...),
	))
})

type voiceWatchProps struct {
	Runtime  *rt.Runtime
	Conv     *speechv1.Conversation
	OnClose  func()
	OnNotice func(string)
}

type voiceWatchState struct {
	Rev      uint64
	Stage    speechv1.VoiceStage
	Ready    *speechv1.VoiceReady
	Partial  string
	ReplyBuf string
	Lines    []string
	Ended    bool
}

func setVoiceEndReasonLabel(r speechv1.EndReason) string {
	switch r {
	case speechv1.EndReason_END_REASON_STOPPED:
		return "stopped"
	case speechv1.EndReason_END_REASON_STOP_PHRASE:
		return "stop phrase"
	case speechv1.EndReason_END_REASON_SILENT:
		return "silence limit reached"
	case speechv1.EndReason_END_REASON_REFUSED:
		return "install declined"
	case speechv1.EndReason_END_REASON_FAILED:
		return "failed"
	case speechv1.EndReason_END_REASON_REPLACED:
		return "taken over by another window"
	case speechv1.EndReason_END_REASON_UNAVAILABLE:
		return "unavailable"
	default:
		return ""
	}
}

// voiceWatchDialog follows one open voice conversation and exposes live playback/listening controls.
var voiceWatchDialog = component.New(func(c *state.Ctx, p voiceWatchProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(voiceWatchState{Stage: p.Conv.GetStage()}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)

	update := func(fn func(*voiceWatchState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		f := cli.FollowConversation(p.Runtime.Ctx(), p.Conv.GetId(), func(ev *speechv1.DuplexEvent) {
			line := ""
			switch {
			case ev.GetAudio() != nil:
				return
			case ev.GetReady() != nil:
				update(func(s *voiceWatchState) { s.Ready = ev.GetReady() })
				return
			case ev.GetState() != nil:
				update(func(s *voiceWatchState) { s.Stage = ev.GetState().GetStage() })
				return
			case ev.GetPartial() != "":
				update(func(s *voiceWatchState) { s.Partial = ev.GetPartial() })
				return
			case ev.GetTranscribed() != nil:
				update(func(s *voiceWatchState) { s.Partial = "" })
				line = setCleanVoiceError(ev.GetTranscribed().GetError())
				if said := ev.GetTranscribed().GetText(); said != "" {
					line = "You: " + said
				}
			case ev.GetSubmitted() != nil:
				sub := ev.GetSubmitted()
				update(func(s *voiceWatchState) { s.Partial = "" })
				if txt := strings.TrimSpace(sub.GetText()); txt != "" {
					prefix := "Sent: "
					if sub.GetInterrupted() {
						prefix = "Sent (interrupted reply): "
					}
					curLines := storeRef.Current.Get().Lines
					if len(curLines) == 0 || curLines[len(curLines)-1] != "You: "+txt {
						line = prefix + txt
					}
				}
			case ev.GetReply() != nil:
				r := ev.GetReply()
				update(func(s *voiceWatchState) {
					if r.GetRestart() {
						s.ReplyBuf = ""
					}
					s.ReplyBuf += r.GetDelta()
					if r.GetDone() {
						if txt := strings.TrimSpace(s.ReplyBuf); txt != "" {
							// Keep as transcript line if no sentence event already printed it.
							if len(s.Lines) == 0 || !strings.HasPrefix(s.Lines[len(s.Lines)-1], "Reply: ") {
								s.Lines = append(append([]string(nil), s.Lines...), "Reply: "+txt)
								if n := len(s.Lines); n > 100 {
									s.Lines = s.Lines[n-100:]
								}
							}
						}
						s.ReplyBuf = ""
					}
				})
				return
			case ev.GetSentence() != nil:
				line = "Reply: " + ev.GetSentence().GetText()
			case ev.GetCut() != nil:
				if ev.GetCut().GetHushed() {
					line = "Reply muted"
				} else {
					line = "Reply interrupted"
				}
			case ev.GetWoke() != nil:
				line = "Wake word: " + ev.GetWoke().GetPhrase()
			case ev.GetInstall() != nil:
				line = ev.GetInstall().GetProgram() + " is not installed"
			case ev.GetNotice() != "":
				line = setCleanVoiceError(ev.GetNotice())
			case ev.GetEnded() != nil:
				ended := ev.GetEnded()
				line = "Conversation ended"
				if reason := setVoiceEndReasonLabel(ended.GetReason()); reason != "" {
					line += " (" + reason + ")"
				}
				if said := strings.TrimSpace(ended.GetSaid()); said != "" {
					line += fmt.Sprintf(": %q", said)
				}
				if why := setCleanVoiceError(ended.GetError()); why != "" {
					line += ": " + why
				}
				update(func(s *voiceWatchState) { s.Ended = true; s.Partial = ""; s.ReplyBuf = "" })
			}
			if line == "" {
				return
			}
			update(func(s *voiceWatchState) {
				s.Lines = append(append([]string(nil), s.Lines...), line)
				if n := len(s.Lines); n > 100 {
					s.Lines = s.Lines[n-100:]
				}
			})
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, p.Conv.GetId()))

	sendControl := func(kind speechv1.ControlKind) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Voice == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Voice.Push(bg, &speechv1.PushRequest{
				Conversation: p.Conv.GetId(),
				Request: &speechv1.DuplexRequest{Part: &speechv1.DuplexRequest_Control{
					Control: &speechv1.Control{Kind: kind},
				}},
			})
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if !resp.GetOk() {
				p.OnNotice("This conversation already ended")
			}
		}()
	}

	dot, status := t.Success, voiceStageLabel(snap.Stage)
	if snap.Ended {
		dot, status = t.FGDisabled, "Ended"
	} else if snap.Stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED {
		dot = t.Warning
	}
	var metaParts []string
	for _, s := range []string{snap.Ready.GetRecognizer(), snap.Ready.GetVoice()} {
		if s != "" {
			metaParts = append(metaParts, s)
		}
	}
	body := []element.Node{
		kit.DotListRow(t, dot, status, strings.Join(metaParts, " · "), ""),
		kit.Hairline(t, 1),
	}
	if len(snap.Lines) == 0 && snap.Partial == "" && snap.ReplyBuf == "" {
		body = append(body, component.Text("No speech yet", style.Style{FG: t.FGSecondary}))
	}
	for _, line := range snap.Lines {
		body = append(body, component.Text(line, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}
	if snap.Partial != "" {
		body = append(body, component.Text("Hearing: "+snap.Partial, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if snap.ReplyBuf != "" {
		body = append(body, component.Text("Reply: "+snap.ReplyBuf, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}

	effTrigger := p.Conv.GetTrigger()
	if snap.Ready.GetTrigger() != speechv1.Trigger_TRIGGER_UNSPECIFIED {
		effTrigger = snap.Ready.GetTrigger()
	}
	actions := []element.Node{kit.SecondaryBtn("voice-watch-done", "Close", style.ToneAuto, p.OnClose)}
	if !snap.Ended {
		if effTrigger == speechv1.Trigger_TRIGGER_PUSH {
			if snap.Stage == speechv1.VoiceStage_VOICE_STAGE_HEARING || snap.Stage == speechv1.VoiceStage_VOICE_STAGE_LISTENING {
				actions = append(actions, kit.SecondaryBtn("voice-watch-end", "Release", style.Primary, func() {
					sendControl(speechv1.ControlKind_CONTROL_KIND_END)
				}))
			} else if snap.Stage != speechv1.VoiceStage_VOICE_STAGE_PAUSED {
				actions = append(actions, kit.SecondaryBtn("voice-watch-begin", "Talk", style.Primary, func() {
					sendControl(speechv1.ControlKind_CONTROL_KIND_BEGIN)
				}))
			}
		}
		if snap.Stage == speechv1.VoiceStage_VOICE_STAGE_SPEAKING {
			actions = append(actions, kit.SecondaryBtn("voice-watch-hush", "Stop speaking", style.ToneAuto, func() {
				sendControl(speechv1.ControlKind_CONTROL_KIND_HUSH)
			}))
		}
		if snap.Stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED {
			actions = append(actions, kit.SecondaryBtn("voice-watch-resume", "Resume", style.Primary, func() {
				sendControl(speechv1.ControlKind_CONTROL_KIND_RESUME)
			}))
		} else {
			actions = append(actions, kit.SecondaryBtn("voice-watch-pause", "Pause", style.ToneAuto, func() {
				sendControl(speechv1.ControlKind_CONTROL_KIND_PAUSE)
			}))
		}
		actions = append(actions, kit.PrimaryBtn("voice-watch-stop", "Stop", style.Danger, func() {
			sendControl(speechv1.ControlKind_CONTROL_KIND_STOP)
		}))
	}
	title := "Voice conversation"
	if p.Conv.GetHere() {
		title = "Server voice"
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-watch-dialog",
		Title:    title,
		Subtitle: cmp.Or(voiceTriggerLabel(effTrigger), "Voice"),
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// setVoiceCleanCLIHint replaces raw /wake CLI instructions in server hints with plain UI guidance.
func setVoiceCleanCLIHint(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := strings.NewReplacer(
		"Turn it on with /wake on.", "Turn on wake word in Wake word settings.",
		"Install it with /wake install.", "Install a wake word engine below.",
		"or pick Automatic with /wake provider auto.", "or choose Automatic above.",
	)
	return r.Replace(s)
}

// setCleanVoiceError strips raw Connect/gRPC status code prefixes leaked into voice notice/error strings.
func setCleanVoiceError(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	prefixes := []string{
		"Failed_precondition:",
		"failed_precondition:",
		"Unavailable:",
		"unavailable:",
		"Invalid_argument:",
		"invalid_argument:",
		"Permission_denied:",
		"permission_denied:",
		"Unauthenticated:",
		"unauthenticated:",
		"Deadline_exceeded:",
		"deadline_exceeded:",
		"Internal:",
		"internal:",
		"Aborted:",
		"aborted:",
		"Canceled:",
		"canceled:",
		"Not_found:",
		"not_found:",
	}
	for _, p := range prefixes {
		s = strings.ReplaceAll(s, ": "+p+" ", ": ")
		if strings.HasPrefix(s, p) {
			s = strings.TrimSpace(strings.TrimPrefix(s, p))
		}
	}
	return strings.TrimSpace(s)
}
