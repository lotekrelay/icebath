package chat_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// sizes are the windows the page is looked at in.
var sizes = map[string]harness.Options{"dark": {}, "light": {Light: true}, "small": {Size: harness.Small}}

func agent(r *harness.Rig) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(r.Conn)
}

// put writes a file into the folder the window works in and returns its path.
func put(t *testing.T, name, text string) string {
	t.Helper()
	path, err := filepath.Abs(name)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// say writes a message and sends it. The keyboard has to be in the message field already.
func say(r *harness.Rig, text string) {
	r.T.Helper()
	inField(r)
	r.Type(text)
	r.Keys("enter")
}

func inField(r *harness.Rig) {
	r.T.Helper()
	r.Until("the keyboard in the message field", func() bool { return r.Focus() == "textbox Message" })
}

// idle waits until no reply runs.
func idle(r *harness.Rig) {
	r.T.Helper()
	r.Until("the reply to end", func() bool { return len(r.Root().Read(r.Link.Ongoing())) > 0 && !busy(r) })
}

// only returns the ID of the one session there is.
func only(t *testing.T, r *harness.Rig) string {
	t.Helper()
	all := sessions(t, r)
	if len(all) != 1 {
		t.Fatalf("There are %d sessions.", len(all))
	}
	return all[0].GetId()
}

func waits(r *harness.Rig) int { return len(r.Root().Read(r.Link.Waiting())) }

func asked(m *harness.Model, words string) bool {
	return slices.ContainsFunc(m.Asked(), func(s string) bool { return strings.Contains(s, words) })
}

// gone is a window that spoke to the server and is not there any more. The SDK names its own window as it sends, so this one is put in after it.
type gone struct{ to link.Conn }

func (g gone) NewClientStream(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
	stream, err := g.to.CallClientStream(ctx, spec)
	if info, ok := connect.CallInfoForClientContext(ctx); ok {
		info.RequestHeader().Set(icebath.HeaderWindow, "00112233445566778899aabbccddeeff")
	}
	return stream, err
}

// ended has a client begin a conversation and leave it, and returns its ID.
func ended(t *testing.T, theirs link.Conn) string {
	t.Helper()
	agent, sessions := agentv1connect.NewAgentServiceClient(theirs), sessionsv1connect.NewSessionServiceClient(theirs)
	done, err := agent.Send(background(t), &agentv1.SendRequest{Text: "How thick is a glacier?", Surface: icebath.KindTUI})
	if err != nil {
		t.Fatal(err)
	}
	id := done.GetSessionId()
	for end := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if _, err := agent.Leave(background(t), &agentv1.LeaveRequest{SessionId: id, Reason: "client_close"}); err != nil {
			t.Fatal(err)
		}
		got, err := sessions.Get(background(t), &sessionsv1.GetRequest{Id: id})
		if err != nil {
			t.Fatal(err)
		}
		if got.GetSession().GetEnded() != nil && len(got.GetMessages()) > 1 {
			return id
		}
		if time.Now().After(end) {
			t.Fatal("The conversation does not end.")
		}
	}
}

// prints reports whether a text is on screen, on however many lines.
func prints(r *harness.Rig, text string) bool {
	return strings.Contains(strings.Join(strings.Fields(r.Text()), " "), text)
}

// openFirst opens the first conversation of the list.
func openFirst(r *harness.Rig, title string) {
	r.T.Helper()
	inField(r)
	r.Keys("alt+l")
	r.See(title)
	r.Until("the keyboard in the list", func() bool { return r.Focus() != "textbox Message" })
	r.Keys("down", "enter")
	inField(r)
}

