package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1/nemorelayv1connect"
)

// wiringHooks returns the hooks as the server lists them.
func wiringHooks(r *rig) *hooksv1.ListResponse {
	r.t.Helper()
	return ask(r, hooksv1connect.NewHooksServiceClient(r.Conn).List, &hooksv1.ListRequest{})
}

// wiringScript writes a program a hook runs, and returns its path.
func wiringScript(r *rig, name, text string) string {
	r.t.Helper()
	path := filepath.Join(filepath.Dir(r.Dir), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+text), 0o700); err != nil {
		r.t.Fatal(err)
	}
	return path
}

// TestToolboxHooks adds a hook, approves it, sees it fire in a real run of the agent, and sees a failing one told as a failure.
func TestToolboxHooks(t *testing.T) {
	m := newModel(t)
	m.On("read the notes", say{Tool: "terminal", Args: map[string]any{"command": "echo hello"}}, say{Text: "Read."})
	var good, bad string
	r := open(t, options{Path: "hooks", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		good = wiringScript(r, "good.sh", "cat > \"$(dirname \"$0\")/heard.json\"\n")
		bad = wiringScript(r, "bad.sh", "echo 'the check found a problem' >&2\nexit 3\n")
	}})
	r.Until("the empty page", wiringPage+`?.innerText.includes('No hook yet')`)
	r.Press("Escape")
	r.Shot("hooks-empty")
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.matches('select')`)
	var event string
	r.Eval(`[...document.activeElement.options].find(o => o.value === 'post_tool_call').text`, &event)
	r.Type(event)
	r.Until("the event", `document.activeElement.value === 'post_tool_call'`)
	r.Reach("Command")
	r.Type(good)
	r.Reach("For these tools")
	r.Type("terminal|no_such_tool")
	r.Until("what it covers", inDialog+`.querySelectorAll('.w-covers .tag').length === 1`)
	r.See("No tool is called no_such_tool.")
	r.Shot("hooks-add")
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the hook, not approved", func() bool { l := wiringHooks(r); return len(l.GetHooks()) == 1 && l.GetHooks()[0].GetPending() })
	r.Until("it on the page", `!`+inDialog+` && `+wiringPage+`.querySelector('.dh h2.command')?.innerText.endsWith('good.sh')`)
	r.Shot("hooks-waits")

	// Approving names the command.
	r.Press("y")
	r.Until("the question with the command", inDialog+`?.querySelector('pre.code')?.innerText.endsWith('good.sh') && document.activeElement.innerText === 'Cancel'`)
	r.Shot("hooks-approve")
	r.ReachBack("Approve it")
	r.Press("Enter")
	r.Eventually("the approval", func() bool { return wiringHooks(r).GetHooks()[0].GetAllowed() })

	// A real run of the agent makes it fire.
	begin(r, "Please read the notes.")
	r.Eventually("a run of the hook", func() bool { return wiringHooks(r).GetHooks()[0].GetLast().GetRuns() == 1 })
	heard, err := os.ReadFile(filepath.Join(filepath.Dir(good), "heard.json"))
	if err != nil || !strings.Contains(string(heard), "terminal") {
		t.Errorf("The hook heard %q (%v).", heard, err)
	}
	r.Until("its record", wiringPage+`.querySelector('.facts').innerText.includes('worked')`)
	r.Shot("hooks")

	// A hook that ends with an exit code of its own is a failure, with everything it wrote.
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.matches('select')`)
	r.Type(event)
	r.Reach("Command")
	r.Type(bad)
	r.Reach("Approve it now")
	r.Press("Space")
	r.Reach("Add it")
	r.Press("Enter")
	r.Until("it on the page", `!`+inDialog+` && `+wiringPage+`.querySelector('.dh h2.command')?.innerText.endsWith('bad.sh')`)
	r.Press("t")
	r.Until("the test", inDialog+`?.innerText.includes('Run it on a sample')`)
	r.Reach("Run it on a sample")
	r.Press("Enter")
	r.Until("the failure", inDialog+`.querySelector('.outcome.bad')?.innerText.includes('Exit code 3') && `+inDialog+`.innerText.includes('the check found a problem')`)
	r.Shot("hooks-test-failed")
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)
	r.ReachBack("Check them all")
	r.Press("Enter")
	r.Until("the check of all", inDialog+`?.querySelectorAll('.w-result').length === 2 && `+inDialog+`.querySelector('.outcome.bad')`)
	r.Shot("hooks-check")
	r.Press("Escape")
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove this hook?')`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("one hook left", func() bool {
		l := wiringHooks(r).GetHooks()
		return len(l) == 1 && strings.HasSuffix(l[0].GetCommand(), "good.sh")
	})
}

