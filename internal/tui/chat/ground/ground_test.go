package ground_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/ground"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// panels are the panels under test, with the key that opens each.
var panels = []struct {
	key  string
	id   thread.Panel
	draw func() element.Node
}{{"alt+1", thread.Context, ground.Context}, {"alt+2", thread.Usage, ground.Usage}, {"alt+3", thread.Processes, ground.Processes}, {"alt+4", thread.Folder, ground.Folder}, {"", thread.History, ground.History}}

// body lays the parts out as the conversation does, around a plain message field.
var body = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	var panel, where element.Node
	var keys []ui.Command
	for _, p := range panels {
		if p.id == chat.Panel {
			panel = component.Col(ui.Filling(component.Props{Key: string(p.id), Label: p.id.Title(), Role: "region"}), p.draw())
		}
		if p.key != "" {
			open := ui.Can(p.id.Title(), p.key, func() { chat.Show(p.id, "") })
			open.Global = true
			keys = append(keys, open)
		}
	}
	ui.UseCommands(c, keys...)
	state.UseEffect(c, func() state.Cleanup {
		shown <- chat
		return func() { <-shown }
	}, state.OnCommit)
	if chat.ID == "" {
		where = ground.Where()
	}
	var said []element.Node
	if talk, has := chat.Now(); has {
		for _, e := range talk.Entries() {
			if e.Message != nil {
				said = append(said, component.Text(e.Message.GetText()))
			} else {
				said = append(said, component.Text("notice: "+e.Notice))
			}
		}
		if talk.Busy() {
			said = append(said, component.Text("replying"))
		}
	}
	draft := chat.Draft
	state.UseEffect(c, func() state.Cleanup {
		if chat.Panel == thread.NoPanel {
			chat.Field.Current.Focus()
		}
		return nil
	}, state.On(chat.Panel))
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}),
			element.Activity(panel == nil || chat.Wide, component.Col(ui.Filling(component.Props{FlexGrow: 1.4}), component.ScrollView(component.ScrollViewProps{Label: "Log", FollowEnd: true, Style: ui.Fill}, said...))), panel),
		component.Col(component.Props{Key: "edge", FlexShrink: style.Off}, ground.Keys(), where),
		component.Col(component.Props{Key: "composer", FlexShrink: style.Off}, component.TextArea(component.TextAreaProps{Rows: 1, SubmitOnEnter: true, TextField: component.TextField{Ref: chat.Field, OnSubmit: func(text string) {
			d := draft.Get()
			s := thread.Sending{Text: text}
			if d.Edits != 0 {
				s.Way, s.Edits = thread.Rewrite, d.Edits
			}
			draft.Set(thread.Draft{})
			chat.Send(s)
		}, Field: component.Field[string]{Props: component.Props{Label: "Message", AutoFocus: true}, Value: state.Bind(draft.Get().Text, func(text string) {
			draft.Update(func(d thread.Draft) thread.Draft { d.Text = text; return d })
		})}}})))
})

// shown hands the test the conversation on screen.
var shown = make(chan thread.Chat, 1)

func (r *rig) chat() thread.Chat {
	r.T.Helper()
	select {
	case now := <-shown:
		shown <- now
		return now
	default: // Another page shows. No drawing is under way here, so waiting would not bring it back.
		r.T.Fatalf("The conversation is not on screen:\n%s", r.Text())
		return thread.Chat{}
	}
}

// id returns the session of the conversation on screen.
func (r *rig) id() string { return r.chat().ID }

// show opens a panel on an argument, the way a command of the server does.
func (r *rig) show(p thread.Panel, about string) {
	r.Act(func() { r.chat().Show(p, about) })
	r.Until("the panel "+p.Title(), func() bool { return r.chat().Panel == p && r.chat().About == about })
}

// closed presses Esc until no panel is open.
func (r *rig) closed() {
	r.T.Helper()
	for range 6 {
		if r.chat().Panel == thread.NoPanel {
			break
		}
		r.Keys("esc")
	}
	r.field()
}

// field waits until the message field has the focus.
func (r *rig) field() {
	r.T.Helper()
	r.Until("the focus in the message field", func() bool { return strings.HasPrefix(r.Focus(), "textbox Message") })
}

// services stands for the page of the processes of every conversation.
func places() []shell.Place {
	return []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return body() }) }}}},
		{ID: "settings", Title: "Settings", Letter: "x", Pages: []shell.Page{{ID: "general", Title: "General", Areas: []string{"*"}, View: func(v shell.Visit) element.Node { return component.Text("Setting " + v.Argument) }}}},
		{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "services", Title: "Services", View: func(shell.Visit) element.Node { return component.Text("Every process of this server") }}}}}
}

// step is one of the tests that share a window and its server. Each gets a new project and a new conversation.
type step struct {
	name string
	run  func(t *testing.T, r *rig)
}

// together runs steps in one window, since a server of its own for each would take most of the time.
func together(t *testing.T, o harness.Options, steps ...step) {
	r := start(t, o)
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			r.anew(t)
			s.run(t, r)
		})
	}
}

// anew goes to a new conversation in a new project.
func (r *rig) anew(t *testing.T) {
	t.Helper()
	r.T, r.project = t, newProject(t)
	r.begin()
}

// begin goes to a new conversation in r.project, the working folder of the test.
func (r *rig) begin() {
	r.T.Helper()
	r.Act(func() {
		r.chat().Hide()
		r.chat().Open("", "")
	})
	r.Until("a new conversation in "+r.project, func() bool {
		now := r.chat()
		return now.ID == "" && now.Panel == thread.NoPanel && now.Start.Get().Directory == r.project && strings.HasPrefix(r.Focus(), "textbox Message")
	})
}

