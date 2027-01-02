package views

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func isolateBoardTestEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for k, sub := range map[string]string{
		"HOME": "home", "ICEBATH_HOME": "icebath", "XDG_CONFIG_HOME": "config",
		"XDG_DATA_HOME": "data", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache",
	} {
		t.Setenv(k, filepath.Join(home, sub))
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", home)
	t.Setenv("BROWSER", "true")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost,::1")
}

func TestBoardHelpersPlainEnglish(t *testing.T) {
	if got := boardMovePlaceholder("Why"); got != "Explain why..." {
		t.Fatalf("boardMovePlaceholder(Why) = %q, want Explain why...", got)
	}
	if strings.Contains(strings.ToLower(boardMovePlaceholder("Why")), "enter why") {
		t.Fatalf("boardMovePlaceholder produced awkward phrasing")
	}
	if got := boardClaimHolder("hand:alice@laptop:4321"); got != "alice" {
		t.Fatalf("boardClaimHolder = %q, want alice", got)
	}
	if got := boardGuardReason("rate_limit_cooldown"); got != "rate-limit cooldown" {
		t.Fatalf("boardGuardReason = %q", got)
	}
	if got := boardVerifyStatusLabel("not_applicable"); got != "Not applicable" {
		t.Fatalf("boardVerifyStatusLabel = %q", got)
	}
	if got := boardVerifyStatusLabel("stale"); got != "Stale (files changed)" {
		t.Fatalf("boardVerifyStatusLabel = %q", got)
	}
	if got := boardBlockKindLabel("needs_input"); got != "Needs input" {
		t.Fatalf("boardBlockKindLabel = %q", got)
	}

	ev := &kanbanv1.Event{Payload: `{"reason":"Waiting on API key","kind":"needs_input"}`}
	if got := boardEventPayload(ev); got != "Waiting on API key" {
		t.Fatalf("boardEventPayload = %q, want Waiting on API key", got)
	}
	enumOnly := &kanbanv1.Event{Payload: `{"reason":"needs_input"}`}
	if got := boardEventPayload(enumOnly); got != "" {
		t.Fatalf("boardEventPayload enum should be skipped, got %q", got)
	}

	r, ok := boardSlashToRoute("/settings kanban.dispatch")
	if !ok || r.View != nav.ViewSettings || r.Category != nav.SettingsGeneral || r.Leaf != "defaults" || r.Target != "kanban.dispatch" {
		t.Fatalf("boardSlashToRoute(/settings) = (%+v, %v)", r, ok)
	}
	r, ok = boardSlashToRoute("/providers")
	if !ok || r.View != nav.ViewSettings || r.Category != nav.SettingsIntegrations || r.Leaf != "providers" {
		t.Fatalf("boardSlashToRoute(/providers) = (%+v, %v)", r, ok)
	}

	projs := &projectsv1.ListResponse{
		Active: "p1",
		Projects: []*projectsv1.Project{
			{Id: "p1", Folders: []*projectsv1.Folder{{Path: "/proj/main"}}},
		},
	}
	if got := boardResolveFolder("", "/sess/dir", projs, "/cwd"); got != "/sess/dir" {
		t.Fatalf("boardResolveFolder session priority = %q", got)
	}
	if got := boardResolveFolder("", "", projs, "/cwd"); got != "/proj/main" {
		t.Fatalf("boardResolveFolder active project priority = %q", got)
	}
	if got := boardResolveFolder("/custom", "/sess/dir", projs, "/cwd"); got != "/custom" {
		t.Fatalf("boardResolveFolder picked priority = %q", got)
	}

	if got := boardWorktreeRepoRoot("/tmp/api/.worktrees/retry-logic"); got != "/tmp/api" {
		t.Fatalf("boardWorktreeRepoRoot(worktree) = %q, want /tmp/api", got)
	}
	if got := boardWorktreeRepoRoot("/tmp/api"); got != "/tmp/api" {
		t.Fatalf("boardWorktreeRepoRoot(repo) = %q, want /tmp/api", got)
	}

	if !boardMoveNeedsDialog(&kanbanv1.Move{Stops: true}) {
		t.Fatal("boardMoveNeedsDialog must return true when Stops is set")
	}
	if !boardMoveNeedsDialog(&kanbanv1.Move{Until: true}) {
		t.Fatal("boardMoveNeedsDialog must return true when Until is set")
	}
	if !boardMoveNeedsDialog(&kanbanv1.Move{DryRun: true}) {
		t.Fatal("boardMoveNeedsDialog must return true when DryRun is set")
	}
	if boardMoveNeedsDialog(&kanbanv1.Move{Verb: "start"}) {
		t.Fatal("boardMoveNeedsDialog should return false for simple moves")
	}

	// Concise wait / stuck / CLI hint sanitizers
	if got := boardConciseWait("The task is unassigned and no fallback profile is configured. Assign a profile with /kanban assign, or set a Fallback profile under Task board in /settings."); got != "Ready tasks are unassigned and have no fallback profile" {
		t.Fatalf("boardConciseWait(nobody) = %q", got)
	}
	if got := boardConciseWait("Start tasks is disabled under Task board in /settings, so ready tasks wait until enabled."); got != "Auto-dispatch is off — ready tasks are waiting" {
		t.Fatalf("boardConciseWait(off) = %q", got)
	}
	if got := boardConciseWait("Profile alpha does not exist locally, so its tasks wait in ready. Reassign them with /kanban assign."); got != "Profile alpha not found — reassign its ready tasks" {
		t.Fatalf("boardConciseWait(missing) = %q", got)
	}
	if got := boardConciseWait("Profile beta is not in Allowed profiles under Task board in /settings, so its tasks wait in ready."); got != "Profile beta isn't in Allowed profiles" {
		t.Fatalf("boardConciseWait(barred) = %q", got)
	}
	if got := boardConciseWait("No running icebath server serves profile gamma, so its tasks wait in ready. Start icebath to start them."); got != "No running server serves profile gamma" {
		t.Fatalf("boardConciseWait(unserved) = %q", got)
	}
	if got := boardConciseStuck("Board default has had ready tasks for 3 passes with no tasks started. Check /kanban diagnostics."); got != "Ready tasks haven't started after 3 passes — check Diagnostics" {
		t.Fatalf("boardConciseStuck = %q", got)
	}
	if got := boardConciseStuck("Board default has had ready tasks for 1 pass with no tasks started. Check /kanban diagnostics."); got != "Ready tasks haven't started after 1 pass — check Diagnostics" {
		t.Fatalf("boardConciseStuck singular = %q", got)
	}

	// CLI hint sanitizer & grammar fixes
	if got := boardSanitizeCLIHint("the helper model failed: No provider can run the helper job Task estimates. Connect a provider in /providers, or pick a model under Helper models in /settings."); strings.Contains(got, "/providers") || strings.Contains(got, "/settings") {
		t.Fatalf("boardSanitizeCLIHint leaked slash hints: %q", got)
	}
	if got := boardSanitizeCLIHint("Linked t_1 -> t_2\nNote: child waits. Use `/kanban unlink t_1 t_2` to run it now."); strings.Contains(got, "/kanban unlink") || !strings.HasPrefix(got, "Linked ") {
		t.Fatalf("boardSanitizeCLIHint(link) = %q", got)
	}
	if got := boardSanitizeCLIHint("This task has failed 1 times in a row"); got != "This task has failed 1 time in a row" {
		t.Fatalf("boardSanitizeCLIHint(1 times) = %q", got)
	}

	// GC message, move subtitle, worktree base, and attachment size formatting
	if got := boardFormatGCMessage("GC complete: 0 workspace(s), 1 event row(s), 2 log file(s) removed"); got != "Cleanup complete: 0 workspaces, 1 event, 2 logs removed" {
		t.Fatalf("boardFormatGCMessage = %q", got)
	}
	if got := boardMoveSubtitle(&kanbanv1.Move{Verb: "block", About: "waiting on a person"}); got != "Pause task until a blocker is resolved" {
		t.Fatalf("boardMoveSubtitle(block) = %q", got)
	}
	if got := boardMoveSubtitle(&kanbanv1.Move{Verb: "unblock", About: "back to work"}); got != "Move task back to Ready" {
		t.Fatalf("boardMoveSubtitle(unblock) = %q", got)
	}
	if got := boardFormatWorktreeBase("Your local HEAD, because the remote could not be reached"); got != "Base: local HEAD (remote unreachable)" {
		t.Fatalf("boardFormatWorktreeBase = %q", got)
	}
	if got := boardFormatAttachedNotice("report.txt", 5400000, ""); got != "Attached report.txt (5.1 MB)" {
		t.Fatalf("boardFormatAttachedNotice = %q", got)
	}
}