// TestToolboxHookFoldersAndWebhooks approves a hook folder with everything that waits named on the question, and sends a sample to a webhook.
func TestToolboxHookFoldersAndWebhooks(t *testing.T) {
	var posts atomic.Int32
	refuses := atomic.Bool{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		posts.Add(1)
		if refuses.Load() {
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	t.Cleanup(target.Close)
	r := open(t, options{Path: "hooks?tab=folders", Prepare: func(r *rig) {
		root := filepath.Join(r.Dir, "profiles", "default", "hooks")
		dir := filepath.Join(root, "greeter")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\necho greeted\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "HOOK.yaml"), []byte("name: Greeter\ndescription: Says hello\nevents: [post_tool_call]\ncommand: ./run.sh\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ask(r, hooksv1connect.NewHooksServiceClient(r.Conn).Add, &hooksv1.AddRequest{Event: "pre_tool_call", Command: "/bin/true"})
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "web.allow_private_urls", Value: "true", Consented: true})
	}})
	r.Until("the folder", wiringPage+`?.querySelector('.tabbody .srv')`)
	r.Press("Escape")
	r.Shot("hooks-folders")
	r.Reach("Look at them and approve")
	r.Press("Enter")
	r.Until("everything that waits, by name", `(t => t?.includes('/bin/true') && t.includes('run.sh') && t.includes('greeter'))(`+inDialog+`?.innerText)`)
	r.Shot("hooks-accept")
	r.ReachBack("Approve all of them")
	r.Press("Enter")
	r.Eventually("nothing waits", func() bool { return wiringHooks(r).GetPending() == 0 })
	r.Until("the folder approved", wiringPage+`.querySelector('.dh .st.ok')`)
	r.Press("t")
	r.Until("the test", inDialog+`?.innerText.includes('Run it on a sample')`)
	r.Reach("Run it on a sample")
	r.Press("Enter")
	r.Until("what it wrote", inDialog+`.innerText.includes('greeted') && `+inDialog+`.querySelector('.outcome.good')`)
	r.Press("Escape")
	r.Reach("Greeter is on")
	r.Press("Space")
	r.Eventually("the folder off", func() bool { return wiringHooks(r).GetFolders()[0].GetOff() })

	r.Visit("hooks?tab=webhooks")
	r.See("No webhook yet")
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.type === 'url'`)
	r.Type(target.URL + "/hook")
	r.Reach("Name")
	r.Type("door")
	r.Press("Tab", "Space")
	r.Until("an event picked", `document.activeElement.getAttribute('aria-checked') === 'true'`)
	r.Shot("hooks-webhook-add")
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the webhook", func() bool { return len(wiringHooks(r).GetWebhooks()) == 1 })
	r.Until("it on the page", `!`+inDialog+` && `+wiringPage+`.querySelector('.dh h2')?.innerText === 'door'`)
	r.Shot("hooks-webhooks")
	refuses.Store(true)
	r.Press("t")
	r.Until("the test", inDialog+`?.innerText.includes('Send a sample')`)
	r.Reach("Send a sample")
	r.Press("Enter")
	r.Until("the refusal", inDialog+`.querySelector('.outcome.bad')?.innerText.includes('418')`)
	refuses.Store(false)
	r.Press("Enter")
	r.Until("the sample taken", inDialog+`.querySelector('.outcome.good')`)
	if posts.Load() != 2 {
		t.Errorf("The address heard %d samples.", posts.Load())
	}
	r.Press("Escape", "Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove door?')`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no webhook", func() bool { return len(wiringHooks(r).GetWebhooks()) == 0 })
}

// TestToolboxNemoRelay reads what the server says of NeMo Relay, saves its plugins file, and turns it on as far as a computer without the network
// goes: the installation fails, and the page says so in the server's words.
func TestToolboxNemoRelay(t *testing.T) {
	r := open(t, options{Path: "hooks?tab=nemorelay"})
	client := nemorelayv1connect.NewNemoRelayServiceClient(r.Conn)
	standing := func() *nemorelayv1.Standing {
		return ask(r, client.Status, &nemorelayv1.ProfileRequest{}).GetStanding()
	}
	r.Until("how it stands", wiringPage+`?.querySelector('.dh h2')?.innerText === 'NeMo Relay' && `+wiringPage+`.querySelector('textarea')`)
	r.Press("Escape")
	r.See(standing().GetWarning()[:40])
	r.Shot("hooks-nemorelay")
	r.Reach("plugins.toml")
	r.Type("# Nothing runs yet")
	r.Reach("Save the file")
	r.Press("Enter")
	r.Until("how saving went", wiringPage+`.querySelector('.form .outcome')`)
	saved := ask(r, client.Plugins, &nemorelayv1.ProfileRequest{})
	if !strings.Contains(saved.GetText(), "Nothing runs yet") && !r.Has(".form .outcome.bad") {
		t.Errorf("The page says it saved the file, and the server has %q.", saved.GetText())
	}
	r.ReachBack("NeMo Relay is on")
	r.Press("Space")
	r.Until("the server's own question", inDialog+`?.innerText.includes(`+quoted(standing().GetConfirm()[:20])+`)`)
	r.Shot("hooks-nemorelay-on")
	r.ReachBack("Turn it on")
	r.Press("Enter")
	r.Within(patience*8, "how it went", wiringPage+`.querySelector('.tabbody > .outcome') && ![...`+wiringPage+`.querySelectorAll('.dh button')].some(b => b.innerText === 'Stop')`)
	r.Shot("hooks-nemorelay-went")
	if r.Has(".tabbody > .outcome.good") != standing().GetOn() {
		t.Errorf("The page and the server differ on whether it is on: %s", standing().GetHeadline())
	}
}

