package web

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// chatsStored are the conversations the server has, archived ones too.
func (r *rig) chatsStored() []*sessionsv1.Session {
	r.t.Helper()
	return ask(r, r.sessions().List, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeArchived: true, IncludeEmpty: true}}).GetSessions()
}

// chatsNamed is the stored conversation with a title, or nil.
func (r *rig) chatsNamed(title string) *sessionsv1.Session {
	r.t.Helper()
	all := r.chatsStored()
	if i := slices.IndexFunc(all, func(s *sessionsv1.Session) bool { return s.GetTitle() == title }); i >= 0 {
		return all[i]
	}
	return nil
}

// chatsKeep puts conversations into the store, each with a question and an answer.
func chatsKeep(r *rig, titles ...string) {
	var all []*sessionsv1.Transcript
	for i, title := range titles {
		all = append(all, &sessionsv1.Transcript{Session: &sessionsv1.Session{Id: fmt.Sprintf("20261201_10000%d_kept%02d", i, i), Title: title, Directory: "/srv/" + strings.ToLower(strings.Fields(title)[0]), Source: "webapp"},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "How do I " + strings.ToLower(title) + "?"}, {Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "To " + strings.ToLower(title) + " take ferns and hostas."}}})
	}
	ask(r, r.sessions().Import, &sessionsv1.ImportRequest{Transcripts: all})
}

// chatsRow puts the focus on a conversation in the list, with the keys a person has for it.
func (r *rig) chatsRow(title string) {
	r.t.Helper()
	r.Until("the row "+title, `[...document.querySelectorAll('.sessions .sess')].some(e => e.innerText.includes(`+quoted(title)+`))`)
	r.ReachBack("Find a conversation")
	r.Press("ArrowDown", "Home")
	for range 30 {
		if strings.HasPrefix(r.Focused(), title) {
			return
		}
		r.Press("ArrowDown")
	}
	r.t.Fatalf("The arrows never reached %q. The focus is on %q.", title, r.Focused())
}

// chatsSaved makes the page keep what it hands to the browser as a file, and returns what reads it.
func (r *rig) chatsSaved() func() string {
	r.t.Helper()
	r.Eval(`(() => { window.savedFiles = []; const make = URL.createObjectURL; URL.createObjectURL = (blob) => { blob.text().then((t) => window.savedFiles.push(t)); return make.call(URL, blob) } })()`, nil)
	return func() string {
		r.t.Helper()
		r.Until("a saved file", `window.savedFiles.length > 0`)
		var text string
		r.Eval(`window.savedFiles.splice(0).join('\n')`, &text)
		return text
	}
}

// chatsChoose gives the file field on the page a file of the test.
func (r *rig) chatsChoose(path string) {
	r.t.Helper()
	var root struct{ Root struct{ NodeID int } }
	var node struct{ NodeID int }
	r.must(r.b.call(r.session, "DOM.getDocument", nil, &root))
	r.must(r.b.call(r.session, "DOM.querySelector", map[string]any{"nodeId": root.Root.NodeID, "selector": ".dialog input[type=file]"}, &node))
	r.must(r.b.call(r.session, "DOM.setFileInputFiles", map[string]any{"nodeId": node.NodeID, "files": []string{path}}, nil))
}

// chatsMenu presses an entry of the menu of the conversation.
func (r *rig) chatsMenu(entry string) {
	r.t.Helper()
	r.Reach("What can be done with it")
	r.Press("Enter")
	r.Until("the menu", `document.querySelector('.chatmenu')?.contains(document.activeElement)`)
	for range 30 {
		if strings.HasPrefix(r.Focused(), entry) {
			r.Press("Enter")
			return
		}
		r.Press("ArrowDown")
	}
	r.t.Fatalf("The menu has no %q:\n%s", entry, r.text())
}

var chatsThree = []string{"Plan the garden", "Paint the fence", "Build the bridge"}

func chatsFilled(r *rig) { chatsKeep(r, chatsThree...) }

// TestChatChatsRow renames, pins, archives, marks, branches and deletes from the list, with the keys of a row.
func TestChatChatsRow(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.chatsRow("Plan the garden")
	r.Shot("list")
	r.Press("r")
	r.Until("the field", `document.activeElement?.getAttribute('aria-label') === 'New name'`)
	r.Clear()
	r.Type("Plant the garden")
	r.Shot("rename")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return r.chatsNamed("Plant the garden") != nil })
	r.Until("the row with the focus", `document.activeElement?.innerText.startsWith('Plant the garden')`)
	// A name another one has is refused, and the field stays with what was typed.
	r.Press("r")
	r.Until("the field", `document.activeElement?.getAttribute('aria-label') === 'New name'`)
	r.Clear()
	r.Type("Paint the fence")
	r.Allow("409", "400", "412")
	r.Press("Enter")
	r.Until("the refusal", `document.querySelector('.pen .e')?.innerText.length > 5 && document.activeElement.value === 'Paint the fence'`)
	r.Shot("rename-refused")
	r.Press("Escape")
	r.Until("the row with the focus", `document.activeElement?.innerText.startsWith('Plant the garden')`)

	r.Press("p")
	r.Eventually("the pin", func() bool { return r.chatsNamed("Plant the garden").GetPinned() })
	r.Until("the group of pinned ones first", `document.querySelector('.sessions .label').innerText === 'Pinned'`)
	r.Press("u")
	r.Eventually("the unread mark", func() bool { return r.chatsNamed("Plant the garden").GetUnread() })
	r.Until("the word for it", `document.activeElement.innerText.includes('new')`)
	r.Press("p")
	r.Eventually("no pin", func() bool { return !r.chatsNamed("Plant the garden").GetPinned() })

	r.chatsRow("Paint the fence")
	r.Press("a")
	r.Eventually("the archive", func() bool { return r.chatsNamed("Paint the fence").GetArchived() })
	r.Until("the row to go", `![...document.querySelectorAll('.sessions .sess')].some(e => e.innerText.includes('Paint the fence'))`)
	r.Until("the focus on the next row", `document.activeElement?.classList.contains('sess')`)

	r.chatsRow("Build the bridge")
	r.Press("Delete")
	r.See("Delete “Build the bridge”?")
	r.Shot("delete")
	r.Press("Escape")
	r.Gone("Delete “Build the bridge”?")
	if r.chatsNamed("Build the bridge") == nil {
		t.Fatal("It was deleted without a yes.")
	}
	r.chatsRow("Build the bridge")
	r.Press("Delete")
	r.See("Delete “Build the bridge”?")
	r.Reach("Delete")
	r.Press("Enter")
	r.Eventually("no conversation", func() bool { return r.chatsNamed("Build the bridge") == nil })

	r.chatsRow("Plant the garden")
	r.Press("b")
	from := r.chatsNamed("Plant the garden").GetId()
	made := r.Session()
	if made == from {
		t.Fatal("The branch did not open.")
	}
	r.Eventually("the branch with what was said", func() bool { return strings.Contains(r.chatsSaid(made), "ferns and hostas") })
}

// chatsSaid is the text of every message the server has of a conversation.
func (r *rig) chatsSaid(session string) string {
	var b strings.Builder
	for _, stored := range r.Stored(session) {
		b.WriteString(stored.GetText() + "\n")
	}
	return b.String()
}

