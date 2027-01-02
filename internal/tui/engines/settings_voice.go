package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type voiceSnapshot struct {
	Rev         uint64
	Loaded      bool
	Errs        map[string]string
	Services    *speechv1.ServicesReply
	Talk        *speechv1.TalkReply
	Wake        *speechv1.WakeStatusReply
	Here        *speechv1.HereState
	Env         *speechv1.EnvironmentReply
	WakeMics    *speechv1.MicrophonesReply
	HereMics    *speechv1.MicrophonesReply
	Speakers    *speechv1.SpeakersReply
	Convs       *speechv1.ConversationsReply
	Installing  string
	InstallStep string
	InstallErr  string
	ConsentKey  string
	ConsentVal  any
	ConsentWhy  string
}

// voiceDialog names the open Voice dialog and what it is about.
type voiceDialog struct {
	Name    string // "services", "values", "program", "remove", "wake", "server", "test", "watch"
	Kind    speechv1.Kind
	Service *speechv1.Service
	Choice  *speechv1.Choice
	Conv    *speechv1.Conversation
}

// VoicePanelProps configures the speech services, wake word, server voice, and voice conversation controls.
type VoicePanelProps struct {
	Runtime        *rt.Runtime
	InitialSection string
	NavSeq         uint64
	OnNavigate     func(nav.Route)
	OnNotice       func(string)
	OnChanged      func()
}

func setVoiceDialogForArg(arg string) (voiceDialog, bool) {
	norm := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(arg)), "speech.")
	switch norm {
	case "tts", "speech", "voices", "voice":
		return voiceDialog{Name: "services", Kind: speechv1.Kind_KIND_VOICE}, true
	case "stt", "recognition", "recognizer", "recognizers", "dictation", "transcribe":
		return voiceDialog{Name: "services", Kind: speechv1.Kind_KIND_RECOGNIZER}, true
	case "live", "talk", "talker", "duplex":
		return voiceDialog{Name: "services", Kind: speechv1.Kind_KIND_TALKER}, true
	case "wake", "wake_word", "wakeword":
		return voiceDialog{Name: "wake"}, true
	case "server", "here":
		return voiceDialog{Name: "server"}, true
	case "test":
		return voiceDialog{Name: "test"}, true
	default:
		return voiceDialog{}, false
	}
}

func setVoiceSurfaceLabel(surface string) string {
	switch strings.ToLower(strings.TrimSpace(surface)) {
	case icebath.KindTUI:
		return "Terminal"
	case icebath.KindWebapp, "web":
		return "Browser"
	case icebath.KindCLI:
		return "Command line"
	default:
		return surface
	}
}

func setVoiceMergedErr(errs map[string]string) string {
	if len(errs) == 0 {
		return ""
	}
	var out []string
	for _, k := range slices.Sorted(maps.Keys(errs)) {
		if msg := strings.TrimSpace(errs[k]); msg != "" && !slices.Contains(out, msg) {
			out = append(out, msg)
		}
	}
	return strings.Join(out, " · ")
}