// TestToolboxHookChanges changes a hook and takes its approval back, does the same for a hook folder, changes a webhook, and lets a plugin of NeMo Relay
// run again that the profile keeps out.
func TestToolboxHookChanges(t *testing.T) {
	r := open(t, options{Path: "hooks", Prepare: func(r *rig) {
		dir := filepath.Join(r.Dir, "profiles", "default", "hooks", "greeter")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "HOOK.yaml"), []byte("name: Greeter\ndescription: Says hello\nevents: [post_tool_call]\ncommand: /bin/true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		settings := configv1connect.NewConfigServiceClient(r.Conn)
		ask(r, settings.Set, &configv1.SetRequest{Key: "web.allow_private_urls", Value: "true", Consented: true})
		ask(r, settings.Set, &configv1.SetRequest{Key: "nemo_relay.off", Value: "[watcher]", Consented: true})
		client := hooksv1connect.NewHooksServiceClient(r.Conn)
		ask(r, client.Add, &hooksv1.AddRequest{Event: "pre_tool_call", Command: "/bin/true", Allow: true})
		ask(r, client.AllowFolder, &hooksv1.FolderRequest{Name: "greeter"})
		ask(r, client.AddWebhook, &hooksv1.AddWebhookRequest{Url: "http://127.0.0.1:9/hook", Name: "door", Events: []string{"post_tool_call"}})
	}})
	r.Until("the hook", wiringPage+`?.querySelector('.dh h2.command')?.innerText === '/bin/true'`)
	r.Press("Escape", "e")
	r.Until("the form", inDialog+`?.querySelector('input.in')?.value === '/bin/true'`)
	r.Reach("For these tools")
	r.Type("terminal")
	r.Reach("Seconds it may take")
	r.Clear()
	r.Type("7")
	r.Reach("Block when it fails")
	r.Press("Space")
	r.Reach("Save it")
	r.Press("Enter")
	r.Eventually("the changed hook", func() bool {
		h := wiringHooks(r).GetHooks()[0]
		return h.GetMatcher() == "terminal" && h.GetTimeout() == 7 && h.GetFailClosed() && h.GetAllowed()
	})
	r.Until("no dialog", `!`+inDialog)
	r.Reach("Take the approval back")
	r.Press("Enter")
	r.Eventually("no approval", func() bool { return wiringHooks(r).GetHooks()[0].GetPending() })

	r.Visit("hooks?tab=folders")
	r.Until("the folder", wiringPage+`.querySelector('.dh h2')?.innerText === 'Greeter'`)
	r.Reach("Take the approval back")
	r.Press("Enter")
	r.Eventually("no approval of the folder", func() bool { return wiringHooks(r).GetFolders()[0].GetPending() })

	r.Visit("hooks?tab=webhooks")
	r.Until("the webhook", wiringPage+`.querySelector('.dh h2')?.innerText === 'door'`)
	r.Reach("Change")
	r.Press("Enter")
	r.Until("the form", inDialog+`?.querySelector('input[type=url]')`)
	r.Reach("Name")
	r.Clear()
	r.Type("gate")
	r.Reach("Signing and time")
	r.Press("Enter")
	r.Reach("Secret to sign with")
	r.Type("shared-secret")
	r.Reach("Save it")
	r.Press("Enter")
	r.Eventually("the changed webhook", func() bool {
		w := wiringHooks(r).GetWebhooks()[0]
		return w.GetName() == "gate" && w.GetSigned() && w.GetUrl() == "http://127.0.0.1:9/hook"
	})
	r.Until("no dialog", `!`+inDialog)
	if r.Shows("shared-secret") {
		t.Error("The page shows the secret.")
	}

	r.Visit("hooks?tab=nemorelay")
	r.Until("the plugin that is kept out", wiringPage+`.querySelector('.grid tbody tr[data-row]')?.innerText.includes('watcher')`)
	// The server refuses the change until the person said yes to its own words.
	r.Allow("ConfigService/Set")
	r.Reach("watcher")
	r.Press("Space")
	r.Until("the question of the server", inDialog+`?.innerText.includes('sees every prompt, reply and tool call')`)
	if !strings.Contains(value(r, "nemo_relay.off"), "watcher") {
		t.Error("The plugin runs before the person said yes.")
	}
	r.ReachBack("Go on")
	r.Press("Enter")
	r.Eventually("nothing kept out", func() bool { return !strings.Contains(value(r, "nemo_relay.off"), "watcher") })
}