// rig is a window on the conversation, in a project of its own.
type rig struct {
	*harness.Rig
	model   *harness.Model
	project string
}

// newProject makes a git repository with four files and works in it.
func newProject(t *testing.T) string {
	t.Helper()
	project := filepath.Join(t.TempDir(), "site")
	put(t, filepath.Join(project, "main.go"), "package main\n\nfunc main() {\n\tprintln(\"one\")\n}\n")
	put(t, filepath.Join(project, "notes.md"), "# Notes\n\nFirst line.\n")
	put(t, filepath.Join(project, "docs", "guide.md"), "A guide.\n")
	put(t, filepath.Join(project, "AGENTS.md"), "Use plain words in every comment.\n")
	git(t, project, "init", "-q", "-b", "main")
	git(t, project, "add", ".")
	git(t, project, "commit", "-q", "-m", "first")
	t.Chdir(project)
	return project
}

// start opens the window in a new project.
func start(t *testing.T, o harness.Options) *rig {
	t.Helper()
	return startWith(t, o, harness.NewModel(t))
}

// startWith opens the window in a new project, with a model the test made.
func startWith(t *testing.T, o harness.Options, model *harness.Model) *rig {
	t.Helper()
	project := newProject(t)
	o.Places = places()
	fill := o.Prepare
	o.Prepare = func(dir string, conn link.Conn) {
		model.Connect(t, conn)
		// Without a startup file, zsh asks a new user how to set it up and waits for a key before it runs anything in a terminal.
		put(t, filepath.Join(os.Getenv("HOME"), ".zshrc"), "# Nothing to set up.\n")
		if fill != nil {
			fill(dir, conn)
		}
	}
	return &rig{harness.Start(t, o), model, project}
}

// row waits for a line of the screen that holds label and then n.
func (r *rig) row(label string, n int64) {
	r.T.Helper()
	r.Until(label+" "+strconv.FormatInt(n, 10), func() bool { return r.holds(label, n) })
}

func (r *rig) holds(label string, n int64) bool {
	for line := range strings.Lines(r.Text()) {
		if _, after, found := strings.Cut(line, label); found && slices.Contains(strings.Fields(strings.ReplaceAll(after, ",", "")), strconv.FormatInt(n, 10)) {
			return true
		}
	}
	return false
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	run := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func got(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// holds reports whether a file has text in it. A file that is being replaced is not there for a moment.
func holds(path, text string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), text)
}

func missing(path string) bool { _, err := os.Stat(path); return os.IsNotExist(err) }

func (r *rig) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	r.T.Cleanup(cancel)
	return ctx
}

// say sends a message and waits for the end of the reply.
func (r *rig) say(text string) {
	r.T.Helper()
	before := r.written()
	r.Type(text)
	r.Keys("enter")
	r.works("the reply to "+text, func() bool { return r.written() > before && r.answered() })
}

// works waits until ok for as long as the agent gets on, since a reply of many steps takes long on a busy computer. The wait starts over
// with every request to the model and every entry of the transcript, and gives a single step a minute.
func (r *rig) works(what string, ok func() bool) {
	r.T.Helper()
	signs := func() string {
		entries := 0
		if talk, has := r.chat().Now(); has {
			entries = len(talk.Entries())
		}
		return fmt.Sprint(len(r.model.Asked()), entries, r.chat().Busy(), r.id())
	}
	for quiet := 0; ; quiet++ {
		was, began, done := signs(), time.Now(), false
		r.Until(what, func() bool {
			done = ok()
			return done || signs() != was || quiet < 3 && time.Since(began) > 15*time.Second
		})
		if done {
			return
		}
		if signs() != was {
			quiet = -1
		}
	}
}

// written counts the person's messages in the conversation on screen.
func (r *rig) written() int {
	n := 0
	if talk, has := r.chat().Now(); has {
		for _, e := range talk.Entries() {
			if e.Message.GetRole() == sessionsv1.Role_ROLE_USER {
				n++
			}
		}
	}
	return n
}

// answered reports whether the newest message is a reply and nothing runs.
func (r *rig) answered() bool {
	chat := r.chat()
	talk, has := chat.Now()
	if !has || chat.Busy() || len(chat.Out) > 0 {
		return false
	}
	entries := talk.Entries()
	for i := len(entries) - 1; i >= 0; i-- {
		if m := entries[i].Message; m != nil {
			return m.GetRole() == sessionsv1.Role_ROLE_ASSISTANT
		}
	}
	return false
}

// session returns the conversation on screen as the server stores it.
func (r *rig) session() *sessionsv1.Session {
	r.T.Helper()
	got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(r.ctx(), &sessionsv1.GetRequest{Id: r.id()})
	if err != nil {
		r.T.Fatal(err)
	}
	return got.GetSession()
}

// said returns the person's messages of a session, oldest first.
func (r *rig) said(id string) []string {
	r.T.Helper()
	all, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(r.ctx(), &sessionsv1.GetRequest{Id: id})
	if err != nil {
		r.T.Fatal(err)
	}
	var out []string
	for _, m := range all.GetMessages() {
		if m.GetRole() == sessionsv1.Role_ROLE_USER {
			out = append(out, m.GetText())
		}
	}
	return out
}

// open opens a panel by its key and waits for text in it.
func (r *rig) open(key, text string) {
	r.T.Helper()
	r.Keys(key)
	r.See(text)
}

// yes answers the question that is open with its button.
func (r *rig) yes(question string) {
	r.T.Helper()
	r.See(question)
	r.Keys("y")
	r.Gone(question)
}
