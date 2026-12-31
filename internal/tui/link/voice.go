package link

import (
	"context"
	"strconv"
	"sync"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/state"
)

// Trigger says how a voice conversation starts to listen.
type Trigger uint8

const (
	HandsFree  Trigger = iota // It always listens.
	PushToTalk                // It listens while the person presses to talk.
	WakeWord                  // It waits for the wake phrase.
)

// Voice is the window's voice conversation.
type Voice struct {
	On       bool                // A conversation runs, or starts.
	Trigger  Trigger             // How it listens.
	Stage    speechv1.VoiceStage // What it does now. Unspecified while it starts.
	Session  string              // The session it talks in, empty until the first message starts one.
	Phrase   string              // The wake phrase.
	Heard    string              // What it hears, or heard last.
	Sentence string              // The sentence being read aloud.
	Err      string              // Why the last conversation failed, in a sentence.
}

// voice runs one conversation at a time.
type voice struct {
	link  *Link
	store *state.Store[Voice]

	mu     sync.Mutex
	number int // Counts conversations, so a late event of an earlier one changes nothing.
	stop   context.CancelFunc
	talks  *icebath.Conversation
}

// Voice provides the window's voice conversation.
func (l *Link) Voice() state.Usable[Voice] { return l.voice.store }

// Talk starts a voice conversation in a session, or in a new one when session is empty, and ends the one that runs. It returns at once.
// Voice says how the conversation stands, and opts.Events gets each event once Voice tells it.
func (l *Link) Talk(trigger Trigger, opts icebath.VoiceOptions) {
	v := l.voice
	v.end()
	v.mu.Lock()
	defer v.mu.Unlock()
	ctx, stop := context.WithCancel(l.life)
	v.number, v.stop = v.number+1, stop
	number := v.number
	v.store.Set(Voice{On: true, Trigger: trigger, Session: opts.Session})
	told := opts.Events
	opts.Events = func(e *speechv1.DuplexEvent) {
		v.heard(number, e)
		if told != nil {
			told(e)
		}
	}
	start := map[Trigger]func(context.Context, icebath.VoiceOptions) (*icebath.Conversation, error){
		HandsFree: l.client.HandsFree, PushToTalk: l.client.PushToTalk, WakeWord: l.client.WakeWord}[trigger]
	l.spawn(func(context.Context) { v.warm(ctx, number) })
	l.spawn(func(context.Context) {
		defer stop()
		talks, err := start(ctx, opts)
		if err == nil {
			v.mu.Lock()
			if v.number == number {
				v.talks = talks
			}
			v.mu.Unlock()
			<-talks.Done()
			err = talks.Err()
		}
		if ctx.Err() != nil {
			err = nil
		}
		v.over(number, err)
	})
}

// warm has the server load the voice and the recognizer while the person starts to talk, and lets the voice go once the conversation is
// over. A service that cannot be warmed starts cold, which the conversation itself reports when it matters.
func (v *voice) warm(ctx context.Context, number int) {
	speech := speechv1connect.NewSpeechServiceClient(v.link.client.Conn())
	lease := v.link.client.Window() + "-" + strconv.Itoa(number)
	for _, kind := range []speechv1.Kind{speechv1.Kind_KIND_RECOGNIZER, speechv1.Kind_KIND_VOICE} {
		_, _ = speech.Lease(ctx, &speechv1.LeaseRequest{Lease: lease, Active: true, Kind: kind})
	}
	<-ctx.Done()
	ended, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaveWait)
	defer cancel()
	_, _ = speech.Lease(ended, &speechv1.LeaseRequest{Lease: lease, Kind: speechv1.Kind_KIND_VOICE})
}

// Conversation returns the conversation that runs, for its controls, such as Press, Release and Interrupt. It is nil while none does.
func (l *Link) Conversation() *icebath.Conversation {
	l.voice.mu.Lock()
	defer l.voice.mu.Unlock()
	return l.voice.talks
}

// Hush ends the voice conversation.
func (l *Link) Hush() { l.voice.end() }

func (v *voice) end() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.stop != nil {
		v.stop()
	}
	v.number, v.stop, v.talks = v.number+1, nil, nil
	v.store.Set(Voice{})
}

// over records that a conversation ended by itself.
func (v *voice) over(number int, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.number != number {
		return
	}
	v.stop, v.talks = nil, nil
	v.store.Update(func(now Voice) Voice { return Voice{Session: now.Session, Err: firstOf(now.Err, sentence(err))} })
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// heard takes one event of a conversation.
func (v *voice) heard(number int, e *speechv1.DuplexEvent) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.number != number {
		return
	}
	v.store.Update(func(now Voice) Voice {
		switch e := e.GetEvent().(type) {
		case *speechv1.DuplexEvent_Ready:
			now.Phrase = e.Ready.GetPhrase()
			now.Session = firstOf(e.Ready.GetSessionId(), now.Session)
		case *speechv1.DuplexEvent_State:
			now.Stage = e.State.GetStage()
		case *speechv1.DuplexEvent_Partial:
			now.Heard = e.Partial
		case *speechv1.DuplexEvent_Transcribed:
			now.Heard = e.Transcribed.GetText()
		case *speechv1.DuplexEvent_Submitted:
			now.Session = firstOf(e.Submitted.GetSessionId(), now.Session)
		case *speechv1.DuplexEvent_Sentence:
			now.Sentence = e.Sentence.GetText()
		case *speechv1.DuplexEvent_Ended:
			now.Err = e.Ended.GetError()
		}
		return now
	})
	if text := e.GetNotice(); text != "" {
		v.link.Tell(Notice{ID: "voice", Tone: Note, Title: "Voice", Body: text})
	}
}
