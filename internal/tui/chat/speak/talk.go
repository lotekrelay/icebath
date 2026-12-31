package speak

import (
	"cmp"
	"context"
	"strings"
	"unicode"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// way is how the person asks for a voice conversation.
type way uint8

const (
	asSet     way = iota // The way the profile's settings say.
	handsFree            // It always listens.
	pushing              // It listens while the person presses to talk.
	waking               // It waits for the wake phrase.
	woken                // The wake phrase was heard outside a conversation, so it listens at once, in a new conversation.
	unwoken              // The way the settings say, without the wake phrase.
)

// told is what a voice conversation told beside what [link.Voice] keeps.
type told struct {
	run    int    // Counts the conversations, so a late event of an earlier one changes nothing. 0 before the first.
	from   string // The session on screen as it started.
	asked  int    // Counts what the person asked for, so an end during a start holds.
	closed bool   // The person knows how it ended.
	asleep bool   // The wake listener of standby is paused.
	lent   bool   // It is paused for as long as something else needs the microphone.
	broken bool   // The stream to the server broke, and the conversation is being taken back.
	silent string // Why replies are not read aloud although they should be.
	part   string // What it hears of the words being said, when the recognizer streams them.
	ready  *speechv1.VoiceReady
	words  *speechv1.Transcribed
	woke   *speechv1.WakeHeard
	need   *speechv1.Install
	ended  *speechv1.VoiceEnded
}

// take adds one event of the conversation.
func (t told) take(e *speechv1.DuplexEvent) told {
	switch e := e.GetEvent().(type) {
	case *speechv1.DuplexEvent_Ready:
		t.ready = e.Ready
	case *speechv1.DuplexEvent_State:
		t.broken = false
		switch e.State.GetStage() {
		case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
			t.part = ""
		case speechv1.VoiceStage_VOICE_STAGE_HEARING, speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
			t.words = nil
		}
	case *speechv1.DuplexEvent_Partial:
		t.part = e.Partial
	case *speechv1.DuplexEvent_Transcribed:
		t.words = e.Transcribed
	case *speechv1.DuplexEvent_Woke:
		t.woke = e.Woke
	case *speechv1.DuplexEvent_Install:
		t.need = e.Install
	case *speechv1.DuplexEvent_Ended:
		t.ended = e.Ended
	}
	return t
}

// useTalking gives the desk its voice conversation: how it starts and ends, and how the screen follows the session it talks in.
func useTalking(c *state.Ctx, l *link.Link, chat thread.Chat, d *desk) {
	talk := func(profile string, trigger link.Trigger, session string, fresh bool, silent string) {
		devices := d.device.Get()
		source, err := d.sound.hear(devices.Microphone)
		var sink icebath.VoiceSink
		if err == nil {
			sink, err = d.sound.play()
		}
		if err != nil {
			l.Tell(link.Notice{ID: "voice", Tone: link.Broke, Title: "Voice did not start", Body: link.Sentence(err)})
			return
		}
		// How it ended counts from when it runs, so the moment before it does is not taken for an end.
		run, asks := 0, 0
		d.told.Update(func(was told) told {
			run, asks = was.run+1, was.asked
			return told{run: run, asked: was.asked, from: chat.ID, closed: true, silent: silent, asleep: was.asleep, lent: was.lent}
		})
		chosen := d.chosen.Get()
		opts := icebath.VoiceOptions{Profile: profile, Session: session, Source: source, Sink: sink, Speaker: devices.Speaker, Output: d.sound.formats,
			Speak: said(chosen.aloud), SpeakScope: chosen.scope, Continuous: said(chosen.again), Fresh: said(chosen.fresh), Linger: linger,
			Events: func(e *speechv1.DuplexEvent) {
				if e.GetAudio() != nil {
					return
				}
				talks := l.Conversation()
				broken := e.GetNotice() != "" && talks != nil && talks.Stage() == speechv1.VoiceStage_VOICE_STAGE_UNSPECIFIED
				d.told.Update(func(now told) told {
					if now.run != run {
						return now
					}
					now = now.take(e)
					now.broken = now.broken || broken
					return now
				})
			}}
		if fresh {
			opts.Fresh = new(true)
		}
		if silent != "" {
			opts.Speak = new(false)
		}
		if trigger == link.PushToTalk && opts.Continuous == nil {
			opts.Continuous = new(false) // A person who presses to talk presses each time, unless they chose otherwise.
		}
		d.quiet()
		l.Talk(trigger, opts)
		d.told.Update(func(now told) told {
			if now.run == run && now.asked == asks {
				now.closed = false
			}
			return now
		})
	}

	d.opening = link.Task(c, link.Job[way, link.Trigger]{Name: "Start voice", Inline: true,
		Run: func(ctx context.Context, w *icebath.Client, how way, tell func(link.Trigger)) (link.Outcome, error) {
			if _, err := d.sound.hear(d.device.Get().Microphone); err != nil {
				return link.Outcome{}, err
			}
			if _, err := d.sound.play(); err != nil {
				return link.Outcome{}, err
			}
			voice, err := speechv1connect.NewSpeechServiceClient(link.ConnOf(ctx, w)).Voice(ctx, &speechv1.VoiceRequest{Profile: chat.Profile})
			if err != nil {
				return link.Outcome{}, err
			}
			if h := voice.GetRecognition().GetHindrance(); h != nil || !voice.GetRecognition().GetEnabled() {
				return link.Outcome{Tone: link.Broke, Said: "Voice cannot hear you: " + lacking(h, "speech to text is off"), Next: remedy(h)}, nil
			}
			silent := ""
			speaks := voice.GetMode().GetSpeak()
			if chosen := d.chosen.Get().aloud; chosen != "" {
				speaks = chosen == "yes"
			}
			// A voice that only has to be installed asks for that when it first speaks.
			if h := voice.GetSpeaking().GetHindrance(); speaks && h != nil && h.GetLack() != speechv1.Lack_LACK_INSTALL {
				silent = "Replies are not read aloud: " + lacking(h, "")
			}
			trigger, fresh := how.trigger(voice), how == woken && voice.GetWake().GetNewSession()
			if trigger == link.WakeWord && !voice.GetWake().GetEnabled() {
				if !link.Consented(ctx) {
					return link.Outcome{Ask: new(turnOn)}, nil
				}
				if _, err := configv1connect.NewConfigServiceClient(link.ConnOf(ctx, w)).Set(ctx, &configv1.SetRequest{Profile: chat.Profile, Key: "wake_word.enabled", Value: "true", Consented: true}); err != nil {
					return link.Outcome{}, err
				}
			}
			tell(trigger)
			if ctx.Err() != nil {
				return link.Outcome{}, ctx.Err()
			}
			// A wake phrase that starts a new conversation needs none yet. Every other way gets one with the folder this window starts in.
			profile := link.In(ctx, chat.Profile)
			startsOwn := trigger == link.WakeWord && (d.chosen.Get().fresh == "yes" || d.chosen.Get().fresh == "" && voice.GetWake().GetNewSession())
			switch {
			case fresh, chat.ID == "" && startsOwn:
				talk(profile, trigger, "", fresh, silent)
			case chat.ID == "":
				asked := d.told.Get().asked
				chat.Begin(func(id string) {
					if d.told.Get().asked == asked {
						talk(profile, trigger, id, false, silent)
					}
				})
			default:
				talk(profile, trigger, chat.ID, false, silent)
			}
			return link.Outcome{}, nil
		}})
	d.begin = func(how way) {
		d.settle()
		d.opening.Run(how)
	}
	d.settle = func() {
		d.told.Update(func(t told) told { t.closed, t.asked = true, t.asked+1; return t })
		d.opening.Clear()
	}
	d.end = func() {
		d.opening.Cancel()
		d.settle()
		l.Hush()
	}

	// The screen follows voice to the session a wake phrase or the first words started, unless the person went to another conversation.
	joined := state.UseRef(c, "")
	follow := state.UseEffectEvent(c, func() {
		if !d.voice.On {
			joined.Current = ""
			return
		}
		was, session := joined.Current, d.voice.Session
		if session == "" || session == was {
			return
		}
		joined.Current = session
		t := d.told.Get()
		if chat.ID != session && (chat.ID == was || was == "" && chat.ID == t.from) {
			chat.Open(cmp.Or(t.woke.GetProfile(), chat.Profile), session)
		}
	})
	state.UseEffect(c, func() state.Cleanup { follow(); return nil }, state.On(d.voice.On, d.voice.Session))

	// An end that needs nothing of the person is a notice. One that does stays in the strip.
	now := state.Use(c, d.told)
	over := state.UseEffectEvent(c, func() {
		if d.voice.On || now.run == 0 || now.closed {
			return
		}
		if text, plain := now.ending(d.voice); plain {
			d.settle()
			l.Tell(link.Notice{ID: "voice", Tone: link.Note, Title: "Voice ended", Body: text})
		}
	})
	state.UseEffect(c, func() state.Cleanup { over(); return nil }, state.On(d.voice.On, now.run, now.closed, now.ended != nil))
}

// trigger returns what starts the conversation listening.
func (w way) trigger(voice *speechv1.VoiceReply) link.Trigger {
	switch w {
	case handsFree, woken:
		return link.HandsFree
	case pushing:
		return link.PushToTalk
	case waking:
		return link.WakeWord
	}
	wake := voice.GetWake()
	switch surface := strings.ToLower(wake.GetSurface()); {
	case w == asSet && wake.GetEnabled() && (surface == "" || surface == "auto" || surface == icebath.KindTUI):
		return link.WakeWord
	case voice.GetMode().GetHandsFree():
		return link.HandsFree
	}
	return link.PushToTalk
}

// ending says how the conversation ended, and whether that is all there is to it.
func (t told) ending(voice link.Voice) (text string, plain bool) {
	failure := cmp.Or(t.ended.GetError(), voice.Err)
	switch t.ended.GetReason() {
	case speechv1.EndReason_END_REASON_STOPPED:
		if failure == "" {
			return "It was stopped from another window or by the server.", true
		}
	case speechv1.EndReason_END_REASON_STOP_PHRASE:
		return "It heard the stop phrase \"" + t.ended.GetSaid() + "\".", true
	case speechv1.EndReason_END_REASON_SILENT:
		return "Nothing was said for a while.", true
	case speechv1.EndReason_END_REASON_REPLACED:
		return "Another window took the conversation over.", true
	case speechv1.EndReason_END_REASON_REFUSED:
		text = "Voice ended, because it needs " + needed(t.need) + ", which was not installed."
		return text, false
	}
	if failure == "" {
		return "The server ended it without saying why.", true
	}
	return failure, false
}

// needed names a program that was not installed with what it is for, which the server says behind the program's name and its size.
func needed(i *speechv1.Install) string {
	program := cmp.Or(i.GetProgram(), "a program")
	about := []rune(strings.TrimSuffix(strings.TrimSpace(i.GetAbout()), "."))
	if _, what, named := strings.Cut(string(about), ": "); named && strings.HasPrefix(string(about), program) {
		about = []rune(what)
	}
	if len(about) < 2 {
		return program
	}
	if unicode.IsLower(about[1]) {
		about[0] = unicode.ToLower(about[0])
	}
	return program + " (" + string(about) + ")"
}

// lacking returns what keeps a voice or a recognizer from running as a sentence, and other when the server names nothing.
func lacking(h *speechv1.Hindrance, other string) string {
	return strings.TrimSuffix(cmp.Or(h.GetCause(), other), ".") + "."
}

// sentence returns a clause of the server as a sentence.
func sentence(clause string) string {
	clause = strings.TrimSpace(clause)
	if clause == "" {
		return ""
	}
	runes := []rune(clause)
	runes[0] = unicode.ToUpper(runes[0])
	return strings.TrimSuffix(string(runes), ".") + "."
}

// remedy says what fixes a hindrance.
func remedy(h *speechv1.Hindrance) string {
	switch h.GetLack() {
	case speechv1.Lack_LACK_INSTALL, speechv1.Lack_LACK_PROGRAM:
		if h.GetInstall() != "" {
			return "Install it with " + h.GetInstall() + ", or pick another service."
		}
		return "Install what it needs, or pick another service."
	case speechv1.Lack_LACK_KEY:
		return "Add its API key, or pick another service."
	case speechv1.Lack_LACK_SIGN_IN:
		return "Sign in to its provider, or pick another service."
	case speechv1.Lack_LACK_SWITCH:
		return "Turn it on in the voice settings."
	case speechv1.Lack_LACK_SETUP:
		return "Finish its setup, or pick another service."
	}
	return "Pick a service that runs here in the voice settings."
}
