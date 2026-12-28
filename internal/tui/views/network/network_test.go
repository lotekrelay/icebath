package network

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the most recently opened page, like the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide  = style.Size{W: 100, H: 30}
	small = style.Size{W: 80, H: 24}
)

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen. It advances the view's clock while it waits.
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

// press waits until the toasts are gone, then clicks the last button with a label. If a dialog is open, that is the dialog's button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	button := found[len(found)-1]
	button.ScrollIntoView(style.AlignAuto)
	w.Advance(time.Second)
	w.Click(button)
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types a text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// set saves a setting without using the view.
func set(t *testing.T, env *kit.Env, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(context.Background(), &configv1.SetRequest{Key: key, Value: value}); err != nil {
		t.Fatal(err)
	}
}

func TestRelay(t *testing.T) {
	env := kittest.Start(t, Views()...)
	// The relay listens on a free port on this computer.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	set(t, env, "relay.address", address)

	w := open(t, env, "relay", "", wide)
	w.see("The relay is off")
	w.see("No application has a key yet")
	w.print()

	// The new client's key shows only once.
	w.Press("a")
	w.see("up to 40 letters")
	w.write("Name", "notes app")
	w.press("Add")
	w.see("Invalid client name")
	w.write("Name", "")
	w.Press("end")
	for range len(" app") {
		w.Press("backspace")
	}
	w.press("Add")
	w.see("icebath-relay-")
	w.see("The relay is off. The key works once")
	w.print()
	w.press("Close")
	w.see("No limit")
	w.print()

	// Set the client's limit, then make a new key.
	w.Press("e")
	w.see("How many requests")
	w.print()
	w.Press("end")
	w.Press("backspace")
	w.Type("30")
	w.press("Save")
	w.see("30 a minute")
	w.press("New key")
	w.see("Make a new key for notes?")
	w.Press("y")
	w.see("icebath-relay-")
	w.press("Close")
	w.gone("icebath-relay-")

	// The relay turns on only after the notice.
	w.press("Turn the relay on")
	w.see("You are responsible for all")
	w.print()
	w.Press("y")
	w.see("The relay listens at http://" + address)
	w.tab("Details")
	w.see("Reachable from")
	w.print()

	// The client's page shows its usage and can remove the client.
	w.tab("Clients")
	w.see("notes")
	openClient(env, "NOTES")
	w.see("Refused requests")
	w.print()
	w.press("Remove")
	w.see("Remove notes?")
	w.Press("y")
	w.see("No application has a key yet")
	w.press("Turn the relay off")
	w.see("Turn the relay off?")
	w.Press("y")
	w.see("The relay is off")
}

func TestRelayProviders(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	w := open(t, env, "relay", "models", wide)
	w.see("Copy the name")
	w.print()
	w.tab("Providers")
	w.see("Stop offering")
	w.print()
	w.press("Stop offering")
	w.see("This is the only provider")
	set(t, env, "relay.providers", "[other]")
	w.see("Offer to applications")
	w.press("Offer to applications")
	w.see("Stop offering")

	// The new client's form starts with the command's values.
	env.Open("relay", "add editor limit 12")
	w.see("The providers the client may use")
	w.print()
	w.press("Add")
	w.see("icebath-relay-")
	w.press("Close")
	w.see("12 a minute")
}

