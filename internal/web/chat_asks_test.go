package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// askCard is the open request of the active conversation.
const askCard = `document.querySelector('.page:not([hidden]) .pane.active .asks > .ask')`

// asksSet returns a Prepare that saves settings.
func asksSet(pairs ...string) func(*rig) {
	return func(r *rig) {
		for i := 0; i < len(pairs); i += 2 {
			ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: pairs[i], Value: pairs[i+1], Consented: true})
		}
	}
}

// asksVictim makes a folder and returns it with the command that removes it.
func asksVictim(t *testing.T) (dir, command string) {
	dir = filepath.Join(scratch(t), "victim")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, "rm -rf " + dir
}

func asksRun(command string) say {
	return say{Tool: "terminal", Args: map[string]any{"command": command}}
}
func asksGone(dir string) bool { _, err := os.Stat(dir); return os.IsNotExist(err) }

// asksReady waits until the open request shows title and takes answers, and until the message field has the focus or keeps it.
func asksReady(r *rig, title string) {
	r.t.Helper()
	r.Until("the request "+title, askCard+`?.innerText.includes(`+quoted(title)+`)`)
	r.Until("a settled request", `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`)
	// What is not on screen is read first, as a person has to.
	for i := 0; r.Has(".asks .ask .unread") && i < 60; i++ {
		r.Press("Alt+G")
		time.Sleep(60 * time.Millisecond)
	}
	r.Until("a request that takes answers", `(() => { const all = [...`+askCard+`.querySelectorAll('.btn, input')]; return all.some(b => !b.disabled) && all.every(b => b.closest('.question') || !b.disabled) })()`)
}

// asksShared starts a conversation in the terminal and shows it, so both windows write in it.
func asksShared(r *rig, title string) string {
	r.t.Helper()
	id := ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Title: title, Directory: scratch(r.t)}).GetSession().GetId()
	ask(r, r.agent().Send, &agentv1.SendRequest{SessionId: id, Text: "hello", RequestId: "hello"}) // The terminal holds it from here on.
	r.Idle(id)
	r.Visit("chat/" + id)
	r.Until("the conversation", `location.pathname.endsWith(`+quoted(id)+`)`)
	r.See(title)
	asksFocused(r)
	return id
}

// asksShots takes the picture of a state in the dark, in the light and on a phone, and checks each for text that is hard to read and anything past
// the edge. It leaves the window as it was.
func asksShots(r *rig, name string) {
	r.t.Helper()
	look := func(as string) {
		r.t.Helper()
		r.Shot(name + as)
		var wrong []string
		if r.Eval(faults, &wrong); len(wrong) > 0 {
			r.t.Errorf("%s%s:\n%s", name, as, strings.Join(wrong, "\n"))
		}
	}
	look("")
	r.Light(true)
	look("-light")
	r.Light(false)
	r.Size(390, 844)
	look("-phone")
	r.Size(1440, 900)
}

func asksFocused(r *rig) {
	r.t.Helper()
	r.Until("the focus in the message field", `document.activeElement === `+message)
}

// asksWaiting returns the approvals the server has open in the conversation.
func asksWaiting(r *rig) int {
	var n int
	r.Eval(`import('/webapp/js/link/queue.js').then(m => m.waiting.peek().filter(w => w.kind === 'approval').length)`, &n)
	return n
}

func asksTold(r *rig, m *model, words string) {
	r.t.Helper()
	r.Eventually("a tool result with "+words, func() bool { return strings.Contains(strings.Join(m.Told(), "\n"), words) })
}

