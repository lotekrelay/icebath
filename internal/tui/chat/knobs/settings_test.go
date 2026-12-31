package knobs_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"

	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// panel opens This conversation from the menu, at one of its tabs.
func panel(r *harness.Rig, tab string) {
	r.T.Helper()
	r.Keys("alt+o")
	r.Type("this conversation")
	r.Keys("enter")
	r.Until("the list of what holds to have the focus", func() bool { return r.Focus() == "listbox What holds here" })
	if tab != "" {
		r.Keys(tab)
	}
}

func TestInForce(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.Type("hello")
	r.Keys("enter")
	id := session(t, r)
	r.See("%")
	panel(r, "")
	r.See("Messages while busy")
	shot(r, "settings")
	r.Keys("down", "enter")
	r.See("Type to filter")
	r.Type("high")
	r.Keys("enter")
	r.Gone("Type to filter")
	r.Until("the effort", func() bool { return holds(t, r, id).GetEffort() == "high" })
	r.Until("the list to have the focus again", func() bool { return r.Focus() == "listbox What holds here" })
	r.See("chosen here")
	r.Keys("u")
	r.Until("the default effort", func() bool { return !holds(t, r, id).GetOwnEffort() })
	r.Gone("chosen here")
	r.Resize(harness.Small)
	r.See("What answers")
	shot(r, "settings-small")
	r.Keys("esc")
	field(r)
}

// TestShortcutsFromElsewhere opens the panel at a tab, as the window does for a setting that belongs to Chat, also while it is open.
func TestShortcutsFromElsewhere(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.See("model-a")
	field(r)
	ask := func() {
		t.Helper()
		r.Keys("alt+f12")
		r.Until("the shortcuts", func() bool { return r.Focus() == "listbox Shortcuts" })
	}
	ask()
	r.Keys("esc")
	field(r)
	panel(r, "")
	ask()
}

