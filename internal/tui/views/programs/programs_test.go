package programs

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the most recently opened page, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No pages are open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide  = style.Size{W: 110, H: 36}
	small = style.Size{W: 80, H: 24}
)

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Home()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen, advancing the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is off the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button. It first waits for toasts to disappear,
// because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("button %q not found\n%s", label, w.Screen().String())
	}
	last := found[len(found)-1]
	w.Act(func() { last.ScrollIntoView(style.AlignAuto) })
	w.Click(last)
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write replaces the text in the field with the given label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("field %q not found\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	for range 40 {
		w.Press("backspace")
	}
	w.Type(text)
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                     {Tab: tabPrograms},
		"list":                 {Tab: tabPrograms},
		"show node":            {Tab: tabPrograms, Page: pageProgram, Ref: "node"},
		"node":                 {Tab: tabPrograms, Page: pageProgram, Ref: "node"},
		"@work show node":      {Profile: "work", Tab: tabPrograms, Page: pageProgram, Ref: "node"},
		"resolve sh":           {Tab: tabCommands, Names: []string{"sh"}, Now: true},
		"log '/tmp/a b.log'":   {Tab: tabPrograms, Page: pageLog, Ref: "/tmp/a b.log"},
		"updates node ripgrep": {Tab: tabUpdates, Names: []string{"node", "ripgrep"}, Now: true},
	} {
		if got := parse(arg); got.Page != want.Page || got.Tab != want.Tab || got.Ref != want.Ref || got.Profile != want.Profile ||
			got.Now != want.Now || len(got.Names)+len(want.Names) > 0 && !reflect.DeepEqual(got.Names, want.Names) {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
	request := verifyRequest("../app build test --port 8080 --limit=30 --save")
	if request.GetFolder() != "../app" || len(request.GetPhases()) != 2 || request.GetPort() != 8080 || request.GetTimeout() != 30 ||
		!request.GetSave() {
		t.Errorf("verifyRequest = %v", request)
	}
}

func TestClean(t *testing.T) {
	if got := clean("10%\r50%\rdone\r\n\x1b[31mred\x1b[0m\x07\n\x1b]0;title\x07end\n"); got != "done\nred\nend" {
		t.Errorf("clean = %q", got)
	}
}

func TestEvents(t *testing.T) {
	said := &teller{log: kit.NewLog(), shown: map[string]bool{}}
	failed := &packagesv1.Step{Name: "node", Detail: "the download broke", Log: "/logs/node.log", LogTail: "a\x1b[2Jb\nend"}
	for _, e := range []*packagesv1.Event{
		{Kind: &packagesv1.Event_Line{Line: &packagesv1.Line{Text: "\x1b[31mjust could not be installed.\x07", Tone: packagesv1.Tone_TONE_WARN}}},
		{Kind: &packagesv1.Event_Progress{Progress: &packagesv1.Progress{Stage: packagesv1.Stage_STAGE_DOWNLOAD, Done: 1, Total: 2, Text: "Downloading"}}},
		{Kind: &packagesv1.Event_Warning{Warning: "just could not be installed."}},
		{Kind: &packagesv1.Event_Refusal{Refusal: "Downloads are off."}},
		{Kind: &packagesv1.Event_Step{Step: failed}},
		{Kind: &packagesv1.Event_Done{Done: &packagesv1.Done{Error: "It failed.", Failed: []*packagesv1.Step{failed}}}},
	} {
		said.event(e)
	}
	if err := said.end(); err == nil || err.Error() != "It failed." {
		t.Errorf("end = %v", err)
	}
	want := []string{"just could not be installed.", "Downloads are off.", "node: the download broke"}
	if !reflect.DeepEqual(said.said, want) {
		t.Errorf("said %q, want %q", said.said, want)
	}
}

func TestPrograms(t *testing.T) {
	env := kittest.Start(t, Views()...)
	d := desk{env: env}
	listed, err := d.client().List(context.Background(), &packagesv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// The test removes a default program that is not installed. This does not download anything, and only leaves the program out of
	// later installs.
	var spare *packagesv1.Program
	for _, p := range listed.GetPrograms() {
		for _, a := range p.GetActions() {
			if a.GetVerb() == "remove" && p.GetState() == packagesv1.State_STATE_ABSENT && spare == nil {
				spare = p
			}
		}
	}
	if spare == nil {
		t.Fatal("every removable program is already installed")
	}

	w := open(t, env, "programs", "", wide)
	w.see("are on the server's computer")
	w.print()

	// A program's page shows the actions that the server offers for it.
	w = open(t, env, "programs", "show "+spare.GetName(), wide)
	w.see("Available actions")
	w.see("Not installed")
	w.print()
	w.Press("p")
	w.see("Every profile on this computer will use this version")
	w.Press("esc")
	w.gone("Every profile on this computer will use this version")

	// A run opens as a task and appears in the history when it ends.
	w.Press("d")
	w.print()
	w.Press("y")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.see("Removed by you")

	w = open(t, env, "programs", "history", wide)
	w.see("Removal")
	w.print()
	w.Press("tab")
	w.Click(w.Get(utility.Query{Role: "row", Text: "Removal"}))
	w.see("Started")
	w.see("Duration")
	w.print()

	// The current tab stays open when a run ends.
	w = open(t, env, "programs", "", wide)
	w.see("are on the server's computer")
	w.tab("History")
	w.see("Removal")
	w.Act(changed)
	time.Sleep(300 * time.Millisecond)
	w.Advance(time.Second)
	w.see("Last failed log")
	w.see("Removal")

	w = open(t, env, "programs", "log", wide)
	w.see("There are no logs from failed steps")
}

func TestProgramQuestions(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "programs", "resolve sh", wide)
	w.see("sh runs /")
	w.see("On the profile's PATH")
	w.print()
	w.write("Command", "no-such-command-anywhere")
	w.Press("enter")
	w.see("no-such-command-anywhere was not found")

	w.tab("Variables")
	w.see("The environment variables that installed programs need")
	w.see("No installed program needs any variables")
	w.print()
	w.tab("Updates")
	w.see("This does not change anything")
	w.tab("Files")
	w.see("compares them with the records")
	w.Press("v")
	w.see("Python cache")
	w.print()

	// These are the forms for runs that need more than a name.
	w = open(t, env, "programs", "", small)
	w.see("are on the server's computer")
	w.print()
	w.Press("o")
	w.see("Leave out")
	w.print()
	w.Press("esc")
	w.gone("Leave out")
	w.Press("y")
	w.see("Prepare a Python environment")
	w.write("Name", "tools")
	w.press("Prepare")
	// The server refuses an environment without anything to install before the run starts, and the task shows the error.
	w.see("Give the Python sets")
	w.print()
	w.press("Close")
}

func TestLanguageServers(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "lsp", "", wide)
	w.see("Missing servers")
	w.print()
	w.Press("a")
	w.see("Files it checks")
	w.write("Name", "banana")
	w.write("Command", "banana-ls --stdio")
	w.write("Files it checks", ".banana")
	w.press("Add")
	w.see("Your own: banana-ls")
	w.print()

	w = open(t, env, "lsp", "banana", wide)
	w.see("Your command")
	w.print()
	w.Press("o")
	w.see("Turn on")
	w.Press("o")
	w.see("Turn off")
	w.Press("w")
	w.see("banana is not installed")
	w.Press("esc")
	w.gone("banana is not installed")
	b := bench{env: env}
	w.Act(func() { b.install("Install banana", &lspv1.InstallRequest{Server: "banana"}) })
	w.see("you need to install this yourself")
	w.print()
	w.press("Close")
	w.Press("d")
	w.see("Remove the language server banana")
	w.Press("y")
	w.see("There is no language server")

	w = open(t, env, "lsp", "", small)
	w.see("Missing servers")
	w.print()
}

