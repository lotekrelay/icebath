package tui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// fakeMCP serves two MCP tools at /mcp, and at /oauth behind an OAuth sign-in.
func fakeMCP(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	rpc := func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Version string `json:"protocolVersion"`
			} `json:"params"`
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if msg.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": msg.Params.Version, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "fake", "version": "1"}}
		case "tools/list":
			schema := map[string]any{"type": "object", "properties": map[string]any{}}
			result = map[string]any{"tools": []any{
				map[string]any{"name": "find_notes", "description": "Search notes by text.", "inputSchema": schema, "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "delete_note", "description": "Delete a note.", "inputSchema": schema, "annotations": map[string]any{"destructiveHint": true}},
			}}
		default:
			reply(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
			return
		}
		reply(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}
	mux.HandleFunc("/mcp", rpc)
	mux.HandleFunc("/oauth", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer qa-access" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/prm"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rpc(w, r)
	})
	mux.HandleFunc("/prm", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"resource": srv.URL + "/oauth", "authorization_servers": []string{srv.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token",
			"registration_endpoint": srv.URL + "/register", "response_types_supported": []string{"code"},
			"code_challenge_methods_supported": []string{"S256"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var client map[string]any
		_ = json.NewDecoder(r.Body).Decode(&client)
		client["client_id"] = "qa-client"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(client)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"access_token": "qa-access", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "qa-refresh"})
	})
	return srv
}

