package install

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the last opened page and keeps the pages below it, like the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, p.Node).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, all...)
})

// settings is a stand-in for the settings view, which is in another package.
var settings = kit.View{ID: kit.SettingsView, Title: "Settings", Render: func(arg string) element.Node {
	return component.Text("Settings for " + arg)
}}

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// client returns a client for a new server. The server writes only to the test's folders and cannot reach the network.
func client(t *testing.T) *kit.Env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for name, folder := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "APPDATA": "config",
	} {
		t.Setenv(name, filepath.Join(home, folder))
	}
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		t.Setenv(name, "http://127.0.0.1:9")
	}
	return kittest.Start(t, append(Views(), settings)...)
}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, id, arg string, size style.Size) window {
	t.Helper()
	env.Home()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %q", id)
	}
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen, and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is no longer on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 800 {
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

// press clicks the last button with the given label. If a dialog is open, that is the dialog's button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// asks verifies that a key opens a question with the given words before it does anything, and then answers no.
func (w window) asks(key, words string) {
	w.t.Helper()
	w.Press(key)
	w.see(words)
	w.Press("n")
	w.gone(words)
}

var wide, narrow = style.Size{W: 110, H: 34}, style.Size{W: 80, H: 24}

func TestService(t *testing.T) {
	env := client(t)
	w := open(t, env, serviceID, "", wide)
	w.see("No background service is installed")
	w.print()

	w.Press("i")
	w.see("Start it right away")
	w.see("Start it only when asked")
	w.print()
	w.press("Cancel")
	w.gone("Start it right away")
	w.asks("x", "Stop the background service?")
	w.asks("t", "Restart the background service?")
	w.asks("d", "remove its definition?")

	w.tab("Server")
	w.see("Connected server")
	w.print()
}

func TestTickets(t *testing.T) {
	env := client(t)
	w := open(t, env, serviceID, "tickets", narrow)
	w.see("native-http")
	w.see("30 seconds")
	w.print()
	w.Press("m")
	w.see("The ticket works only for this profile")
	w.press("Make ticket")
	// This program's private server does not have a port, so it returns an explanation instead of a ticket.
	w.gone("Working")
	w.print()
}

func TestServices(t *testing.T) {
	env := client(t)
	w := open(t, env, servicesID, "", wide)
	w.see("Every service")
	w.see("Programs on PATH")
	w.print()

	w = open(t, env, servicesID, "restart programs", narrow)
	w.see("Programs on PATH")
	w.asks("t", "Restart Programs on PATH?")
	w.print()

	// The test stops a service on its own server and starts it again.
	w.Press("x")
	w.see("Stop Programs on PATH?")
	w.Press("y")
	w.see("Stopped")
	w.Press("enter")
	w.see("Someone stopped it")
	w.print()
	w.Press("s")
	w.see("It should run")
}

func TestWait(t *testing.T) {
	env := client(t)
	w := open(t, env, servicesID, "wait up programs for 10s", wide)
	w.see("One service is enough")
	w.print()
	w.press("Wait")
	w.see("The services have reached this state")
	w.print()
}

func TestUpdate(t *testing.T) {
	env := client(t)
	w := open(t, env, updateID, "", wide)
	w.see("No one has checked for updates yet")
	w.see("This build")
	w.print()
	w.asks("f", "Finish the remaining work from an earlier update?")
	w.Press("t")
	w.see("When it is idle")
	w.Press("enter")
	w.see("Restart the server once its")
	w.print()
	w.Press("n")
	w.gone("Restart the server once its")

	w.tab("Channels")
	w.see("The latest stable release")
	w.print()
	w.tab("History")
	w.see("icebath has not been updated yet")
	w.Press("i")
	w.see("The start of the ID is enough")
	w.Type("abc")
	w.Press("enter")
	w.see("Update abc not found")
	w.press("Cancel")
	w.tab("Processes")
	w.see("Every icebath process")
	w.asks("t", "Restart every server that")
	w.print()
}

func TestPlan(t *testing.T) {
	env := client(t)
	w := open(t, env, updateID, "plan --channel main --no-restart", wide)
	w.see("Install now")
	w.gone("Loading")
	w.print()
	w.Press("o")
	w.see("Update options")
	w.see("Leave the servers running")
	w.print()
}

func TestParseUpdate(t *testing.T) {
	for arg, want := range map[string]updateStart{
		"":                       {tab: tabStatus},
		"check":                  {tab: tabStatus},
		"plan":                   {tab: tabPlan},
		"channel canary":         {tab: tabChannels, channel: "canary"},
		"show abc":               {tab: tabHistory, receipt: "abc"},
		"fleet":                  {tab: tabProcesses},
		"--channel main --force": {tab: tabPlan, options: &updatev1.Options{Channel: "main", Force: true}},
		"--branch=x --no-backup": {tab: tabPlan, options: &updatev1.Options{Branch: "x", Backup: "off"}},
	} {
		got := parseUpdate(arg)
		if got.tab != want.tab || got.channel != want.channel || got.receipt != want.receipt || got.options.String() != options(want) {
			t.Errorf("parseUpdate(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

// options returns the expected update options as text.
func options(start updateStart) string {
	if start.options == nil {
		return (&updatev1.Options{}).String()
	}
	return start.options.String()
}

func TestUninstall(t *testing.T) {
	env := client(t)
	w := open(t, env, uninstallID, "", wide)
	w.see("Summary")
	w.see("Program only")
	w.print()

	w.Press("m")
	w.see("Data only")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("All profiles and their shared data")
	w.print()
	w.Press("p")
	w.see("Profiles to remove")
	w.print()
	w.press("Cancel")
	w.gone("Profiles to remove")

	// A wrong word does not remove anything.
	w.Press("u")
	w.see("This stops and removes what the plan lists")
	w.Type("wrong")
	w.Press("enter")
	w.see("Nothing was removed")
	w.print()
}

func TestSetup(t *testing.T) {
	env := client(t)
	w := open(t, env, setupID, "", wide)
	w.see("Choose how to set up")
	w.see("Language")
	w.print()

	// A mode starts the run and opens the first step.
	w.Press("m")
	w.see("Review every setup step")
	w.Press("down")
	w.Press("enter")
	w.see("Set up in")
	w.print()

	// The step counts as reviewed when the user returns from its settings.
	w.Press("o")
	w.see("Settings for")
	w.Act(func() { env.Back() })
	w.see("Next step")
	standing := func(id string) setupv1.StepState {
		plan, err := setupv1connect.NewSetupServiceClient(env.Conn()).Plan(context.Background(), &setupv1.PlanRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range plan.GetSteps() {
			if st.GetId() == id {
				return st.GetState()
			}
		}
		return setupv1.StepState_STEP_STATE_UNSPECIFIED
	}
	w.Press("n")
	w.see("the agent cannot reply without it")
	w.Press("k")
	w.see("Skipped")
	if got := standing("model"); got != setupv1.StepState_STEP_STATE_SKIPPED {
		t.Errorf("the step model is %v after it was skipped", got)
	}
	w.print()
	w.Press("u")
	w.gone("Skipped")

	w.Act(func() { env.Back() })
	w.see("Setup was started")
	w.print()
	w.asks("z", "The settings file is copied first")
	w.asks("g", "Start setup over?")
	w.Press("e")
	w.see("skip all remaining steps")
	w.Press("y")
	w.see("Setup was completed")
	w.print()
}

func TestBlankSlate(t *testing.T) {
	env := client(t)
	w := open(t, env, setupID, "blank", narrow)
	w.see("Will change")
	w.print()
	w.Press("t")
	w.see("in its settings")
	w.Press("y")
	w.gone("Will change")
	w.see("No change")
	w.print()
}

func TestSetupStep(t *testing.T) {
	env := client(t)
	w := open(t, env, setupID, "background", narrow)
	w.see("The server's computer")
	w.print()
	w.Press("o")
	w.see("No background service is installed")
}

func TestSetupNarrow(t *testing.T) {
	env := client(t)
	w := open(t, env, setupID, "", narrow)
	w.see("Choose how to set up")
	w.see("Model")
	w.print()
}

// TestReports verifies how the views show answers that a test server does not return.
func TestReports(t *testing.T) {
	env := client(t)
	at := timestamppb.New(time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC))
	for name, show := range map[string]struct {
		node element.Node
		want []string
	}{
		"service": {serviceReport(&installv1.ReportResponse{Here: true, Notes: []string{"Turn on lingering."}, Unit: &installv1.Unit{
			Kind: "systemd", Said: "the systemd user unit icebath.service", State: "running", Enabled: true, Owned: true, Stale: true,
		}}), []string{"The systemd user unit icebath.service: running.", "Automatically at sign-in", "Outdated", "Turn on lingering."}},
		"elsewhere": {serviceReport(&installv1.ReportResponse{Unavailable: "This computer has no service manager.", ManagedBy: "NixOS"}),
			[]string{"This computer has no service manager.", "NixOS manages icebath", "not about yours"}},
		"receipt": {receiptDetails(&updatev1.Receipt{
			Id: "abc", By: "service", Outcome: "partial", Started: at, From: &updatev1.Build{Shown: "1.0.0"}, To: &updatev1.Build{Shown: "1.1.0"},
			Steps:     []*updatev1.Step{{Name: "swap", Ok: true, Detail: "Replaced the program."}},
			Followups: []*updatev1.Followup{{Step: "restart", Reason: "The server still runs 1.0.0.", Retry: "Restart it."}},
			Processes: []*updatev1.Process{{Pid: 42, Purpose: "server", Want: "end", Outcome: "It restarted."}},
		}), []string{"Partly done", "From 1.0.0 to 1.1.0.", "The automatic update", "Replaced the program.", "Restart it.", "Server 42"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := window{Harness: kittest.Mount(t, env, show.node, wide), t: t, env: env}
			for _, want := range show.want {
				w.see(want)
			}
			w.print()
		})
	}
}

// TestAsked verifies that a background task's question gets exactly one answer, and that closing the dialog answers no.
func TestAsked(t *testing.T) {
	env := client(t)
	w := open(t, env, uninstallID, "", wide)
	for key, want := range map[string]bool{"y": true, "n": false, "esc": false} {
		answers := make(chan bool, 2)
		w.Act(func() { asked(env, questionOf("Update", "Go back to 1.0.0?"), func(yes bool) { answers <- yes }) })
		w.see("Go back to 1.0.0?")
		w.Press(key)
		w.gone("Go back to 1.0.0?")
		if len(answers) != 1 {
			t.Fatalf("the question got %d answers for %s, want one", len(answers), key)
		}
		if got := <-answers; got != want {
			t.Errorf("the question was answered %v for %s", got, key)
		}
	}
}

func TestViews(t *testing.T) {
	for _, v := range Views() {
		if v.Title == "" || v.About == "" || strings.HasSuffix(v.About, ".") || v.Group != kit.T("System") {
			t.Errorf("the view %q is described as %+v", v.ID, v)
		}
	}
}
