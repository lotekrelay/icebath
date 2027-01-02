package rt

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/state"
)

// VoiceSnapshot holds the immutable UI state of voice availability, wake-word auto-detect, and live conversation.
type VoiceSnapshot struct {
	Rev         uint64
	Enabled     bool   // true when voice, wake-word, or speech recognition is enabled/configured on the profile
	WakeEnabled bool   // true when wake_word.enabled is on in settings
	WakeArmed   bool   // true when this client holds the active auto-detect wake-word listener
	WakePhrase  string // effective wake phrase (e.g. "hey icebath")
	HereRunning bool   // true when voice mode on the server's computer is running
	Active      bool   // true when a live voice conversation is running
	Stage       string // "LISTENING", "HEARING", "SPEAKING", "THINKING", "WAKE"
	Transcript  string
	Energy      []float64
	Err         string
}

// VoiceController manages full-duplex voice, dictation, and automatic wake-word detection via icebath-server/v2.
type VoiceController struct {
	mu        sync.Mutex
	rev       atomic.Uint64
	lifeCtx   context.Context
	cli       *icebath.Client
	svcs      *Services
	profile   string
	sessionFn func() string
	conv      *icebath.Conversation
	dict      *icebath.Dictation
	wake      *icebath.WakeListener
	wakeNew   bool
	snap      VoiceSnapshot
	Store     *state.Store[VoiceSnapshot]
}

// NewVoiceController creates a voice controller backed by a Matrix reactive Store.
func NewVoiceController() *VoiceController {
	return &VoiceController{
		Store: state.NewStore(VoiceSnapshot{}),
	}
}

func (v *VoiceController) publishLocked() {
	v.snap.Rev = v.rev.Add(1)
	if len(v.snap.Energy) > 0 {
		cp := make([]float64, len(v.snap.Energy))
		copy(cp, v.snap.Energy)
		v.snap.Energy = cp
	}
	v.Store.Set(v.snap)
}

func wakeSurfaceAllowsTUI(surface string) bool {
	s := strings.ToLower(strings.TrimSpace(surface))
	return s == "" || s == "auto" || s == icebath.KindTUI
}

// SyncStatus queries SpeechService.Voice and VoiceService.HereStatus to determine whether voice is
// enabled on the profile and automatically arms icebath-server's wake-word auto-detect listener when enabled.
func (v *VoiceController) SyncStatus(
	ctx context.Context,
	cli *icebath.Client,
	svcs *Services,
	profile string,
	sessionFn func() string,
) {
	if ctx == nil || cli == nil || svcs == nil || svcs.Speech == nil {
		return
	}
	v.mu.Lock()
	v.lifeCtx = ctx
	v.cli = cli
	v.svcs = svcs
	v.profile = profile
	v.sessionFn = sessionFn
	v.mu.Unlock()

	qCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	voiceResp, err := svcs.Speech.Voice(qCtx, &speechv1.VoiceRequest{Profile: profile})
	if err != nil {
		return
	}
	var hereResp *speechv1.HereState
	if svcs.Voice != nil {
		hereResp, _ = svcs.Voice.HereStatus(qCtx, &speechv1.HereStatusRequest{Profile: profile})
	}

	mode := voiceResp.GetMode()
	rec := voiceResp.GetRecognition()
	wake := voiceResp.GetWake()

	wakeEnabled := wake.GetEnabled()
	wakePhrase := strings.TrimSpace(wake.GetPhrase())
	wakeNew := wake.GetNewSession()
	hereRunning := hereResp.GetRunning()
	hereEnabled := hereResp.GetEnabled()
	sttReady := rec.GetEnabled() && rec.GetProvider() != "" && rec.GetHindrance() == nil

	enabled := wakeEnabled ||
		mode.GetSpeak() ||
		mode.GetHandsFree() ||
		hereEnabled ||
		hereRunning ||
		sttReady

	wantArm := wakeEnabled && wakeSurfaceAllowsTUI(wake.GetSurface())

	var toClose *icebath.WakeListener
	var shouldArm bool

	v.mu.Lock()
	v.wakeNew = wakeNew
	v.snap.Enabled = enabled || v.conv != nil || v.dict != nil
	v.snap.WakeEnabled = wakeEnabled
	v.snap.WakePhrase = wakePhrase
	v.snap.HereRunning = hereRunning
	if !wantArm && v.wake != nil {
		toClose = v.wake
		v.wake = nil
		v.snap.WakeArmed = false
	} else if wantArm && v.wake == nil && v.conv == nil && v.dict == nil {
		shouldArm = true
	}
	v.publishLocked()
	v.mu.Unlock()

	if toClose != nil {
		go func() { _ = toClose.Close() }()
	}
	if shouldArm {
		v.armWake(ctx, cli, profile)
	}
}

