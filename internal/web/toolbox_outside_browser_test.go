package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
)

// outsideProgram puts a stand-in for a program on the path of the server a test starts next.
func outsideProgram(t *testing.T, name, script string) {
	t.Helper()
	dir := scratch(t)
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// outsidePassword is a second window, signed in with the server's password, which the server never takes for one on its computer.
func outsidePassword(t *testing.T, r *rig, path string) *tab {
	t.Helper()
	turnOn(r)
	p := newTab(t)
	p.Size(1440, 900)
	p.Go("http://" + r.Address + "/webapp/" + path)
	p.Until("the door", `document.activeElement?.id === 'door-password'`)
	p.Type(password(r))
	p.Press("Enter")
	p.Until("the page", `document.querySelector('.app .page:not([hidden])')`)
	return p
}

// outsideNowhere fails the test when the page, a field, the address or the browser's storage holds one of the words.
func outsideNowhere(p *tab, words ...string) {
	p.t.Helper()
	for i, word := range words {
		words[i] = regexp.QuoteMeta(word)
	}
	for where, holds := range map[string]string{
		"The page":              `document.documentElement.outerHTML`,
		"A field":               `[...document.querySelectorAll('input,textarea,select')].map(i => i.value).join(' ')`,
		"The browser's storage": `JSON.stringify({ ...localStorage, ...sessionStorage })`,
		"The address":           `location.href + JSON.stringify(history.state)`,
	} {
		var held bool
		p.Eval(`new RegExp(`+quoted(strings.Join(words, "|"))+`).test(`+holds+`)`, &held)
		if held {
			p.t.Errorf("%s holds a secret.", where)
		}
	}
}

// outsideReady is a page of the Toolbox that has read everything it shows.
const outsideReady = `!shown('.loading')`

func outsideItems(r *rig) []*vaultv1.Item {
	return ask(r, vaultv1connect.NewVaultServiceClient(r.Conn).List, &vaultv1.ListRequest{Bare: true}).GetItems()
}

// TestToolboxAutofill adds, changes and removes an item of each kind, unlocks and locks a password manager, and looks for a secret everywhere after.
func TestToolboxAutofill(t *testing.T) {
	outsideProgram(t, "bw", `case "$1" in
unlock) if [ "$ICEBATH_BW_MASTER" = "open-sesame-9" ]; then echo token; else echo "Invalid master password." >&2; exit 1; fi ;;
list) echo '[{"id":"b1","type":1,"name":"Forum","login":{"username":"sam","uris":[{"uri":"https://forum.example.com"}]}}]' ;;
esac
`)
	r := open(t, options{Path: "browser?tab=autofill"})
	// Refusals the test asks for: a site that is none, a wrong master password, and a keychain this computer does not have.
	r.Allow("VaultService/Add", "VaultService/Unlock", "VaultService/MoveKey")
	r.Press("Escape")
	r.See("Nothing is saved for autofill")
	r.Until("the page", outsideReady)
	r.Shot("browser-autofill-empty")

	// Each kind asks for what the server says it holds.
	for _, item := range []struct {
		add    string
		fields [][2]string
		secret []string
	}{
		{"Add an account", [][2]string{{"Name", "Work account"}, {"Site", "https://git.example.com"}, {"Email", "sam@example.com"}, {"Password", "hunter-31337"}, {"Authenticator", "JBSWY3DPEHPK3PXP"}}, []string{"hunter-31337", "JBSWY3DPEHPK3PXP"}},
		{"Add a card", [][2]string{{"Name", "Travel card"}, {"Site", "https://shop.example.com"}, {"Card number", "4111111111111111"}, {"Name on the card", "Sam Tester"}, {"Billing", "90210"}, {"Expiry month", "11"}, {"Expiry year", "2031"}, {"Security code", "737"}}, []string{"4111111111111111", "Sam Tester"}},
		{"Add an address", [][2]string{{"Name", "Home"}, {"Site", "https://post.example.com"}, {"Address line 1", "1 Main St"}, {"City", "Springfield"}, {"Postal", "12345"}, {"Country", "US"}}, nil},
	} {
		before := len(outsideItems(r))
		if before == 0 {
			r.Reach(item.add)
			r.Press("Enter")
		} else {
			r.Press("a")
			r.Until("the dialog", `document.querySelector('[role=dialog]')`)
			for range before {
				r.Press("ArrowDown")
			}
			r.Press("Enter")
		}
		r.Until("the dialog", `document.querySelector('[role=dialog]')`)
		for _, f := range item.fields {
			r.Reach(f[0])
			r.Type(f[1])
		}
		if before == 0 {
			r.Shot("browser-autofill-add")
			// A site the server does not take is refused on its field, and everything that was typed stays.
			r.ReachBack("Site")
			r.Clear()
			r.Type("git.example")
			r.Press("Enter")
			r.Until("the refusal on the field", `[...document.querySelectorAll('[role=dialog] .f')].some(f => f.innerText.startsWith('Site') && f.querySelector('.e'))`)
			r.Shot("browser-autofill-refused")
			r.Reach("Site")
			r.Clear()
			r.Type("https://git.example.com")
		}
		r.Press("Enter")
		r.Eventually("the item", func() bool { return len(outsideItems(r)) == before+1 })
		r.Until("the dialog to go", `!document.querySelector('[role=dialog]')`)
		r.See(item.fields[0][1])
		r.Until("the focus on the new item", `document.activeElement.matches('.srv[aria-selected=true]') && document.activeElement.innerText.startsWith(`+quoted(item.fields[0][1])+`) && shown('.dh h2')?.innerText === `+quoted(item.fields[0][1]))
		if len(item.secret) > 0 {
			outsideNowhere(r.tab, item.secret...)
		}
	}
	r.Until("the list", outsideReady)

	// The account, with a field changed and a secret replaced.
	work := outsideItems(r)[0]
	r.Visit("browser/" + work.GetHandle() + "?tab=autofill")
	r.Until("the item", `shown('.dh h2')?.innerText === 'Work account' && shownAll('.d .grid tbody tr').length > 4 && `+outsideReady)
	r.See("set, never shown")
	r.Shot("browser-autofill-item")
	change := func(field, value string) {
		t.Helper()
		r.Until("the row "+field, `(() => { const row = shownAll('.d .grid tbody tr').find(t => t.innerText.startsWith(`+quoted(field)+`)); row?.focus(); return row && document.activeElement === row })()`)
		r.Press("Enter")
		r.Until("the field", `document.querySelector('[role=dialog] input') === document.activeElement`)
		r.Clear()
		r.Type(value)
		r.Press("Enter")
		r.Until("the dialog to go", `!document.querySelector('[role=dialog]')`)
	}
	change("Name", "Main account")
	r.Eventually("the new name", func() bool { return outsideItems(r)[0].GetLabel() == "Main account" })
	change("Password", "swordfish-4242")
	r.Until("the item", outsideReady)
	outsideNowhere(r.tab, "swordfish-4242", "hunter-31337")

	// Removing asks first.
	for _, it := range outsideItems(r) {
		r.Visit("browser/" + it.GetHandle() + "?tab=autofill")
		r.Until("the item", `shown('.dh h2')?.innerText === `+quoted(it.GetLabel()))
		r.Reach("Remove")
		r.Press("Enter")
		r.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes(`+quoted("Remove "+it.GetLabel()+"?")+`)`)
		r.Reach("Remove")
		r.Press("Enter")
		r.Eventually("the item gone", func() bool {
			for _, left := range outsideItems(r) {
				if left.GetHandle() == it.GetHandle() {
					return false
				}
			}
			return true
		})
		r.Until("the question to go", `!document.querySelector('[role=dialog]')`)
	}

	// A password manager: a wrong master password is refused on its field, the right one shows its accounts, and locking hides them.
	r.Visit("browser/bitwarden?tab=autofill")
	r.Until("the locked manager", `shown('.d .ask.brackets')?.innerText.includes('is locked')`)
	r.Shot("browser-autofill-locked")
	r.Reach("Master password")
	r.Type("wrong-one-8")
	r.Press("Enter")
	r.See("Bitwarden did not unlock: Invalid master password.")
	r.Clear()
	r.Type("open-sesame-9")
	r.Press("Enter")
	r.Eventually("the accounts of the manager", func() bool {
		return len(ask(r, vaultv1connect.NewVaultServiceClient(r.Conn).List, &vaultv1.ListRequest{}).GetItems()) == 1
	})
	r.See("Forum")
	outsideNowhere(r.tab, "open-sesame-9", "wrong-one-8")
	r.Shot("browser-autofill-unlocked")
	r.Press("l")
	r.Eventually("the lock", func() bool {
		return len(ask(r, vaultv1connect.NewVaultServiceClient(r.Conn).List, &vaultv1.ListRequest{}).GetLocked()) == 1
	})
	r.Gone("Forum")
	r.Reach("Use Bitwarden")
	r.Press("Space")
	r.Eventually("the manager off", func() bool {
		for _, s := range ask(r, vaultv1connect.NewVaultServiceClient(r.Conn).List, &vaultv1.ListRequest{}).GetSources() {
			if s.GetName() == "bitwarden" {
				return s.GetState() == "off"
			}
		}
		return false
	})

	// The key: the isolated computer has no keychain, so moving it there is refused in the server's words.
	r.Visit("browser/key?tab=autofill")
	r.Until("the key", `shown('.dh h2')?.innerText === 'Vault key'`)
	r.Shot("browser-autofill-key")
	r.Reach("Keep it in the keychain")
	r.Press("Enter")
	r.Until("an answer", `shown('.d .outcome') || document.querySelector('[role=dialog]')`)
	if r.Has("[role=dialog]") {
		r.Reach("Move it")
		r.Press("Enter")
		r.Until("an answer", `shown('.d .outcome')`)
	}
	r.Shot("browser-autofill-key-moved")
}

// outsideDebuggable is a stand-in for a browser that takes remote debugging on loopback.
func outsideDebuggable(t *testing.T) string {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Browser": "Stand-in/1", "webSocketDebuggerUrl": "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/stand-in"})
	})
	return server.URL
}

// TestToolboxBrowserPlaces chooses where the agent's browser runs, connects a browser of the person's and lets it go, and shows a browser that signed
// in with the password what it is refused and the way on.
func TestToolboxBrowserPlaces(t *testing.T) {
	r := open(t, options{Path: "browser"})
	r.Press("Escape")
	client := browserv1connect.NewBrowserServiceClient(r.Conn)
	services := func() *browserv1.ServicesResponse { return ask(r, client.Services, &browserv1.ServicesRequest{}) }
	r.Until("the places", `shownAll('.srv').length === `+outsideCount(len(services().GetServices()))+` && `+outsideReady)
	r.Shot("browser-places")
	var cloud *browserv1.Service
	for _, s := range services().GetServices() {
		if !s.GetReady() && s.GetSection() != "" {
			cloud = s
			break
		}
	}
	if cloud == nil {
		t.Fatal("No cloud service needs a key.")
	}
	r.Visit("browser/" + cloud.GetName())
	r.Until("the service", `shown('.dh h2')?.innerText === `+quoted(cloud.GetTitle())+` && shown('.fields .set')`)
	r.See(cloud.GetState())
	r.Press("u")
	r.Eventually("the choice", func() bool { return services().GetChosen() == cloud.GetName() })
	r.Until("what it needs", `shown('.d .note.need')`)
	r.Shot("browser-places-needs")
	r.Reach("Let icebath choose")
	r.Press("Enter")
	r.Eventually("no choice", func() bool { return services().GetChosen() == "" })

	r.Visit("browser?tab=own")
	r.Until("your browser", `shown('.o-parts') && `+outsideReady)
	r.Shot("browser-own")
	address := outsideDebuggable(t)
	r.Reach("Address")
	r.Type("ftp://127.0.0.1")
	r.Press("Enter")
	r.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes('signed in to')`)
	r.Reach("Connect")
	r.Press("Enter")
	r.See("is not a browser address")
	r.Reach("Address")
	r.Clear()
	r.Type(address)
	r.Press("Enter")
	r.Until("the question", `document.querySelector('[role=dialog]')`)
	r.Reach("Connect")
	r.Press("Enter")
	r.Eventually("the connection", func() bool { return ask(r, client.Status, &browserv1.StatusRequest{}).GetConnected() })
	r.See("The agent browses at " + address)
	r.Shot("browser-own-connected")
	r.ReachBack("Disconnect")
	r.Press("Enter")
	r.Eventually("no connection", func() bool { return !ask(r, client.Status, &browserv1.StatusRequest{}).GetConnected() })
	r.See("Disconnected. The agent will launch its own browser again.")

	p := outsidePassword(t, r, "browser?tab=own")
	p.Allow("BrowserService/Installed")
	p.Press("Escape")
	p.See("can only be listed from a client on that computer")
	p.See("Open this page from the terminal")
	p.Reach("Connect")
	p.Press("Enter")
	p.Until("the question", `document.querySelector('[role=dialog]')`)
	p.Reach("Connect")
	p.Press("Enter")
	p.See("can only be connected from a client on that computer")
	p.Shot("browser-own-password")
}

func outsideCount(n int) string { data, _ := json.Marshal(n); return string(data) }

// outsidePort reads the address of the debugging port of a browser with the profile folder dir.
func outsidePort(dir string) string {
	text, _ := os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
	port, _, _ := strings.Cut(string(text), "\n")
	return "http://127.0.0.1:" + strings.TrimSpace(port)
}