// TestChatChatsExportAndImport exports a conversation in every format, deletes it, and imports the file again.
func TestChatChatsExportAndImport(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	saved := r.chatsSaved()
	var lines string
	for i, format := range []string{"md", "jsonl", "html", "qmd", "trace", "trajectory"} {
		r.chatsRow("Plan the garden")
		r.Press("e")
		r.Until("the formats", `document.activeElement?.getAttribute('role') === 'radio'`)
		r.Press("Home")
		for range i {
			r.Press("ArrowDown")
		}
		if i == 0 || i == 4 {
			r.Shot("export-" + format)
		}
		r.Reach("Export it")
		r.Press("Enter")
		text := saved()
		if !strings.Contains(text, "ferns and hostas") {
			t.Errorf("The file in the format %s has not what was said:\n%.600s", format, text)
		}
		if format == "jsonl" {
			lines = text
		}
		r.Until("the dialog to close", `!document.querySelector('.dialog')`)
	}
	r.Shot("exported")
	id := r.chatsNamed("Plan the garden").GetId()
	ask(r, r.sessions().Delete, &sessionsv1.DeleteRequest{Id: id})
	path := filepath.Join(scratch(t), "export.jsonl")
	broken := filepath.Join(filepath.Dir(path), "broken.jsonl")
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("this is no conversation\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Press("Alt+L")
	r.Reach("Import an export")
	r.Press("Enter")
	r.Until("the dialog", `document.querySelector('.dialog input[type=file]')`)
	r.chatsChoose(broken)
	r.Reach("Import it")
	r.Press("Enter")
	r.Until("the refusal", `document.querySelector('.dialog .outcome.bad')?.innerText.length > 5`)
	r.Shot("import-refused")
	r.chatsChoose(path)
	r.Reach("Import it")
	r.Press("Enter")
	r.Eventually("the conversation again", func() bool { s := r.chatsNamed("Plan the garden"); return s != nil && s.GetId() == id })
	r.See("The export is imported")
	r.Until("it in the list", `[...document.querySelectorAll('.sessions .sess')].some(e => e.innerText.includes('Plan the garden'))`)
}

// TestChatChatsSearch finds a conversation by its title and by what was said in it, and opens a hit at its message.
func TestChatChatsSearch(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.chatsRow("Paint the fence")
	r.Press("/")
	r.Type("bridge take ferns")
	r.See("Said in a conversation")
	r.Until("the marked words", `document.querySelector('.sessions .saidhit mark')`)
	r.Shot("search")
	r.Press("ArrowDown")
	r.Press("Enter")
	want := r.chatsNamed("Build the bridge").GetId()
	if got := r.Session(); got != want {
		t.Errorf("The hit opened %s, not %s.", got, want)
	}
	r.Until("the message in the address", `/[?&]message=\d+/.test(location.search)`)
	r.ReachBack("Find a conversation")
	r.Clear()
	r.Type("zebra crossing")
	r.See("Nothing found")
	r.Shot("search-nothing")
}

// TestChatChatsSearchFails has the server refuse the search. The list says so and never that nothing was found.
func TestChatChatsSearchFails(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.Allow("503", "Failed to load")
	r.Eval(`(() => { const real = window.fetch; window.fetch = (path, o) => String(path).endsWith('SessionService/Search') ? Promise.resolve(new Response(JSON.stringify({ code: 'data_loss', message: 'The search index is damaged.' }), { status: 500 })) : real(path, o) })()`, nil)
	r.chatsRow("Paint the fence")
	r.Press("/")
	r.Type("zebra")
	r.See("The search index is damaged.")
	if r.Shows("Nothing found") {
		t.Error("A failed search says that nothing was found.")
	}
	r.Shot("search-failed")
}

// TestChatChatsWaits shows in the list that a conversation waits while another one is open.
func TestChatChatsWaits(t *testing.T) {
	m := newModel(t)
	m.On("Clean up", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "Done."})
	r := talk(t, m, options{Prepare: chatsFilled})
	r.Say("Clean up")
	waits := r.Session()
	r.Eventually("the approval", func() bool {
		return slices.ContainsFunc(ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions(), func(s *agentv1.LiveSession) bool { return s.GetSessionId() == waits && s.GetWaiting() })
	})
	r.chatsRow("Plan the garden")
	r.Press("Enter")
	r.Until("another one", `!location.pathname.endsWith(`+quoted(waits)+`)`)
	r.Until("the words in the list", `document.querySelector('.sessions .st.need')?.innerText.includes('needs your approval')`)
	r.Until("the present one marked", `document.querySelector('.sessions [aria-current]')?.innerText.includes('Plan the garden')`)
	r.Shot("waits")
}

// TestChatChatsHead works on the conversation that shows, from its head: its name in place, its menu and what ends it.
func TestChatChatsHead(t *testing.T) {
	r := talk(t, newModel(t), options{})
	// A change that crosses with one of the server goes again.
	r.Allow("409")
	r.Say("Say hello.")
	first := r.Session()
	r.Idle(first)
	r.Eventually("the stored conversation", func() bool { return len(r.Stored(first)) > 1 })
	r.Until("the head", `!document.querySelector('.headacts .btn').disabled`)
	r.Press("F2")
	r.Until("the field in place of the title", `document.activeElement?.getAttribute('aria-label') === 'Name of the conversation'`)
	r.Clear()
	r.Type("A friendly hello")
	r.Shot("head-rename")
	r.Press("Enter")
	r.Eventually("the name", func() bool { return r.chatsNamed("A friendly hello") != nil })
	r.Until("the title", `document.querySelector('.pane h1').innerText === 'A friendly hello' && document.activeElement === `+message)
	r.chatsMenu("Pin")
	r.Eventually("the pin", func() bool { return r.chatsNamed("A friendly hello").GetPinned() })
	r.Reach("What can be done with it")
	r.Press("Enter")
	r.See("Stop running it")
	r.Shot("menu")
	r.Press("Escape")
	r.chatsMenu("Stop running it")
	r.See("Stop running it?")
	r.Reach("Stop it")
	r.Press("Enter")
	r.See("The server no longer runs this conversation.")
	if slices.ContainsFunc(ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions(), func(s *agentv1.LiveSession) bool { return s.GetSessionId() == first }) {
		t.Error("The server still runs it.")
	}
	r.chatsRow("A friendly hello")
	r.Press("Enter")
	r.Until("it again", `location.pathname.endsWith(`+quoted(first)+`) && !document.querySelector('.headacts .btn').disabled`)
	if len(r.Stored(first)) < 2 {
		t.Error("Stopping it lost what was said.")
	}
	r.chatsMenu("End it")
	r.Reach("End it")
	r.Press("Enter")
	r.Eventually("the end", func() bool { return r.chatsNamed("A friendly hello").GetEnded() != nil })
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	r.chatsRow("A friendly hello")
	r.Press("Enter")
	r.Until("it again", `location.pathname.endsWith(`+quoted(first)+`) && `+message)
	r.Reach("Message")
	r.Say("Once more.")
	r.Eventually("a message that opens it again", func() bool { return strings.Contains(r.chatsSaid(first), "Once more.") })
	r.Idle(first)
	r.chatsMenu("Start over")
	r.Reach("Start over")
	r.Press("Enter")
	r.Until("another conversation", `!location.pathname.endsWith(`+quoted(first)+`) && /chat\/.+/.test(location.pathname)`)
	second := r.Session()
	if len(r.Stored(second)) != 0 {
		t.Error("The conversation that replaced it is not empty.")
	}
	r.chatsMenu("Leave it")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
}