func (v *VoiceController) armWake(ctx context.Context, cli *icebath.Client, profile string) {
	if ctx == nil || cli == nil {
		return
	}
	var sid string
	v.mu.Lock()
	fn := v.sessionFn
	v.mu.Unlock()
	if fn != nil {
		sid = fn()
	}

	wl, err := cli.ListenForWake(ctx, icebath.WakeOptions{
		Profile: profile,
		Session: sid,
		Surface: icebath.KindTUI,
		Persist: false,
		Events: func(ev *speechv1.Armed) {
			v.onWakeEvent(ev)
		},
	})
	if err != nil {
		// Cleanly ignore *WakeRefusal or missing audio hardware on headless systems.
		return
	}

	v.mu.Lock()
	if v.wake != nil {
		v.mu.Unlock()
		_ = wl.Close()
		return
	}
	v.wake = wl
	v.snap.Enabled = true
	v.snap.WakeArmed = true
	if arm := wl.Arming(); arm != nil && strings.TrimSpace(arm.GetPhrase()) != "" {
		v.snap.WakePhrase = strings.TrimSpace(arm.GetPhrase())
	}
	v.publishLocked()
	v.mu.Unlock()
}

func (v *VoiceController) onWakeEvent(ev *speechv1.Armed) {
	if ev == nil {
		return
	}
	if det := ev.GetDetected(); det != nil {
		v.mu.Lock()
		ctx := v.lifeCtx
		cli := v.cli
		prof := v.profile
		if p := strings.TrimSpace(det.GetProfile()); p != "" {
			prof = p
		}
		sid := ""
		if !v.wakeNew && v.sessionFn != nil {
			sid = v.sessionFn()
		}
		alreadyActive := v.conv != nil || v.dict != nil
		v.mu.Unlock()
		if !alreadyActive && ctx != nil && cli != nil {
			go func() {
				if err := v.startHandsFree(ctx, cli, prof, sid); err != nil {
					v.resumeWakeAsync()
				}
			}()
		}
		return
	}
	if ev.GetStopped() != nil {
		v.mu.Lock()
		old := v.wake
		v.wake = nil
		v.snap.WakeArmed = false
		v.publishLocked()
		v.mu.Unlock()
		if old != nil {
			go func() { _ = old.Close() }()
		}
	}
}

func (v *VoiceController) resumeWakeAsync() {
	v.mu.Lock()
	wl := v.wake
	ctx := v.lifeCtx
	v.mu.Unlock()
	if wl == nil || ctx == nil {
		return
	}
	go func() {
		rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = wl.Resume(rCtx)
	}()
}

// Toggle starts a hands-free duplex voice conversation in the current session, or stops the active one.
func (v *VoiceController) Toggle(ctx context.Context, cli *icebath.Client, profile, sessionID string) error {
	v.mu.Lock()
	if v.conv != nil || v.dict != nil {
		conv, dict := v.conv, v.dict
		v.conv, v.dict = nil, nil
		v.snap.Active = false
		v.snap.Stage = ""
		v.snap.Transcript = ""
		v.snap.Energy = nil
		v.snap.Err = ""
		v.publishLocked()
		v.mu.Unlock()
		if conv != nil {
			_ = conv.Stop()
			_ = conv.Close()
		}
		if dict != nil {
			_ = dict.Cancel()
			_ = dict.Close()
		}
		v.resumeWakeAsync()
		return nil
	}
	v.mu.Unlock()

	return v.startHandsFree(ctx, cli, profile, sessionID)
}

func (v *VoiceController) startHandsFree(ctx context.Context, cli *icebath.Client, profile, sessionID string) error {
	if cli == nil {
		return nil
	}
	v.mu.Lock()
	wl := v.wake
	v.mu.Unlock()
	if wl != nil {
		pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = wl.Pause(pCtx)
		cancel()
	}

	conv, err := cli.HandsFree(ctx, icebath.VoiceOptions{
		Profile: profile,
		Session: sessionID,
		Surface: icebath.KindTUI,
		Events: func(ev *speechv1.DuplexEvent) {
			v.onDuplexEvent(ev)
		},
	})
	if err != nil {
		v.mu.Lock()
		v.snap.Err = DescribeError(err).Message
		v.publishLocked()
		v.mu.Unlock()
		v.resumeWakeAsync()
		return err
	}

	v.mu.Lock()
	v.conv = conv
	v.snap.Enabled = true
	v.snap.Active = true
	v.snap.Stage = "LISTENING"
	v.snap.Err = ""
	v.snap.Energy = defaultEnergy(0.25)
	v.publishLocked()
	v.mu.Unlock()
	go v.warmRecognizer(ctx, cli, profile)
	return nil
}

