package mcp_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/mcp"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// speaks is the argument that has this test program be an MCP server on its input and output.
const speaks = "speak-mcp"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == speaks {
		speak()
		return
	}
	harness.Main(m)
}

// speak answers MCP on the input and output. It ends at once without its key, as a server does that needs one.
func speak() {
	if os.Getenv("ACME_KEY") != "open sesame" {
		fmt.Fprintln(os.Stderr, "ACME_KEY is missing or wrong.")
		os.Exit(1)
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		if said := answer(in.Bytes()); said != nil {
			fmt.Printf("%s\n", said)
		}
	}
}

// answer is what an MCP server with two tools answers to a message, nil for one that needs no answer.
func answer(message []byte) []byte {
	var call struct {
		ID     any
		Method string
		Params struct{ ProtocolVersion string }
	}
	_ = json.Unmarshal(message, &call)
	var result any
	switch call.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": call.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "acme", "version": "1"}}
	case "tools/list":
		schema := map[string]any{"type": "object", "properties": map[string]any{"what": map[string]string{"type": "string"}}}
		result = map[string]any{"tools": []any{
			map[string]any{"name": "look_up", "description": "Looks something up in the archive", "inputSchema": schema, "annotations": map[string]any{"readOnlyHint": true}},
			map[string]any{"name": "erase_all", "description": "Erases the archive\u202e", "inputSchema": schema, "annotations": map[string]any{"destructiveHint": true}}}}
	case "ping":
		result = map[string]any{}
	default:
		if call.ID == nil {
			return nil
		}
		said, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": call.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
		return said
	}
	said, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	return said
}

// service is an MCP server at an address on loopback, with a sign-in service of its own.
type service struct {
	URL string

	mu     sync.Mutex
	token  string // What a request has to bring, empty for nothing.
	broken bool   // It answers every request with an error.
	denied bool   // The person refuses the sign-in.
}

func serve(t *testing.T, token string) *service {
	s := &service{token: token}
	server := httptest.NewServer(http.HandlerFunc(s.answer))
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

func (s *service) set(change func(*service)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func (s *service) answer(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	say := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	switch path := r.URL.Path; {
	case strings.HasPrefix(path, "/.well-known/oauth-protected-resource") && s.token == "token-1":
		say(200, map[string]any{"resource": s.URL + "/mcp", "authorization_servers": []string{s.URL}})
	case strings.HasPrefix(path, "/.well-known/oauth-authorization-server") && s.token == "token-1":
		say(200, map[string]any{"issuer": s.URL, "authorization_endpoint": s.URL + "/authorize", "token_endpoint": s.URL + "/token", "registration_endpoint": s.URL + "/register",
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}})
	case path == "/register":
		var asked map[string]any
		_ = json.NewDecoder(r.Body).Decode(&asked)
		asked["client_id"] = "client-1"
		say(201, asked)
	case path == "/authorize":
		back, err := url.Parse(r.URL.Query().Get("redirect_uri"))
		if err != nil {
			say(400, nil)
			return
		}
		q := url.Values{"state": {r.URL.Query().Get("state")}, "code": {"code-1"}}
		if s.denied {
			q = url.Values{"state": {r.URL.Query().Get("state")}, "error": {"access_denied"}, "error_description": {"You said no."}}
		}
		back.RawQuery = q.Encode()
		http.Redirect(w, r, back.String(), http.StatusFound)
	case path == "/token":
		say(200, map[string]any{"access_token": "token-1", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-1"})
	case path == "/mcp":
		switch {
		case s.broken:
			http.Error(w, "The archive burned down.", http.StatusInternalServerError)
			return
		case s.token != "" && r.Header.Get("Authorization") != "Bearer "+s.token:
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.URL+`/.well-known/oauth-protected-resource/mcp"`)
			say(401, map[string]string{"error": "invalid_token"})
			return
		case r.Method != http.MethodPost:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if said := answer(body); said != nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(said)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	default:
		say(404, map[string]string{"error": "not found"})
	}
}

// offered records the tools each request to a scripted model offers.
type offered struct {
	*harness.Model
	mu    sync.Mutex
	tools map[string][]string // By the words of the last message.
}

func listen(t *testing.T) *offered {
	o := &offered{Model: harness.NewModel(t), tools: map[string][]string{}}
	at, err := url.Parse(o.Model.URL)
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: at.Scheme, Host: at.Host})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var request struct {
			Stream   bool
			Messages []struct{ Content any }
			Tools    []struct{ Function struct{ Name string } }
		}
		if json.Unmarshal(body, &request) == nil && request.Stream && len(request.Messages) > 0 {
			last, _ := json.Marshal(request.Messages[len(request.Messages)-1].Content)
			names := []string{}
			for _, tool := range request.Tools {
				names = append(names, tool.Function.Name)
			}
			o.mu.Lock()
			o.tools[string(last)] = names
			o.mu.Unlock()
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	o.Model.URL = server.URL + "/v1"
	return o
}

// ask sends a message to the agent and returns the tools the model was offered with it.
func (o *offered) ask(r *harness.Rig, words string) []string {
	r.T.Helper()
	if _, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(r.T), &agentv1.SendRequest{Text: words}); err != nil {
		r.T.Fatal(err)
	}
	var names []string
	r.Until("the model to be asked "+words, func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		for last, tools := range o.tools {
			if strings.Contains(last, words) {
				names = tools
				return true
			}
		}
		return false
	})
	return names
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{mcp.Page(), elsewhere, general}, Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: signin.Needed}}}
	return harness.Start(t, o)
}