// VoicePanel renders speech service status rows and open voice conversations, with setup in dialogs.
var VoicePanel = component.New(func(c *state.Ctx, p VoicePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	voiceSnap := state.Use(c, p.Runtime.Voice.Store)
	storeRef := state.UseRef(c, state.NewStore(voiceSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	dlg, setDlg := state.UseState(c, voiceDialog{})

	update := func(fn func(*voiceSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	setErrKey := func(s *voiceSnapshot, key, msg string) {
		next := maps.Clone(s.Errs)
		if msg == "" {
			delete(next, key)
		} else {
			if next == nil {
				next = map[string]string{}
			}
			next[key] = msg
		}
		s.Errs = next
	}

	refreshConvs := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Voice == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			here, err := svcs.Voice.HereStatus(bg, &speechv1.HereStatusRequest{})
			if err != nil {
				if p.Runtime.Ctx().Err() == nil {
					update(func(s *voiceSnapshot) { setErrKey(s, "here", rt.DescribeError(err).Message) })
				}
				return
			}
			convs, err := svcs.Voice.Conversations(bg, &speechv1.ConversationsRequest{})
			if err != nil {
				if p.Runtime.Ctx().Err() == nil {
					update(func(s *voiceSnapshot) { s.Here = here; setErrKey(s, "here", rt.DescribeError(err).Message) })
				}
				return
			}
			update(func(s *voiceSnapshot) {
				s.Here, s.Convs = here, convs
				setErrKey(s, "here", "")
			})
		}()
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Speech == nil || svcs.Voice == nil {
			update(func(s *voiceSnapshot) { s.Loaded = true })
			return
		}
		fetch := func(key string, fn func(ctx context.Context) error) {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 25*time.Second)
				defer cancel()
				if err := fn(bg); err != nil && p.Runtime.Ctx().Err() == nil {
					update(func(s *voiceSnapshot) {
						s.Loaded = true
						setErrKey(s, key, rt.DescribeError(err).Message)
					})
				}
			}()
		}
		fetch("services", func(ctx context.Context) error {
			resp, err := svcs.Speech.Services(ctx, &speechv1.ServicesRequest{})
			if err == nil {
				update(func(s *voiceSnapshot) {
					s.Loaded, s.Services = true, resp
					setErrKey(s, "services", "")
				})
			}
			return err
		})
		fetch("talk", func(ctx context.Context) error {
			resp, err := svcs.Speech.Talk(ctx, &speechv1.TalkRequest{})
			if err == nil {
				update(func(s *voiceSnapshot) {
					s.Talk = resp
					setErrKey(s, "talk", "")
				})
			}
			return err
		})
		fetch("wake", func(ctx context.Context) error {
			resp, err := svcs.Speech.WakeStatus(ctx, &speechv1.WakeStatusRequest{
				Surface:       icebath.KindTUI,
				Holder:        p.Runtime.Voice.WakeHolder(),
				ClientCapture: true,
			})
			if err == nil {
				update(func(s *voiceSnapshot) {
					s.Wake = resp
					setErrKey(s, "wake", "")
				})
			}
			return err
		})
		fetch("env", func(ctx context.Context) error {
			resp, err := svcs.Speech.Environment(ctx, &speechv1.EnvironmentRequest{})
			if err == nil {
				update(func(s *voiceSnapshot) {
					s.Env = resp
					setErrKey(s, "env", "")
				})
			}
			return err
		})
		fetch("devices", func(ctx context.Context) error {
			wakeMics, err := svcs.Speech.Microphones(ctx, &speechv1.MicrophonesRequest{Setting: "wake_word.input_device"})
			if err != nil {
				return err
			}
			hereMics, err := svcs.Speech.Microphones(ctx, &speechv1.MicrophonesRequest{Setting: "voice.here.input_device"})
			if err != nil {
				return err
			}
			speakers, err := svcs.Speech.Speakers(ctx, &speechv1.SpeakersRequest{})
			if err != nil {
				return err
			}
			update(func(s *voiceSnapshot) {
				s.WakeMics, s.HereMics, s.Speakers = wakeMics, hereMics, speakers
				setErrKey(s, "devices", "")
			})
			return nil
		})
		refreshConvs()
	}

	// changed reloads everything that reads the voice settings after one of them was written.
	changed := func() {
		reload()
		go p.Runtime.RefreshVoice()
		if p.OnChanged != nil {
			p.OnChanged()
		}
	}

	save := func(key string, val any, consented bool) {
		cli := p.Runtime.Client()
		if cli == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			res, err := cli.SaveSettings(bg, icebath.SettingsSave{
				Values:    []icebath.SettingValue{{Key: key, Value: val}},
				Consented: consented,
			})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent {
					update(func(s *voiceSnapshot) { s.ConsentKey, s.ConsentVal, s.ConsentWhy = key, val, desc.Message })
					return
				}
				notice(desc.Message)
				return
			}
			msg := "Saved " + key
			if res != nil && res.Note != "" {
				msg = res.Note
			}
			notice(msg)
			if strings.HasPrefix(key, "wake_word.") {
				p.Runtime.Voice.ReleaseWake()
			}
			changed()
		}()
	}

	// install runs PackageService.Install for packages, then SpeechService.InstallEngine for a wake-word engine.
	install := func(title string, packages []string, engine string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Speech == nil || svcs.Packages == nil {
			return
		}
		claimed := false
		update(func(s *voiceSnapshot) {
			if s.Installing == "" {
				claimed = true
				s.Installing, s.InstallStep, s.InstallErr = title, "", ""
			}
		})
		if !claimed {
			return
		}
		step := func(line string) {
			if line = strings.TrimSpace(line); line != "" {
				update(func(s *voiceSnapshot) { s.InstallStep = line })
			}
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Minute)
			defer cancel()
			err := installPackages(bg, svcs, packages, step)
			if err == nil && engine != "" {
				err = installWakeEngine(bg, svcs, engine, p.Runtime.ActiveSessionID(), step)
			}
			update(func(s *voiceSnapshot) {
				s.Installing, s.InstallStep = "", ""
				if err != nil {
					s.InstallErr = rt.DescribeError(err).Message
				}
			})
			if err == nil {
				notice("Installed " + title)
			}
			changed()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shellSnap.Profile, shellSnap.ServerAddress, voiceSnap.Active, voiceSnap.WakeArmed, voiceSnap.HereRunning))

	state.UseInterval(c, 5*time.Second, refreshConvs)

	state.UseEffect(c, func() state.Cleanup {
		if target, ok := setVoiceDialogForArg(p.InitialSection); ok {
			setDlg(target)
		}
		return nil
	}, state.On(p.InitialSection, p.NavSeq))

	var nodes []element.Node
	if mergedErr := setVoiceMergedErr(snap.Errs); mergedErr != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(mergedErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if voiceSnap.Err != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(voiceSnap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if snap.Services == nil {
		if !snap.Loaded {
			nodes = append(nodes, kit.LoadingRow(t, "Loading speech services..."))
		}
	} else {
		var rows []element.Node
		for _, k := range voiceKinds {
			kind := k
			services, chosen, auto := kind.of(snap.Services)
			name := chosen
			if name == "" {
				name = auto
			}
			dot, meta, desc := t.Warning, "none ready", ""
			for _, svc := range services {
				if svc.GetName() != name {
					continue
				}
				if svc.GetReady() {
					dot = t.Success
				}
				meta = svc.GetTitle() + " · " + voiceState(svc.GetState())
				desc = svc.GetHindrance().GetCause()
			}
			if chosen == "" && name != "" {
				meta += " · automatic"
			}
			if kind.Kind == speechv1.Kind_KIND_TALKER && snap.Talk != nil {
				if snap.Talk.GetMode() != "live" {
					dot = t.FGDisabled
				}
				desc = "Chat mode: " + snap.Talk.GetMode()
				if m := strings.TrimSpace(snap.Talk.GetModel() + " " + snap.Talk.GetVoice()); m != "" {
					desc += " · " + m
				}
				if r := snap.Talk.GetReason(); r != "" {
					desc += " · " + r
				}
			}
			rows = append(rows, kit.DotListRow(t, dot, kind.Title, meta, desc,
				kit.SecondaryBtn("voice-open-"+kind.ID, "Choose", style.ToneAuto, func() {
					setDlg(voiceDialog{Name: "services", Kind: kind.Kind})
				}),
			))
		}

		if w := snap.Wake; w != nil {
			dot, meta := t.FGDisabled, "off"
			switch {
			case w.GetListening():
				dot, meta = t.Success, "listening"
			case w.GetOwnerSurface() != "":
				dot, meta = t.Success, "listening on "+setVoiceSurfaceLabel(w.GetOwnerSurface())
			case w.GetEnabled():
				dot, meta = t.Warning, "not listening"
			}
			if w.GetPhrase() != "" {
				meta = fmt.Sprintf("%q · %s", w.GetPhrase(), meta)
			}
			rows = append(rows, kit.DotListRow(t, dot, "Wake word", meta, setVoiceCleanCLIHint(w.GetHint()),
				kit.SecondaryBtn("voice-open-wake", "Configure", style.ToneAuto, func() { setDlg(voiceDialog{Name: "wake"}) }),
			))
		}

		if h := snap.Here; h != nil {
			dot, meta := t.FGDisabled, "stopped"
			if h.GetRunning() {
				dot, meta = t.Success, strings.ToLower(voiceStageLabel(h.GetStage()))
			}
			desc := setVoiceCleanCLIHint(h.GetHint())
			if h.GetSilent() {
				desc = "Microphone input is silent."
			}
			rows = append(rows, kit.DotListRow(t, dot, "Server voice", meta, desc,
				kit.SecondaryBtn("voice-open-server", "Configure", style.ToneAuto, func() { setDlg(voiceDialog{Name: "server"}) }),
			))
		}
		nodes = append(nodes, kit.GroupCard(t, "Speech", "", kit.SecondaryBtn("voice-open-test", "Test", style.ToneAuto, func() {
			setDlg(voiceDialog{Name: "test"})
		}), rows...))
	}

	if snap.Convs != nil {
		var rows []element.Node
		for _, cv := range snap.Convs.GetConversations() {
			conv := cv
			title := setVoiceSurfaceLabel(conv.GetSurface())
			if conv.GetHere() {
				title = "Server voice"
			}
			if title == "" {
				title = conv.GetId()
			}
			metaParts := []string{strings.ToLower(voiceStageLabel(conv.GetStage())), conv.GetProfile()}
			if conv.GetParked() {
				metaParts = append(metaParts, "disconnected")
			}
			if ago := kit.FormatDurationShort(time.Since(time.UnixMilli(conv.GetStartedMs()))); ago != "" {
				metaParts = append(metaParts, ago)
			}
			desc := voiceTriggerLabel(conv.GetTrigger())
			if conv.GetSessionId() != "" {
				desc += " · session " + conv.GetSessionId()
			}
			rows = append(rows, kit.DotListRow(t, t.Success, title, strings.Join(metaParts, " · "), desc,
				kit.SecondaryBtn("voice-watch-"+conv.GetId(), "Watch", style.ToneAuto, func() {
					setDlg(voiceDialog{Name: "watch", Conv: conv})
				}),
			))
		}
		if len(rows) == 0 {
			rows = append(rows, component.Text("No open voice conversations", style.Style{FG: t.FGSecondary}))
		}
		nodes = append(nodes, kit.GroupCard(t, "Voice conversations", "", kit.SecondaryBtn("voice-conv-refresh", "Refresh", style.ToneAuto, reload), rows...))
	}

	closeDlg := func() { setDlg(voiceDialog{}) }
	back := func() { setDlg(voiceDialog{Name: "services", Kind: dlg.Kind}) }
	switch dlg.Name {
	case "services":
		nodes = append(nodes, voiceServicesDialog(voiceServicesProps{
			Runtime: p.Runtime, Snap: snap, Kind: dlg.Kind, Open: setDlg, OnClose: closeDlg,
			OnChanged: changed, OnInstall: install, OnNavigate: p.OnNavigate, OnNotice: notice,
			OnSave: func(key string, val any) { save(key, val, false) },
		}))
	case "values":
		nodes = append(nodes, voiceValuesDialog(voiceValuesProps{
			Runtime: p.Runtime, Kind: dlg.Kind, Service: dlg.Service, Choice: dlg.Choice, OnClose: back,
			OnSave: func(val string) {
				if val == "" {
					save(dlg.Choice.GetSetting(), nil, false)
				} else {
					save(dlg.Choice.GetSetting(), val, false)
				}
				back()
			},
		}))
	case "program":
		nodes = append(nodes, voiceProgramDialog(voiceProgramProps{
			Runtime: p.Runtime, Kind: dlg.Kind, Service: dlg.Service, OnClose: back, OnChanged: changed, OnNotice: notice,
		}))
	case "remove":
		svc, kind := dlg.Service, dlg.Kind
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "voice-rm-confirm",
			Title:        "Remove " + svc.GetTitle() + "?",
			Message:      "This permanently removes the program " + svc.GetName() + " and its settings.",
			ConfirmLabel: "Remove",
			OnCancel:     back,
			OnConfirm: func() {
				back()
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Speech == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Speech.RemoveProgram(bg, &speechv1.RemoveProgramRequest{Kind: kind, Name: svc.GetName(), RequestId: rand.Text()})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					msg := "Removed " + cmp.Or(resp.GetName(), svc.GetName())
					if resp.GetChosen() {
						msg += " (switched back to Automatic)"
					}
					notice(msg)
					changed()
				}()
			},
		}))
	case "wake":
		nodes = append(nodes, voiceWakeDialog(voiceWakeProps{
			Runtime: p.Runtime, Snap: snap, OnClose: closeDlg, OnChanged: changed, OnNotice: notice, OnInstall: install,
			OnSave: func(key string, val any) { save(key, val, false) },
		}))
	case "server":
		nodes = append(nodes, voiceServerDialog(voiceServerProps{
			Runtime: p.Runtime, Snap: snap, Open: setDlg, OnClose: closeDlg, OnChanged: changed, OnNotice: notice,
			OnSave: func(key string, val any) { save(key, val, false) },
		}))
	case "test":
		nodes = append(nodes, voiceTestDialog(voiceTestProps{Runtime: p.Runtime, OnClose: closeDlg}))
	case "watch":
		nodes = append(nodes, voiceWatchDialog(voiceWatchProps{
			Runtime: p.Runtime, Conv: dlg.Conv, OnNotice: notice,
			OnClose: func() {
				closeDlg()
				reload()
			},
		}))
	}

	if snap.ConsentKey != "" {
		key, val := snap.ConsentKey, snap.ConsentVal
		clearConsent := func() {
			update(func(s *voiceSnapshot) { s.ConsentKey, s.ConsentVal, s.ConsentWhy = "", nil, "" })
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:          "voice-consent-dialog",
			Title:       "Confirm change to " + key,
			Message:     snap.ConsentWhy,
			ConfirmTone: style.Warning,
			OnCancel:    clearConsent,
			OnConfirm: func() {
				clearConsent()
				save(key, val, true)
			},
		}))
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// installPackages installs packages by name and returns the server's reason when one fails.
func installPackages(ctx context.Context, svcs *rt.Services, packages []string, step func(string)) error {
	if len(packages) == 0 {
		return nil
	}
	stream, err := svcs.Packages.Install(ctx, &packagesv1.InstallRequest{Names: packages, RequestId: rand.Text()})
	if err != nil {
		return err
	}
	defer stream.Close()
	why := ""
	for {
		ev, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return errors.New("The install ended without a result.")
		}
		if err != nil {
			return err
		}
		switch {
		case ev.GetRefusal() != "":
			why = ev.GetRefusal()
		case ev.GetProgress() != nil:
			step(ev.GetProgress().GetText())
		case ev.GetLine() != nil:
			step(ev.GetLine().GetText())
		case ev.GetStep() != nil && !ev.GetStep().GetOk():
			why = ev.GetStep().GetName() + ": " + ev.GetStep().GetDetail()
		case ev.GetDone() != nil:
			if ev.GetDone().GetOk() {
				return nil
			}
			if why == "" {
				why = ev.GetDone().GetError()
			}
			if why == "" {
				why = "Install failed."
			}
			return errors.New(why)
		}
	}
}

