package log_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/log"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

type entry = icebath.Entry

// rig is a window with the transcript, the reader and a message field on the shared page.
type rig struct {
	*harness.Rig
	chat  *thread.Chat
	model *harness.Model
	dir   string // A folder for the agent's files.
}

type partsProps struct{ chat *thread.Chat }

// parts stands in for the page: the log, the panel beside it, and a field that sends what is typed.
var parts = component.New(func(c *state.Ctx, p partsProps) element.Node {
	chat := state.Use(c, thread.Current)
	*p.chat = chat
	draft := chat.Draft.Get()
	var panel element.Node
	switch chat.Panel {
	case thread.NoPanel:
	case thread.Reader:
		panel = component.Col(ui.Filling(component.Props{Key: "reader"}), log.Reader())
	default:
		panel = component.Col(ui.Filling(component.Props{Key: "other"}), component.Text(chat.Panel.Title()+" "+chat.About))
	}
	field := component.InputProps{}
	field.Ref, field.Label, field.AutoFocus = chat.Field, "Message", true
	field.Value = state.Bind(draft.Text, func(text string) { draft.Text = text; chat.Draft.Set(draft) })
	field.OnSubmit = func(text string) {
		way := thread.Plain
		if draft.Edits != 0 {
			way = thread.Rewrite
		}
		chat.Send(thread.Sending{Text: draft.Full(), Shown: text, Way: way, Edits: draft.Edits})
		chat.Draft.Set(thread.Draft{})
	}
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(ui.Filling(component.Props{Key: "middle", Gap: 3, AlignItems: style.Stretch}),
			element.Activity(panel == nil || chat.Wide, component.Col(ui.Filling(component.Props{FlexGrow: 1.4}), log.Log())), panel),
		component.Input(field))
})

func start(t *testing.T, model *harness.Model, o harness.Options) *rig {
	t.Helper()
	r := &rig{chat: &thread.Chat{}, model: model, dir: t.TempDir()}
	silence := &harness.Silence{}
	sound := speak.Through(silence, silence)
	if fill := o.Prepare; !o.Joins {
		o.Prepare = func(dir string, conn link.Conn) {
			model.Connect(t, conn)
			if fill != nil {
				fill(dir, conn)
			}
		}
	}
	o.Places = []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node {
			return thread.Page(v, func() element.Node { return speak.Provide(sound, parts(partsProps{r.chat})) })
		}}}}}
	r.Rig = harness.Start(t, o)
	return r
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// approve lets everything through that waits for the person.
func (r *rig) approve() {
	now, _ := r.chat.Now()
	if now.Transcript == nil {
		return
	}
	for _, a := range now.Approvals() {
		_, _ = agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Approve(background(r.T), &agentv1.ApproveRequest{SessionId: r.chat.ID, Profile: r.chat.Profile, Id: a.GetId()})
	}
}

// look saves the screen in the dark, in the light and in the small size, and leaves the window as it was.
func (r *rig) look(name string) {
	r.T.Helper()
	r.Shot(name)
	r.Keys("alt+t")
	r.Shot(name + "-light")
	r.Keys("alt+t")
	r.Resize(harness.Small)
	r.Advance(100 * time.Millisecond)
	r.Shot(name + "-small")
	r.Resize(harness.Wide)
	r.Advance(100 * time.Millisecond)
}

// ask sends a message through the field.
func (r *rig) ask(text string) {
	r.T.Helper()
	r.Type(text)
	r.Keys("enter")
}

// done waits until the reply is over and everything reached the server. A long turn has as long as it needs, as long as it goes on.
func (r *rig) done() {
	r.T.Helper()
	over := func() bool {
		now, has := r.chat.Now()
		if !has || r.chat.Busy() || len(r.chat.Out) > 0 {
			return false
		}
		for _, e := range slices.Backward(now.Entries()) {
			if e.Message.GetRole() == sessionsv1.Role_ROLE_USER {
				return e.Turn != nil
			}
		}
		return false
	}
	for ended := false; !ended; {
		before, _ := r.chat.Now()
		r.Until("the reply to end or to go on", func() bool {
			r.approve()
			now, _ := r.chat.Now()
			ended = over()
			return ended || now.Session != before.Session || now.Rev != before.Rev
		})
	}
}

