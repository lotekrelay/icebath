package hooks

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the most recently opened page, the same way the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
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

var wide = style.Size{W: 100, H: 30}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Home()
	if !env.Open(view, arg) {
		t.Fatalf("there is no view %s", view)
	}
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen while the view's clock advances.
func (w window) see(want string) { w.t.Helper(); w.until(want, true) }

// gone waits until a text is not on the screen.
func (w window) gone(want string) { w.t.Helper(); w.until(want, false) }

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
func (w window) print() { w.t.Helper(); w.t.Log("\n" + w.Screen().String()) }

// last scrolls to the last element with a role and a label and returns it. If a dialog is open, that is the dialog's element.
func (w window) last(role, label string) *element.Host {
	w.t.Helper()
	found := w.Find(utility.Query{Role: role, Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no %s %q\n%s", role, label, w.Screen().String())
	}
	host := found[len(found)-1]
	w.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	return host
}

// press clicks a button. It first waits until the toasts close, because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.last("button", label))
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.last("tab", label))
}

// flip changes a switch.
func (w window) flip(label string) { w.t.Helper(); w.Click(w.last("switch", label)) }

// write types text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	w.Click(w.last("textbox", label))
	w.Type(text)
}

// script writes a program that answers a hook, and returns its path.
func script(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncat >/dev/null\n"+text+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// listing returns the server's hooks.
func listing(t *testing.T, env *kit.Env) *hooksv1.ListResponse {
	t.Helper()
	r, err := desk{env: env}.hooks().List(context.Background(), &hooksv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHook(t *testing.T) {
	env := kittest.Start(t, Views()...)
	command := script(t, `echo '{}'`)
	w := open(t, env, "hooks", "", wide)
	w.see("There are no shell hooks")
	w.print()

	// A new hook on a tool event waits until it is allowed.
	w.Press("esc")
	w.tab("Hooks")
	w.Press("a")
	w.see("The command runs when this event happens")
	w.Unmount()
	w = open(t, env, "hooks", "add pre_tool_call", wide)
	w.see("Before tool call")
	w.write("Command", command)
	w.write("Tools", "terminal|web_.*")
	w.see("It matches")
	w.print()
	w.Press("ctrl+s")
	w.see("it waits until you allow it")
	w.print()

	w.Press("w")
	w.see("Allow this command to run")
	w.Press("y")
	w.see("Revoke")
	w.gone("it waits until you allow it")

	// Test and check it.
	w.press("Test")
	w.see("Change the sample")
	w.print()
	w.press("Run the test")
	w.see("It succeeded.")
	w.print()
	w.Press("esc")
	w.gone("It succeeded.")
	w.press("Check")
	w.see("No problems")
	w.print()
	w.Press("esc")
	w.gone("No problems")

	// Change it: more time, and block when it fails.
	w.press("Edit")
	w.see("Block when it fails")
	w.flip("Block when it fails")
	w.write("Time limit", "0")
	w.Press("ctrl+s")
	w.see("timeout must be between")
	w.print()
	w.Click(w.last("textbox", "Time limit"))
	w.Press("backspace")
	w.Press("backspace")
	w.Press("ctrl+s")
	w.see("The tool call is blocked")
	if h := listing(t, env).GetHooks()[0]; !h.GetFailClosed() || h.GetTimeout() != 6 || !h.GetAllowed() {
		t.Fatalf("the hook was saved as %v", h)
	}

	w.press("Revoke")
	w.see("On every event")
	w.Press("enter")
	w.see("it waits until you allow it")
	w.press("Remove")
	w.see("Remove this hook")
	w.Press("y")
	w.see("There are no shell hooks")
}

func TestHookTable(t *testing.T) {
	env := kittest.Start(t, Views()...)
	client := desk{env: env}.hooks()
	for event, text := range map[string]string{"on_session_start": "exit 3", "pre_tool_call": "exit 0"} {
		if _, err := client.Add(context.Background(), &hooksv1.AddRequest{Event: event, Command: script(t, text)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, size := range []style.Size{wide, {W: 80, H: 24}} {
		w := open(t, env, "hooks", "list", size)
		w.see("2 hooks and hook folders wait")
		w.print()
		w.Unmount()
	}
	w := open(t, env, "hooks", "", wide)
	w.see("2 hooks and hook folders wait")
	w.Press("p")
	w.see("Allow every hook")
	w.Press("y")
	w.gone("2 hooks and hook folders wait")
	w.tab("Check")
	w.see("runs each allowed hook once")
	w.Press("c")
	w.see("Its run failed")
	w.print()
	w.tab("Events")
	w.see("Possible answers")
	w.print()
	w.tab("Tool patterns")
	w.write("Tools", "write_file")
	w.see("It matches 1 tool")
	w.print()
	w.press("Choose")
	w.see("Match every tool")
	w.Press("tab")
	w.Type("read_file")
	w.gone("Match every tool")
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.see("It matches 2 tools: Write and ")
}

func TestHookProfile(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "hooks", "@default event pre_tool_call", wide)
	w.see("Hooks in the profile default.")
	w.see("Before tool call")
	w.Unmount()
	w = open(t, env, "webhooks", "@default", wide)
	w.see("Incoming webhooks in the profile default.")
	w.Unmount()
	w = open(t, env, "hooks", "@nobody", wide)
	w.see("This could not be loaded")
	w.print()
}

func TestHookEvents(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "hooks", "event on_session_start", wide)
	w.see("on_session_start")
	w.press("New hook here")
	w.see("The command runs when this event happens")
	w.write("Command", script(t, "echo hello"))
	w.flip("Allow it")
	w.Press("ctrl+s")
	w.see("It has not run yet")
	w.Unmount()
	if h := listing(t, env).GetHooks()[0]; h.GetEvent() != "on_session_start" || !h.GetAllowed() {
		t.Fatalf("the hook was saved as %v", h)
	}
	w = open(t, env, "hooks", "event on_session_start", wide)
	w.see("Test its hooks")
	w.press("Test its hooks")
	w.see("Change the sample")
	w.press("Run the test")
	w.see("hello")
	w.print()
}

func TestHookFolder(t *testing.T) {
	env := kittest.Start(t, Views()...)
	root := listing(t, env).GetRoots()[0]
	folder := filepath.Join(root, "notify")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"HOOK.yaml": "name: Notifier\ndescription: Tells the team\nevents:\n  - on_session_start\n  - pre_tool_call\ncommand: ./notify.sh\n",
		"notify.sh": "#!/bin/sh\ncat >/dev/null\necho told\n",
	} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The server scans the folders at most every two seconds.
	time.Sleep(2100 * time.Millisecond)
	w := open(t, env, "hooks", "folder notify", wide)
	w.see("Notifier")
	w.print()
	w.Press("w")
	w.see("Allow the hook folder")
	w.Press("y")
	w.see("Revoke")
	w.press("Test")
	w.see("Which event should the test use")
	w.Press("enter")
	w.see("told")
	w.print()
	w.Press("esc")
	w.gone("told")
	w.press("Turn off")
	w.see("Turn on")
	w.press("Turn on")
	w.see("Turn off")
	w.press("Revoke")
	w.see("Revoke the approval for")
	w.Press("y")
	w.see("Not allowed")
	w.Click(w.Find(utility.Query{Role: "row", Text: "Notifier"})[0])
	w.Press("enter")
	w.see("Tells the team")
	w.print()
}

func TestPost(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "hooks", "webhook", wide)
	w.see("There are no outgoing webhooks")
	w.press("New webhook")
	w.see("icebath posts the events to this address")
	w.write("Address", "https://hooks.example.com/in")
	w.write("Name", "Team")
	w.Click(w.last("option", "Before tool call"))
	w.see("Tool names joined")
	w.print()
	w.Press("ctrl+s")
	w.see("Settings key")
	w.print()

	// A secret signs its posts after this edit.
	w.press("Edit")
	w.see("icebath posts the events to this address")
	w.write("Name", " two")
	w.Click(w.last("combobox", "Signature"))
	w.see("With a new secret")
	w.Press("down")
	w.Press("enter")
	w.write("Secret", "hush")
	w.print()
	w.Press("ctrl+s")
	w.see("Yes, with its secret.")
	w.see("Team two")
	w.press("Remove")
	w.see("Remove the webhook")
	w.Press("y")
	w.see("There are no outgoing webhooks")
}

// TestPostSent checks the server's answer when a sample cannot be sent.
func TestPostSent(t *testing.T) {
	env := kittest.Start(t, Views()...)
	client := desk{env: env}.hooks()
	if _, err := client.AddWebhook(context.Background(), &hooksv1.AddWebhookRequest{
		Url: "https://hooks.example.com/in", Events: []string{"on_session_start"}, SecretEnv: "HOOKS_TEST_NOT_SET",
	}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "hooks", "webhook test https://hooks.example.com/in", wide)
	w.see("Paused")
	w.press("Test")
	w.see("HOOKS_TEST_NOT_SET")
	w.print()
}

// TestEdits checks that a hook change is split into calls that the server accepts.
func TestEdits(t *testing.T) {
	call := &hooksv1.Point{Name: "pre_tool_call", Tool: true, Blocking: true}
	start := &hooksv1.Point{Name: "on_session_start"}
	was := hookDraft{Event: call.Name, Command: "a", Matcher: "terminal", Timeout: "60", Block: true}
	if same, err := was.edits(was, call, call); err != nil || len(same) != 0 {
		t.Fatalf("edits without a change = %v, %v", same, err)
	}
	moved := was
	moved.Event = start.Name
	got, err := moved.edits(was, call, start)
	if err != nil || len(got) != 1 || !slices.Equal(got[0].Fields, []string{"matcher", "fail_closed"}) || got[0].EventTo != start.Name ||
		got[0].Matcher != "" || got[0].FailClosed {
		t.Fatalf("edits for a move away from tools = %v, %v", got, err)
	}
	was = hookDraft{Event: start.Name, Command: "a", Timeout: "60"}
	moved = hookDraft{Event: call.Name, Command: "b", Matcher: "terminal", Timeout: "", Block: true}
	got, err = moved.edits(was, start, call)
	if err != nil || len(got) != 2 || !slices.Equal(got[0].Fields, []string{"command", "timeout"}) || got[0].EventTo != call.Name ||
		got[1].Event != call.Name || got[1].Command != "b" || !slices.Equal(got[1].Fields, []string{"matcher", "fail_closed"}) {
		t.Fatalf("edits for a move to tools = %v, %v", got, err)
	}
}

// TestPostEdit checks that choosing one way to sign removes the other.
func TestPostEdit(t *testing.T) {
	was := draftOfPost(&hooksv1.Webhook{Url: "https://a", Events: []string{"x"}, Signed: true, Timeout: 10})
	if got, err := was.edit(was, false); err != nil || len(got.GetFields()) != 0 {
		t.Fatalf("edit without a change = %v, %v", got, err)
	}
	now := was
	now.Sign, now.Variable = signVariable, "KEY"
	if got, err := now.edit(was, false); err != nil || !slices.Equal(got.GetFields(), []string{"secret_env", "secret"}) || got.GetSecret() != "" {
		t.Fatalf("edit to a variable = %v, %v", got, err)
	}
	now.Sign, now.Secret = signSecret, ""
	if _, err := now.edit(was, false); err == nil {
		t.Fatal("a webhook was saved without the secret that signs it")
	}
}

func TestParseHooks(t *testing.T) {
	for arg, want := range map[string]hookPlace{
		"":                             {Tab: tabHooks},
		"status":                       {Tab: tabHooks},
		"event pre_tool_call":          {Tab: tabEvents, Name: "pre_tool_call"},
		"check pre_tool_call ./a.sh b": {Tab: tabCheck, Name: "pre_tool_call", Command: "./a.sh b"},
		"folders status":               {Tab: tabFolders},
		"edit pre_tool_call \"./a b\"": {Tab: tabHooks, Event: "pre_tool_call", Command: "./a b", Mode: modeEdit},
		"webhook test team":            {Tab: tabPosts, Name: "team"},
		"auto-accept status":           {Tab: tabHooks},
	} {
		if got := parseHooks(arg); got != want {
			t.Errorf("parseHooks(%q) = %+v, want %+v", arg, got, want)
		}
	}
	if profile, rest := profileOf("@work events"); profile != "work" || rest != "events" {
		t.Errorf("profileOf = %q, %q", profile, rest)
	}
}
