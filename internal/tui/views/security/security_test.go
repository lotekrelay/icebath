package security

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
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

// pages shows the top page and keeps the pages below it hidden, like the program's shell.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return element.Fragment(all...)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var wide, small = style.Size{W: 100, H: 30}, style.Size{W: 80, H: 24}

// start starts a new server and returns an Env for it. It removes the developer's keys from the environment first, because testing an
// export or setting up the key proxy would use the network if a key were set.
func start(t *testing.T) *kit.Env {
	t.Helper()
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		if strings.HasSuffix(name, "_KEY") || strings.HasSuffix(name, "_TOKEN") || strings.HasPrefix(name, "LANGFUSE_") ||
			strings.HasPrefix(name, "ICEBATH_") || strings.HasPrefix(name, "SECURITY_GUIDANCE_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	return kittest.Start(t, Views()...)
}

// show mounts a view with an argument.
func show(t *testing.T, env *kit.Env, id, arg string) window {
	t.Helper()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %s", id)
	}
	return window{Harness: kittest.Mount(t, env, pages(), wide), t: t, env: env}
}

// see waits until a text is on the screen, and gone waits until it disappears.
func (w window) see(want string)  { w.t.Helper(); w.until(want, true) }
func (w window) gone(want string) { w.t.Helper(); w.until(want, false) }

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 800 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for %q (want shown: %v)\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// calm waits for the toasts to disappear, because they could cover something.
func (w window) calm() { w.Advance(20 * time.Second) }