// TestChatChatsGuest opens a conversation of the terminal. It offers nothing that ends it, and says why.
func TestChatChatsGuest(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{})
	session := ask(r, r.agent().Send, &agentv1.SendRequest{Text: "From the terminal"}).GetSessionId()
	r.Idle(session)
	r.Visit("chat/" + session)
	r.Until("the holder", `document.querySelector('.headacts') && !document.querySelector('.headacts .btn').disabled`)
	r.Eventually("the terminal to hold it", func() bool {
		return slices.ContainsFunc(ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions(), func(s *agentv1.LiveSession) bool { return s.GetSessionId() == session && s.GetMine() })
	})
	for range 20 {
		r.Reach("What can be done with it")
		r.Press("Enter")
		r.Until("the menu", `document.querySelector('.chatmenu')?.contains(document.activeElement)`)
		if r.Has(".chatmenu .why") {
			break
		}
		// The window has not heard yet who holds it.
		r.Press("Escape")
	}
	var menu string
	r.Eval(`document.querySelector('.chatmenu').innerText`, &menu)
	for _, entry := range []string{"End it", "Stop running it", "Start over", "Delete"} {
		if strings.Contains(menu, "\n"+entry+"\n") || strings.HasSuffix(menu, "\n"+entry) {
			t.Errorf("The menu of the terminal's conversation offers %s:\n%s", entry, menu)
		}
	}
	r.Shot("guest")
}

// TestChatChatsDoor signs in with the password. The terminal's conversation is not this browser's to write in, and a clone of it is.
func TestChatChatsDoor(t *testing.T) {
	r := chatsDoor(t, newModel(t), nil)
	session := ask(r, r.agent().Send, &agentv1.SendRequest{Text: "From the terminal"}).GetSessionId()
	r.Idle(session)
	r.Visit("chat/" + session)
	r.Until("no field", `!`+message)
	r.See("lone")
	r.Shot("door")
	// The list offers no change of it either, and says why.
	r.Until("the mark on its row", `document.querySelector('.sessions')?.innerText.includes('read only')`)
	r.ReachBack("Find a conversation")
	r.Press("ArrowDown", "Home", "m")
	r.Until("the reason in the menu", `document.querySelector('.chatmenu .why')?.innerText.includes('Another window holds')`)
	r.Until("no change in it", `![...document.querySelectorAll('.chatmenu .mi')].some(e => /^(Rename|Pin|Archive|Delete)/.test(e.innerText))`)
	r.Shot("door-row")
	r.Press("Escape")
	r.Reach("Branch")
	r.Press("Enter")
	r.Until("the clone", `/chat\/.+/.test(location.pathname) && !location.pathname.endsWith(`+quoted(session)+`)`)
	r.Until("a field to write in", message)
	r.Visit("chat")
	r.Until("where it starts", `document.querySelector('.startsat')`)
	r.Reach("Where it starts")
	r.Press("Enter")
	r.See("the server makes a worktree only for a client on its own computer")
	r.Shot("door-start")
}

// chatsDoor is talk for a browser that signed in with the server's password.
func chatsDoor(t *testing.T, m *model, prepare func(r *rig)) *rig {
	t.Helper()
	r := open(t, options{Door: true, Path: "chat", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		if prepare != nil {
			prepare(r)
		}
	}})
	r.Until("the password field with the focus", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the message field", message)
	return r
}

// TestChatChatsReload loads the page again in a conversation and writes at once: it is the same window to the server.
func TestChatChatsReload(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Say("Before loading again")
	session := r.Session()
	r.Idle(session)
	r.Go("http://" + r.Address + "/webapp/chat/" + session)
	r.Until("the message field", message)
	r.Reach("Message")
	r.Say("Right after it")
	r.Eventually("the message", func() bool { return strings.Contains(r.chatsSaid(session), "Right after it") })
	r.Until("nothing refused", message+`.value === ''`)
}

// chatsForeign writes conversations of another coding agent into the home of the test.
func chatsForeign(t *testing.T) func(r *rig) {
	return func(*rig) {
		home, err := os.UserHomeDir()
		if err != nil || !strings.HasPrefix(home, base) {
			t.Fatalf("The home of the test is %s (%v), outside its scratch folder.", home, err)
		}
		folder := filepath.Join(home, ".claude", "projects", "-srv-bridge")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		var lines []string
		for i, said := range []string{"Weld the bridge", "I will weld it in blue."} {
			role := []string{"user", "assistant"}[i]
			line, _ := json.Marshal(map[string]any{"type": role, "sessionId": "one", "cwd": "/srv/bridge", "timestamp": "2026-12-01T10:00:00Z", "message": map[string]any{"role": role, "content": said}})
			lines = append(lines, string(line))
		}
		if err := os.WriteFile(filepath.Join(folder, "one.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *rig) chatsAdopt() {
	r.t.Helper()
	r.Press("Alt+L")
	r.Reach("Take over from another agent")
	r.Press("Enter")
	r.See("Weld the bridge")
	r.Until("the search", `document.querySelector('.dialog .search input')`)
	r.Reach("Find a conversation of")
	r.Press("ArrowDown")
	r.Press("Enter")
}

// TestChatChatsAdopt reads a conversation of another agent and takes it over.
func TestChatChatsAdopt(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsForeign(t)})
	r.chatsAdopt()
	r.See("I will weld it in blue.")
	r.Shot("adopt")
	r.Reach("Take it over")
	r.Press("Enter")
	session := r.Session()
	if text := r.chatsSaid(session); !strings.Contains(text, "weld it in blue") {
		t.Errorf("What was taken over reads %q.", text)
	}
}

// TestChatChatsAdoptDoor takes one over in a browser with the password, which reads it first like any other.
func TestChatChatsAdoptDoor(t *testing.T) {
	r := chatsDoor(t, newModel(t), chatsForeign(t))
	r.chatsAdopt()
	// The list names it by a handle, so a browser on another computer reads it too.
	r.See("I will weld it in blue.")
	r.Shot("adopt-door")
	r.Reach("Take it over")
	r.Press("Enter")
	if text := r.chatsSaid(r.Session()); !strings.Contains(text, "weld it in blue") {
		t.Errorf("What was taken over reads %q.", text)
	}
}

// TestChatChatsMany chooses several, archives them after a look at what goes, and deletes others.
func TestChatChatsMany(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.Press("Alt+L")
	r.Until("the search with the focus", `document.querySelector('.chats .search input') === document.activeElement && document.querySelectorAll('.crow').length === 3`)
	r.Press("ArrowDown")
	r.Press("Space", "ArrowDown", "Space")
	r.See("2 chosen")
	r.Shot("many")
	r.ReachBack("Archive")
	r.Press("Enter")
	r.See("2 conversations go into the archive.")
	r.Shot("archive-trial")
	archived := func() (n int) {
		for _, s := range r.chatsStored() {
			if s.GetArchived() {
				n++
			}
		}
		return n
	}
	if archived() != 0 {
		t.Fatal("Looking at what would go archived it.")
	}
	r.Reach("Archive them")
	r.Press("Enter")
	r.Eventually("two in the archive", func() bool { return archived() == 2 })
	r.Until("one left", `!document.querySelector('.dialog') && document.querySelectorAll('.crow').length === 1`)
	r.Reach("Find a conversation or what was said")
	r.Press("ArrowDown")
	r.Press("Space")
	r.ReachBack("Delete")
	r.Press("Enter")
	r.See("Delete 1 conversation?")
	r.Reach("Delete them")
	r.Press("Enter")
	r.Eventually("two left", func() bool { return len(r.chatsStored()) == 2 })
	r.See("No conversations")
	r.Shot("none")
	// The server's own condition brings the archived ones back.
	r.Reach("Find a conversation or what was said")
	r.Press("Tab")
	r.Press("Enter")
	r.Reach("Archived")
	r.Press("Space")
	r.Until("the archived ones", `document.querySelectorAll('.crow').length === 2`)
	r.Shot("filter")
}

// TestChatChatsSweep archives what nobody used for the time the server suggests, after a look at what that takes.
func TestChatChatsSweep(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		chatsFilled(r)
		old := timestamppb.New(time.Now().AddDate(0, 0, -60))
		ask(r, r.sessions().Import, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Title: "Long ago", Directory: "/srv/old", Source: "webapp", Created: old, Updated: old},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "An old question", Time: old}}}}})
	}})
	r.Press("Alt+L")
	r.Reach("Archive old ones")
	r.Press("Enter")
	r.See("1 conversation goes into the archive.")
	r.Until("the one it takes", `document.querySelector('.dialog .taken')?.innerText.includes('Long ago')`)
	r.Shot("sweep")
	r.Reach("Archive them")
	r.Press("Enter")
	r.Eventually("the old one in the archive, and it alone", func() bool {
		for _, s := range r.chatsStored() {
			if s.GetArchived() != (s.GetTitle() == "Long ago") {
				return false
			}
		}
		return true
	})
}

