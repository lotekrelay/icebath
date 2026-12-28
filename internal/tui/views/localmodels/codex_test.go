package localmodels

import (
	"context"
	"os"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// withCodex starts a server that runs this test binary as the Codex program and uses Codex's own account.
func withCodex(t *testing.T) *kit.Env {
	t.Helper()
	env := kittest.Start(t, Views()...)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"codex_app.program": `"` + program + `"`, codexSignInKey: codexOwn} {
		if _, err := (desk{env}).config().Set(context.Background(), &configv1.SetRequest{Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	return env
}

// TestCodex runs a provider through Codex and back, for the profile and for a session.
func TestCodex(t *testing.T) {
	env := withCodex(t)
	kittest.Model(t, env, nil)
	w := open(t, env, "codex", "", wide)
	w.see("Codex 0.999.0")
	w.see("not started yet")
	w.print()
	w.press("Run through Codex")
	w.see("approval rules")
	w.press("Yes")
	w.see("starting with the next message")
	w.print()
	w.Press("esc")
	w.see("Back to icebath's agent")
	w.press("Back to icebath's agent")
	w.press("Yes")
	w.see("built-in icebath agent")
	w.Press("esc")
	w.see("Run through Codex")

	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(), &sessionsv1.CreateRequest{Directory: env.Folder})
	if err != nil {
		t.Fatal(err)
	}
	env.SetSession(kit.Session{ID: made.GetSession().GetId(), Title: "Session A"})
	w.see("For this session")
	w.press("For this session")
	w.see("in the session Session A")
	w.Press("enter")
	w.see("for this session")
	w.print()
}

// TestCodexAccount signs Codex in to its own account and out again, and lists the plugins and MCP servers set up in Codex.
func TestCodexAccount(t *testing.T) {
	env := withCodex(t)
	w := open(t, env, "codex", "account", small)
	w.see("Signed in")
	w.print()
	w.press("Sign in")
	w.see("enter a code there")
	w.Press("down")
	w.Press("enter")
	w.see("You are signed in")
	w.print()
	w.press("Close")
	w.see("me@example.com")
	w.see("42% used")
	w.print()
	w.press("Sign out")
	w.see("stop working until")
	w.press("Yes")
	w.gone("42% used")

	w.tab("Extras")
	w.see("plugin-b")
	w.see("server-a")
	w.print()
}