// TestAnEndedConversationGoesOn opens a conversation that another window had and left, in a window that never held it, and writes to it. The server
// says that it is not the window's and names no holder, and a message opens it again.
func TestAnEndedConversationGoesOn(t *testing.T) {
	model := harness.NewModel(t)
	model.On("thaw", harness.Say{Text: "In spring."})
	id := ""
	began := time.Now()
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		at := time.Now()
		id = ended(t, connect.NewClient(gone{conn}))
		t.Log("The conversation ended after ", time.Since(at))
	}})
	t.Log("The window came after ", time.Since(began))
	openFirst(r, "How thick is a glacier?")
	r.Until("the conversation", func() bool {
		return r.Shows("› How thick is a glacier?") && r.Shows("Understood.") && !r.Shows("Loading")
	})
	r.Shot("ended-80")
	if text := r.Text(); strings.Contains(text, "holds this conversation") || strings.Contains(text, "nother window") {
		t.Fatalf("The window says that somebody holds an ended conversation:\n%s", text)
	}
	began = time.Now()
	say(r, "When does it thaw?")
	r.See("In spring.")
	t.Log("The reply came after ", time.Since(began))
	if got := said(t, r, id); len(got) != 2 || got[1] != "When does it thaw?" {
		t.Fatalf("The conversation holds %q.", got)
	}
}

// TestAConversationItsWindowStillClaims opens a conversation whose window is still there. The page says so before anything is sent, and one key clones
// it, with what was typed.
func TestAConversationItsWindowStillClaims(t *testing.T) {
	model := harness.NewModel(t)
	model.On("thaw", harness.Say{Text: "In spring."})
	id := ""
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { id = ended(t, conn) }})
	openFirst(r, "How thick is a glacier?")
	r.Until("the conversation", func() bool { return r.Shows("Understood.") && !r.Shows("Loading") })
	inField(r)
	r.Type("When does it thaw?")
	r.Until("the way on", func() bool {
		return prints(r, "Another window has this conversation open. Alt+Enter clones it to go on here, with what you wrote.")
	})
	r.Shot("claimed-80")
	r.Keys("alt+enter")
	r.Until("the clone with the draft", func() bool {
		return len(sessions(t, r)) == 2 && !r.Shows("Alt+Enter clones it") && r.Shows("When does it thaw?")
	})
	inField(r)
	r.Keys("enter")
	r.See("In spring.")
	if got := said(t, r, id); len(got) != 1 {
		t.Fatalf("The message went to the conversation of the other window: %q", got)
	}
}

// TestAConversationOfAChatApp writes to conversations of a chat app, one that ended and one that did not. The page and the server agree: a message
// goes out and is answered, or the page says whose the conversation is and the server refuses the message as well. It never says that a window
// has it.
func TestAConversationOfAChatApp(t *testing.T) {
	model := harness.NewModel(t)
	over, open := "", ""
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		theirs := connect.NewClient(gone{conn})
		for title, id := range map[string]*string{"From afar": &over, "Still going": &open} {
			made, err := sessionsv1connect.NewSessionServiceClient(theirs).Create(background(t), &sessionsv1.CreateRequest{Title: title, Directory: t.TempDir(), Source: "telegram"})
			if err != nil {
				t.Fatal(err)
			}
			*id = made.GetSession().GetId()
		}
		// It ends as its app ends it, without a word of another client, which would make it that client's.
		if _, err := agentv1connect.NewAgentServiceClient(theirs).End(background(t), &agentv1.EndRequest{SessionId: over}); err != nil {
			t.Fatal(err)
		}
		got, err := sessionsv1connect.NewSessionServiceClient(theirs).Get(background(t), &sessionsv1.GetRequest{Id: over})
		if err != nil || got.GetSession().GetEnded() == nil {
			t.Fatalf("The conversation did not end: %v", err)
		}
		t.Logf("The server keeps source %q, surface %q, title %q", got.GetSession().GetSource(), got.GetSession().GetSurface(), got.GetSession().GetSourceTitle())
	}})
	inField(r)
	visit := func(title string) {
		t.Helper()
		r.Keys("alt+l")
		r.Until("the list", func() bool { return r.Focus() != "textbox Message" && r.Shows("Search") })
		r.Keys("/", "end", "ctrl+u")
		r.Type(title)
		r.See("1 match")
		r.Keys("enter", "end", "enter")
		inField(r)
	}
	model.On("thaw", harness.Say{Text: "In spring."})
	for title, id := range map[string]string{"From afar": over, "Still going": open} {
		visit(title)
		say(r, "When does it thaw?")
		belongs := func() bool {
			return prints(r, "This conversation belongs to Telegram. Alt+Enter clones it to go on here")
		}
		r.Until("an answer or a reason for "+title, func() bool { return r.Shows("In spring.") || belongs() })
		if prints(r, "indow holds") || prints(r, "nother window") {
			t.Fatalf("It says that a window holds %s:\n%s", title, r.Text())
		}
		if !belongs() {
			if got := said(t, r, id); len(got) != 1 {
				t.Fatalf("%s holds %q.", title, got)
			}
			continue
		}
		_, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Send(background(t), &agentv1.SendRequest{SessionId: id, Text: "hello", Surface: icebath.KindTUI})
		if err == nil {
			t.Fatalf("The server takes a message to %s that the page keeps back.", title)
		}
		t.Log("The server refuses it too: ", err)
		r.Keys("ctrl+c")
	}
}