// warmRecognizer preloads the profile's speech-to-text engine while the user starts talking. The server preloads the voice itself.
func (v *VoiceController) warmRecognizer(ctx context.Context, cli *icebath.Client, profile string) {
	v.mu.Lock()
	svcs := v.svcs
	v.mu.Unlock()
	if svcs == nil || svcs.Speech == nil {
		return
	}
	resp, err := svcs.Speech.Lease(ctx, &speechv1.LeaseRequest{
		Profile: profile,
		Lease:   "tui-" + cli.Window(),
		Active:  true,
		Kind:    speechv1.Kind_KIND_RECOGNIZER,
	})
	if ctx.Err() != nil {
		return
	}
	msg := resp.GetError()
	if err != nil {
		msg = DescribeError(err).Message
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if msg == "" || (v.conv == nil && v.dict == nil) {
		return
	}
	v.snap.Err = msg
	v.publishLocked()
}

// Dictate records one utterance from this computer's microphone and transcribes it live without a session turn.
// onDone receives the final transcript, or nil when Toggle cancelled the dictation.
func (v *VoiceController) Dictate(ctx context.Context, cli *icebath.Client, profile, sessionID string, onDone func(*speechv1.Transcript, error)) error {
	if cli == nil {
		return nil
	}
	v.mu.Lock()
	if v.conv != nil || v.dict != nil {
		v.mu.Unlock()
		return errors.New("Voice is already running.")
	}
	wl := v.wake
	v.mu.Unlock()
	if wl != nil {
		pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = wl.Pause(pCtx)
		cancel()
	}

	dict, err := cli.Dictate(ctx, icebath.DictationOptions{
		Profile:  profile,
		Session:  sessionID,
		Surface:  icebath.KindTUI,
		Endpoint: true,
		Events:   v.onHeard,
	})
	if err != nil {
		v.resumeWakeAsync()
		return err
	}

	v.mu.Lock()
	if v.conv != nil || v.dict != nil {
		v.mu.Unlock()
		_ = dict.Close()
		return errors.New("Voice is already running.")
	}
	v.dict = dict
	v.snap.Enabled = true
	v.snap.Active = true
	v.snap.Stage = "LISTENING"
	v.snap.Transcript = ""
	v.snap.Err = ""
	v.snap.Energy = defaultEnergy(0.25)
	v.publishLocked()
	v.mu.Unlock()
	go v.warmRecognizer(ctx, cli, profile)

	go func() {
		<-dict.Done()
		v.mu.Lock()
		current := v.dict == dict
		if current {
			v.dict = nil
			v.snap.Active = false
			v.snap.Stage = ""
			v.snap.Transcript = ""
			v.snap.Energy = nil
			v.publishLocked()
		}
		v.mu.Unlock()
		if !current {
			onDone(nil, nil)
			return
		}
		v.resumeWakeAsync()
		onDone(dict.Transcript(), dict.Err())
	}()
	return nil
}

// FinishDictation stops recording and lets the running dictation transcribe what it heard.
func (v *VoiceController) FinishDictation() {
	v.mu.Lock()
	dict := v.dict
	v.mu.Unlock()
	if dict != nil {
		_ = dict.End()
	}
}

func (v *VoiceController) onHeard(ev *speechv1.Heard) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.dict == nil {
		return
	}
	if partial := ev.GetPartial(); partial != "" {
		v.snap.Stage = "HEARING"
		v.snap.Transcript = partial
		v.snap.Energy = defaultEnergy(0.82)
	}
	if ev.GetEnded() {
		v.snap.Stage = "THINKING"
		v.snap.Energy = defaultEnergy(0.35)
	}
	v.publishLocked()
}

// StopPhrase ends the running voice conversation when text is one of the profile's stop phrases, and reports whether it was one.
func (v *VoiceController) StopPhrase(ctx context.Context, text string) (bool, error) {
	v.mu.Lock()
	conv := v.conv
	v.mu.Unlock()
	if conv == nil || strings.TrimSpace(text) == "" {
		return false, nil
	}
	stop, _, err := conv.StopPhrase(ctx, text)
	return stop, err
}