// stored returns the messages of the conversation as the server has them.
func (r *rig) stored() []*sessionsv1.Message {
	r.T.Helper()
	got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(background(r.T), &sessionsv1.GetRequest{Id: r.chat.ID})
	if err != nil {
		r.T.Fatal(err)
	}
	return got.GetMessages()
}

func (r *rig) write(name, text string) string {
	path := filepath.Join(r.dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		r.T.Fatal(err)
	}
	return path
}

const report = `The upload test shares a temp folder with **TestResume**, so whichever runs first wins.

| Test | Folder | Result |
| --- | --- | --- |
| TestUpload | /tmp/uploads | flaky |
| TestResume | /tmp/uploads | passes |

` + "```go\nfunc TestUpload(t *testing.T) {\n\tdir := t.TempDir()\n\tupload(t, dir)\n}\n```" + `

- Give each test a folder of its own.
- Run it fifty times to be sure.`

// look draws a conversation with the common kinds of work, and says what each shows.
func look(t *testing.T, r *rig) {
	file := r.write("upload.go", "package upload\n\nimport \"os\"\n\n// Dir returns the folder.\nfunc Dir() string {\n\treturn os.TempDir()\n}\n")
	r.model.On("flaky", harness.Say{Think: "The person wants the cause first. I should look at the files, then run the test a few times and compare what both tests touch.", Text: "I will look at the test first.", Tool: "read_file", Args: map[string]any{"path": file}},
		harness.Say{Tool: "read_file", Args: map[string]any{"path": filepath.Join(r.dir, "missing.go")}},
		harness.Say{Tool: "terminal", Args: map[string]any{"command": "seq 1 40"}},
		harness.Say{Tool: "terminal", Args: map[string]any{"command": "printf 'ok   TestResume\\n\\033[31mFAIL\\033[0m TestUpload\\n'; exit 3"}},
		harness.Say{Tool: "search_files", Args: map[string]any{"pattern": "TempDir", "path": r.dir}},
		harness.Say{Text: report})
	hold := make(chan struct{})
	r.model.On("Fix it", harness.Say{Tool: "todo", Args: map[string]any{"todos": []any{map[string]any{"id": "1", "content": "Find the shared folder", "status": "completed"},
		map[string]any{"id": "2", "content": "Give each test its own", "status": "in_progress"}, map[string]any{"id": "3", "content": "Change upload.go", "status": "in_progress", "parent": "2"}, map[string]any{"id": "4", "content": "Run it fifty times", "status": "pending"}}}},
		harness.Say{Tool: "patch", Args: map[string]any{"mode": "replace", "path": file, "old_string": "return os.TempDir()", "new_string": "dir, err := os.MkdirTemp(\"\", \"upload\")\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\treturn dir"}},
		harness.Say{Text: "Now each test has"}, harness.Say{Text: "Fixed."})
	r.model.On("Fix it slowly", harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo one; echo two"}}, harness.Say{Think: "Both tests need their own folder now.", Text: "Each test now has its own folder.", Until: hold})
	r.ask("The upload test fails one run in five, it is flaky. Find out why.")
	r.done()
	r.look("folded")
	if r.Shows("Reasoned") || !r.Shows("File not found") || !r.Shows("exit 3") {
		t.Fatalf("The work folds, and what failed stays in sight.\n%s", r.Text())
	}
	r.Keys("alt+j")
	r.Keys("enter")
	for _, want := range []string{"Reasoned · 25 words", "I will look at the test first.", "8 lines", "32 lines above", "1 match"} {
		r.See(want)
	}
	r.look("unfolded")
	r.Keys("escape")
	r.ask("Fix it please")
	r.done()
	r.Keys("alt+j", "up", "enter")
	for _, want := range []string{"1 of 4 done", "Change upload.go", "MkdirTemp", "+5"} {
		r.See(want)
	}
	r.look("diff")
	r.Keys("escape")
	r.chat.End()
	r.ask("Fix it slowly")
	r.See("Both tests need")
	r.approve()
	r.Advance(1200 * time.Millisecond)
	r.look("live")
	close(hold)
	r.done()
	r.ask("/status")
	r.See("Context window")
	r.look("status")
}

// TestConversations has one window go through conversations of every kind, each a new one.
func TestConversations(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	for _, one := range []struct {
		name string
		run  func(*testing.T, *rig)
	}{{"look", look}, {"long output", longOutput}, {"stays put", staysPut}, {"deeds", deeds}, {"subagents", subagents}, {"stopped", stopped}, {"along", along}, {"beside", beside},
		{"links", links}, {"switching", switching}, {"summarized", summarized}, {"size", size}, {"gone", gone}} {
		t.Run(one.name, func(t *testing.T) {
			outer := r.T
			r.T = t
			defer func() { r.T = outer }()
			r.chat.Hide()
			r.chat.Open("", "")
			r.chat.Draft.Set(thread.Draft{})
			r.Until("an empty conversation", func() bool {
				return r.chat.ID == "" && r.chat.Panel == thread.NoPanel && r.Focus() == "textbox Message"
			})
			one.run(t, r)
		})
	}
}

// longOutput reads five thousand lines from the first to the last, searches in them and copies them, all by keyboard.
func longOutput(t *testing.T, r *rig) {
	r.model.On("count", harness.Say{Tool: "terminal", Args: map[string]any{"command": "for i in $(seq 1 5000); do echo \"line $i of the long output\"; done"}}, harness.Say{Text: "Counted."})
	r.ask("count to five thousand")
	r.done()
	r.See("Counted.")
	r.Keys("alt+j", "enter") // The answer unfolds the work, and the arrows are on its line.
	r.See("line 5000 of the long output")
	r.Keys("down")
	r.look("long-row")
	r.Keys("o")
	r.Until("the reader with the first line", func() bool {
		return r.chat.Panel == thread.Reader && r.Shows("line 1 of the long output") && !r.Shows("Reading")
	})
	r.look("reader")
	r.Keys("end")
	r.Until("the last line in the reader", func() bool { return strings.Count(r.Text(), "line 5000 of the long output") >= 2 })
	r.Keys("/")
	r.Type("line 4321 of")
	r.Keys("enter")
	r.See("line 4321 of the long output")
	r.look("reader-search")
	r.Keys("escape", "c")
	r.See("Copied")
	copied, err := r.Terminal().ReadClipboard()
	if err != nil || strings.Count(copied, "\n") < 4999 {
		t.Fatalf("Copy all copied %d lines: %v", strings.Count(copied, "\n")+1, err)
	}
	r.Keys("escape")
	r.Until("the transcript to have the keyboard again", func() bool { return r.chat.Panel == thread.NoPanel && r.Focus() == "listbox Transcript" })

	// The server removed the saved output, says so, and what the agent got is still there.
	for _, m := range r.stored() {
		for _, f := range m.GetResult().GetSaved() {
			if err := os.Remove(f.GetPath()); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.Keys("o")
	r.Until("why the saved output is gone", func() bool {
		return r.chat.Panel == thread.Reader && r.Shows("expired") && r.Shows("What the agent got")
	})
	if r.Shows("Stopped.") {
		t.Fatalf("Reading once told of a reading that was stopped.\n%s", r.Text())
	}
	r.look("reader-gone")
	r.Keys("s")
	r.Until("what the agent got", func() bool { return strings.Count(r.Text(), "of the long output") > 10 })
	r.Keys("escape")
	r.Until("the panel to close", func() bool { return r.chat.Panel == thread.NoPanel })
	r.chat.Show(thread.Reader, "999999")
	r.See("no longer part of the conversation")
	r.chat.Hide()
	r.Until("the panel to close", func() bool { return r.chat.Panel == thread.NoPanel })
	r.Keys("alt+j", "escape")
	r.Until("the message field to have the keyboard", func() bool { return r.Focus() == "textbox Message" })
}

// staysPut scrolls up while a reply streams. What shows must not move, and the way back has to be said.
func staysPut(t *testing.T, r *rig) {
	long := strings.TrimSpace(strings.Repeat("A paragraph that says something about the tide.\n\n", 40))
	r.model.On("first", harness.Say{Text: long})
	r.model.On("second", harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo started"}}, harness.Say{Text: strings.Repeat("more words arrive one by one and fill the page.\n\n", 40) + "The very end.", Pause: 4 * time.Millisecond})
	r.Resize(harness.Small)
	defer r.Resize(harness.Wide)
	r.ask("first")
	r.done()
	r.ask("second")
	r.See("more words arrive")
	r.chat.Scroll(-2)
	r.See("The reply goes on")
	r.Shot("below-small")
	at := func() string { all := strings.Split(r.Text(), "\n"); return strings.Join(all[1:14], "\n") }
	before := at()
	r.done()
	r.See("The rest of the reply is below")
	if now := at(); now != before {
		t.Fatalf("The transcript moved while the person read.\nBefore:\n%s\nAfter:\n%s", before, now)
	}
	r.chat.End()
	r.See("The very end.")
	r.Gone("Ctrl+End returns")
	r.Keys("alt+j", "[") // Back at the end, the work folded.
	r.See("ran 1 command")
	if r.Shows("echo started") {
		t.Fatal("The work of the finished turn is still open.")
	}
}

// deeds copies, reacts, edits, branches and tries again from the keyboard, and reads each back.
func deeds(t *testing.T, r *rig) {
	r.model.On("alpha", harness.Say{Text: "The answer to alpha."})
	r.model.On("beta", harness.Say{Text: "The answer to beta."})
	r.model.On("gamma", harness.Say{Text: "The answer to gamma."})
	r.ask("alpha please")
	r.done()
	r.ask("beta please")
	r.done()
	first := r.chat.ID
	clipboard := func(want string) {
		t.Helper()
		if got, err := r.Terminal().ReadClipboard(); err != nil || got != want {
			t.Fatalf("The clipboard holds %q and not %q: %v", got, want, err)
		}
	}
	r.Keys("alt+j", "c")
	r.Until("the answer on the clipboard", func() bool {
		got, err := r.Terminal().ReadClipboard()
		return err == nil && got == "The answer to beta."
	})
	r.Keys("u")
	clipboard("beta please")

	// Without a voice to read with, the server says why it reads nothing.
	r.Keys("l")
	r.Until("why nothing is read", func() bool { return r.Shows("Read aloud failed") })

	r.Keys("r")
	r.See("Another one")
	r.look("react")
	r.Keys("enter")
	r.Until("the reaction at the server", func() bool {
		return slices.ContainsFunc(r.stored(), func(m *sessionsv1.Message) bool {
			return m.GetText() == "The answer to beta." && len(m.GetReactions()) == 1 && m.GetReactions()[0].GetEmoji() == "👍" && m.GetReactions()[0].GetAuthor() == "user"
		})
	})
	r.See("👍 you")
	r.Keys("r")
	r.See("Another one")
	r.TabTo("button", "Take mine away")
	r.Keys("enter")
	r.Until("the reaction to go", func() bool {
		return !slices.ContainsFunc(r.stored(), func(m *sessionsv1.Message) bool { return len(m.GetReactions()) > 0 })
	})
	r.Gone("👍 you")

	r.Keys("t")
	r.Until("the reply again", func() bool {
		return len(slices.DeleteFunc(r.model.Asked(), func(s string) bool { return !strings.Contains(s, "beta") })) == 2
	})
	r.done()

	r.Keys("alt+j", "[", "[", "b") // The first question.
	r.Until("the branch", func() bool { return r.chat.ID != first && r.chat.ID != "" && r.Shows("The answer to alpha.") })
	if r.Shows("The answer to beta.") || len(r.stored()) != 2 {
		t.Fatalf("The branch holds %d messages.\n%s", len(r.stored()), r.Text())
	}
	r.chat.Open("", first)
	r.See("The answer to beta.")
	r.Keys("alt+j", "e")
	r.Until("the question in the field", func() bool { return r.Focus() == "textbox Message" && r.chat.Draft.Get().Text == "beta please" })
	r.Keys("ctrl+u")
	r.Type("gamma instead")
	r.Keys("enter")
	r.See("The answer to gamma.")
	r.Gone("The answer to beta.")
	for _, m := range r.stored() {
		if strings.Contains(m.GetText(), "beta") {
			t.Fatalf("The server still has %q.", m.GetText())
		}
	}

	// The message goes while the person chooses a reaction to it. The dialog stays and says so.
	r.done()
	r.Keys("alt+j", "r")
	r.See("Another one")
	at := slices.IndexFunc(r.stored(), func(m *sessionsv1.Message) bool { return m.GetText() == "gamma instead" })
	r.chat.Send(thread.Sending{Text: "alpha once more", Way: thread.Rewrite, Edits: r.stored()[at].GetId()})
	r.Gone("The answer to gamma.")
	r.TabTo("button", "👍")
	r.Keys("enter")
	r.See("That message is not in this session.")
	if !r.Shows("Take mine away") || r.Shows("React failed") {
		t.Fatalf("The refusal belongs into the dialog.\n%s", r.Text())
	}
	r.look("react-refused")
	r.Keys("escape")
	r.Gone("Take mine away")
}

// subagents follows a subagent in the turn that started it, and opens it with Enter.
func subagents(t *testing.T, r *rig) {
	hold := make(chan struct{})
	r.model.On("audit it", harness.Say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "List the callers of TempDir", "context": "The repository"}, map[string]any{"goal": "Count the tests", "context": "The repository"}}}}, harness.Say{Text: "Two subagents are on it."})
	r.model.On("callers of TempDir", harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo looking"}}, harness.Say{Text: "Eight callers.", Until: hold})
	r.model.On("Count the tests", harness.Say{Text: "Twelve tests.", Until: hold})
	r.ask("audit it")
	r.done()
	r.See("List the callers of TempDir")
	r.See("Count the tests")
	r.Until("the tool the subagent used", func() bool { r.approve(); return r.Shows("echo looking") })
	// One whose request is at the model works, whatever it waits for there.
	r.Until("the request of the second one", func() bool {
		return slices.ContainsFunc(r.model.Asked(), func(s string) bool { return strings.Contains(s, "Count the tests") && !strings.Contains(s, "audit it") })
	})
	r.Until("that it works", func() bool {
		return r.Shows("Count the tests  working") && !r.Shows("waits for its turn") && slices.ContainsFunc(r.agents(), func(a *agentv1.Subagent) bool { return a.GetGoal() == "Count the tests" && a.GetStatus() == "running" })
	})
	r.look("agents")
	r.Keys("alt+j", "up")
	r.Until("a subagent under the arrows", func() bool { return r.Shows("Enter Open") })
	r.Keys("enter")
	r.See("Subagents sa-")
	if id := r.chat.About; !slices.ContainsFunc(r.agents(), func(a *agentv1.Subagent) bool { return a.GetId() == id }) {
		t.Fatalf("The panel was opened for %q.", id)
	}
	r.Keys("escape")
	close(hold)
	r.Until("both subagents to end", func() bool {
		return !slices.ContainsFunc(r.agents(), func(a *agentv1.Subagent) bool { return a.GetStatus() != "completed" })
	})
	r.See("A subagent reported")
	r.done()
	if !r.Shows("Two subagents are on it.") || strings.Count(r.Text(), "background subagents working") != 1 {
		t.Fatalf("The report is told once, after the answer that came before it.\n%s", r.Text())
	}
	r.look("agents-done")
}

func (r *rig) agents() []*agentv1.Subagent {
	now, _ := r.chat.Now()
	return now.Subagents()
}

// stopped stops a reply with Esc. What it wrote stays, with the server's words about the stop.
func stopped(t *testing.T, r *rig) {
	hold := make(chan struct{})
	defer close(hold)
	r.model.On("long story", harness.Say{Text: strings.Repeat("once upon a time ", 400), Pause: 10 * time.Millisecond})
	r.ask("tell me a long story")
	r.See("once upon a time")
	r.Keys("escape")
	r.Until("the reply to stop", func() bool { return !r.chat.Busy() })
	r.Until("the words about it", func() bool {
		now, _ := r.chat.Now()
		return slices.ContainsFunc(now.Entries(), func(e entry) bool { return e.Stopped != nil && r.Shows(strings.Fields(e.Notice)[0]) })
	})
	r.look("stopped")
}

// along sends a file and one that is not there along with a message.
func along(t *testing.T, r *rig) {
	r.write("notes.txt", "The tide is high at six.\n")
	r.ask("read @file:" + filepath.Join(r.dir, "notes.txt") + " and @file:" + filepath.Join(r.dir, "gone.txt"))
	r.done()
	r.Until("the attachments", func() bool { return r.Shows("tokens") && r.Shows("gone.txt") })
	r.look("along")
	for _, m := range r.stored() {
		if m.GetRole() == sessionsv1.Role_ROLE_USER {
			if len(m.GetAttachments()) != 2 || !slices.ContainsFunc(m.GetAttachments(), func(a *sessionsv1.Attachment) bool {
				return a.GetFailure() != "" && r.Shows(strings.Fields(a.GetFailure())[0])
			}) {
				t.Fatalf("The message carries %v.\n%s", m.GetAttachments(), r.Text())
			}
		}
	}
}

// beside asks a question on the side and starts a task in the background, and opens the conversation the task ran in.
func beside(t *testing.T, r *rig) {
	r.model.On("main thing", harness.Say{Text: "The main answer."})
	r.model.On("what is a tide", harness.Say{Text: "The sea that rises and falls."})
	r.model.On("count the boats", harness.Say{Text: "There are **seven** boats."})
	r.ask("main thing")
	r.done()
	r.chat.Send(thread.Sending{Text: "what is a tide", Way: thread.Side})
	r.See("The sea that rises and falls.")
	r.chat.Send(thread.Sending{Text: "count the boats", Way: thread.Background})
	r.See("There are seven boats.")
	r.Advance(300 * time.Millisecond)
	r.look("beside")
	if strings.Count(r.Text(), "seven boats") != 1 || strings.Count(r.Text(), "rises and falls") != 1 {
		t.Fatalf("An answer shows twice.\n%s", r.Text())
	}
	first := r.chat.ID
	r.Keys("alt+j", "end")
	r.Until("the background task under the arrows", func() bool { return r.Shows("Enter Open") })
	r.Keys("enter")
	r.Until("the conversation it ran in", func() bool { return r.chat.ID != first && r.Shows("count the boats") })
}

// links opens the links of an answer from the keyboard and by a click.
func links(t *testing.T, r *rig) {
	r.model.On("one page", harness.Say{Text: "Read [the tide table](https://tides.example/table)."})
	r.model.On("two pages", harness.Say{Text: "Read [the map](https://maps.example/north) or https://maps.example/south."})
	opened := func(want string) {
		t.Helper()
		r.Until("the browser at "+want, func() bool { all := harness.Opened(t); return len(all) > 0 && all[len(all)-1] == want })
	}
	r.ask("one page")
	r.done()
	r.Keys("alt+j", "w")
	opened("https://tides.example/table")
	r.Keys("escape")
	r.ask("two pages")
	r.done()
	r.Keys("alt+j", "w")
	r.See("Open a link")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Links" })
	r.look("links")
	r.Keys("down", "enter")
	opened("https://maps.example/south")
	r.Until("the transcript to have the keyboard again", func() bool { return r.Focus() == "listbox Transcript" })
	click(r.Rig, "the map")
	opened("https://maps.example/north")
}

// switching moves between conversations as fast as it can while one of them streams.
func switching(t *testing.T, r *rig) {
	r.model.On("quiet one", harness.Say{Text: "Quiet here."})
	r.model.On("busy one", harness.Say{Text: strings.Repeat("drip drop ", 300) + "dry.", Pause: 8 * time.Millisecond})
	r.ask("quiet one")
	r.done()
	quiet := r.chat.ID
	r.chat.Open("", "")
	r.Advance(100 * time.Millisecond)
	r.ask("busy one")
	r.See("drip drop")
	busy := r.chat.ID
	for range 25 {
		r.chat.Open("", quiet)
		r.Advance(15 * time.Millisecond)
		r.chat.Open("", busy)
		r.Advance(15 * time.Millisecond)
	}
	r.See("drip drop")
	if r.Shows("Quiet here.") {
		t.Fatalf("Two conversations show at once.\n%s", r.Text())
	}
	r.chat.Open("", quiet)
	r.See("Quiet here.")
	r.chat.Open("", busy)
	r.See("dry.")
}

// summarized has the server summarize the older messages, which stay to be read.
func summarized(t *testing.T, r *rig) {
	parts := []string{"one", "two", "three", "four", "five", "six"}
	for _, n := range parts {
		r.model.On("tell "+n, harness.Say{Text: "Part " + n + ". " + strings.Repeat("The sea went out and came back. ", 120)}) // Longer than its summary, or the server keeps it all.
		r.ask("tell " + n)
		r.done()
	}
	r.ask("/compress")
	r.Until("the summary", func() bool { return r.chat.State().GetCompressions() > 0 && !r.chat.Busy() && len(r.chat.Out) == 0 })
	r.See("Summarized 12 messages")
	r.look("summarized")
	first := r.chat.ID

	// What the summary left in place takes a reaction and an edit, though it has new IDs.
	r.Keys("alt+j", "r")
	r.See("Another one")
	r.Keys("enter")
	r.Until("the reaction at the server", func() bool {
		return slices.ContainsFunc(r.stored(), func(m *sessionsv1.Message) bool {
			return strings.HasPrefix(m.GetText(), "Part six.") && len(m.GetReactions()) == 1
		})
	})
	r.Gone("Another one")
	r.Keys("[", "e")
	r.Until("the question in the field", func() bool { return r.Focus() == "textbox Message" && r.chat.Draft.Get().Text == "tell six" })
	r.model.On("tell seven", harness.Say{Text: "Part seven."})
	r.Keys("ctrl+u")
	r.ask("tell seven")
	r.See("Part seven.")
	r.done()
	if slices.ContainsFunc(r.stored(), func(m *sessionsv1.Message) bool { return m.GetText() == "tell six" }) {
		t.Fatal("The server still has the message that was edited.")
	}

	// What the summary took stays to be read. It cannot be edited, and a branch from there has it.
	prompts, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Prompts(background(t), &sessionsv1.PromptsRequest{Id: first, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	taken := slices.IndexFunc(parts, func(n string) bool {
		return !slices.ContainsFunc(prompts.GetPrompts(), func(p *sessionsv1.Prompt) bool { return p.GetText() == "tell "+n })
	})
	if taken < 0 || taken == len(parts)-1 {
		t.Fatalf("The summary took none of the questions: %v", prompts.GetPrompts())
	}
	r.Keys("alt+j", "home")
	r.See("Part one.")
	for range taken + 1 {
		r.Keys("]")
	}
	r.See("Part " + parts[taken] + ".")
	r.Keys("e")
	r.See("A summary took the place")
	r.look("summarized-edit")
	r.Keys("b")
	r.Until("the branch", func() bool { return r.chat.ID != first && r.Shows("The sea went out") })
	if all := r.stored(); len(all) != 2*(taken+1) || all[0].GetText() != "tell one" || !strings.HasPrefix(all[len(all)-1].GetText(), "Part "+parts[taken]+".") {
		t.Fatalf("The branch holds %d messages up to part %s.\n%s", len(all), parts[taken], r.Text())
	}

	// A branch from the end has everything, what the summary took included.
	r.chat.Open("", first)
	r.See("Part seven.")
	whole := len(r.stored())
	r.Keys("alt+j", "b")
	r.Until("the branch of all of it", func() bool { return r.chat.ID != first && r.Shows("Part seven.") })
	if all := r.stored(); len(all) != whole || !slices.ContainsFunc(all, func(m *sessionsv1.Message) bool { return m.GetText() == "tell "+parts[taken] }) {
		t.Fatalf("The branch of %d messages holds %d.", whole, len(all))
	}
}

// size tells the server how much room command output has, also after it changed.
func size(t *testing.T, r *rig) {
	r.ask("hello")
	r.done()
	var columns int32
	r.Until("the size at the server", func() bool {
		now := r.chat.State()
		columns = now.GetColumns()
		return now.GetMine() && columns > 100 && now.GetRows() > 20
	})
	r.Resize(style.Size{W: 90, H: 30})
	defer r.Resize(harness.Wide)
	r.Until("the new size at the server", func() bool { now := r.chat.State(); return now.GetColumns() < columns && now.GetColumns() > 40 })
}

// gone branches a conversation that was deleted meanwhile. The branch fails with the reason, and what was read stays.
func gone(t *testing.T, r *rig) {
	r.model.On("last words", harness.Say{Text: "Goodbye."})
	r.ask("last words")
	r.done()
	r.See("Goodbye.")
	id := r.chat.ID
	sessions := sessionsv1connect.NewSessionServiceClient(r.Conn)
	got, err := sessions.Get(background(t), &sessionsv1.GetRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Link.Client().DeleteSession(background(t), got.GetSession(), &sessionsv1.DeleteRequest{ClearBlockers: true}); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		all, err := sessions.List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeArchived: true, IncludeChildren: true, IncludeEmpty: true}})
		if err != nil {
			t.Fatal(err)
		}
		return len(all.GetSessions())
	}
	before := count()
	r.See("This window no longer follows the conversation")
	r.Keys("alt+j", "b")
	r.See("Branch from here failed")
	r.look("branch-failed")
	if r.chat.ID != id || !r.Shows("Goodbye.") || count() != before {
		t.Fatalf("The branch that failed left %d conversations of %d, and %q shows.\n%s", count(), before, r.chat.ID, r.Text())
	}
}

// TestBroken loses the server under a conversation. What was read stays, under a line that says so.
func TestBroken(t *testing.T) {
	r := start(t, nil, harness.Options{Joins: true})
	address, end := harness.Ending(t)
	r.Save(address)
	r.See("127.0.0.1")
	at := time.Now().Add(-time.Hour)
	made, err := sessionsv1connect.NewSessionServiceClient(r.Link.Client().Conn()).Import(background(t), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{
		{Session: &sessionsv1.Session{Title: "The harbour", Source: "tui"}, Messages: turns(0, 3, at)}}})
	if err != nil {
		t.Fatal(err)
	}
	r.chat.Open("", made.GetIds()[0])
	r.See("buoy-2 at its mouth")
	end()
	r.See("The connection to this conversation broke")
	if !r.Shows("buoy-2 at its mouth") {
		t.Fatalf("The transcript went with the connection.\n%s", r.Text())
	}
	both(r.Rig, "broken")
	r.Resize(harness.Small)
	r.Advance(100 * time.Millisecond)
	r.Shot("broken-small")
	r.Resize(harness.Wide)
	r.chat.Open("", "20260101_000009_ffffff")
	r.Gone("buoy-2 at its mouth")
	both(r.Rig, "broken-unread")
}
