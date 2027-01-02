package tui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/prompts"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// connectionModel calls manage_connections with the JSON after "manage " in a message, and keeps every tool result.
type connectionModel struct {
	mu      sync.Mutex
	results []string
}

func (m *connectionModel) result(n int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n >= len(m.results) {
		return ""
	}
	return m.results[n]
}

func (m *connectionModel) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.results)
}

func (m *connectionModel) serve(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qa-model","object":"model","context_length":200000}]}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		if !body.Stream {
			_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","model":"qa-model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Short answer."}}]}`))
			return
		}
		role, last := "", ""
		for _, msg := range body.Messages {
			if msg.Role != "user" && msg.Role != "tool" {
				continue
			}
			role = msg.Role
			if s, ok := msg.Content.(string); ok {
				last = s
				continue
			}
			last = ""
			parts, _ := msg.Content.([]any)
			for _, part := range parts {
				if p, ok := part.(map[string]any); ok {
					last += fmt.Sprint(p["text"])
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(delta map[string]any, finish any) {
			data, _ := json.Marshal(map[string]any{"id": "c", "object": "chat.completion.chunk", "model": "qa-model",
				"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		if role == "tool" {
			m.mu.Lock()
			m.results = append(m.results, last)
			m.mu.Unlock()
		}
		_, args, manage := strings.Cut(last, "manage ")
		if role == "user" && manage {
			var call json.RawMessage
			_ = json.NewDecoder(strings.NewReader(args)).Decode(&call)
			send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprintf("call_%d", len(body.Messages)),
				"type": "function", "function": map[string]any{"name": "manage_connections", "arguments": string(call)}}}}, nil)
			send(map[string]any{}, "tool_calls")
		} else {
			send(map[string]any{"role": "assistant", "content": "Ready."}, nil)
			send(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func connectionApp() app.Options {
	return app.Options{
		Size:         style.Size{W: 144, H: 44},
		Theme:        theme.Dark,
		Capabilities: &app.Capabilities{ColorProfile: app.ProfileTrueColor, MouseSGR: true, UnicodeCore: true},
	}
}

// TestQAConnection answers connection prompts that a live server opens during agent turns.
func TestQAConnection(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	dir := t.TempDir()
	opened := filepath.Join(dir, "opened")
	opener := filepath.Join(dir, "open.sh")
	if err := os.WriteFile(opener, []byte("#!/bin/sh\nprintf %s \"$1\" > '"+opened+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", opener)

	fake := fakeMCP(t)
	var mu sync.Mutex
	auth := ""
	keyed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = r.Header.Get("Authorization") + " " + r.Header.Get("X-Region")
		mu.Unlock()
		fake.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(keyed.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()
	model := &connectionModel{}
	if _, err := svcs.Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "qa", BaseUrl: model.serve(t).URL + "/v1"}); err != nil {
		t.Fatalf("add provider: %v", err)
	}
	if _, err := svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: "qa", Model: "qa-model"}); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	catalog := filepath.Join(dir, "qa-catalog")
	if err := os.MkdirAll(filepath.Join(catalog, "qa-keyed"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "manifest_version: 1\nname: qa-keyed\ndescription: Keyed entry.\nsource: https://example.com\ntransport:\n  type: http\n  url: " + keyed.URL + "/mcp\n" +
		"  headers:\n    Authorization: \"Bearer ${MCP_QA_KEYED_API_KEY}\"\n    X-Region: \"${QA_REGION}\"\nauth:\n  type: api_key\n  env:\n" +
		"    - name: MCP_QA_KEYED_API_KEY\n      prompt: API token\n      required: true\n      secret: true\n" +
		"    - name: QA_REGION\n      prompt: Region\n      required: true\n      secret: false\n      default: eu-west\n" +
		"post_install: Create a token on the Keys page.\n"
	if err := os.WriteFile(filepath.Join(catalog, "qa-keyed", "manifest.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svcs.Config.Set(ctx, &configv1.SetRequest{Key: "tools.mcp.catalog_dir", Value: catalog, Consented: true}); err != nil {
		t.Fatalf("catalog_dir: %v", err)
	}
	for name, settings := range map[string]string{
		"notes":  `{"url": "` + fake.URL + `/mcp", "enabled": false}`,
		"spare":  `{"url": "` + fake.URL + `/mcp?spare=1", "enabled": false}`,
		"secure": `{"url": "` + fake.URL + `/oauth", "auth": "oauth"}`,
	} {
		if _, err := svcs.MCP.Save(ctx, &mcpv1.SaveRequest{Name: name, Settings: settings}); err != nil {
			t.Fatalf("save %s: %v", name, err)
		}
	}

	opts := connectionApp()
	h := utility.Render(t, tui.Root(runtime), &utility.Options{Options: opts})
	h.Advance(250 * time.Millisecond)
	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	hasText := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); {
			if time.Now().After(end) {
				savePNG(t, h, qaDir, "connection_failed.png")
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		h.Advance(80 * time.Millisecond)
	}
	click := func(id string) {
		t.Helper()
		wait("#"+id, func() bool { return has(id) })
		clickID(t, h, id)
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(5 * time.Second)
		savePNG(t, h, qaDir, name)
	}
	state := func(name string) string {
		for _, it := range runtime.Prompts.Store.Get().Items {
			for _, tgt := range it.Connection.GetTargets() {
				if tgt.GetName() == name {
					return tgt.GetState()
				}
			}
		}
		return ""
	}
	say := func(msg string) {
		t.Helper()
		clickID(t, h, "chat-composer")
		h.Paste(msg)
		h.Advance(60 * time.Millisecond)
		h.Press("enter")
	}
	idle := func() bool {
		s := runtime.SessionStore.Get()
		return s.SessionID != "" && s.Transcript != nil && s.Live && !s.Busy
	}
	ended := func(n int) string {
		t.Helper()
		wait("the turn to end", func() bool { return model.count() > n && idle() && len(runtime.Prompts.Store.Get().Items) == 0 })
		return model.result(n)
	}

	say("Hello")
	wait("the first reply", idle)
	// The runtime watches the open session, which is what makes the server open a prompt for this client.

	// Approve one server and skip the other from the dock.
	say(`manage {"action":"enable","connectors":["notes","spare"]}`)
	wait("enable prompt", func() bool { return has("mcp-approve-notes") && has("mcp-approve-spare") })
	shot("connection_enable_144.png")
	h.Resize(style.Size{W: 80, H: 24})
	shot("connection_enable_80.png")
	for _, id := range []string{"mcp-approve-notes", "mcp-skip-notes", "mcp-continue", "chat-composer"} {
		if !has(id) {
			t.Fatalf("%s is not on screen at 80x24", id)
		}
	}
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(100 * time.Millisecond)
	click("mcp-approve-notes")
	wait("notes to connect", func() bool { return state("notes") == "connected" })
	click("mcp-skip-spare")
	if out := ended(0); !strings.Contains(out, "skipped") || !strings.Contains(out, "connected") {
		t.Fatalf("enable result: %s", out)
	}

	// Install with a secret and a default.
	say(`manage {"action":"install","connectors":["qa-keyed"]}`)
	click("mcp-details-qa-keyed")
	wait("the value inputs", func() bool { return has("mcp-target-value-MCP_QA_KEYED_API_KEY") && has("mcp-target-value-QA_REGION") })
	shot("connection_values_144.png")
	click("mcp-target-approve")
	wait("the missing value", func() bool { return hasText("Enter MCP_QA_KEYED_API_KEY") })
	click("mcp-target-value-MCP_QA_KEYED_API_KEY")
	h.Paste("qa-token-value")
	h.Advance(60 * time.Millisecond)
	if hasText("qa-token-value") {
		t.Fatal("the secret is shown")
	}
	click("mcp-target-approve")
	if out := ended(1); !strings.Contains(out, "connected") || strings.Contains(out, "qa-token-value") {
		t.Fatalf("install result: %s", out)
	}
	mu.Lock()
	if auth != "Bearer qa-token-value eu-west" {
		t.Fatalf("the server got %q", auth)
	}
	mu.Unlock()

	// Sign in with a pasted redirect address.
	say(`manage {"action":"authorize","connectors":["secure"]}`)
	click("mcp-details-secure")
	wait("the paste input", func() bool { return has("mcp-target-paste") })
	shot("connection_signin_144.png")
	h.Resize(style.Size{W: 80, H: 24})
	shot("connection_signin_80.png")
	click("mcp-target-paste")
	h.Type("http")
	h.Advance(100 * time.Millisecond)
	wait("the paste input to scroll into view", func() bool {
		b := h.Get(utility.Query{ID: "mcp-target-paste"}).Layout().Bounds
		return b.Y > 0 && b.Y+b.H < 20
	})
	shot("connection_signin_80_paste.png")
	for range 4 {
		h.Press("backspace")
	}
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(100 * time.Millisecond)
	click("mcp-target-copy")
	link, err := h.Terminal().ReadClipboard()
	if err != nil {
		t.Fatalf("clipboard: %v", err)
	}
	click("mcp-target-open")
	wait("the link to open", func() bool { got, _ := os.ReadFile(opened); return link != "" && string(got) == link })
	at, err := url.Parse(link)
	if err != nil || at.Query().Get("redirect_uri") == "" {
		t.Fatalf("sign-in link = %q, %v", link, err)
	}
	click("mcp-target-paste")
	h.Paste("http://127.0.0.1/nothing")
	click("mcp-target-paste-submit")
	wait("the refusal", func() bool { return hasText("code") && has("mcp-target-paste") })
	shot("connection_signin_refused_144.png")
	click("mcp-target-paste")
	h.Paste(at.Query().Get("redirect_uri") + "?code=qa&state=" + url.QueryEscape(at.Query().Get("state")))
	click("mcp-target-paste-submit")
	if out := ended(2); !strings.Contains(out, "connected") {
		t.Fatalf("authorize result: %s", out)
	}

	// Cancel a sign-in, then continue without it.
	if _, err := svcs.SignIn.SignOut(ctx, &signinv1.SignOutRequest{Subject: &signinv1.Subject{Kind: icebath.SignInMCP, Name: "secure"}}); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	say(`manage {"action":"authorize","connectors":["secure"]}`)
	click("mcp-details-secure")
	click("mcp-target-cancel")
	wait("the cancelled sign-in", func() bool { return state("secure") == "failed" && has("mcp-target-approve") })
	shot("connection_cancelled_144.png")
	click("mcp-target-approve")
	wait("a new link", func() bool { return state("secure") == "initiated" && has("mcp-target-open") })
	click("mcp-target-dialog-close")
	click("mcp-continue")
	if out := ended(3); !strings.Contains(out, "not_connected") {
		t.Fatalf("continue result: %s", out)
	}

	// Answer an offer of servers in words.
	say(`manage {"action":"display","connectors":["linear","figma"]}`)
	click("mcp-said")
	h.Paste("Connect linear")
	h.Advance(60 * time.Millisecond)
	shot("connection_offer_144.png")
	h.Resize(style.Size{W: 80, H: 24})
	shot("connection_offer_80.png")
	click("mcp-said-submit")
	if out := ended(4); !strings.Contains(out, "Connect linear") {
		t.Fatalf("display result: %s", out)
	}

	// Rows a live server does not easily produce are fixtures.
	long := "npx -y @example/files-server --root /srv/projects/customer-data --mode read-write --exclude node_modules --log-level debug --allow-network --final-flag"
	runtime.Prompts.SetConnections([]*mcpv1.Operation{{Id: "qa-long", Action: "install", Deadline: timestamppb.New(time.Now().Add(9 * time.Minute)), Targets: []*mcpv1.Target{
		{Name: "files", Kind: "mcp", State: "pending", Instructions: strings.Repeat("Read the setup page before you approve this server. ", 12),
			Launch: &mcpv1.Launch{Kind: "stdio", Target: long, Cwd: "/srv/projects", Env: []string{"FILES_TOKEN", "FILES_REGION"}}},
		{Name: "broken", Kind: "mcp", State: "failed", Detail: "The server did not answer in time.", Launch: &mcpv1.Launch{Kind: "stdio", Target: "broken-mcp"}},
		{Name: "issues", Kind: "mcp", State: "initiated", Launch: &mcpv1.Launch{Kind: "remote", Target: "https://mcp.example.com/mcp"}},
		{Name: "docs", Kind: "skill", State: "connected", Resolved: true, Tools: []string{"find", "open"}},
	}}})
	wait("the fixture", func() bool { return has("mcp-details-files") })
	if has("mcp-approve-files") {
		t.Fatal("a shortened row can be approved in the dock")
	}
	shot("connection_fixture_80.png")
	for _, id := range []string{"mcp-continue", "chat-composer"} {
		if !has(id) {
			t.Fatalf("%s is not on screen at 80x24", id)
		}
	}
	click("mcp-details-files")
	shot("connection_details_80.png")
	h.Resize(style.Size{W: 144, H: 44})
	shot("connection_details_144.png")
	click("mcp-target-dialog-close")
	shot("connection_fixture_144.png")
}

// TestQAConnectionRequests checks the exact requests the prompt sends.
func TestQAConnectionRequests(t *testing.T) {
	op := &mcpv1.Operation{Id: "op", Session: "sess", Action: "install", Targets: []*mcpv1.Target{
		{Name: "keyed", State: "pending", Required: []*mcpv1.EnvSpec{{Name: "KEY", Required: true, Secret: true}, {Name: "REGION", Default: "eu"}, {Name: "NOTE"}}},
		{Name: "plain", State: "pending", Launch: &mcpv1.Launch{Kind: "stdio", Target: "plain-mcp ."}},
	}}
	offer := &mcpv1.Operation{Id: "offer", Session: "sess", Action: "display", Display: &mcpv1.Display{Suggested: []string{"linear"}}}
	var got []*mcpv1.RespondRequest
	store := state.NewStore(op)
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		cur := state.Use(c, store)
		return prompts.Dock(prompts.DockProps{
			Theme:    state.Use(c, app.Theme),
			Viewport: state.Use(c, app.Viewport),
			Snap:     rt.PromptSnapshot{Items: []rt.PromptItem{{Kind: rt.PromptConnection, Key: cur.GetId(), Connection: cur}}},
			H: prompts.Handlers{OnRespondMCP: func(req *mcpv1.RespondRequest, done func()) {
				got = append(got, req)
				done()
			}},
		})
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{Options: connectionApp()})
	h.Advance(100 * time.Millisecond)
	last := func(n int) *mcpv1.RespondRequest {
		t.Helper()
		if len(got) != n {
			t.Fatalf("%d requests, want %d: %v", len(got), n, got)
		}
		req := got[n-1]
		if req.GetSession() != "sess" || req.GetRequestId() == "" || (n > 1 && req.GetRequestId() == got[n-2].GetRequestId()) {
			t.Fatalf("request %v", req)
		}
		return req
	}
	answer := func(req *mcpv1.RespondRequest, name, status string, env map[string]string) {
		t.Helper()
		if len(req.GetAnswers()) != 1 || req.GetSettle() || req.GetSaid() != "" || req.GetId() != "op" {
			t.Fatalf("request %v", req)
		}
		if a := req.GetAnswers()[0]; a.GetName() != name || a.GetStatus() != status || !maps.Equal(a.GetEnv(), env) {
			t.Fatalf("answer %v", a)
		}
	}

	clickID(t, h, "mcp-approve-plain")
	answer(last(1), "plain", "approved", nil)
	clickID(t, h, "mcp-skip-plain")
	answer(last(2), "plain", "skipped", nil)
	clickID(t, h, "mcp-details-keyed")
	clickID(t, h, "mcp-target-value-KEY")
	h.Paste("s3cret")
	h.Advance(60 * time.Millisecond)
	clickID(t, h, "mcp-target-approve")
	answer(last(3), "keyed", "approved", map[string]string{"KEY": "s3cret", "REGION": "eu"})
	// The value is gone after the call.
	clickID(t, h, "mcp-target-approve")
	last(3)
	clickID(t, h, "mcp-target-dialog-close")
	clickID(t, h, "mcp-continue")
	if req := last(4); !req.GetSettle() || len(req.GetAnswers()) != 0 {
		t.Fatalf("continue %v", req)
	}

	store.Set(offer)
	h.Advance(100 * time.Millisecond)
	clickID(t, h, "mcp-said-submit")
	last(4)
	clickID(t, h, "mcp-said")
	h.Paste("Connect linear")
	h.Press("enter")
	h.Advance(60 * time.Millisecond)
	if req := last(5); req.GetId() != "offer" || req.GetSaid() != "Connect linear" || req.GetSettle() || len(req.GetAnswers()) != 0 {
		t.Fatalf("said %v", req)
	}
	clickID(t, h, "mcp-suggest-linear")
	h.Advance(60 * time.Millisecond)
	if req := last(6); req.GetId() != "offer" || req.GetSaid() != "Connect linear" || req.GetSettle() || len(req.GetAnswers()) != 0 {
		t.Fatalf("suggested click %v", req)
	}
}
