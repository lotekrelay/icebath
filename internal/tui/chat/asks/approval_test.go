package asks_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// set returns a Prepare that saves settings.
func set(t *testing.T, pairs ...string) func(string, link.Conn) {
	return func(_ string, conn link.Conn) {
		for i := 0; i < len(pairs); i += 2 {
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: pairs[i], Value: pairs[i+1], Consented: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestApprovals gives each answer with its key and reads from the server what it did: the folder, what the agent was told, what the
// profile allows from then on, and whether the next command of the kind asks again.
func TestApprovals(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{Size: harness.Small})
	n := 0
	risk := func(asks bool) (string, string) {
		t.Helper()
		n++
		dir, command := victim(t)
		over := fmt.Sprintf("Number %d is over.", n)
		model.On(fmt.Sprintf("RISK %d,", n), run(command), harness.Say{Text: over})
		send(r, fmt.Sprintf("RISK %d, please", n))
		if asks {
			r.See("Allow this?")
			ready(r)
			focused(r)
			if gone(dir) {
				t.Fatal("The command ran without an answer.")
			}
		}
		return dir, over
	}
	settle := func(dir, words string, removed bool) {
		t.Helper()
		over(r, words)
		focused(r)
		if gone(dir) != removed {
			t.Fatalf("The folder is gone: %v", gone(dir))
		}
	}
	allowed := func(want bool) {
		t.Helper()
		got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: "approvals.allowlist"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got.String(), "delete in root path") != want {
			t.Fatal("The allowlist is ", got)
		}
	}

	dir, words := risk(true)
	look(r, "approval")
	r.Keys("alt+0")
	settle(dir, words, false)
	told(r, model, "denied")

	dir, words = risk(true)
	r.Type("half a though")
	r.Keys("alt+g")
	r.See("Tell the agent why not")
	r.Keys("enter") // It opened just now, and nothing was written.
	r.Type("Keep the logs")
	look(r, "reason")
	r.Keys("enter")
	settle(dir, words, false)
	told(r, model, "Keep the logs")
	r.Type("t")
	r.See("half a thought")
	r.Keys("ctrl+c")

	dir, words = risk(true)
	r.Keys("alt+1")
	settle(dir, words, true)
	dir, words = risk(true)
	r.Keys("alt+2")
	settle(dir, words, true)
	dir, words = risk(false)
	settle(dir, words, true)
	allowed(false)

	afresh(r)
	dir, words = risk(true)
	r.Keys("alt+3")
	settle(dir, words, true)
	allowed(true)
	afresh(r)
	dir, words = risk(false)
	settle(dir, words, true)
}

// TestArrivesWhileTyping has an approval arrive in the middle of a sentence.
func TestArrivesWhileTyping(t *testing.T) {
	model := harness.NewModel(t)
	dir, command := victim(t)
	hold := make(chan struct{})
	first := run(command)
	first.Until = hold
	model.On("RISK", first, harness.Say{Text: "It is over."})
	r := start(t, model, harness.Options{Size: harness.Small})
	send(r, "RISK please")
	r.See("A reply runs")
	r.Type("yes, say nay a")
	close(hold)
	for i := 0; len(waiting(r)) == 0; i++ {
		r.Type("y")
		r.Advance(20 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
		if i > 500 {
			t.Fatal("No approval arrived.\n", r.Text())
		}
	}
	r.See("Allow this?")
	ready(r)
	r.Type(" yYsSaAnN 1230")
	focused(r)
	r.See(" yYsSaAnN 1230")
	r.Keys("enter")
	r.Until("the draft to be sent", func() bool { return !strings.Contains(field(r), "1230") })
	ready(r)
	if gone(dir) || len(waiting(r)) != 1 {
		t.Fatal("Typing answered the approval.\n", r.Text())
	}
	// Nor does a letter anywhere else in the conversation.
	r.Keys("shift+tab")
	for range 12 {
		if at := r.Focus(); strings.HasPrefix(at, "button") || strings.HasPrefix(at, "textbox") {
			break
		}
		r.Keys("y", "s", "a", "n", "1", "0")
		r.Keys("shift+tab")
	}
	r.Advance(time.Second)
	if gone(dir) || len(waiting(r)) != 1 {
		t.Fatal("A letter answered the approval.\n", r.Text())
	}

	// Another window answers it while the person writes a reason here. It goes, and the keyboard is back in the message field.
	r.Keys("alt+g")
	r.See("Tell the agent why not")
	r.Type("because")
	w := r.Root().Read(r.Link.Waiting())[0]
	if _, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Deny(background(t), &agentv1.DenyRequest{SessionId: w.Session, Id: w.Approval.GetId()}); err != nil {
		t.Fatal(err)
	}
	r.Gone("Allow this?")
	r.Until("the keyboard to be back", func() bool { return r.Focus() == "textbox Message" })
	if gone(dir) {
		t.Fatal("The denied command ran.")
	}

	// One that nobody answers is denied when its time is up.
	r.Gone("A reply runs")
	set(t, "approvals.timeout", "4s")("", r.Conn)
	model.On("LATE", run(command), harness.Say{Text: "Too late."})
	send(r, "LATE please")
	r.See("denied in 0:0")
	r.See("Too late.")
	r.Gone("Allow this?")
	if gone(dir) {
		t.Fatal("The command ran without an answer.")
	}
	told(r, model, "timed out")
}

// field returns the bottom of the screen, where the message field is.
func field(r *harness.Rig) string {
	_, below, _ := strings.Cut(r.Text(), "Message\n")
	return below
}

// TestDoublePress answers with two requests waiting. The second press comes too soon to mean the next request.
func TestDoublePress(t *testing.T) {
	model := harness.NewModel(t)
	dir, command := victim(t)
	model.On("RISK", run(command), harness.Say{Text: "It is over."})
	r := start(t, model, harness.Options{Size: harness.Small})
	send(r, "RISK please")
	r.See("rm -rf")
	first := waiting(r)[0].GetId()
	done := confirm(t, r, "wipe --everything", "Every note goes for good.")
	r.See("1 of 2")
	if got := waiting(r); len(got) != 2 {
		t.Fatalf("%d approvals wait.", len(got))
	}
	look(r, "two")
	ready(r)
	if !r.Shows("rm -rf") || r.Shows("Every note goes") {
		t.Fatal("The request that arrived took the place of the open one.\n", r.Text())
	}
	r.Press("alt+1")
	r.Press("alt+1")
	r.Until("the first to be settled", func() bool { all := waiting(r); return len(all) == 1 && all[0].GetId() != first })
	r.Press("alt+1")
	r.Press("alt+1")
	r.See("Every note goes for good.")
	r.Until("the folder to be removed", func() bool { return gone(dir) })
	select {
	case ok := <-done:
		t.Fatalf("The double press answered the second request with %v.", ok)
	case <-time.After(300 * time.Millisecond):
	}
	look(r, "confirm")
	ready(r)
	r.Keys("alt+1")
	r.Until("the command to be confirmed", func() bool {
		select {
		case ok := <-done:
			return ok
		default:
			return false
		}
	})
}

// confirm has the window ask the server to confirm a command of its own, and returns what the person said.
func confirm(t *testing.T, r *harness.Rig, command, detail string) <-chan bool {
	session := r.Root().Read(r.Link.Ongoing())[0].GetSessionId()
	done := make(chan bool, 1)
	ctx := background(t)
	go func() {
		got, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Confirm(ctx, &agentv1.ConfirmRequest{SessionId: session, Command: command, Detail: detail})
		if err != nil {
			t.Error(err)
		}
		done <- got.GetOk()
	}()
	return done
}

// TestLongCommand holds allowing back until all of the command was on screen, and has the reviewer flag another one.
func TestLongCommand(t *testing.T) {
	model := harness.NewModel(t)
	model.On("Respond with exactly one word", harness.Say{Text: "DENY"})
	dir, command := victim(t)
	var long strings.Builder
	for i := range 60 {
		fmt.Fprintf(&long, "echo step %d of the plan\n", i)
	}
	model.On("RISK", run(long.String()+command), harness.Say{Text: "It is over."})
	r := start(t, model, harness.Options{Size: harness.Small})
	send(r, "RISK please")
	r.See("more lines. Alt G")
	ready(r)
	look(r, "long")
	ready(r)
	r.Keys("alt+1", "alt+1", "alt+2", "alt+3")
	r.See("Nothing was allowed.")
	r.Advance(time.Second)
	if gone(dir) || len(waiting(r)) != 1 {
		t.Fatal("A command nobody saw whole was allowed.")
	}
	if n := transcript(r); n < 8 {
		t.Fatalf("The transcript has %d rows left.\n%s", n, r.Text())
	}
	ahead(r)
	r.Keys("alt+g")
	r.See("step 5 of the plan")
	behind(r)
	r.Shot("long-open-80")
	r.Keys("end") // Jumping over the middle does not show it.
	ready(r)
	r.Keys("alt+1")
	r.See("Nothing was allowed.")
	r.Keys("home")
	for range 20 {
		r.Keys("pgdown")
	}
	r.See(command[len(command)-20:])
	r.Shot("long-read-80")
	r.Keys("alt+1")
	r.See("It is over.")
	if !gone(dir) {
		t.Fatal("The allowed command did not run.")
	}
	focused(r)

	// The reviewer flags the next one. The slip says so and offers no lasting answer.
	if _, err := approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode(background(t), &approvalsv1.ModeRequest{Mode: "smart"}); err != nil {
		t.Fatal(err)
	}
	dir, command = victim(t)
	model.On("DANGER", run(command), harness.Say{Text: "It is over again."})
	send(r, "DANGER please")
	r.See("The reviewer flagged this as dangerous.")
	ready(r)
	look(r, "reviewed")
	if r.Shows("Allow this session") || r.Shows("Always") || r.Shows("lasting") {
		t.Fatal("A lasting answer is offered.\n", r.Text())
	}
	r.Keys("alt+2", "alt+3")
	r.Advance(time.Second)
	if gone(dir) || len(waiting(r)) != 1 {
		t.Fatal("A key without an answer allowed it.")
	}
	r.Keys("alt+1")
	over(r, "It is over again.")
	if !gone(dir) {
		t.Fatal("The allowed command did not run.")
	}
}

// transcript counts the rows between the header and what stands above the message field.
func transcript(r *harness.Rig) int {
	above, _, _ := strings.Cut(r.Text(), "! ")
	return strings.Count(above, "\n") - 2
}

// TestPatch asks about three files at once: one changes, one is created under a name that hides a character, and one goes.
func TestPatch(t *testing.T) {
	model := harness.NewModel(t)
	dir := t.TempDir()
	for name, text := range map[string]string{"notes.txt": "one\ntwo\nthree\nfour\nfive\n", "old.txt": "gone\nsoon\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	patch := "*** Begin Patch\n*** Update File: " + dir + "/notes.txt\n@@\n one\n-two\n+TWO\n+and a half\n three\n*** Add File: " + dir + "/bank\u202etxt.sh\n+#!/bin/sh\n+echo hi\n*** Delete File: " + dir + "/old.txt\n*** End Patch"
	model.On("PATCH", harness.Say{Tool: "patch", Args: map[string]any{"mode": "patch", "patch": patch}}, harness.Say{Text: "It is over."})
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: set(t, "tools.edit_approval", "ask")})
	send(r, "PATCH please")
	r.See("Allow these changes to 3 files?")
	ready(r)
	r.See("more lines. Alt G")
	r.Keys("alt+1")
	r.See("Nothing was allowed.")
	r.Keys("alt+g")
	r.See("@@")
	r.Shot("patch-open-80")
	for range 12 {
		r.Keys("pgdown")
	}
	r.See("Deletes")
	r.See("old.txt")
	r.Keys("esc")
	focused(r)
	look(r, "patch")
	if os.Getenv("ICEBATH_SHOTS") != "" {
		r.Resize(harness.Wide)
		r.Keys("alt+g")
		r.See("@@")
		r.Shot("patch-open-144")
		r.Keys("esc")
		ready(r)
	}
	r.Keys("alt+1")
	r.See("It is over.")
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); !os.IsNotExist(err) {
		t.Fatal("The patch was not applied: ", err)
	}
}

