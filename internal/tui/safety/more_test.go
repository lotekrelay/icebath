package safety_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/safety"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// stored returns the secret stores in the order the server asks them.
func stored(t *testing.T, r *harness.Rig) []*secretsv1.Source {
	t.Helper()
	got, err := secretsv1connect.NewSecretServiceClient(r.Conn).Sources(background(t), &secretsv1.SourcesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSources()
}

func store(t *testing.T, r *harness.Rig, name string) *secretsv1.Source {
	t.Helper()
	all := stored(t, r)
	at := slices.IndexFunc(all, func(s *secretsv1.Source) bool { return s.GetName() == name })
	if at < 0 {
		t.Fatalf("The server has no store %s.", name)
	}
	return all[at]
}

// question presses a key until its question shows, since it does nothing while the action before it ends.
func question(r *harness.Rig, key, words string) {
	r.T.Helper()
	r.Until("the question "+words, func() bool {
		if !asking(r) {
			r.Keys(key)
		}
		// Another key before the question comes would count as going on to something else, and the question would wait in the header.
		for end := time.Now().Add(3 * time.Second); !asking(r) && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			r.Advance(50 * time.Millisecond)
		}
		return r.Shows(words)
	})
}

// agree answers the question of a key with yes.
func agree(r *harness.Rig, key, words string) {
	r.T.Helper()
	question(r, key, words)
	r.Keys("y")
}

func TestKeysOfAMappedStoreAreAddedChangedAndRemoved(t *testing.T) {
	r := start(t, harness.Options{})
	bound := func(variable string) string {
		for _, b := range store(t, r, "onepassword").GetBindings() {
			if b.GetVariable() == variable {
				return b.GetReference()
			}
		}
		return ""
	}
	r.Go("API key sources")
	r.See("1Password")
	pick(r, "1Password")
	r.Keys("n")
	r.See("Where it is in the store")
	r.Type("ACME_API_KEY")
	r.TabTo("textbox", "Where it is in the store")
	r.Type("op://Private/Acme/credential")
	r.Shot("secrets-key-wide")
	r.Keys("enter")
	r.See("Load ACME_API_KEY from 1Password?")
	r.Keys("y")
	r.Until("the key", func() bool { return bound("ACME_API_KEY") == "op://Private/Acme/credential" })
	r.Gone("Where it is in the store")

	pick(r, "ACME_API_KEY")
	r.Until("the dialog", func() bool {
		if !asking(r) {
			r.Keys("e")
		}
		return r.Shows("Change ACME_API_KEY")
	})
	r.TabTo("textbox", "Name of the key")
	r.Keys("end")
	r.Type("_2")
	r.TabTo("textbox", "Where it is in the store")
	r.Keys("end")
	r.Type("2")
	r.Keys("enter")
	r.See("Load ACME_API_KEY_2 from 1Password?")
	r.Keys("y")
	r.Until("the change", func() bool {
		return bound("ACME_API_KEY_2") == "op://Private/Acme/credential2" && bound("ACME_API_KEY") == ""
	})
	r.Gone("Where it is in the store")
	pick(r, "ACME_API_KEY_2")
	agree(r, "delete", "Stop loading ACME_API_KEY_2?")
	r.Until("the key to go", func() bool { return bound("ACME_API_KEY_2") == "" })
}

func TestATokenIsSavedAndRemovedAndNeverShown(t *testing.T) {
	const token = "0.never-on-screen.token"
	r := start(t, harness.Options{})
	r.Go("API key sources")
	pick(r, "Bitwarden")
	r.Keys("a")
	r.See("The token of Bitwarden")
	r.Type(token)
	r.TabTo("checkbox", "Save it without asking the store about it")
	r.Keys("space")
	r.Shot("secrets-token")
	r.TabTo("button", "Save it")
	r.Keys("enter")
	r.See("Save this token for Bitwarden?")
	if r.Shows("never-on-screen") {
		t.Fatalf("The token shows:\n%s", r.Text())
	}
	if store(t, r, "bitwarden").GetTokenSet() {
		t.Fatal("The token is saved before it was confirmed.")
	}
	r.Keys("y")
	r.Until("the token", func() bool { return store(t, r, "bitwarden").GetTokenSet() })
	r.Gone("Save it without asking")
	r.See("The token is in")
	if r.Shows("never-on-screen") {
		t.Fatalf("The token shows:\n%s", r.Text())
	}
	agree(r, "delete", "Remove the token of Bitwarden?")
	r.Until("the token to go", func() bool { return !store(t, r, "bitwarden").GetTokenSet() })
}

