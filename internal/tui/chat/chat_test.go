package chat_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// start opens the window on the conversation with a scripted model behind it. A nil model leaves the server without one.
func start(t *testing.T, model *harness.Model, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{chat.Place(speak.Sound{})}
	fill := o.Prepare
	o.Prepare = func(dir string, conn link.Conn) {
		if model != nil {
			model.Connect(t, conn)
		}
		if fill != nil {
			fill(dir, conn)
		}
	}
	return harness.Start(t, o)
}

func sessions(t *testing.T, r *harness.Rig) []*sessionsv1.Session {
	t.Helper()
	listed, err := sessionsv1connect.NewSessionServiceClient(r.Conn).List(background(t), &sessionsv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return listed.GetSessions()
}

// TestTwoMessagesInARowMakeOneSession sends a second message while the first still starts the session.
func TestTwoMessagesInARowMakeOneSession(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	r.Type("the first one")
	r.Keys("enter")
	r.Type("the second one")
	r.Keys("enter")
	r.Until("one session with both messages", func() bool {
		all := sessions(t, r)
		if len(all) > 1 {
			t.Fatalf("There are %d sessions after two messages.", len(all))
		}
		return len(all) == 1 && slices.Equal(said(t, r, all[0].GetId()), []string{"the first one", "the second one"})
	})
}

// said returns the person's messages of a session, oldest first.
func said(t *testing.T, r *harness.Rig, id string) []string {
	t.Helper()
	got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(background(t), &sessionsv1.GetRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, m := range got.GetMessages() {
		if m.GetRole() == sessionsv1.Role_ROLE_USER {
			all = append(all, m.GetText())
		}
	}
	return all
}

// TestRefusedMessageComesBack sends a message no model can answer after the person skipped setup. The window asks for a model, and the message is
// in the field again with the reason once they close that.
func TestRefusedMessageComesBack(t *testing.T) {
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{chat.Place(speak.Sound{}), models()}, Prepare: func(_ string, conn link.Conn) {
		if _, err := setupv1connect.NewSetupServiceClient(conn).Skip(background(t), &setupv1.SkipRequest{}); err != nil {
			t.Fatal(err)
		}
	}})
	inField(r)
	if r.Shows("Set up icebath") {
		t.Fatalf("Setup shows although it was skipped:\n%s", r.Text())
	}
	r.Type("my very first words")
	r.See("Enter connects a model")
	r.Keys("enter")
	r.Until("the sheet for a model", func() bool { return r.Focus() != "textbox Message" && r.Focus() != "nothing" })
	r.Shot("refused-sheet-small")
	for range 4 {
		if r.Focus() == "textbox Message" {
			break
		}
		r.Keys("esc")
		r.Advance(200 * time.Millisecond)
	}
	r.Until("the message to come back", func() bool {
		return r.Focus() == "textbox Message" && r.Shows("my very first words") && len(sessions(t, r)) == 0
	})
	r.Shot("refused-back-small")
}

// TestNewConversationFollowsRenewal ends the session with /new. The next message has to go to the session that replaced it.
func TestNewConversationFollowsRenewal(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	r.Type("before the change")
	r.Keys("enter")
	r.Until("the first message at the model", func() bool {
		return slices.ContainsFunc(model.Asked(), func(s string) bool { return strings.Contains(s, "before the change") })
	})
	first := sessions(t, r)[0].GetId()
	r.Until("the reply to end", func() bool { return !busy(r) })
	r.Type("/new")
	r.Keys("enter")
	r.Type("after the change")
	r.Keys("enter")
	r.Until("the second message at the model", func() bool {
		return slices.ContainsFunc(model.Asked(), func(s string) bool { return strings.Contains(s, "after the change") })
	})
	r.Until("a second session with the message", func() bool {
		for _, s := range sessions(t, r) {
			if s.GetId() != first && s.GetMessages() > 0 {
				return true
			}
		}
		return false
	})
}

func busy(r *harness.Rig) bool {
	for _, s := range r.Root().Read(r.Link.Ongoing()) {
		if s.GetBusy() {
			return true
		}
	}
	return false
}