// press clicks the last button with a label. If a dialog is open, that is the dialog's button.
func (w window) press(label string) {
	w.t.Helper()
	w.calm()
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.calm()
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

// chat creates a session and opens it in the chat.
func chat(t *testing.T, env *kit.Env) string {
	t.Helper()
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(), &sessionsv1.CreateRequest{
		Title: "Garden plans", Directory: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	env.SetSession(kit.Session{ID: made.GetSession().GetId(), Title: "Garden plans"})
	return made.GetSession().GetId()
}

// rules fetches the approval rules from the server.
func rules(t *testing.T, env *kit.Env, session string) *approvalsv1.ListResponse {
	t.Helper()
	answer, err := approvals{env: env}.client().List(context.Background(), &approvalsv1.ListRequest{Session: session})
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestAudit(t *testing.T) {
	env := start(t)
	if _, err := (approvals{env: env}).client().Mode(context.Background(), &approvalsv1.ModeRequest{Mode: "off"}); err != nil {
		t.Fatal(err)
	}
	// A repair runs every check again, so turn off the checks that use the internet.
	if err := saveSetting(context.Background(), env, "", "", "security.skip", []string{"security.advisories", "trajectories.upload"}, nil); err != nil {
		t.Fatal(err)
	}
	w := show(t, env, "security", "fix approvals.mode")
	w.see("This profile has not been audited yet")
	w.print()

	// The audit without the network.
	w.Press("o")
	w.see("Skip network checks")
	w.print()
	w.Click(w.Get(utility.Query{Role: "switch", Label: "Skip network checks"}))
	w.press("Run")
	w.see("Risky commands run without approval")
	w.calm()
	w.print()

	// The argument selected the finding, so its keys work.
	w.Press("enter")
	w.see("Explanation")
	w.print()
	w.Press("d")
	w.see("Accept the risk")
	w.Press("y")
	w.see("Dismissed, so it does not count")
	w.calm()
	w.Press("d")
	w.gone("Dismissed, so it does not count")
	w.calm()
	w.Press("f")
	w.see("  Yes  ")
	w.Press("y")
	w.see("Repaired: Risky commands run without approval")
	w.print()
	w.Press("esc")
	w.see("no longer in the latest audit")
	if mode := rules(t, env, "").GetEffectiveMode(); mode != "manual" {
		t.Fatalf("the repair left the mode at %s", mode)
	}
	w.Act(func() { env.Back() })
	w.gone("Risky commands run without approval")
	w.calm()
	w.tab("Checks")
	w.see("Details")
	w.print()
	w.Press("l")
	w.see("Lowest severity that fails the audit")
	w.print()
	w.Press("esc")
	w.Resize(small)
	w.print()
}

func TestArguments(t *testing.T) {
	report := &securityv1.Report{Findings: []*securityv1.Finding{{Id: "a.one"}, {Id: "a.two/x"}, {Id: "b"}}}
	for ref, want := range map[string]string{"1": "a.one", "2 3": "a.two/x", "a.t": "a.two/x", "B": "b", "a": "", "9": "", "": ""} {
		if got := find(report, ref).GetId(); got != want {
			t.Errorf("find(%q) = %q, want %q", ref, got, want)
		}
	}
	if backend, command := splitBackend("--backend docker rm -rf /tmp/x"); backend != "docker" || command != "rm -rf /tmp/x" {
		t.Errorf("splitBackend = %q, %q", backend, command)
	}
	if got := masked("proxy-anthropic-0123456789abcdef"); got != "proxy-an...cdef" {
		t.Errorf("masked = %q", got)
	}
	asked := suggestRequest("--days 0 --min=3 --limit 5")
	if asked.Days == nil || asked.GetDays() != 0 || asked.GetMinCount() != 3 || asked.GetLimit() != 5 {
		t.Errorf("suggestRequest = %v", asked)
	}
}

func TestGuidance(t *testing.T) {
	env := start(t)
	w := show(t, env, "security-guidance", "")
	w.see("Detects")
	w.see("Active patterns")
	w.print()

	// The user can turn a pattern off and on again.
	w.Press("o")
	w.see("Stop checking for")
	w.Press("y")
	w.see("Turn the pattern on")
	w.calm()
	w.Press("o")
	w.see("Turn the pattern off")
	w.calm()

	w.Press("m")
	w.see("Response to dangerous code")
	// The first key press selects the first choice.
	w.Press("down")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("Block: it")
	w.calm()
	w.Press("w")
	w.see("On every match")
	w.calm()

	w.tab("Scan")
	w.Press("x")
	w.see("The code to scan")
	w.write("File", "app.py")
	w.write("Text", "import os\nos.system(command)\npickle.loads(data)\neval(data)\n")
	w.press("Scan")
	w.see("Guidance for the agent")
	w.print()

	w.Press("t")
	w.see("Turn security guidance off?")
	w.Press("y")
	w.see("Turn it on")
	w.calm()
	w.Resize(small)
	w.print()
}

func TestGuidanceScansAFile(t *testing.T) {
	env := start(t)
	if err := os.WriteFile(filepath.Join(env.Folder, "calc.py"), []byte("value = eval(data)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := show(t, env, "security-guidance", "scan calc.py")
	w.see("calc.py")
	w.see("Guidance for the agent")
	w.print()
}

func TestMonitoring(t *testing.T) {
	env := start(t)
	w := show(t, env, "monitoring", "token")
	w.see("Prometheus")
	w.see("Langfuse")
	w.print()

	// Turning on the metrics endpoint for scrapers asks the server's confirmation question first.
	w.Press("o")
	w.see("Serve this server's metrics")
	w.print()
	w.Press("y")
	w.see("Turn it off")
	w.calm()
	w.Press("enter")
	w.see("Who can read it")
	w.print()
	w.Press("k")
	w.see("gives access to all metrics")
	w.Press("y")
	w.see("Authorization: Bearer")
	w.Press("esc")
	w.gone("Authorization: Bearer")
	w.Act(func() { env.Back() })
	w.calm()

	w.Press("f")
	w.see("Delivery results")
	w.print()
	w.Press("esc")
	w.gone("Delivery results")

	w.tab("Measures")
	w.see("Description")
	w.print()
	w.Click(w.Get(utility.Query{Role: "row", Text: "icebath.process.uptime"}))
	w.see("A value that goes up and down")
	w.print()
	w.Act(func() { env.Back() })
	w.tab("Events")
	w.see("Reload")
	w.gone("Loading")
	w.print()
	w.tab("Server identity")
	w.see("This install")
	w.print()
	w.Resize(small)
	w.print()
}

func TestLangfuse(t *testing.T) {
	env := start(t)
	w := show(t, env, "langfuse", "")
	w.see("Data sent")
	w.print()
	w.Press("e")
	w.see("Test results")
	w.print()
	w.Press("esc")
	w.gone("Test results")
	w.calm()
	w.Press("l")
	w.see("Delivery results")
	w.Press("esc")
	w.gone("Delivery results")

	// Without the Langfuse keys, the server refuses to turn the export on, and a toast shows the error.
	w.Press("o")
	w.see("Turn Langfuse on")
	w.Press("y")
	w.see("! Turn Langfuse on")
	w.print()
}

func TestApprovals(t *testing.T) {
	env := start(t)
	session := chat(t, env)
	w := show(t, env, "approvals", "")
	w.see("The allowlist is empty")
	w.print()

	w.Press("a")
	w.see("Enter one per line")
	w.write("Commands", "git push *")
	w.press("Allow")
	w.gone("Enter one per line")
	// The toast also has the entry's text, so wait for the row after the toast is gone.
	w.calm()
	w.see("git push *")
	w.see("Remove")
	w.print()
	w.Press("e")
	w.see("Change an allowlist entry")
	w.write("Entry", "x")
	w.press("Save")
	w.gone("Change an allowlist entry")
	w.calm()
	all := rules(t, env, "").GetAllowed()
	if len(all) != 1 || all[0] == "git push *" || !strings.Contains(all[0], "x") {
		t.Fatalf("the allowlist is %q", all)
	}
	// The row must show the new entry before Remove can target it.
	w.see(all[0])
	w.Press("d")
	w.see("from the allowlist?")
	w.Press("y")
	w.see("The allowlist is empty")
	w.calm()

	// The user can allow a whole kind of action.
	w.tab("Kinds of actions")
	w.see("Requested by")
	w.Press("o")
	w.see("without asking you?")
	w.Press("y")
	w.see("Not needed")
	w.calm()
	w.print()
	w.Press("o")
	w.gone("Not needed")
	w.calm()

	// The session and the profile each have a mode.
	w.Press("k")
	w.see("Only blocked commands are still refused")
	w.Press("y")
	w.see("Ask in this session again")
	w.calm()
	w.print()
	if !rules(t, env, session).GetSkipped() {
		t.Fatal("the session still asks")
	}
	w.Press("k")
	w.see("Stop asking in this session")
	w.calm()
	w.Press("n")
	w.see("Follows")
	w.print()
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.gone("Current")
	w.calm()
	if rules(t, env, session).GetSessionMode() == "" {
		t.Fatal("the session does not have its own mode")
	}
	w.Press("m")
	w.see("The built-in icebath mode")
	w.print()
	w.Press("home")
	w.Press("enter")
	w.gone("The built-in icebath mode")
	w.calm()

	w.tab("Suggestions")
	w.see("There are no suggestions yet")
	w.Press("w")
	w.see("Approved at least")
	w.write("Days", "7")
	w.press("Search")
	w.see("from the last 7 days")
	w.print()
	w.Resize(small)
	w.print()
}

func TestTryACommand(t *testing.T) {
	env := start(t)
	w := show(t, env, "approvals", "test --backend local rm -rf /")
	w.see("It is always refused.")
	w.print()
}

func TestSandbox(t *testing.T) {
	env := start(t)
	w := show(t, env, "sandbox", "")
	w.see("In use")
	w.print()
	w.Press("enter")
	w.see("Description")
	w.print()
	w.Act(func() { env.Back() })

	// The argument selects the place. The server may accept or refuse it, depending on the software on this computer. Both cases show a toast.
	w = show(t, env, "sandbox", "use docker")
	w.see("Prepare it")
	w.Press("u")
	w.see("Run the agent's commands on")
	w.print()
	w.Press("y")
	w.gone("Run the agent's commands on")
	w.Resize(small)
	w.print()
}

func TestPreparingShowsWhatTheServerSays(t *testing.T) {
	env := start(t)
	w := show(t, env, "sandbox", "local")
	w.see("In use")
	listed, err := places{env: env}.client().Backends(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range listed.GetBackends() {
		// Preparing a place that cannot run here fails right away, so it does not change this computer.
		if b.GetPrepares() && b.GetMissing() {
			w.Act(func() { places{env: env, pulse: state.NewStore(0)}.prepare(b) })
			w.see("Failed after")
			w.print()
			return
		}
	}
	t.Log("not tested: every place that can be prepared would work here, and preparing one would change this computer")
}

func TestEgress(t *testing.T) {
	env := start(t)
	w := show(t, env, "egress", "")
	w.see("There are no stand-in tokens")
	w.print()

	// Without a provider key or Docker, there is nothing to hide.
	w.Press("t")
	w.see("Hide your API keys")
	w.Press("y")
	w.see("Failed after")
	w.print()
	w.press("Close")
	w.gone("Failed after")

	w.Press("g")
	w.see("Leave the proxy stopped")
	w.print()
	w.press("Cancel")
	w.gone("Leave the proxy stopped")
	w.calm()

	w.Press("u")
	w.see("Start the key proxy")
	w.print()
	w.calm()
	w.Press("r")
	w.see("Reload rules")
	w.calm()
	w.Resize(small)
	w.print()
}