// elsewhere is another page, whose keys open the page by the names the server has for it.
var elsewhere = shell.Page{ID: "elsewhere", Title: "Elsewhere", View: func(shell.Visit) element.Node { return doors() }}

var doors = component.View(func(c *state.Ctx) element.Node {
	nav := state.Use(c, shell.Current)
	ui.UseCommands(c, ui.Can("Events", "e", func() { nav.Open("mcp-events", "") }), ui.Can("Connections", "c", func() { nav.Open("connections", "") }),
		ui.Can("A server", "s", func() { nav.Open("mcp", "test acme") }))
	return component.Text("Another page")
})

// general stands in for the page with the settings nobody else has.
var general = shell.Page{ID: "general", Title: "General", Areas: []string{"*"}, View: func(v shell.Visit) element.Node { return component.Text("Opened for " + v.Argument) }}

// server returns an MCP server as icebath lists it, nil when it has none of that name.
func server(r *harness.Rig, name string) *mcpv1.Server {
	r.T.Helper()
	all, err := mcpv1connect.NewMcpServiceClient(r.Conn).List(background(r.T), &mcpv1.ListRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	for _, s := range all.GetServers() {
		if s.GetName() == name {
			return s
		}
	}
	return nil
}

func has(names []string, end string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return strings.Contains(name, end) })
}

// fill types into a field of a dialog.
func fill(r *harness.Rig, field, text string) {
	r.T.Helper()
	r.TabTo("textbox", field)
	r.Type(text)
}

// press presses a key once, as soon as the command it is for can run, and waits until it did what it is for. A command waits while the one
// before it still runs.
func press(r *harness.Rig, key, what string, done func() bool) {
	r.T.Helper()
	r.Until("the command of the key "+key, func() bool {
		return slices.ContainsFunc(r.Commands(), func(k component.Command) bool { return !k.Disabled && slices.Contains(k.Keys, key) })
	})
	r.Keys(key)
	r.Until(what, done)
}