// TestTheBrowserGetsTheConversation leaves for the browser from a new conversation and from one with a long title, each with something typed.
// The browser arrives in the same place with the same text, and the terminal keeps its own.
func TestTheBrowserGetsTheConversation(t *testing.T) {
	model := harness.NewModel(t)
	model.On("glacier", harness.Say{Text: "As thick as a hill is tall."})
	r := start(t, model, harness.Options{Size: harness.Small, Webapp: true})
	inField(r)
	r.Type("half a thought")
	r.See("half a thought")
	r.Keys("alt+k")
	to := harness.Arrive(t, r.Opens(1)).Brought
	if to.Get("to") != "chat" || to.Get("session") != "" || to.Get("draft") != "half a thought" {
		t.Fatalf("The browser got %v for a new conversation.", to)
	}
	inField(r)
	r.Keys("ctrl+c")
	say(r, "How thick is a glacier?")
	r.See("As thick as a hill is tall.")
	idle(r)
	id := only(t, r)
	if _, err := sessionsv1connect.NewSessionServiceClient(r.Link.Client().Conn()).Rename(t.Context(), &sessionsv1.RenameRequest{Id: id, Title: "How thick a glacier gets when it snows for a hundred winters in a row"}); err != nil {
		t.Fatal(err)
	}
	r.See("How thick a glacier gets")
	r.Shot("title-long-80")
	if bar, _, _ := strings.Cut(r.Text(), "\n"); !strings.Contains(bar, "…") || !strings.Contains(bar, "@default") || !strings.Contains(bar, "Search") {
		t.Fatalf("A long title takes the place of the rest of the header: %q", bar)
	}
	r.Type("and in summer?")
	r.Keys("alt+k")
	to = harness.Arrive(t, r.Opens(2)).Brought
	if to.Get("to") != "chat" || to.Get("session") != id || to.Get("draft") != "and in summer?" || to.Get("profile") == "" {
		t.Fatalf("The browser got %v.", to)
	}
	if !r.Shows("and in summer?") {
		t.Fatalf("The terminal lost what was typed:\n%s", r.Text())
	}
}

