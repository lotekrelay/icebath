package speak_test

import (
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// live has the recognizer stream the words as they are said.
func live(t *testing.T) func(link.Conn) {
	return func(conn link.Conn) {
		set(t, conn, map[string]string{"stt.streaming": "true", "stt.openai.streaming_model": "hear-live-1"})
	}
}

// TestDictation writes by voice into a draft at the caret. The server hears when the person stops, and nothing is sent.
func TestDictation(t *testing.T) {
	for _, one := range []struct {
		name string
		o    options
	}{{"dictation", options{}}, {"dictation-light", options{light: true}}, {"dictation-small", options{size: harness.Small}}} {
		t.Run(one.name, func(t *testing.T) {
			one.o.prepare = live(t)
			r := start(t, one.o)
			r.service.hear("the file that reads the settings")
			r.TabTo("textbox", "Message")
			r.Type("Open please")
			r.Keys("left", "left", "left", "left", "left", "left", "left", "alt+w")
			r.See("! Listening")
			r.honest("it writes")
			r.voice.talk(true)
			r.See("the file that")
			r.Shot(one.name)
			r.See("settings")
			r.voice.talk(false)
			r.Until("the text at the caret", func() bool { return r.chat.Draft.Get().Text == "Open the file that reads the settings please" })
			r.honest("it is written")
			if r.voice.hears() {
				t.Error("The microphone stays open after the text was written.")
			}
			if len(r.model.Asked()) != 0 || len(r.chat.Out) != 0 {
				t.Error("Dictation sent something.")
			}
			if r.Focus() != "textbox Message" {
				t.Errorf("The keyboard is at the %s.", r.Focus())
			}
		})
	}
}

// TestDictationEnds finishes a dictation with the key, drops one, hears nothing in one, and ends one by leaving the page.
func TestDictationEnds(t *testing.T) {
	r := start(t, options{})
	r.service.hear("finished by hand", "dropped", "", "said before leaving")
	r.Keys("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.Keys("alt+w")
	r.Until("the text", func() bool { return r.chat.Draft.Get().Text == "finished by hand" })

	r.Keys("alt+w")
	r.See("! Listening")
	r.says(400 * time.Millisecond)
	r.Keys("alt+y")
	r.Gone("Writing by voice")
	r.Until("the microphone to close", func() bool { return !r.voice.hears() })
	r.Advance(time.Second)
	if text := r.chat.Draft.Get().Text; text != "finished by hand" {
		t.Errorf("The draft is %q after a dropped dictation.", text)
	}

	r.service.hear("", "said before leaving")
	r.Keys("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.See("nothing was")
	r.honest("no speech was heard")

	r.Keys("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.Go("Voice settings")
	r.Until("the microphone to close", func() bool { return !r.voice.hears() })
	r.Keys("esc")
	r.Until("the text of the dictation that was left", func() bool { return strings.HasSuffix(r.chat.Draft.Get().Text, "said before leaving") })
}

// TestReadAloud reads the last reply as words, one text at a time, and stops.
func TestReadAloud(t *testing.T) { looks(t, readAloud) }

func readAloud(t *testing.T, as look) {
	r := start(t, options{}, as)
	r.model.On("plan", harness.Say{Text: "## The plan\n\n- Read `main.go`\n- **Change** it\n\n```go\nfunc secret() {}\n```\n"})
	r.TabTo("textbox", "Message")
	r.Type("plan")
	r.Keys("enter")
	r.Until("the reply to end", func() bool { return r.Shows("secret") && !r.chat.Busy() && len(r.chat.Out) == 0 })
	r.speaker.hold(true)
	r.Keys("alt+y")
	r.See("Reading aloud")
	r.Until("the words at the voice", func() bool { return strings.Contains(r.service.read(), "Change it") })
	if read := r.service.read(); strings.ContainsAny(read, "*#`") || strings.Contains(read, "secret") {
		t.Errorf("The voice was given marks or code: %q", read)
	}
	if !r.aloud.On || !strings.Contains(r.aloud.Text, "**Change**") {
		t.Errorf("UseAloud says %v, %q.", r.aloud.On, r.aloud.Text)
	}
	r.shot("aloud")
	r.Act(func() { r.aloud.Read("Another text.") })
	r.Until("the other text at the voice", func() bool {
		return strings.Contains(r.service.read(), "Another text.") && r.aloud.Text == "Another text."
	})
	r.Keys("alt+y")
	r.Gone("Reading aloud")
	r.speaker.hold(false)
	r.Act(func() { r.aloud.Read("To its end.") })
	r.Until("the last text to be read", func() bool { return strings.Contains(r.service.read(), "To its end.") && !r.aloud.On })
	r.Act(func() { r.aloud.Read("```\nonly code\n```") })
	r.See("There are no words")
}

// TestReadAloudFails says why nothing is read on a server without a voice.
func TestReadAloudFails(t *testing.T) {
	r := start(t, options{prepare: func(conn link.Conn) { set(t, conn, map[string]string{"tts.openai.base_url": "http://127.0.0.1:9/v1"}) }})
	r.Act(func() { r.aloud.Read("Read this.") })
	r.See("Read aloud failed")
	if r.aloud.On {
		t.Error("It still says that it reads.")
	}
}
