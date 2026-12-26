package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/pause"
	"github.com/lotekrelay/icebath/v2/internal/server"
	"github.com/lotekrelay/icebath/v2/internal/server/servertest"
)

// TestAStopFromThisComputerIsRecordedAsTheUsers verifies that a stop names a client with a local ticket as the user.
func TestAStopFromThisComputerIsRecordedAsTheUsers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(dir)
	t.Cleanup(func() { cfg.Close() })
	if got := who(context.Background()); got != "an icebath client on another computer" {
		t.Errorf("who(a password client) = %q, want an icebath client on another computer", got)
	}
	// The check runs on the test server's request goroutine, so it reports with Errorf, never Fatal.
	servertest.Ticketed(t, cfg)("default", server.PurposeNativeHTTP, server.ScopeProfile, func(ctx context.Context) {
		if got := who(ctx); got != "you in your icebath client" {
			t.Errorf("who(a local program with a ticket from the control channel) = %q, want you in your icebath client", got)
		}
	})
}

// TestAStopIsLabeledWithWhatItPauses verifies that a stop names what it pauses as a label a list shows on its own: icebath for a
// global stop and the profile for a profile stop, while its notice keeps the sentence form.
func TestAStopIsLabeledWithWhatItPauses(t *testing.T) {
	for _, c := range []struct{ profile, label, notice string }{
		{"", "icebath", "⏸️ icebath is paused"},
		{"default", "Profile default", "⏸️ The profile default is paused"},
	} {
		shown := message(pause.Stop{Profile: c.profile})
		if shown.GetScope() != c.label {
			t.Errorf("Stop{Profile: %q}.scope = %q, want %q", c.profile, shown.GetScope(), c.label)
		}
		if !strings.HasPrefix(shown.GetNotice(), c.notice) {
			t.Errorf("Stop{Profile: %q}.notice = %q, want it to start with %q", c.profile, shown.GetNotice(), c.notice)
		}
	}
}
