package views

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func toolsTestIsolateEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("ICEBATH_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	t.Setenv("BROWSER", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("no_proxy", "")
	return dir
}

func TestToolsPlaceHasSet(t *testing.T) {
	// Set has 3 tools, one globally disabled, two reachable.
	set := &toolsv1.Set{
		Name:     "web",
		Tools:    []string{"web_search", "web_extract", "web_crawl"},
		Disabled: []string{"web_crawl"},
	}
	reached := map[string]bool{"web_search": true, "web_extract": true}
	place := &toolsv1.Place{
		Name: "tui",
		Base: "core",
	}
	if !toolsPlaceHasSet(place, set, reached) {
		t.Fatal("expected set with all non-disabled tools reached to be ON")
	}

	// Explicitly turned off overrides reached tools.
	placeOff := &toolsv1.Place{
		Name: "tui",
		Base: "core",
		Off:  []string{"web"},
	}
	if toolsPlaceHasSet(placeOff, set, reached) {
		t.Fatal("expected explicitly Off set to be OFF")
	}

	// Explicitly turned on is ON even if reached map is empty.
	placeOn := &toolsv1.Place{
		Name: "tui",
		Base: "core",
		On:   []string{"web"},
	}
	if !toolsPlaceHasSet(placeOn, set, map[string]bool{}) {
		t.Fatal("expected explicitly On set to be ON")
	}

	// Missing one enabled tool means OFF.
	partialReached := map[string]bool{"web_search": true}
	if toolsPlaceHasSet(place, set, partialReached) {
		t.Fatal("expected partially reached set to be OFF")
	}
}

func TestToolsParseMCPServersJSON(t *testing.T) {
	raw := `{"mcpServers":{"alpha":{"command":"npx","args":["-y","alpha"]},"beta":{"url":"https://beta.example/mcp"}}}`
	servers, ok := toolsParseMCPServersJSON(raw)
	if !ok {
		t.Fatal("expected mcpServers JSON to parse")
	}
	if len(servers) != 2 {
		t.Fatalf("got %d servers, want 2", len(servers))
	}
	if _, ok := toolsParseMCPServersJSON(`{"command":"npx"}`); ok {
		t.Fatal("single-server JSON without mcpServers wrapper should not match multi-server parser")
	}
}

func TestToolsConciseBackendHintLocaleSafe(t *testing.T) {
	// Non-English State/Detail/Fix strings with structured Missing=true / Ok=false.
	bk := &terminalv1.Backend{
		Name:    "docker",
		Ready:   false,
		Missing: true,
		Checks: []*terminalv1.Check{
			{Label: "docker", Ok: false, State: "nicht installiert", Detail: "Docker fehlt auf diesem System", Fix: "Docker installieren"},
		},
	}
	got := conciseBackendHint(bk)
	if got == "" {
		t.Fatal("expected non-empty hint for missing non-English backend check")
	}
	if !strings.Contains(got, "Docker installieren") && !strings.Contains(got, "Docker fehlt") {
		t.Fatalf("got %q, expected non-English check text preserved", got)
	}
}

func TestToolsMCPEndpointSnippet(t *testing.T) {
	ep := &mcpv1.EndpointResponse{
		LocalUrl: "http://127.0.0.1:8080/mcp",
		Key:      "secret-key",
	}
	snip := toolsMCPEndpointSnippet(ep)
	if !strings.Contains(snip, `"mcpServers"`) || !strings.Contains(snip, "http://127.0.0.1:8080/mcp") || !strings.Contains(snip, "Bearer secret-key") {
		t.Fatalf("unexpected endpoint snippet: %s", snip)
	}
}

// --- In-process Connect handlers for P0-2 (LSP Install), P0-3/P0-4 (Backend Prepare & Use), P0-6/P0-10/P1-13 (MCP & SignOut) ---

type toolsStubLspHandler struct {
	lspv1connect.UnimplementedLspServiceHandler
	mu            sync.Mutex
	installEvents []*lspv1.InstallEvent
	trustCalled   bool
}

func (s *toolsStubLspHandler) Status(context.Context, *lspv1.StatusRequest) (*lspv1.StatusResponse, error) {
	return &lspv1.StatusResponse{
		Checking: false,
		Skipped:  []string{"/tmp/untrusted-repo"},
		Warnings: []string{"LSP warning test"},
		Servers: []*lspv1.Server{
			{Id: "gopls", Description: "Go language server", State: "Not installed", Install: "go install golang.org/x/tools/gopls@latest", Installable: true},
		},
	}, nil
}

