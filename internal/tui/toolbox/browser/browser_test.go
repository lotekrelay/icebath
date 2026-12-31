package browser

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// port is the argument a program that starts a browser for a debugger gives it.
const port = "--remote-debugging-port="

// TestMain runs the tests, or a stand-in browser when the server started this binary as one.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "google-chrome" {
		for _, arg := range os.Args[1:] {
			if number, ok := strings.CutPrefix(arg, port); ok {
				at, err := net.Listen("tcp", "127.0.0.1:"+number)
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
				} else {
					_ = http.Serve(at, debugger(at.Addr().String()))
				}
			}
		}
		select {} // It never ends by itself, or the server would try the next browser of this computer.
	}
	harness.Main(m)
}

// debugger answers as a browser that takes a debugger does.
func debugger(at string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"Browser":"Chrome/140.0.0.0","Protocol-Version":"1.3","webSocketDebuggerUrl":"ws://%s/devtools/browser/stand-in"}`, at)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "[]") })
	return mux
}

func place() []shell.Place {
	return []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page(), {ID: "leads", Title: "Leads", View: func(shell.Visit) element.Node { return leads() }}}}}
}

// leads is a page that opens the browser page for the vault, as the slash command of that name does.
var leads = component.View(func(c *state.Ctx) element.Node {
	nav := state.Use(c, shell.Current)
	k := ui.Can("Open the vault", "v", func() { nav.Act(&slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW, Target: vault}) })
	ui.UseCommands(c, k)
	return ui.Buttons(false, k)
})

func start(t *testing.T, size style.Size, light bool, prepare func(string, link.Conn)) *harness.Rig {
	t.Helper()
	r := harness.Start(t, harness.Options{Places: place(), Size: size, Light: light, Prepare: prepare})
	r.See("Your own browser")
	r.See("Local")
	return r
}

// pick puts the keyboard on the row that holds words, and opens it in a small window.
func pick(r *harness.Rig, words string) {
	r.T.Helper()
	r.Keys("/", "end", "ctrl+u")
	r.Type(words)
	r.Keys("enter")
	r.Until("the list to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
	if r.Screen().W < 100 {
		r.Keys("enter")
	}
}

// press presses the key of a command once, as soon as the command is on.
func press(r *harness.Rig, key string) {
	r.T.Helper()
	r.Until("the command of "+key+" to be on", func() bool {
		return slices.ContainsFunc(r.Commands(), func(k component.Command) bool { return !k.Disabled && slices.Contains(k.Keys, key) })
	})
	r.Keys(key)
}

func standing(r *harness.Rig) *browserv1.StatusResponse {
	r.T.Helper()
	now, err := browserv1connect.NewBrowserServiceClient(r.Conn).Status(context.Background(), &browserv1.StatusRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return now
}

func chosen(r *harness.Rig) string {
	r.T.Helper()
	all, err := browserv1connect.NewBrowserServiceClient(r.Conn).Services(context.Background(), &browserv1.ServicesRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return all.GetChosen()
}

// The page says that nothing is connected and that the agent's own browser is not installed, and an install that cannot download anything
// fails with the reason of the server.
func TestInstall(t *testing.T) {
	r := start(t, harness.Wide, false, nil)
	r.See("Not connected")
	r.See("Not installed")
	if r.Shows("Choose the place automatically") {
		t.Fatal("The way back is offered although nobody chose a place.")
	}
	r.Shot("browser-nothing-wide")
	pick(r, "Browser used by the agent")
	r.TabTo("button", "Install chromium")
	r.Keys("enter")
	r.See("Install failed")
	r.Shot("browser-install-failed-wide")
	runs, err := packagesv1connect.NewPackageServiceClient(r.Conn).History(context.Background(), &packagesv1.HistoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs.GetRuns()) == 0 || runs.GetRuns()[0].GetOk() || runs.GetRuns()[0].GetNames()[0] != chromium {
		t.Fatalf("The server recorded %v", runs.GetRuns())
	}
}

// A browser that takes a debugger at an address is connected and disconnected, and an address nothing answers at says so.
func TestConnect(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			var there *httptest.Server
			there = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				debugger(strings.TrimPrefix(there.URL, "http://")).ServeHTTP(w, q)
			}))
			defer there.Close()
			r := start(t, size, false, nil)
			pick(r, "Your own browser")
			r.Keys("c")
			r.See("Connect a browser")
			r.Type("http://127.0.0.1:1")
			r.Shot("browser-connect-" + name)
			r.Keys("enter")
			r.See("Could not reach a browser")
			r.See("Could not connect")
			if standing(r).GetConnected() {
				t.Fatal("The server is connected to nothing.")
			}
			r.Shot("browser-connect-failed-" + name)
			r.Keys("c")
			r.See("Connect a browser")
			r.Type(there.URL)
			r.Keys("enter")
			r.See("Connected at")
			if now := standing(r); !now.GetConnected() || now.GetUrl() != there.URL {
				t.Fatalf("The server says %v", now)
			}
			r.Shot("browser-connected-" + name)
			r.Keys("x")
			r.See("Disconnected.")
			r.See("Not connected")
			r.Gone("The last connection")
			if standing(r).GetConnected() {
				t.Fatal("The server is still connected.")
			}
		})
	}
}

// An address in the server's environment outlives Disconnect, and the page says which variable holds it.
func TestHeld(t *testing.T) {
	there := httptest.NewServer(debugger("127.0.0.1"))
	defer there.Close()
	t.Setenv("BROWSER_CDP_URL", there.URL)
	r := start(t, harness.Wide, true, nil)
	r.See("BROWSER_CDP_URL")
	r.Keys("x")
	r.See("still sets a browser address")
	if !standing(r).GetConnected() {
		t.Fatal("The server let go of the address.")
	}
	r.See("Connected at")
	r.Shot("browser-held-light")
}

// Connecting without an address starts a browser of the server's computer. The one it finds here is this test.
func TestStart(t *testing.T) {
	if at, err := net.DialTimeout("tcp", "127.0.0.1:9222", time.Second); err == nil {
		at.Close()
		t.Skip("Something on this computer takes a debugger at the default port, and this test must not connect to it.")
	}
	fake := standIn(t)
	r := start(t, harness.Wide, false, nil)
	found, err := browserv1connect.NewBrowserServiceClient(r.Conn).Installed(context.Background(), &browserv1.InstalledRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.GetPrograms()) == 0 || found.GetPrograms()[0].GetPath() != fake {
		t.Fatalf("The server would start another browser than the stand-in: %v", found.GetPrograms())
	}
	r.Keys("c")
	r.See("Connect a browser")
	r.Keys("enter")
	r.See("Started a browser with remote debugging")
	r.See("Connected at")
	if !standing(r).GetConnected() {
		t.Fatal("The server is not connected.")
	}
	r.Shot("browser-started-wide")
	r.Keys("x")
	r.See("Not connected")
	stop(t, "chrome-debug")
}

// standIn puts this test binary first in PATH under the name of a browser and returns its path.
func standIn(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "google-chrome")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

// stop ends the stand-in browsers whose profile lies in a folder of this test with the name.
func stop(t *testing.T, folder string) {
	t.Helper()
	home := os.Getenv("ICEBATH_HOME")
	if home == "" {
		t.Fatal("The test has no settings folder.")
	}
	_ = exec.Command("pkill", "-f", "google-chrome .*--user-data-dir="+home+".*"+folder).Run()
}

// A place is chosen although it is not ready, which shows first and in red, and chosen back.
func TestChoose(t *testing.T) {
	set := func(conn link.Conn, value string) {
		for _, key := range []string{"BROWSERBASE_API_KEY", "BROWSERBASE_PROJECT_ID"} {
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(context.Background(), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	r := start(t, harness.Wide, false, func(_ string, conn link.Conn) { set(conn, "'bb-stand-in'") })
	pick(r, "Browserbase")
	r.TabTo("button", "Use it")
	r.Keys("enter")
	r.Until("the server to choose it", func() bool { return chosen(r) == "browserbase" })
	r.See("In use")
	// Its key goes, and the page tells as the person comes back to it.
	set(r.Conn, "null")
	r.Keys("2", "1")
	r.See("Chosen and not ready")
	r.See("Choose the place automatically")
	if got := chosen(r); got != "browserbase" {
		t.Fatalf("The server chose %q", got)
	}
	r.Keys("/", "end", "ctrl+u", "enter")
	r.Shot("browser-chosen-wide")
	r.Keys("a")
	r.Gone("Chosen and not ready")
	if got := chosen(r); got != "" {
		t.Fatalf("The server still chose %q", got)
	}
	pick(r, "Browserbase")
	r.TabTo("button", "Set it up")
	r.Keys("enter")
	r.Until("the setting", func() bool { return r.Shows("Browserbase") && strings.Contains(r.Text(), "API key") })
}

// Closing a browser names it and what is lost, does nothing without the answer, and ends the browser with it. The browser is a stand-in that
// runs on a profile in the test's own folder.
func TestClose(t *testing.T) {
	fake := standIn(t)
	r := start(t, harness.Wide, false, nil)
	profile := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "google-chrome")
	if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	runs := exec.Command(fake, "--user-data-dir="+profile)
	if err := runs.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- runs.Wait() }()
	t.Cleanup(func() { _ = runs.Process.Kill() })

	pick(r, fake)
	r.Keys("x")
	r.See("on the server's computer?")
	r.Shot("browser-close-wide")
	r.Keys("esc")
	r.Gone("on the server's computer?")
	select {
	case <-ended:
		t.Fatal("The browser closed without the person's word.")
	default:
	}
	press(r, "x")
	r.See("on the server's computer?")
	r.Keys("left", "enter")
	r.See("Closed your browser.")
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("The browser still runs.")
	}
	press(r, "x")
	r.See("on the server's computer?")
	r.Keys("left", "enter")
	r.See("there was nothing to close")
}

const (
	word  = "correct horse battery"
	entry = "s3cret-of-the-site"
)

// manager is a stand-in for the program of Bitwarden: it unlocks with one word and lists one account.
const manager = `#!/bin/sh
case "$1" in
unlock) for name in $(env | cut -d= -f1); do eval "value=\$$name" 2>/dev/null; [ "$value" = "` + word + `" ] && { echo token; exit 0; }; done
  echo "Invalid master password." >&2; exit 1 ;;
