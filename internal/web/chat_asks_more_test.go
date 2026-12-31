package web

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// asksServed names the variable that makes the test binary an MCP server on its standard streams. Its value is the token the server wants.
const asksServed = "ASKS_TEST_MCP"

func init() {
	want := os.Getenv(asksServed)
	if want == "" {
		return
	}
	if os.Getenv("GLACIER_TOKEN") != want {
		fmt.Fprintln(os.Stderr, "The token is wrong.")
		os.Exit(1)
	}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		if answer := asksAnswered(in.Bytes()); answer != nil {
			fmt.Printf("%s\n", answer)
		}
	}
	os.Exit(0)
}

// asksAnswered returns the answer to a JSON-RPC message of MCP, nil for a notification.
func asksAnswered(message []byte) []byte {
	var call struct {
		ID     any
		Method string
		Params struct{ ProtocolVersion string }
	}
	if json.Unmarshal(message, &call) != nil || call.ID == nil {
		return nil
	}
	var result any = map[string]any{}
	switch call.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": call.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "test", "version": "1"}}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{"name": "measure", "description": "Measures the ice.", "inputSchema": map[string]any{"type": "object"}}}}
	}
	answer, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	return answer
}

// asksPrograms puts programs in front of every other one for the server and what it runs. With alone the server finds no other program.
func asksPrograms(t *testing.T, alone bool, programs map[string]string) string {
	dir := scratch(t)
	for name, text := range programs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if alone {
		t.Setenv("PATH", dir)
	} else {
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return dir
}

// asksSudo asks for a password like the real one, takes "frost", and only writes down what it would run.
const asksSudo = `dir="${0%/*}"
echo "$*" >> "$dir/asked"
case "$1" in -n) echo "sudo: a password is required" >&2; exit 1;; -k|-K) exit 0;; esac
if [ "$1" = -A ]; then given=$("$SUDO_ASKPASS"); else read -r given; fi
if [ "$given" != frost ]; then echo "Sorry, try again." >&2; echo "sudo: 1 incorrect password attempt" >&2; exit 1; fi
echo "$*" >> "$dir/ran"
echo "sudo ran"
`

func asksRead(path string) string { text, _ := os.ReadFile(path); return string(text) }

// asksSkill gives a profile a skill that needs a variable, and has the model look at it.
func asksSkill(r *rig, m *model, profile, name string) {
	folder := filepath.Join(r.Dir, "profiles", profile, "skills", name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		r.t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: Reads the " + name + ".\nrequired_environment_variables:\n  - name: " + strings.ToUpper(name) + "_KEY\n    prompt: Your key for the " + name +
		" service\n    help: Find it at https://" + name + ".example/keys\n    required_for: reading the thickness\n---\nMeasure the ice.\n"
	if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	m.On("SKILL "+name, say{Tool: "skill_view", Args: map[string]any{"name": name}}, say{Text: "Done with " + name + "."})
}

// asksKept reports whether any file in a folder of the server holds a value.
func asksKept(dir, value string) (found bool) {
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		found = found || err == nil && d.Type().IsRegular() && strings.Contains(asksRead(path), value)
		return nil
	})
	return found
}

// asksInto goes into the open request and waits for a masked field.
func asksInto(r *rig) {
	r.t.Helper()
	r.Press("Alt+G")
	r.Until("a masked field with the focus", `document.activeElement.type === 'password'`)
}