func (s *toolsStubLspHandler) Install(_ context.Context, _ *lspv1.InstallRequest, stream lspv1connect.LspServiceInstallServerStream) error {
	for _, ev := range s.installEvents {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

func (s *toolsStubLspHandler) Trust(context.Context, *lspv1.TrustRequest) (*lspv1.TrustResponse, error) {
	s.mu.Lock()
	s.trustCalled = true
	s.mu.Unlock()
	return &lspv1.TrustResponse{Folders: []string{"/tmp/untrusted-repo"}}, nil
}

type toolsStubBackendHandler struct {
	terminalv1connect.UnimplementedBackendServiceHandler
	mu            sync.Mutex
	backendsFold  string
	useFold       string
	prepFold      string
	prepareEvents []*terminalv1.PrepareResponse
}

func (s *toolsStubBackendHandler) Backends(_ context.Context, r *terminalv1.BackendsRequest) (*terminalv1.BackendsResponse, error) {
	s.mu.Lock()
	s.backendsFold = r.GetFolder()
	s.mu.Unlock()
	return &terminalv1.BackendsResponse{
		Variable: "ICEBATH_TERMINAL_BACKEND",
		Backends: []*terminalv1.Backend{
			{
				Name:     "docker",
				Title:    "Docker",
				Selected: true,
				Ready:    false,
				Section:  "terminal",
				Checks: []*terminalv1.Check{
					{Label: "daemon", Ok: false, Detail: "Daemon stopped", Fix: "Start Docker daemon", Setting: "terminal.docker_image"},
				},
			},
			{
				Name:    "local",
				Title:   "Local",
				Ready:   true,
				Section: "terminal",
			},
		},
	}, nil
}

func (s *toolsStubBackendHandler) Use(_ context.Context, r *terminalv1.UseRequest) (*terminalv1.UseResponse, error) {
	s.mu.Lock()
	s.useFold = r.GetFolder()
	s.mu.Unlock()
	return &terminalv1.UseResponse{
		Held: true,
		Note: "ICEBATH_TERMINAL_BACKEND overrides the selected sandbox.",
	}, nil
}

func (s *toolsStubBackendHandler) Prepare(_ context.Context, r *terminalv1.PrepareRequest, stream terminalv1connect.BackendServicePrepareServerStream) error {
	s.mu.Lock()
	s.prepFold = r.GetFolder()
	s.mu.Unlock()
	for _, ev := range s.prepareEvents {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

type toolsStubMcpClient struct {
	mcpv1connect.McpServiceClient
	mu           sync.Mutex
	reloadAsks   []bool
	hasValueKeys []string
}

func (s *toolsStubMcpClient) List(context.Context, *mcpv1.ListRequest) (*mcpv1.ListResponse, error) {
	return &mcpv1.ListResponse{
		Rev:  "rev-42",
		Kept: []string{"MCP_TOKEN"},
		Servers: []*mcpv1.Server{
			{Name: "oauth-srv", Enabled: true, State: "connected", Oauth: true, SignedIn: true, Tools: 2, Transport: "http"},
		},
	}, nil
}

func (s *toolsStubMcpClient) Events(context.Context, *mcpv1.EventsRequest) (*mcpv1.EventsResponse, error) {
	return &mcpv1.EventsResponse{}, nil
}

func (s *toolsStubMcpClient) Reload(_ context.Context, r *mcpv1.ReloadRequest) (*mcpv1.ReloadResponse, error) {
	s.mu.Lock()
	s.reloadAsks = append(s.reloadAsks, r.GetAsk())
	s.mu.Unlock()
	if r.GetAsk() {
		return &mcpv1.ReloadResponse{
			ConfirmRequired: true,
			Message:         "Reconnect 1 active MCP server?",
		}, nil
	}
	return &mcpv1.ReloadResponse{
		Failed: []string{"oauth-srv: dial tcp refused"},
	}, nil
}

func (s *toolsStubMcpClient) HasValue(_ context.Context, r *mcpv1.HasValueRequest) (*mcpv1.HasValueResponse, error) {
	s.mu.Lock()
	s.hasValueKeys = append(s.hasValueKeys, r.GetName())
	s.mu.Unlock()
	return &mcpv1.HasValueResponse{Set: true}, nil
}

type toolsStubSignInClient struct {
	signinv1connect.SignInServiceClient
	mu        sync.Mutex
	signedOut []*signinv1.Subject
}

func (s *toolsStubSignInClient) SignOut(_ context.Context, r *signinv1.SignOutRequest) (*signinv1.SignOutResponse, error) {
	s.mu.Lock()
	s.signedOut = append(s.signedOut, r.GetSubject())
	s.mu.Unlock()
	return &signinv1.SignOutResponse{}, nil
}

func TestToolsStreamingAndRPCFixes(t *testing.T) {
	dir := toolsTestIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	lspHandler := &toolsStubLspHandler{
		installEvents: []*lspv1.InstallEvent{
			{Kind: &lspv1.InstallEvent_Out{Out: "downloading gopls..."}},
			{Kind: &lspv1.InstallEvent_Err{Err: "go: command not found"}},
			{Kind: &lspv1.InstallEvent_Outcome{Outcome: &lspv1.Outcome{
				Needs: []*lspv1.Need{{Servers: []string{"gopls"}, Text: "Go toolchain required", Setting: "tools.lsp.servers"}},
			}}},
			{Kind: &lspv1.InstallEvent_ExitCode{ExitCode: 127}},
		},
	}
	bkHandler := &toolsStubBackendHandler{
		prepareEvents: []*terminalv1.PrepareResponse{
			{Line: "Building container image..."},
			{Done: true, Error: "docker daemon unreachable"},
		},
	}
	inProc := connect.NewServer()
	lspv1connect.RegisterLspServiceHandler(inProc, lspHandler)
	terminalv1connect.RegisterBackendServiceHandler(inProc, bkHandler)
	inProcCli := connect.NewClient(connectinprocess.New(inProc))

	mcpStub := &toolsStubMcpClient{}
	signInStub := &toolsStubSignInClient{}

	svcs := runtime.Services()
	svcs.LSP = lspv1connect.NewLspServiceClient(inProcCli)
	svcs.Backend = terminalv1connect.NewBackendServiceClient(inProcCli)
	svcs.MCP = mcpStub
	svcs.SignIn = signInStub

	var mu sync.Mutex
	var notices []string
	onNotice := func(msg string) {
		mu.Lock()
		notices = append(notices, msg)
		mu.Unlock()
	}
	hasNotice := func(sub string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, n := range notices {
			if strings.Contains(n, sub) {
				return true
			}
		}
		return false
	}

	render := func(node element.Node) *utility.Harness {
		h := utility.Render(t, component.Col(component.Props{Width: style.Full, Height: style.Full}, node), &utility.Options{
			Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
		})
		h.Advance(100 * time.Millisecond)
		return h
	}
	click := func(h *utility.Harness, id string) {
		t.Helper()
		h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: id})) > 0 }, 4*time.Second)
		h.Click(h.Get(utility.Query{ID: id}))
		h.Advance(80 * time.Millisecond)
	}

	// 1. P0-2: Streaming lspInstallDialog reports real failure & needs (zero fake success).
	h := render(lspInstallDialog(lspInstallDialogProps{
		Runtime:    runtime,
		Target:     lspInstallTarget{Server: "gopls"},
		OnClose:    func() {},
		OnDone:     func() {},
		OnNavigate: func(nav.Route) {},
		OnNotice:   onNotice,
	}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "go: command not found"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Go toolchain required"})) > 0 }, 4*time.Second)
	if hasNotice("Installed gopls") {
		t.Fatal("lspInstallDialog announced fake success on exit_code 127")
	}

	// 2. P0-3: Streaming backendPrepareDialog passes Folder and reports real error (zero fake success).
	h = render(backendPrepareDialog(backendPrepareDialogProps{
		Runtime:  runtime,
		Target:   backendPrepareTarget{Name: "docker", Title: "Docker"},
		OnClose:  func() {},
		OnDone:   func() {},
		OnNotice: onNotice,
	}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "docker daemon unreachable"})) > 0 }, 4*time.Second)
	if hasNotice("Prepared Docker") {
		t.Fatal("backendPrepareDialog announced fake success on error response")
	}
	if bkHandler.prepFold == "" {
		t.Fatal("BackendService.Prepare did not pass Folder")
	}

	// 3. P0-4: Sandbox view shows Variable banner, broken selected detail, Refresh in header, and Use checks Held/Note.
	h = render(ToolsView(ToolsViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "sandbox",
		OnNavigate: func(nav.Route) {},
		OnNotice:   onNotice,
	}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "ICEBATH_TERMINAL_BACKEND"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Start Docker daemon"})) > 0 || len(h.Find(utility.Query{Text: "Daemon stopped"})) > 0
	}, 4*time.Second)
	click(h, "sb-use-local")
	h.WaitFor(func() bool { return hasNotice("ICEBATH_TERMINAL_BACKEND overrides") }, 4*time.Second)
	if bkHandler.backendsFold == "" || bkHandler.useFold == "" {
		t.Fatalf("Folder not passed to Backends (%q) or Use (%q)", bkHandler.backendsFold, bkHandler.useFold)
	}

	// 4. P0-10, P0-6, P1-13: MCP Reload confirms when ConfirmRequired & reports Failed; SignOut calls SignInService.SignOut; Values calls HasValue.
	h = render(ToolsView(ToolsViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "mcp",
		OnNavigate: func(nav.Route) {},
		OnNotice:   onNotice,
	}))
	click(h, "mcp-reload-all")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "mcp-reload-confirm"})) > 0 }, 4*time.Second)
	click(h, "mcp-reload-confirm-confirm")
	h.WaitFor(func() bool { return hasNotice("dial tcp refused") }, 4*time.Second)

	click(h, "mcp-signout-oauth-srv")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "mcp-signout-confirm-confirm"})) > 0 }, 4*time.Second)
	click(h, "mcp-signout-confirm-confirm")
	h.WaitFor(func() bool {
		signInStub.mu.Lock()
		defer signInStub.mu.Unlock()
		return len(signInStub.signedOut) == 1 && signInStub.signedOut[0].GetName() == "oauth-srv"
	}, 4*time.Second)

	click(h, "mcp-values")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "mcp-values-dialog"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "saved in profile"})) > 0 }, 4*time.Second)

	// 5. P1-5: LSP Trust requires confirmation showing skipped roots.
	h = render(ToolsView(ToolsViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "lsp",
		OnNavigate: func(nav.Route) {},
		OnNotice:   onNotice,
	}))
	click(h, "lsp-trust")
	lspHandler.mu.Lock()
	earlyTrust := lspHandler.trustCalled
	lspHandler.mu.Unlock()
	if earlyTrust {
		t.Fatal("LspService.Trust executed without confirmation")
	}
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "lsp-trust-confirm-confirm"})) > 0 }, 4*time.Second)
	click(h, "lsp-trust-confirm-confirm")
	h.WaitFor(func() bool {
		lspHandler.mu.Lock()
		defer lspHandler.mu.Unlock()
		return lspHandler.trustCalled
	}, 4*time.Second)
}