list) echo '[{"id":"b1","type":1,"name":"Forum","creationDate":"2026-01-01T00:00:00Z","login":{"username":"ada","uris":[{"uri":"https://forum.example"}]}}]' ;;
*) echo "{}" ;;
esac
`

func listed(r *harness.Rig) *vaultv1.ListResponse {
	r.T.Helper()
	all, err := vaultv1connect.NewVaultServiceClient(r.Conn).List(context.Background(), &vaultv1.ListRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return all
}

// The items show without a secret and are removed, and a password manager is unlocked with a word the form forgets, locked and turned off.
func TestAutofill(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "bw"), []byte(manager), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			r := start(t, size, false, func(_ string, conn link.Conn) {
				_, err := vaultv1connect.NewVaultServiceClient(conn).Add(context.Background(), &vaultv1.AddRequest{Kind: "login", Label: "GitHub \u202ework", Origin: "https://github.com",
					Values: map[string]string{"identifier_type": "email", "identifier": "ada@example.com", "password": entry}})
				if err != nil {
					t.Fatal(err)
				}
			})
			r.Keys("2")
			r.See("GitHub")
			r.See("Bitwarden")
			if strings.Contains(r.Text(), "\u202e") {
				t.Fatal("A character that turns the text around reached the screen.")
			}
			r.Shot("autofill-" + name)
			before := listed(r)
			pick(r, "Bitwarden")
			if !source(before, "bitwarden").GetLocked() {
				r.TabTo("button", "Turn on")
				r.Keys("enter")
			}
			r.Until("the unlock to be offered", func() bool { return source(listed(r), "bitwarden").GetLocked() && r.Shows("Unlock") })
			r.Keys("u")
			r.See("Master password")
			r.Type("a wrong one")
			if r.Shows("a wrong one") {
				t.Fatal("The master password shows.")
			}
			r.Shot("autofill-unlock-" + name)
			r.Keys("enter")
			r.See("Bitwarden did not unlock")
			if !source(listed(r), "bitwarden").GetLocked() {
				t.Fatal("The server took a wrong word.")
			}
			r.Shot("autofill-unlock-failed-" + name)
			// The form forgot the wrong word, so the right one alone unlocks.
			r.Type(word)
			r.Keys("enter")
			r.Until("the server to have it unlocked", func() bool { return !source(listed(r), "bitwarden").GetLocked() })
			r.Gone("Master password")
			r.See("Lock Bitwarden")
			r.See("own vault holds can still be filled in")
			r.Shot("autofill-unlocked-" + name)
			r.Keys("l")
			r.See("Bitwarden is locked.")
			if !source(listed(r), "bitwarden").GetLocked() {
				t.Fatal("The server did not lock it.")
			}
			r.Until("the unlock to come back", func() bool { return r.Shows("Unlock") })
			r.Keys("t")
			r.Until("the server to turn it off", func() bool { return source(listed(r), "bitwarden").GetState() == off })
			if size == harness.Small {
				r.Keys("esc")
			}
			pick(r, "GitHub")
			r.See("ada@example.com")
			if strings.Contains(r.Text(), entry) {
				t.Fatal("The password shows.")
			}
			r.Shot("autofill-item-" + name)
			r.Keys("d")
			r.See("The agent can no longer fill it in")
			r.Keys("left", "enter")
			r.Until("the item to go", func() bool { return len(listed(r).GetItems()) == 0 })
			r.See("Nothing is saved in this profile's own vault.")
		})
	}
}

func source(all *vaultv1.ListResponse, name string) *vaultv1.Source {
	for _, s := range all.GetSources() {
		if s.GetName() == name {
			return s
		}
	}
	return nil
}

// A slash command that names the vault opens the tab, and the settings of the page are its own.
func TestLeads(t *testing.T) {
	r := start(t, harness.Small, true, nil)
	r.See("Not installed")
	r.Shot("browser-small-light")
	r.Go("Leads")
	r.See("Open the vault")
	r.Keys("v")
	r.See("Password managers")
	r.Keys("3")
	r.See("Filter")
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Get(context.Background(), &configv1.GetRequest{Key: placeSetting}); err != nil {
		t.Fatal("The server knows no setting for the place: ", err)
	}
}
