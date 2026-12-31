package safety_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/prototext"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	securityguidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1/securityguidancev1connect"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/safety"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{safety.Place()}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

func setting(t *testing.T, conn link.Conn, key string) string {
	t.Helper()
	got, err := configv1connect.NewConfigServiceClient(conn).Get(background(t), &configv1.GetRequest{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSetting().GetValue()
}

// rules returns how the approvals of a session stand, or of the profile for an empty one, as the server says.
func rules(t *testing.T, r *harness.Rig, session string) *approvalsv1.ListResponse {
	t.Helper()
	got, err := approvalsv1connect.NewApprovalsServiceClient(r.Conn).List(background(t), &approvalsv1.ListRequest{Session: session})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// verdict returns what the server would do with a command.
func verdict(t *testing.T, r *harness.Rig, command string) string {
	t.Helper()
	got, err := approvalsv1connect.NewApprovalsServiceClient(r.Conn).Test(background(t), &approvalsv1.TestRequest{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetVerdict()
}

func paused(t *testing.T, r *harness.Rig) *pausev1.GetResponse {
	t.Helper()
	got, err := pausev1connect.NewPauseServiceClient(r.Conn).Get(background(t), &pausev1.GetRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// chat starts a conversation the window owns, as it owns one it started.
func chat(t *testing.T, r *harness.Rig, title string) string {
	t.Helper()
	made, err := sessionsv1connect.NewSessionServiceClient(r.Link.Client().Conn()).Create(background(t), &sessionsv1.CreateRequest{Title: title, Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return made.GetSession().GetId()
}

func send(t *testing.T, r *harness.Rig, session, text, id string) {
	t.Helper()
	if _, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Send(background(t), &agentv1.SendRequest{SessionId: session, Text: text, RequestId: id}); err != nil {
		t.Fatal(err)
	}
}

// live returns a session as the server runs it, nil when it runs none.
func live(t *testing.T, r *harness.Rig, session string) *agentv1.LiveSession {
	t.Helper()
	got, err := agentv1connect.NewAgentServiceClient(r.Conn).Live(background(t), &agentv1.LiveRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got.GetSessions() {
		if s.GetSessionId() == session {
			return s
		}
	}
	return nil
}

// tab turns to a tab and waits until text of it shows.
func tab(r *harness.Rig, digit, text string) {
	r.Keys(digit)
	r.See(text)
}

// pick filters the list to one row, and leaves the keyboard on the list.
func pick(r *harness.Rig, words string) {
	r.T.Helper()
	r.Until("a list with the keyboard", func() bool {
		if at := r.Focused(); at != nil && at.Role() == "listbox" {
			return true
		}
		r.Keys("tab")
		return false
	})
	r.Keys("/")
	for range 40 {
		r.Press("backspace")
	}
	r.Type(words)
	r.Keys("enter", "home")
	r.Until("the row "+words, func() bool { return r.Shows(words) })
}

// settle puts every dialog away. A question comes a moment after its key, so the page has to hold still before it counts as free.
func settle(r *harness.Rig) {
	r.T.Helper()
	still := 0
	r.Until("every dialog to close", func() bool {
		at := r.Focused()
		if asking(r) || at != nil && slices.Contains([]string{"textbox", "searchbox", "spinbutton"}, at.Role()) {
			still = 0 // A field would take the letters of the next key too.
			r.Keys("esc")
		}
		still++
		return still > 4
	})
}

// asking reports whether a dialog has the keyboard.
func asking(r *harness.Rig) bool { return ui.InDialog(r.Focused()) }

// risky is a command that needs an approval and does nothing.
const risky = "rm -rf /tmp/icebath-harness-nothing-here"

func riskyModel(t *testing.T) *harness.Model {
	model := harness.NewModel(t)
	model.On("RISK", harness.Say{Tool: "terminal", Args: map[string]any{"command": risky}}, harness.Say{Text: "It is done."})
	return model
}

func TestAWaitingApprovalIsAnsweredHere(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := riskyModel(t)
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, o)
			r.See("Nothing waits for you")
			session := chat(t, r, "Risky chat")
			send(t, r, session, "RISK", "one")
			r.See("1 waiting")
			r.See("rm -rf")
			r.Shot("waiting-" + name)

			// No single key answers from the list.
			for _, key := range []string{"y", "s", "n", "space", "delete"} {
				r.Keys(key)
			}
			r.Advance(200 * time.Millisecond)
			if !live(t, r, session).GetWaiting() || asking(r) {
				t.Fatalf("A key on the list answered or opened the request:\n%s", r.Text())
			}
			r.Keys("a")
			r.Until("the request", func() bool { return asking(r) })
			r.Shot("waiting-request-" + name)
			r.Keys("enter")
			if !live(t, r, session).GetWaiting() {
				t.Fatal("Enter answered the request as it opened.")
			}
			r.Keys("y")
			r.Until("the answer", func() bool { return !live(t, r, session).GetWaiting() })
			r.Until("the command to run", func() bool { return strings.Contains(strings.Join(model.Told(), " "), "approved by the user") })
			r.See("Nothing waits for you")

			tab(r, "4", "Allowed")
			r.See("rm -rf")
			r.Shot("record-" + name)
		})
	}
}

func TestApprovalsTurnOffAndOnForOneConversation(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := riskyModel(t)
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, o)
			session := chat(t, r, "Quiet chat")
			send(t, r, session, "Hello", "one")
			tab(r, "2", "Quiet chat")
			r.See("asks: Always")
			pick(r, "Quiet chat")
			r.Shot("modes-" + name)
			r.Keys("m")
			r.See("Who asks in this conversation")
			r.Shot("modes-choose-" + name)
			r.Keys("up") // From the first one to the last, which never asks.
			r.TabTo("button", "Use this")
			r.Keys("enter")
			r.See("act without asking you in this conversation?")
			r.See("Skip approval requests")
			r.Shot("modes-question-" + name)
			if got := rules(t, r, session).GetEffectiveMode(); got != "manual" {
				t.Fatalf("The mode is %s before the person confirmed it.", got)
			}
			// The keyboard is on Cancel, so another Enter changes nothing.
			r.Keys("enter")
			r.Gone("act without asking you in this conversation?")
			if got := rules(t, r, session).GetEffectiveMode(); got != "manual" {
				t.Fatalf("Enter turned approvals off: %s.", got)
			}
			r.TabTo("button", "Use this")
			r.Keys("enter")
			r.See("act without asking you in this conversation?")
			r.Keys("y")
			r.Until("approvals to be off", func() bool { return rules(t, r, session).GetEffectiveMode() == "off" })
			r.See("acts unasked")
			r.See("The agent acts without asking you in 1 conversation.")
			r.Shot("modes-off-" + name)
			if got := rules(t, r, "").GetEffectiveMode(); got != "manual" {
				t.Fatalf("The profile changed too: %s.", got)
			}

			// They are turned on again without a question, since that asks more.
			r.Gone("Who asks in this conversation")
			r.Keys("m")
			r.See("Who asks in this conversation")
			r.Keys("up", "up")
			r.TabTo("button", "Use this")
			r.Keys("enter")
			r.Until("approvals to be on", func() bool { return rules(t, r, session).GetEffectiveMode() == "manual" })
			r.Gone("acts unasked")
		})
	}
}

func TestTheProfileActsUnaskedOnEveryPage(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { set(t, conn, "approvals.mode", "manual") }})
	tab(r, "2", "Profile default")
	r.Keys("m")
	r.See("Who asks in this profile")
	r.Keys("down", "down")
	r.TabTo("button", "Use this")
	r.Keys("enter")
	r.See("act without asking you in this profile?")
	r.Keys("y")
	r.Until("approvals to be off", func() bool { return rules(t, r, "").GetEffectiveMode() == "off" })
	for _, page := range []string{"Approvals", "Where commands run", "Security check", "Key proxy", "API key sources"} {
		r.Go(page)
		r.See("The agent acts without asking you in this profile.")
	}
	r.Shot("unasked-everywhere")
}