func TestToolsUXHelpers(t *testing.T) {
	if got := toolsFormatInt(30423); got != "30,423" {
		t.Fatalf("toolsFormatInt(30423) = %q, want 30,423", got)
	}
	if got := toolsFormatInt(999); got != "999" {
		t.Fatalf("toolsFormatInt(999) = %q, want 999", got)
	}
	if got := toolsFormatInt(-12800); got != "-12,800" {
		t.Fatalf("toolsFormatInt(-12800) = %q, want -12,800", got)
	}

	meta, desc := toolsSearchSummary(&toolsv1.Searching{
		When:      "auto",
		On:        false,
		Found:     10,
		Tokens:    3513,
		Threshold: 12800,
		About:     "Off: 3,513 tokens below 12,800 tokens threshold",
	})
	if meta != "Auto · 10 tools" {
		t.Fatalf("toolsSearchSummary meta = %q, want %q", meta, "Auto · 10 tools")
	}
	if desc != "Off — 3,513 / 12,800 token threshold" {
		t.Fatalf("toolsSearchSummary desc = %q, want %q", desc, "Off — 3,513 / 12,800 token threshold")
	}

	if got := toolsCleanWebhookNote("Turn on webhook_listener.enabled."); got != "Enable the webhook listener in Settings so external services can post events." {
		t.Fatalf("toolsCleanWebhookNote = %q", got)
	}
	if !toolsIsAutoInstallBoilerplate("icebath installs it the first time a file needs it.") {
		t.Fatal("expected auto-install boilerplate to be detected")
	}
	if got := toolsCleanSandboxAbout("Commands run right on this computer"); got != "Runs directly on the host" {
		t.Fatalf("toolsCleanSandboxAbout = %q", got)
	}

	title, about := toolsPlaceDisplay(&toolsv1.Place{Title: "One answer", About: "Single answers a client asks for"})
	if title != "One-shot" || about != "Single-turn CLI and API prompts" {
		t.Fatalf("toolsPlaceDisplay = (%q, %q)", title, about)
	}
}
