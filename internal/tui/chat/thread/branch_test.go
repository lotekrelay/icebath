package thread_test

import (
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestAHeldConversationCanBeCloned has one window hold a conversation and another clone all of it, which is what the server tells that one to
// do. The clone has every message, belongs to the window that made it, and takes a message from it.
func TestAHeldConversationCanBeCloned(t *testing.T) {
	var chat thread.Chat
	theirs := ""
	r := start(t, &chat, func(_ string, conn link.Conn) {
		harness.NewModel(t).Connect(t, conn)
		done, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{Text: "theirs", Surface: icebath.KindTUI})
		if err != nil {
			t.Fatal(err)
		}
		theirs = done.GetSessionId()
	})
	r.Act(func() { chat.Open("", theirs) })
	r.Until("the reply, held by the other client", func() bool { _, has := chat.Now(); return has && !chat.Mine() && !chat.Busy() })
	mine := r.Link.Client()
	read, err := mine.Reread(theirs, "")(background(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = mine.BranchSession(background(t), read, &sessionsv1.BranchRequest{Id: theirs, RequestId: "one"})
	t.Logf("With a request ID the server says: %v", err)
	made, err := thread.Branch(background(t), mine, read, 0)
	if err != nil || made.GetId() == "" || made.GetId() == theirs {
		t.Fatalf("The clone is %q: %v", made.GetId(), err)
	}
	texts := func(id string) (all []string) {
		got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(background(t), &sessionsv1.GetRequest{Id: id})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range got.GetMessages() {
			all = append(all, m.GetText())
		}
		return all
	}
	if a, b := texts(theirs), texts(made.GetId()); len(a) < 2 || len(a) != len(b) {
		t.Fatalf("The conversation holds %q, and its clone %q.", a, b)
	}
	r.Act(func() { chat.Open("", made.GetId()) })
	r.Until("the clone", func() bool { _, has := chat.Now(); return has && chat.ID == made.GetId() && chat.Mine() })
	r.Act(func() { chat.Say("mine") })
	r.Until("the message in the clone", func() bool { return len(texts(made.GetId())) > len(texts(theirs)) })
}