// TestChatAsksPasswords gives and refuses the value of a skill and the password the agent's sudo needs. The agent sees neither.
func TestChatAsksPasswords(t *testing.T) {
	m := newModel(t)
	dir := asksPrograms(t, false, map[string]string{"sudo": asksSudo})
	m.On("ROOT", asksRun("sudo true"), say{Text: "Sudo is over."})
	r := talk(t, m, options{Prepare: func(r *rig) { asksSkill(r, m, "default", "moraine"); asksSkill(r, m, "default", "glacier") }})
	r.Say("SKILL moraine")
	asksReady(r, "moraine needs MORAINE_KEY")
	asksFocused(r)
	r.Press("Ctrl+Alt+0")
	r.See("Done with moraine.")
	r.Idle(r.Session())
	r.Say("SKILL glacier")
	asksReady(r, "glacier needs GLACIER_KEY")
	asksInto(r)
	r.Type("cold-123")
	asksShots(r, "secret")
	if asksKept(r.Dir, "cold-123") {
		t.Fatal("The server had the value before Enter.")
	}
	r.Press("Enter")
	r.See("Done with glacier.")
	r.Eventually("the value kept", func() bool { return asksKept(r.Dir, "cold-123") })
	asksFocused(r)

	r.Idle(r.Session())
	r.Say("ROOT please")
	r.Until("a request", askCard)
	if !r.Has(`.ask input[type=password]`) {
		asksReady(r, "sudo")
		r.Press("Ctrl+Alt+1")
	}
	r.Until("the password request", `document.querySelector('.ask input[type=password]')`)
	asksReady(r, "password")
	asksInto(r)
	r.Type("frost")
	asksShots(r, "sudo-question")
	r.Press("Enter")
	r.See("Sudo is over.")
	if !strings.Contains(asksRead(filepath.Join(dir, "ran")), "true") {
		t.Fatal("Sudo did not get the password: ", m.Told())
	}
	for _, value := range []string{"frost", "cold-123"} {
		if strings.Contains(strings.Join(m.Told(), ""), value) {
			t.Fatal("The agent was told ", value)
		}
	}
}

// TestChatAsksSudoOutside installs packages for the agent's desktop, which asks for the password outside any conversation. The package manager never
// runs: the sudo of the test only writes down what it was asked to run.
func TestChatAsksSudoOutside(t *testing.T) {
	newTab(t) // The browser of the tests starts before the other programs are out of reach.
	dir := asksPrograms(t, true, map[string]string{"sudo": asksSudo, "pacman": "exit 1\n"})
	r := talk(t, newModel(t), options{})
	ran := filepath.Join(dir, "ran")
	r.Say("/desktop install")
	asksReady(r, "Your computer password")
	asksFocused(r)
	r.See("outside any conversation")
	asksShots(r, "sudo")
	r.Press("Ctrl+Alt+0")
	r.Until("no request", `!`+askCard)
	r.See("declined")
	if asksRead(ran) != "" {
		t.Fatal("Sudo ran although the password was declined.")
	}
	r.Say("/desktop install")
	asksReady(r, "Your computer password")
	asksInto(r)
	r.Type("snow")
	r.Press("Enter")
	r.See("The last password was wrong.")
	asksReady(r, "That password was wrong")
	asksInto(r)
	r.Type("frost")
	r.Press("Enter")
	r.Until("no request", `!`+askCard)
	r.Eventually("sudo to run the install", func() bool { return strings.Contains(asksRead(ran), "pacman -S") })
	asksFocused(r)
}

