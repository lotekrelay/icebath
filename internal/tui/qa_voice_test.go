package tui_test

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// writeWAV writes one second of 16 kHz mono noise loud enough to pass silence checks.
func writeWAV(t *testing.T, path string) {
	t.Helper()
	const samples = 16000
	buf := []byte("RIFF")
	buf = binary.LittleEndian.AppendUint32(buf, 36+samples*2)
	buf = append(buf, "WAVEfmt "...)
	buf = binary.LittleEndian.AppendUint32(buf, 16)
	buf = binary.LittleEndian.AppendUint16(buf, 1)
	buf = binary.LittleEndian.AppendUint16(buf, 1)
	buf = binary.LittleEndian.AppendUint32(buf, 16000)
	buf = binary.LittleEndian.AppendUint32(buf, 32000)
	buf = binary.LittleEndian.AppendUint16(buf, 2)
	buf = binary.LittleEndian.AppendUint16(buf, 16)
	buf = append(buf, "data"...)
	buf = binary.LittleEndian.AppendUint32(buf, samples*2)
	for i := range samples {
		buf = binary.LittleEndian.AppendUint16(buf, uint16(int16((i*7919)%16000-8000)))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// noiseSource is a voice source that hears noise until it is stopped, in place of a microphone.
type noiseSource struct{ stop chan struct{} }

func (n *noiseSource) Start(ctx context.Context) (<-chan []int16, error) {
	n.stop = make(chan struct{})
	stop, out := n.stop, make(chan []int16)
	go func() {
		defer close(out)
		block := make([]int16, 480)
		for i := range block {
			block[i] = int16((i*7919)%16000 - 8000)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-time.After(30 * time.Millisecond):
			}
			select {
			case out <- block:
			case <-stop:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}
func (n *noiseSource) Stop() error { close(n.stop); return nil }
func (n *noiseSource) Live() bool  { return true }
func (n *noiseSource) Err() error  { return nil }

// silentSink is a voice sink that plays nothing, in place of a speaker.
type silentSink struct{}

func (silentSink) Tells() bool                                                       { return false }
func (silentSink) Clip(*speechv1.AudioFormat, func(time.Duration, bool, bool)) error { return nil }
func (silentSink) Write([]byte) error                                                { return nil }
func (silentSink) End()                                                              {}
func (silentSink) Cut()                                                              {}

// TestQAVoice opens the Voice settings and drives the speech services, wake word, server voice, and test dialogs.
// It never opens an audio device.
func TestQAVoice(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				KittyGraphics: false,
				RoundedCaps:   false,
				MouseSGR:      true,
				UnicodeCore:   true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	hasText := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 25*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "voice_failed.png")
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	// click waits out toasts and scrolls the element into view first, so it works inside a long dialog.
	click := func(id string) {
		t.Helper()
		waitFor(id, func() bool { return has(id) })
		h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center)
		h.Advance(5 * time.Second) // Toasts from the last action cover the dialog buttons for 4s.
		clickID(t, h, id)
	}
	fill := func(id, text string) {
		t.Helper()
		click(id)
		h.Press("end")
		h.Press("ctrl+u")
		h.Type(text)
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(400 * time.Millisecond)
		savePNG(t, h, qaDir, name)
	}
	svcs := runtime.Services()
	service := func(kind speechv1.Kind, name string) *speechv1.Service {
		t.Helper()
		resp, err := svcs.Speech.Services(ctx, &speechv1.ServicesRequest{})
		if err != nil {
			t.Fatalf("Services: %v", err)
		}
		list := resp.GetVoices()
		if kind == speechv1.Kind_KIND_RECOGNIZER {
			list = resp.GetRecognizers()
		}
		for _, s := range list {
			if s.GetName() == name {
				return s
			}
		}
		return nil
	}

	clickID(t, h, "hdr-search")
	h.Type("Voice")
	h.Press("enter")
	waitFor("voice panel", func() bool {
		return has("voice-open-stt") && has("voice-open-wake") && has("voice-open-server") && has("voice-conv-refresh")
	})
	shot("voice_01_section_dark.png")

	// Add a speech-to-text program through the form, with the server's refusal shown first.
	click("voice-open-stt")
	waitFor("services dialog", func() bool { return has("voice-prog-add") })
	shot("voice_02_services_dark.png")
	click("voice-prog-add")
	fill("voice-prog-name", "qa-ears")
	fill("voice-prog-command", "echo hello from the test")
	click("voice-prog-save")
	waitFor("refusal", func() bool { return hasText("{input_path}") && hasText("Command must include") })
	shot("voice_03_program_error_dark.png")
	fill("voice-prog-command", "test -s {input_path} && echo hello from the test")
	click("voice-prog-save")
	waitFor("program row", func() bool { return has("voice-use-qa-ears") })
	click("voice-use-qa-ears")
	h.WaitFor(func() bool { return service(speechv1.Kind_KIND_RECOGNIZER, "qa-ears").GetInUse() }, 10*time.Second)
	if !service(speechv1.Kind_KIND_RECOGNIZER, "qa-ears").GetInUse() {
		t.Fatalf("the program is not in use after Use")
	}

	// Edit it: change a field and rename it.
	waitFor("edit button", func() bool { return len(h.Find(utility.Query{ID: "voice-use-qa-ears", Label: "Edit"})) > 0 })
	click("voice-use-qa-ears")
	fill("voice-prog-language", "de")
	fill("voice-prog-name", "qa-hears")
	shot("voice_04_program_edit_dark.png")
	click("voice-prog-save")
	waitFor("renamed row", func() bool { return has("voice-use-qa-hears") && !has("voice-use-qa-ears") })
	renamed := service(speechv1.Kind_KIND_RECOGNIZER, "qa-hears")
	language := ""
	for _, f := range renamed.GetFields() {
		if f.GetKey() == "language" {
			language = f.GetValue()
		}
	}
	if !renamed.GetInUse() || language != "de" {
		t.Fatalf("renamed program: in use %v, language %q", renamed.GetInUse(), language)
	}
	click("voice-services-done")

	// Transcribe a file with it, and check a stop phrase.
	wav := filepath.Join(t.TempDir(), "speech.wav")
	writeWAV(t, wav)
	click("voice-open-test")
	fill("voice-test-file", wav)
	click("voice-test-transcribe")
	waitFor("transcript", func() bool { return hasText("hello from the test") })
	fill("voice-test-phrase", "banana")
	click("voice-test-check")
	waitFor("stop phrase answer", func() bool { return hasText("is not a stop phrase") })
	shot("voice_05_test_dark.png")
	click("voice-test-done")

	// A conversation without audio devices: listed, watched, and stopped from the dialog.
	speak := false
	conv, err := runtime.Client().PushToTalk(ctx, icebath.VoiceOptions{Source: &noiseSource{}, Sink: silentSink{}, Speak: &speak})
	if err != nil {
		t.Fatalf("PushToTalk: %v", err)
	}
	defer conv.Close()
	click("voice-conv-refresh")
	waitFor("conversation row", func() bool { return has("voice-watch-" + conv.ID()) })
	shot("voice_13_conversations_dark.png")
	click("voice-watch-" + conv.ID())
	waitFor("watched conversation", func() bool { return hasText("No speech yet") && hasText("qa-hears") })
	if err := conv.Press(); err != nil {
		t.Fatalf("Press: %v", err)
	}
	waitFor("hearing", func() bool { return hasText("Capturing speech") })
	if err := conv.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	waitFor("watched transcript", func() bool { return hasText("You: hello from the test") })
	shot("voice_14_watch_dark.png")
	click("voice-watch-stop")
	waitFor("ended", func() bool { return hasText("Conversation ended") && !has("voice-watch-stop") })
	click("voice-watch-done")

	// A text-to-speech program that fails: the server's reason shows, and nothing plays.
	click("voice-open-tts")
	click("voice-prog-add")
	fill("voice-prog-name", "qa-mute")
	fill("voice-prog-command", "test -s {input_path} && false {output_path}")
	click("voice-prog-save")
	click("voice-use-qa-mute")
	h.WaitFor(func() bool { return service(speechv1.Kind_KIND_VOICE, "qa-mute").GetInUse() }, 10*time.Second)
	if !service(speechv1.Kind_KIND_VOICE, "qa-mute").GetInUse() {
		t.Fatalf("the voice is not in use after Use")
	}
	click("voice-services-done")
	click("voice-open-test")
	click("voice-test-speak")
	waitFor("speech error", func() bool {
		return hasText("qa-mute") && len(h.Find(utility.Query{ID: "voice-test-speak", Label: "Play"})) > 0
	})
	shot("voice_06_speak_error_dark.png")
	click("voice-test-done")

	// Values: the voices a built-in service offers.
	click("voice-open-tts")
	resp, err := svcs.Speech.Services(ctx, &speechv1.ServicesRequest{})
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	for _, s := range resp.GetVoices() {
		t.Logf("voice %s: %s, %d choices, hindrance %q", s.GetName(), s.GetState(), len(s.GetChoices()), s.GetHindrance().GetInstall())
	}
	click("voice-use-openai-more")
	shot("voice_07_service_menu_dark.png")
	h.Press("enter")
	h.Advance(100 * time.Millisecond)
	shot("voice_08_values_dark.png")
	click("voice-values-back")

	// Remove the program after the confirm.
	click("voice-use-qa-mute-more")
	h.Press("down")
	h.Press("enter")
	waitFor("remove confirm", func() bool { return has("voice-rm-confirm-confirm") })
	shot("voice_09_remove_dark.png")
	click("voice-rm-confirm-confirm")
	waitFor("program gone", func() bool { return has("voice-services-dialog") && !has("voice-use-qa-mute") })
	click("voice-services-done")

	// Wake word: change the phrase and the engine. The wake word itself stays off.
	click("voice-open-wake")
	fill("voice-wake-phrase", "hey glacier")
	click("voice-wake-save")
	waitFor("phrase saved", func() bool {
		w, err := svcs.Speech.WakeStatus(ctx, &speechv1.WakeStatusRequest{})
		return err == nil && w.GetPhrase() == "hey glacier"
	})
	shot("voice_10_wake_dark.png")
	engine := func() string {
		resp, err := svcs.Speech.Services(ctx, &speechv1.ServicesRequest{})
		if err != nil {
			t.Fatalf("Services: %v", err)
		}
		return resp.GetEngine()
	}
	click("voice-engine-use-sherpa")
	waitFor("engine chosen", func() bool { return engine() == "sherpa" && has("voice-engine-auto") })
	click("voice-engine-auto")
	waitFor("automatic engine", func() bool { return engine() == "" })

	// Turning it on asks for consent. Cancel leaves it off.
	click("voice-wake-on")
	waitFor("consent", func() bool { return has("voice-consent-dialog-cancel") })
	shot("voice_11_consent_dark.png")
	click("voice-consent-dialog-cancel")
	click("voice-wake-done")
	w, err := svcs.Speech.WakeStatus(ctx, &speechv1.WakeStatusRequest{})
	if err != nil || w.GetEnabled() {
		t.Fatalf("wake word enabled without consent (err %v)", err)
	}

	click("voice-open-server")
	waitFor("server dialog", func() bool {
		return has("voice-server-start") && has("voice-server-mic") && has("voice-server-speaker")
	})
	shot("voice_12_server_dark.png")
	click("voice-server-trigger-open")
	click("voice-server-done")
	click("voice-conv-refresh")
	waitFor("conversation list", func() bool { return hasText("No open voice conversations") })

	// Compact.
	h.Resize(style.Size{W: 80, H: 24})
	waitFor("compact panel", func() bool { return has("voice-open-stt") })
	h.Get(utility.Query{ID: "voice-open-stt"}).ScrollIntoView(style.Center)
	shot("voice_20_section_80x24.png")
	click("voice-open-stt")
	shot("voice_21_services_80x24.png")
	click("voice-services-done")
	click("voice-open-wake")
	shot("voice_22_wake_80x24.png")
	click("voice-wake-done")
	click("voice-open-server")
	shot("voice_23_server_80x24.png")
	click("voice-server-done")
	click("voice-open-test")
	shot("voice_24_test_80x24.png")
	click("voice-test-done")
}
