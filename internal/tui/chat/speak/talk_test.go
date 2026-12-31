package speak_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestPushToTalk talks with the agent by pressing and letting go of the key.
func TestPushToTalk(t *testing.T) { looks(t, pushToTalk) }

func pushToTalk(t *testing.T, as look) {
	r := start(t, options{}, as)
	write, think := r.service.hold(), make(chan struct{})
	r.model.On("France", harness.Say{Text: "The capital of France is Paris.", Until: think})
	r.Keys("alt+v")
	r.See("Hold Alt W to talk")
	r.shot("ready")
	if r.voice.hears() || r.Shows("Listening") {
		t.Fatal("The microphone is open before the key was pressed:\n", r.Text())
	}
	r.Press("alt+w")
	r.See("! Listening")
	r.honest("the key is down")
	r.says(600 * time.Millisecond)
	r.See("Hearing you")
	r.shot("push-hearing")
	r.Release("alt+w")
	r.See("Writing it down")
	r.shot("writing-down")
	write()
	r.See("Thinking")
	r.shot("thinking")
	close(think)
	r.See("The capital of France is Paris.")
	r.See("Hold Alt W to talk")
	r.honest("it waits for the next press")
	if read := r.service.read(); !strings.Contains(read, "Paris") {
		t.Errorf("The reply was not read aloud: %q", read)
	}
	if clips, bytes, _ := r.speaker.played(); clips == 0 || bytes == 0 {
		t.Errorf("The speaker got %d clips with %d bytes.", clips, bytes)
	}
	if r.chat.ID == "" || r.conversations()[0].GetSessionId() != r.chat.ID {
		t.Errorf("The screen shows %q, and voice talks in %q.", r.chat.ID, r.conversations()[0].GetSessionId())
	}
	r.Keys("alt+v")
	r.Gone("Ready")
	r.Until("the server to end it", func() bool { return len(r.conversations()) == 0 })
}