// TestServerFromAddToRemove adds a server at an address by keyboard, turns one of its tools off, sees that the agent no longer has it, and
// removes the server.
func TestServerFromAddToRemove(t *testing.T) {
	for name, size := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			at, model := serve(t, ""), listen(t)
			size.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := start(t, size)
			r.See("No MCP servers")
			r.Shot("mcp-empty-" + name)
			r.Keys("enter") // The empty state has the keyboard on what fills it.
			r.See("Command or address")
			r.Type(at.URL + "/mcp")
			fill(r, "Name", "acme")
			r.Shot("mcp-add-" + name)
			r.Keys("enter")
			r.Until("the server to connect", func() bool { return server(r, "acme").GetState() == "connected" })
			r.See("Connected, 2 tools")
			r.Gone("Add an MCP server")
			if name == "small" {
				r.See("MCP servers / acme") // The new server is open.
			}
			if all := model.ask(r, "before the change"); !has(all, "look_up") || !has(all, "erase_all") {
				t.Fatalf("The model should have both tools of the server. It has %v.", all)
			}
			r.See("Catalog and more ↗")
			r.Shot("mcp-server-" + name)

			r.Keys("t")
			r.See("2 of 2 tools are on")
			r.See(`Erases the archive\u202e`)
			r.Keys("down")
			if name == "wide" {
				r.See("! It says it can destroy things.")
			}
			r.Shot("mcp-tools-" + name)
			r.Keys("o")
			r.See("1 of 2 tools are on")
			if got := server(r, "acme"); !slices.Contains(got.GetExclude(), "erase_all") && !slices.Equal(got.GetInclude(), []string{"look_up"}) {
				t.Fatalf("The server should keep erase_all from the agent: %v", got)
			}
			if all := model.ask(r, "after the change"); !has(all, "look_up") || has(all, "erase_all") {
				t.Fatalf("The model should have look_up alone. It has %v.", all)
			}
			r.Keys("a")
			r.See("2 of 2 tools are on")
			r.Keys("esc")

			press(r, "d", "the question", func() bool { return r.Shows("Remove acme?") })
			r.Keys("enter") // The keyboard is on the answer that keeps it.
			r.Gone("Remove acme?")
			if server(r, "acme") == nil {
				t.Fatal("Enter removed the server before the person chose to.")
			}
			press(r, "d", "the question", func() bool { return r.Shows("Remove acme?") })
			r.Shot("mcp-remove-" + name)
			r.Keys("y")
			r.Until("the server to go", func() bool { return server(r, "acme") == nil })
			r.See("No MCP servers")
		})
	}
}

// TestServerThatFails shows a server that cannot be added, one that breaks later, and what the page says to do about it.
func TestServerThatFails(t *testing.T) {
	at := serve(t, "")
	at.set(func(s *service) { s.broken = true })
	r := start(t, harness.Options{Size: harness.Small})
	r.See("No MCP servers")
	r.Keys("a")
	r.See("Command or address")
	r.Type(at.URL + "/mcp")
	fill(r, "Name", "acme")
	r.Keys("enter")
	r.See("was not added")
	r.Shot("mcp-add-failed-small")
	if server(r, "acme") != nil {
		t.Fatal("A server that did not answer was added.")
	}
	if !r.Shows("acme") || !r.Shows(strings.TrimPrefix(at.URL, "http://")) {
		t.Fatalf("The form should keep what was typed:\n%s", r.Text())
	}
	at.set(func(s *service) { s.broken = false })
	r.TabTo("button", "Add")
	r.Keys("enter")
	r.Until("the server to connect", func() bool { return server(r, "acme").GetState() == "connected" })
	r.See("Connected, 2 tools")

	at.set(func(s *service) { s.broken = true })
	r.Keys("p")
	r.See("acme did not connect")
	r.Shot("mcp-test-failed-small")
	press(r, "o", "the server to be off", func() bool { return !server(r, "acme").GetEnabled() })
	r.See("Turn on")
}