func TestNemoRelay(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "nemorelay", "", wide)
	w.see("third-party code")
	w.see("Since icebath started")
	w.print()

	// Turning it on asks first. The test answers no, because yes would install the runtime.
	w.Press("o")
	w.see("installs its runtime first")
	w.print()
	w.Press("n")
	w.gone("installs its runtime first")
	if tasks := w.Find(utility.Query{Role: "button", Label: "Keep running in the background"}); len(tasks) > 0 {
		t.Fatal("NeMo Relay was turned on without confirmation")
	}

	// A plugin can be disabled and enabled again.
	w.tab("Plugins")
	w.see("There are no plugins yet")
	w.Press("a")
	w.see("Enter a component kind")
	w.write("Plugin", "redactor")
	w.press("Disable")
	w.see("Disabled for this profile")
	w.print()
	w.press("Enable")
	w.see("Enable redactor?")
	w.Press("y")
	w.see("There are no plugins yet")

	// The server cannot check the file without the runtime, and the view shows the server's explanation.
	w.Press("e")
	w.see("There is no plugins file yet")
	w.Type("version = 1")
	w.see("You have unsaved changes")
	w.Press("ctrl+t")
	w.see("Enable it with /nemorelay on")
	w.print()
	w.Press("ctrl+s")
	w.see("You have unsaved changes")

	env.Open("nemorelay", "activity")
	w.see("Nothing has failed")
	w.print()
}

// TestNemoWords shows a running runtime's messages without downloading the runtime.
func TestNemoWords(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := kittest.Mount(t, env, column(
		nemoStanding(&nemorelayv1.Standing{Headline: "On", Why: "A plugin is slow.", RestartNeeded: true, RestartSaid: "Restart to apply the changes."}),
		findings(&nemorelayv1.PluginsResponse{Message: "The file has a problem.", Diagnostics: []*nemorelayv1.Diagnostic{
			{Level: "error", Message: "The level is unknown.", Component: "redactor", Field: "level"},
		}}),
		pluginDetail(&nemorelayv1.Plugin{Name: "redactor", Kind: "redactor", State: "kept_off", KeptOff: true, KeptBy: []string{"redactor", "mask"}}),
	), wide)
	for _, want := range []string{"NeMo Relay: On. A plugin is slow.", "Restart to apply", "redactor.level: The level is unknown.", "includes redactor, mask"} {
		h.ExpectText(want)
	}
}

// far is a fake remote icebath server with its capabilities and one run. The test changes the run's status.
type far struct {
	mu             sync.Mutex
	status, output string
	moved          chan struct{}
}

func (f *far) set(status, output string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.output = status, output
	close(f.moved)
	f.moved = make(chan struct{})
}

func (f *far) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/runs/run_1/stop" {
		f.set("cancelled", "")
	}
	f.mu.Lock()
	status, output, moved := f.status, f.output, f.moved
	f.mu.Unlock()
	switch r.URL.Path {
	case "/v1/capabilities":
		if r.Header.Get("Authorization") != "Bearer the-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"version": "9.9.9", "profile": "coder", "endpoints": map[string]any{}})
	case "/v1/runs":
		json.NewEncoder(w).Encode(map[string]any{"run_id": "run_1", "status": "queued"})
	case "/v1/runs/run_1", "/v1/runs/run_1/stop":
		json.NewEncoder(w).Encode(map[string]any{"run_id": "run_1", "status": status, "session_id": "s1", "output": output})
	case "/v1/runs/run_1/events":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, ": open\n\n")
		w.(http.Flusher).Flush()
		for seq := 1; status == "queued" || status == "running"; seq++ {
			select {
			case <-r.Context().Done():
				return
			case <-moved:
			}
			fmt.Fprintf(w, "id: %d\ndata: {}\n\n", seq)
			w.(http.Flusher).Flush()
			f.mu.Lock()
			status, moved = f.status, f.moved
			f.mu.Unlock()
		}
	default:
		http.NotFound(w, r)
	}
}