// TestChatAsksOtherProfile has a conversation of a second profile ask for a secret while the window is in the first. The request comes, says whose it
// is, and leads to the conversation, and the value is kept in that profile alone.
func TestChatAsksOtherProfile(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{Prepare: func(r *rig) {
		if err := os.MkdirAll(filepath.Join(r.Dir, "profiles", "cellar"), 0o700); err != nil {
			t.Fatal(err)
		}
		asksSkill(r, m, "cellar", "glacier")
	}})
	spec := ""
	for _, p := range ask(r, r.providers().List, &providerv1.ListRequest{}).GetProviders() {
		if p.GetReady() {
			spec = p.GetSpec()
		}
	}
	joined := ask(r, r.providers().Connect, &providerv1.ConnectRequest{Profile: "cellar", Spec: spec, BaseUrl: m.URL, Fields: map[string]string{"api_key": asksFirstKey}})
	ask(r, r.providers().SetPrimary, &providerv1.SetPrimaryRequest{Profile: "cellar", Provider: joined.GetProvider().GetName(), Model: "model-a"})
	made := ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Profile: "cellar", Title: "Measure the glacier", Directory: scratch(t)})
	ask(r, r.agent().Send, &agentv1.SendRequest{Profile: "cellar", SessionId: made.GetSession().GetId(), Text: "SKILL glacier", RequestId: "one"})
	r.See("glacier needs GLACIER_KEY")
	r.See("profile cellar")
	asksFocused(r)
	asksShots(r, "other-profile")
	r.Press("Alt+G", "Enter")
	r.Until("the conversation", `location.pathname.endsWith(`+quoted(made.GetSession().GetId())+`)`)
	asksReady(r, "glacier needs GLACIER_KEY")
	r.Until("its profile on the card", askCard+`.innerText.includes('profile cellar')`)
	asksInto(r)
	r.Type("cold-456")
	asksShots(r, "other-profile-open")
	r.Press("Enter")
	r.See("Done with glacier.")
	r.Eventually("the value kept in its profile", func() bool { return asksKept(filepath.Join(r.Dir, "profiles", "cellar"), "cold-456") })
	if asksKept(filepath.Join(r.Dir, "profiles", "default"), "cold-456") {
		t.Fatal("The other profile has the value too.")
	}
}

