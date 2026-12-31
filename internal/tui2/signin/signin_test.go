package signin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// service is an MCP server with a sign-in service of its own, on loopback.
type service struct {
	URL string

	mu       sync.Mutex
	expires  int  // How long a code lasts, in seconds.
	approved bool // The person entered the code.
	denied   bool // The person refused the browser sign-in.
}

func serve(t *testing.T) *service {
	s := &service{expires: 600}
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
	case strings.HasPrefix(path, "/.well-known/oauth-protected-resource"):
		say(200, map[string]any{"resource": s.URL + "/mcp", "authorization_servers": []string{s.URL}})
	case strings.HasPrefix(path, "/.well-known/oauth-authorization-server"):
		say(200, map[string]any{"issuer": s.URL, "authorization_endpoint": s.URL + "/authorize", "token_endpoint": s.URL + "/token",
			"registration_endpoint": s.URL + "/register", "device_authorization_endpoint": s.URL + "/device", "response_types_supported": []string{"code"},
			"grant_types_supported":            []string{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code"},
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
	case path == "/device":
		say(200, map[string]any{"device_code": "device-1", "user_code": "WXYZ-1234", "verification_uri": s.URL + "/activate", "expires_in": s.expires, "interval": 1})
	case path == "/token":
		_ = r.ParseForm()
		if strings.HasSuffix(r.Form.Get("grant_type"), "device_code") && !s.approved {
			say(400, map[string]string{"error": "authorization_pending"})
			return
		}
		say(200, map[string]any{"access_token": "token-1", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-1"})
	case path == "/mcp":
		if r.Header.Get("Authorization") != "Bearer token-1" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.URL+`/.well-known/oauth-protected-resource/mcp"`)
			say(401, map[string]string{"error": "invalid_token"})
			return
		}
		var call struct {
			ID     any
			Method string
			Params struct{ ProtocolVersion string }
		}
		_ = json.NewDecoder(r.Body).Decode(&call)
		switch call.Method {
		case "initialize":
			say(200, map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": map[string]any{"protocolVersion": call.Params.ProtocolVersion,
				"capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "acme", "version": "1"}}})
		case "tools/list":
			say(200, map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": map[string]any{"tools": []any{map[string]any{"name": "look", "description": "Looks something up",
				"inputSchema": map[string]any{"type": "object"}}}}})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	default:
		say(404, map[string]string{"error": "not found"})
	}
}

