package tui_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func goalsHarness(t *testing.T, runtime *rt.Runtime) *utility.Harness {
	t.Helper()
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				KittyGraphics: false,
				RoundedCaps:   false,
				MouseSGR:      true,
				UnicodeCore:   true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)
	return h
}

// TestQAGoals sets a goal for the open session and changes it through the Goals section against a live isolated server.
func TestQAGoals(t *testing.T) {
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
	svcs := runtime.Services()

	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "go.mod"), []byte("module demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	made, err := svcs.Sessions.Create(ctx, &sessionsv1.CreateRequest{Directory: workspace, Title: "parser-rewrite"})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	sid := made.GetSession().GetId()

	h := goalsHarness(t, runtime)
	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	shows := func(text string) bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 8*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "goals_failed.png")
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	goal := func() *agentv1.Goal {
		t.Helper()
		resp, err := svcs.Agent.Controls(ctx, &agentv1.ControlsRequest{SessionId: sid})
		if err != nil {
			t.Fatalf("Controls: %v", err)
		}
		return resp.GetControl().GetGoal()
	}
	// settle lets a finished change clear its input and its toast.
	settle := func() {
		time.Sleep(200 * time.Millisecond)
		h.Advance(5 * time.Second)
		h.Advance(100 * time.Millisecond)
	}
	click := func(id string) {
		t.Helper()
		waitFor(id, func() bool { return has(id) })
		el := h.Get(utility.Query{ID: id})
		h.Act(func() { el.ScrollIntoView(style.Center) })
		h.Advance(60 * time.Millisecond)
		clickID(t, h, id)
	}
	enter := func(id, text string) {
		t.Helper()
		click(id)
		h.Type(text)
		h.Advance(40 * time.Millisecond)
	}
	confirm := func() {
		t.Helper()
		waitFor("confirm dialog", func() bool { return has("goal-confirm-confirm") })
		click("goal-confirm-confirm")
	}

	// Even without an open session in Chat, Set goal opens with a session picker when sessions exist.
	h.Press("ctrl+k")
	h.Advance(80 * time.Millisecond)
	h.Type("Goals")
	h.Press("enter")
	waitFor("empty goals section", func() bool { return shows("No goals") && has("goals-settings") })
	savePNG(t, h, qaDir, "goals_01_empty_dark.png")
	click("goals-set")
	waitFor("goal form with session picker", func() bool { return has("goal-form-dialog") && has("goal-form-session") })
	click("goal-form-cancel")
	waitFor("goal form closed", func() bool { return !has("goal-form-dialog") })

	// Set a goal with a contract term for the open session.
	runtime.OpenSession(sid)
	h.Advance(200 * time.Millisecond)
	click("goals-set")
	waitFor("goal form", func() bool { return has("goal-form-text") })
	enter("goal-form-text", "Rewrite the parser without changing its output")
	h.Press("enter")
	h.Type("verify: go test ./...")
	h.Advance(60 * time.Millisecond)
	savePNG(t, h, qaDir, "goals_02_form_dark.png")
	click("goal-form-submit")
	waitFor("the goal in the list", func() bool { return !has("goal-form-dialog") && has("goal-open-"+sid) })
	if g := goal(); g.GetText() != "Rewrite the parser without changing its output" || len(g.GetContract()) != 1 {
		t.Fatalf("goal was not stored as typed: %v", g)
	}

	// Add subgoals and gates from the detail dialog.
	if !has("goal-chat-" + sid) {
		t.Fatalf("expected Open chat button on goal row")
	}
	click("goal-open-" + sid)
	waitFor("goal dialog", func() bool { return has("goal-subgoal-input") && has("goal-dialog-done") && has("goal-dialog-chat") })
	for i, text := range []string{"README covers the new flags", "No new dependencies"} {
		enter("goal-subgoal-input", text)
		click("goal-subgoal-add")
		waitFor("subgoal "+text, func() bool { return len(goal().GetSubgoals()) == i+1 && shows(text) })
		settle()
	}
	enter("goal-gate-input", "go vet ./...")
	enter("goal-gate-freeze", "go.mod")
	click("goal-gate-add")
	waitFor("frozen gate", func() bool { return shows("Protected (read-only): go.mod") })
	settle()
	enter("goal-gate-input", "go test ./...")
	h.Press("enter")
	waitFor("second gate", func() bool { return len(goal().GetGates()) == 2 && has("goal-gates-clear") })
	settle()
	savePNG(t, h, qaDir, "goals_03_detail_dark.png")

	// Pause and resume, whatever state the turn without a model left the goal in.
	if has("goal-pause") {
		click("goal-pause")
	}
	waitFor("paused goal", func() bool { return goal().GetStatus() == "paused" && has("goal-resume") })
	settle()
	click("goal-resume")
	waitFor("resumed goal", func() bool {
		return has("goal-pause") || goal().GetPausedReason() != "you paused it"
	})
	settle()

	// Remove one subgoal, then clear the rest and the gates.
	click("goal-subgoal-rm-0")
	waitFor("remove confirm", func() bool { return has("goal-confirm") })
	settle()
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "goals_04_confirm_dark.png")
	confirm()
	waitFor("one subgoal", func() bool {
		s := goal().GetSubgoals()
		return len(s) == 1 && s[0] == "No new dependencies" && !has("goal-subgoal-rm-1")
	})
	settle()
	enter("goal-subgoal-input", "Benchmarks stay flat")
	h.Press("enter")
	waitFor("clear all subgoals button", func() bool { return has("goal-subgoals-clear") })
	settle()
	click("goal-subgoals-clear")
	confirm()
	waitFor("no subgoals", func() bool { return len(goal().GetSubgoals()) == 0 && !has("goal-subgoal-rm-0") })
	settle()
	click("goal-gate-rm-1")
	confirm()
	waitFor("one gate", func() bool { return len(goal().GetGates()) == 1 && !has("goal-gate-rm-1") })
	settle()
	enter("goal-gate-input", "go build ./...")
	h.Press("enter")
	waitFor("clear all gates button", func() bool { return has("goal-gates-clear") })
	settle()
	click("goal-gates-clear")
	confirm()
	waitFor("no gates", func() bool { return len(goal().GetGates()) == 0 && !has("goal-gate-rm-0") })
	settle()

	// A loop of the session shows as an automation and answers Control.
	if _, err := svcs.Loops.SetLoop(ctx, &loopsv1.SetLoopRequest{Session: sid, Prompt: "Check the build", Every: "2h", Later: true}); err != nil {
		t.Fatalf("SetLoop: %v", err)
	}
	click("goal-dialog-close")
	click("goal-open-" + sid)
	waitFor("loop automation", func() bool { return has("goal-auto-loop-pause") })
	settle()
	click("goal-auto-loop-pause")
	waitFor("paused loop", func() bool { return has("goal-auto-loop-resume") })
	settle()
	savePNG(t, h, qaDir, "goals_05_automation_dark.png")
	click("goal-auto-loop-remove")
	confirm()
	waitFor("removed loop", func() bool { return !has("goal-auto-loop-remove") })
	settle()

	// Replace the goal, then clear it.
	click("goal-replace")
	waitFor("replace form", func() bool { return has("goal-form-keep") })
	settle()
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "goals_06_replace_dark.png")
	h.Type(" at all")
	h.Advance(40 * time.Millisecond)
	click("goal-form-submit")
	waitFor("replaced goal", func() bool {
		g := goal()
		return !has("goal-form-dialog") && len(g.GetContract()) == 1 && strings.HasSuffix(g.GetContract()[0].GetText(), "at all")
	})
	settle()

	// Park the goal on this process, then wake it.
	if err := runtime.Send(ctx, fmt.Sprintf("/goal wait %d the test run", os.Getpid())); err != nil {
		t.Fatalf("/goal wait: %v", err)
	}
	waitFor("waiting goal", func() bool { return has("goal-wake") })
	settle()
	savePNG(t, h, qaDir, "goals_11_waiting_dark.png")
	click("goal-wake")
	waitFor("woken goal", func() bool { return goal().GetWaiting() == "" && !has("goal-wake") })
	settle()

	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "goals_07_detail_80x24.png")
	click("goal-dialog-close")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "goals_08_list_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "goals_09_list_dark.png")

	click("goal-open-" + sid)
	click("goal-clear")
	confirm()
	waitFor("cleared goal", func() bool { return goal() == nil && !has("goal-dialog") && shows("No goals") })
	click("goals-ended")
	waitFor("ended goal", func() bool { return has("goal-open-" + sid) })
	settle()
	click("goal-open-" + sid)
	waitFor("ended goal dialog", func() bool { return has("goal-replace") && !has("goal-clear") })
	savePNG(t, h, qaDir, "goals_10_ended_dark.png")
}