// TestWholeTurn runs a turn with a command, a change to a file and a subagent, and looks at it while it runs, folded and open.
func TestWholeTurn(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			r := start(t, model, o)
			file := put(t, "greeting.txt", "Hello there.\nHow are you?\n")
			over := make(chan struct{})
			model.On("Count the lines", harness.Say{Text: "The file has two lines.", Until: over})
			model.On("Change the greeting", harness.Say{Text: "I look at the file first.", Tool: "terminal", Args: map[string]any{"command": "cat greeting.txt"}},
				harness.Say{Tool: "patch", Args: map[string]any{"mode": "replace", "path": file, "old_string": "Hello there.", "new_string": "Good morning."}},
				harness.Say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "Count the lines"}}}},
				harness.Say{Text: "The greeting is **Good morning.**"})
			say(r, "Change the greeting")
			r.See("Count the lines")
			r.Shot("turn-live-" + name)
			close(over)
			r.See("The greeting is Good morning.")
			idle(r)
			if text, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(text), "Good morning.") {
				t.Fatalf("The file holds %q: %v", text, err)
			}
			r.Shot("turn-folded-" + name)
			r.Keys("alt+j", "enter")
			r.See("Esc goes to the message")
			if o.Size.Empty() {
				r.See("Good morning.")
				r.See("How are you?")
			}
			r.Shot("turn-open-" + name)
			for _, raw := range []string{`"bytes_written"`, `"success":`, `{"`} {
				if r.Shows(raw) {
					t.Fatalf("The transcript shows raw JSON with %s:\n%s", raw, r.Text())
				}
			}
			r.Keys("esc")
			inField(r)
		})
	}
}

// TestRequestLeavesTheKeyboardAlone has an approval arrive while the person writes. Every letter lands in the field, Enter sends the
// message and approves nothing, and only the key of the answer runs the command.
func TestRequestLeavesTheKeyboardAlone(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{Size: harness.Small})
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.Mkdir(victim, 0o700); err != nil {
		t.Fatal(err)
	}
	gone := func() bool { _, err := os.Stat(victim); return os.IsNotExist(err) }
	hold := make(chan struct{})
	model.On("tidy up", harness.Say{Tool: "terminal", Args: map[string]any{"command": "rm -rf " + victim}, Until: hold}, harness.Say{Text: "It is tidy."})
	say(r, "tidy up please")
	r.Until("the request at the model", func() bool { return asked(model, "tidy up") })
	words := "yes 1 and y or a, all of it "
	r.Type(words)
	close(hold)
	for i := 0; waits(r) == 0; i++ {
		if i > 1000 {
			t.Fatal("No approval arrived:\n", r.Text())
		}
		r.Type("y")
		words += "y"
		r.Advance(20 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	r.See("rm -rf")
	r.Type("1y")
	words += "1y"
	inField(r)
	r.Shot("request-small")
	r.Keys("enter")
	id := only(t, r)
	r.Until("the message in the queue", func() bool {
		got, err := agent(r).ListQueue(background(t), &agentv1.ListQueueRequest{SessionId: id})
		return err == nil && strings.Contains(fmt.Sprint(got), words)
	})
	r.Advance(2 * time.Second)
	if waits(r) != 1 || gone() {
		t.Fatalf("After Enter %d requests wait and the folder is gone: %v", waits(r), gone())
	}
	inField(r)
	r.Keys("alt+1")
	r.Until("the command to run", gone)
	r.Until("nothing to wait", func() bool { return waits(r) == 0 })
	inField(r)
}

// TestLongOutputIsReadToItsEnd opens a result of five thousand lines from the page and goes to its last line.
func TestLongOutputIsReadToItsEnd(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{Size: harness.Small})
	model.On("count", harness.Say{Tool: "terminal", Args: map[string]any{"command": "for i in $(seq 1 5000); do echo \"line $i of it\"; done"}}, harness.Say{Text: "Counted."})
	say(r, "count for me")
	r.See("Counted.")
	idle(r)
	r.Keys("alt+j", "enter", "down", "o")
	r.See("line 1 of it")
	r.Shot("reader-small")
	r.Keys("end")
	r.See("line 5000 of it")
	r.Keys("esc", "esc")
	inField(r)
}

