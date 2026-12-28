package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// linkFile is the path to the file that records the last opened link.
var linkFile string

// TestMain replaces the browser with a program that writes its link to a file, so that no test opens a real browser.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "mcp-view")
	if err != nil {
		panic(err)
	}
	linkFile = filepath.Join(folder, "link")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > '" + linkFile + ".new'\nmv '" + linkFile + ".new' '" + linkFile + "'\n"
	for _, name := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(script), 0o700); err != nil {
			panic(err)
		}
	}
	_ = os.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
	_ = os.Setenv("BROWSER", filepath.Join(folder, "xdg-open"))
	for _, name := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		_ = os.Unsetenv(name)
	}
	code := m.Run()
	_ = os.RemoveAll(folder)
	os.Exit(code)
}

// opened waits for the next opened link and returns it.
func opened(t *testing.T) string {
	t.Helper()
	for range 400 {
		if link, err := os.ReadFile(linkFile); err == nil {
			_ = os.Remove(linkFile)
			return string(link)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("no link was opened")
	return ""
}

// stub is an MCP server at an address with two tools. If it has a token, it rejects requests that do not send the token. With OAuth, it
// also points clients to its own sign-in page.
type stub struct {
	*httptest.Server
	token string
	oauth bool
}

// serve starts a stub.
func serve(t *testing.T, token string, oauth bool) *stub {
	t.Helper()
	s := &stub{token: token, oauth: oauth}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.mcp)
	if oauth {
		mux.HandleFunc("/prm", s.answer(func(*http.Request) map[string]any {
			return map[string]any{"resource": s.URL + "/mcp", "authorization_servers": []string{s.URL}}
		}))
		mux.HandleFunc("/.well-known/oauth-authorization-server", s.answer(func(*http.Request) map[string]any {
			return map[string]any{"issuer": s.URL, "authorization_endpoint": s.URL + "/authorize", "token_endpoint": s.URL + "/token",
				"registration_endpoint": s.URL + "/register", "response_types_supported": []string{"code"},
				"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}}
		}))
		mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
			var asked map[string]any
			_ = json.NewDecoder(r.Body).Decode(&asked)
			asked["client_id"] = "client-a"
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(asked)
		})
		mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
			asked := r.URL.Query()
			http.Redirect(w, r, asked.Get("redirect_uri")+"?"+url.Values{"code": {"code-a"}, "state": {asked.Get("state")}}.Encode(), http.StatusFound)
		})
		mux.HandleFunc("/token", s.answer(func(*http.Request) map[string]any {
			return map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600}
		}))
	}
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// answer returns a handler that answers with JSON.
func (s *stub) answer(say func(*http.Request) map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(say(r))
	}
}

// mcp handles the parts of the protocol that a server with tools needs.
func (s *stub) mcp(w http.ResponseWriter, r *http.Request) {
	if s.token != "" && r.Header.Get("Authorization") != "Bearer "+s.token {
		if s.oauth {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.URL+`/prm"`)
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var asked struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&asked)
	if len(asked.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": asked.ID}
	switch asked.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "session-a")
		reply["result"] = map[string]any{"protocolVersion": asked.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "stub", "version": "1"}}
	case "tools/list":
		object := map[string]any{"type": "object", "properties": map[string]any{}}
		reply["result"] = map[string]any{"tools": []any{
			map[string]any{"name": "search", "description": "Finds notes by their words.", "inputSchema": object,
				"annotations": map[string]any{"readOnlyHint": true}},
			map[string]any{"name": "erase", "description": "Deletes a note.", "inputSchema": object,
				"annotations": map[string]any{"destructiveHint": true}},
		}}
	case "ping":
		reply["result"] = map[string]any{}
	default:
		reply["error"] = map[string]any{"code": -32601, "message": "Unknown method"}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// catalog gives env's server its own catalog, with a manifest for each name.
func catalog(t *testing.T, env *kit.Env, manifests map[string]string) {
	t.Helper()
	folder := t.TempDir()
	for name, text := range manifests {
		if err := os.MkdirAll(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name, "manifest.yaml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	setting(t, env, "tools.mcp.catalog_dir", folder)
}

// setting saves a setting directly, without using the view.
func setting(t *testing.T, env *kit.Env, key, value string) {
	t.Helper()
	if _, err := (desk{env: env}).settings().Set(context.Background(), &configv1.SetRequest{Key: key, Value: value}); err != nil {
		t.Fatal(err)
	}
}

// keyed returns the manifest for an entry at an address that needs a key and a region.
func keyed(address string) string {
	return fmt.Sprintf(`manifest_version: 1
name: notes
description: Search and keep notes.
source: https://example.com/notes
transport:
  type: http
  url: %q
auth:
  type: api_key
  env:
    - name: MCP_NOTES_API_KEY
      prompt: "The API key from your account page"
      required: true
      secret: true
    - name: NOTES_REGION
      prompt: "Where your notes are kept"
      required: false
      secret: false
post_install: >-
  Ask the agent to search your notes.
`, address)
}

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// queryOf returns a query for an element by its role and its label.
func queryOf(role, label string) utility.Query {
	return utility.Query{Role: role, Label: label}
}

var wide = style.Size{W: 110, H: 34}

// open mounts a view with an argument.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	return window{Harness: kittest.MountView(t, env, view, arg, size), t: t, env: env}
}

// see waits until a text is on the screen and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 600 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print(what string) {
	w.t.Helper()
	w.t.Log(what + "\n" + w.Screen().String())
}

// press clicks the last button with a label, which is the dialog's button if a dialog is open. It first waits for the toasts to
// disappear, because a toast can cover the button.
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
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// row clicks the table row that contains a text, which selects and opens it.
func (w window) row(text string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "row", Text: text}))
}

// close closes the dialog that shows a task, once the task has ended.
func (w window) close() {
	w.t.Helper()
	w.press("Close")
	w.gone("Done in")
}

// profileFolder returns the profile folder that env's server uses for its files.
func profileFolder(t *testing.T, env *kit.Env) string {
	t.Helper()
	listed, err := profilev1connect.NewProfileServiceClient(env.Conn()).List(context.Background(), &profilev1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return listed.GetProfiles()[0].GetPath()
}