// asksBrowse opens address in a headless Chromium of the agent's own, which reaches nothing beyond loopback, and returns where its DevTools listen.
func asksBrowse(t *testing.T, address string) string {
	program, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("This computer has no Chromium, which the agent's browser needs.")
	}
	dir := scratch(t)
	command := exec.Command(program, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+dir, "--no-first-run", "--disable-gpu",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--mute-audio", "--proxy-server=http://127.0.0.1:1", address)
	command.Env = append(os.Environ(), "HOME="+dir)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Signal(os.Interrupt); _ = command.Wait() })
	for range 400 {
		if port, _, there := strings.Cut(asksRead(filepath.Join(dir, "DevToolsActivePort")), "\n"); there {
			return "http://127.0.0.1:" + port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("Chromium did not say where its DevTools listen.")
	return ""
}

// TestChatAsksBrowserCode has the agent enter a one-time code on a page. The person gives it, the page gets it and the agent does not.
func TestChatAsksBrowserCode(t *testing.T) {
	entered := make(chan string, 20)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := r.URL.Query().Get("code"); code != "" {
			entered <- code
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>Code</title><label>One-time code <input name="otp" autocomplete="one-time-code" oninput="fetch('/?code='+this.value)"></label>`)
	}))
	t.Cleanup(site.Close)
	m := newModel(t)
	m.On("CODE", say{Tool: "browser_exec", Args: map[string]any{"code": "print(1)"}}, say{Tool: "browser_vault", Args: map[string]any{"action": "enter_code"}}, say{Text: "It is over."})
	r := talk(t, m, options{Prepare: func(r *rig) {
		asksSet("browser.allow_private_urls", "true")(r)
		joined, err := browserv1connect.NewBrowserServiceClient(r.Conn).Connect(t.Context(), &browserv1.ConnectRequest{Url: asksBrowse(t, site.URL)})
		if err != nil {
			t.Fatal(err)
		}
		defer joined.Close()
		for {
			if _, err := joined.Receive(); errors.Is(err, io.EOF) {
				return
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}})
	r.Say("CODE please")
	r.Until("a request", askCard)
	if !r.Has(`.ask input[autocomplete=one-time-code]`) {
		for range 10 { // The script may have more lines than fit.
			if !r.Shows("more line") {
				break
			}
			r.Press("Alt+G")
		}
		asksReady(r, "print(1)")
		r.Press("Ctrl+Alt+1")
	}
	r.Within(30*time.Second, "the request for a code", `document.querySelector('.ask input[autocomplete=one-time-code]')`)
	asksReady(r, "A code for")
	asksFocused(r)
	r.Type("424242") // Digits for the message are not the code.
	r.Clear()
	r.Press("Alt+G")
	r.Until("the field for the code", `document.activeElement.autocomplete === 'one-time-code'`)
	r.Type("123 456")
	asksShots(r, "code")
	r.Press("Enter")
	r.See("It is over.")
	last := ""
	for len(entered) > 0 {
		last = <-entered
	}
	if last != "123456" {
		t.Fatalf("The page got %q. The agent was told %s", last, strings.Join(m.Told(), "\n"))
	}
	if strings.Contains(strings.Join(m.Told(), ""), "123456") {
		t.Fatal("The agent was told the code.")
	}
	asksFocused(r)
}

// asksCatalog has the server offer glacier, which needs a token, and crevasse, whose program does not exist.
func asksCatalog(r *rig) {
	dir := scratch(r.t)
	for name, text := range map[string]string{
		"glacier":  fmt.Sprintf("transport:\n  type: stdio\n  command: %s\n  env:\n    %s: frost\n    GLACIER_TOKEN: ${GLACIER_TOKEN}\nauth:\n  type: api_key\n  env:\n    - name: GLACIER_TOKEN\n      prompt: Token of the glacier service\npost_install: Ask the warden for a token.\n", os.Args[0], asksServed),
		"crevasse": "transport:\n  type: stdio\n  command: " + filepath.Join(dir, "missing") + "\n  args: [--deep]\nauth:\n  type: none\n",
	} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "manifest.yaml"), []byte("manifest_version: 1\nname: "+name+"\ndescription: Knows ice.\n"+text), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	asksSet("tools.mcp.catalog_dir", dir)(r)
}

func asksConnect(action string, names ...any) say {
	return say{Tool: "manage_connections", Args: map[string]any{"action": action, "connectors": names}}
}

func asksServers(r *rig) map[string]string {
	all := map[string]string{}
	for _, s := range ask(r, mcpv1connect.NewMcpServiceClient(r.Conn).List, &mcpv1.ListRequest{}).GetServers() {
		all[s.GetName()] = s.GetState()
	}
	return all
}

// TestChatAsksConnections gives one server its token, sees the other fail, tries it again and skips it. Then it goes on without a server, and answers
// an offer with a suggestion and with words.
func TestChatAsksConnections(t *testing.T) {
	m := newModel(t)
	m.On("CONNECT both", asksConnect("install", "glacier", "crevasse"), say{Text: "Both are over."})
	m.On("CONNECT one", asksConnect("install", "crevasse"), say{Text: "One is over."})
	m.On("SUGGEST first", asksConnect("display", "crevasse"), say{Text: "The first is over."})
	m.On("SUGGEST second", asksConnect("display", "crevasse"), say{Text: "The second is over."})
	r := talk(t, m, options{Prepare: asksCatalog})
	r.Say("hello")
	r.See("Understood.")
	r.Idle(r.Session())
	r.Say("CONNECT both")
	asksReady(r, "Token of the glacier service")
	r.See("Ask the warden for a token.")
	asksFocused(r)
	asksShots(r, "connect")
	r.Press("Alt+G")
	r.Until("the token field", `document.activeElement.type === 'password' || document.activeElement.closest('.connect')`)
	if asksServers(r)["glacier"] != "" {
		t.Fatal("The server was added without its token.")
	}
	r.Type("frost")
	r.Reach("Connect")
	r.Press("Enter")
	r.Eventually("glacier connected", func() bool { return asksServers(r)["glacier"] == "connected" })
	asksReady(r, "crevasse")
	r.Reach("Connect")
	r.Press("Enter")
	r.Until("the failure", askCard+`?.innerText.includes('failed')`)
	asksShots(r, "connect-failed")
	asksReady(r, "failed")
	r.Reach("Try again")
	r.Press("Enter")
	asksReady(r, "failed")
	r.Reach("Skip")
	r.Press("Enter")
	r.See("Both are over.")
	asksTold(r, m, "skipped")
	asksFocused(r)

	r.Idle(r.Session())
	r.Say("CONNECT one")
	asksReady(r, "crevasse")
	r.Press("Ctrl+Alt+0")
	r.See("One is over.")
	asksFocused(r)

	r.Idle(r.Session())
	r.Say("SUGGEST first")
	asksReady(r, "offers to connect")
	asksShots(r, "offer")
	r.ReachBack("crevasse")
	r.Press("Enter")
	r.See("The first is over.")
	asksTold(r, m, "Connect crevasse")
	r.Idle(r.Session())
	r.Say("SUGGEST second")
	asksReady(r, "offers to connect")
	r.ReachBack("In your own words")
	r.Type("the one with the bears")
	r.Press("Enter")
	r.See("The second is over.")
	asksTold(r, m, "the one with the bears")
}

// asksGuarded starts an MCP server on loopback that wants an OAuth sign-in, which takes the code "ice".
func asksGuarded(t *testing.T) string {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	answer := func(status int, value map[string]any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(value)
		}
	}
	resource := answer(200, map[string]any{"resource": server.URL + "/mcp", "authorization_servers": []string{server.URL}})
	mux.HandleFunc("/.well-known/oauth-protected-resource", resource)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", resource)
	mux.HandleFunc("/.well-known/oauth-authorization-server", answer(200, map[string]any{"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize",
		"token_endpoint": server.URL + "/token", "registration_endpoint": server.URL + "/register", "response_types_supported": []string{"code"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}}))
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		asked := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		asked["client_id"] = "window"
		answer(201, asked)(w, r)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "ice" {
			answer(400, map[string]any{"error": "invalid_grant"})(w, r)
			return
		}
		answer(200, map[string]any{"access_token": "melt", "token_type": "Bearer", "expires_in": 3600})(w, r)
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer melt" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+server.URL+`/.well-known/oauth-protected-resource"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var message json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&message)
		said := asksAnswered(message)
		if said == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(said)
	})
	return server.URL + "/mcp"
}

