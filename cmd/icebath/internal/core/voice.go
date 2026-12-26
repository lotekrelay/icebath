package core

import (
	"context"
	"sync"

	"github.com/lotekrelay/icebath/v2"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
)

// The ways a voice conversation hears the user.
const (
	// VoicePush listens while the user holds or toggles the talk key
	VoicePush = "push"
	// VoiceOpen always listens
	VoiceOpen = "open"
	// VoiceWake waits for the wake phrase
	VoiceWake = "wake"
)

// Voice is the window's voice conversation at one moment.
type Voice struct {
	// Mode is how the conversation hears the user, empty while none runs
	Mode string
	// Starting says the conversation opens
	Starting bool
	// Stage is what the conversation does right now
	Stage speechv1.VoiceStage
	// Hearing is the server's transcript of the utterance so far
	Hearing string
	// Phrase is the wake phrase the conversation waits for
	Phrase string
	// Said is the last thing the conversation told: a notice, or why it ended
	Said string
}

// On reports whether a conversation runs or opens.
func (v Voice) On() bool {
	return v.Mode != ""
}

// talking holds the conversation that runs.
type talking struct {
	mu     sync.Mutex
	conv   *icebath.Conversation
	cancel context.CancelFunc
	turn   uint64
}

// Talk starts a voice conversation in the shown session, heard the way mode says, and ends the one that runs.
func (a *App) Talk(mode string) {
	c := a.client.Load()
	if c == nil {
		a.Fail(a.Words.Get().T("Voice"), ErrOffline)
		return
	}
	a.stopVoice()
	ctx, cancel := context.WithCancel(a.ctx)
	a.voice.mu.Lock()
	a.voice.turn++
	turn := a.voice.turn
	a.voice.cancel = cancel
	a.voice.mu.Unlock()
	a.Voice.Set(Voice{Mode: mode, Starting: true})
	go func() {
		prefs := a.Prefs.Get()
		opts := icebath.VoiceOptions{Session: a.Shown.Get().ID, Microphone: prefs.Microphone, Speaker: prefs.Speaker,
			Events: func(ev *speechv1.DuplexEvent) { a.heard(turn, ev) }}
		var conv *icebath.Conversation
		var err error
		switch mode {
		case VoiceOpen:
			conv, err = c.HandsFree(ctx, opts)
		case VoiceWake:
			conv, err = c.WakeWord(ctx, opts)
		default:
			conv, err = c.PushToTalk(ctx, opts)
		}
		a.voice.mu.Lock()
		current := a.voice.turn == turn
		if current && err == nil {
			a.voice.conv = conv
		}
		a.voice.mu.Unlock()
		switch {
		case err != nil:
			cancel()
			if current {
				a.Voice.Set(Voice{})
				a.Fail(a.Words.Get().T("Voice"), err)
			}
			return
		case !current:
			_ = conv.Close()
			return
		}
		a.Voice.Update(func(v Voice) Voice {
			v.Starting, v.Stage, v.Phrase = false, conv.Stage(), conv.Ready().GetPhrase()
			return v
		})
		<-conv.Done()
		a.voice.mu.Lock()
		ended := a.voice.turn == turn
		if ended {
			a.voice.conv, a.voice.cancel = nil, nil
		}
		a.voice.mu.Unlock()
		cancel()
		if !ended {
			return
		}
		a.Voice.Set(Voice{})
		if end := conv.Ended(); end.GetError() != "" {
			a.Notify(Note{Tone: ToneError, Title: a.Words.Get().T("Voice"), Text: end.GetError()})
		} else if said := end.GetSaid(); said != "" {
			a.Notify(Note{Tone: ToneInfo, Title: a.Words.Get().T("Voice"), Text: said})
		} else if err := conv.Err(); err != nil {
			a.Fail(a.Words.Get().T("Voice"), err)
		}
	}()
}

// heard takes one event from the conversation that turn started.
func (a *App) heard(turn uint64, ev *speechv1.DuplexEvent) {
	a.voice.mu.Lock()
	current := a.voice.turn == turn
	a.voice.mu.Unlock()
	if !current {
		return
	}
	switch {
	case ev.GetState() != nil:
		a.Voice.Update(func(v Voice) Voice {
			v.Stage = ev.GetState().GetStage()
			if v.Stage == speechv1.VoiceStage_VOICE_STAGE_LISTENING || v.Stage == speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE {
				v.Hearing = ""
			}
			return v
		})
	case ev.GetPartial() != "":
		a.Voice.Update(func(v Voice) Voice {
			v.Hearing = ev.GetPartial()
			return v
		})
	case ev.GetTranscribed() != nil:
		a.Voice.Update(func(v Voice) Voice {
			v.Hearing = ev.GetTranscribed().GetText()
			return v
		})
	case ev.GetSubmitted() != nil:
		if id := ev.GetSubmitted().GetSessionId(); id != "" && id != a.Shown.Get().ID {
			a.Open(id)
		}
	case ev.GetNotice() != "":
		a.Voice.Update(func(v Voice) Voice {
			v.Said = ev.GetNotice()
			return v
		})
	}
}

// conversation returns the conversation that runs, nil when none does.
func (a *App) conversation() *icebath.Conversation {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	return a.voice.conv
}

// Press starts listening in a conversation the user talks in by pressing, and cuts a reply that is read aloud.
func (a *App) Press() {
	if conv := a.conversation(); conv != nil {
		_ = conv.Press()
	}
}

// Release ends the utterance the user started with Press.
func (a *App) Release() {
	if conv := a.conversation(); conv != nil {
		_ = conv.Release()
	}
}

// Hush stops the reply that is read aloud.
func (a *App) Hush() {
	if conv := a.conversation(); conv != nil {
		_ = conv.Hush()
	}
}

// StopVoice ends the voice conversation.
func (a *App) StopVoice() {
	a.stopVoice()
	a.Voice.Set(Voice{})
}

// stopVoice ends the conversation that runs or opens, without waiting for it.
func (a *App) stopVoice() {
	a.voice.mu.Lock()
	a.voice.turn++
	conv, cancel := a.voice.conv, a.voice.cancel
	a.voice.conv, a.voice.cancel = nil, nil
	a.voice.mu.Unlock()
	if conv == nil && cancel == nil {
		return
	}
	go func() {
		if conv != nil {
			_ = conv.Close()
		}
		if cancel != nil {
			cancel()
		}
	}()
}