func TestAModeBelowThePinIsRefused(t *testing.T) {
	managed := t.TempDir()
	if err := os.WriteFile(filepath.Join(managed, "config.yaml"), []byte("approvals:\n  mode: manual\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ICEBATH_MANAGED_DIR", managed)
	model := riskyModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		if got := setting(t, conn, "approvals.mode"); got != "manual" {
			t.Fatalf("The policy does not pin the mode: %s.", got)
		}
	}})
	_ = model
	session := chat(t, r, "Pinned chat")
	send(t, r, session, "Hello", "one")
	tab(r, "2", "Pinned chat")
	pick(r, "Pinned chat")
	r.Until("where the mode comes from", func() bool { return strings.Contains(r.Text(), "overrides Mode to") })
	r.Keys("m")
	r.See("Asks less than the administrator allows.")
	r.Shot("pin-choose")
	r.Keys("up")
	r.TabTo("button", "Use this")
	r.Keys("enter")
	r.See("act without asking you in this conversation?")
	r.Keys("y")
	_, err := approvalsv1connect.NewApprovalsServiceClient(r.Link.Client().Conn()).Skip(background(t), &approvalsv1.SkipRequest{Session: session, Mode: "off"})
	if err == nil {
		t.Fatal("The server takes a mode below the pin.")
	}
	words := strings.Join(strings.Fields(link.Sentence(err)), " ")
	r.Until("the server's refusal: "+words, func() bool {
		return strings.Contains(strings.Join(strings.Fields(r.Text()), " "), strings.Join(strings.Fields(words)[:4], " "))
	})
	r.Shot("pin-refused")
	if got := rules(t, r, session); got.GetEffectiveMode() != "manual" || got.GetSessionMode() != "" {
		t.Fatalf("The mode changed: %v.", got)
	}
}