// add gives the profile the MCP server.
func (s *service) add(t *testing.T, conn link.Conn) {
	t.Helper()
	config, err := json.Marshal(map[string]any{"url": s.URL + "/mcp", "auth": "oauth"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mcpv1connect.NewMcpServiceClient(conn).Save(background(t), &mcpv1.SaveRequest{Name: "acme", Settings: string(config)}); err != nil {
		t.Fatal(err)
	}
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func stands(t *testing.T, conn link.Conn, kind, name string) *signinv1.SignIn {
	t.Helper()
	all, err := signinv1connect.NewSignInServiceClient(conn).List(background(t), &signinv1.ListRequest{Subject: &signinv1.Subject{Kind: kind, Name: name}})
	if err != nil {
		t.Fatal(err)
	}
	return all.GetSignIns()[0]
}

// settled waits until the server's own first connection to the MCP server is over. A sign-in that starts while it is under way gets its
// refusal.
func settled(r *harness.Rig) {
	r.T.Helper()
	r.Until("the server's first connection to end", func() bool {
		return stands(r.T, r.Conn, "mcp", "acme").GetState() == signinv1.State_STATE_REVOKED
	})
	r.See("Sign-in")
}

// desk has a button that opens the sign-in of a subject in a dialog, as a page of any place does, with what the sign-in saved below it.
var desk = component.New(func(c *state.Ctx, subject icebath.SignInSubject) element.Node {
	on, open := state.UseState(c, false)
	came, come := state.UseState(c, "")
	stood := signin.Load(c, "", subject, false)
	out := signin.UseSignOut(c, "", subject.Name, stood.Reload)
	renew := signin.UseRenew(c, "", stood.Reload)
	commands := []ui.Command{ui.Can("Sign in", "s", func() { open(true) }), ui.Do("Sign out", "o", out, subject), ui.Do("Renew", "r", renew, subject)}
	ui.UseCommands(c, commands...)
	var dialog element.Node
	if on {
		dialog = signin.Dialog(signin.DialogProps{Props: signin.Props{Subject: subject, Done: func(s *icebath.SignedIn) {
			come(fmt.Sprintf("Came to %s with %d tools", s.SignIn.GetTitle(), len(s.Tools)))
			stood.Reload()
		}}, Close: func() { open(false) }})
	}
	words := link.Words(c)
	return component.Col(component.Props{Gap: 1}, ui.Buttons(false, commands...), component.Text(came),
		ui.Show(stood, func(s *signinv1.SignIn) element.Node { return ui.Sheet(signin.Facts(words, s)...) }), dialog)
})

// hub connects a provider from nothing.
var hub = component.View(func(c *state.Ctx) element.Node {
	came, come := state.UseState(c, "")
	if came != "" {
		return component.Text("Connected " + came)
	}
	return signin.Connect(signin.ConnectProps{Done: come})
})

func start(t *testing.T, o harness.Options, subject icebath.SignInSubject) *harness.Rig {
	view := func(shell.Visit) element.Node { return desk(subject) }
	if subject.Kind == "" {
		view = func(shell.Visit) element.Node { return hub() }
	}
	o.Places = []shell.Place{{ID: "desk", Title: "Desk", Letter: "d", Pages: []shell.Page{{ID: "desk", Title: "Desk", View: view}},
		Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: signin.Needed}}}
	return harness.Start(t, o)
}

var acme = icebath.SignInSubject{Kind: icebath.SignInMCP, Name: "acme"}

// opened returns the one address that was opened in a browser, which is the link the person can copy too.
func opened(r *harness.Rig) string {
	r.T.Helper()
	r.TabTo("button", "Copy the link")
	r.Keys("enter")
	link := ""
	r.Until("the link on the clipboard", func() bool { link, _ = r.Terminal().ReadClipboard(); return link != "" })
	if all := harness.Opened(r.T); len(all) != 1 || all[0] != link {
		r.T.Fatalf("The link of the sign-in is %s, and these were opened: %q", link, all)
	}
	return link
}

func visit(t *testing.T, address string) {
	t.Helper()
	came, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	came.Body.Close()
}

func TestBrowserSignIn(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			s := serve(t)
			o.Prepare = func(_ string, conn link.Conn) { s.add(t, conn) }
			r := start(t, o, acme)
			settled(r)
			r.Keys("s")
			r.See("Sign in with your browser")
			r.Shot("signin-ways-" + name)
			r.Keys("enter")
			r.See("Your browser opened the page")
			r.Shot("signin-browser-" + name)
			visit(t, opened(r))
			r.See("Came to acme with 1 tools")
			if got := stands(t, r.Conn, "mcp", "acme"); got.GetState() != signinv1.State_STATE_SIGNED_IN {
				t.Fatalf("The server does not have the sign-in: %v", got)
			}
			r.Shot("signin-done-" + name)
			r.Keys("o")
			r.See("Sign out of acme?")
			r.Keys("y")
			r.Until("the sign-out", func() bool { return stands(t, r.Conn, "mcp", "acme").GetState() != signinv1.State_STATE_SIGNED_IN })
		})
	}
}

func TestCodeSignIn(t *testing.T) {
	s := serve(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { s.add(t, conn) }}, acme)
	settled(r)
	r.Keys("s")
	r.See("enter a code there")
	r.Keys("down", "enter")
	r.See("WXYZ-1234")
	r.Until("the copy button to have the keyboard", func() bool { return r.Focus() == "button Copy the code" })
	r.Shot("signin-code-small")
	r.TabTo("button", "Copy the code")
	r.Keys("enter")
	r.Until("the code on the clipboard", func() bool { text, _ := r.Terminal().ReadClipboard(); return text == "WXYZ-1234" })
	s.set(func(s *service) { s.approved = true })
	r.See("Came to acme with 1 tools")
}

func TestACodeThatRunsOut(t *testing.T) {
	s := serve(t)
	s.expires = 2
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { s.add(t, conn) }}, acme)
	settled(r)
	r.Keys("s")
	r.See("enter a code there")
	r.Keys("down", "enter")
	r.See("WXYZ-1234")
	r.See("Try again")
	r.Shot("signin-expired-small")
	s.set(func(s *service) { s.expires, s.approved = 600, true })
	if at := r.Focus(); at != "button Try again" {
		t.Fatalf("Trying again should have the keyboard, not %s.", at)
	}
	r.Keys("enter")
	r.See("Came to acme with 1 tools")
}

