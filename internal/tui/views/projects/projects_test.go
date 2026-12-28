package projects

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// shell shows the top page and keeps the covered pages mounted, like the program.
var shell = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, all...)
})

// window is a client under test.
type window struct {
	*testing.T
	*utility.Harness
	env    *kit.Env
	opened atomic.Pointer[string]
}

// start returns a window that is connected to a new server.
func start(t *testing.T, size style.Size) *window {
	t.Helper()
	w := &window{T: t, env: kittest.Start(t, Views()...)}
	w.env.Bind(kit.Hooks{OpenSession: func(id, _ string) { w.opened.Store(&id) }})
	w.Harness = kittest.Mount(t, w.env, shell(), size)
	return w
}

// open opens a view.
func (w *window) open(target, arg string) {
	w.T.Helper()
	w.Act(func() { w.env.Open(target, arg) })
}

// until waits for a condition while the view's clock advances.
func (w *window) until(what string, ok func() bool) {
	w.T.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); {
		if time.Now().After(end) {
			w.Fatalf("Waited for %s. The screen is\n%s", what, w.Screen().String())
		}
		time.Sleep(10 * time.Millisecond)
		w.Advance(100 * time.Millisecond)
	}
}

// see waits until a text is on the screen.
func (w *window) see(want string) {
	w.T.Helper()
	w.until("the text "+want, func() bool { return kittest.Shows(w.Harness, want) })
}

// gone waits until a text is not on the screen.
func (w *window) gone(want string) {
	w.T.Helper()
	w.until("no text "+want, func() bool { return !kittest.Shows(w.Harness, want) })
}

// print writes the screen to the log.
func (w *window) print(what string) {
	w.T.Helper()
	w.Log(what + "\n" + w.Screen().String())
}

// button presses the last button with a label. In an open dialog, that is the dialog's button.
func (w *window) button(label string) {
	w.T.Helper()
	w.Advance(20 * time.Second) // Wait for toasts to close, because they can cover the button.
	all := w.Find(utility.Query{Role: "button", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no button %s. The screen is\n%s", label, w.Screen().String())
	}
	host := all[len(all)-1]
	w.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.Click(host)
}

// pick clicks the first screen row that has a text in its first columns. The click opens the row's item.
func (w *window) pick(want string, columns int) {
	w.T.Helper()
	w.see(want)
	w.Advance(20 * time.Second)
	for y := range w.Screen().H {
		row := w.Screen().Row(y)
		if i := strings.Index(row, want); i >= 0 {
			if x := len([]rune(row[:i])); x < columns {
				w.ClickAt(style.Point{X: x, Y: y})
				return
			}
		}
	}
	w.Fatalf("There is no row %s. The screen is\n%s", want, w.Screen().String())
}

// tab opens a tab by the start of its label.
func (w *window) tab(label string) {
	w.T.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types a text into the last field with a label.
func (w *window) write(label, text string) {
	w.T.Helper()
	all := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no field %s. The screen is\n%s", label, w.Screen().String())
	}
	host := all[len(all)-1]
	w.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.Click(host)
	w.Type(text)
}

// instead replaces the focused field's content with a text.
func (w *window) instead(text string) {
	w.T.Helper()
	w.Press("end")
	for range 80 {
		w.Press("backspace")
	}
	w.Type(text)
}

// talk stores a session for a folder, with one message.
func (w *window) talk(id, title, folder string, at time.Time) {
	w.T.Helper()
	_, err := sessionsv1connect.NewSessionServiceClient(w.env.Conn()).Import(context.Background(), &sessionsv1.ImportRequest{
		Transcripts: []*sessionsv1.Transcript{{
			Session: &sessionsv1.Session{
				Id: id, Title: title, Source: "tui", Directory: folder, Created: timestamppb.New(at), Updated: timestamppb.New(at),
			},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: timestamppb.New(at)}},
		}},
	})
	if err != nil {
		w.Fatal(err)
	}
}

// chat opens a session in the chat.
func (w *window) chat(id, folder string) {
	w.Act(func() { w.env.SetSession(kit.Session{ID: id, Folder: folder}) })
}