func TestARuleIsAddedChangedMovedAndRemoved(t *testing.T) {
	model := riskyModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		set(t, conn, "approvals.deny", `["git push --force*", "npm publish*"]`)
	}})
	tab(r, "3", "git push --force*")
	r.Shot("rules-wide")
	r.Keys("n")
	r.See("What it does")
	r.Shot("rules-add")
	r.TabTo("radiogroup", "What it does")
	r.Keys("down")
	r.TabTo("textbox", "Command or pattern")
	r.Type("rm -rf /tmp/icebath-harness-*")
	r.Keys("enter")
	r.See("Let this run without asking you?")
	r.Shot("rules-question")
	if verdict(t, r, risky) != "ask-approval" {
		t.Fatal("The rule counts before it was confirmed.")
	}
	r.Keys("y")
	r.Until("the rule", func() bool { return verdict(t, r, risky) == "allow" })
	r.Gone("What it does")

	// The agent runs what it matches without asking.
	session := chat(t, r, "Allowed chat")
	send(t, r, session, "RISK", "one")
	r.Until("the command to run", func() bool { return len(model.Told()) == 1 })
	if r.Shows("1 waiting") {
		t.Fatal("The command asked although a rule lets it run.")
	}

	// It is changed, and then removed.
	pick(r, "icebath-harness-*")
	r.Keys("e")
	r.See("Change what runs without asking")
	r.Keys("end", "backspace")
	r.Type("n*")
	r.Keys("enter")
	r.See("Let this run without asking you?")
	r.Keys("y")
	r.Until("the change", func() bool { return slices.Contains(rules(t, r, "").GetAllowed(), "rm -rf /tmp/icebath-harness-n*") })
	r.Gone("Change what runs without asking")
	pick(r, "icebath-harness-n*")
	question(r, "delete", "Remove this rule?")
	r.Keys("enter")
	r.Gone("Remove this rule?")
	if verdict(t, r, risky) != "allow" {
		t.Fatal("Enter removed the rule.")
	}
	agree(r, "delete", "Remove this rule?")
	r.Until("the rule to go", func() bool { return verdict(t, r, risky) == "ask-approval" })
	send(t, r, session, "RISK again", "two")
	r.See("1 waiting")

	// A blocked command gets another place, and is unblocked only after the question.
	r.Keys("esc")
	pick(r, "npm publish*")
	r.Keys("e")
	r.See("Change what never runs")
	r.TabTo("spinbutton", "Place in the list")
	r.Keys("down")
	r.TabTo("button", "Change it")
	r.Keys("enter")
	r.Until("the new order", func() bool {
		return strings.Index(setting(t, r.Conn, "approvals.deny"), "npm") < strings.Index(setting(t, r.Conn, "approvals.deny"), "git")
	})
	r.Gone("Change what never runs")
	r.See("1 of 2")
	agree(r, "delete", "Take this block away?")
	r.Until("the block to go", func() bool { return !strings.Contains(setting(t, r.Conn, "approvals.deny"), "npm") })
}

func TestACommandIsTried(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { set(t, conn, "approvals.mode", "manual") }})
	tab(r, "3", "No rules")
	r.Shot("rules-small-empty")
	r.Keys("t")
	r.See("It does not run.")
	r.Type("rm -rf build")
	r.Keys("enter")
	r.See("Asks you first")
	r.Shot("try-small")
	r.TabTo("button", "Never run it")
	r.Keys("enter")
	r.Until("the block", func() bool { return verdict(t, r, "rm -rf build") == "user-deny" })
	r.See("because you blocked it")
}

