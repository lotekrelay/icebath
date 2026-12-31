package connection_test

import (
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestWorkHoldsTheMove saves another server while a reply runs on the server inside the window's program, which would stop with it. The
// window stays until the reply ends, says so, and goes to the saved server from there.
func TestWorkHoldsTheMove(t *testing.T) {
	model, release := harness.NewModel(t), make(chan struct{})
	model.On("SLOW", harness.Say{Text: "Done.", Until: release})
	r, _ := start(t, harness.Options{Joins: true})
	r.See("Nothing right now")
	model.Connect(t, r.Conn)
	made, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(background(t), &sessionsv1.CreateRequest{Title: "Long reply", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(t), &agentv1.SendRequest{SessionId: made.GetSession().GetId(), Text: "SLOW", RequestId: "one"}); err != nil {
		t.Fatal(err)
	}
	r.Gone("Nothing right now")
	r.Shot("server-busy")
	address := harness.Other(t)
	plain, _ := parts(t, address)
	r.Keys("u")
	r.See("Address or connection link")
	r.Type(address)
	r.Keys("enter")
	r.See("the window stays until its work ends")
	r.Shot("use-busy")
	r.Keys("y")
	r.See("This window should use " + plain)
	r.See("It answers now")
	usable(r, "Go back to it")
	if saved(t, r) == "" || r.Link.Here().Remote() {
		t.Fatal("The server should be saved, and the window should stay.")
	}
	r.Shot("held-wide")
	r.Keys("b")
	r.See("Go back to " + plain + "?")
	r.Keys("y")
	r.Until("why it stays", func() bool { return r.Shows("✕") })
	if r.Link.Here().Remote() {
		t.Fatal("The move cut the reply off.")
	}
	close(release)
	r.See("Nothing right now")
	usable(r, "Go back to it")
	r.Keys("b")
	r.See("Go back to " + plain + "?")
	r.Keys("y")
	r.Until("the saved server", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
	r.See("This window works there.")
	r.Gone("This window should use")
}