type stubBoardKanban struct {
	kanbanv1connect.KanbanServiceClient
	mu    sync.Mutex
	moves []*kanbanv1.MoveRequest
	posts []*kanbanv1.PostRequest
	saves []*kanbanv1.SaveRequest
}

func (s *stubBoardKanban) Save(_ context.Context, r *kanbanv1.SaveRequest) (*kanbanv1.TaskResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, r)
	status := "ready"
	if r.GetTriage() {
		status = "triage"
	} else if r.GetBlocked() {
		status = "blocked"
	}
	return &kanbanv1.TaskResponse{
		Board:   r.GetBoard(),
		Task:    &kanbanv1.Row{Id: "T-new", Title: r.GetTitle(), Status: status},
		Message: "Created T-new",
	}, nil
}

func (s *stubBoardKanban) Estimate(_ context.Context, r *kanbanv1.EstimateRequest) (*kanbanv1.EstimateResponse, error) {
	return &kanbanv1.EstimateResponse{
		Ok:         true,
		Complexity: "small",
		Tokens:     4200,
		Rationale:  "Single-file refactor",
	}, nil
}

func (s *stubBoardKanban) Move(_ context.Context, r *kanbanv1.MoveRequest) (*kanbanv1.TaskResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moves = append(s.moves, r)
	msg := "Moved"
	if r.GetDryRun() {
		msg = "Dry run ok"
	}
	return &kanbanv1.TaskResponse{
		Board:   r.GetBoard(),
		Task:    &kanbanv1.Row{Id: r.GetId(), Status: "done"},
		Message: msg,
	}, nil
}