func TestTheEmergencyStop(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			model := harness.NewModel(t)
			held := make(chan struct{})
			model.On("LONG", harness.Say{Text: "One two three.", Until: held})
			model.On("AFTER", harness.Say{Text: "Here again."})
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, o)
			session := chat(t, r, "Long chat")
			send(t, r, session, "LONG", "one")
			r.Until("the reply to run", func() bool { return live(t, r, session).GetBusy() })

			// The key works on every page of the place, also while the person types.
			for _, page := range []string{"Where commands run", "Security check", "Key proxy", "API key sources", "Approvals"} {
				r.Go(page)
				r.See("Not paused")
				r.Keys("alt+.")
				r.See("Pause now")
				r.Keys("esc")
				r.Gone("Pause now")
			}
			r.Keys("2", "/")
			r.Keys("alt+.")
			r.See("Pause now")
			r.Shot("stop-" + name)
			if at := r.Focus(); at != "button Pause now" {
				t.Fatalf("The keyboard should be on the button that pauses, not on %s.", at)
			}
			if paused(t, r).GetHolding() != nil {
				t.Fatal("The key alone paused icebath.")
			}
			r.Keys("enter")
			r.Until("the stop", func() bool { return paused(t, r).GetHolding() != nil })
			r.Until("the reply to end", func() bool { return !live(t, r, session).GetBusy() })
			r.See("What waits until then")
			r.Gone("Pause now")
			r.Shot("stop-paused-" + name)
			if at := r.Focus(); at != "button Leave it paused" {
				t.Fatalf("The keyboard should be on what leaves it paused, not on %s.", at)
			}
			r.Keys("enter")
			r.Gone("What waits until then")
			if r.Shows("Not paused") {
				t.Fatalf("The page says that icebath runs:\n%s", r.Text())
			}
			r.See("See and resume")
			r.Shot("paused-page-" + name)
			if paused(t, r).GetHolding() == nil {
				t.Fatal("A second Enter lifted the stop.")
			}
			r.Keys("alt+.")
			r.See("What waits until then")
			r.TabTo("button", "Resume "+paused(t, r).GetHolding().GetScope())
			r.Keys("enter")
			r.Until("icebath to go on", func() bool { return paused(t, r).GetHolding() == nil })
			r.See("Not paused")
			close(held)
			send(t, r, session, "AFTER", "two")
			r.Until("the conversation to go on", func() bool {
				return slices.ContainsFunc(model.Asked(), func(asked string) bool { return strings.Contains(asked, "AFTER") })
			})
		})
	}
}

// TestTheStopIsNeverStale takes the server away and holds the page to saying that it does not know.
func TestTheStopIsNeverStale(t *testing.T) {
	address, end := harness.Ending(t)
	r := start(t, harness.Options{Joins: true})
	r.Move(address)
	r.See("Not paused")
	end()
	r.See("It is not known whether icebath is paused.")
	if r.Shows("Not paused") {
		t.Fatalf("The page still says that icebath runs:\n%s", r.Text())
	}
	r.Shot("stop-unknown")
}

