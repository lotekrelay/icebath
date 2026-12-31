package asks_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// served names the variable that makes the test binary an MCP server. Its value is the token the server wants in GLACIER_TOKEN.
const served = "ASKS_TEST_MCP"

// serve answers MCP on the standard streams until they close.
func serve() {
	if os.Getenv("GLACIER_TOKEN") != os.Getenv(served) {
		fmt.Fprintln(os.Stderr, "The token is wrong.")
		os.Exit(1)
	}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		if answer := answered(in.Bytes()); answer != nil {
			fmt.Printf("%s\n", answer)
		}
	}
}

// answered returns the answer to a JSON-RPC message of MCP, nil for a notification.
func answered(message []byte) []byte {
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

// catalog has the server offer glacier, which needs a token, and crevasse, whose program does not exist.
func catalog(t *testing.T) func(string, link.Conn) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"glacier":  fmt.Sprintf("transport:\n  type: stdio\n  command: %s\n  env:\n    %s: frost\n    GLACIER_TOKEN: ${GLACIER_TOKEN}\nauth:\n  type: api_key\n  env:\n    - name: GLACIER_TOKEN\n      prompt: Token of the glacier service\npost_install: Ask the warden for a token.\n", os.Args[0], served),
		"crevasse": "transport:\n  type: stdio\n  command: " + filepath.Join(dir, "missing") + "\n  args: [--deep, --seed=" + strings.Repeat("0123456789", 20) + "END]\nauth:\n  type: none\n",
	} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "manifest.yaml"), []byte("manifest_version: 1\nname: "+name+"\ndescription: Knows ice.\n"+text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return set(t, "tools.mcp.catalog_dir", dir)
}

func connect(action string, names ...any) harness.Say {
	return harness.Say{Tool: "manage_connections", Args: map[string]any{"action": action, "connectors": names}}
}

// servers returns the state of each MCP server of the profile.
func servers(t *testing.T, r *harness.Rig) map[string]string {
	listed, err := mcpv1connect.NewMcpServiceClient(r.Conn).List(background(t), &mcpv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, s := range listed.GetServers() {
		all[s.GetName()] = s.GetState()
	}
	return all
}

// begun starts a conversation, so the window follows its prompts, and has the agent ask.
func begun(r *harness.Rig, words string) {
	r.T.Helper()
	send(r, "hello")
	over(r, "Understood.")
	send(r, words)
}

// row waits until a row of the open prompt is in a state the server wrote after seq, and returns the seq of that.
func row(r *harness.Rig, name, state string, seq int32) (at int32) {
	r.T.Helper()
	r.Until(name+" to be "+state, func() bool {
		for _, w := range r.Root().Read(r.Link.Waiting()) {
			for _, t := range w.Connection.GetTargets() {
				if at = w.Connection.GetSeq(); at > seq && t.GetName() == name && t.GetState() == state {
					return true
				}
			}
		}
		return false
	})
	return at
}

// TestConnections gives one server its token, sees the other fail, tries it again and skips it. Then it goes on without a server, and
// answers a prompt that offers servers with a suggestion, and with words.
func TestConnections(t *testing.T) {
	model := harness.NewModel(t)
	model.On("CONNECT both", connect("install", "glacier", "crevasse"), harness.Say{Text: "Both are over."})
	model.On("CONNECT one", connect("install", "crevasse"), harness.Say{Text: "One is over."})
	model.On("SUGGEST first", connect("display", "crevasse"), harness.Say{Text: "The first is over."})
	model.On("SUGGEST second", connect("display", "crevasse"), harness.Say{Text: "The second is over."})
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: catalog(t)})
	begun(r, "CONNECT both")
	r.See("Connect for the agent")
	r.See("goes on without it in")
	ready(r)
	focused(r)
	look(r, "connect")
	r.Keys("alt+1") // It needs its token first.
	r.Keys("alt+g")
	r.See("Ask the warden for a token.")
	r.See("END") // Nothing of a long command is cut.
	for range 10 {
		r.Keys("pgdown")
	}
	r.TabTo("textbox", "glacier: Token of the glacier service")
	look(r, "connect-open")
	if servers(t, r)["glacier"] != "" {
		t.Fatal("The server was added without its token.")
	}
	r.Type("frost")
	r.Keys("alt+1")
	row(r, "glacier", "connected", 0)
	r.Until("the server to be connected", func() bool { return servers(t, r)["glacier"] == "connected" })
	r.See("Connect crevasse")
	ready(r)
	r.Keys("alt+1")
	seq := row(r, "crevasse", "failed", 0)
	r.See("Try crevasse again")
	look(r, "connect-failed")
	ready(r)
	r.Keys("alt+1")
	row(r, "crevasse", "failed", seq+1)
	r.See("crevasse failed again")
	ready(r)
	r.Keys("alt+2")
	over(r, "Both are over.")
	told(r, model, "skipped")
	focused(r)

	send(r, "CONNECT one")
	r.See("Connect for the agent")
	ready(r)
	r.Keys("alt+0")
	over(r, "One is over.")
	focused(r)

	send(r, "SUGGEST first")
	r.See("Or say which one")
	ready(r)
	look(r, "offer")
	r.Keys("alt+1")
	over(r, "The first is over.")
	told(r, model, "Connect crevasse")
	send(r, "SUGGEST second")
	r.See("Or say which one")
	ready(r)
	r.Keys("alt+g")
	r.Type("the one with the bears")
	r.Keys("enter")
	over(r, "The second is over.")
	told(r, model, "the one with the bears")
	if got := servers(t, r)["crevasse"]; got == "connected" {
		t.Fatal("A server nobody approved is connected.")
	}
}