func TestQATools(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	// A remote shell never opens a real browser for the OAuth sign-in below.
	t.Setenv("SSH_TTY", "/dev/null")
	fake := fakeMCP(t)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(q utility.Query) bool { return len(h.Find(q)) > 0 }
	step := ""
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "tools_failed.png")
				t.Fatalf("%s: timed out waiting for %s", step, what)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(40 * time.Millisecond)
		}
		h.Advance(80 * time.Millisecond)
	}
	waitText := func(text string) {
		t.Helper()
		wait(fmt.Sprintf("text %q", text), func() bool { return has(utility.Query{Text: text}) })
	}
	waitID := func(id string) {
		t.Helper()
		wait("#"+id, func() bool { return has(utility.Query{ID: id}) })
	}
	gone := func(id string) {
		t.Helper()
		wait("#"+id+" to close", func() bool { return !has(utility.Query{ID: id}) })
	}
	click := func(id string) {
		t.Helper()
		waitID(id)
		if els := h.Find(utility.Query{ID: id}); len(els) > 0 {
			h.Act(func() { els[0].ScrollIntoView(style.Center) })
			h.Advance(60 * time.Millisecond)
		}
		clickID(t, h, id)
	}
	fill := func(id, text string) {
		t.Helper()
		click(id)
		h.Press("ctrl+end")
		for range 120 {
			h.Press("backspace")
		}
		h.Paste(text)
		h.Advance(40 * time.Millisecond)
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(4 * time.Second)
		savePNG(t, h, qaDir, name)
	}
	server := func(name string) *mcpv1.Server {
		t.Helper()
		resp, err := svcs.MCP.List(ctx, &mcpv1.ListRequest{})
		if err != nil {
			t.Fatalf("%s: List: %v", step, err)
		}
		for _, s := range resp.GetServers() {
			if s.GetName() == name {
				return s
			}
		}
		return nil
	}

	step = "open MCP servers"
	clickID(t, h, "hdr-search")
	h.Type("MCP servers")
	h.Press("enter")
	waitText("No MCP servers configured")
	shot("tools_mcp_empty.png")

	step = "add by URL"
	click("mcp-add")
	shot("tools_mcp_add_command.png")
	click("mcp-add-mode-url")
	fill("mcp-add-name", "notes")
	fill("mcp-add-url", fake.URL+"/mcp")
	click("mcp-add-auth-token")
	waitID("mcp-add-token")
	shot("tools_mcp_add_url.png")
	click("mcp-add-auth-")
	click("mcp-add-submit")
	gone("mcp-add-dialog")
	waitID("mcp-edit-notes")
	if s := server("notes"); s == nil || !s.GetEnabled() {
		t.Fatalf("notes was not added: %v", s)
	}

	step = "failed command"
	click("mcp-add")
	fill("mcp-add-name", "broken")
	fill("mcp-add-command", "false --flag")
	fill("mcp-add-env", "TOKEN=${QA_TOKEN}")
	click("mcp-add-submit")
	waitText("so it was not added")
	shot("tools_mcp_add_error.png")
	click("mcp-add-keep")
	click("mcp-add-submit")
	waitID("mcp-add-done")
	shot("tools_mcp_add_note.png")
	click("mcp-add-done")
	if s := server("broken"); s == nil || s.GetEnabled() || len(s.GetMissing()) != 1 {
		t.Fatalf("broken was not saved turned off: %v", s)
	}

	step = "add by JSON"
	click("mcp-add")
	click("mcp-add-mode-json")
	fill("mcp-add-name", "raw")
	fill("mcp-add-json", `{"command": 5`)
	click("mcp-add-check")
	waitText("Invalid server settings JSON")
	fill("mcp-add-json", `{"url": "`+fake.URL+`/mcp", "enabled": false}`)
	click("mcp-add-check")
	waitText("Settings are valid")
	shot("tools_mcp_add_json.png")
	click("mcp-add-submit")
	gone("mcp-add-dialog")
	waitID("mcp-edit-raw")

	step = "OAuth sign-in"
	click("mcp-add")
	click("mcp-add-mode-url")
	fill("mcp-add-name", "secure")
	fill("mcp-add-url", fake.URL+"/oauth")
	click("mcp-add-auth-oauth")
	click("mcp-add-submit")
	waitID("mcp-add-paste")
	shot("tools_mcp_add_oauth.png")
	click("mcp-add-copy-link")
	link, err := h.Terminal().ReadClipboard()
	if err != nil {
		t.Fatalf("clipboard: %v", err)
	}
	at, err := url.Parse(link)
	if err != nil || at.Query().Get("redirect_uri") == "" {
		t.Fatalf("sign-in link = %q, %v", link, err)
	}
	fill("mcp-add-paste", at.Query().Get("redirect_uri")+"?code=qa&state="+url.QueryEscape(at.Query().Get("state")))
	click("mcp-add-paste-submit")
	gone("mcp-add-dialog")
	if s := server("secure"); s == nil || !s.GetSignedIn() {
		t.Fatalf("secure is not signed in: %v", s)
	}
	waitID("mcp-edit-secure")
	shot("tools_mcp_servers.png")

	step = "probe"
	h.Advance(6 * time.Second)
	click("mcp-probe-notes")
	waitText("notes connected · 2 tools")
	h.Advance(6 * time.Second)
	refused, err := svcs.MCP.Probe(ctx, &mcpv1.ProbeRequest{Name: "broken"})
	if err != nil || refused.GetOk() || refused.GetError() == "" {
		t.Fatalf("probe of broken = %v, %v, want a failure", refused, err)
	}
	click("mcp-probe-broken")
	waitText(refused.GetError())
	savePNG(t, h, qaDir, "tools_mcp_probe_failed.png")
	if has(utility.Query{Text: "Probed broken"}) {
		t.Fatal("a failed probe shows as done")
	}
	h.Advance(6 * time.Second)

	step = "edit tools"
	click("mcp-edit-notes")
	waitID("mcp-tool-delete_note")
	shot("tools_mcp_edit_tools.png")
	click("mcp-tool-delete_note")
	waitText("1 of 2 on")
	click("mcp-tools-all")
	waitText("2 of 2 on")

	step = "edit filter"
	click("mcp-edit-tab-filter")
	click("mcp-edit-filter-mode-include")
	fill("mcp-edit-filter", "find_*")
	click("mcp-edit-filter-save")
	waitText("Filter saved")
	shot("tools_mcp_edit_filter.png")
	if s := server("notes"); !s.GetIncluded() || len(s.GetInclude()) != 1 {
		t.Fatalf("filter was not saved: %v", s.GetSettings())
	}
	click("mcp-edit-filter-clear")
	waitText("Filter cleared")

	step = "edit connection"
	click("mcp-edit-tab-connection")
	fill("mcp-edit-url", fake.URL+"/mcp?v=2")
	click("mcp-edit-connection-save")
	waitText("Connection saved")
	click("mcp-edit-way-command")
	fill("mcp-edit-command", `false "two words"`)
	click("mcp-edit-connection-save")
	waitID("mcp-edit-confirm")
	shot("tools_mcp_edit_confirm.png")
	click("mcp-edit-confirm-cancel")
	gone("mcp-edit-confirm")
	shot("tools_mcp_edit_connection.png")

	step = "edit key"
	click("mcp-edit-tab-keys")
	fill("mcp-edit-key", "qa-secret")
	click("mcp-edit-key-save")
	waitText("API key saved")
	waitText("MCP_NOTES_API_KEY")
	waitID("mcp-value-edit-MCP_NOTES_API_KEY")
	shot("tools_mcp_edit_keys.png")
	click("mcp-value-clear-MCP_NOTES_API_KEY")
	click("mcp-edit-confirm-confirm")
	waitText("Cleared MCP_NOTES_API_KEY")
	waitText("missing")
	click("mcp-value-edit-MCP_NOTES_API_KEY")
	fill("mcp-value-input", "qa-secret-2")
	click("mcp-value-save")
	waitText("Saved MCP_NOTES_API_KEY")
	if s := server("notes"); len(s.GetMissing()) != 0 {
		t.Fatalf("the value was not saved: %v", s.GetMissing())
	}

	step = "edit JSON"
	click("mcp-edit-tab-json")
	click("mcp-edit-check")
	waitText("Settings are valid")
	shot("tools_mcp_edit_json.png")
	click("mcp-edit-json-save")
	waitText("Settings saved")
	click("mcp-edit-done")
	gone("mcp-edit-dialog")

	step = "catalog"
	click("mcp-add")
	click("mcp-add-mode-catalog")
	waitID("mcp-catalog-filter")
	shot("tools_mcp_catalog.png")
	fill("mcp-catalog-filter", "n8n")
	click("mcp-catalog-install-n8n-official")
	waitID("mcp-add-value-N8N_MCP_SERVER_URL")
	shot("tools_mcp_catalog_install.png")
	click("mcp-add-submit")
	waitText("n8n-official needs")
	click("mcp-add-back")
	click("mcp-add-cancel")
	gone("mcp-add-dialog")

	step = "catalog from source"
	catalog := filepath.Join(dir, "qa-catalog", "qa-source")
	if err := os.MkdirAll(catalog, 0o755); err != nil {
		t.Fatal(err)
	}
	// The repository of this test is what the entry clones, so nothing leaves this computer.
	gitDir, gitErr := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	head, headErr := exec.Command("git", "rev-parse", "HEAD").Output()
	if gitErr == nil && headErr == nil {
		manifest := fmt.Sprintf("manifest_version: 1\nname: qa-source\ndescription: Local source entry.\nsource: https://example.com\n"+
			"transport:\n  type: stdio\n  command: \"true\"\nauth:\n  type: none\ninstall:\n  type: git\n  url: %q\n  ref: %q\n  bootstrap:\n    - echo setup-ran\n",
			strings.TrimSpace(string(gitDir)), strings.TrimSpace(string(head)))
		if err := os.WriteFile(filepath.Join(catalog, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := svcs.Config.Set(ctx, &configv1.SetRequest{Key: "tools.mcp.catalog_dir", Value: filepath.Dir(catalog), Consented: true}); err != nil {
			t.Fatalf("catalog_dir: %v", err)
		}
		click("mcp-add")
		click("mcp-add-mode-catalog")
		click("mcp-catalog-install-qa-source")
		click("mcp-add-submit")
		gone("mcp-add-dialog")
		waitID("mcp-edit-qa-source")
		click("mcp-add")
		click("mcp-add-mode-catalog")
		click("mcp-catalog-update-qa-source")
		waitText("setup-ran")
		shot("tools_mcp_catalog_update.png")
		click("mcp-add-done")
	}

	step = "endpoint"
	click("mcp-endpoint")
	waitID("mcp-serve-permissions_respond")
	waitText("API key")
	shot("tools_mcp_endpoint.png")
	click("mcp-endpoint-instr")
	click("mcp-endpoint-agent")
	click("mcp-endpoint-done")
	gone("mcp-endpoint-dialog")

	step = "events and connection requests"
	events := `{"subscriptions":{"qa-route":{"server":"notes","event":"note.created","arguments":{},"deliver":"telegram","created_at":"2026-01-02T03:04:05Z","deliveries":3}},` +
		`"grants":[{"server":"notes","event":"note.created","deliver":"telegram","approved_at":"2026-01-02T03:04:05Z"}]}`
	if err := os.WriteFile(filepath.Join(dir, "profiles", "default", "mcp_event_subscriptions.json"), []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"broken", "raw", "secure", "qa-source"} {
		if _, err := svcs.MCP.Remove(ctx, &mcpv1.RemoveRequest{Name: name, Purge: true}); err != nil {
			t.Fatalf("Remove %s: %v", name, err)
		}
	}
	// Only an agent turn opens a real prompt, so this one is a fixture the server refuses.
	runtime.Prompts.SetConnections([]*mcpv1.Operation{{Id: "qa-op", Action: "connect", Targets: []*mcpv1.Target{
		{Name: "github", State: "failed", Detail: "Could not start the server."},
		{Name: "linear", State: "pending", Instructions: "Approve to connect."},
	}}})
	click("mcp-refresh")
	waitID("mcp-event-pause-qa-route")
	shot("tools_mcp_events.png")
	click("mcp-conn-check-qa-op")
	waitText("No open connection operation has that id")
	h.Advance(6 * time.Second)
	click("mcp-conn-retry-qa-op-github")
	waitText("No open connection operation has that id")
	runtime.Prompts.SetConnections(nil)
	click("mcp-event-pause-qa-route")
	click("mcp-event-resume-qa-route")
	waitID("mcp-event-pause-qa-route")
	h.Advance(8 * time.Second)
	click("mcp-grant-rm-0")
	click("mcp-event-confirm-confirm")
	gone("mcp-grant-rm-0")
	h.Advance(8 * time.Second)
	click("mcp-event-rm-qa-route")
	waitID("mcp-event-confirm")
	shot("tools_mcp_event_confirm.png")
	click("mcp-event-confirm-confirm")
	wait("the subscription to go", func() bool { return !has(utility.Query{Text: "note.created"}) })

	step = "language servers"
	click("tools-nav-lsp")
	click("lsp-add")
	click("lsp-add-submit")
	waitText("Provide a server name")
	fill("lsp-add-name", "qa-lsp")
	fill("lsp-add-command", "cat")
	fill("lsp-add-types", ".qa")
	shot("tools_lsp_add.png")
	click("lsp-add-submit")
	gone("lsp-add-dialog")
	waitID("lsp-rm-qa-lsp")
	click("lsp-path-qa-lsp")
	waitText("/cat")
	shot("tools_lsp.png")
	click("lsp-rm-qa-lsp")
	click("lsp-remove-confirm-confirm")
	gone("lsp-rm-qa-lsp")
	status, err := svcs.LSP.Status(ctx, &lspv1.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range status.GetServers() {
		if s.GetId() == "qa-lsp" {
			t.Fatal("qa-lsp was not removed")
		}
	}

	step = "reset a built-in language server"
	goplsOff := func() bool {
		t.Helper()
		status, err := svcs.LSP.Status(ctx, &lspv1.StatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range status.GetServers() {
			if s.GetId() == "gopls" {
				return s.GetState() == "Off"
			}
		}
		t.Fatal("gopls is not listed")
		return false
	}
	if has(utility.Query{ID: "lsp-reset-gopls"}) {
		t.Fatal("gopls has a reset without saved settings")
	}
	h.Act(func() { h.Get(utility.Query{ID: "lsp-turn-gopls"}).ScrollIntoView(style.Center) })
	h.Advance(60 * time.Millisecond)
	click("lsp-turn-gopls")
	waitID("lsp-reset-gopls")
	if !goplsOff() {
		t.Fatal("gopls was not turned off")
	}
	shot("tools_lsp_changed.png")
	click("lsp-reset-gopls")
	waitText("Reset language server gopls?")
	shot("tools_lsp_reset.png")
	click("lsp-remove-confirm-confirm")
	gone("lsp-reset-gopls")
	if goplsOff() {
		t.Fatal("gopls is still off after the reset")
	}

	step = "toolsets"
	place := func() *toolsv1.Place {
		t.Helper()
		list, err := svcs.Tools.List(ctx, &toolsv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return list.GetPlaces()[0]
	}
	name := place().GetName()
	click("tools-nav-places")
	waitID("place-edit-" + name)
	shot("tools_places.png")
	click("place-edit-" + name)
	fill("place-filter", "terminal")
	shot("tools_place_edit.png")
	click("place-set-terminal")
	waitID("place-reset")
	if off := place().GetOff(); len(off) != 1 || off[0] != "terminal" {
		t.Fatalf("terminal is not off: %v", off)
	}
	click("place-base")
	h.Advance(100 * time.Millisecond)
	shot("tools_place_base.png")
	h.Press("down")
	h.Press("enter")
	wait("the base toolset to change", func() bool { return place().GetBase() != place().GetBundle() })
	click("place-reset")
	click("place-reset-confirm-confirm")
	gone("place-reset")
	if pl := place(); pl.GetBase() != pl.GetBundle() || len(pl.GetOff()) != 0 {
		t.Fatalf("place was not reset: %v", pl)
	}
	click("place-done")

	step = "tool search"
	click("tools-nav-tools")
	click("tools-search")
	fill("tool-search-input", "find notes")
	h.Press("enter")
	waitText("searchable tools")
	shot("tools_search.png")
	click("tool-search-dialog-close")
	shot("tools_groups.png")

	step = "80x24"
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(200 * time.Millisecond)
	shot("tools_80x24_groups.png")
	click("tools-search")
	shot("tools_80x24_search.png")
	h.Press("esc")
	compact := func(title, png string) {
		t.Helper()
		clickID(t, h, "hdr-search")
		h.Type(title)
		h.Press("enter")
		h.Advance(300 * time.Millisecond)
		shot(png)
	}
	compact("MCP servers", "tools_80x24_mcp.png")
	click("mcp-add")
	shot("tools_80x24_mcp_add.png")
	h.Press("esc")
	gone("mcp-add-dialog")
	click("mcp-edit-notes")
	waitID("mcp-tool-find_notes")
	shot("tools_80x24_mcp_edit.png")
	h.Press("esc")
	gone("mcp-edit-dialog")
	if _, err := svcs.LSP.Turn(ctx, &lspv1.TurnRequest{Server: "ty"}); err != nil {
		t.Fatal(err)
	}
	compact("Language servers", "tools_80x24_lsp.png")
	click("lsp-refresh")
	waitID("lsp-manage-ty")
	waitText("Off")
	shot("tools_80x24_lsp_changed.png")
	click("tools-split-compact-sec")
	h.Press("up")
	h.Press("up")
	h.Press("up")
	h.Press("enter")
	h.Advance(200 * time.Millisecond)
	shot("tools_80x24_places.png")
}