// WakeHolder returns the server's ID of this client's wake-word listener, empty when none is armed.
func (v *VoiceController) WakeHolder() string {
	v.mu.Lock()
	wl := v.wake
	v.mu.Unlock()
	if wl == nil {
		return ""
	}
	return wl.Holder()
}

// ReleaseWake closes the wake-word listener so the next SyncStatus arms one with the current settings.
func (v *VoiceController) ReleaseWake() {
	v.mu.Lock()
	wl := v.wake
	v.wake = nil
	if wl != nil {
		v.snap.WakeArmed = false
		v.publishLocked()
	}
	v.mu.Unlock()
	if wl != nil {
		_ = wl.Close()
		<-wl.Done()
	}
}

// Stop ends any running voice conversation, dictation, or wake-word listener cleanly.
func (v *VoiceController) Stop() {
	v.mu.Lock()
	conv, dict, wake := v.conv, v.dict, v.wake
	v.conv, v.dict, v.wake = nil, nil, nil
	v.snap = VoiceSnapshot{}
	v.publishLocked()
	v.mu.Unlock()

	if conv != nil {
		_ = conv.Stop()
		_ = conv.Close()
	}
	if dict != nil {
		_ = dict.Cancel()
		_ = dict.Close()
	}
	if wake != nil {
		_ = wake.Close()
	}
}

// Interrupt barges in on a speaking reply.
func (v *VoiceController) Interrupt() {
	v.mu.Lock()
	conv := v.conv
	v.mu.Unlock()
	if conv != nil {
		_ = conv.Interrupt()
	}
}

// SeedFixture populates realistic voice state for visual verification tests.
func (v *VoiceController) SeedFixture(stage, transcript string, energy []float64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	active := stage != ""
	v.snap = VoiceSnapshot{
		Enabled:    active,
		Active:     active,
		Stage:      stage,
		Transcript: transcript,
		Energy:     energy,
	}
	v.publishLocked()
}

// SeedStandby populates enabled wake-word auto-detect standby state for visual verification tests.
func (v *VoiceController) SeedStandby(phrase string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.snap = VoiceSnapshot{
		Enabled:     true,
		WakeEnabled: true,
		WakeArmed:   true,
		WakePhrase:  phrase,
	}
	v.publishLocked()
}

func (v *VoiceController) onDuplexEvent(ev *speechv1.DuplexEvent) {
	if ev == nil {
		return
	}
	v.mu.Lock()

	if vs := ev.GetState(); vs != nil {
		switch vs.GetStage() {
		case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
			v.snap.Stage = "LISTENING"
			v.snap.Energy = defaultEnergy(0.45)
		case speechv1.VoiceStage_VOICE_STAGE_HEARING:
			v.snap.Stage = "HEARING"
			v.snap.Energy = defaultEnergy(0.76)
		case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
			v.snap.Stage = "SPEAKING"
			v.snap.Energy = defaultEnergy(0.86)
		case speechv1.VoiceStage_VOICE_STAGE_THINKING:
			v.snap.Stage = "THINKING"
			v.snap.Energy = defaultEnergy(0.35)
		default:
			v.snap.Stage = "WAKE"
			v.snap.Energy = defaultEnergy(0.18)
		}
		v.snap.Enabled = true
		v.snap.Active = true
	}
	if partial := ev.GetPartial(); partial != "" {
		v.snap.Transcript = partial
		v.snap.Energy = defaultEnergy(0.82)
	}
	if tr := ev.GetTranscribed(); tr != nil && tr.GetText() != "" {
		v.snap.Transcript = tr.GetText()
	}
	var ended *icebath.Conversation
	if ev.GetEnded() != nil {
		ended = v.conv
		v.conv = nil
		v.snap.Active = false
		v.snap.Stage = ""
		v.snap.Transcript = ""
		v.snap.Energy = nil
	}
	v.publishLocked()
	v.mu.Unlock()

	if ended != nil {
		go func() {
			_ = ended.Close()
			v.resumeWakeAsync()
		}()
	}
}

func defaultEnergy(level float64) []float64 {
	if level < 0.08 {
		level = 0.08
	}
	if level > 1.0 {
		level = 1.0
	}
	bars := make([]float64, 16)
	for i := range bars {
		u := float64(i) / 15.0
		envelope := 0.45 + 0.55*math.Sin(u*math.Pi)
		ripple := 0.72 + 0.28*math.Sin(u*14.0+level*9.0)
		bars[i] = math.Min(1.0, math.Max(0.12, level*envelope*ripple))
	}
	return bars
}