// TestQAGoalsSpawnTrees lists, opens, and compares two saved spawn trees.
func TestQAGoalsSpawnTrees(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	dir := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	made, err := runtime.Services().Sessions.Create(ctx, &sessionsv1.CreateRequest{Directory: t.TempDir(), Title: "release-notes"})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	sid := made.GetSession().GetId()

	// The server saves a tree when a reply with subagents ends, which needs a model, so write two in its format.
	base := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	for i, agents := range [][]*agentv1.Subagent{
		{
			{Id: "a", Goal: "Read the changelog", Status: "completed", Role: "leaf", Model: "model-a", ToolCount: 4, DurationSeconds: 41, InputTokens: 9000, OutputTokens: 700, Summary: "Found 14 entries since the last release."},
		},
		{
			{Id: "a", Goal: "Collect merged changes", Status: "completed", Role: "orchestrator", Model: "model-a", ToolCount: 6, DurationSeconds: 95, InputTokens: 14000, OutputTokens: 1200, Summary: "Grouped the changes by area."},
			{Id: "b", TaskIndex: 1, Goal: "Check the upgrade steps", Status: "failed", Role: "leaf", Model: "model-a", ToolCount: 2, DurationSeconds: 12, InputTokens: 3000, OutputTokens: 100, FailureWords: "The subagent failed after 12 seconds because the provider is limiting how many requests you can send."},
			{Id: "c", ParentId: "a", Depth: 1, Goal: "Summarize server changes", Status: "completed", Role: "leaf", Model: "model-b", ToolCount: 9, DurationSeconds: 60, InputTokens: 20000, OutputTokens: 900, Summary: "Two breaking changes, both documented."},
		},
	} {
		started := base.Add(time.Duration(i) * time.Hour)
		finished := started.Add(time.Duration(i+1) * 50 * time.Second)
		label := agents[0].GetGoal()
		data, err := protojson.Marshal(&agentv1.SpawnTree{SessionId: sid, Label: label, Started: timestamppb.New(started), Finished: timestamppb.New(finished), Subagents: agents})
		if err != nil {
			t.Fatal(err)
		}
		folder := filepath.Join(dir, "profiles", "default", "spawn-trees", sid)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, finished.Format("20060102T150405")+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runtime.OpenSession(sid)

	h := goalsHarness(t, runtime)
	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	shows := func(text string) bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 8*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "trees_failed.png")
			t.Fatalf("timed out waiting for %s", what)
		}
	}

	h.Press("ctrl+k")
	h.Advance(80 * time.Millisecond)
	h.Type("Spawn trees")
	h.Press("enter")
	waitFor("two trees", func() bool { return has("tree-open-0") && has("tree-open-1") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_01_list_dark.png")

	clickID(t, h, "tree-open-0")
	waitFor("opened tree", func() bool { return shows("Summarize server changes") && has("trees-back") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_02_tree_dark.png")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_03_tree_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	clickID(t, h, "trees-back")

	clickID(t, h, "trees-scope-all")
	waitFor("trees of all sessions", func() bool { return has("tree-compare-1") })
	clickID(t, h, "tree-compare-1")
	waitFor("compare hint", func() bool { return has("trees-compare-cancel") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_04_pick_dark.png")
	clickID(t, h, "tree-compare-0")
	waitFor("comparison", func() bool { return shows("Tool calls") && shows("+13") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_05_compare_dark.png")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_06_compare_80x24.png")
	clickID(t, h, "trees-back")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "trees_07_list_80x24.png")
	h.Press("esc")
	waitFor("dialog to close", func() bool { return !has("trees-dialog") })
}