// TestOtherConversations answers for a conversation that is not on screen, and says when another window has it.
func TestOtherConversations(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{Size: harness.Small})
	for _, mine := range []bool{true, false} {
		dir, command := victim(t)
		model.On("RISK", run(command), harness.Say{Text: "It is over."})
		conn, title := r.Conn, "Sweep the cellar"
		if mine {
			conn, title = r.Link.Client().Conn(), "Clean the attic"
		}
		made, err := sessionsv1connect.NewSessionServiceClient(conn).Create(background(t), &sessionsv1.CreateRequest{Title: title, Directory: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{SessionId: made.GetSession().GetId(), Text: "RISK", RequestId: "one"}); err != nil {
			t.Fatal(err)
		}
		r.See(title)
		r.See("1 waiting for you")
		ready(r)
		focused(r)
		r.Keys("alt+1", "alt+2") // The numbers belong to this conversation alone.
		if mine {
			look(r, "other")
		}
		r.Keys("shift+tab", "enter")
		r.See("Open the conversation")
		ready(r)
		look(r, fmt.Sprint("other-open-", mine))
		behind(r)
		if gone(dir) {
			t.Fatal("Something answered for the other conversation.")
		}
		r.Keys("alt+1")
		if mine {
			r.Gone(title)
			r.Until("the folder to be removed", func() bool { return gone(dir) })
			focused(r)
			continue
		}
		r.See("Another window has this conversation open")
		r.Advance(time.Second)
		if gone(dir) || len(waiting(r)) != 1 {
			t.Fatal("This window answered for a conversation another one holds.")
		}
		r.TabTo("button", "Open the conversation")
		r.Keys("enter")
		r.See("ROLE_USER: RISK")
		r.See("Another window has this conversation open")
		ready(r)
		look(r, "held")
		r.Keys("alt+1")
		r.Advance(time.Second)
		if gone(dir) {
			t.Fatal("This window answered for a conversation another one holds.")
		}
	}
}
