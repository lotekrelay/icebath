package hooks_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"

	"github.com/lotekrelay/matrix/component"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/hooks"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{hooks.Page()}}}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func list(r *harness.Rig) *hooksv1.ListResponse {
	r.T.Helper()
	all, err := hooksv1connect.NewHooksServiceClient(r.Conn).List(background(r.T), &hooksv1.ListRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return all
}

// script writes a program for a hook and returns its path.
func script(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+text+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// choose picks an option of a field with a list by the words that find it.
func choose(r *harness.Rig, field, words string) {
	r.T.Helper()
	r.TabTo("combobox", field)
	r.Keys("space")
	r.Type(words)
	r.Keys("enter")
}

func hook(r *harness.Rig) *hooksv1.Hook {
	r.T.Helper()
	all := list(r).GetHooks()
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

// press presses a key once, as soon as the command it is for can run, and waits until it did what it is for. A command waits while the one
// before it still runs.
func press(r *harness.Rig, key, what string, done func() bool) {
	r.T.Helper()
	r.Until("the command of the key "+key, func() bool {
		return slices.ContainsFunc(r.Commands(), func(k component.Command) bool { return !k.Disabled && slices.Contains(k.Keys, key) })
	})
	r.Keys(key)
	r.Until(what, done)
}

// TestHookFromAddToRemove adds a hook by keyboard, allows it, sees it run for a tool call of a real session, changes it and removes it.
func TestHookFromAddToRemove(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			mark := filepath.Join(t.TempDir(), "ran")
			path := script(t, "seen.sh", "cat > "+mark)
			model := harness.NewModel(t)
			model.On("look around", harness.Say{Tool: "search_files", Args: map[string]any{"pattern": "*.nothing", "target": "files"}}, harness.Say{Text: "Nothing there."})
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, o)
			r.See("No hooks")
			r.Keys("enter")
			r.See("Add a hook")
			r.Type(path)
			choose(r, "Runs", "pre_tool_call")
			r.See("It covers every tool")
			r.TabTo("textbox", "For the tools")
			r.Type("search_.*")
			r.See("It covers one tool")
			r.Shot("hooks-add-" + name)
			r.Keys("enter")
			r.Until("the hook", func() bool { return hook(r) != nil })
			if h := hook(r); h.GetEvent() != "pre_tool_call" || h.GetMatcher() != "search_.*" || !h.GetPending() {
				t.Fatalf("The hook is not what was typed: %v", h)
			}
			r.Gone("Add a hook to")
			r.See("Not allowed")

			r.Keys("y")
			r.See("Let this hook run?")
			r.See("seen.sh")
			r.Shot("hooks-allow-" + name)
			r.Keys("enter") // Enter answers nothing.
			if hook(r).GetAllowed() {
				t.Fatal("Enter allowed the hook.")
			}
			r.Keys("y")
			r.Until("the approval", func() bool { return hook(r).GetAllowed() })
			r.Gone("Let this hook run?")
			r.See("It has not run")

			if _, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(t), &agentv1.SendRequest{Text: "look around"}); err != nil {
				t.Fatal(err)
			}
			r.Until("the hook to run", func() bool { return hook(r).GetLast().GetRuns() == 1 })
			told, err := os.ReadFile(mark)
			if err != nil || !strings.Contains(string(told), "search_files") {
				t.Fatalf("The hook did not get the tool call: %s %v", told, err)
			}
			r.See("Worked")
			r.Shot("hooks-ran-" + name)

			r.Keys("e")
			r.See("Change the hook")
			r.TabTo("textbox", "For the tools")
			r.Keys("end", "ctrl+u")
			r.Type("no_such_tool")
			r.See("It covers none of")
			r.Keys("enter")
			r.Until("the change", func() bool { return hook(r).GetMatcher() == "no_such_tool" })

			r.Gone("Change the hook")
			press(r, "x", "the approval to go", func() bool { return !hook(r).GetAllowed() })
			press(r, "d", "the question", func() bool { return r.Shows("Remove this hook?") })
			r.Keys("y")
			r.Until("the hook to go", func() bool { return hook(r) == nil })
			r.See("No hooks")
		})
	}
}