// TestChatAsksApprovals gives each answer with its key and reads from the server what it did: the folder, what the agent was told, what the
// profile allows from then on, and whether the next command of the kind asks again.
func TestChatAsksApprovals(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{})
	n := 0
	risk := func(asks bool) (string, string) {
		t.Helper()
		n++
		dir, command := asksVictim(t)
		over := fmt.Sprintf("Number %d is over.", n)
		m.On(fmt.Sprintf("RISK %d,", n), asksRun(command), say{Text: over})
		r.Say(fmt.Sprintf("RISK %d, please", n))
		if asks {
			asksReady(r, "rm -rf")
			asksFocused(r)
			if asksGone(dir) {
				t.Fatal("The command ran without an answer.")
			}
		}
		return dir, over
	}
	settle := func(dir, words string, removed bool) {
		t.Helper()
		r.See(words)
		r.Idle(r.Session())
		asksFocused(r)
		if asksGone(dir) != removed {
			t.Fatalf("The folder is gone: %v", asksGone(dir))
		}
	}
	allowed := func(want bool) {
		t.Helper()
		got := ask(r, configv1connect.NewConfigServiceClient(r.Conn).Get, &configv1.GetRequest{Key: "approvals.allowlist"})
		if strings.Contains(got.String(), "delete in root path") != want {
			t.Fatal("The allowlist is ", got)
		}
	}
	dir, words := risk(true)
	asksShots(r, "approval")
	r.Press("Ctrl+Alt+0")
	settle(dir, words, false)
	asksTold(r, m, "denied")

	dir, words = risk(true)
	r.Type("half a though")
	r.Press("Alt+G")
	r.Until("the reason", `document.activeElement.labels?.[0]?.innerText === 'Tell the agent why not'`)
	r.Type("Keep the logs")
	asksShots(r, "approval-reason")
	r.Press("Tab", "Enter")
	settle(dir, words, false)
	asksTold(r, m, "Keep the logs")
	r.Type("t")
	r.Until("the draft as it was", message+`.value === 'half a thought'`)
	r.Clear()

	dir, words = risk(true)
	r.Press("Ctrl+Alt+1")
	settle(dir, words, true)
	dir, words = risk(true)
	r.Press("Ctrl+Alt+2")
	settle(dir, words, true)
	dir, words = risk(false)
	settle(dir, words, true)
	allowed(false)

	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	dir, words = risk(true)
	r.Press("Ctrl+Alt+3")
	settle(dir, words, true)
	allowed(true)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	dir, words = risk(false)
	settle(dir, words, true)
}

// TestChatAsksArriveWhileTyping has an approval arrive in the middle of a word. The word, the caret and the focus stay, and no letter, digit or
// Enter answers it.
func TestChatAsksArriveWhileTyping(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	hold := make(chan struct{})
	first := asksRun(command)
	first.Until = hold
	m.On("RISK", first, say{Text: "It is over."})
	r := talk(t, m, options{})
	asksShared(r, "Sweep the attic")
	r.Say("RISK please")
	r.Type("yes, sa")
	close(hold)
	r.Until("the request", askCard)
	asksFocused(r)
	r.Type("y nay 1230yYsSaA")
	asksReady(r, "rm -rf")
	asksFocused(r)
	r.Until("the whole word", message+`.value === 'yes, say nay 1230yYsSaA'`)
	asksShots(r, "arrived-while-typing")
	r.Press("Enter")
	r.Until("the draft to go", message+`.value === ''`)
	time.Sleep(700 * time.Millisecond) // Long enough for an answer to have an effect.
	if asksGone(dir) || asksWaiting(r) != 1 {
		t.Fatal("Typing answered the request.")
	}
	// Another window answers it while the person writes a reason. The focus is back in the message field.
	r.Press("Alt+G")
	r.Until("the reason", `document.activeElement.labels?.[0]?.innerText === 'Tell the agent why not'`)
	r.Type("because")
	ask(r, r.agent().Deny, &agentv1.DenyRequest{SessionId: r.Session()})
	r.Until("no request", `!`+askCard)
	asksFocused(r)
	if asksGone(dir) {
		t.Fatal("The denied command ran.")
	}
}