// TestTapToTalk presses the key for a moment, which leaves the microphone open until the next press sends what was said.
func TestTapToTalk(t *testing.T) {
	r := start(t, options{size: harness.Small})
	r.Keys("alt+v")
	r.See("Ready")
	r.Press("alt+w")
	r.Release("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.See("Hearing you")
	r.Shot("push-hearing-small")
	r.Press("alt+w")
	r.Release("alt+w")
	r.Until("the words at the model", func() bool { return asked(r, "capital of France") })
	r.See("Understood.")

	// What is dropped reaches nobody.
	r.service.hear("never mind this")
	r.See("Ready")
	r.Keys("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.Keys("alt+y")
	r.See("Ready")
	r.honest("it waits again")
	if asked(r, "never mind") {
		t.Error("The dropped words reached the model.")
	}
}

func asked(r *rig, words string) bool {
	return strings.Contains(strings.Join(r.model.Asked(), "\n"), words)
}

// TestHandsFree talks without a key, over the reply as well, and ends with the stop phrase.
func TestHandsFree(t *testing.T) { looks(t, handsFree) }

func handsFree(t *testing.T, as look) {
	r := start(t, options{prepare: func(conn link.Conn) {
		set(t, conn, map[string]string{"voice.hands_free": "true", "stt.streaming": "true", "stt.openai.streaming_model": "hear-live-1"})
	}}, as)
	r.model.On("France", harness.Say{Text: "The capital of France is Paris. It lies on the Seine and is large."})
	r.model.On("Spain", harness.Say{Text: "Madrid."})
	r.speaker.hold(true)
	r.Keys("alt+v")
	r.See("! Listening")
	r.See("Say \"")
	r.honest("it listens from the start")
	r.shot("free-listening")
	r.voice.talk(true)
	r.See("what is the")
	r.shot("free-hearing")
	r.See("of France")
	r.voice.talk(false)
	r.See("Speaking")
	r.See("The capital of France is Paris.")
	r.shot("free-speaking")
	_, _, before := r.speaker.played()
	r.service.hear("and of Spain", "stop")
	r.says(1500 * time.Millisecond)
	r.Until("the speaker to be cut", func() bool { _, _, cuts := r.speaker.played(); return cuts > before })
	r.speaker.hold(false)
	r.Until("the second question at the model", func() bool { return asked(r, "Spain") })
	r.See("Madrid.")
	r.Until("it to listen again", func() bool { return r.Shows("! Listening") && !r.Shows("Speaking") && !r.Shows("Thinking") })
	r.says(600 * time.Millisecond)
	r.See("It heard the stop phrase \"stop\".")
	r.honest("voice is over")
	if r.voice.hears() || len(r.conversations()) != 0 {
		t.Error("The conversation goes on after the stop phrase.")
	}
	if slices.Contains(r.model.Asked(), `"stop"`) {
		t.Errorf("The stop phrase went to the model: %q", r.model.Asked())
	}
}

// TestPauseAndHush holds a conversation still, goes on with it, and has the voice stop talking.
func TestPauseAndHush(t *testing.T) { looks(t, pauseAndHush) }

func pauseAndHush(t *testing.T, as look) {
	r := start(t, options{prepare: func(conn link.Conn) { set(t, conn, map[string]string{"voice.hands_free": "true"}) }}, as)
	r.Keys("alt+v")
	r.See("! Listening")
	r.Keys("alt+w")
	r.See("Paused")
	r.honest("it is paused")
	r.shot("paused")
	r.Keys("alt+w")
	r.See("! Listening")
	r.speaker.hold(true)
	r.says(600 * time.Millisecond)
	r.See("Speaking")
	_, _, before := r.speaker.played()
	r.Keys("alt+y")
	r.Gone("Speaking")
	if _, _, cuts := r.speaker.played(); cuts <= before {
		t.Error("The speaker was not cut.")
	}
	r.Keys("alt+v")
	r.Gone("Listening")
	r.honest("voice ended")
}

// TestTypedStopPhrase types the stop phrase into the message field, which ends voice and sends nothing.
func TestTypedStopPhrase(t *testing.T) {
	r := start(t, options{})
	r.Keys("alt+v")
	r.See("Ready")
	r.Type("Stop")
	r.Keys("enter")
	r.See("It heard the stop phrase")
	r.Until("the server to end it", func() bool { return len(r.conversations()) == 0 })
	r.Advance(time.Second)
	if now, has := r.chat.Now(); has && len(now.Entries()) != 0 || len(r.model.Asked()) != 0 || r.chat.Draft.Get().Text != "" {
		t.Errorf("The stop phrase went out as a message. The model was asked %q, the draft is %q.", r.model.Asked(), r.chat.Draft.Get().Text)
	}
}

// TestEnds shows each way a conversation ends by itself in words.
func TestEnds(t *testing.T) { looks(t, ends) }

func ends(t *testing.T, as look) {
	r := start(t, options{prepare: func(conn link.Conn) {
		set(t, conn, map[string]string{"voice.hands_free": "true", "voice.silent_limit": "1"})
	}}, as)
	begin := func() {
		r.Keys("alt+v")
		r.See("! Listening")
	}
	r.service.hear("")
	begin()
	r.says(600 * time.Millisecond)
	r.See("Nothing was said for a while.")
	r.honest("nobody said anything")

	begin()
	id := r.conversations()[0].GetId()
	stolen, err := speechv1connect.NewVoiceServiceClient(r.Link.Client().Conn()).Open(t.Context(), &speechv1.VoiceStart{Resume: id})
	if err != nil {
		t.Fatal(err)
	}
	r.See("Another window took")
	_ = stolen.Close()
	r.honest("another window has it")

	begin()
	r.voice.fail(errors.New("The microphone was unplugged."))
	r.See("The microphone was unplugged.")
	r.shot("failed")
	r.Gone("Listening")
	r.TabTo("button", "Dismiss voice")
	r.Keys("enter")
	r.Gone("unplugged")
}

// TestRecognizerFails keeps the conversation and says why the words went nowhere.
func TestRecognizerFails(t *testing.T) { looks(t, recognizerFails) }

func recognizerFails(t *testing.T, as look) {
	r := start(t, options{}, as)
	r.service.refuse("The scripted recognizer is out of order.")
	r.Keys("alt+v")
	r.See("Ready")
	r.Keys("alt+w")
	r.says(600 * time.Millisecond)
	r.Keys("alt+w")
	r.See("out of order")
	r.See("Ready")
	r.See("✕ ")
	r.shot("recognizer-fails")
}

// TestNothingSetUp asks for each part of voice on a server that has no engine for it.
func TestNothingSetUp(t *testing.T) { looks(t, nothingSetUp) }

func nothingSetUp(t *testing.T, as look) {
	r := start(t, options{bare: true}, as)
	r.Keys("alt+v")
	r.See("Voice cannot hear you")
	r.shot("not-set-up")
	if r.voice.opened != 0 {
		t.Error("The microphone was opened although nothing can hear.")
	}
	r.TabTo("button", "Set up voice")
	r.Keys("enter")
	r.See("The engines of voice are set up here.")
	r.Keys("esc")
	r.Gone("Voice cannot hear you")
	r.Keys("alt+w")
	r.See("Write by voice failed")
	r.honest("dictation was refused")
	r.shot("dictation-refused")
}

// TestNoSound gives the window no sound. Nothing starts, and each key says why.
func TestNoSound(t *testing.T) {
	r := start(t, options{silent: true})
	r.Keys("alt+v")
	r.See("This window has no microphone to hear you with.")
	r.Keys("alt+w")
	r.See("Write by voice failed")
	if len(r.conversations()) != 0 || r.voice.opened != 0 {
		t.Error("Something started without a sound.")
	}
}

// TestFromAnotherPage starts voice from another page, and keeps saying that the microphone is open while the conversation is out of sight.
func TestFromAnotherPage(t *testing.T) { looks(t, fromAnotherPage) }

func fromAnotherPage(t *testing.T, as look) {
	r := start(t, options{prepare: func(conn link.Conn) { set(t, conn, map[string]string{"voice.hands_free": "true"}) }}, as)
	r.Go("Voice settings")
	r.See("The engines of voice are set up here.")
	r.Keys("alt+v")
	r.See("! Listening")
	r.Keys("esc")
	r.See("The engines of voice are set up here.")
	r.See("The microphone is open.")
	r.shot("elsewhere")
	r.Keys("alt+v")
	r.Until("voice to end and the notice to go", func() bool { return !r.voice.hears() && !r.Shows("The microphone is open.") })
}

// TestTerminalWithoutReleases talks from a terminal that does not tell when a key is released: a press starts and the next one sends.
func TestTerminalWithoutReleases(t *testing.T) { looks(t, withoutReleases) }

func withoutReleases(t *testing.T, as look) {
	r := start(t, options{taps: true}, as)
	r.Keys("alt+v")
	r.See("Press Alt W to talk, and again to send")
	if r.Shows("Hold Alt W") {
		t.Error("The strip asks to hold a key whose release the terminal never tells.")
	}
	r.shot("taps-ready")
	r.Press("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.See("Hearing you")
	r.honest("the first press opened it")
	r.shot("taps-hearing")
	r.Press("alt+w")
	r.Until("the words at the model", func() bool { return asked(r, "capital of France") })
	r.See("Press Alt W to talk, and again to send")
	r.honest("the second press sent it")
}