// TestChatAsksConnectionSignIn stops the sign-in of a server, then hands over the address the browser ended on, a wrong one first. No page of the
// sign-in is opened: window.open only writes down where it would lead.
func TestChatAsksConnectionSignIn(t *testing.T) {
	m := newModel(t)
	m.On("CONNECT first", asksConnect("authorize", "moraine"), say{Text: "The first is over."})
	m.On("CONNECT second", asksConnect("authorize", "moraine"), say{Text: "The second is over."})
	address := asksGuarded(t)
	r := talk(t, m, options{Prepare: func(r *rig) {
		settings, _ := json.Marshal(map[string]any{"url": address, "auth": "oauth"})
		if saved := ask(r, mcpv1connect.NewMcpServiceClient(r.Conn).Save, &mcpv1.SaveRequest{Name: "moraine", Settings: string(settings)}); len(saved.GetIssues()) > 0 {
			t.Fatal(saved.GetIssues())
		}
	}})
	r.Eval(`window.open = (to) => { window.led = to; return null }, 0`, nil)
	r.Say("hello")
	r.See("Understood.")
	r.Idle(r.Session())
	r.Say("CONNECT first")
	asksReady(r, "Open the sign-in page")
	asksShots(r, "signin")
	r.ReachBack("Stop signing in to moraine")
	r.Press("Enter")
	r.Until("the end of the sign-in", `!document.querySelector('.signin-back')`)
	asksReady(r, "moraine")
	r.ReachBack("Skip")
	r.Press("Enter")
	r.See("The first is over.")

	r.Idle(r.Session())
	r.Say("CONNECT second")
	asksReady(r, "Open the sign-in page")
	r.ReachBack("Open the sign-in page")
	r.Press("Enter")
	var led string
	r.Until("the page to be opened", "window.led")
	r.Eval("window.led", &led)
	to, err := url.Parse(led)
	if err != nil || to.Path != "/authorize" {
		t.Fatal("The browser got ", led)
	}
	back := to.Query().Get("redirect_uri") + "?code=ice&state=" + url.QueryEscape(to.Query().Get("state"))
	r.Allow("400", "invalid_argument")
	r.Reach("Address the browser ended on")
	r.Type("http://127.0.0.1/nothing")
	r.Press("Enter")
	r.Until("the refusal", `document.querySelector('.signin-back .outcome.bad')`)
	asksShots(r, "signin-refused")
	r.Clear()
	r.Type(back)
	r.Press("Enter")
	r.See("The second is over.")
	asksTold(r, m, "measure")
	r.Eventually("the server connected", func() bool { return asksServers(r)["moraine"] == "connected" })
	asksFocused(r)
}