// git runs git in a folder without the user's settings.
func git(t *testing.T, folder string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", folder, "-c", "user.name=Ada", "-c", "user.email=ada@example.com",
		"-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// repo creates a git repository with one commit.
func repo(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(folder, "main.go"), "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n")
	put(t, filepath.Join(folder, "go.mod"), "module example.com/hello\n\ngo 1.27\n")
	put(t, filepath.Join(folder, "docs", "guide.md"), "# Guide\n\nRead this first.\n")
	git(t, folder, "init", "-q", "-b", "main")
	git(t, folder, "add", "-A")
	git(t, folder, "commit", "-q", "-m", "First")
	return folder
}

// put writes a file.
func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

var wide = style.Size{W: 110, H: 34}

func TestArguments(t *testing.T) {
	if got := split(`create "My site" /srv/a 'b c' --use --slug=x`); !slices.Equal(got, []string{"create", "My site", "/srv/a", "b c", "--use", "--slug=x"}) {
		t.Errorf("split returned %q", got)
	}
	p := parseProjects(`create "My site" /srv/a --about "A small site" --use`)
	if p.create.GetName() != "My site" || p.create.GetDescription() != "A small site" || !p.create.GetUse() ||
		!slices.Equal(p.create.GetFolders(), []string{"/srv/a"}) {
		t.Errorf("create was read as %v", p.create)
	}
	for arg, want := range map[string]string{"show site": "site", "My site": "My site", "use None": "", "list": "", "archive old": "old"} {
		if got := parseProjects(arg).ref; got != want {
			t.Errorf("%q was read as the project %q", arg, got)
		}
	}
	tree := parseWorktree("prune --dry-run --trees-only --older-than 7")
	if tree.verb != "prune" || !tree.prune.GetTreesOnly() || tree.prune.GetOlderThan() != 7 {
		t.Errorf("prune was read as %v", tree)
	}
	if tree = parseWorktree("restore old --path /srv/b"); tree.name != "old" || tree.path != "/srv/b" || tree.tab != tabArchives {
		t.Errorf("restore was read as %v", tree)
	}
	if got := parseProcesses("kill proc_ab12").id; got != "proc_ab12" {
		t.Errorf("kill was read as the process %q", got)
	}
}

func TestPatches(t *testing.T) {
	got := patches("diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1,2 @@\n-one\n+two\n+three\n" +
		"diff --git a/b c.txt b/b c.txt\nnew file mode 100644\n--- /dev/null\n+++ b/b c.txt\t\n@@ -0,0 +1 @@\n+x\n")
	if len(got) != 2 || got[0].name != "a.txt" || got[0].added != 2 || got[0].removed != 1 || got[1].name != "b c.txt" || got[1].added != 1 {
		t.Errorf("patches returned %+v", got)
	}
}

func TestOutput(t *testing.T) {
	o := newOutput(3)
	for _, piece := range []string{"one\ntw", "o\r\n", "10%\r", "20%\r90%", "\nend\n"} {
		o.write(piece)
	}
	if !slices.Equal(o.lines, []string{"90%", "end", ""}) || !o.dropped {
		t.Errorf("the output is %q", o.lines)
	}
}