func TestABrowserThatSaysNo(t *testing.T) {
	s := serve(t)
	s.denied = true
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { s.add(t, conn) }}, acme)
	settled(r)
	r.Keys("s")
	r.See("Sign in with your browser")
	r.Keys("enter")
	r.See("Your browser opened the page")
	visit(t, opened(r))
	r.See("Try again")
	r.Shot("signin-denied-small")
	r.TabTo("button", "Another way")
	r.Keys("enter")
	r.See("enter a code there")
}

func TestABrowserThatDoesNotStart(t *testing.T) {
	s := serve(t)
	r := start(t, harness.Options{Size: harness.Small, Browser: func(context.Context, string) error { return errors.New("No browser is installed.") },
		Prepare: func(_ string, conn link.Conn) { s.add(t, conn) }}, acme)
	settled(r)
	r.Keys("s")
	r.See("Sign in with your browser")
	r.Keys("enter")
	r.See("No browser is installed.")
	r.See(s.URL)
	r.Shot("signin-unopened-small")
	r.TabTo("button", "Copy the link")
	r.Keys("enter")
	address := ""
	r.Until("the link on the clipboard", func() bool { address, _ = r.Terminal().ReadClipboard(); return strings.HasPrefix(address, s.URL) })
	if all := harness.Opened(t); len(all) != 0 {
		t.Fatalf("Something else opened %q.", all)
	}
	// The person opens the copied link themselves, and the sign-in goes on.
	visit(t, address)
	r.See("Came to acme with 1 tools")
}

func TestABrowserElsewhere(t *testing.T) {
	s := serve(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { s.add(t, conn) }}, acme)
	t.Setenv("SSH_TTY", "/dev/pts/9")
	settled(r)
	r.Keys("s")
	r.See("Sign in with your browser")
	r.Keys("enter")
	r.See("Paste the address the browser ended on")
	r.Shot("signin-paste-small")
	if at := r.Focus(); !strings.HasPrefix(at, "textbox Paste") {
		t.Fatalf("The paste should have the keyboard, not %s.", at)
	}
	r.Type("http://127.0.0.1/nothing")
	r.Keys("enter")
	r.See("✕ ")
	if !r.Shows("http://127.0.0.1/nothing") {
		t.Fatalf("What the person pasted is gone:\n%s", r.Text())
	}
	r.Shot("signin-paste-refused-small")
	// The browser ends on an address that does not load there. Its address is what the person pastes.
	r.TabTo("button", "Copy the link")
	r.Keys("enter")
	address := ""
	r.Until("the link on the clipboard", func() bool { address, _ = r.Terminal().ReadClipboard(); return strings.HasPrefix(address, s.URL) })
	still := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	came, err := still.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	came.Body.Close()
	r.TabTo("textbox", "Paste the address the browser ended on")
	r.Type(came.Header.Get("Location"))
	r.Keys("enter")
	r.See("Came to acme with 1 tools")
}

func TestLeavingStopsTheSignIn(t *testing.T) {
	s := serve(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { s.add(t, conn) }}, acme)
	settled(r)
	r.Keys("s")
	r.See("enter a code there")
	r.Keys("down", "enter")
	r.See("WXYZ-1234")
	if stands(t, r.Conn, "mcp", "acme").GetFlow() == "" {
		t.Fatal("The server should say that a sign-in runs.")
	}
	r.TabTo("button", "Cancel")
	r.Keys("enter")
	r.See("Sign in with your browser")
	r.Until("the server to stop it", func() bool { return stands(t, r.Conn, "mcp", "acme").GetFlow() == "" })
	r.Keys("down", "enter")
	r.See("WXYZ-1234")
	r.Keys("esc")
	r.Gone("WXYZ-1234")
	r.Until("the server to stop it", func() bool { return stands(t, r.Conn, "mcp", "acme").GetFlow() == "" })
}

// guarded serves a model that takes one key.
func guarded(t *testing.T, m *harness.Model, key string) string {
	at, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: at.Scheme, Host: at.Host})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"That key is not known here.","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/v1"
}