// TestChatAsksDoublePress answers with two requests waiting. The one that arrived takes no place of the open one, and the second press comes too
// soon to mean it.
func TestChatAsksDoublePress(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	m.On("RISK", asksRun(command), say{Text: "It is over."})
	r := talk(t, m, options{})
	asksShared(r, "Sweep the attic")
	r.Say("RISK please")
	asksReady(r, "rm -rf")
	done := make(chan bool, 1)
	session := r.Session()
	go func() {
		got, err := r.agent().Confirm(t.Context(), &agentv1.ConfirmRequest{SessionId: session, Command: "wipe --everything", Detail: "Every note goes for good."})
		if err != nil {
			t.Error(err)
		}
		done <- got.GetOk()
	}()
	r.See("1 more waiting")
	asksShots(r, "two")
	r.Until("the first in front", askCard+`.innerText.includes('rm -rf')`)
	r.Press("Ctrl+Alt+1")
	r.Press("Ctrl+Alt+1")
	r.Until("the second in front", askCard+`?.innerText.includes('Every note goes for good.')`)
	r.Press("Ctrl+Alt+1")
	r.Eventually("the folder gone", func() bool { return asksGone(dir) })
	select {
	case ok := <-done:
		t.Fatalf("The double press answered the second request with %v.", ok)
	case <-time.After(300 * time.Millisecond):
	}
	asksReady(r, "Every note goes")
	asksShots(r, "confirm")
	r.Press("Ctrl+Alt+1")
	r.Eventually("the command confirmed", func() bool {
		select {
		case ok := <-done:
			return ok
		default:
			return false
		}
	})
	asksFocused(r)
}

// TestChatAsksLongCommand allows nothing before all of a command was on screen, and reads on with Alt+G.
func TestChatAsksLongCommand(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	var long strings.Builder
	for i := range 60 {
		fmt.Fprintf(&long, "echo step %d of the plan\n", i)
	}
	m.On("RISK", asksRun(long.String()+command), say{Text: "It is over."})
	r := talk(t, m, options{})
	r.Say("RISK please")
	r.See("more lines")
	r.Until("a settled request", `performance.now() > (window.asksAt ??= performance.now()) + 750`)
	asksShots(r, "long")
	r.Press("Ctrl+Alt+1")
	r.See("Nothing was allowed.")
	if asksGone(dir) || asksWaiting(r) != 1 {
		t.Fatal("A command nobody saw whole was allowed.")
	}
	for i := 0; r.Shows("more line"); i++ {
		if i > 40 {
			t.Fatal("Alt+G never came to the end.")
		}
		r.Press("Alt+G")
		time.Sleep(60 * time.Millisecond)
	}
	r.Shot("long-read")
	r.Press("Ctrl+Alt+1")
	r.See("It is over.")
	r.Eventually("the folder gone", func() bool { return asksGone(dir) })
}

// TestChatAsksQuestions answers questions of every shape by keyboard while a draft waits.
func TestChatAsksQuestions(t *testing.T) {
	m := newModel(t)
	batch := say{Tool: "clarify", Args: map[string]any{"questions": []any{
		map[string]any{"question": "Which database should the tests use?", "choices": []any{"Postgres", "SQLite", "Neither of them"}},
		map[string]any{"question": "Which systems have to work?", "choices": []any{"Linux", "macOS", "Windows"}, "multi_select": true},
		map[string]any{"question": "What is the project called?"}}}}
	m.On("ASK all", batch, say{Text: "Thank you."})
	m.On("ASK none", batch, say{Text: "Never mind."})
	r := talk(t, m, options{})
	r.Say("ASK all")
	asksReady(r, "Which database")
	asksFocused(r)
	r.Type("my draft")
	asksShots(r, "questions")
	r.ReachBack("Answer none")
	r.ReachBack("Your answer")
	r.Until("a field", `document.activeElement.matches('input')`)
	r.Type("Icicle 1")
	r.Press("Enter")
	r.Until("the first answer on the server", askCard+`.querySelectorAll('.st.done').length === 1`)
	r.Until("the focus inside", askCard+`.contains(document.activeElement)`)
	asksReady(r, "Which database")
	r.Until("the focus on a choice or its field", `document.activeElement.closest('.question')`)
	r.Reach("Linux")
	r.Press("Space", "ArrowDown", "Space", "ArrowDown", "Space", "ArrowUp", "Space")
	asksShots(r, "questions-many")
	r.Reach("Answer")
	r.Press("Enter")
	r.Until("the second answer on the server", askCard+`.querySelectorAll('.st.done').length === 2`)
	asksReady(r, "Which database")
	r.ReachBack("Postgres")
	r.Press("ArrowDown", "Space")
	r.Reach("Answer")
	r.Press("Enter")
	r.See("Thank you.")
	for _, words := range []string{"SQLite", "Linux", "Windows", "Icicle 1"} {
		asksTold(r, m, words)
	}
	if strings.Contains(strings.Join(m.Told(), ""), `user_response\":[\"macOS`) {
		t.Error("A choice that was taken back was sent.")
	}
	asksFocused(r)
	r.Until("the draft", message+`.value === 'my draft'`)
	r.Clear()

	r.Say("ASK none")
	asksReady(r, "Which database")
	r.Press("Ctrl+Alt+0")
	r.See("Never mind.")
	asksFocused(r)
}