// guarded starts an MCP server on loopback that wants an OAuth sign-in, which takes the code "ice".
func guarded(t *testing.T) string {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	say := func(status int, value map[string]any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(value)
		}
	}
	mux.HandleFunc("/.well-known/oauth-protected-resource", say(200, map[string]any{"resource": server.URL + "/mcp", "authorization_servers": []string{server.URL}}))
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", say(200, map[string]any{"resource": server.URL + "/mcp", "authorization_servers": []string{server.URL}}))
	mux.HandleFunc("/.well-known/oauth-authorization-server", say(200, map[string]any{"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize",
		"token_endpoint": server.URL + "/token", "registration_endpoint": server.URL + "/register", "response_types_supported": []string{"code"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}}))
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		asked := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		asked["client_id"] = "window"
		say(201, asked)(w, r)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "ice" {
			say(400, map[string]any{"error": "invalid_grant"})(w, r)
			return
		}
		say(200, map[string]any{"access_token": "melt", "token_type": "Bearer", "expires_in": 3600})(w, r)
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
		answer := answered(message)
		if answer == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	})
	return server.URL + "/mcp"
}

// TestSignInOfAConnection stops the sign-in of a server, then opens its link in the browser of this computer, the first time without one,
// and pastes the address the browser ended on.
func TestSignInOfAConnection(t *testing.T) {
	var there atomic.Bool
	var opened atomic.Value
	browser := func(_ context.Context, address string) error {
		if !there.Load() {
			return errors.New("No browser is installed.")
		}
		opened.Store(address)
		return nil
	}
	model := harness.NewModel(t)
	model.On("CONNECT first", connect("authorize", "moraine"), harness.Say{Text: "The first is over."})
	model.On("CONNECT second", connect("authorize", "moraine"), harness.Say{Text: "The second is over."})
	address := guarded(t)
	r := start(t, model, harness.Options{Size: harness.Small, Browser: browser, Prepare: func(_ string, conn link.Conn) {
		settings, _ := json.Marshal(map[string]any{"url": address, "auth": "oauth"})
		saved, err := mcpv1connect.NewMcpServiceClient(conn).Save(background(t), &mcpv1.SaveRequest{Name: "moraine", Settings: string(settings)})
		if err != nil || len(saved.GetIssues()) > 0 {
			t.Fatal(err, saved.GetIssues())
		}
	}})
	begun(r, "CONNECT first")
	r.See("Open the sign-in page of moraine")
	ready(r)
	look(r, "signin")
	r.Keys("alt+g")
	r.See("Waiting for you to finish in the browser")
	if r.Shows("9,223") {
		t.Error("The sign-in says that it has waited for centuries.")
	}
	look(r, "signin-open")
	r.TabTo("button", "Stop signing in to moraine")
	r.Keys("enter")
	r.See("Try moraine again")
	ready(r)
	r.Keys("alt+2")
	over(r, "The first is over.")

	send(r, "CONNECT second")
	r.See("Open the sign-in page of moraine")
	ready(r)
	r.Keys("alt+1")
	r.See("No browser is installed.")
	look(r, "signin-no-browser")
	there.Store(true)
	r.Keys("alt+1")
	r.See("Your browser opened the page.")
	to, err := url.Parse(opened.Load().(string))
	if err != nil || to.Path != "/authorize" {
		t.Fatal("The browser got ", opened.Load())
	}
	back := to.Query().Get("redirect_uri") + "?code=ice&state=" + url.QueryEscape(to.Query().Get("state"))
	r.TabTo("textbox", "If that page did not load, paste its address here")
	r.Type("http://127.0.0.1/nothing")
	r.Keys("enter")
	r.See("neither a code nor an error")
	if !r.Shows("Go on without the rest") {
		t.Fatal("The view has no room for an answer.\n", r.Text())
	}
	look(r, "signin-refused")
	r.Keys("ctrl+e", "ctrl+u")
	r.Type(back)
	r.Keys("enter")
	over(r, "The second is over.")
	told(r, model, "measure")
	r.Until("the server to be connected", func() bool { return servers(t, r)["moraine"] == "connected" })
	focused(r)
}