// TestChatChatsRecap reads the recap and the timeline, and opens a prompt from it.
func TestChatChatsRecap(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.chatsRow("Plan the garden")
	r.Press("Enter")
	id := r.Session()
	r.chatsMenu("Recap")
	r.See("To plan the garden take ferns and hostas.")
	r.Shot("recap")
	r.Press("Escape")
	r.Until("no panel", `!document.querySelector('.panel')`)
	r.chatsMenu("Timeline")
	r.Until("the prompt", `document.querySelector('.crow.moment')?.innerText.includes('How do I plan the garden?')`)
	r.Shot("timeline")
	r.Reach("How do I plan")
	r.Press("Enter")
	r.Until("the prompt in the address", `location.pathname.endsWith(`+quoted(id)+`) && /message=\d+/.test(location.search)`)
	r.Visit("chat/" + id + "?panel=recap&about=inventory")
	r.See("It can use")
	r.Shot("inventory")
}

// TestChatChatsStart starts a conversation in a folder without a message, and goes on with the last one.
func TestChatChatsStart(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.See("Go on with")
	r.Shot("start")
	r.ReachBack("Where it starts")
	r.Press("Enter")
	r.Reach("Folder")
	r.Type("code/site")
	r.Allow("400")
	r.Reach("Start it without a message")
	r.Press("Enter")
	r.Until("the server's words on the folder", `document.querySelector('.startsat .e')?.innerText.includes('absolute path')`)
	r.Shot("start-refused")
	r.ReachBack("Folder")
	r.Clear()
	folder := scratch(t)
	r.Type(folder)
	r.Reach("Title")
	r.Type("An empty start")
	r.Reach("Start it without a message")
	r.Press("Enter")
	made := r.Session()
	s := r.chatsBy(made)
	if s.GetTitle() != "An empty start" || s.GetDirectory() != folder {
		t.Errorf("It started as %q in %q.", s.GetTitle(), s.GetDirectory())
	}
}

func (r *rig) chatsBy(id string) *sessionsv1.Session {
	r.t.Helper()
	return ask(r, r.sessions().Resolve, &sessionsv1.ResolveRequest{Ref: id}).GetSession()
}

// chatsCrash starts a reply, kills the server while it runs, and starts another one. It returns the conversation, which has a lost reply then.
func chatsCrash(t *testing.T, m *model, o options) (*rig, string) {
	t.Helper()
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	m.On("Take your time", say{Until: hold, Text: "Never said."})
	// A browser stays signed in through the restart only while the web client is kept on.
	o.Prepare = func(r *rig) {
		ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Turn, &webappv1.TurnRequest{On: true})
		// The server would go on with the reply by itself, and nothing would be lost.
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "sessions.auto_continue.enabled", Value: "false"})
	}
	r := talk(t, m, o)
	r.Allow("WebSocket", "Failed to load", "ERR_", "503", "502")
	r.Say("Take your time")
	session := r.Session()
	r.Eventually("the reply", func() bool {
		return len(m.Asked()) > 0 && slices.ContainsFunc(ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions(), func(s *agentv1.LiveSession) bool { return s.GetSessionId() == session && s.GetBusy() })
	})
	address := r.Address
	_ = r.server.Process.Kill()
	_ = r.server.Wait()
	_ = r.alive.Close()
	r.Terminal, r.Conn = nil, nil
	m.On("", say{Text: "Here is the rest."})
	r.start(t, address)
	r.attach(t, terminal)
	r.Eventually("a lost reply", func() bool { return r.chatsLost(session) == 1 })
	r.See("The reply to “Take your time” was interrupted after it began at")
	return r, session
}

// chatsLost counts the lost replies of a conversation.
func (r *rig) chatsLost(session string) int {
	r.t.Helper()
	return len(ask(r, r.sessions().Lost, &sessionsv1.LostRequest{Session: session}).GetAdmissions())
}

// TestChatChatsLostDiscard discards a reply a crash of the server lost. The conversation then takes a message.
func TestChatChatsLostDiscard(t *testing.T) {
	r, session := chatsCrash(t, newModel(t), options{})
	r.Until("the word in the list", `document.querySelector('.sessions')?.innerText.includes('reply interrupted')`)
	r.Shot("lost")
	r.Reach("Discard")
	r.Press("Enter")
	r.Eventually("no lost reply", func() bool { return r.chatsLost(session) == 0 })
	r.Gone("was interrupted after it began")
	r.Reach("Message")
	r.Say("Something else")
	r.Eventually("the message", func() bool { return strings.Contains(r.chatsSaid(session), "Here is the rest.") })
}

// TestChatChatsDeleteBlocked deletes a conversation with a lost reply. The server refuses, and the second question clears what blocks it.
func TestChatChatsDeleteBlocked(t *testing.T) {
	r, session := chatsCrash(t, newModel(t), options{})
	r.Allow("400", "409", "412")
	r.chatsRow("Take your time")
	r.Press("Delete")
	r.See("Delete “Take your time”?")
	r.Reach("Delete")
	r.Press("Enter")
	r.See("Clear what blocks it, then delete it?")
	r.See("has a turn that stopped without a known outcome")
	if r.Shows(session) {
		t.Error("The question names the conversation by its ID.")
	}
	r.Shot("delete-blocked")
	if len(r.chatsStored()) != 1 {
		t.Fatal("It was deleted before the second yes.")
	}
	r.Reach("Clear and delete")
	r.Press("Enter")
	r.Eventually("no conversation", func() bool { return len(r.chatsStored()) == 0 })
	r.Until("a new conversation in its place", `location.pathname === '/webapp/chat'`)
}

// TestChatChatsExportAndDelete exports a conversation and has it deleted once the file is safe.
func TestChatChatsExportAndDelete(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	saved := r.chatsSaved()
	r.chatsRow("Plan the garden")
	r.Press("e")
	r.Until("the formats", `document.activeElement?.getAttribute('role') === 'radio'`)
	r.Press("Home")
	r.Reach("Delete the conversation afterwards")
	r.Press("Space")
	r.Reach("Export it")
	r.Press("Enter")
	if text := saved(); !strings.Contains(text, "ferns and hostas") {
		t.Errorf("The file has not what was said:\n%.600s", text)
	}
	r.See("Delete “Plan the garden” too?")
	if r.chatsNamed("Plan the garden") == nil {
		t.Fatal("It was deleted before the yes.")
	}
	r.Reach("Delete it")
	r.Press("Enter")
	r.Eventually("no such conversation", func() bool { return r.chatsNamed("Plan the garden") == nil })
}

// TestChatChatsLostContinue goes on with a reply a crash of the server lost.
func TestChatChatsLostContinue(t *testing.T) {
	r, session := chatsCrash(t, newModel(t), options{})
	r.Reach("Continue")
	r.Press("Enter")
	r.Eventually("the rest of the reply", func() bool {
		return r.chatsLost(session) == 0 && strings.Contains(r.chatsSaid(session), "Here is the rest.")
	})
	r.Gone("was interrupted after it began")
}