// TestChatAsksOtherConversations shows what waits elsewhere with its name and goes there. A conversation another window holds is not answered.
func TestChatAsksOtherConversations(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{})
	dir, command := asksVictim(t)
	m.On("RISK", asksRun(command), say{Text: "It is over."})
	made := ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Title: "Sweep the cellar", Directory: scratch(t)})
	ask(r, r.agent().Send, &agentv1.SendRequest{SessionId: made.GetSession().GetId(), Text: "RISK", RequestId: "one"})
	r.See("Sweep the cellar")
	r.See("waiting in other conversations")
	asksFocused(r)
	r.Press("Ctrl+Alt+1", "Ctrl+Alt+0")
	asksShots(r, "other")
	r.Press("Alt+G")
	r.Until("the line", `document.activeElement.matches('.waits')`)
	r.Press("Enter")
	r.Until("the conversation", `location.pathname.endsWith(`+quoted(made.GetSession().GetId())+`)`)
	asksReady(r, "rm -rf")
	if asksGone(dir) {
		t.Fatal("Something answered for the other conversation.")
	}
	r.Press("Ctrl+Alt+1")
	r.Eventually("the folder gone", func() bool { return asksGone(dir) })
}

// TestChatAsksHeld opens a conversation the terminal holds in a browser that signed in with the password. It says why nothing is answered there.
func TestChatAsksHeld(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	m.On("RISK", asksRun(command), say{Text: "It is over."})
	r := open(t, options{Door: true, Path: "chat", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	made := ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Title: "Clean the attic", Directory: scratch(t)})
	id := made.GetSession().GetId()
	ask(r, r.agent().Send, &agentv1.SendRequest{SessionId: id, Text: "RISK", RequestId: "one"})
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.See("Clean the attic")
	r.See("answered elsewhere")
	r.Visit("chat/" + id)
	r.See("Another window has this conversation open, so it is answered there.")
	asksShots(r, "held")
	r.Press("Ctrl+Alt+1", "Ctrl+Alt+0")
	time.Sleep(700 * time.Millisecond)
	if asksGone(dir) || asksWaiting(r) != 1 {
		t.Fatal("This window answered for a conversation another one holds.")
	}

	// The other reasons are fed as states of the conversation, since the server here gives only the first.
	feed := func(bar string, seconds int) {
		r.Eval(`import('/webapp/js/link/sessions.js').then(m => { const s = m.followed().find(s => s.id === `+quoted(id)+`); s.state.value = { ...s.state.value, holder: '', mine: false, writeBar: 'WRITE_BAR_`+bar+`', claimedUntil: `+
			fmt.Sprint(seconds)+` ? new Date(Date.now() + `+fmt.Sprint(seconds)+` * 1000) : null } })`, nil)
	}
	feed("SERVER", 0)
	r.See("This conversation belongs to no window")
	feed("PROCESS", 0)
	r.See("Another icebath process runs this conversation")
	feed("CLAIMED", 6)
	r.See("it is kept for that window until")
	asksShots(r, "claimed")
	// The time is over, so the request can be answered. The server knows better here, and its refusal shows on the card.
	r.Allow("failed_precondition", "permission_denied", "412", "400", "403")
	asksReady(r, "rm -rf")
	r.Press("Ctrl+Alt+1")
	r.Until("the refusal", `document.querySelector('.asks .outcome.bad')`)
	if asksGone(dir) || asksWaiting(r) != 1 {
		t.Fatal("This window answered for a conversation another one holds.")
	}
}