// standing returns everything on the server that a key on a page of Safety could change, as text to compare.
func standing(t *testing.T, r *harness.Rig, sessions ...string) string {
	t.Helper()
	ctx := background(t)
	var all []string
	settings, err := configv1connect.NewConfigServiceClient(r.Conn).List(ctx, &configv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range settings.GetSettings() {
		all = append(all, x.GetKey()+"="+x.GetValue())
	}
	for _, session := range append(sessions, "") {
		all = append(all, session+" "+rules(t, r, session).GetEffectiveMode())
		if session != "" {
			all = append(all, "waits "+live(t, r, session).GetWaitingOn())
		}
	}
	all = append(all, prototext.Format(&pausev1.GetResponse{Stops: paused(t, r).GetStops()}))
	report, err := securityv1connect.NewSecurityServiceClient(r.Conn).Report(ctx, &securityv1.ReportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	stores, err := secretsv1connect.NewSecretServiceClient(r.Conn).Sources(ctx, &secretsv1.SourcesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(append(all, prototext.Format(report.GetReport()), prototext.Format(stores)), "\n")
}

// pages are the pages of the place with what each tab shows once it is there.
var pages = []struct {
	title string
	tabs  map[string]string
}{
	{"Approvals", map[string]string{"5": "Emergency stop", "1": "Filter Requests", "2": "Filter Conversations", "3": "Filter Rules", "4": "Nothing was decided"}},
	{"Where commands run", map[string]string{"1": "Filter Places", "2": "Filter Profiles", "3": "Sandbox"}},
	{"Security check", map[string]string{"1": "Filter Findings", "2": "Filter Patterns", "3": "Security audit"}},
	{"Key proxy", map[string]string{"1": "Filter Proxy and keys", "2": "The proxy has written nothing", "3": "Key proxy"}},
	{"API key sources", map[string]string{"1": "Filter Stores", "2": "Secret stores"}},
}

// TestNoSingleKeyChangesAnything presses every key a page binds, and those a hand falls on, with the keyboard nowhere, on a row and on each
// button, on every tab of every page.
func TestNoSingleKeyChangesAnything(t *testing.T) {
	model := riskyModel(t)
	r := start(t, harness.Options{Prepare: func(dir string, conn link.Conn) {
		model.Connect(t, conn)
		set(t, conn, "approvals.deny", `["npm publish*", "git push*"]`)
		set(t, conn, "security_guidance.enabled", "false")
		set(t, conn, "secrets.command.command", "printf 'ACME_API_KEY=x\\n'")
		if _, err := approvalsv1connect.NewApprovalsServiceClient(conn).Allow(background(t), &approvalsv1.AllowRequest{Patterns: []string{"make *"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := securityv1connect.NewSecurityServiceClient(conn).Audit(background(t), &securityv1.AuditRequest{Offline: true}); err != nil {
			t.Fatal(err)
		}
	}})
	session := chat(t, r, "Risky chat")
	send(t, r, session, "RISK", "one")
	r.See("1 waiting")
	before := standing(t, r, session)

	for _, page := range pages {
		for _, digit := range slices.Sorted(func(yield func(string) bool) {
			for digit := range page.tabs {
				if !yield(digit) {
					return
				}
			}
		}) {
			shows := page.tabs[digit]
			come := func() {
				settle(r)
				r.Keys("esc") // An open list of choices is no dialog. Without one this leaves the page, which the next line comes back to.
				settle(r)
				r.Go(page.title)
				settle(r)
				tab(r, digit, shows)
			}
			check := func(what string) {
				t.Helper()
				r.Advance(100 * time.Millisecond)
				if now := standing(t, r, session); now != before {
					t.Fatalf("%s, tab %s: %s changed the server.\n%s", page.title, digit, what, changed(before, now))
				}
			}
			come()
			keys := bound(r)
			for _, where := range []string{"nowhere", "a row"} {
				for _, key := range keys {
					come()
					if where == "nowhere" {
						r.Act(func() { r.Focused().Blur() })
					}
					r.Keys(key)
					check("the key " + key + " with the keyboard on " + where)
				}
			}
			come()
			var buttons []string
			for _, stop := range r.Reach() {
				if name, is := strings.CutPrefix(stop, "button "); is && !slices.Contains(buttons, name) {
					buttons = append(buttons, name)
				}
			}
			for _, name := range buttons {
				for _, key := range []string{"enter", "space", "delete", "y"} {
					come()
					if !r.Shows(name) {
						break // It turned into its opposite, such as a button that shows and hides something.
					}
					r.TabTo("button", name)
					r.Keys(key)
					check("the key " + key + " on the button " + name)
				}
			}
			t.Logf("%s, tab %s: %d keys and %d buttons change nothing.", page.title, digit, len(keys), len(buttons))
		}
	}
}

// bound returns the keys a hand falls on, and every key the page binds for itself.
func bound(r *harness.Rig) []string {
	keys := []string{"enter", "space", "delete", "y"}
	for _, k := range r.Commands() {
		for _, key := range k.Keys {
			if k.Group != "Everywhere" && !slices.Contains(keys, key) && !strings.ContainsAny(key, "0123456789/") && key != "alt+." {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

// TestNoKeyReachesThePageBehindADialog opens the emergency stop over every tab and presses every key the page behind it binds. None may do
// anything there: a question that opens behind a dialog, or over it, is one the next key can answer.
func TestNoKeyReachesThePageBehindADialog(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		set(t, conn, "approvals.mode", "manual")
		set(t, conn, "approvals.deny", `["npm publish*", "git push*"]`)
		set(t, conn, "security_guidance.enabled", "false")
		if _, err := securityv1connect.NewSecurityServiceClient(conn).Audit(background(t), &securityv1.AuditRequest{Offline: true}); err != nil {
			t.Fatal(err)
		}
	}})
	before := standing(t, r)
	for _, page := range pages {
		for digit, shows := range page.tabs {
			if shows == "Filter Requests" {
				shows = "Nothing waits for you"
			}
			r.Go(page.title)
			tab(r, digit, shows)
			for _, key := range bound(r) {
				if key == "enter" || key == "space" {
					continue // They press the dialog's own button.
				}
				r.Keys("alt+.")
				r.See("Pause now")
				r.Keys(key)
				r.Advance(100 * time.Millisecond)
				if at := r.Focus(); at != "button Pause now" {
					t.Errorf("%s, tab %s: the key %s reached the page behind the dialog, and the keyboard is on %s.", page.title, digit, key, at)
				}
				settle(r)
			}
			if now := standing(t, r); now != before {
				t.Fatalf("%s, tab %s: a key behind the dialog changed the server.\n%s", page.title, digit, changed(before, now))
			}
		}
	}
}

// TestAConfirmationHoldsThePageBack opens the question of each command that can weaken something and presses every key of the page behind it.
// The question stays, nothing changes, and the emergency stop opens over it all the same.
func TestAConfirmationHoldsThePageBack(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		set(t, conn, "approvals.mode", "manual")
		set(t, conn, "approvals.deny", `["npm publish*", "git push*"]`)
		set(t, conn, "security_guidance.enabled", "false")
		if _, err := securityv1connect.NewSecurityServiceClient(conn).Audit(background(t), &securityv1.AuditRequest{Offline: true}); err != nil {
			t.Fatal(err)
		}
	}})
	before := standing(t, r)
	for _, one := range []struct{ page, digit, shows, find, key, words string }{
		{"Approvals", "3", "Filter Rules", "npm publish*", "delete", "Take this block away?"},
		{"Approvals", "5", "Emergency stop", "Stop active work", "space", "Pausing icebath then lets"},
		{"Where commands run", "1", "Filter Places", "SSH", "u", "Run the commands of the profile"},
		{"Security check", "1", "Filter Findings", "Security guidance is disabled", "f", "Fix this?"},
		{"Security check", "1", "Filter Findings", "Security guidance is disabled", "d", "Dismiss this finding?"},
		{"Security check", "2", "Filter Patterns", "Node exec", "o", "Stop looking for this pattern?"},
		{"API key sources", "1", "Filter Stores", "Custom command", "o", "Load keys from Custom command?"},
	} {
		r.Go(one.page)
		tab(r, one.digit, one.shows)
		pick(r, one.find)
		keys := bound(r)
		question(r, one.key, one.words)
		for _, key := range keys {
			if key == "enter" || key == "space" || key == "y" {
				continue // They answer the question: with Cancel, where the keyboard is, or with yes.
			}
			r.Keys(key)
			r.Advance(50 * time.Millisecond)
			if !r.Shows(one.words) || r.Focus() != "button Cancel" {
				t.Fatalf("%s: the key %s went past the question. The keyboard is on %s.\n%s", one.page, key, r.Focus(), r.Text())
			}
		}
		r.Keys("alt+.")
		r.See("Pause now")
		r.Keys("esc")
		r.Gone("Pause now")
		r.See(one.words)
		settle(r)
		if now := standing(t, r); now != before {
			t.Fatalf("%s: a key behind the question changed the server.\n%s", one.page, changed(before, now))
		}
	}
}

// changed returns the lines two texts differ in.
func changed(before, now string) string {
	was, is := strings.Split(before, "\n"), strings.Split(now, "\n")
	var all []string
	for _, line := range was {
		if !slices.Contains(is, line) {
			all = append(all, "- "+line)
		}
	}
	for _, line := range is {
		if !slices.Contains(was, line) {
			all = append(all, "+ "+line)
		}
	}
	return strings.Join(all, "\n")
}

func TestASecretStoreIsConnectedWithoutShowingAValue(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			const value = "sk-acme-0123456789-never-on-screen"
			file := filepath.Join(t.TempDir(), "keys")
			if err := os.WriteFile(file, []byte("ACME_API_KEY="+value+"\nOTHER_TOKEN="+value+"2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			r := start(t, o)
			hidden := func(when string) {
				t.Helper()
				if strings.Contains(strings.Join(strings.Fields(r.Text()), ""), "never-on-screen") {
					t.Fatalf("A value shows %s:\n%s", when, r.Text())
				}
			}
			source := func() *secretsv1.Source {
				got, err := secretsv1connect.NewSecretServiceClient(r.Conn).Sources(background(t), &secretsv1.SourcesRequest{})
				if err != nil {
					t.Fatal(err)
				}
				for _, s := range got.GetSources() {
					if s.GetName() == "command" {
						return s
					}
				}
				t.Fatal("The server has no store named command.")
				return nil
			}
			r.Go("API key sources")
			r.See("Custom command")
			r.Shot("secrets-" + name)
			pick(r, "Custom command")
			r.Keys("s")
			r.See("Set up Custom command")
			r.Until("the field", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
			r.Type("cat " + file)
			r.Shot("secrets-setup-" + name)
			r.TabTo("button", "Set it up")
			r.Keys("enter")
			r.See("Load keys from Custom command with this?")
			if source().GetEnabled() {
				t.Fatal("The store is on before the person confirmed it.")
			}
			r.Keys("y")
			r.Until("the store to be on", func() bool { return source().GetEnabled() })
			r.Gone("Set up Custom command")
			hidden("after the setup")
			if got := source().GetApplied(); !slices.Contains(got, "ACME_API_KEY") {
				t.Fatalf("The store loaded %v.", got)
			}
			r.Keys("esc")
			r.See("ACME_API_KEY")
			hidden("in the list")
			r.Shot("secrets-on-" + name)
			pick(r, "ACME_API_KEY")
			r.Keys("enter")
			hidden("in the detail of a key")
			r.Keys("esc")
			r.Go("API key sources")
			pick(r, "Custom command")
			r.Keys("t")
			r.Until("the test", func() bool { return r.Shows("It works") || r.Shows("Test the store") })
			hidden("after the test")
			r.Keys("p")
			r.See("The next load of Custom command")
			r.See("OTHER_TOKEN")
			hidden("in the next load")
			r.Shot("secrets-next-" + name)
			r.Keys("enter")
			r.Gone("The next load of")
			r.Keys("o")
			r.See("Turn Custom command off?")
			r.Keys("y")
			r.Until("the store to be off", func() bool { return !source().GetEnabled() })
		})
	}
}

func TestASecurityCheckRunsAndAFixIsApplied(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = func(_ string, conn link.Conn) { set(t, conn, "security_guidance.enabled", "false") }
			r := start(t, o)
			r.Go("Security check")
			r.See("This profile was never checked")
			r.Shot("security-never-" + name)
			r.Keys("r")
			r.See("saves its report")
			r.Shot("security-start-" + name)
			r.TabTo("checkbox", "Leave out the checks that ask the network")
			r.Keys("space")
			r.TabTo("button", "Run it")
			r.Keys("enter")
			report := func() *securityv1.Report {
				got, err := securityv1connect.NewSecurityServiceClient(r.Conn).Report(background(t), &securityv1.ReportRequest{})
				if err != nil {
					t.Fatal(err)
				}
				return got.GetReport()
			}
			r.Until("the report", func() bool { return report() != nil })
			r.See("checks ran.")
			var finding *securityv1.Finding
			for _, f := range report().GetFindings() {
				if strings.HasPrefix(f.GetRepairs(), "Enables Dangerous code") {
					finding = f
				}
			}
			if finding == nil {
				t.Fatalf("The check does not find that code warnings are off: %v", report().GetFindings())
			}
			r.Shot("security-" + name)
			pick(r, finding.GetTitle())
			r.Keys("f")
			r.See("Fix this?")
			r.See(finding.GetRepairs())
			r.Shot("security-fix-" + name)
			r.Keys("enter")
			r.Gone("Fix this?")
			if setting(t, r.Conn, "security_guidance.enabled") != "false" {
				t.Fatal("Enter applied the fix.")
			}
			r.Keys("f")
			r.See("Fix this?")
			r.Keys("y")
			r.Until("the fix", func() bool { return setting(t, r.Conn, "security_guidance.enabled") == "true" })
			r.Until("the finding to go", func() bool {
				return !slices.ContainsFunc(report().GetFindings(), func(f *securityv1.Finding) bool { return f.GetId() == finding.GetId() })
			})
		})
	}
}

func TestAFindingIsDismissedAndCountsAgain(t *testing.T) {
	var id, title string
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		set(t, conn, "security_guidance.enabled", "false")
		done, err := securityv1connect.NewSecurityServiceClient(conn).Audit(background(t), &securityv1.AuditRequest{Offline: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range done.GetReport().GetFindings() {
			if strings.HasPrefix(f.GetRepairs(), "Enables Dangerous code") {
				id, title = f.GetId(), f.GetTitle()
			}
		}
	}})
	dismissed := func() bool {
		got, err := securityv1connect.NewSecurityServiceClient(r.Conn).Report(background(t), &securityv1.ReportRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range got.GetReport().GetFindings() {
			if f.GetId() == id {
				return f.GetDismissed()
			}
		}
		return false
	}
	r.Go("Security check")
	r.See(title)
	pick(r, title)
	r.Keys("d")
	r.See("Dismiss this finding?")
	r.Keys("y")
	r.Until("the dismissal", dismissed)
	r.See("Count it again")
	agree(r, "d", "Count this finding again?")
	r.Until("it to count again", func() bool { return !dismissed() })
}

func TestCodeWarningsTurnAndScan(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Security check")
	tab(r, "2", "Filter Patterns")
	r.See("A dangerous write: icebath")
	r.Shot("warnings-wide")
	pick(r, "Node exec")
	r.Keys("o")
	r.See("Stop looking for this pattern?")
	r.Keys("y")
	r.Until("the pattern to be off", func() bool {
		return strings.Contains(setting(t, r.Conn, "security_guidance.rules_off"), "child_process_exec")
	})
	r.Until("the question", func() bool {
		if !asking(r) {
			r.Keys("o") // It does nothing while the action before it ends.
		}
		return r.Shows("Look for this pattern again?")
	})
	r.Keys("y")
	r.Until("the pattern to be on", func() bool {
		return !strings.Contains(setting(t, r.Conn, "security_guidance.rules_off"), "child_process_exec")
	})
	r.Keys("s")
	r.See("What to scan")
	file := filepath.Join(t.TempDir(), "app.js")
	if err := os.WriteFile(file, []byte("const { exec } = require('child_process')\nchild_process.exec('ls ' + name)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.TabTo("textbox", "File")
	r.Type(file)
	r.Keys("enter")
	scanned, err := securityguidancev1connect.NewSecurityGuidanceServiceClient(r.Conn).Scan(background(t), &securityguidancev1.ScanRequest{Path: file})
	if err != nil {
		t.Fatal(err)
	}
	if len(scanned.GetFindings()) == 0 {
		t.Fatalf("The server finds nothing in the file: %s", scanned.GetSaid())
	}
	r.See(strings.Join(strings.Fields(scanned.GetFindings()[0].GetReminder())[:4], " "))
	r.Shot("warnings-scan")
}

func TestWhereCommandsRunSwitches(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Where commands run")
	r.See("Its commands run on")
	r.Shot("sandbox-wide")
	pick(r, "SSH")
	r.Shot("sandbox-ssh")
	r.Keys("u")
	r.See("Run the commands of the profile default on SSH?")
	r.Shot("sandbox-question")
	r.Keys("enter")
	r.Gone("Run the commands of the profile")
	if got := setting(t, r.Conn, "terminal.backend"); got != "local" {
		t.Fatalf("Enter moved the commands to %s.", got)
	}
	r.Keys("u")
	r.See("Run the commands of the profile default on SSH?")
	r.Keys("y")
	_, err := terminalv1connect.NewBackendServiceClient(r.Conn).Use(background(t), &terminalv1.UseRequest{Backend: "ssh"})
	if err == nil {
		t.Log("The server takes a place that is not set up.")
		r.Until("the switch", func() bool { return setting(t, r.Conn, "terminal.backend") == "ssh" })
		r.See("in use")
	} else {
		r.See("Change where commands run failed")
		if got := setting(t, r.Conn, "terminal.backend"); got != "local" {
			t.Fatalf("The commands moved to %s although the server refused.", got)
		}
	}
	r.Shot("sandbox-answer")
	tab(r, "2", "Filter Profiles")
	r.See("default")
	r.Shot("sandbox-profiles")
}

func TestTheKeyProxySaysWhyItCannotStart(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Key proxy")
	r.See("Docker sandboxes get your real API keys")
	r.Shot("egress-wide")
	r.Keys("o")
	r.See("Hide your keys from sandboxes")
	r.Shot("egress-set")
	r.TabTo("button", "Hide the keys")
	r.Keys("enter")
	r.Gone("Hide your keys from sandboxes")
	// Nothing here has a provider key, so the turn ends with the server's own reason, wherever Docker is installed or not.
	r.Until("the server's reason", func() bool { return r.Shows("No supported provider API keys") || r.Shows("requires Docker or Podman") })
	r.Shot("egress-refused")
	if got := setting(t, r.Conn, "proxy.enabled"); got != "false" {
		t.Fatalf("Hiding the keys is %s after a refusal.", got)
	}
	tab(r, "2", "The proxy has written nothing")
}

func TestEveryControlByKeyboardAtTheSmallestSize(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	want := func(controls ...string) {
		t.Helper()
		stops := r.Reach()
		for _, control := range controls {
			if !slices.Contains(stops, control) {
				t.Errorf("Tab never reaches the %s. It stops at: %s", control, strings.Join(stops, " > "))
			}
		}
	}
	r.See("Nothing waits for you")
	want("button Emergency stop", "tab Waiting for you", "button See who asks")
	tab(r, "2", "Filter Conversations")
	want("button Show subagents too", "listbox Conversations")
	tab(r, "3", "No rules")
	want("button Add a rule")
	r.Go("Where commands run")
	r.See("Filter Places")
	r.Shot("sandbox-small")
	want("button Emergency stop", "listbox Places", "button Check again")
	r.Keys("down", "enter")
	r.See("Risky commands there")
	want("button Run commands here")
	r.Shot("sandbox-small-detail")
	r.Go("Security check")
	tab(r, "2", "Filter Patterns")
	r.Shot("warnings-small")
	want("listbox Patterns", "button Scan a file or a text")
	r.Go("Key proxy")
	r.See("Filter Proxy and keys")
	r.Shot("egress-small")
	r.Keys("enter")
	r.See("Without the proxy")
	want("button Hide the keys")
	r.Shot("egress-small-detail")
	r.Go("API key sources")
	r.See("Filter Stores")
	r.Keys("enter")
	r.See("Asked")
	want("button Set it up", "button Turn it on", "button Test it")
	r.Shot("secrets-small-detail")
}

func TestLight(t *testing.T) {
	model := riskyModel(t)
	r := start(t, harness.Options{Light: true, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		set(t, conn, "approvals.deny", `["npm publish*"]`)
		set(t, conn, "security_guidance.enabled", "false")
		if _, err := securityv1connect.NewSecurityServiceClient(conn).Audit(background(t), &securityv1.AuditRequest{Offline: true}); err != nil {
			t.Fatal(err)
		}
	}})
	session := chat(t, r, "Risky chat")
	send(t, r, session, "RISK", "one")
	r.See("1 waiting")
	r.See("rm -rf")
	r.Shot("waiting-light")
	tab(r, "2", "Risky chat")
	r.Shot("modes-light")
	tab(r, "3", "npm publish*")
	r.Shot("rules-light")
	r.Keys("alt+.")
	r.See("Pause now")
	r.Shot("stop-light")
	r.Keys("esc")
	for page, file := range map[string]string{"Where commands run": "sandbox", "Security check": "security", "Key proxy": "egress", "API key sources": "secrets"} {
		r.Go(page)
		r.See("Filter ")
		r.Advance(300 * time.Millisecond)
		r.Shot(file + "-light")
	}
}
