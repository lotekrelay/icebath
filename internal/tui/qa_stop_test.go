package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// TestQAEmergencyStop opens the emergency stop with Alt+. from chat and over another dialog, pauses, and resumes.
func TestQAEmergencyStop(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 6*time.Second)
		if !cond() {
			t.Fatalf("timed out waiting for %s", what)
		}
	}

	// Alt+. from chat opens the stop on the pause form.
	h.Press("alt+.")
	waitFor("stop dialog", func() bool { return has("stop-dialog") && has("stop-pause") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "stop_01_form_dark.png")

	// Esc closes it without pausing.
	h.Press("esc")
	waitFor("stop dialog to close", func() bool { return !has("stop-dialog") })
	if runtime.ShellStore.Get().Paused {
		t.Fatalf("Esc paused the server")
	}

	// It opens over another dialog too.
	clickID(t, h, "hdr-help")
	waitFor("shortcuts dialog", func() bool { return has("shortcuts-dialog") })
	if len(h.Find(utility.Query{Text: "Emergency stop"})) == 0 {
		t.Fatalf("Emergency stop is missing from the shortcuts list")
	}
	h.Press("alt+.")
	waitFor("stop dialog over shortcuts", func() bool { return has("stop-dialog") && has("stop-pause") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "stop_02_over_dialog_dark.png")

	// Type a reason and press Enter: paused, with the stop listed and a Resume button.
	h.Type("deploy freeze")
	h.Press("enter")
	waitFor("paused state", func() bool { return has("stop-resume-0") && runtime.ShellStore.Get().Paused })
	if len(h.Find(utility.Query{Text: "deploy freeze"})) == 0 {
		t.Fatalf("the reason is not shown on the stop")
	}
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "stop_03_paused_dark.png")

	// Resume lifts it.
	clickID(t, h, "stop-resume-0")
	waitFor("resume", func() bool { return !runtime.ShellStore.Get().Paused && has("stop-pause") })
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "stop_04_resumed_dark.png")
}