// TestChatChatsCopy copies a conversation to another profile and shows the copy there, while the window stays in its own.
func TestChatChatsCopy(t *testing.T) {
	// Only a browser with the password may make a profile, so the other one is made from it.
	r := chatsDoor(t, newModel(t), chatsFilled)
	r.Eval(`(async () => {
  const [{ send }, { ProfileService }, { readProfiles }] = await Promise.all([import('/webapp/js/link/call.js'), import('/webapp/js/gen/profile.js'), import('/webapp/js/link/server.js')])
  await send(ProfileService.Create({ name: 'work' }))
  await readProfiles()
})()`, nil)
	r.chatsRow("Plan the garden")
	r.Press("Enter")
	from := r.Session()
	r.Until("the head", `!document.querySelector('.headacts .btn').disabled`)
	r.chatsMenu("Copy to another profile")
	r.Until("the profiles", `document.activeElement?.tagName === 'SELECT' && document.activeElement.value === 'work'`)
	r.Shot("copy")
	r.Reach("Copy it")
	r.Press("Enter")
	r.Until("the copy", `!location.pathname.endsWith(`+quoted(from)+`) && location.search.includes('profile=work')`)
	text := ""
	for _, m := range ask(r, r.sessions().Page, &sessionsv1.PageRequest{Id: r.Session(), Profile: "work", View: "display"}).GetMessages() {
		text += m.GetText()
	}
	if !strings.Contains(text, "ferns and hostas") {
		t.Errorf("The copy reads %q.", text)
	}
	r.Until("the profile beside the title", `document.querySelector('.headtags')?.innerText.includes('in work')`)
	r.Shot("copied")
}

// TestChatChatsClosing says what goes on without the window, and lets go of its conversations: one that rests is free for the terminal at
// once, and one with a reply that runs goes on.
func TestChatChatsClosing(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("Take your time", say{Until: hold, Text: "At last."})
	r := talk(t, m, options{})
	r.Say("Say hello.")
	rests := r.Session()
	r.Idle(rests)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	r.Say("Take your time")
	works := r.Session()
	r.Until("the working one in the list", `document.querySelector('.sessions .st.run')?.innerText.includes('working')`)
	r.ReachBack("Filter, import and more")
	r.Press("Enter")
	r.Until("the menu", `document.querySelector('.pop.menu')`)
	r.Press("End", "Enter")
	r.See("Before you close this window")
	r.See("a reply runs")
	r.Shot("closing")
	r.Reach("Leave them all")
	r.Press("Enter")
	r.See("You can close this tab now.")
	r.Shot("closing-done")
	if _, err := r.agent().Send(t.Context(), &agentv1.SendRequest{SessionId: rests, Text: "From the terminal"}); err != nil {
		t.Errorf("The terminal may not write in the one that rested: %v", err)
	}
	close(hold)
	r.Eventually("the end of the reply that ran", func() bool { return strings.Contains(r.chatsSaid(works), "At last.") })
	r.Eventually("the end of its conversation", func() bool { return r.chatsBy(works).GetEnded() != nil })
}

// TestChatChatsLong opens a list of six hundred conversations and goes down to the oldest one with the End key. It reads more as it goes.
func TestChatChatsLong(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		all := make([]*sessionsv1.Transcript, 600)
		for i := range all {
			all[i] = &sessionsv1.Transcript{Session: &sessionsv1.Session{Title: fmt.Sprintf("Conversation %03d", i), Directory: "/srv/many", Source: "webapp"},
				Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: fmt.Sprintf("Question %d", i)}}}
		}
		// The server takes at most 500 at once.
		for part := range slices.Chunk(all, 300) {
			ask(r, r.sessions().Import, &sessionsv1.ImportRequest{Transcripts: part})
		}
	}})
	const drawn = `document.querySelectorAll('.sessions .sess').length`
	r.Until("the first rows", drawn+` >= 100`)
	var n int
	r.Eval(drawn, &n)
	if n > 200 {
		t.Errorf("It drew %d rows at once.", n)
	}
	r.ReachBack("Find a conversation")
	r.Press("ArrowDown")
	for range 40 {
		r.Eval(drawn, &n)
		if n == 600 {
			break
		}
		r.Press("End")
		r.Until("more rows", fmt.Sprintf(drawn+` > %d`, n))
	}
	if n != 600 {
		t.Fatalf("The list ends after %d of 600.", n)
	}
	r.Until("the focus in the list", `document.activeElement?.classList.contains('sess')`)
}

// chatsLive is what the server does with a conversation now, in any profile, or nil.
func (r *rig) chatsLive(profile, session string) *agentv1.LiveSession {
	r.t.Helper()
	all := ask(r, r.agent().Live, &agentv1.LiveRequest{Profile: profile}).GetSessions()
	if i := slices.IndexFunc(all, func(s *agentv1.LiveSession) bool { return s.GetSessionId() == session }); i >= 0 {
		return all[i]
	}
	return nil
}

// chatsProfile makes a second profile with the settings and the model of the window's own.
func (r *rig) chatsProfile(name string) {
	r.t.Helper()
	r.Eval(`(async () => {
  const [{ send }, { ProfileService }, { readProfiles }] = await Promise.all([import('/webapp/js/link/call.js'), import('/webapp/js/gen/profile.js'), import('/webapp/js/link/server.js')])
  await send(ProfileService.Create({ name: '`+name+`', clone: true }))
  await readProfiles()
})()`, nil)
}

// TestChatChatsNoticesLeaveRoom shows the answers to a lost reply while the server's notice about the crash shows too. No notice lies over them.
func TestChatChatsNoticesLeaveRoom(t *testing.T) {
	for _, o := range []struct {
		name string
		options
	}{{"wide", options{}}, {"phone", options{Phone: true}}} {
		t.Run(o.name, func(t *testing.T) {
			r, session := chatsCrash(t, newModel(t), o.options)
			r.Until("the notice", `document.querySelector('.toasts .toast')?.checkVisibility()`)
			for _, answer := range []string{"Continue", "Discard"} {
				var covered []string
				r.Eval(`(() => {
  const view = document.querySelector('.toasts:not(.later)').getBoundingClientRect(), button = [...document.querySelectorAll('.lostline button')].find(b => b.innerText.trim() === '`+answer+`'), a = button.getBoundingClientRect()
  const out = [...document.querySelectorAll('.toast')].filter(t => { const b = t.getBoundingClientRect(); return a.left < b.right && b.left < a.right && a.top < Math.min(b.bottom, view.bottom) && Math.max(b.top, view.top) < a.bottom }).map(t => t.innerText)
  if (a.width < 20 || a.right > innerWidth || a.bottom > innerHeight || a.top < 0) out.push('it is not in the window: ' + JSON.stringify(a))
  if (!button.contains(document.elementFromPoint((a.left + a.right) / 2, (a.top + a.bottom) / 2))) out.push('something lies over its middle')
  return out
})()`, &covered)
				for _, c := range covered {
					t.Errorf("%s: %s", answer, c)
				}
			}
			r.Shot("lost-notice-" + o.name)
			r.Reach("Discard")
			r.Press("Enter")
			r.Eventually("no lost reply", func() bool { return r.chatsLost(session) == 0 })
			r.Until("the notices free to go back", `!document.body.classList.contains('lost-shown')`)
		})
	}
}