// project creates a folder with a recipe that runs the given test command.
func project(t *testing.T, test string) string {
	t.Helper()
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, ".icebath"), 0o755); err != nil {
		t.Fatal(err)
	}
	recipe := `{"version": 1, "recipe": {"name": "Banana shop", "kind": "custom", "bootstrap": [], "build": ["echo built"], ` +
		`"test": ["` + test + `"], "start": null, "port": null, "readinessPath": "/", "evidence": []}}`
	if err := os.WriteFile(filepath.Join(folder, ".icebath", "environment.json"), []byte(recipe), 0o644); err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestVerify(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "verify", "'"+project(t, "echo tested")+"' --port 8080", wide)
	w.see("8080")
	w.print()
	w.Press("s")
	w.see("Banana shop, from .icebath/environment.json")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.see("This check")
	w.Press("v")
	w.see("The project passed the check.")
	w.print()
	w.press("Close")
	w.see("passed in")
	w.print()

	w = open(t, env, "verify", "'"+project(t, "echo broken bananas; exit 3")+"' build test", wide)
	w.see("Folder")
	w.Press("v")
	w.see("The project did not pass the check.")
	w.see("broken bananas")
	w.print()
	w.press("Close")
	w.see("failed with exit code 3")
	w.Press("o")
	w.see("Do not start the app")
	w.print()
	w.Press("esc")
	w.gone("Do not start the app")

	w = open(t, env, "verify", "", small)
	w.see("Steps")
	w.see("project")
	w.print()
}

func TestShell(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "shell", "", wide)
	w.see("There is no session yet")
	w.write("Command", "printf 'one\\ntwo'; exit 3")
	w.Press("enter")
	w.see("Exit code 3.")
	w.see("two")
	w.print()
	w.press("Close")
	w.see("Exit code 3")
	w.press("Shell")
	w.see("Shell for these commands")
	w.gone("Loading")
	w.print()
	w.Press("esc")
	w.gone("Shell for these commands")

	// Lines that ran in a session are kept with it.
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(), &sessionsv1.CreateRequest{
		Title: "Banana talk", Directory: t.TempDir(), Source: kit.Surface,
	})
	if err != nil {
		t.Fatal(err)
	}
	env.SetSession(kit.Session{ID: made.GetSession().GetId(), Title: "Banana talk", Folder: made.GetSession().GetDirectory()})
	w = open(t, env, "shell", "echo kept", small)
	w.see("Banana talk")
	w.see("No commands have run yet")
	w.Click(w.Get(utility.Query{Role: "textbox", Label: "Command"}))
	w.Press("enter")
	w.gone("No commands have run yet")
	w.Press("esc")
	w.see("Copy the output")
	w.see("echo kept")
	w.print()
	w.Click(w.Get(utility.Query{Role: "row", Text: "echo kept"}))
	w.see("When")
	w.see("Result")
	w.print()
}