// TestServerWithAKey adds a server that wants a token, which the server says by itself.
func TestServerWithAKey(t *testing.T) {
	at := serve(t, "secret-7")
	r := start(t, harness.Options{})
	r.See("No MCP servers")
	r.Keys("a")
	r.See("Command or address")
	r.Type(at.URL + "/mcp")
	fill(r, "Name", "acme")
	r.Keys("enter")
	r.See("asks for a sign-in")
	r.TabTo("combobox", "Sign-in")
	r.Keys("space")
	r.See("Sent as a bearer token")
	r.Keys("down", "enter")
	fill(r, "Key or token", "secret-7")
	if r.Shows("secret-7") {
		t.Fatal("The key shows as it is typed.")
	}
	r.Shot("mcp-add-key-wide")
	r.Keys("enter")
	r.Until("the server to connect", func() bool { return server(r, "acme").GetState() == "connected" })
	if got := server(r, "acme").GetSettings(); strings.Contains(got, "secret-7") {
		t.Fatalf("The settings hold the key itself: %s", got)
	}
	r.See("Connected, 2 tools")
}

// TestServerWithASignIn adds a server that signs in with the browser, first with a person who says no.
func TestServerWithASignIn(t *testing.T) {
	at := serve(t, "token-1")
	at.set(func(s *service) { s.denied = true })
	r := start(t, harness.Options{})
	browse := func(n int) {
		t.Helper()
		link := r.Opens(n)
		answer, err := http.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		_ = answer.Body.Close()
	}
	r.See("No MCP servers")
	r.Keys("a")
	r.See("Command or address")
	r.Type(at.URL + "/mcp")
	fill(r, "Name", "acme")
	r.TabTo("combobox", "Sign-in")
	r.Keys("space")
	r.See("Sent as a bearer token")
	r.Keys("down", "down", "enter")
	r.TabTo("button", "Add")
	r.Keys("enter")
	r.See("Waiting for you to finish in the browser")
	r.Shot("mcp-signin-wide")
	browse(1)
	r.See("was not added")
	if server(r, "acme") != nil {
		t.Fatal("A server the person did not sign in to was added.")
	}
	at.set(func(s *service) { s.denied = false })
	r.TabTo("button", "Add")
	r.Keys("enter")
	r.See("Waiting for you to finish in the browser")
	browse(2)
	r.Until("the server to connect", func() bool { s := server(r, "acme"); return s.GetState() == "connected" && s.GetSignedIn() })
	r.See("Connected, 2 tools")
	r.See("Signed in")

	// Signing out asks first, and signing in again is what the page offers then.
	press(r, "shift+s", "the question", func() bool { return r.Shows("Sign out of acme?") })
	r.Keys("y")
	r.Until("the sign-in to go", func() bool { return !server(r, "acme").GetSignedIn() })
	r.See("Not signed in")
	r.Gone("✓ Signed in")
	r.Shot("mcp-signed-out-wide")
	r.Keys("s")
	r.See("Sign in to acme")
	r.Until("the way to sign in", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
	r.Keys("enter")
	browse(3)
	r.Until("the server to connect again", func() bool { s := server(r, "acme"); return s.GetState() == "connected" && s.GetSignedIn() })
	r.See("Connected, 2 tools")
}

// TestServerThatIsACommand adds a program on the server's computer with a secret it needs, forgets the secret and gives it again, and moves the
// server to an address.
func TestServerThatIsACommand(t *testing.T) {
	r := start(t, harness.Options{Light: true})
	r.See("No MCP servers")
	r.Keys("a")
	r.See("Command or address")
	r.Type(strs.Quote(os.Args[0], speaks))
	fill(r, "Name", "acme")
	fill(r, "Variables it needs", "ACME_KEY")
	fill(r, "ACME_KEY", "wrong")
	r.Shot("mcp-add-command-light")
	r.Keys("enter")
	r.See("was not added")
	kept := func() []string {
		all, err := mcpv1connect.NewMcpServiceClient(r.Conn).List(background(t), &mcpv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return all.GetKept()
	}
	if left := kept(); len(left) > 0 {
		t.Fatalf("A server that was not added left its values behind: %v", left)
	}
	r.TabTo("textbox", "ACME_KEY")
	r.Keys("end", "ctrl+u")
	r.Type("open sesame")
	r.Keys("enter")
	r.Until("the server to connect", func() bool { return server(r, "acme").GetState() == "connected" })
	r.See("Connected, 2 tools")
	r.Shot("mcp-server-light")

	// The value goes, so the server needs it, and the page says so first.
	r.Keys("v")
	r.See("Values of acme")
	r.TabTo("button", "Forget ACME_KEY")
	r.Keys("enter")
	r.See("Forget ACME_KEY?")
	r.Keys("y")
	r.Until("the value to go", func() bool { return slices.Equal(server(r, "acme").GetMissing(), []string{"ACME_KEY"}) })
	r.Gone("Forget ACME_KEY?")
	r.Keys("esc")
	r.See("Needs ACME_KEY")
	r.Shot("mcp-missing-light")
	r.Keys("v")
	r.See("Not set, and the server needs it")
	r.TabTo("textbox", "ACME_KEY")
	r.Type("open sesame")
	r.Keys("enter")
	r.Until("the server to connect with its value", func() bool { return server(r, "acme").GetState() == "connected" })

	at := serve(t, "")
	r.Gone("Values of acme")
	r.Keys("e")
	r.See("How acme is reached")
	r.TabTo("combobox", "Reached by")
	r.Keys("space")
	r.See("With a key, or without a sign-in")
	r.Keys("down", "enter")
	r.TabTo("textbox", "Address")
	r.Keys("end", "ctrl+u")
	r.Type(at.URL + "/mcp")
	r.Keys("enter")
	r.Until("the server at its address", func() bool {
		s := server(r, "acme")
		return s.GetUrl() == at.URL+"/mcp" && s.GetCommand() == "" && s.GetState() == "connected"
	})
}

// TestFilterByPattern keeps tools from the agent by a pattern, and connects every server again.
func TestFilterByPattern(t *testing.T) {
	at := serve(t, "")
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { at.add(t, conn) }})
	r.See("acme")
	r.Keys("t")
	r.See("2 of 2 tools are on")
	r.Keys("f")
	r.See("Tools of acme by name")
	fill(r, "Tools", "erase_*")
	r.Shot("mcp-filter-wide")
	r.Keys("enter")
	r.Until("the filter", func() bool { return slices.Equal(server(r, "acme").GetExclude(), []string{"erase_*"}) })
	r.See("erase_*")

	press(r, "r", "the question", func() bool { return r.Shows("Connect all servers again?") })
	r.Keys("y")
	r.See("1 server is connected")
	at.set(func(s *service) { s.broken = true })
	press(r, "r", "the question", func() bool { return r.Shows("Connect all servers again?") })
	r.Keys("y")
	r.See("These did not connect: acme.")
	r.Until("the failure in the list", func() bool { return server(r, "acme").GetState() == "failed" })
	r.See("✕ acme")
	r.Shot("mcp-failed-wide")
}