// others is a page about another profile than the window's: it signs in to a provider there, signs out, and has an action that needs a
// provider there.
var others = component.New(func(c *state.Ctx, address string) element.Node {
	const profile = "other"
	on, open := state.UseState(c, false)
	name, called := state.UseState(c, "")
	out := signin.UseSignOut(c, profile, "the provider", func() { called("") })
	ask := link.Do(c, link.Act[struct{}]{Name: "Ask", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		all, err := providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{Profile: profile})
		if err == nil && !slices.ContainsFunc(all.GetProviders(), func(p *providerv1.Provider) bool { return len(p.GetAccounts()) > 0 }) {
			return link.Outcome{Tone: link.Broke, Said: "Nothing can answer there.", Need: link.NeedSignIn, Of: profile}, nil
		}
		return link.Did("It answered."), err
	}})
	commands := []ui.Command{ui.Can("Sign in", "s", func() { open(true) }), ui.Do("Sign out", "o", out, icebath.SignInSubject{Kind: icebath.SignInProvider, Name: name}), ui.Do("Ask", "a", ask, struct{}{})}
	ui.UseCommands(c, commands...)
	var dialog element.Node
	if on {
		dialog = signin.Dialog(signin.DialogProps{Close: func() { open(false) }, Props: signin.Props{Profile: profile, Settings: map[string]string{"base_url": address},
			Subject: icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: "custom"}, Done: func(s *icebath.SignedIn) { called(s.SignIn.GetSubject().GetName()) }}})
	}
	return component.Col(component.Props{Gap: 1}, ui.Buttons(false, commands...), component.Text("Provider: "+name), ui.Outcome(ask), dialog)
})

func TestAnotherProfileSignsIn(t *testing.T) {
	const key = "sk-right-0123456789abcdef"
	address := guarded(t, harness.NewModel(t), key)
	r := harness.Start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(background(t), &profilev1.CreateRequest{Name: "other"}); err != nil {
			t.Fatal(err)
		}
	}, Places: []shell.Place{{ID: "desk", Title: "Desk", Letter: "d", Pages: []shell.Page{{ID: "desk", Title: "Desk", View: func(shell.Visit) element.Node { return others(address) }}},
		Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: signin.Needed}}}})
	// keys counts the accounts of a profile that work. A provider at an address of its own works without one too, so the provider does not tell.
	keys := func(profile string) (n int) {
		all, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{Profile: profile})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range all.GetProviders() {
			for _, a := range p.GetAccounts() {
				if a.GetStatus() == "ready" {
					n++
				}
			}
		}
		return n
	}
	only := func(what string, other int) {
		t.Helper()
		if got, mine := keys("other"), keys("default"); got != other || mine != 0 {
			t.Fatalf("%s, the other profile has %d accounts that work, not %d, and the window's has %d, not 0.", what, got, other, mine)
		}
	}
	r.See("Provider:")
	r.Keys("s")
	r.See("signs in the profile other")
	r.Until("the ways", func() bool { return r.Focus() == "listbox Ways to sign in" })
	r.Shot("signin-other-profile-small")
	r.Keys("enter")
	r.Until("the key field", func() bool { return r.Focus() == "textbox API key" })
	r.Type(key)
	r.Keys("enter")
	r.Gone("Another way")
	r.Until("the sign-in", func() bool { return keys("other") == 1 })
	only("After the sign-in", 1)
	r.Gone("API key")
	r.Keys("o")
	r.See("Sign out of the provider?")
	r.Keys("y")
	r.Until("the sign-out", func() bool { return keys("other") == 0 })
	only("After the sign-out", 0)

	// An action names the profile it needs a sign-in in, and the sheet of the window connects a provider there.
	r.Keys("a")
	r.See("Nothing can answer there.")
	r.Until("something to connect", func() bool { return r.Focus() == "listbox What to connect" || r.Focus() == "listbox Ways to sign in" })
	if r.Focus() == "listbox What to connect" {
		r.Keys("/")
		r.Type("custom")
		r.Keys("enter", "enter")
		r.See("Server address")
		r.Type(address)
		r.Keys("enter")
		r.See("Connect without a key")
		r.Keys("down")
	}
	r.Keys("enter")
	r.Until("the key field", func() bool { return r.Focus() == "textbox API key" })
	r.Type(key)
	r.Keys("enter")
	r.See("It answered.")
	only("After the action", 1)
}

