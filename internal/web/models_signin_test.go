package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
)

// oauthServer is an MCP server with a sign-in service of its own, on loopback.
type oauthServer struct {
	URL string

	mu       sync.Mutex
	expires  int  // How long a code lasts, in seconds.
	approved bool // The person entered the code.
	denied   bool // The person refused the browser sign-in.
}

func newOAuth(t *testing.T) *oauthServer {
	s := &oauthServer{expires: 600}
	server := httptest.NewServer(http.HandlerFunc(s.answer))
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

func (s *oauthServer) set(change func(*oauthServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func (s *oauthServer) answer(w http.ResponseWriter, r *http.Request) {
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

// add gives a profile the MCP server.
func (s *oauthServer) add(r *rig, profile string) {
	r.t.Helper()
	config, err := json.Marshal(map[string]any{"url": s.URL + "/mcp", "auth": "oauth"})
	if err != nil {
		r.t.Fatal(err)
	}
	ask(r, mcpv1connect.NewMcpServiceClient(r.Conn).Save, &mcpv1.SaveRequest{Profile: profile, Name: "acme", Settings: string(config)})
}

// acme returns how the sign-in to the MCP server stands in a profile.
func acme(r *rig, profile string) *signinv1.SignIn {
	r.t.Helper()
	return ask(r, signinv1connect.NewSignInServiceClient(r.Conn).List, &signinv1.ListRequest{Profile: profile, Subject: &signinv1.Subject{Kind: "mcp", Name: "acme"}}).GetSignIns()[0]
}

// settled waits until the server's own first connection to the MCP server is over. A sign-in that starts meanwhile gets its refusal.
func (r *rig) settled(profile string) {
	r.t.Helper()
	r.Eventually("the server's first connection to end", func() bool { return acme(r, profile).GetState() == signinv1.State_STATE_REVOKED })
}

// desk registers a page of another place. Its button is an action that needs the sign-in to the MCP server in a profile, and says when it ran.
func (r *rig) desk(profile string) {
	r.t.Helper()
	r.Eval(`(async () => {
  const [{ places, register }, { h }, { act }, { did, failed }, { SignInService }, { layout, pageHead }, { button, outcome }, { go }] = await Promise.all(['shell/registry', 'core/dom', 'link/act', 'link/outcome', 'gen/signin', 'shell/layout', 'ui/parts', 'core/router'].map((m) => import('/webapp/js/' + m + '.js')))
  const profile = `+quoted(profile)+`, subject = { kind: 'mcp', name: 'acme' }
  window.ran = 0
  const view = () => {
    const use = act('Use the tools', () => SignInService.List({ profile, subject }), (a) => { window.ran++; return a.signIns[0].state === 'STATE_SIGNED_IN' ? did('The tools of acme are here.') : { ...failed('acme needs a sign-in.'), need: 'signin', subject: { ...subject, profile } } })
    return layout({ head: pageHead({ title: 'Desk' }), main: h('div.pad', button({ title: 'Use the tools', run: () => { use.run() } }, { action: use, focus: true }), outcome(use)) })
  }
  // Every place is there already, so the page takes the row of one of them. The pages of that place stay.
  places.splice(places.findIndex((p) => p.id === 'toolbox'), 1)
  register([{ id: 'toolbox', title: 'Toolbox', letter: 'b', pages: [{ id: 'desk', title: 'Desk', view }] }])
  go('/webapp/desk')
})()`, nil)
	r.Until("the action", focused(`e.innerText === 'Use the tools'`))
}

// wants presses the action of the desk and waits for the sheet.
func (r *rig) wants() {
	r.t.Helper()
	r.Press("Enter")
	r.Until("the ways to sign in", inDialog+` && `+focused(`e.matches('.way')`))
}

func withAcme(t *testing.T, o options) (*rig, *oauthServer) {
	s := newOAuth(t)
	o.Prepare = func(r *rig) {
		s.add(r, "")
	}
	o.Path = "providers"
	r := open(t, o)
	r.Until("the window", `document.querySelector('.hop')`)
	r.settled("")
	r.Press("Escape")
	r.desk("")
	return r, s
}

// TestABrowserSignIn opens the page of the sign-in in a tab of the same browser, which comes back to the server's computer by itself.
func TestABrowserSignIn(t *testing.T) {
	for name, o := range map[string]options{"dark": {}, "light": {Light: true}, "phone": {Phone: true}} {
		t.Run(name, func(t *testing.T) {
			r, _ := withAcme(t, o)
			r.wants()
			r.See("acme needs a sign-in.")
			r.take("signin-mcp-ways-" + name)
			r.Press("Enter")
			r.Until("the action done after the sign-in", `!`+inDialog+` && document.querySelector('.outcome.good')?.innerText.includes('The tools of acme are here.')`)
			if got := acme(r, ""); got.GetState() != signinv1.State_STATE_SIGNED_IN {
				t.Fatalf("The server does not have the sign-in: %v", got)
			}
			var ran int
			if r.Eval("window.ran", &ran); ran != 2 {
				t.Errorf("The action ran %d times: once before the sign-in and once after it is right.", ran)
			}
		})
	}
}

// TestACodeRunsOutAndWorks signs in with a code: it runs out first, then the person enters the next one.
func TestACodeRunsOutAndWorks(t *testing.T) {
	r, s := withAcme(t, options{})
	s.set(func(s *oauthServer) { s.expires = 2 })
	r.wants()
	r.Press("ArrowDown", "Enter")
	r.See("WXYZ-1234")
	r.Until("the wait in words", inDialog+`.innerText.includes('Waiting until you entered the code')`)
	r.take("signin-code")
	r.Until("the end of the code, with trying again at hand", focused(`e.innerText === 'Try again'`))
	r.take("signin-expired")
	s.set(func(s *oauthServer) { s.expires, s.approved = 600, true })
	r.Press("Enter")
	r.Until("the action done", `document.querySelector('.outcome.good')`)
	if acme(r, "").GetState() != signinv1.State_STATE_SIGNED_IN {
		t.Fatal("The server does not have the sign-in.")
	}
}

// TestARefusedSignIn is told no by the other side, goes back to the ways, and is cancelled on another one.
func TestARefusedSignIn(t *testing.T) {
	r, s := withAcme(t, options{})
	s.set(func(s *oauthServer) { s.denied = true })
	r.wants()
	r.Press("Enter")
	r.Until("the reason", inDialog+`?.querySelector('.ended .note')?.innerText.length > 10`)
	r.take("signin-denied")
	r.Reach("Another way")
	r.Press("Enter")
	r.Until("the ways", focused(`e.matches('.way')`))
	r.Press("ArrowDown", "Enter")
	r.See("WXYZ-1234")
	r.Eventually("a sign-in that runs", func() bool { return acme(r, "").GetFlow() != "" })
	r.Reach("Cancel")
	r.Press("Enter")
	r.Until("the ways again", focused(`e.matches('.way')`))
	r.Eventually("no sign-in", func() bool { return acme(r, "").GetFlow() == "" })
	// Closing the sheet in the middle of a sign-in ends it too, and the action says why it did not run.
	r.Press("ArrowDown", "Enter")
	r.See("WXYZ-1234")
	r.Press("Escape")
	r.Until("the sheet to close", `!`+inDialog+` && document.querySelector('.outcome.bad')`)
	r.Eventually("no sign-in after the sheet closed", func() bool { return acme(r, "").GetFlow() == "" })
	// Going to another page takes the sheet and its sign-in along, and a link that asks for a sheet opens it on its own page.
	r.wants()
	r.Press("ArrowDown", "Enter")
	r.See("WXYZ-1234")
	r.Visit("usage")
	r.Until("the other page without the sheet", `!`+inDialog+` && location.pathname === '/webapp/usage'`)
	r.Eventually("no sign-in after the person went elsewhere", func() bool { return acme(r, "").GetFlow() == "" })
	r.Visit("providers?connect=custom")
	r.Until("the sheet of the link", focused(`e.type === 'url' && e.closest('[role=dialog]')`))
}

// TestASignInFromAnotherComputer signs in from a browser that came with the password. The browser's return does not reach the server by itself then, so
// the person pastes the address it ended on: a wrong one first.
func TestASignInFromAnotherComputer(t *testing.T) {
	s := newOAuth(t)
	r := open(t, options{Door: true, Path: "providers", Prepare: func(r *rig) {
		s.add(r, "")
	}})
	r.Allow("401", "400")
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the page", `document.querySelector('.hop')`)
	r.settled("")
	r.desk("")
	// The page of the sign-in would end on this computer, which the test's browser shares with the server, so it opens no tab.
	r.Eval(`window.open = () => null`, nil)
	r.wants()
	r.Press("Enter")
	r.Until("the page to open by hand and the field for the address", inDialog+`?.innerText.includes('did not open the page by itself') && [...document.querySelectorAll('[role=dialog] label')].some(l => l.innerText.includes('address the browser ended on'))`)
	r.Reach("The address the browser ended on")
	r.Type("http://127.0.0.1/nothing")
	r.Press("Enter")
	r.Until("the refusal, with what was pasted", inDialog+`?.querySelector('.f .e') && `+focused(`e.value === 'http://127.0.0.1/nothing'`))
	r.take("signin-paste-refused")
	var link string
	r.Eval(inDialog+`.querySelector('.linkline code').innerText`, &link)
	still := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	came, err := still.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	came.Body.Close()
	r.Clear()
	r.Type(came.Header.Get("Location"))
	r.Press("Enter")
	r.Until("the action done", `document.querySelector('.outcome.good')`)
	if acme(r, "").GetState() != signinv1.State_STATE_SIGNED_IN {
		t.Fatal("The server does not have the sign-in.")
	}
}

// TestASignInForAnotherProfile signs in for a profile that is not the window's, as a request of a conversation there does.
func TestASignInForAnotherProfile(t *testing.T) {
	s := newOAuth(t)
	address, _ := guarded(t, newModel(t), rightKey)
	s.set(func(s *oauthServer) { s.approved = true })
	// Only a browser that came with the password may create a profile.
	r := open(t, options{Door: true, Path: "providers"})
	r.Allow("401")
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the window", `document.querySelector('.hop')`)
	r.Eval(`Promise.all([import('/webapp/js/link/call.js'), import('/webapp/js/gen/profile.js')]).then(([{ send }, { ProfileService }]) => send(ProfileService.Create({ name: 'work' }))).then(() => {})`, nil)
	for _, profile := range []string{"default", "work"} {
		s.add(r, profile)
	}
	r.settled("default")
	before := acme(r, "default").GetState()
	r.Press("Escape")
	r.desk("work")
	r.wants()
	r.Until("whose sign-in it is", inDialog+`.innerText.includes('This is for the profile work.') && `+inDialog+`.innerText.includes('This window is in default')`)
	r.take("signin-other-profile")
	r.pick("Code")
	r.Until("the action done", `document.querySelector('.outcome.good')`)
	if there, here := acme(r, "work").GetState(), acme(r, "default").GetState(); there != signinv1.State_STATE_SIGNED_IN || here != before {
		t.Fatalf("The profile work is %s and the window's is %s.", there, here)
	}

	// Signing out and connecting a provider keep to the profile they are asked for too.
	r.Eval(`import('/webapp/js/models/signin.js').then(({ signInAccount }) => Promise.all([import('/webapp/js/ui/overlay.js'), import('/webapp/js/core/dom.js')]).then(([{ dialog }, { h }]) => { dialog('The account', () => h('div.confirm', signInAccount({ subject: { kind: 'mcp', name: 'acme' }, profile: 'work' }))) }))`, nil)
	r.Until("the account", inDialog+`?.innerText.includes('Signed in')`)
	r.take("signin-account")
	r.Reach("Sign out")
	r.Press("Enter")
	r.Until("the question names the profile", inDialog+` && document.body.innerText.includes('in the profile work?')`)
	r.ReachBack("Sign out")
	r.Press("Enter")
	r.Eventually("the sign-out", func() bool { return acme(r, "work").GetState() != signinv1.State_STATE_SIGNED_IN })
	r.Press("Escape")
	r.Until("no sheet", `!`+inDialog)
	r.Eval(`import('/webapp/js/models/signin.js').then(({ signIn }) => { signIn({ subject: { kind: 'provider_kind', name: 'custom' }, profile: 'work', settings: { base_url: `+quoted(address)+` } }).then((s) => { window.signed = s.signIn.subject.name }) })`, nil)
	r.Until("the ways", inDialog+`?.querySelector('.way, input[type=password]')`)
	if r.Has("[role=dialog] .way") {
		r.pick("API key")
	}
	r.Until("the key field", focused(`e.type === 'password'`))
	r.Type(rightKey)
	r.Press("Enter")
	r.Until("the end of it", `window.signed`)
	of := func(profile string) int {
		return len(ask(r, providerv1connect.NewProviderServiceClient(r.Conn).List, &providerv1.ListRequest{Profile: profile}).GetProviders())
	}
	if there, here := of("work"), of("default"); there != 1 || here != 0 {
		t.Fatalf("The profile work has %d providers and the window's has %d.", there, here)
	}
	r.See("in the profile work")
}

// TestASignInOtherWorkBegan adds an MCP server, which signs in while its own stream runs. The sheet's part of it shows on the page of that work.
func TestASignInOtherWorkBegan(t *testing.T) {
	s := newOAuth(t)
	s.set(func(s *oauthServer) { s.approved = false })
	r := open(t, options{Path: "providers"})
	r.Until("the window", `document.querySelector('.hop')`)
	r.Press("Escape")
	r.Eval(`(async () => {
  const [{ h }, { task }, { did, failed }, { McpService }, { followSignIn }, { button, outcome }, { dialog }] = await Promise.all(['core/dom', 'link/act', 'link/outcome', 'gen/plugins_mcp', 'models/signin', 'ui/parts', 'ui/overlay'].map((m) => import('/webapp/js/' + m + '.js')))
  dialog('Add a server', () => {
    const follow = followSignIn({ title: 'Sign in to acme' })
    const add = task('Add the server', () => McpService.Add({ name: 'acme', url: `+quoted(s.URL+"/mcp")+`, auth: 'oauth', flow: 'device' }), {
      progress: (_, m) => { if (m.signIn) follow.hear(m.signIn); return undefined }, outcome: (m) => (m.done ? (m.done.error ? failed(m.done.error) : did('The server is added.')) : null) })
    return h('div.confirm', button({ title: 'Add it', run: () => { add.run().then(follow.end) } }, { action: add }), follow.view, outcome(add))
  })
})()`, nil)
	r.Until("the button", focused(`e.innerText === 'Add it'`))
	r.Press("Enter")
	r.See("WXYZ-1234")
	r.take("signin-followed")
	s.set(func(s *oauthServer) { s.approved = true })
	r.Until("the server to be added, with nothing left of the sign-in", inDialog+`.innerText.includes('The server is added.') && !document.querySelector('.flow')`)
	if acme(r, "").GetState() != signinv1.State_STATE_SIGNED_IN {
		t.Fatal("The server that was added is not signed in to.")
	}
}

// TestAFileAndAChoice signs in with a file that holds two accounts. Nothing beyond this computer can be reached, so the service that checks the account
// is where the test ends.
func TestAFileAndAChoice(t *testing.T) {
	file := filepath.Join(scratch(t), "credentials")
	if err := os.WriteFile(file, []byte("[default]\naws_access_key_id = AKIATEST00000000000A\naws_secret_access_key = one\n\n[work]\naws_access_key_id = AKIATEST00000000000B\naws_secret_access_key = two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := open(t, options{Path: "providers"})
	r.Until("the page", `document.querySelector('.hop')`)
	r.Press("Escape", "c")
	r.Until("the search", focused(`e.matches('[role=dialog] .search input')`))
	r.Type("bedrock")
	r.Press("ArrowDown", "Enter")
	r.pick("AWS credentials file")
	r.Until("the question for the file", inDialog+`?.querySelector('input[type=file]')`)
	r.take("signin-file")
	r.Reach("Or the path of a file")
	r.Type(file)
	r.Press("Enter")
	r.Until("the accounts in the file", focused(`e.matches('.way')`)+` && `+inDialog+`.innerText.includes('work')`)
	r.take("signin-choice")
	r.Press("ArrowDown", "Enter")
	r.Within(4*patience, "why it did not work", inDialog+`?.querySelector('.e')?.innerText.length > 5`)
	r.take("signin-choice-refused")
	if n := len(listed(r).GetProviders()); n != 0 {
		t.Fatalf("A sign-in that failed left %d providers behind.", n)
	}
	r.Until("the answers again", inDialog+`.querySelectorAll('.way').length >= 2`)
}

// TestTheFirstReply goes from a fresh server to a first reply by keyboard alone: the message is typed first, the sheet asks for what is missing, and
// the message goes once it is there.
func TestTheFirstReply(t *testing.T) {
	for name, o := range map[string]options{"wide": {}, "phone": {Phone: true}} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t)
			address, _ := guarded(t, m, rightKey)
			r := open(t, o)
			r.Allow("400")
			r.Visit("chat")
			r.Until("the message field", `document.activeElement === `+field)
			r.Type("What is the plan?")
			r.Press("Enter")
			r.Until("the sheet", inDialog+`?.innerText.includes('Choose a model first') && `+focused(`e.matches('[role=dialog] .search input')`))
			r.take("first-connect-" + name)
			r.Type("custom")
			r.Until("the hits", inDialog+`.querySelectorAll('.way').length < 4`)
			r.Press("Enter")
			r.Until("the address", focused(`e.type === 'url'`))
			r.Type(address)
			r.Press("Enter")
			r.pick("API key")
			r.Until("the key", focused(`e.type === 'password'`))
			r.Type(rightKey)
			r.Press("Enter")
			r.Until("the models", focused(`e.matches('.way')`)+` && `+inDialog+`.innerText.includes('model-a')`)
			r.take("first-model-" + name)
			r.Press("Enter")
			r.Until("the message on its way", `!`+inDialog+` && location.pathname.length > '/webapp/chat/'.length && `+field+`?.value === ''`)
			r.Eventually("the message at the model", func() bool {
				return slices.ContainsFunc(m.Asked(), func(text string) bool { return strings.Contains(text, "What is the plan?") })
			})
			var session string
			r.Eval(`location.pathname.split('/').pop()`, &session)
			r.Eventually("the reply", func() bool {
				return strings.Contains(ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Page, &sessionsv1.PageRequest{Id: session}).String(), "Understood.")
			})
		})
	}
}