// add gives the profile a hook that waits to be allowed.
func add(t *testing.T, conn link.Conn, event, command string) {
	t.Helper()
	if _, err := hooksv1connect.NewHooksServiceClient(conn).Add(background(t), &hooksv1.AddRequest{Event: event, Command: command}); err != nil {
		t.Fatal(err)
	}
}

// folder puts a hook folder into the settings folder of the default profile, and waits until the server found it. The server looks for new folders
// every two seconds, and a window that starts to watch in between would not hear of it.
func folder(t *testing.T, dir string, conn link.Conn, name string) {
	t.Helper()
	at := filepath.Join(dir, "profiles", "default", "hooks", name)
	if err := os.MkdirAll(at, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(at, "run.sh"), []byte("#!/bin/sh\necho told the team\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(at, "HOOK.yaml"), []byte("name: Team notifier\ndescription: Tells the team\nevents:\n  - pre_tool_call\n  - post_tool_call\ncommand: ./run.sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for ctx := background(t); ; time.Sleep(100 * time.Millisecond) {
		all, err := hooksv1connect.NewHooksServiceClient(conn).List(ctx, &hooksv1.ListRequest{})
		if err != nil {
			t.Fatal("The server never found the hook folder: ", err)
		}
		if len(all.GetFolders()) > 0 {
			return
		}
	}
}

// TestFailuresShow tests a hook that fails, one that cannot start and one that answers what icebath cannot read, and checks them all.
func TestFailuresShow(t *testing.T) {
	fails, talks := script(t, "fails.sh", "echo I saw it; echo the disk is full >&2; exit 3"), script(t, "talks.sh", "echo not json")
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		add(t, conn, "pre_tool_call", fails)
		add(t, conn, "post_tool_call", "/nowhere/gone.sh")
		add(t, conn, "post_tool_call", talks)
	}})
	r.See("fails.sh")
	r.See("Cannot start")
	pick := func(words string) {
		r.Keys("/")
		r.Keys("end", "ctrl+u")
		r.Type(words)
		r.Keys("enter")
	}
	pick("fails.sh")
	r.Keys("t")
	r.See("It really runs")
	r.TabTo("button", "Run it")
	r.Keys("enter")
	r.See("It ended with exit code 3")
	r.See("the disk is full")
	r.See("I saw it")
	r.Shot("hooks-test-failed-wide")
	r.Keys("esc")
	r.Gone("It really runs")

	press(r, "shift+y", "the question", func() bool { return r.Shows("Let everything that waits run?") })
	for range 6 {
		r.Keys("space")
	}
	r.Keys("y")
	r.Until("everything to be allowed", func() bool { return list(r).GetPending() == 0 })
	r.Gone("Let everything that waits run?")
	r.Keys("shift+c")
	r.See("Hooks checked")
	r.See("problem")
	r.Shot("hooks-checked-wide")
	pick("gone.sh")
	r.See("Can start")
	r.Keys("esc")
}

// TestAllowNamesEverything allows what waits only once all of it was on screen, with the hook folders among it.
func TestAllowNamesEverything(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(dir string, conn link.Conn) {
		for _, name := range []string{"one.sh", "two.sh", "three.sh"} {
			add(t, conn, "pre_tool_call", script(t, name, "exit 0"))
		}
		folder(t, dir, conn, "notifier")
	}})
	r.Until("the folder to be found", func() bool { return list(r).GetPending() == 4 })
	r.See("Team notifier")
	r.See("Webhooks ↗")
	r.Shot("hooks-small")
	press(r, "shift+y", "the question", func() bool { return r.Shows("Let everything that waits run?") })
	r.See("It can be allowed once you saw them.")
	r.Shot("hooks-accept-small")
	r.Keys("y")
	if n := list(r).GetPending(); n != 4 {
		t.Fatalf("The key allowed %d hooks before the person saw all of them.", 4-n)
	}
	seen := r.Text()
	for range 12 {
		r.Keys("space")
		seen += r.Text()
	}
	for _, name := range []string{"one.sh", "two.sh", "three.sh", "Hook folder Team notifier"} {
		if !strings.Contains(seen, name) {
			t.Errorf("What is allowed does not name %s.", name)
		}
	}
	r.Keys("y")
	r.Until("everything to be allowed", func() bool { return list(r).GetPending() == 0 })
	if !list(r).GetFolders()[0].GetAllowed() {
		t.Fatal("The folder is not allowed.")
	}
}