// installWakeEngine installs a wake-word engine's packages and model on the server.
func installWakeEngine(ctx context.Context, svcs *rt.Services, engine, sessionID string, step func(string)) error {
	stream, err := svcs.Speech.InstallEngine(ctx, &speechv1.InstallEngineRequest{
		Engine:  engine,
		Session: sessionID,
		Surface: icebath.KindTUI,
	})
	if err != nil {
		return err
	}
	defer stream.Close()
	declined := ""
	for {
		ev, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return errors.New("The install ended without a result.")
		}
		if err != nil {
			return err
		}
		switch {
		case ev.GetInstall() != nil:
			declined = ev.GetInstall().GetProgram()
		case ev.GetError() != "":
			if declined != "" {
				return errors.New(declined + " was not installed. " + ev.GetError())
			}
			return errors.New(ev.GetError())
		case ev.GetDone():
			return nil
		default:
			step(ev.GetStep())
		}
	}
}

// voiceState lowers the first letter of a server state label, keeping names such as API as they are.
func voiceState(label string) string {
	if label == "" {
		return ""
	}
	return strings.ToLower(label[:1]) + label[1:]
}

func voiceStageLabel(stage speechv1.VoiceStage) string {
	switch stage {
	case speechv1.VoiceStage_VOICE_STAGE_IDLE:
		return "Idle"
	case speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		return "Waiting for wake word"
	case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
		return "Listening"
	case speechv1.VoiceStage_VOICE_STAGE_HEARING:
		return "Capturing speech"
	case speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING:
		return "Transcribing"
	case speechv1.VoiceStage_VOICE_STAGE_THINKING:
		return "Thinking"
	case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		return "Speaking"
	case speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		return "Paused"
	}
	return "Starting"
}

func voiceTriggerLabel(trigger speechv1.Trigger) string {
	switch trigger {
	case speechv1.Trigger_TRIGGER_OPEN:
		return "Hands-free"
	case speechv1.Trigger_TRIGGER_WAKE_SERVER, speechv1.Trigger_TRIGGER_WAKE_CLIENT:
		return "Wake word"
	}
	return "Push to talk"
}

// voiceField renders a labeled text input for the Voice dialogs.
func voiceField(t style.Theme, id, label, placeholder, value string, set func(string), focus bool, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: focus},
					Value: state.Bind(value, set),
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { submit() },
			},
		}),
	)
}

// voiceAutoField renders a labeled auto-growing multi-line TextArea for the Voice dialogs.
func voiceAutoField(t style.Theme, id, label, placeholder, value string, set func(string), minRows, maxRows int, focus bool, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		kit.AutoTextArea(kit.AutoTextAreaProps{
			ID:            id,
			Value:         state.Bind(value, set),
			Placeholder:   placeholder,
			MinRows:       minRows,
			MaxRows:       maxRows,
			SubmitOnEnter: true,
			AutoFocus:     focus,
			InModal:       true,
			OnSubmit:      func(string) { submit() },
		}),
	)
}