// TestChatChatsNoticesNarrow has notices come on a narrow window while a request waits. They lie over neither the message field nor the request.
func TestChatChatsNoticesNarrow(t *testing.T) {
	m := newModel(t)
	m.On("Clean up", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "Done."})
	r := talk(t, m, options{Phone: true})
	r.Say("Clean up")
	session := r.Session()
	r.Eventually("the approval", func() bool { return r.chatsLive("", session).GetWaiting() })
	r.Until("the request", `document.querySelector('.page:not([hidden]) .ask')?.checkVisibility()`)
	r.Eval(`import('/webapp/js/link/desk.js').then(m => { for (const n of [1, 2]) m.tell({ tone: 'warn', title: 'From the server ' + n, said: 'A setting of the profile has a value it does not take, so the default is used until it is changed. '.repeat(3) }) })`, nil)
	r.Until("both notices", `document.querySelectorAll('.toasts:not(.later) .toast').length >= 2`)
	for _, size := range [][2]int{{390, 844}, {1000, 800}} {
		r.Size(size[0], size[1])
		r.Until("the request in sight", `(() => { const a = document.querySelector('.page:not([hidden]) .ask .acts').getBoundingClientRect(); return a.height > 0 && a.bottom <= innerHeight })()`)
		var wrong []string
		r.Eval(`(() => {
  const n = document.querySelector('.toasts:not(.later)').getBoundingClientRect(), out = []
  if (n.top < 0 || n.right > innerWidth || n.height < 40 || n.height > 50) out.push('the notices are not in the window: ' + JSON.stringify(n))
  for (const what of ['.composer .box', '.ask', '.ask .acts']) {
    const a = document.querySelector('.page:not([hidden]) ' + what).getBoundingClientRect()
    if (a.left < n.right && n.left < a.right && a.top < n.bottom && n.top < a.bottom) out.push('the notices from ' + n.top + ' to ' + n.bottom + ' lie over ' + what + ' from ' + a.top + ' to ' + a.bottom)
  }
  return out
})()`, &wrong)
		for _, w := range wrong {
			t.Errorf("At %d by %d %s", size[0], size[1], w)
		}
		r.Shot(fmt.Sprintf("notices-%d", size[0]))
		// Both open for the person who goes to them, and each can be closed.
		r.Eval(`document.activeElement.blur()`, nil)
		r.ReachBack("Close")
		r.Until("both in full", `[...document.querySelectorAll('.toasts:not(.later) .toast')].slice(-2).every(t => t.getBoundingClientRect().height > 60 && t.innerText.includes('until it is changed'))`)
		r.Shot(fmt.Sprintf("notices-%d-open", size[0]))
		r.Reach("Message")
	}
}

// TestChatChatsRecapPerson shows as said last what the person wrote, and not what icebath put in to have the agent go on.
func TestChatChatsRecapPerson(t *testing.T) {
	const internal = "[ASYNC DELEGATION BATCH COMPLETE: 1 task]"
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		ask(r, r.sessions().Import, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Title: "Audit", Directory: "/srv/audit", Source: "webapp"}, Messages: []*sessionsv1.Message{
			{Role: sessionsv1.Role_ROLE_USER, Text: "Audit the gateway"}, {Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "A subagent looks at it."},
			{Role: sessionsv1.Role_ROLE_USER, Text: internal, Display: "async_delegation_complete", Once: "delegation:d1:done"}, {Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "The gateway is clean."}}}}})
	}})
	r.chatsRow("Audit")
	r.Press("Enter")
	r.chatsMenu("Recap")
	r.Until("what the person and the agent said last", `(() => { const t = document.querySelector('.recap')?.innerText ?? ''; return t.includes('Audit the gateway') && t.includes('The gateway is clean.') })()`)
	var recap string
	r.Eval(`document.querySelector('.recap').innerText`, &recap)
	if strings.Contains(recap, "ASYNC DELEGATION") {
		t.Errorf("The recap shows the text icebath wrote for the model:\n%s", recap)
	}
	r.Reach("What happened")
	r.Press("ArrowRight", "Enter")
	r.Until("one prompt in the timeline", `document.querySelectorAll('.crow.moment').length === 1`)
	// The words of the first tab begin where those of the panel's title do.
	r.Until("the tabs in line with the title", `(() => { const x = (e) => { const g = document.createRange(); g.selectNodeContents(e); return g.getBoundingClientRect().left }; return Math.abs(x(document.querySelector('.recap [role=tab]')) - x(document.querySelector('.panel > .ph h2'))) < 1.5 })()`)
}

// TestChatChatsSchedule runs a scheduled job. Its conversation works without a window, the list says so and offers no change of it.
func TestChatChatsSchedule(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("Water the ferns", say{Until: hold, Text: "Watered."})
	r := talk(t, m, options{Prepare: chatsFilled})
	jobs := cronv1connect.NewCronServiceClient(r.Conn)
	name, prompt, schedule := "Ferns", "Water the ferns", "0 9 1 1 *"
	job := ask(r, jobs.Save, &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: &name, Prompt: &prompt, Schedule: &schedule}}).GetJob()
	ask(r, jobs.Run, &cronv1.RunRequest{Id: job.GetId()})
	var session string
	r.Eventually("the run", func() bool {
		for _, s := range ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions() {
			if s.GetSurface() == "cron" && s.GetBusy() && s.GetHolder() == "" {
				session = s.GetSessionId()
			}
		}
		return session != ""
	})
	r.See("1 without a window")
	r.Reach("1 without a window")
	r.Press("Enter")
	r.Until("that one alone", `document.querySelectorAll('.sessions .sess').length === 1 && document.querySelector('.sessions .sess').innerText.includes('working')`)
	r.Until("the mark on it", `document.querySelector('.sessions .sess').innerText.includes('read only')`)
	r.Shot("alone")
	r.Reach("Ferns")
	r.Press("m")
	r.Until("whose it is", `document.querySelector('.chatmenu .why')?.innerText.includes('for a schedule')`)
	r.Until("no change of it", `![...document.querySelectorAll('.chatmenu .mi')].some(e => /^(Rename|Pin|Archive|Mark|Stop|Delete)/.test(e.innerText))`)
	r.Shot("schedule-menu")
	r.Press("Escape")
	before := r.chatsBy(session)
	r.Press("p", "a", "Delete")
	if after := r.chatsBy(session); after.GetPinned() != before.GetPinned() || after.GetArchived() != before.GetArchived() {
		t.Error("A key changed the conversation of the schedule.")
	}
	close(hold)
	r.Gone("without a window")
	r.Until("the others again", `document.querySelectorAll('.sessions .sess').length === 3`)
}

// TestChatChatsOtherProfile has a reply run in another profile. It is in this window's list with its profile, and opens from there.
func TestChatChatsOtherProfile(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("Work slowly", say{Until: hold, Text: "All done."})
	r := talk(t, m, options{Prepare: chatsFilled})
	r.chatsProfile("work")
	session := ask(r, r.agent().Send, &agentv1.SendRequest{Profile: "work", Text: "Work slowly"}).GetSessionId()
	r.Eventually("the reply in the other profile", func() bool { return r.chatsLive("work", session).GetBusy() })
	r.Until("it in the list", `[...document.querySelectorAll('.sessions .sess')].some(e => e.innerText.includes('working') && e.innerText.includes('in work'))`)
	r.Shot("other-profile")
	r.ReachBack("Find a conversation")
	r.Press("ArrowDown", "Home")
	r.Until("the row", `document.activeElement.innerText.includes('in work')`)
	r.Press("Enter")
	r.Until("it on the page", `location.pathname.endsWith(`+quoted(session)+`) && location.search.includes('profile=work')`)
	close(hold)
	r.See("All done.")
}