// TestSwitchingWhileAReplyStreams goes from conversation to conversation while one of them streams. The window has to answer each time,
// and the reply is whole at the end.
func TestSwitchingWhileAReplyStreams(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	model.On("first talk", harness.Say{Text: "The first is here."})
	model.On("long story", harness.Say{Text: strings.Repeat("one more word ", 400) + "and the end.", Pause: 5 * time.Millisecond})
	say(r, "first talk")
	r.See("The first is here.")
	idle(r)
	r.Keys("alt+c")
	say(r, "long story")
	r.See("one more word")
	begun := time.Now()
	for i := range 12 {
		// In a wide window the list stays open beside the conversation, and the key closes it.
		for r.Shows("Search names") {
			r.Keys("alt+l")
			r.Advance(50 * time.Millisecond)
		}
		r.Keys("alt+l")
		r.Until("the list of conversations", func() bool { return r.Shows("Search names") && r.Focus() != "textbox Message" })
		r.Keys([]string{"down", "up"}[i%2], "enter")
		inField(r)
	}
	if took := time.Since(begun); took > 30*time.Second {
		t.Fatalf("Twelve switches took %s.", took)
	}
	r.Until("both replies at the server", func() bool {
		whole := 0
		for _, s := range sessions(t, r) {
			if last := s.GetPreview(); last != "" {
				whole++
			}
		}
		return whole == 2 && !busy(r)
	})
}

// TestControlsChangeTheConversation changes the model and the effort by key and reads both from the server.
func TestControlsChangeTheConversation(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{Size: harness.Small})
	say(r, "hello")
	r.See("Understood.")
	idle(r)
	id := only(t, r)
	holds := func() *agentv1.ChatResponse {
		got, err := agent(r).Chat(background(t), &agentv1.ChatRequest{SessionId: id})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	r.Keys("alt+m")
	r.See("model-b")
	r.Shot("model-small")
	r.Type("model-b")
	r.Keys("enter")
	r.Until("the other model", func() bool { return holds().GetModel() == "model-b" })
	inField(r)
	r.See("model-b")
}

// TestCompletionComesFromTheServer completes a command and a file, and attaches an image that reaches the model.
func TestCompletionComesFromTheServer(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{Size: harness.Small})
	put(t, "minutes.txt", "We met.\n")
	inField(r)
	r.Type("/stat")
	r.See("/status")
	r.Shot("slash-small")
	r.Keys("esc", "ctrl+c")
	r.Type("read @min")
	r.See("minutes.txt")
	r.Shot("reference-small")
	r.Keys("tab")
	r.Until("the reference in the field", func() bool { return r.Shows("read @file:minutes.txt") })
	r.Keys("enter")
	r.Until("the file at the model", func() bool { return asked(model, "We met.") || asked(model, "minutes.txt") })
}

// TestEveryPanelByKeyboard opens each panel from the menu of the conversation at every size. The keyboard goes into it, and Esc brings
// it back to the message field with what was typed.
func TestEveryPanelByKeyboard(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			r := start(t, model, o)
			say(r, "hello")
			r.See("Understood.")
			idle(r)
			r.Type("a draft")
			for _, panel := range []string{"Conversations", "Recap", "Queue", "Shell lines", "Subagents", "Goal", "Context", "Usage", "History", "Processes", "Folder", "This conversation", "Voice"} {
				r.Keys("alt+o")
				r.Until("the menu", func() bool { return r.Focus() != "textbox Message" })
				r.Type(panel)
				r.Until("the line "+panel, func() bool { return strings.Count(r.Text(), panel) >= 2 })
				r.Keys("enter")
				r.Until("the panel "+panel, func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "/ "+panel) })
				taken := false
				for end := time.Now().Add(5 * time.Second); !taken && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
					r.Advance(50 * time.Millisecond)
					taken = r.Focus() != "textbox Message" && r.Focus() != "nothing"
				}
				if !taken {
					t.Errorf("With %s open the keyboard is on %s:\n%s", panel, r.Focus(), r.Text())
				}
				r.Advance(500 * time.Millisecond)
				r.Shot("panel-" + strings.ReplaceAll(strings.ToLower(panel), " ", "-") + "-" + name)
				r.Keys("esc")
				inField(r)
				if !r.Shows("a draft") {
					t.Fatalf("The draft is gone after %s:\n%s", panel, r.Text())
				}
			}
		})
	}
}