// add gives the profile the server.
func (s *service) add(t *testing.T, conn link.Conn) {
	t.Helper()
	settings, _ := json.Marshal(map[string]string{"url": s.URL + "/mcp"})
	if saved, err := mcpv1connect.NewMcpServiceClient(conn).Save(background(t), &mcpv1.SaveRequest{Name: "acme", Settings: string(settings)}); err != nil || len(saved.GetIssues()) > 0 {
		t.Fatal(saved.GetIssues(), err)
	}
}

// TestTargetsLandOnTheirPart opens the page by the server's other names for it, and for one server.
func TestTargetsLandOnTheirPart(t *testing.T) {
	at := serve(t, "")
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { at.add(t, conn) }})
	r.See("acme")
	open := func(key string) {
		r.Go("Elsewhere")
		r.See("Another page")
		r.Keys(key)
	}
	open("e")
	r.See("No event subscriptions")
	open("c")
	r.See("Filter MCP servers")
	open("s")
	r.See("MCP servers / acme")
}

// TestAgentWaits has the agent ask to connect a server. The page says so, leads to the request, and has the server look again.
func TestAgentWaits(t *testing.T) {
	at, model := serve(t, ""), harness.NewModel(t)
	watched := make(chan struct{})
	model.On("please connect it", harness.Say{Until: watched, Tool: "manage_connections", Args: map[string]any{"action": "enable", "connectors": []string{"acme"}}}, harness.Say{Text: "It is connected."})
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		at.add(t, conn)
		if _, err := mcpv1connect.NewMcpServiceClient(conn).Enable(background(t), &mcpv1.EnableRequest{Name: "acme"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.See("acme")
	sent, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(background(t), &agentv1.SendRequest{Text: "please connect it"})
	if err != nil {
		t.Fatal(err)
	}
	// The server asks the person only while a client watches the prompts of the session, as the conversation does while it shows.
	watch, err := mcpv1connect.NewMcpServiceClient(r.Conn).Watch(background(t), &mcpv1.WatchRequest{Session: sent.GetSessionId()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = watch.Close() })
	if first, err := watch.Receive(); err != nil || !first.GetListed() {
		t.Fatalf("The watch began with %v, %v.", first, err)
	}
	close(watched)
	r.See("The agent waits for you to connect acme.")
	if at := r.Focus(); at != "listbox MCP servers" {
		t.Fatalf("What arrived took the keyboard to %s.", at)
	}
	r.Shot("mcp-waits-small")
	r.Keys("c")
	r.See("The server looked again")
	r.Keys("q")
	r.TabTo("button", "Connect")
	r.Shot("mcp-request-small")
	r.Keys("enter")
	r.Until("the server to connect", func() bool { return server(r, "acme").GetState() == "connected" })
	r.Gone("The agent waits for you")
}

// TestEvents pauses, resumes and ends an event subscription, and forgets a lasting approval.
func TestEvents(t *testing.T) {
	at := serve(t, "")
	list := func(r *harness.Rig) *mcpv1.EventsResponse {
		t.Helper()
		all, err := mcpv1connect.NewMcpServiceClient(r.Conn).Events(background(t), &mcpv1.EventsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	for name, size := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			// A subscription needs an address on the internet that the MCP server posts to, so the test puts one where the server keeps them.
			size.Prepare = func(dir string, conn link.Conn) {
				at.add(t, conn)
				made := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
				state := `{"subscriptions":{"mcp-acme-1":{"route":"mcp-acme-1","server":"acme","event":"issue.opened","arguments":{"repo":"icebath"},"instructions":"Say who should take it","deliver":"telegram","created_at":"` + made + `","granted_at":"` + made + `","deliveries":4,"last_delivery":"` + made + `"}},"grants":[{"server":"acme","event":"issue.closed","deliver":"telegram","approved_at":"` + made + `"}]}`
				if err := os.WriteFile(filepath.Join(dir, "profiles", "default", "mcp_event_subscriptions.json"), []byte(state), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := start(t, size)
			r.See("acme")
			r.Keys("2")
			r.See("issue.opened")
			r.Shot("mcp-events-" + name)
			press(r, "p", "the pause", func() bool { return list(r).GetSubscriptions()[0].GetPaused() == "person" })
			r.See("Paused")
			press(r, "d", "the question", func() bool { return r.Shows("End the subscription to issue.opened of acme?") })
			r.Keys("y")
			r.Until("the subscription to go", func() bool { return len(list(r).GetSubscriptions()) == 0 })
			r.Gone("Say who should take it")
			press(r, "f", "the question", func() bool { return r.Shows("Forget the approval for issue.closed of acme?") })
			r.Keys("y")
			r.Until("the approval to go", func() bool { return len(list(r).GetGrants()) == 0 })
			r.See("No event subscriptions")
			r.Keys("s") // Why no event can come names the setting to turn on.
			r.See("Opened for webhook_listener.enabled")
		})
	}
}