// TestFolder allows, tests and turns off a hook folder, and takes its approval back.
func TestFolder(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(dir string, conn link.Conn) { folder(t, dir, conn, "notifier") }})
	state := func() *hooksv1.Folder { return list(r).GetFolders()[0] }
	r.See("Team notifier")
	r.Keys("y")
	r.See("Let this hook run?")
	r.Keys("y")
	r.Until("the approval", func() bool { return state().GetAllowed() })
	r.Gone("Let this hook run?")
	r.Keys("t")
	r.See("It really runs")
	r.Keys("ctrl+r") // The key works from the field that has the keyboard.
	r.See("It ended with exit code 0")
	r.See("told the team")
	r.Shot("hooks-folder-wide")
	r.Keys("esc")
	r.Gone("It really runs")
	press(r, "o", "the folder to be off", func() bool { return state().GetOff() })
	r.See("Turn on")
	press(r, "o", "the folder to be on", func() bool { return !state().GetOff() })
	r.See("Turn off")
	press(r, "x", "the approval to go", func() bool { return !state().GetAllowed() })
}

// TestWebhook sends a test to a webhook that answers and to one that does not, and removes it.
func TestWebhook(t *testing.T) {
	var refuse atomic.Bool
	var got atomic.Int32
	post := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		got.Add(1)
		if refuse.Load() {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(post.Close)
	r := start(t, harness.Options{Light: true, Prepare: func(_ string, conn link.Conn) {
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "web.allow_private_urls", Value: "true", Consented: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := hooksv1connect.NewHooksServiceClient(conn).AddWebhook(background(t), &hooksv1.AddWebhookRequest{Url: post.URL, Name: "Audit", Events: []string{"post_tool_call"}}); err != nil {
			t.Fatal(err)
		}
	}})
	r.See("Audit")
	r.Keys("t")
	r.See("This sends a real request")
	r.TabTo("button", "Run it")
	r.Keys("enter")
	r.See("HTTP 200")
	refuse.Store(true)
	r.Keys("enter")
	r.See("HTTP 502")
	r.Shot("hooks-webhook-light")
	if got.Load() < 2 {
		t.Fatalf("The webhook got %d requests.", got.Load())
	}
	r.Keys("esc")
	r.Gone("This sends a real request")
	press(r, "d", "the question", func() bool { return r.Shows("Remove this webhook?") })
	r.Keys("y")
	r.Until("the webhook to go", func() bool { return len(list(r).GetWebhooks()) == 0 })
}

// TestRelay shows NeMo Relay and asks before turning it on. Turning it on downloads its runtime from the internet, which no test reaches, so the
// switch ends in the server's failure.
func TestRelay(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			r.See("No hooks")
			r.Keys("2")
			r.See("What it can do")
			r.Shot("hooks-relay-" + name)
			press(r, "o", "the question", func() bool { return r.Shows("Turn NeMo Relay on?") })
			r.Shot("hooks-relay-ask-" + name)
			r.Keys("y")
			r.Until("the switch to end", func() bool { return strings.Contains(r.Text(), "✕") && !r.Shows("Working") })
			r.Gone("Installing") // The page follows the server back to where it was.
			r.Shot("hooks-relay-failed-" + name)
		})
	}
}