func TestProjects(t *testing.T) {
	w := start(t, wide)
	site, other := repo(t), t.TempDir()
	now := time.Now()
	for i := range 30 {
		w.talk(fmt.Sprintf("20260101_1000%02d_aaaaaa", i), fmt.Sprintf("Site talk %02d", i), site, now.Add(-time.Duration(i+1)*time.Minute))
	}
	w.chat("20260101_100000_aaaaaa", site)
	w.open("projects", "")
	w.see("found folder")
	w.print("The tree without a project")

	// The form creates a new project.
	w.Press("a")
	w.see("Short name")
	w.write("Name", "Website")
	w.print("The new project form")
	w.button("Create")
	w.gone("Short name")
	w.see("Website")
	w.see("30 sessions")

	// The tree loads the project's sessions one page at a time.
	w.pick("Website", 20)
	w.see(filepath.Base(site) + "    main")
	w.print("The project is open")
	w.Press("down")
	w.Press("enter")
	w.see("Site talk 00")
	w.print("The project's sessions in the tree")
	w.Press("end")
	w.see("Show older sessions")
	w.Press("g")
	w.gone("Show older sessions")
	w.see("Site talk 25")
	w.Press("end")
	w.see("Site talk 29")
	w.print("The older sessions")
	w.see("Open in the chat")
	w.Press("enter")
	w.until("a session in the chat", func() bool { return w.opened.Load() != nil })

	// The project's page changes its folders.
	w.open("projects", "show website")
	w.see("Main folder")
	w.print("The project's page")
	w.button("Add a folder")
	w.see("Make it the main folder")
	w.write("Folder", other)
	w.write("Label", "assets")
	w.button("Add")
	w.see("assets")
	table := func(key string) {
		w.Advance(20 * time.Second)
		w.Act(func() { w.Get(utility.Query{Role: "grid", Label: "Folders"}).Focus() })
		w.Press(key)
	}
	table("end")
	w.button("Make it the main folder")
	w.until("the other main folder", func() bool {
		for y := range w.Screen().H {
			if row := w.Screen().Row(y); strings.Contains(row, other) && strings.Contains(row, "Main folder") {
				return true
			}
		}
		return false
	})
	w.print("Two folders")
	table("home")
	w.button("Label")
	w.see("Folder label")
	w.instead("pictures")
	w.button("Save")
	w.see("pictures")
	table("home")
	w.button("Remove from project")
	w.see("The folder stays on the disk")
	w.Press("y")
	w.gone("pictures")

	// The form changes the project's name and description.
	w.button("Edit")
	w.see("Edit Website")
	w.write("About", "Where people find us.")
	w.button("Save")
	w.see("Where people find us.")
	w.tab("Sessions")
	w.see("Site talk 00")
	w.print("The project's sessions")
	w.Resize(style.Size{W: 80, H: 24})
	w.print("The project's sessions in a small window")
	w.Resize(wide)
	w.tab("Task boards")
	w.print("The project's boards")
	w.button("Make default")
	w.see("New sessions and this session")
	w.Press("enter")
	w.gone("New sessions and this session")

	// The other tabs show the list, the boards, the repositories and the folder.
	w.open("projects", "list")
	w.see("Website")
	w.print("The list")
	w.button("Clear the default project")
	w.Press("y")
	w.gone("Clear the default project")
	w.tab("Task boards")
	w.see("Short name")
	w.print("The boards")
	w.button("Choose a project")
	w.see("Project for the board")
	w.see("Website")
	w.print("The projects to choose from")
	w.Press("enter")
	w.gone("Project for the board")
	w.see("Remove from project")
	w.button("Remove from project")
	w.gone("Remove from project")
	w.tab("Repositories")
	w.see(filepath.Base(site))
	w.print("The repositories")
	w.tab("This folder")
	w.see("go.mod")
	w.print("About the folder")

	// A session from another folder can move into the project.
	w.talk("20260101_110000_aaaaaa", "Elsewhere", other, now)
	w.chat("20260101_110000_aaaaaa", other)
	w.open("projects", "website")
	w.see("Work here")
	w.button("Work here")
	w.see("This session")

	// The project can be archived and then deleted.
	w.open("projects", "website")
	w.see("Archive")
	w.button("Archive")
	w.see("Until you restore it")
	w.Press("y")
	w.see("Restore")
	w.print("Archived")
	w.button("Delete")
	w.see("permanently")
	w.Press("y")
	w.see("Tree")
	w.gone("Website")
}

func TestSearchForRepositories(t *testing.T) {
	top := t.TempDir()
	for _, name := range []string{"a", "b/c", "a/nested", ".hidden/d", "node_modules/e", "left/f"} {
		if err := os.MkdirAll(filepath.Join(top, name, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	found, err := search(context.Background(), []string{top}, []string{filepath.Join(top, "left")}, func(string, int) {})
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for _, f := range found {
		roots = append(roots, f.GetRoot())
	}
	if !slices.Equal(roots, []string{filepath.Join(top, "a"), filepath.Join(top, "b", "c")}) {
		t.Errorf("the search found %q", roots)
	}

	// The server saves the results when a window searches.
	w := start(t, wide)
	w.env.Folder = top
	w.open("projects", "repos")
	w.see("No search folders are set")
	w.button("Search from this window")
	w.see("Folder to search")
	w.print("The folder to search")
	w.pick("b/", 40)
	w.see(filepath.Join(top, "b"))
	w.button("Choose")
	w.see("The search found 1 repository.")
	w.print("The search results")
	w.button("Close")
	w.see(filepath.Join(top, "b", "c"))
	w.print("The repositories")
}
