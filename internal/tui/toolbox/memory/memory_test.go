package memory_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/memory"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	t.Helper()
	o.Places = []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{memory.Page()}}}
	return harness.Start(t, o)
}

// both takes a picture of what shows in a wide and in a small window.
func both(r *harness.Rig, name string) {
	r.Shot(name + "-wide")
	r.Resize(harness.Small)
	r.Advance(200 * time.Millisecond)
	r.Shot(name + "-small")
	r.Resize(harness.Wide)
	r.Advance(200 * time.Millisecond)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func state(t *testing.T, conn link.Conn) *memoryv1.StateResponse {
	t.Helper()
	at, err := memoryv1connect.NewMemoryServiceClient(conn).State(background(t), &memoryv1.StateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// entries are the notes in a file, as the server has them now.
func entries(t *testing.T, conn link.Conn, file string) []string {
	t.Helper()
	for _, f := range state(t, conn).GetTargets() {
		if f.GetName() == file {
			return f.GetEntries()
		}
	}
	t.Fatalf("The server has no file %s.", file)
	return nil
}

func add(t *testing.T, conn link.Conn, file string, notes ...string) {
	t.Helper()
	for _, text := range notes {
		if _, err := memoryv1connect.NewMemoryServiceClient(conn).Add(background(t), &memoryv1.AddRequest{Target: file, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
}

func choose(r *harness.Rig, name string) {
	r.T.Helper()
	r.Keys("/")
	r.Type(name)
	r.Keys("enter")
	r.See(name)
}

func TestCorrectAndForget(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		add(t, conn, "memory", "The build needs Go 1.26.", "The staging server is called heron.", "Tests run with make test.")
	}})
	r.See("The build needs Go 1.26.")
	r.See("of 2,200 characters")
	r.Shot("memory-notes-wide")
	choose(r, "Go 1.26")
	r.Keys("e")
	r.See("Correct a note")
	r.Keys("end", "ctrl+u")
	r.Type("The build needs Go 1.27.")
	r.Keys("ctrl+enter")
	r.Until("the server to hold the correction", func() bool { return slices.Contains(entries(t, r.Conn, "memory"), "The build needs Go 1.27.") })
	r.Gone("Correct a note")
	r.Keys("/", "end", "ctrl+u")
	r.Type("heron")
	r.Keys("enter")
	r.See("The staging server is called heron.")
	r.Keys("x")
	r.See("Forget this note?")
	r.Keys("y")
	want := []string{"The build needs Go 1.27.", "Tests run with make test."}
	r.Until("the server to forget it", func() bool { return slices.Equal(entries(t, r.Conn, "memory"), want) })
	r.Gone("heron.")
}

func TestAddAndTheFullFile(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("No notes")
	r.Keys("enter")
	r.See("What it should know")
	r.Type("The person prefers short answers.")
	r.Keys("ctrl+enter")
	r.Until("the server to have it", func() bool {
		return slices.Contains(entries(t, r.Conn, "user"), "The person prefers short answers.")
	})
	r.See("The person prefers short answers.")
	r.Until("the keyboard on the list", func() bool { return strings.Contains(r.Focus(), "Notes") })
	r.Shot("memory-notes-small")

	// A note that does not fit is refused, and the form keeps it with the server's reason.
	r.Keys("a")
	r.See("What it should know")
	r.Paste(strings.Repeat("far too long ", 300))
	r.Keys("ctrl+enter")
	r.See("of 1,375 characters. Remove or")
	if n := len(entries(t, r.Conn, "user")); n != 1 {
		t.Fatalf("The server holds %d notes after a refusal.", n)
	}
}

// queue has a change to the notes wait for the person.
func queue(t *testing.T, dir, id string, ops []map[string]any) {
	t.Helper()
	folder := filepath.Join(dir, "pending", "memory")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"id": id, "subsystem": "memory", "action": "batch", "summary": "a change", "origin": "background_review",
		"created_at": float64(time.Now().Unix()), "payload": map[string]any{"target": "memory", "operations": ops}, "target": "memory"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, id+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// profile is the folder of the profile, from where the server says a file of notes is.
func profile(t *testing.T, conn link.Conn) string {
	return filepath.Dir(filepath.Dir(state(t, conn).GetTargets()[0].GetPath()))
}

func TestWaitingChanges(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		add(t, conn, "memory", "The port is 8080.")
		queue(t, profile(t, conn), "aa01", []map[string]any{{"action": "add", "content": "The person works at night."}})
		queue(t, profile(t, conn), "aa02", []map[string]any{{"action": "add", "content": "The person hates tea."}})
	}})
	r.See("Waiting for you")
	r.See("The person works at night.")
	r.Shot("memory-waiting-wide")
	r.Keys("enter")
	r.See("Change to the notes")
	both(r, "memory-approve")
	r.Keys("y")
	r.Until("the note to be kept", func() bool { return slices.Contains(entries(t, r.Conn, "memory"), "The person works at night.") })
	r.Gone("Change to the notes")
	r.Until("one change to be left", func() bool { return len(state(t, r.Conn).GetPending()) == 1 })
	r.Gone("Add to Notes: The person works at night.")
	r.Keys("home", "enter")
	r.See("Change to the notes")
	r.Keys("n")
	r.Until("nothing to wait", func() bool { return len(state(t, r.Conn).GetPending()) == 0 })
	if slices.Contains(entries(t, r.Conn, "memory"), "The person hates tea.") {
		t.Fatal("The rejected note was kept.")
	}
}

func TestChangeIsReadToItsEnd(t *testing.T) {
	long := strings.Repeat("The person likes long notes. ", 60) + "Finis."
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		queue(t, profile(t, conn), "aa03", []map[string]any{{"action": "add", "content": long}})
	}})
	r.See("Waiting for you")
	r.Keys("enter")
	r.See("Read and decide")
	r.Keys("enter")
	r.See("Read on")
	r.Shot("memory-approve-long-small")
	r.Keys("y")
	r.Advance(300 * time.Millisecond)
	if len(state(t, r.Conn).GetPending()) != 1 {
		t.Fatal("The change was approved before its end was on screen.")
	}
	for range 40 {
		if !r.Shows("Read on") {
			break
		}
		r.Keys("space")
	}
	r.See("Finis.")
	r.Keys("y")
	r.Until("the note to be kept", func() bool { return slices.Contains(entries(t, r.Conn, "memory"), long) })
}