func TestAWrongKeyKeepsWhatWasTyped(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			address := guarded(t, harness.NewModel(t), "sk-right-0123456789abcdef")
			r := start(t, o, icebath.SignInSubject{})
			r.See("Anthropic")
			r.Keys("/")
			r.Type("custom")
			r.Keys("enter", "enter")
			r.See("Server address")
			r.Type(address)
			r.Keys("enter")
			r.See("Connect without a key")
			r.Keys("down", "enter")
			r.Until("the question", func() bool { return r.Focus() == "textbox API key" })
			r.Type("sk-wrong-0123456789abcdef")
			r.Shot("signin-key-" + name)
			if r.Shows("sk-wrong") {
				t.Fatal("The key is shown.")
			}
			r.Keys("enter")
			r.Until("why the key did not do", func() bool { return r.Shows("Another way") })
			r.Shot("signin-key-refused-" + name)
			if at := r.Focus(); at != "textbox API key" {
				t.Fatalf("The key should have the keyboard, not %s.\n%s", at, r.Text())
			}
			if !r.Shows(strings.Repeat("•", len("sk-wrong-0123456789abcdef"))) {
				t.Fatalf("What the person typed is gone:\n%s", r.Text())
			}
			listed, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
			if err != nil || len(listed.GetProviders()) != 0 {
				t.Fatalf("A refused key left a provider behind: %v %v", listed, err)
			}
			// What was typed is selected, so typing replaces it.
			r.Type("sk-right-0123456789abcdef")
			r.Keys("enter")
			r.See("Connected ")
			listed, err = providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
			if err != nil || len(listed.GetProviders()) != 1 || !listed.GetProviders()[0].GetReady() || listed.GetProviders()[0].GetAccounts()[0].GetStatus() != "ready" {
				t.Fatalf("The provider is not connected: %v %v", listed, err)
			}
		})
	}
}

// TestAFileAndAChoice signs in with a file that holds two accounts. Nothing beyond this computer can be reached, so the service that checks
// the account is where the test ends.
func TestAFileAndAChoice(t *testing.T) {
	file := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(file, []byte("[default]\naws_access_key_id = AKIATEST00000000000A\naws_secret_access_key = one\n\n[work]\naws_access_key_id = AKIATEST00000000000B\naws_secret_access_key = two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := start(t, harness.Options{Size: harness.Small}, icebath.SignInSubject{})
	r.See("Anthropic")
	r.Keys("/")
	r.Type("bedrock")
	r.Keys("enter", "enter")
	r.See("AWS credentials file")
	r.Until("the ways", func() bool { return r.Focus() == "listbox Ways to sign in" })
	for range 8 {
		if options := r.Find(utility.Query{Role: "option", State: style.Selected}); len(options) == 1 && strings.Contains(options[0].Text(), "AWS credentials file") {
			break
		}
		r.Keys("down")
	}
	r.Shot("signin-file-ways-small")
	r.Keys("enter")
	r.Until("the question for the file", func() bool { return r.Focus() == "textbox File" })
	r.Type(file)
	r.Shot("signin-file-small")
	r.Keys("enter")
	r.Until("the accounts in the file", func() bool { return r.Focus() == "listbox Answers" })
	r.See("work")
	r.Shot("signin-choice-small")
	r.Keys("down", "enter")
	r.See("✕ ")
	r.Shot("signin-choice-refused-small")
	listed, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
	if err != nil || len(listed.GetProviders()) != 0 {
		t.Fatalf("A sign-in that failed left a provider behind: %v %v", listed, err)
	}
	// Another answer can be given without giving the file again.
	r.Until("the answers again", func() bool { return r.Focus() == "listbox Answers" })
	r.TabTo("button", "Another way")
	r.Keys("enter")
	r.See("AWS credentials file")
}

// TestFollowCountsFromItsStart follows a sign-in that other work began and reads how long the screen says it has waited.
func TestFollowCountsFromItsStart(t *testing.T) {
	step := &signinv1.Step{Id: "flow-1", Link: "http://127.0.0.1:9/authorize", Open: true}
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "desk", Title: "Desk", Letter: "d", Pages: []shell.Page{{ID: "desk", Title: "Desk",
		View: func(shell.Visit) element.Node { return signin.Follow(signin.FollowProps{Step: step}) }}}}}})
	r.See("Waiting for you to finish in the browser")
	r.See(step.GetLink())
	if r.Shows(" second") {
		t.Fatalf("The wait has a length as it starts:\n%s", r.Text())
	}
	var said []string
	count := regexp.MustCompile(`browser +([0-9.,]+) seconds`)
	r.Until("how long it waits", func() bool { said = count.FindStringSubmatch(r.Text()); return said != nil })
	if n, err := strconv.ParseFloat(said[1], 64); err != nil || n < 5 || n > 60 {
		t.Fatalf("The screen says it waits for %s seconds.", said[1])
	}
	r.Shot("signin-follow-small")
}