func TestStoresAreAskedInAnotherOrderAndLoadedAgain(t *testing.T) {
	r := start(t, harness.Options{})
	at := func(name string) int {
		return slices.IndexFunc(stored(t, r), func(s *secretsv1.Source) bool { return s.GetName() == name })
	}
	r.Go("API key sources")
	pick(r, "Custom command")
	if at("command") < at("bitwarden") {
		t.Fatal("The server asks the command first already, so this test proves nothing.")
	}
	r.Keys("[")
	r.See("Ask the stores in this order?")
	r.Shot("secrets-order")
	r.Keys("y")
	r.Until("the new order", func() bool { return at("command") < at("bitwarden") })
	agree(r, "r", "Load every store again?")
	r.See("Every store that is on was loaded again.")
}

// TestWhatWasApprovedIsSuggested approves the one kind of command the server proposes rules for. A program of the test stands in for docker, and
// nothing runs before the shell was seen to find that one.
func TestWhatWasApprovedIsSuggested(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	model := riskyModel(t)
	model.On("WHERE", harness.Say{Tool: "terminal", Args: map[string]any{"command": "command -v docker"}}, harness.Say{Text: "There."})
	model.On("RESTART", harness.Say{Tool: "terminal", Args: map[string]any{"command": "docker restart icebath-harness-nothing"}}, harness.Say{Text: "It is done."})
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	tab(r, "3", "No rules")
	r.Keys("u")
	r.See("The server has nothing to suggest.")
	r.Keys("u")
	r.Gone("The server has nothing to suggest.")

	session := chat(t, r, "Risky chat")
	send(t, r, session, "WHERE", "zero")
	r.Until("the shell to say which docker it finds", func() bool { return len(model.Told()) == 1 })
	if !strings.Contains(model.Told()[0], bin) {
		t.Fatalf("The shell finds another docker than the test's, so nothing more runs: %s", model.Told()[0])
	}
	r.Until("the reply to end", func() bool { return !live(t, r, session).GetBusy() })
	for i, id := range []string{"one", "two"} {
		send(t, r, session, "RESTART", id)
		r.See("1 waiting")
		r.Keys("alt+r")
		r.Until("the request", func() bool { return asking(r) })
		r.Keys("y")
		r.Until("the command to run", func() bool { return strings.Count(strings.Join(model.Told(), " "), "approved by the user") > i })
		r.Until("the reply to end", func() bool { return !live(t, r, session).GetBusy() })
	}
	r.Keys("u")
	r.See("Suggested")
	r.See("approved 2 times")
	r.Shot("rules-suggest")
	pick(r, "docker restart")
	agree(r, "l", "Let this run without asking you?")
	r.Until("the rule", func() bool { return slices.Contains(rules(t, r, "").GetAllowed(), "docker restart *") })
}

func TestAPlaceThatCannotBePreparedSaysWhy(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Where commands run")
	pick(r, "SSH")
	r.Keys("p")
	r.See("Prepare SSH?")
	r.Keys("y")
	r.Until("the end of it", func() bool { return r.Shows("✕") && !r.Shows("Stop preparing") })
	r.Shot("sandbox-prepare")
	if r.Shows("SSH is prepared.") {
		t.Fatalf("The page says that it is prepared:\n%s", r.Text())
	}
}

// TestEveryCommandOpensItsPage holds the place to answering for each view the server's commands of Safety open.
func TestEveryCommandOpensItsPage(t *testing.T) {
	registry, err := shell.New(safety.Place())
	if err != nil {
		t.Fatal(err)
	}
	for target, page := range map[string]string{"approvals": "approvals", "pause": "approvals", "sandbox": "sandbox", "security": "security",
		"security-guidance": "security", "security_guidance": "security", "egress": "egress", "secrets": "secrets", "terminal": "sandbox"} {
		if got, ok := registry.Target(target); !ok || got.ID != page {
			t.Errorf("%s does not open %s.", target, page)
		}
	}
	for setting, page := range map[string]string{"approvals.mode": "approvals", "pause.interrupt": "approvals", "auxiliary.approval.model": "approvals", "terminal.docker.network": "sandbox",
		"tools.terminal.x": "sandbox", "security.interval": "security", "security_host.dismissed": "security", "security_guidance.mode": "security", "osv.endpoint": "security",
		"proxy.enabled": "egress", "secrets.command.command": "secrets"} {
		if got, ok := registry.Area(setting); !ok || got.ID != page {
			t.Errorf("The setting %s is not on %s.", setting, page)
		}
	}
}
