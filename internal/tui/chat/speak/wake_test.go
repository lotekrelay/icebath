package speak_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/extensionsdk"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// wakeProgram has this test binary run as an extension whose wake engine hears the phrase in very loud audio, so the server's own wake
// listener runs on the test's audio without a download.
const wakeProgram = "wake-engine"

func wakes() {
	extensionsdk.Register(func(host extensionsdk.Host) error {
		_, err := host.Register(extensionsdk.WakeEngine{Name: "loud", Title: "Loud", Open: true,
			New: func(_ context.Context, wake extensionsdk.Wake) (extensionsdk.Hotword, error) {
				return hotword(wake.Phrase), nil
			}})
		return err
	})
	extensionsdk.Main()
}

type hotword string

func (hotword) FrameLength() int { return 480 }
func (hotword) Reset() error     { return nil }
func (hotword) Close()           {}

func (h hotword) Process(frame []int16) (bool, string, string, error) {
	for _, sample := range frame {
		if sample > 25000 {
			return true, string(h), "", nil
		}
	}
	return false, "", "", nil
}

// engine installs the scripted wake engine and turns the wake word on.
func engine(t *testing.T, on string) func(link.Conn) {
	return func(conn link.Conn) {
		t.Helper()
		dir := t.TempDir()
		program, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		manifest := "format: 1\nname: loud\ntitle: Loud\nversion: 1.0.0\ndescription: Hears the wake phrase in loud audio.\nruntime: program\nentry: ./start\n"
		if err := os.WriteFile(filepath.Join(dir, "extension.yaml"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
		// The server runs an extension's program from the extension's folder alone, so a script there starts this test binary.
		if err := os.WriteFile(filepath.Join(dir, "start"), fmt.Appendf(nil, "#!/bin/sh\nexec '%s' %s\n", program, wakeProgram), 0o700); err != nil {
			t.Fatal(err)
		}
		extensions := extensionsv1connect.NewExtensionServiceClient(conn)
		review, err := extensions.Inspect(t.Context(), &extensionsv1.InspectRequest{Source: dir})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := extensions.Install(t.Context(), &extensionsv1.InstallRequest{Token: review.GetToken(), Anyway: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := speechv1connect.NewSpeechServiceClient(conn).SetWake(t.Context(), &speechv1.SetWakeRequest{Provider: new("loud"), Phrase: new("hey you")}); err != nil {
			t.Fatal(err)
		}
		set(t, conn, map[string]string{"wake_word.enabled": on, "wake_word.start_new_session": "true"})
	}
}

// TestWakeWord waits for the phrase. Each phrase starts a new conversation, which comes on screen.
func TestWakeWord(t *testing.T) { looks(t, wakeWord) }

func wakeWord(t *testing.T, as look) {
	r := start(t, options{prepare: engine(t, "true")}, as)
	r.service.hear("the first thing", "the second thing")
	r.Keys("alt+v")
	r.See("Waiting for \"hey you\"")
	r.honest("it waits for the phrase with the microphone open")
	if !r.voice.hears() {
		t.Error("The phrase is waited for without a microphone.")
	}
	r.shot("wake-waiting")
	r.voice.wake()
	r.Until("the phrase to be heard", func() bool { return strings.Contains(strings.ToLower(r.Text()), "drop it") })
	r.says(600 * time.Millisecond)
	r.Until("the first words at the model", func() bool { return asked(r, "the first thing") })
	r.See("the first thing")
	first := r.chat.ID
	r.See("Waiting for \"hey you\"")
	r.voice.wake()
	r.Until("the phrase to be heard", func() bool { return strings.Contains(strings.ToLower(r.Text()), "drop it") })
	r.says(600 * time.Millisecond)
	r.Until("a second conversation on screen", func() bool { return r.Shows("the second thing") && r.chat.ID != first && !r.Shows("the first thing") })
	if first == "" {
		t.Error("The first conversation never came on screen.")
	}
	r.Keys("alt+v")
	r.Gone("Waiting for")
	r.honest("voice ended")
}

// TestWakeWordCannotRun offers to talk without the phrase when no engine can hear it.
func TestWakeWordCannotRun(t *testing.T) { looks(t, wakeWordCannotRun) }

func wakeWordCannotRun(t *testing.T, as look) {
	r := start(t, options{prepare: func(conn link.Conn) { set(t, conn, map[string]string{"wake_word.enabled": "true"}) }}, as)
	r.Keys("alt+v")
	r.See("Talk without the phrase")
	r.shot("wake-cannot-run")
	if r.voice.opened != 0 {
		t.Error("The microphone was opened although nothing hears the phrase.")
	}
	r.TabTo("button", "Talk without the phrase")
	r.Keys("enter")
	r.See("Ready")
}

// TestStandby waits for the phrase without a conversation, holds still, starts voice at the phrase, and waits again afterwards.
func TestStandby(t *testing.T) {
	for _, one := range []struct {
		name string
		o    options
	}{{"panel", options{}}, {"panel-light", options{light: true}}, {"panel-small", options{size: harness.Small}}} {
		t.Run(one.name, func(t *testing.T) {
			one.o.prepare = engine(t, "false")
			r := start(t, one.o)
			r.panel()
			r.Shot(one.name)
			r.Keys("l")
			r.See("Turn the wake word on?")
			if r.voice.hears() || r.Shows("Starting the wake word") {
				t.Error("The wait began before the person agreed to it.")
			}
			r.Keys("n")
			r.Gone("Turn the wake word on?")
			r.Keys("l")
			r.See("Turn the wake word on?")
			r.Keys("y")
			r.See("! Listening")
			r.honest("it waits for the phrase")
			status := func() *speechv1.WakeStatusReply {
				now, err := speechv1connect.NewSpeechServiceClient(r.Conn).WakeStatus(t.Context(), &speechv1.WakeStatusRequest{})
				if err != nil {
					t.Fatal(err)
				}
				return now
			}
			if now := status(); now.GetOwnerSurface() == "" || !now.GetEnabled() || now.GetCapture() != "client" {
				t.Errorf("The server says about the wait: %v", now)
			}
			r.Gone("The wake word is off in this")
			r.Shot(one.name + "-standby")
			r.Keys("u")
			r.See("Wake word paused")
			r.Shot(one.name + "-paused")
			r.honest("it is paused")
			r.Keys("u")
			r.Until("the microphone to open again", r.voice.hears)
			r.voice.wake()
			r.See("Say \"")
			r.says(600 * time.Millisecond)
			r.Until("the words at the model", func() bool { return asked(r, "capital of France") })
			r.Keys("alt+v")
			r.Until("the wait to go on", func() bool {
				return r.Shows("Waiting for \"hey you\"") && r.voice.hears() && len(r.conversations()) == 0
			})
			r.Go("Voice settings")
			r.See("is open and waits")
			r.Keys("esc")
			r.Gone("is open and waits")
			r.TabTo("button", "Stop waiting")
			r.Keys("enter")
			r.Until("the microphone to close", func() bool { return !r.voice.hears() && !r.Shows("Listening") })
			r.Until("the server to let the listener go", func() bool { return status().GetOwnerSurface() == "" })
		})
	}
}