func (s *stubBoardKanban) Blackboard(_ context.Context, _ *kanbanv1.BlackboardRequest) (*kanbanv1.BlackboardResponse, error) {
	return &kanbanv1.BlackboardResponse{
		Entries: []*kanbanv1.BlackboardEntry{{Key: "topology", Value: `{"workers":["t2"]}`}},
	}, nil
}

func (s *stubBoardKanban) Post(_ context.Context, r *kanbanv1.PostRequest) (*kanbanv1.BlackboardResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posts = append(s.posts, r)
	return &kanbanv1.BlackboardResponse{
		Entries: []*kanbanv1.BlackboardEntry{
			{Key: "topology", Value: `{"workers":["t2"]}`},
			{Key: r.GetKey(), Value: r.GetValue(), Author: "default"},
		},
		Message: "Posted " + r.GetKey(),
	}, nil
}

func TestKanbanMoveDialogAllFields(t *testing.T) {
	isolateBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	stub := &stubBoardKanban{KanbanServiceClient: runtime.Services().Kanban}
	runtime.Services().Kanban = stub
	mv := &kanbanv1.Move{
		Verb:           "complete",
		Title:          "Complete",
		About:          "Finish the task",
		Asks:           true,
		Reason:         "Summary",
		ReasonRequired: true,
		Result:         true,
		Metadata:       true,
		DryRun:         true,
		Stops:          true,
	}
	var movedResp *kanbanv1.TaskResponse
	root := component.ToastProvider(component.ToastProviderProps{},
		component.Box(component.Props{Width: style.Full, Height: style.Full},
			KanbanMoveDialog(kanbanMoveDialogProps{
				Runtime:  runtime,
				Viewport: style.Size{W: 120, H: 36},
				Board:    "main",
				Task:     &kanbanv1.Row{Id: "T-7", Title: "Ship release"},
				Move:     mv,
				OnMoved:  func(r *kanbanv1.TaskResponse) { movedResp = r },
				OnClose:  func() {},
				OnNotice: func(string) {},
			}),
		),
	)
	h := utility.Render(t, root, &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark},
	})
	h.Advance(100 * time.Millisecond)

	// Stops warning is visible.
	if len(h.Find(utility.Query{Text: "This move will stop it"})) == 0 {
		t.Fatal("expected Stops warning banner")
	}

	// Submitting empty required reason shows validation error, and typing clears it.
	h.Click(h.Get(utility.Query{ID: "kanban-move-submit"}))
	h.Advance(60 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Summary is required"})) == 0 {
		t.Fatal("expected Summary is required error")
	}

	// Fill reason with multi-line text -> clears error and auto-grows beyond 1 row.
	reasonEl := h.Get(utility.Query{ID: "kanban-move-reason"})
	initH := reasonEl.Layout().Bounds.H
	h.Click(reasonEl)
	h.Type("All tests green")
	h.Advance(60 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Summary is required"})) != 0 {
		t.Fatal("expected validation error to clear when typing in reason")
	}
	h.Press("shift+enter")
	h.Type("Ready to ship")
	h.Advance(60 * time.Millisecond)
	grownH := h.Get(utility.Query{ID: "kanban-move-reason"}).Layout().Bounds.H
	if grownH <= initH {
		t.Fatalf("expected kanban-move-reason TextArea to auto-grow on newline: initial=%d grown=%d", initH, grownH)
	}
	h.Click(h.Get(utility.Query{ID: "kanban-move-result"}))
	h.Type("Published v3")
	h.Click(h.Get(utility.Query{ID: "kanban-move-metadata"}))
	h.Type("not-json")
	h.Click(h.Get(utility.Query{ID: "kanban-move-submit"}))
	h.Advance(60 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Metadata must be a JSON object"})) == 0 {
		t.Fatal("expected JSON object validation error")
	}

	// Fix metadata, run dry-run first, then submit.
	h.Click(h.Get(utility.Query{ID: "kanban-move-metadata"}))
	h.Press("end")
	h.Press("ctrl+u")
	h.Type(`{"tests":12}`)
	h.Click(h.Get(utility.Query{ID: "kanban-move-dryrun"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Dry run ok"})) > 0 }, 5*time.Second)

	h.Click(h.Get(utility.Query{ID: "kanban-move-submit"}))
	h.WaitFor(func() bool {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		return len(stub.moves) == 2
	}, 5*time.Second)

	stub.mu.Lock()
	dryReq, realReq := stub.moves[0], stub.moves[1]
	stub.mu.Unlock()
	if !dryReq.GetDryRun() || realReq.GetDryRun() {
		t.Fatalf("dry-run flags mismatch: %v / %v", dryReq.GetDryRun(), realReq.GetDryRun())
	}
	if realReq.GetReason() != "All tests green\nReady to ship" || realReq.GetResult() != "Published v3" || realReq.GetMetadata() != `{"tests":12}` || realReq.GetRequestId() == "" {
		t.Fatalf("unexpected MoveRequest: %+v", realReq)
	}
	if movedResp == nil || movedResp.GetTask().GetStatus() != "done" {
		t.Fatalf("expected OnMoved TaskResponse, got %+v", movedResp)
	}
}

func TestBoardBlackboardPost(t *testing.T) {
	isolateBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	stub := &stubBoardKanban{KanbanServiceClient: runtime.Services().Kanban}
	runtime.Services().Kanban = stub
	root := component.ToastProvider(component.ToastProviderProps{},
		component.Box(component.Props{Width: style.Full, Height: style.Full},
			boardBlackboard(boardBlackboardProps{
				boardSectionProps: boardSectionProps{
					Runtime:  runtime,
					Viewport: style.Size{W: 120, H: 36},
					Board:    "main",
					OnNotice: func(string) {},
				},
				Root:    &kanbanv1.Row{Id: "T-root", Title: "Cache study"},
				OnClose: func() {},
			}),
		),
	)
	h := utility.Render(t, root, &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark},
	})
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "kb-bb-key"})) > 0 }, 5*time.Second)

	h.Click(h.Get(utility.Query{ID: "kb-bb-key"}))
	h.Type("winner")
	h.Click(h.Get(utility.Query{ID: "kb-bb-value"}))
	h.Type(`"ristretto"`)
	h.Click(h.Get(utility.Query{ID: "kb-bb-post"}))
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "winner"})) > 0 && len(h.Find(utility.Query{Text: "ristretto"})) > 0
	}, 5*time.Second)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.posts) != 1 || stub.posts[0].GetKey() != "winner" || stub.posts[0].GetRequestId() == "" {
		t.Fatalf("unexpected Post calls: %+v", stub.posts)
	}
}

