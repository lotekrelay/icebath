package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the open pages with the last page on top, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	shown := make([]element.Node, len(open))
	for i, p := range open {
		shown[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, shown...)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide   = style.Size{W: 110, H: 34}
	narrow = style.Size{W: 80, H: 24}
)

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Home()
	if !env.Open(view, arg) {
		t.Fatalf("there is no view %q", view)
	}
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// quiet waits for the toasts to disappear. A toast could cover a control or repeat a text from the view.
func (w window) quiet() {
	w.t.Helper()
	w.Advance(20 * time.Second)
}

// print logs the screen.
func (w window) print(what string) {
	w.t.Helper()
	w.t.Log(what + "\n" + w.Screen().String())
}

// click clicks the last control with a role and a label. If a dialog is open, that is the dialog's control.
func (w window) click(role, label string) {
	w.t.Helper()
	w.quiet()
	found := w.Find(utility.Query{Role: role, Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no %s %q\n%s", role, label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// write types text into the last field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	w.click("textbox", label)
	w.Type(text)
}

// set changes a setting directly on the server.
func set(t *testing.T, env *kit.Env, key, value string) {
	t.Helper()
	_, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(context.Background(), &configv1.SetRequest{Key: key, Value: value})
	if err != nil {
		t.Fatal(err)
	}
}

// remember saves a note directly on the server.
func remember(t *testing.T, env *kit.Env, target, text string) {
	t.Helper()
	if _, err := notes(env).Add(context.Background(), &memoryv1.AddRequest{Target: target, Text: text}); err != nil {
		t.Fatal(err)
	}
}

// home returns the profile's folder, where the test server keeps its files.
func home(t *testing.T, env *kit.Env) string {
	t.Helper()
	r, err := disk{env: env}.api().Status(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(filepath.Dir(r.GetRecord()))
}

// put writes a file and creates its folders.
func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// stage saves a pending note change, like the agent does when nobody is there to approve it.
func stage(t *testing.T, env *kit.Env, id, origin, text string) {
	t.Helper()
	payload := map[string]any{"target": "memory", "operations": []any{map[string]any{"action": "add", "content": text}}}
	data, err := json.Marshal(map[string]any{"id": id, "subsystem": "memory", "action": "add", "summary": text, "origin": origin,
		"created_at": float64(time.Now().Unix()), "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(home(t, env), "pending", "memory", id+".json"), string(data))
}

func TestNotes(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "memory", "", wide)
	w.see("There are no notes yet")

	w.Press("a")
	w.see("Keep it in")
	w.write("Note", "The build needs Go 1.26.")
	w.print("Adding a note")
	w.click("button", "Add")
	w.gone("Keep it in")
	w.see("The build needs Go 1.26.")
	w.quiet()
	w.print("The notes")

	w.Press("e")
	w.see("Edit the note")
	w.write("Note", " Use make.")
	w.click("button", "Save")
	w.gone("Press Ctrl+Enter to save")
	w.see("Use make.")

	w.quiet()
	w.click("row", "")
	w.see("Kept in")
	w.print("A note")
	w.Press("d")
	w.see("Remove this note?")
	w.Press("y")
	w.see("There are no notes yet")
}

func TestErase(t *testing.T) {
	env := kittest.Start(t, Views()...)
	remember(t, env, "memory", "Tests run with make test.")
	remember(t, env, "user", "Likes tea.")
	w := open(t, env, "memory", "reset user", wide)
	w.see("This erases")
	w.print("The question before erasing notes")
	w.Press("y")
	w.gone("Likes tea.")
	w.see("Tests run with make test.")
	w.quiet()

	w.Press("x")
	w.see("Both files")
	w.Press("enter")
	w.see("This erases")
	w.Press("y")
	w.see("There are no notes yet")
}

func TestWaiting(t *testing.T) {
	env := kittest.Start(t, Views()...)
	stage(t, env, "aa11bb22", "foreground", "The server listens on port 8080.")
	stage(t, env, "cc33dd44", "background_review", "Releases go out on Fridays.")
	w := open(t, env, "memory", "pending", wide)
	w.see("port 8080")
	w.see("A review")
	w.print("The pending changes")

	w.Press("p")
	w.see("The agent asks before it changes its notes. If nobody")
	w.quiet()
	w.Press("p")
	w.see("Let the agent change its notes")
	w.Press("y")
	w.see("The agent changes its notes without asking.")

	w.quiet()
	w.click("row", "")
	w.see("Waiting since")
	w.print("A pending change")
	w.Press("y")
	w.gone("Waiting since")
	w.gone("Fridays")
	w.quiet()
	w.Press("n")
	w.see("No note changes are waiting")
	w.click("tab", "Notes")
	w.see("Fridays")
	w.gone("port 8080")

	stage(t, env, "aa11bb23", "foreground", "First of two.")
	stage(t, env, "cc33dd45", "foreground", "Second of two.")
	w.Press("r")
	w.see("Waiting for approval 2")
	w.click("tab", "Waiting for approval")
	w.see("Approve all")
	w.Press("Y")
	w.see("Approve all 2 waiting changes")
	w.Press("y")
	w.see("No note changes are waiting")
	w.click("tab", "Notes")
	w.see("Second of two.")
}

func TestServices(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "memory", "services", wide)
	w.see("RetainDB")
	w.print("The memory services")

	w = open(t, env, "memory", "setup retaindb", wide)
	w.see("RetainDB")
	w.Press("u")
	w.see("Set up RetainDB")
	w.see("API key")
	w.write("API key", "retaindb_abcdefghijkl")
	w.print("Setting up a memory service")
	w.click("button", "Save and use")
	w.see("The agent uses RetainDB alongside its own notes.")
	w.quiet()
	w.Press("enter")
	w.print("After the setup")

	w.click("button", "Use only the notes")
	w.see("Stop using RetainDB?")
	w.Press("y")
	w.see("The agent only uses its own notes.")
}

// TestSmall checks that the views still fit in a small terminal.
func TestSmall(t *testing.T) {
	env := kittest.Start(t, Views()...)
	for _, text := range []string{"The build needs Go 1.26.", "Tests run with make test.", "Releases go out on Fridays."} {
		remember(t, env, "memory", text)
	}
	stage(t, env, "aa11bb22", "foreground", "The server listens on port 8080.")
	put(t, filepath.Join(home(t, env), "scratch", "one.tmp"), "0123456789")
	_, err := disk{env: env}.api().Track(context.Background(), &diskcleanupv1.TrackRequest{Path: filepath.Join(home(t, env), "scratch", "one.tmp")})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []struct{ view, arg, want string }{
		{"memory", "", "Tests run with make test."}, {"memory", "pending", "The server listens"}, {"memory", "services", "RetainDB"},
		{"journey", "", "Releases"}, {"journey", "list", "Releases"}, {"rollback", "status", "No checkpoints are stored"},
		{"disk-cleanup", "", "one.tmp"}, {"disk-cleanup", "status", "By kind"},
	} {
		w := open(t, env, at.view, at.arg, narrow)
		w.see(at.want)
		w.print(at.view + " " + at.arg)
		w.Unmount()
	}
}

func TestSettingsToSend(t *testing.T) {
	fields := []*memoryv1.Field{
		{Key: "key", Secret: true, Set: true}, {Key: "old", Secret: true, Set: true}, {Key: "new", Secret: true},
		{Key: "project", Value: "a"}, {Key: "user", Value: "b"}, {Key: "same", Value: "c"},
	}
	got := settingsToSend(fields, map[string]string{"new": "x", "key": "", "project": "", "user": "d", "same": "c"}, map[string]bool{"old": true})
	want := map[string]string{"new": "x", "old": "", "project": "", "user": "d"}
	if len(got) != len(want) {
		t.Fatalf("settingsToSend = %v, want %v", got, want)
	}
	for key, value := range want {
		if sent, ok := got[key]; !ok || sent != value {
			t.Errorf("settingsToSend[%s] = %q, %v, want %q", key, sent, ok, value)
		}
	}
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]memoryPlace{
		"":                         {tab: tabNotes},
		"status":                   {tab: tabNotes},
		"approve aa11":             {tab: tabWaiting, ref: "aa11"},
		"setup retaindb api_key=x": {tab: tabServices, ref: "retaindb"},
		"reset":                    {tab: tabNotes, erase: eraseAll},
		"reset user":               {tab: tabNotes, erase: eraseUser},
		"reset user confirm":       {tab: tabNotes},
	} {
		if got := parseMemory(arg); got != want {
			t.Errorf("parseMemory(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]journeyPlace{
		"":                      {tab: tabTimeline},
		"skills":                {tab: tabList, kind: kindSkill},
		"find docker compose":   {tab: tabList, query: "docker compose"},
		`show "my skill"`:       {tab: tabTimeline, node: "my skill"},
		"edit memory:12 a text": {tab: tabTimeline, node: "memory:12"},
	} {
		if got := parseJourney(arg); got != want {
			t.Errorf("parseJourney(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]rollbackPlace{
		"":                      {tab: tabSaved},
		"checkpoints":           {tab: tabStorage},
		"diff 2":                {tab: tabSaved, diff: true, ref: "2"},
		"3 main.go --all":       {tab: tabSaved, ref: "3"},
		"@work prune --dry-run": {profile: "work", tab: tabStorage},
	} {
		if got := parseRollback(arg); got != want {
			t.Errorf("parseRollback(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]diskPlace{
		"":                    {tab: tabFiles},
		"@work status":        {profile: "work", tab: tabSummary},
		`delete "/a b/c.txt"`: {tab: tabFiles, path: "/a b/c.txt"},
		"track ~/x.tmp temp":  {tab: tabFiles, path: "~/x.tmp"},
	} {
		if got := parseDisk(arg); got != want {
			t.Errorf("parseDisk(%q) = %+v, want %+v", arg, got, want)
		}
	}
}