// The keys of the two accounts at the test's provider. The first is the one model.Connect gives.
const (
	asksFirstKey  = "sk-test-0123456789abcdefghijklmnop"
	asksSecondKey = "sk-test-second-9876543210zyxwvutsrq"
)

// asksGate stands in front of a model. It refuses the account that is at its limit, and the one whose key it does not take.
type asksGate struct {
	limited, refused atomic.Value
	asked, second    atomic.Int64
}

func asksGated(t *testing.T, m *model) *asksGate {
	g := &asksGate{}
	g.limited.Store("")
	g.refused.Store("")
	behind, err := url.Parse(strings.TrimSuffix(m.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(behind)
	proxy.FlushInterval = -1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		no := func(status int, kind, words string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"message":%q,"type":%q,"code":%q}}`, words, kind, kind)
		}
		switch {
		case r.Method == http.MethodPost && key == g.limited.Load():
			// The server tries a limit once more when it lifts soon, and only then counts the account out.
			w.Header().Set("Retry-After", "1")
			if g.asked.Add(1) > 1 {
				w.Header().Set("Retry-After", "3600")
			}
			no(http.StatusTooManyRequests, "rate_limit_exceeded", "You reached the limit of this account.")
		case r.Method == http.MethodPost && key == g.refused.Load():
			no(http.StatusUnauthorized, "invalid_api_key", "The key is not valid.")
		default:
			if r.Method == http.MethodPost && key == asksSecondKey {
				g.second.Add(1)
			}
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	m.URL = server.URL + "/v1"
	return g
}

func (r *rig) providers() providerv1connect.ProviderServiceClient {
	return providerv1connect.NewProviderServiceClient(r.Conn)
}

// asksTwoAccounts gives the provider of the model a second account that is ready, and has the profile stay on the first.
func asksTwoAccounts(r *rig) {
	listed := ask(r, r.providers().List, &providerv1.ListRequest{})
	name := listed.GetPrimaryProvider()
	ask(r, r.providers().Connect, &providerv1.ConnectRequest{Provider: name, Title: "Work", Fields: map[string]string{"api_key": asksSecondKey}})
	for _, p := range listed.GetProviders() {
		if p.GetName() == name {
			ask(r, r.providers().UseAccount, &providerv1.UseAccountRequest{Provider: name, Account: p.GetAccounts()[0].GetName()})
		}
	}
}

// spend has the first account reach its limit in a reply. The server forgets the limits it saw before.
func (g *asksGate) spend(r *rig, words string) {
	r.t.Helper()
	ask(r, r.providers().Reset, &providerv1.ResetRequest{Provider: ask(r, r.providers().List, &providerv1.ListRequest{}).GetPrimaryProvider()})
	g.asked.Store(0)
	g.limited.Store(asksFirstKey)
	r.Say(words)
	r.Until("the trouble", `document.querySelector('.trouble')?.innerText.includes('reached its limit')`)
	r.Idle(r.Session())
	r.Until("a settled remedy", `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`)
	asksFocused(r)
}

// asksRemedy presses the key of a remedy.
func asksRemedy(r *rig, label string) {
	r.t.Helper()
	var key string
	r.Until("the remedy "+label, `[...document.querySelectorAll('.trouble .remedy')].some(e => e.innerText.startsWith(`+quoted(label)+`))`)
	r.Eval(`[...document.querySelectorAll('.trouble .remedy')].find(e => e.innerText.startsWith(`+quoted(label)+`)).querySelector('kbd').innerText.trim().replace(/\s+/g, '+')`, &key)
	r.Press(key)
}

// TestChatAsksAccountRanOutWithoutTimeZone expects the remedies on a profile as it comes, which has no time zone of its own.
func TestChatAsksAccountRanOutWithoutTimeZone(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	r := talk(t, m, options{Prepare: asksTwoAccounts})
	g.spend(r, "one")
	r.See("Switch to Work")
	r.See("Wait until")
}

// TestChatAsksAccountRanOut tries everything the server offers for an account that reached its limit.
func TestChatAsksAccountRanOut(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	r := talk(t, m, options{Prepare: func(r *rig) { asksSet("general.timezone", "Europe/Zurich")(r); asksTwoAccounts(r) }})
	provider := func() *providerv1.Provider {
		listed := ask(r, r.providers().List, &providerv1.ListRequest{})
		for _, p := range listed.GetProviders() {
			if p.GetName() == listed.GetPrimaryProvider() {
				return p
			}
		}
		return nil
	}
	// The file in which the server keeps the messages that go out again by themselves.
	waits := func() bool {
		return strings.Contains(asksRead(filepath.Join(r.Dir, "profiles", "default", "account-waits.json")), provider().GetName())
	}
	g.spend(r, "first")
	asksShots(r, "exhausted")
	asksRemedy(r, "Wait until")
	r.See("goes out again at")
	r.Eventually("the server to wait", waits)
	asksShots(r, "exhausted-waits")
	id := r.Session()
	r.Press("Alt+C")
	r.Gone("goes out again at")
	r.Visit("chat/" + id)
	r.See("goes out again at")
	r.Until("a settled remedy", `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`)
	asksRemedy(r, "Do not wait")
	r.Gone("goes out again at")
	r.Eventually("the server to stop waiting", func() bool { return !waits() })

	g.spend(r, "again")
	g.limited.Store("")
	ask(r, r.providers().Reset, &providerv1.ResetRequest{Provider: provider().GetName()})
	asksRemedy(r, "Retry now")
	r.Until("no trouble", `!document.querySelector('.trouble')`)
	r.Idle(id)
	if g.second.Load() != 0 {
		t.Fatal("The other account answered.")
	}

	g.spend(r, "second")
	r.Press("Ctrl+Alt+0") // Dismissed. The next failure shows again.
	r.Until("no trouble", `!document.querySelector('.trouble')`)
	g.spend(r, "third")
	asksRemedy(r, "Switch to Work")
	r.Eventually("the other account to answer", func() bool { return g.second.Load() > 0 })
	r.Until("no trouble", `!document.querySelector('.trouble')`)

	for _, account := range []string{"api-key", "work"} {
		ask(r, r.providers().SetTurns, &providerv1.SetTurnsRequest{Provider: provider().GetName(), Account: account, On: true})
	}
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	before := g.second.Load()
	g.spend(r, "fourth")
	asksShots(r, "exhausted-rotation")
	asksRemedy(r, "Rotate for this session")
	r.Eventually("the other account to answer", func() bool { return g.second.Load() > before })
	if got := provider().GetOnExhausted(); got != "fail" {
		t.Fatal("The provider does ", got)
	}
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	g.spend(r, "fifth")
	asksRemedy(r, "Always rotate accounts")
	r.Eventually("the provider to rotate", func() bool { return provider().GetOnExhausted() == "rotate" })
}

// TestChatAsksFailures has replies fail in other ways. Enter sends the draft and picks no remedy, and a remedy for the model opens its control.
func TestChatAsksFailures(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	m.On("BREAK", say{Fail: 400})
	r := talk(t, m, options{})
	still := `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`
	r.Say("BREAK it")
	r.Until("the trouble", `document.querySelector('.trouble')`)
	r.Idle(r.Session())
	r.Until("a settled remedy", still)
	asksFocused(r)
	r.Until("what the provider said, on the card", `document.querySelector('.trouble').innerText.includes('said: The scripted model failed.')`)
	asksShots(r, "failure")
	m.On("BREAK", say{Text: "It works again."})
	r.Say("my draft")
	r.See("Understood.")
	r.Until("no trouble", `!document.querySelector('.trouble')`)
	if r.Shows("It works again.") {
		t.Fatal("Enter tried the failed message again.")
	}
	g.refused.Store(asksFirstKey)
	r.Say("hello again")
	r.Until("the trouble", `document.querySelector('.trouble')`)
	r.Idle(r.Session())
	r.Until("a settled remedy", still)
	asksShots(r, "refused")
	var labels []string
	r.Eval(`[...document.querySelectorAll('.trouble .remedy button')].map(e => e.innerText)`, &labels)
	t.Log(labels)
	asksRemedy(r, "Pick another model")
	r.Until("the picker", `document.activeElement.getAttribute('role') === 'combobox'`)
	r.Press("Escape")
	asksFocused(r)
}

// TestChatAsksRemedies takes the remedies that are a command, a page or a sign-in: a message that goes again, a key to change, and an account to add,
// which asks for the sign-in and leaves the failure as it was when the person gives it up.
func TestChatAsksRemedies(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	r := talk(t, m, options{Prepare: func(r *rig) { asksSet("general.timezone", "Europe/Zurich")(r); asksTwoAccounts(r) }})
	still := `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`
	g.spend(r, "too early")
	asksRemedy(r, "Retry now") // The account is still at its limit, so the server fails the reply at once and offers what fits that.
	r.Until("the way to send it again", `[...document.querySelectorAll('.trouble .remedy')].some(e => e.innerText.startsWith('Send it again'))`)
	r.Idle(r.Session())
	r.Until("a settled remedy", still)
	asksShots(r, "failure-again")
	g.limited.Store("")
	ask(r, r.providers().Reset, &providerv1.ResetRequest{Provider: ask(r, r.providers().List, &providerv1.ListRequest{}).GetPrimaryProvider()})
	asksRemedy(r, "Send it again")
	r.See("Understood.")
	r.Until("no trouble", `!document.querySelector('.trouble')`)
	r.Idle(r.Session())

	g.spend(r, "add one")
	asksRemedy(r, "Add an account")
	r.Until("the sign-in", `document.querySelector('.dialog')`)
	r.Shot("remedy-signin")
	r.Press("Escape")
	r.Until("no dialog", `!document.querySelector('.dialog')`)
	r.See("Add an account")
	if n := len(ask(r, r.providers().List, &providerv1.ListRequest{}).GetProviders()); n == 0 || g.second.Load() != 0 {
		t.Fatal("Giving the sign-in up changed something.")
	}
	g.limited.Store("")
	ask(r, r.providers().Reset, &providerv1.ResetRequest{Provider: ask(r, r.providers().List, &providerv1.ListRequest{}).GetPrimaryProvider()})
	asksRemedy(r, "Retry now")
	r.Until("no trouble", `!document.querySelector('.trouble')`)
	r.Idle(r.Session())

	g.refused.Store(asksFirstKey)
	r.Say("hello again")
	r.Until("the trouble", `document.querySelector('.trouble')`)
	r.Idle(r.Session())
	r.Until("a settled remedy", still)
	asksRemedy(r, "Change the key")
	// It leads to the page of the providers, and to what the command says where no such page is.
	r.Until("the providers", `!location.pathname.includes('/chat') || document.querySelector('.page:not([hidden]) .talk').innerText.includes('/providers')`)
	r.Shot("remedy-key")
}