func TestPeers(t *testing.T) {
	remote := &far{status: "queued", moved: make(chan struct{})}
	server := httptest.NewServer(remote)
	t.Cleanup(server.Close)
	env := kittest.Start(t, Views()...)
	w := open(t, env, "peers", "", wide)
	w.see("There are no peers yet")
	w.print()

	// The new peer has no key at first. Editing the peer adds the key.
	w.Press("a")
	w.see("Empty means the peer decides")
	w.print()
	w.write("Name", "spark")
	w.write("Address", server.URL)
	w.press("Add")
	w.see("Missing")
	w.Press("e")
	w.see("Edit spark")
	w.write("API key", "the-key")
	w.press("Save")
	w.see("Saved")
	w.print()

	// The peer's page checks the peer.
	w.press("Check")
	w.see("9.9.9")
	w.print()

	// The run's page follows the run until it ends.
	w.press("Run a prompt")
	w.see("The task for the peer's agent")
	w.print()
	w.write("Prompt", "Summarize the logs.")
	w.press("Run")
	w.see("Waiting")
	remote.set("running", "")
	w.see("Running")
	remote.set("completed", "All **quiet**.")
	w.see("All quiet.")
	w.print()
	w.press("Continue its session")
	w.see("An existing session's ID")
	w.press("Cancel")

	// The table can forget a run, and a run in progress can be stopped.
	env.Open("peers", "runs spark")
	w.see("The runs on spark")
	w.see("Completed")
	w.print()
	w.press("Forget")
	w.see("Forget this run?")
	w.Press("y")
	w.see("There are no runs yet")
	remote.set("queued", "")
	env.Open("peers", "run spark Count the files.")
	w.see("Count the files.")
	w.press("Run")
	w.see("Stop the run")
	w.press("Stop the run")
	w.see("Stop the run on spark?")
	w.Press("y")
	w.see("Stopped")

	// Look up a run that was not started from here.
	env.Open("peers", "runs")
	w.see("Look up a run")
	w.press("Look up a run")
	w.see("The run's ID on the peer")
	w.write("Run", "run_7")
	w.press("Look up")
	w.see("spark refused the request")
	w.press("Cancel")

	env.Open("peers", "")
	w.see("Server settings")
	w.press("Remove")
	w.see("Remove spark?")
	w.Press("y")
	w.see("There are no peers yet")
}

// TestSmall shows the views in a small terminal, where the bottom of each form must still be reachable.
func TestSmall(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "peers", "add spark http://127.0.0.1:1 --note Tests", small)
	w.see("Empty means the peer decides")
	w.print()
	w.press("Add")
	w.see("Missing")
	w.print()
	env.Open("relay", "")
	w.see("The relay is off")
	w.print()
	env.Open("nemorelay", "plugins")
	w.see("There are no plugins yet")
	w.print()
}

func TestArguments(t *testing.T) {
	for arg, want := range map[string]relayPlace{
		"":                          {tab: tabClients},
		"models":                    {tab: tabModels},
		"on confirm":                {tab: tabClients},
		"Notes":                     {tab: tabClients, client: "Notes"},
		"renew Notes":               {tab: tabClients, client: "Notes", open: "page"},
		"limit Notes 5":             {tab: tabClients, client: "Notes", open: "edit"},
		"add editor openai limit 5": {tab: tabClients, open: "add", draft: clientDraft{name: "editor", providers: []string{"openai"}, limit: 5}},
	} {
		got := parseRelay(arg)
		if len(got.draft.providers) == 0 {
			got.draft.providers = nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("/relay %s opens %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]nemoPlace{
		"":              {tab: tabStatus},
		"log 20":        {tab: tabStatus, log: true},
		"keep redactor": {tab: tabPlugins, plugin: "redactor"},
		"redactor":      {tab: tabPlugins, plugin: "redactor"},
	} {
		if got := parseNemo(arg); got != want {
			t.Errorf("/nemorelay %s opens %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]peersPlace{
		"list":                          {tab: tabPeers},
		"spark":                         {tab: tabPeers, target: "spark"},
		"check spark/coder":             {tab: tabPeers, target: "spark/coder", open: "peer"},
		"runs spark":                    {tab: tabRuns, target: "spark"},
		"status spark run_1":            {tab: tabRuns, target: "spark", open: "run", text: "run_1"},
		"run --session s1 spark Do it.": {tab: tabPeers, target: "spark", open: "prompt", text: "Do it."},
	} {
		got := parsePeers(arg)
		got.flags = nil
		if !reflect.DeepEqual(got, want) {
			t.Errorf("/peers %s opens %+v, want %+v", arg, got, want)
		}
	}
}