func TestBoardSubFormClearsStaleChatOnAppChange(t *testing.T) {
	isolateBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	stub := &stubKanbanSub{}
	runtime.Services().Kanban = stub
	chats := &messagingv1.TargetsResponse{
		Platforms: []string{"telegram", "slack"},
		Targets: []*messagingv1.Target{
			{Target: "telegram:-100123:42", Platform: "telegram", Kind: "thread"},
			{Target: "slack:C999", Platform: "slack", Kind: "channel"},
		},
	}
	root := component.ToastProvider(component.ToastProviderProps{},
		component.Box(component.Props{Width: style.Full, Height: style.Full},
			boardSubForm(boardSubFormProps{
				boardSectionProps: boardSectionProps{
					Runtime:  runtime,
					Viewport: style.Size{W: 120, H: 36},
					Board:    "main",
					OnNotice: func(string) {},
				},
				For:     "T-1",
				Name:    "T-1",
				Chats:   chats,
				OnClose: func() {},
				OnSaved: func() {},
			}),
		),
	)
	h := utility.Render(t, root, &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark},
	})
	h.Advance(100 * time.Millisecond)

	h.Click(h.Get(utility.Query{ID: "kb-sub-kind-chat"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "kb-sub-chat"})) > 0 }, 5*time.Second)
	h.Click(h.Get(utility.Query{ID: "kb-sub-chat"}))
	h.Type("-100123:42")
	h.Advance(80 * time.Millisecond)

	// Switching Chat app to slack must clear stale chat & thread IDs.
	h.Click(h.Get(utility.Query{ID: "kb-sub-app"}))
	h.Press("down")
	h.Press("enter")
	h.Advance(80 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "kb-sub-save"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Chat ID is required"})) > 0 }, 5*time.Second)
}