func lists(t *testing.T, r *harness.Rig) (names []string) {
	t.Helper()
	agent := agentv1connect.NewAgentServiceClient(r.Conn)
	aliases, err := agent.Aliases(background(t), &agentv1.AliasesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	commands, err := agent.QuickCommands(background(t), &agentv1.QuickCommandsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	voices, err := agent.Personalities(background(t), &agentv1.PersonalitiesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range aliases.GetAliases() {
		names = append(names, "alias "+a.GetName()+" "+a.GetModel())
	}
	for _, q := range commands.GetCommands() {
		names = append(names, "quick "+q.GetName()+" "+q.GetType()+" "+q.GetCommand())
	}
	for _, v := range voices.GetPersonalities() {
		names = append(names, "voice "+v.GetName()+" "+v.GetSystemPrompt())
	}
	return names
}

func TestShortcuts(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.See("model-a")
	field(r)
	panel(r, "2")
	r.See("New shortcut")
	r.Until("the shortcuts to have the focus", func() bool { return r.Focus() == "listbox Shortcuts" })
	has := func(want string) {
		t.Helper()
		r.Until("the entry "+want, func() bool { return slices.Contains(lists(t, r), want) })
	}

	// A refused form keeps what was typed and shows the server's words.
	r.Keys("s")
	r.See("New shortcut")
	r.Until("the name to have the focus", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Type("Not A Name")
	r.Keys("tab")
	r.Type("model-b")
	r.Keys("enter")
	r.See("may contain only lowercase letters")
	shot(r, "form-refused")
	r.Resize(harness.Small)
	r.See("may contain only lowercase letters")
	r.See("Save")
	r.Resize(harness.Wide)
	r.See("may contain only lowercase letters")
	if !r.Shows("Not A Name") || !r.Shows("model-b") || len(lists(t, r)) != 0 {
		t.Fatalf("The refused form lost what was typed:\n%s", r.Text())
	}
	r.TabTo("textbox", "Shortcut name")
	r.Keys("end", "ctrl+u")
	r.Type("quickie")
	r.Keys("enter")
	has("alias quickie model-b")
	r.See("quickie")

	ran := filepath.Join(r.Dir, "ran")
	command := "echo right-here > " + ran
	r.Keys("c")
	r.See("New quick command")
	r.Type("Bad name")
	r.TabTo("textbox", "Command")
	r.Type(command)
	r.Keys("enter")
	r.See("A quick command name may contain only")
	if !r.Shows("Bad name") || !r.Shows("echo right-here") {
		t.Fatalf("The refused form lost what was typed:\n%s", r.Text())
	}
	r.TabTo("textbox", "Command name")
	r.Keys("end", "ctrl+u")
	r.Type("/where")
	r.Keys("enter")
	has("quick where exec " + command)

	r.Keys("p")
	r.See("Personality name")
	r.Type("gruff")
	r.Keys("enter")
	r.See("requires instructions, a tone, or a style")
	r.TabTo("textbox", "Instructions")
	r.Type("Answer like a sailor.")
	shot(r, "form-personality")
	r.Keys("enter")
	has("voice gruff Answer like a sailor.")
	r.See("gruff")
	shot(r, "shortcuts")

	// Use each of them.
	at := func(name string) {
		t.Helper()
		r.Until("the list to have the focus", func() bool { return r.Focus() == "listbox Shortcuts" })
		// The list is read again after each change, so the walk starts over until the entry is there.
		r.Until("the entry "+name+" in the list", func() bool {
			r.Keys("home")
			for range 8 {
				if find(r, name) {
					return true
				}
				r.Keys("down")
			}
			return false
		})
	}
	at("quickie")
	r.Keys("enter")
	id := session(t, r)
	r.Until("the shortcut's model", func() bool { return holds(t, r, id).GetModel() == "model-b" })
	at("gruff")
	ready(r)
	r.Keys("enter")
	r.Until("the personality", func() bool { return strings.Contains(policy(t, r, id), `"agent.prompt.personality":"gruff"`) })
	r.See("in use")
	at("/where")
	ready(r)
	r.Keys("enter")
	r.Until("the command to run", func() bool {
		said, err := os.ReadFile(ran)
		return err == nil && strings.TrimSpace(string(said)) == "right-here"
	})

	// Change one, with a new name.
	at("/where")
	r.Keys("e")
	r.See("Edit /where")
	r.Keys("end", "ctrl+u")
	r.Type("here")
	r.TabTo("textbox", "Command")
	r.Type(" and there")
	r.Keys("enter")
	r.Until("the command under its new name", func() bool {
		all := lists(t, r)
		return slices.ContainsFunc(all, func(s string) bool {
			return strings.HasPrefix(s, "quick here exec") && strings.Contains(s, "and there")
		}) &&
			!slices.ContainsFunc(all, func(s string) bool { return strings.HasPrefix(s, "quick where") })
	})

	// A name that is taken is refused, and the entry that has it stays.
	at("gruff")
	r.Keys("p")
	r.See("New personality")
	r.Type("gruff")
	r.TabTo("textbox", "Instructions")
	r.Type("Something else.")
	r.Keys("enter")
	r.See("There is one called gruff already")
	r.Keys("esc")
	r.Gone("There is one called gruff already")
	has("voice gruff Answer like a sailor.")

	// The personality in use stays in use under its new name.
	at("gruff")
	r.Keys("e")
	r.See("Edit gruff")
	r.Keys("end", "ctrl+u")
	r.Type("salty")
	r.Keys("enter")
	has("voice salty Answer like a sailor.")
	r.Until("the personality under its new name", func() bool {
		return strings.Contains(policy(t, r, id), `"agent.prompt.personality":"salty"`) && strings.Contains(setting(t, r, "agent.prompt.personality"), "salty")
	})
	ready(r)

	// The server hands out no key, so a shortcut with one asks for it again before it gets another name.
	at("quickie")
	r.Keys("e")
	r.See("Edit quickie")
	r.TabTo("button", "More fields")
	r.Keys("enter")
	r.TabTo("textbox", "API key")
	r.Type("sk-test-shortcut-0123456789")
	r.Keys("enter")
	r.Gone("Edit quickie")
	r.Until("the key on the server", func() bool { return keyed(t, r, "quickie") })
	at("quickie")
	r.Keys("e")
	r.See("Edit quickie")
	r.Keys("end", "ctrl+u")
	r.Type("speedy")
	r.Keys("enter")
	r.See("Type the key again")
	shot(r, "form-key")
	r.TabTo("textbox", "API key")
	r.Type("sk-test-shortcut-0123456789")
	r.Keys("enter")
	has("alias speedy model-b")
	r.Until("the key to go along", func() bool { return keyed(t, r, "speedy") })
	r.Until("the old name to go", func() bool { return !slices.Contains(lists(t, r), "alias quickie model-b") })

	// Remove all of them.
	for _, name := range []string{"speedy", "/here", "salty"} {
		at(name)
		// Remove waits while the removal before it ends, and does nothing until then.
		r.Until("the question about "+name, func() bool {
			if !r.Shows("This cannot be undone") {
				r.Keys("x")
			}
			return r.Shows("This cannot be undone")
		})
		r.Keys("y")
		r.Gone("This cannot be undone")
		r.Gone(name) // The next removal waits for this one to end.
	}
	r.Until("nothing left", func() bool { return len(lists(t, r)) == 0 })
	r.Resize(harness.Small)
	r.See("New shortcut")
	shot(r, "shortcuts-small")
}

// keyed reports whether the server keeps a key for a shortcut.
func keyed(t *testing.T, r *harness.Rig, name string) bool {
	t.Helper()
	got, err := agentv1connect.NewAgentServiceClient(r.Conn).Aliases(background(t), &agentv1.AliasesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(got.GetAliases(), func(a *agentv1.ModelAlias) bool { return a.GetName() == name && a.GetHasApiKey() })
}

// ready waits until the change before is over, since a control does nothing while its last change is on its way.
func ready(r *harness.Rig) {
	r.T.Helper()
	r.Until("the change before it to end", func() bool { return len(r.Find(utility.Query{Role: "button", State: style.Busy})) == 0 })
}

// find reports whether the lines under the list explain the entry name.
func find(r *harness.Rig, name string) bool {
	return len(r.Find(utility.Query{Role: "group", Label: name})) > 0
}

func TestChecks(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	provider := holds(t, r, "").GetProvider()
	// The second one lists its models and answers no request.
	mute := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"message":"This key may not use the model.","type":"permission_error"}}`)
			return
		}
		fmt.Fprint(w, `{"object":"list","data":[{"id":"model-x","object":"model"}]}`)
	}))
	t.Cleanup(mute.Close)
	providers := providerv1connect.NewProviderServiceClient(r.Conn)
	listed, err := providers.List(background(t), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	spec := ""
	for _, p := range listed.GetProviders() {
		if p.GetName() == provider {
			spec = p.GetSpec()
		}
	}
	second, err := providers.Connect(background(t), &providerv1.ConnectRequest{Spec: spec, BaseUrl: mute.URL + "/v1", Fields: map[string]string{"api_key": "sk-test-another0123456789"}})
	if err != nil {
		t.Fatal(err)
	}
	if second.GetProvider().GetName() == provider {
		t.Fatal("The second address took the place of the first provider.")
	}
	set(t, r, "agent.fallback_providers", "['"+provider+":model-b', '"+second.GetProvider().GetName()+":model-x']")
	r.See("model-a")
	field(r)
	panel(r, "3")
	r.See("Fallback models")
	r.Until("the check to have the focus", func() bool { return r.Focus() == "button Read it again" })
	r.Keys("c")
	r.See("1. model-b")
	r.See("2. model-x")
	r.See("Ready on")
	r.Keys("l")
	r.See("Ask every fallback model for an answer?")
	r.Keys("y")
	r.See("Answered after")
	r.See("Answers on")
	r.See("Gives no answer on")
	power, err := agentv1connect.NewAgentServiceClient(r.Conn).Battery(background(t), &agentv1.BatteryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if shown := r.Shows("Battery of the server's computer"); shown != power.GetAvailable() {
		t.Fatalf("The page shows a battery: %t. The server has one: %t.", shown, power.GetAvailable())
	}
	shot(r, "checks")
	r.Keys("r")
	r.See("Sets")
	was, err := agentv1connect.NewAgentServiceClient(r.Conn).ReloadEnv(background(t), &agentv1.ReloadEnvRequest{})
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(was.GetPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\nKNOBS_PROBE=one\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	r.Until("the variable of the file", func() bool { r.Keys("r"); return r.Shows("KNOBS_PROBE") })
	shot(r, "checks-env")
	r.Resize(harness.Small)
	r.See("Keys in the .env file")
	shot(r, "checks-small")
}

func TestAnotherWindowsConversation(t *testing.T) {
	model := harness.NewModel(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	model.On("mine", harness.Say{Text: "Done.", Until: hold})
	r := start(t, model, harness.Options{Prepare: secondAccount(t)})
	sent, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(t), &agentv1.SendRequest{Text: "mine", Start: &agentv1.NewSession{Title: "Their work"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Keys("ctrl+k")
	r.See("Recent chats")
	r.See("Their work")
	r.Keys("enter")
	r.See("Another window holds this conversation")
	shot(r, "row-other-144")
	rows(t, r, "other", "model-a", "nother window")
	r.Resize(harness.Wide)
	// Every control says in the server's words why the change did not happen, and stays open.
	for _, one := range []struct{ control, words string }{{"model", "model-b"}, {"effort", "high"}, {"speed", "ultra"}, {"mixture", "none"}, {"personality", "pirate"},
		{"yolo", "smart"}, {"edit", "always"}, {"steer", "steer"}, {"account", "work"}, {"account limit", "switch"}} {
		choose(r, one.control, one.words)
		if one.control == "yolo" {
			r.See("Let the agent do more")
			r.Keys("y")
		}
		r.Until("the refusal of "+one.control, func() bool { return r.Shows("another window, and") || r.Shows("in another window.") })
		if !r.Shows("Type to filter") {
			t.Fatalf("The control %s closed though the change was refused:\n%s", one.control, r.Text())
		}
		shot(r, "refused-"+strings.ReplaceAll(one.control, " ", "-"))
		r.Keys("esc")
		if r.Shows("Type to filter") {
			r.Keys("esc")
		}
		settled(r)
	}
	k, kept := holds(t, r, sent.GetSessionId()), policy(t, r, sent.GetSessionId())
	if k.GetOwnModel() || k.GetOwnEffort() || k.GetOwnSpeed() || k.GetOwnMixture() || k.GetOwnBusy() || strings.Contains(kept, `"values"`) {
		t.Fatalf("The window changed a conversation another window holds: %v\n%s", k, kept)
	}
}

func TestMenu(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.See("model-a")
	r.Keys("alt+o")
	r.See("What holds here")
	r.See("Attach an image")
	r.See("Alt I")
	shot(r, "menu")
	r.Type("attach")
	r.Keys("enter")
	r.See("attached") // A command another part of the page registered runs from the menu.
	field(r)
	r.Keys("end", "ctrl+u", "alt+o")
	r.See("What holds here")
	r.Type("context")
	r.Keys("enter")
	r.See("The panel Context")
	r.Keys("esc")
	field(r)
	r.Resize(harness.Small)
	r.Keys("alt+o")
	r.See("What holds here")
	shot(r, "menu-small")
	r.Keys("esc")
	field(r)
	r.Until("the effort in reach of Tab", func() bool { r.Keys("tab"); return strings.HasPrefix(r.Focus(), "button Effort.") })
	r.Keys("enter")
	r.See("Type to filter")
	r.Keys("esc")
}