// TestChatChatsExportSeveral exports two chosen conversations. The browser saves a file for each on disk.
func TestChatChatsExportSeveral(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	folder := scratch(t)
	var about struct {
		TargetInfo struct{ BrowserContextID string }
	}
	r.must(r.b.call(r.session, "Target.getTargetInfo", nil, &about))
	r.must(r.b.call("", "Browser.setDownloadBehavior", map[string]any{"behavior": "allow", "downloadPath": folder, "browserContextId": about.TargetInfo.BrowserContextID}, nil))
	r.Press("Alt+L")
	r.Until("the list", `document.querySelectorAll('.crow').length === 3`)
	r.Press("ArrowDown")
	r.Press("Space", "ArrowDown", "Space")
	r.See("2 chosen")
	r.ReachBack("Export")
	r.Press("Enter")
	r.See("Export 2 conversations")
	r.Press("Home")
	r.Shot("export-several")
	r.Reach("Export it")
	r.Press("Enter")
	r.See("Your browser saved 2 files.")
	r.Eventually("both on disk", func() bool {
		text := ""
		files, _ := filepath.Glob(filepath.Join(folder, "*.md"))
		for _, file := range files {
			data, _ := os.ReadFile(file)
			text += string(data)
		}
		return len(files) == 2 && strings.Contains(text, "build the bridge take ferns") && strings.Contains(text, "paint the fence take ferns")
	})
}

// TestChatChatsBeside opens conversations beside the present one, with o and with Shift and Enter. Each takes its own message.
func TestChatChatsBeside(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.chatsRow("Plan the garden")
	r.Press("Enter")
	first := r.Session()
	r.chatsRow("Paint the fence")
	r.Press("o")
	r.Until("two", `document.querySelectorAll('.pane').length === 2 && document.querySelectorAll('.pane')[1].classList.contains('active') && document.querySelectorAll('.pane')[1].innerText.includes('Paint the fence')`)
	r.chatsRow("Build the bridge")
	r.Press("Shift+Enter")
	r.Until("three", `document.querySelectorAll('.pane').length === 3 && document.querySelectorAll('.pane')[2].classList.contains('active')`)
	r.Shot("beside")
	if got := r.Session(); got != first {
		t.Errorf("The first pane shows %s now.", got)
	}
	r.Until("the field of the third with the focus", `document.querySelectorAll('.pane')[2].querySelector('textarea[aria-label=Message]') === document.activeElement`)
	r.Type("Only for the bridge")
	r.Press("Enter")
	bridge := r.chatsNamed("Build the bridge").GetId()
	r.Eventually("the message in the third alone", func() bool {
		return strings.Contains(r.chatsSaid(bridge), "Only for the bridge") && !strings.Contains(r.chatsSaid(first), "Only for the bridge")
	})
}

// TestChatChatsAnswersStay holds back what the server answers until the person went elsewhere: to another conversation, and to another profile.
// The work is done where it was asked for, a notice says so, and the page stays on what the person looks at.
func TestChatChatsAnswersStay(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	r.chatsProfile("work")
	r.watchCalls()
	// Branch, and another conversation before the answer.
	r.chatsRow("Plan the garden")
	r.Eval(`window.hold = 'SessionService/Branch'`, nil)
	r.Press("b")
	r.Until("the branch on its way", `window.waits.length === 1`)
	r.chatsRow("Paint the fence")
	r.Press("Enter")
	fence := r.Session()
	r.Eval(`window.let()`, nil)
	r.See("This window shows something else by now.")
	r.still()
	if now := r.Session(); now != fence {
		t.Errorf("The branch took the page from %s to %s.", fence, now)
	}
	if n := len(r.chatsStored()); n != 4 {
		t.Errorf("There are %d conversations and not three and the branch.", n)
	}
	// Start, and another profile before the answer.
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	folder := scratch(t)
	r.ReachBack("Where it starts")
	r.Press("Enter")
	r.Reach("Folder")
	r.Type(folder)
	r.Reach("Title")
	r.Type("Held back")
	r.Eval(`window.hold = 'SessionService/Create'`, nil)
	r.Reach("Start it without a message")
	r.Press("Enter")
	r.Until("the start on its way", `window.waits.length === 1`)
	r.moves("work")
	r.Eval(`window.let()`, nil)
	r.See("“Held back” is started and in the list of the profile default.")
	r.still()
	r.Until("still a new conversation in the other profile", `location.pathname === '/webapp/chat' && !location.search.includes('profile=')`)
	if s := r.chatsNamed("Held back"); s.GetDirectory() != folder {
		t.Errorf("The profile default has %v.", s)
	}
	if all := ask(r, r.sessions().List, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: "work", IncludeEmpty: true}}).GetSessions(); len(all) != 0 {
		t.Errorf("The profile work got %d conversations.", len(all))
	}
	var created []string
	r.Eval(`window.sent.filter(s => s.startsWith('Create '))`, &created)
	if len(created) != 1 || created[0] != "Create default" {
		t.Errorf("The start went out as %q.", created)
	}
}

// TestChatChatsFilter narrows the left column with the server's conditions. One the server cannot read says why on its field.
func TestChatChatsFilter(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: chatsFilled})
	const rows = `document.querySelectorAll('.sessions .sess').length`
	r.Until("all", rows+` === 3`)
	r.ReachBack("Filter, import and more")
	r.Press("Enter")
	r.Until("the menu", `document.querySelector('.pop.menu')`)
	r.Press("Enter")
	r.Until("the first condition with the focus", `document.querySelector('.dialog .conds input') === document.activeElement`)
	r.Type("whenever")
	r.Until("what is wrong with it", `document.querySelector('.dialog .conds .e')?.innerText.length > 10`)
	r.Shot("side-filter-refused")
	r.Clear()
	r.Reach("Title")
	r.Type("garden")
	r.Until("the one left", rows+` === 1`)
	r.Shot("side-filter")
	r.Reach("Show them")
	r.Press("Enter")
	r.Until("the filter in words over the list", `!document.querySelector('.dialog') && document.querySelector('.narrowed')?.innerText.includes('garden')`)
	r.Until("the one it lets through", rows+` === 1 && document.querySelector('.sessions .sess').innerText.includes('Plan the garden')`)
	r.Reach("Clear")
	r.Press("Enter")
	r.Until("all again", rows+` === 3 && !document.querySelector('.narrowed')`)
}

// TestChatChatsRefusedRow pins a conversation another window took a moment ago, before this one heard of it. The server's words stand under the row.
func TestChatChatsRefusedRow(t *testing.T) {
	r := chatsDoor(t, newModel(t), chatsFilled)
	r.Allow("400", "412")
	session := ask(r, r.agent().Send, &agentv1.SendRequest{Text: "From the terminal"}).GetSessionId()
	r.Idle(session)
	r.Until("the mark on its row", `document.querySelector('.sessions')?.innerText.includes('read only')`)
	r.chatsRow("From the terminal")
	// The window forgets who holds it and hears nothing more of it, as if the word of that were still on its way.
	r.Eval(`import('/webapp/js/link/sessions.js').then(m => { m.ongoing.got = () => {}; m.ongoing.values.value = { sessions: [] } })`, nil)
	r.Until("no mark", `!document.querySelector('.sessions').innerText.includes('read only') && document.activeElement.innerText.startsWith('From the terminal')`)
	r.Press("p")
	r.Until("the refusal under it", `document.activeElement.closest('.sessrow')?.querySelector('.rowsaid')?.innerText.includes('open in another window')`)
	r.Shot("row-refused")
	if r.chatsBy(session).GetPinned() {
		t.Error("It is pinned all the same.")
	}
}

// TestChatChatsClaimed has the window that holds a conversation vanish without a word. The list says when the conversation is free.
func TestChatChatsClaimed(t *testing.T) {
	r := chatsDoor(t, newModel(t), chatsFilled)
	session := ask(r, r.agent().Send, &agentv1.SendRequest{Text: "From the terminal"}).GetSessionId()
	r.Idle(session)
	r.Until("the mark on its row", `document.querySelector('.sessions')?.innerText.includes('read only')`)
	_ = r.Terminal.Close()
	r.attach(t, terminal)
	r.Eventually("the claim of the window that vanished", func() bool {
		return r.chatsLive("", session).GetWriteBar() == sessionsv1.WriteBar_WRITE_BAR_CLAIMED
	})
	r.Until("when it is free", `/free at \d/.test(document.querySelector('.sessions').innerText)`)
	r.chatsRow("From the terminal")
	r.Press("m")
	r.Until("why", `document.querySelector('.chatmenu .why')?.innerText.includes('lost its connection')`)
	r.Shot("claimed")
}