func TestBoardNewTaskDialogAdvancedAndEstimate(t *testing.T) {
	isolateBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	stub := &stubBoardKanban{KanbanServiceClient: runtime.Services().Kanban}
	runtime.Services().Kanban = stub
	var created *kanbanv1.TaskResponse
	root := component.ToastProvider(component.ToastProviderProps{},
		component.Box(component.Props{Width: style.Full, Height: style.Full},
			boardNewTaskDialog(boardNewTaskProps{
				Runtime:   runtime,
				Viewport:  style.Size{W: 120, H: 40},
				Board:     "main",
				OnCreated: func(r *kanbanv1.TaskResponse) { created = r },
				OnClose:   func() {},
				OnNotice:  func(string) {},
			}),
		),
	)
	h := utility.Render(t, root, &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 40}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	h.Click(h.Get(utility.Query{ID: "tkc-title"}))
	h.Type("Refactor cache")
	h.Click(h.Get(utility.Query{ID: "tkc-body"}))
	h.Type("Use bounded LRU")
	h.Click(h.Get(utility.Query{ID: "tkc-estimate"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "small"})) > 0 }, 5*time.Second)

	h.Act(func() { h.Get(utility.Query{ID: "tkc-advanced"}).ScrollIntoView(style.Center) })
	h.Click(h.Get(utility.Query{ID: "tkc-advanced"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "tkc-tenant"})) > 0 }, 5*time.Second)
	h.Act(func() { h.Get(utility.Query{ID: "tkc-contract"}).ScrollIntoView(style.Center) })
	h.Click(h.Get(utility.Query{ID: "tkc-contract"}))
	h.Type("local-only")
	h.Act(func() { h.Get(utility.Query{ID: "tkc-tenant"}).ScrollIntoView(style.Center) })
	h.Click(h.Get(utility.Query{ID: "tkc-tenant"}))
	h.Type("core")
	h.Click(h.Get(utility.Query{ID: "tkc-submit"}))

	h.WaitFor(func() bool {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		return len(stub.saves) == 1
	}, 5*time.Second)

	stub.mu.Lock()
	req := stub.saves[0]
	stub.mu.Unlock()
	if req.GetTitle() != "Refactor cache" || req.GetBody() != "Use bounded LRU" || req.GetTenant() != "core" || req.GetContract() != "local-only" || req.GetRequestId() == "" {
		t.Fatalf("unexpected SaveRequest: %+v", req)
	}
	if created == nil || created.GetTask().GetId() != "T-new" {
		t.Fatalf("expected OnSaved response, got %+v", created)
	}
}

func TestBoardVerifySectionDetect(t *testing.T) {
	isolateBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var navRoute nav.Route
	root := component.ToastProvider(component.ToastProviderProps{},
		component.Box(component.Props{Width: style.Full, Height: style.Full},
			boardVerifySection(boardVerifyProps{
				Runtime:  runtime,
				Viewport: style.Size{W: 120, H: 40},
				Folder:   projDir,
				FolderChoices: []component.Choice[string]{
					{Value: projDir, Label: "demo", Description: projDir},
				},
				Status: &verifyv1.StatusResponse{
					Status:       "stale",
					ChangedPaths: []string{"main.go", "go.mod"},
				},
				Loaded:     true,
				OnFolder:   func(string) {},
				OnReload:   func() {},
				OnNavigate: func(r nav.Route) { navRoute = r },
				OnNotice:   func(string) {},
			}),
		),
	)
	h := utility.Render(t, root, &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 40}, Theme: theme.Dark},
	})
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "2 files modified since last verification"})) > 0
	}, 5*time.Second)

	// Expand changed paths
	h.Click(h.Get(utility.Query{ID: "verify-changed-toggle"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "main.go"})) > 0 }, 5*time.Second)

	// Auto-detect should populate a Go recipe via VerifyService.Run(DetectOnly: true).
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "verify-phase-build"})) > 0 || len(h.Find(utility.Query{ID: "verify-phase-test"})) > 0
	}, 10*time.Second)

	// Open Settings cross-link.
	h.Click(h.Get(utility.Query{ID: "verify-settings"}))
	if navRoute.View != nav.ViewSettings || navRoute.Target != "tools.verify" {
		t.Fatalf("unexpected verify settings route: %+v", navRoute)
	}
}