func TestErase(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		add(t, conn, "memory", "One.")
		add(t, conn, "user", "Two.")
	}})
	r.See("One.")
	r.Keys("z")
	r.See("The notes about you")
	r.Keys("end", "enter")
	r.See("Erase these notes?")
	r.See("It cannot be undone.")
	both(r, "memory-erase")
	if len(entries(t, r.Conn, "user")) != 1 {
		t.Fatal("The preview erased the notes.")
	}
	r.Keys("y")
	r.Until("the notes about the person to go", func() bool { return len(entries(t, r.Conn, "user")) == 0 })
	if len(entries(t, r.Conn, "memory")) != 1 {
		t.Fatal("The other file was erased too.")
	}
}

func TestJourney(t *testing.T) {
	for _, look := range []struct {
		name string
		o    harness.Options
	}{{"dark", harness.Options{}}, {"light", harness.Options{Light: true}}, {"small", harness.Options{Size: harness.Small}}} {
		t.Run(look.name, func(t *testing.T) {
			look.o.Prepare = func(_ string, conn link.Conn) {
				add(t, conn, "memory", "The port is 8080.", "The database is called otter.")
			}
			r := start(t, look.o)
			r.See("The port is 8080.")
			r.Keys("2")
			r.See("things learned")
			choose(r, "otter")
			if look.name == "small" {
				r.Keys("enter")
			}
			r.See("What happened")
			r.Shot("memory-journey-" + look.name)
			r.Keys("e")
			r.See("Change what was learned")
			r.Keys("end", "ctrl+u")
			r.Type("The database is called otter2.")
			r.Keys("ctrl+enter")
			r.Until("the server to hold the new text", func() bool { return slices.Contains(entries(t, r.Conn, "memory"), "The database is called otter2.") })
			r.Gone("Change what was learned")
			r.See("otter2")
			if look.name == "small" && !r.Shows("Forget") {
				r.Keys("enter")
				r.See("Forget")
			}
			r.Keys("x")
			r.See("Forget this note?")
			r.Keys("y")
			r.Until("the server to forget it", func() bool { return slices.Equal(entries(t, r.Conn, "memory"), []string{"The port is 8080."}) })
			r.Keys("3")
			r.See("The notes alone")
			r.Shot("memory-service-" + look.name)
		})
	}
}

func TestServiceNeedsMore(t *testing.T) {
	r := start(t, harness.Options{})
	r.See("No notes")
	r.Keys("3")
	r.See("The notes alone")
	var name, title string
	fields := 0
	for _, s := range state(t, r.Conn).GetServices() {
		if len(s.GetFields()) > 0 && s.GetProgram() == "" {
			name, title, fields = s.GetName(), s.GetTitle(), len(s.GetFields())
			break
		}
	}
	if name == "" {
		t.Skip("This server offers no service with settings and without a program of its own.")
	}
	choose(r, title)
	r.Keys("u")
	r.See("Use " + title)
	r.TabTo("button", "Use it")
	r.Keys("enter")
	r.Until("the server to take the service", func() bool { return state(t, r.Conn).GetService() == name })
	r.Until("the page to say how it stands", func() bool { return r.Shows("Not ready") || r.Shows("In use") })
	t.Logf("%s has %d settings.", name, fields)
	got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: "memory.service"})
	if err != nil || !strings.Contains(got.GetSetting().GetValue(), name) {
		t.Fatalf("The setting is %q, %v.", got.GetSetting().GetValue(), err)
	}
}