// TestChatChatsDeleteRunning deletes a conversation in which a reply runs. The server refuses it twice, says why, and the reply goes on.
func TestChatChatsDeleteRunning(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("Take your time", say{Until: hold, Text: "At last."})
	r := talk(t, m, options{})
	r.Allow("400", "409", "412")
	r.Say("Take your time")
	session := r.Session()
	r.Eventually("the reply", func() bool { return r.chatsLive("", session).GetBusy() })
	r.Until("the row", `document.querySelector('.sessions .st.run')`)
	r.ReachBack("Find a conversation")
	r.Press("ArrowDown", "Home", "Delete")
	r.Until("the question", `document.querySelector('.dialog')?.innerText.includes('Delete “')`)
	r.Reach("Delete")
	r.Press("Enter")
	r.See("Clear what blocks it, then delete it?")
	r.See("a running turn")
	r.Shot("delete-running")
	r.Reach("Clear and delete")
	r.Press("Enter")
	r.Until("why it stays", `document.querySelector('.toast.bad')?.innerText.includes('a running turn')`)
	r.Shot("delete-running-refused")
	if !r.chatsLive("", session).GetBusy() {
		t.Error("The refused delete stopped the reply.")
	}
	close(hold)
	r.Eventually("the whole reply", func() bool { return strings.Contains(r.chatsSaid(session), "At last.") })
}

// TestChatChatsWorktree starts a conversation in a git worktree of its own, once without a message and once with one.
func TestChatChatsWorktree(t *testing.T) {
	r := talk(t, newModel(t), options{})
	repo := filepath.Join(scratch(t), "site")
	for _, args := range [][]string{{"init", "-b", "main", repo}, {"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "First"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	fill := func(name string) {
		r.ReachBack("Where it starts")
		r.Press("Enter")
		r.Reach("Folder")
		r.Type(repo)
		r.Reach("Worktree")
		r.Press("ArrowDown")
		r.Until("the choice", `document.activeElement.value === 'yes'`)
		r.Reach("Name of the worktree")
		r.Type(name)
	}
	check := func(session, name string) {
		tree := r.chatsBy(session).GetWorktree()
		if tree.GetBranch() != "icebath/"+name || !tree.GetPresent() || !strings.HasPrefix(tree.GetPath(), repo) {
			t.Errorf("The conversation works in %v.", tree)
		}
		r.Until("the mark beside the title", `document.querySelector('.headtags')?.innerText.includes('own worktree')`)
	}
	fill("ferns")
	r.Shot("start-worktree")
	r.Reach("Start it without a message")
	r.Press("Enter")
	first := r.Session()
	check(first, "ferns")
	r.Shot("worktree")
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	fill("hostas")
	r.Reach("Message")
	r.Say("Hello there")
	check(r.Session(), "hostas")
}

// TestChatChatsHeldKeys holds a key down. Moving in the lists goes on, and a command runs once.
func TestChatChatsHeldKeys(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		var titles []string
		for i := range 9 {
			titles = append(titles, fmt.Sprintf("Row%d", i))
		}
		chatsKeep(r, titles...)
	}})
	hold := func(key, code string, number, times int) {
		for i := range times {
			down := map[string]any{"type": "keyDown", "key": key, "code": code, "windowsVirtualKeyCode": number, "autoRepeat": i > 0}
			if len(key) == 1 {
				down["text"] = key
			}
			r.must(r.b.call(r.session, "Input.dispatchKeyEvent", down, nil))
		}
		r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": code, "windowsVirtualKeyCode": number}, nil))
	}
	r.Until("the rows", `document.querySelectorAll('.sessions .sess').length === 9`)
	r.ReachBack("Find a conversation")
	r.Press("ArrowDown", "Home")
	hold("ArrowDown", "ArrowDown", 40, 6)
	r.Until("the seventh row", `[...document.querySelectorAll('.sessions .sess')].indexOf(document.activeElement) === 6`)
	var title string
	r.Eval(`document.activeElement.querySelector('.t').innerText`, &title)
	hold("p", "KeyP", 80, 4)
	r.Eventually("the pin, set once", func() bool { return r.chatsNamed(title).GetPinned() })
	r.Until("it at the top", `document.querySelector('.sessions .sess .t').innerText === `+quoted(title))
	if !r.chatsNamed(title).GetPinned() {
		t.Error("The held key took the pin off again.")
	}
	r.Press("Alt+L")
	r.Until("the panel", `document.querySelectorAll('.crow').length === 9`)
	r.Press("ArrowDown", "Home")
	hold("ArrowDown", "ArrowDown", 40, 5)
	r.Until("the sixth row", `[...document.querySelectorAll('.crow')].indexOf(document.activeElement) === 5`)
	hold(" ", "Space", 32, 4)
	r.See("1 chosen")
}

// TestChatChatsLook takes the pictures in the light and on a phone.
func TestChatChatsLook(t *testing.T) {
	for _, o := range []struct {
		name string
		options
	}{{"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(o.name, func(t *testing.T) {
			o.Prepare = func(r *rig) { chatsFilled(r); chatsForeign(t)(r) }
			r := talk(t, newModel(t), o.options)
			r.See("Go on with")
			r.Shot(o.name + "-start")
			r.Visit("chat/" + r.chatsNamed("Plan the garden").GetId())
			r.Until("the head", `!document.querySelector('.headacts .btn').disabled`)
			r.Shot(o.name + "-conversation")
			r.Reach("What can be done with it")
			r.Press("Enter")
			r.Until("the menu", `document.querySelector('.chatmenu')?.contains(document.activeElement)`)
			r.Shot(o.name + "-menu")
			r.Press("Escape")
			r.chatsMenu("Export or send")
			r.Until("the formats", `document.activeElement?.getAttribute('role') === 'radio'`)
			r.Press("End")
			r.Until("the places", `[...document.querySelectorAll('.dialog select option')].length > 1`)
			r.Shot(o.name + "-export")
			r.Reach("Where to")
			r.Press("ArrowDown")
			r.Until("the fields of the place", `document.querySelectorAll('.dialog .f').length > 3 || document.querySelector('.dialog input')`)
			r.Shot(o.name + "-send")
			r.Press("Escape")
			if o.Phone {
				r.Reach("Places and pages")
				r.Press("Enter")
				r.Until("the drawer", `document.querySelector('.sessions .sess')?.checkVisibility()`)
				r.Shot(o.name + "-list")
				r.Press("Escape")
			}
			r.Press("Alt+L")
			r.Until("the panel", `document.querySelectorAll('.crow').length === 3`)
			r.Shot(o.name + "-many")
			r.Reach("Archive old ones")
			r.Press("Enter")
			r.Until("the conditions", `document.querySelectorAll('.dialog .conds .f').length > 5 && document.querySelector('.dialog .prose')`)
			r.Shot(o.name + "-sweep")
			r.Press("Escape")
			r.Reach("Take over from another agent")
			r.Press("Enter")
			r.See("Weld the bridge")
			r.Shot(o.name + "-adopt")
			r.Press("Escape")
			r.Visit("chat/" + r.chatsNamed("Plan the garden").GetId() + "?panel=recap")
			r.See("The whole conversation")
			r.Shot(o.name + "-recap")
		})
	}
}
