package tui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// TestQABoards drives every section of the board dialog against a live isolated server.
func TestQABoards(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	kanban := runtime.Services().Kanban

	// A second profile with a chat app of its own, pointed at a local server that refuses it.
	if _, err := runtime.Services().Profiles.Create(ctx, &profilev1.CreateRequest{Name: "reviewer"}); err != nil {
		t.Fatalf("Create profile: %v", err)
	}
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer ntfy.Close()
	for _, set := range [][2]string{{"gateway.ntfy.server_url", ntfy.URL}, {"gateway.ntfy.topic", "qa-topic"}} {
		if _, err := runtime.Services().Config.Put(ctx, &configv1.PutRequest{Key: set[0], Value: set[1], Profile: "reviewer"}); err != nil {
			t.Fatalf("Put %s: %v", set[0], err)
		}
	}

	render := func(size style.Size) *utility.Harness {
		h := utility.Render(t, tui.Root(runtime), &utility.Options{
			Options: app.Options{
				Size:  size,
				Theme: theme.Dark,
				Capabilities: &app.Capabilities{
					ColorProfile: app.ProfileTrueColor,
					MouseSGR:     true,
					UnicodeCore:  true,
				},
			},
		})
		h.Advance(250 * time.Millisecond)
		return h
	}
	h := render(style.Size{W: 144, H: 44})

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	sees := func(text string) bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 10*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "boards_failed.png")
			t.Fatalf("timed out waiting for %s", what)
		}
		h.Advance(80 * time.Millisecond)
	}
	// Toasts can cover a button, so let them expire before each click.
	click := func(id string) {
		t.Helper()
		h.Advance(5 * time.Second)
		if els := h.Find(utility.Query{ID: id}); len(els) > 0 {
			els[0].ScrollIntoView(style.Center)
			h.Advance(40 * time.Millisecond)
		}
		clickID(t, h, id)
	}
	typeIn := func(id, text string) {
		t.Helper()
		click(id)
		h.Press("end")
		h.Press("ctrl+u")
		h.Type(text)
		h.Advance(40 * time.Millisecond)
	}
	openBoard := func() {
		t.Helper()
		click("hdr-search")
		h.Type("Tasks")
		h.Press("enter")
		waitFor("the board button", func() bool { return has("kanban-board-btn") })
		click("kanban-board-btn")
		waitFor("the boards list", func() bool { return has("kb-row-default") })
	}
	boards := func() map[string]*kanbanv1.Board {
		t.Helper()
		resp, err := kanban.Boards(ctx, &kanbanv1.BoardsRequest{Archived: true})
		if err != nil {
			t.Fatalf("Boards: %v", err)
		}
		out := map[string]*kanbanv1.Board{}
		for _, b := range resp.GetBoards() {
			out[b.GetSlug()] = b
		}
		return out
	}

	// Boards: create, open, set as default, edit.
	openBoard()
	click("kb-new")
	waitFor("the new board form", func() bool { return has("kb-form") })
	savePNG(t, h, qaDir, "boards_01_new.png")
	typeIn("kb-form-name", "Release work")
	typeIn("kb-form-about", "Tasks for the next release")
	click("kb-form-save")
	waitFor("the new board", func() bool { return !has("kb-form") && has("kb-row-release-work") })
	click("kb-row-release-work")
	waitFor("the new board to open", func() bool { return sees("Board · Release work") })
	click("kb-row-release-work-more")
	waitFor("the board menu", func() bool { return sees("Set as default") })
	savePNG(t, h, qaDir, "boards_02_menu.png")
	h.Press("enter")
	waitFor("the default board", func() bool { return boards()["release-work"].GetCurrent() })
	click("kb-row-release-work")
	waitFor("the edit form", func() bool { return has("kb-form-about") })
	typeIn("kb-form-about", "Everything for version 3")
	click("kb-form-save")
	waitFor("the edited board", func() bool { return boards()["release-work"].GetDescription() == "Everything for version 3" })
	waitFor("the form to close", func() bool { return !has("kb-form") })
	savePNG(t, h, qaDir, "boards_03_list.png")

	click("kb-row-default-more")
	waitFor("default board menu", func() bool { return sees("Export") })
	if sees("Archive") {
		t.Fatal("default board should not offer Archive")
	}
	h.Press("esc")
	h.Advance(60 * time.Millisecond)

	// Archive, restore and delete a second board.
	if _, err := kanban.SaveBoard(ctx, &kanbanv1.SaveBoardRequest{Slug: "old", Create: true}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	waitFor("the second board", func() bool { return has("kb-row-old") })
	click("kb-row-old-more")
	waitFor("the second board's menu", func() bool { return sees("Archive") })
	h.Press("end")
	h.Press("enter")
	waitFor("the archive confirm", func() bool { return has("kb-remove-confirm-confirm") })
	click("kb-remove-confirm-confirm")
	waitFor("the archived board", func() bool { return has("kb-restore-old") })
	savePNG(t, h, qaDir, "boards_04_archived.png")
	click("kb-restore-old")
	waitFor("the restored board", func() bool { return has("kb-row-old") })
	if _, err := kanban.RemoveBoard(ctx, &kanbanv1.RemoveBoardRequest{Slug: "old"}); err != nil {
		t.Fatalf("RemoveBoard: %v", err)
	}
	waitFor("the archived board", func() bool { return has("kb-delete-old") })
	click("kb-delete-old")
	waitFor("the delete confirm", func() bool { return has("kb-remove-confirm-confirm") })
	savePNG(t, h, qaDir, "boards_05_delete.png")
	click("kb-remove-confirm-confirm")
	waitFor("the deleted board", func() bool { return boards()["old"] == nil && !has("kb-delete-old") })

	// Swarms: top-level Work tab — create one and read its shared notes (blackboard).
	h.Press("esc")
	waitFor("board modal closed", func() bool { return !has("kb-sec-boards") })
	click("board-mode-swarms")
	waitFor("the swarms section", func() bool { return sees("No swarms yet") })
	click("kb-swarm-new")
	waitFor("the swarm form", func() bool { return has("kb-swarm-goal") })
	click("kb-swarm-create")
	waitFor("the server's refusal", func() bool { return sees("Specify the swarm goal.") })
	typeIn("kb-swarm-goal", "Compare three caching libraries")
	typeIn("kb-swarm-worker-1-title", "Benchmark reads")
	typeIn("kb-swarm-worker-2-title", "Benchmark writes")
	typeIn("kb-swarm-worker-2-body", "Use 1 KB values")
	savePNG(t, h, qaDir, "boards_06_swarm_form.png")

	// Advanced swarm fields.
	listed, err := runtime.Services().Skills.List(ctx, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Profile: "default"}})
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	skill := ""
	for _, sk := range listed.GetSkills() {
		if sk.GetEnabled() && skill == "" {
			skill = sk.GetName()
		}
	}
	// The worktree folder is inside a repository of its own, so that the server never finds the one around the test folder.
	outer := t.TempDir()
	if out, err := exec.Command("git", "init", outer).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	repo := filepath.Join(outer, "caching")
	pick := func(id string, downs int) {
		t.Helper()
		click(id)
		h.Press("home")
		for range downs {
			h.Press("down")
		}
		h.Press("enter")
		h.Advance(80 * time.Millisecond)
	}
	click("kb-swarm-advanced")
	waitFor("the advanced fields", func() bool { return has("kb-swarm-effort") && has("kb-swarm-worker-2-skills") })
	click("kb-swarm-effort")
	waitFor("the server's effort levels", func() bool { return sees("Extra high") })
	h.Press("escape")
	pick("kb-swarm-effort", 4)
	pick("kb-swarm-workspace", 2)
	waitFor("the worktree fields", func() bool { return has("kb-swarm-branch") })
	typeIn("kb-swarm-folder", repo)
	typeIn("kb-swarm-branch", "caching")
	typeIn("kb-swarm-tenant", "platform")
	typeIn("kb-swarm-creator", "nightly")
	typeIn("kb-swarm-key", "cache-study")
	typeIn("kb-swarm-worker-1-priority", "7")
	typeIn("kb-swarm-worker-1-limit", "soon")
	click("kb-swarm-worker-1-skills")
	h.Type(skill)
	h.Press("enter")
	waitFor("the chosen skill", func() bool { return has("kb-swarm-worker-1-skill-" + skill) })
	click("kb-swarm-create")
	waitFor("the time limit error", func() bool { return sees("Time limit must be a duration such as 30m or 2h") })
	typeIn("kb-swarm-worker-1-limit", "90m")
	savePNG(t, h, qaDir, "boards_06_swarm_advanced.png")
	click("kb-swarm-create")
	waitFor("the swarm", func() bool { return !has("kb-swarm-form") && sees("Swarm: Compare three caching libraries") })
	tasks, err := kanban.Tasks(ctx, &kanbanv1.TasksRequest{Board: "release-work"})
	if err != nil {
		t.Fatalf("Tasks: %v", err)
	}
	root := ""
	for _, tk := range tasks.GetTasks() {
		if tk.GetRole() == "swarm_root" {
			root = tk.GetId()
		}
	}
	if len(tasks.GetTasks()) != 5 || root == "" {
		t.Fatalf("swarm has %d tasks, root %q", len(tasks.GetTasks()), root)
	}
	for _, tk := range tasks.GetTasks() {
		if tk.GetTenant() != "platform" || tk.GetCreatedBy() != "nightly" || tk.GetWorkspaceKind() != "worktree" || tk.GetWorkspacePath() != repo || tk.GetBranch() != "caching" {
			t.Fatalf("swarm task lacks the shared fields: %v", tk)
		}
		if tk.GetRole() == "swarm_root" && tk.GetKey() != "cache-study" {
			t.Fatalf("swarm key: %q", tk.GetKey())
		}
		if tk.GetRole() != "swarm_root" && tk.GetEffort() != "medium" {
			t.Fatalf("effort of %s: %q", tk.GetTitle(), tk.GetEffort())
		}
		switch tk.GetTitle() {
		case "Benchmark reads":
			if tk.GetPriority() != 7 || tk.GetMaxRuntimeSeconds() != 5400 || !slices.Equal(tk.GetSkills(), []string{skill}) {
				t.Fatalf("worker 1 fields: %v", tk)
			}
		case "Benchmark writes":
			if tk.GetPriority() != 0 || tk.GetMaxRuntimeSeconds() != 0 || len(tk.GetSkills()) != 0 {
				t.Fatalf("worker 2 fields: %v", tk)
			}
		}
	}

	// The same key returns the same swarm.
	click("kb-swarm-new")
	waitFor("the second swarm form", func() bool { return has("kb-swarm-goal") })
	typeIn("kb-swarm-goal", "Compare them again")
	typeIn("kb-swarm-worker-1-title", "Benchmark reads")
	click("kb-swarm-advanced")
	waitFor("the key field", func() bool { return has("kb-swarm-key") })
	typeIn("kb-swarm-key", "cache-study")
	click("kb-swarm-create")
	waitFor("the existing swarm", func() bool { return !has("kb-swarm-form") && sees("Swarm "+root+" already uses this key") })
	if _, err := kanban.Post(ctx, &kanbanv1.PostRequest{Board: "release-work", Root: root, Key: "winner", Value: `"ristretto"`}); err != nil {
		t.Fatalf("Post: %v", err)
	}
	savePNG(t, h, qaDir, "boards_07_swarms.png")
	click("kb-swarm-board-" + root)
	waitFor("the blackboard", func() bool { return sees("winner") && sees("ristretto") && sees("topology") && has("kb-bb-post") })
	typeIn("kb-bb-key", "notes")
	typeIn("kb-bb-value", `"checked"`)
	click("kb-bb-post")
	waitFor("posted blackboard entry", func() bool { return sees("notes") && sees("checked") })
	savePNG(t, h, qaDir, "boards_08_blackboard.png")
	click("kb-blackboard-close")

	// Overview: facts, counts, cleanup and database check (inside Board modal).
	click("board-mode-kanban")
	waitFor("the board button", func() bool { return has("kanban-board-btn") })
	click("kanban-board-btn")
	waitFor("board modal", func() bool { return has("kb-sec-overview") })
	click("kb-sec-overview")
	waitFor("the overview", func() bool { return sees("Everything for version 3") && sees("Assignees") })
	savePNG(t, h, qaDir, "boards_09_overview.png")
	click("kb-repair")
	waitFor("the database check", func() bool { return sees("integrity_check ok") })
	typeIn("kb-gc-logs", "7")
	click("kb-gc")
	waitFor("the cleanup confirm", func() bool { return has("kb-gc-confirm-confirm") })
	click("kb-gc-confirm-confirm")
	waitFor("the cleanup result", func() bool { return sees("Cleanup complete") })
	savePNG(t, h, qaDir, "boards_10_maintenance.png")

	// Activity: event list and kind filter (under top-level Swarms & workers).
	h.Press("esc")
	waitFor("board modal closed", func() bool { return !has("kb-sec-overview") })
	click("board-mode-swarms")
	waitFor("swarms sub-tabs", func() bool { return has("work-swarms-tab-activity") })
	click("work-swarms-tab-activity")
	waitFor("the activity", func() bool { return has("kb-event-3") && sees("Created") })
	savePNG(t, h, qaDir, "boards_11_activity.png")
	click("kb-activity-kind")
	h.Press("down")
	h.Press("enter")
	waitFor("the filtered activity", func() bool { return sees("The task was added to the board") && has("kb-event-4") && !has("kb-event-5") })

	// Workers: planning settings, auto-dispatch status, profiles table, and a dry run.
	click("work-swarms-tab-workers")
	waitFor("the workers section", func() bool {
		return has("kb-plan-promote") && sees("No workers running") && sees("Auto-dispatch") && sees("Profiles")
	})
	before, err := kanban.Orchestration(ctx, &kanbanv1.OrchestrationRequest{})
	if err != nil {
		t.Fatalf("Orchestration: %v", err)
	}
	click("kb-plan-promote")
	waitFor("the changed setting", func() bool {
		now, err := kanban.Orchestration(ctx, &kanbanv1.OrchestrationRequest{})
		return err == nil && now.GetAutoPromote() != before.GetAutoPromote()
	})
	typeIn("kb-dispatch-max", "1")
	click("kb-dispatch-dry")
	waitFor("the dry run", func() bool { return sees("Dry run") && (sees("Would start") || sees("No tasks to start")) })
	savePNG(t, h, qaDir, "boards_12_workers.png")

	// A claim that runs out is one failure: the default limit of 2 would return the task to the queue.
	// The server's own passes stay off meanwhile, so that they do not end the claim first.
	put := func(key, value string) {
		t.Helper()
		if _, err := runtime.Services().Config.Put(ctx, &configv1.PutRequest{Key: key, Value: value}); err != nil {
			t.Fatalf("Put %s: %v", key, err)
		}
	}
	put("kanban_dispatch.enabled", "false")
	title := "Check the changelog"
	lapsed, err := kanban.Save(ctx, &kanbanv1.SaveRequest{Board: "release-work", Title: &title})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	lapsedID := lapsed.GetTask().GetId()
	if _, err := kanban.Claim(ctx, &kanbanv1.ClaimRequest{Board: "release-work", Id: lapsedID, TtlSeconds: 1}); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	typeIn("kb-dispatch-failures", "0")
	click("kb-dispatch")
	h.Advance(100 * time.Millisecond)
	if !sees("Failure limit must be 1 or more") {
		t.Fatal("a failure limit of 0 was not refused")
	}
	typeIn("kb-dispatch-failures", "1")
	click("kb-dispatch")
	waitFor("the dispatch", func() bool { return sees("Last dispatch") })
	after, err := kanban.Task(ctx, &kanbanv1.TaskRequest{Board: "release-work", Id: lapsedID})
	if err != nil {
		t.Fatalf("Task: %v", err)
	}
	if got := after.GetTask(); got.GetStatus() != "blocked" || got.GetFailures() != 1 {
		t.Fatalf("task after a pass with a failure limit of 1: %s with %d failures", got.GetStatus(), got.GetFailures())
	}
	savePNG(t, h, qaDir, "boards_13_dispatched.png")
	put("kanban_dispatch.enabled", "true")

	// One failure is enough for a warning here, so the blocked task has one.
	put("kanban_health.failures", "1")
	click("work-swarms-tab-diagnostics")
	waitFor("the diagnostics", func() bool { return sees("Open task") })
	savePNG(t, h, qaDir, "boards_14_diagnostics.png")

	// Subscriptions: subscribe a session, then remove it (inside Board modal).
	made, err := runtime.Services().Sessions.Create(ctx, &sessionsv1.CreateRequest{Directory: t.TempDir(), Title: "Release chat"})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	waitFor("the session", func() bool { return len(runtime.ShellStore.Get().Sessions) > 0 })
	subs := func() []*kanbanv1.Subscription {
		t.Helper()
		resp, err := kanban.Subscriptions(ctx, &kanbanv1.SubscriptionsRequest{Board: "release-work"})
		if err != nil {
			t.Fatalf("Subscriptions: %v", err)
		}
		return resp.GetSubscriptions()
	}
	click("board-mode-kanban")
	waitFor("the board button", func() bool { return has("kanban-board-btn") })
	click("kanban-board-btn")
	waitFor("board modal", func() bool { return has("kb-sec-subscriptions") })
	click("kb-sec-subscriptions")
	waitFor("the subscriptions", func() bool { return sees("No subscriptions yet") && sees("No home chats") })
	click("kb-sub-new")
	waitFor("the subscribe form", func() bool { return has("kb-sub-session") })
	savePNG(t, h, qaDir, "boards_15_subscribe.png")
	click("kb-sub-save")
	waitFor("the subscription", func() bool { return !has("kb-sub-form") && has("kb-unsub-0") })
	if got := subs(); len(got) != 1 || got[0].GetApp() != "session" {
		t.Fatalf("subscriptions after subscribing (session %v): %v", made, got)
	}
	savePNG(t, h, qaDir, "boards_16_subscriptions.png")
	click("kb-unsub-0")
	waitFor("the removed subscription", func() bool { return !has("kb-unsub-0") && len(subs()) == 0 })

	// Subscribe a chat of the other profile with every field set.
	waitFor("the second profile's chat app", func() bool {
		resp, err := runtime.Services().Messaging.Targets(ctx, &messagingv1.TargetsRequest{Profile: "reviewer"})
		return err == nil && slices.Contains(resp.GetPlatforms(), "ntfy")
	})
	click("kb-sub-new")
	waitFor("the owner select", func() bool { return has("kb-sub-owner") })
	click("kb-sub-owner")
	h.Press("end")
	h.Press("enter")
	waitFor("the owner's chat apps", func() bool { return has("kb-sub-kind-chat") })
	click("kb-sub-kind-chat")
	waitFor("the chat fields", func() bool { return has("kb-sub-chat") })
	typeIn("kb-sub-chat", "releases")
	click("kb-sub-advanced")
	waitFor("the advanced chat fields", func() bool { return has("kb-sub-chat-kind") })
	pick("kb-sub-chat-kind", 2)
	typeIn("kb-sub-user", "u-42")
	typeIn("kb-sub-scope", "team-7")
	savePNG(t, h, qaDir, "boards_16_subscribe_chat.png")
	click("kb-sub-save")
	waitFor("the chat subscription", func() bool { return !has("kb-sub-form") && has("kb-unsub-0") })
	if got := subs(); len(got) != 1 || got[0].GetApp() != "ntfy" || got[0].GetChat() != "releases" || got[0].GetKind() != "channel" ||
		got[0].GetUser() != "u-42" || got[0].GetScope() != "team-7" || got[0].GetOwner() != "reviewer" {
		t.Fatalf("chat subscription: %v", got)
	}

	// Export to a file on this computer, then import it.
	archive := filepath.Join(t.TempDir(), "board.tar.gz")
	click("kb-sec-boards")
	waitFor("the boards list", func() bool { return has("kb-row-release-work-more") })
	click("kb-row-release-work-more")
	waitFor("the board menu", func() bool { return sees("Export") })
	h.Press("home")
	h.Press("enter")
	waitFor("the export dialog", func() bool { return has("kb-export-path") })
	typeIn("kb-export-path", archive)
	click("kb-export-start")
	waitFor("the export", func() bool { return has("kb-export-done") })
	savePNG(t, h, qaDir, "boards_17_export.png")
	if info, err := os.Stat(archive); err != nil || info.Size() == 0 {
		t.Fatalf("exported archive: %v", err)
	}
	click("kb-export-done")
	click("kb-import")
	waitFor("the import dialog", func() bool { return has("kb-import-path") })
	typeIn("kb-import-path", archive)
	savePNG(t, h, qaDir, "boards_18_import.png")
	click("kb-import-start")
	waitFor("the import", func() bool { return has("kb-import-open") })
	savePNG(t, h, qaDir, "boards_19_imported.png")
	click("kb-import-open")
	imported := ""
	waitFor("the imported board", func() bool {
		for slug := range boards() {
			if slug != "release-work" && strings.HasPrefix(slug, "release-work") {
				imported = slug
			}
		}
		return imported != "" && has("kb-row-"+imported)
	})

	// Every section at 80x24.
	h = render(style.Size{W: 80, H: 24})
	click("hdr-search")
	h.Type("Tasks")
	h.Press("enter")
	waitFor("the compact board button", func() bool { return has("kanban-board-btn") && has("kanban-add-btn") })
	savePNG(t, h, qaDir, "boards_80_00_view.png")
	click("kanban-board-btn")
	waitFor("the compact boards list", func() bool { return has("kb-row-default") })
	for i, name := range []string{"boards", "overview", "subscriptions"} {
		if i > 0 {
			click("kb-sec")
			h.Press("down")
			h.Press("enter")
			h.Advance(100 * time.Millisecond)
			waitFor("section "+name, func() bool { return !sees("Loading") })
		}
		savePNG(t, h, qaDir, "boards_80_"+name+".png")
		if name == "subscriptions" {
			click("kb-sub-new")
			waitFor("the compact subscribe form", func() bool { return has("kb-sub-owner") })
			click("kb-sub-owner")
			h.Press("end")
			h.Press("enter")
			waitFor("the compact chat apps", func() bool { return has("kb-sub-kind-chat") })
			click("kb-sub-kind-chat")
			click("kb-sub-advanced")
			waitFor("the compact chat fields", func() bool { return has("kb-sub-scope") })
			savePNG(t, h, qaDir, "boards_80_subscribe_top.png")
			click("kb-sub-scope")
			savePNG(t, h, qaDir, "boards_80_subscribe_advanced.png")
			click("kb-sub-cancel")
		}
	}
	h.Press("esc")
	waitFor("board modal closed", func() bool { return !has("kb-sec") })
	click("board-mode-compact")
	h.Press("down")
	h.Press("enter")
	waitFor("compact swarms", func() bool { return has("kb-swarm-new") })
	savePNG(t, h, qaDir, "boards_80_swarms.png")
	click("kb-swarm-new")
	waitFor("the compact swarm form", func() bool { return has("kb-swarm-goal") })
	savePNG(t, h, qaDir, "boards_80_swarm_form.png")
	click("kb-swarm-advanced")
	waitFor("the compact advanced fields", func() bool { return has("kb-swarm-worker-1-skills") })
	pick("kb-swarm-workspace", 2)
	click("kb-swarm-branch")
	savePNG(t, h, qaDir, "boards_80_swarm_advanced.png")
	click("kb-swarm-worker-2-limit")
	savePNG(t, h, qaDir, "boards_80_swarm_workers.png")
	click("kb-swarm-cancel")
	click("work-swarms-tab-workers")
	waitFor("compact workers", func() bool { return has("kb-dispatch-failures") })
	savePNG(t, h, qaDir, "boards_80_workers.png")
	click("kb-dispatch-failures")
	savePNG(t, h, qaDir, "boards_80_dispatcher.png")
}
