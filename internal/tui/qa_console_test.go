package tui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// fakeModel serves a chat completions endpoint that writes notes.txt once per user message, then replies.
func fakeModel(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"qa-model","object":"model","context_length":128000}]}`)
			return
		}
		var req struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		last, users := "", 0
		for _, m := range req.Messages {
			if m.Role == "user" {
				users++
			}
			last = m.Role
		}
		delta := map[string]any{"role": "assistant", "content": "Updated notes.txt."}
		finish := "stop"
		if last == "user" && len(req.Tools) > 0 {
			args, _ := json.Marshal(map[string]string{"path": "notes.txt", "content": fmt.Sprintf("first line\nrevision %d\n", users)})
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": fmt.Sprintf("call_%d_%d", users, len(req.Messages)), "type": "function",
				"function": map[string]any{"name": "write_file", "arguments": string(args)},
			}}}
			finish = "tool_calls"
		}
		usage := map[string]any{"prompt_tokens": 1200, "completion_tokens": 80, "total_tokens": 1280}
		if !req.Stream {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "qa", "object": "chat.completion", "model": "qa-model", "usage": usage,
				"choices": []any{map[string]any{"index": 0, "message": delta, "finish_reason": finish}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		send(map[string]any{"id": "qa", "object": "chat.completion.chunk", "model": "qa-model", "choices": []any{map[string]any{"index": 0, "delta": delta}}})
		send(map[string]any{"id": "qa", "object": "chat.completion.chunk", "model": "qa-model", "usage": usage,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQAConsole(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Loopback stand-ins for the paste server and the Hugging Face Hub, which refuses every token.
	removed := make(chan string, 4)
	var paste *httptest.Server
	paste = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			removed <- r.URL.Path
			return
		}
		_, _ = io.WriteString(w, paste.URL+"/qa-report")
	}))
	defer paste.Close()
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad token", http.StatusUnauthorized)
	}))
	defer hub.Close()
	t.Setenv("HF_ENDPOINT", hub.URL)

	profile := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, profile, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()

	set := func(key, value string) {
		t.Helper()
		if _, err := svcs.Config.Set(ctx, &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	model := fakeModel(t)
	if _, err := svcs.Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "qa", BaseUrl: model.URL + "/v1"}); err != nil {
		t.Fatalf("Add provider: %v", err)
	}
	set("tools.checkpoints.enabled", "true")
	set("trajectories.save", "true")
	set("approvals.mode", "off")
	set("debug.address", paste.URL)
	if _, err := svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: "qa", Model: "qa-model"}); err != nil {
		t.Fatalf("SetPrimary: %v", err)
	}

	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	// Its own repository keeps the checkpoint scope inside the workspace.
	if out, err := exec.Command("git", "init", "-q", workspace).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(workspace, "readme.txt"), []byte("QA workspace\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sid := ""
	for i, prompt := range []string{"Update the notes file", "Update it once more"} {
		req := &agentv1.SendRequest{SessionId: sid, Text: prompt, Surface: "tui", RequestId: fmt.Sprintf("qa-%d", i)}
		if sid == "" {
			req.Start = &agentv1.NewSession{Directory: workspace}
		}
		resp, err := svcs.Agent.Send(ctx, req)
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if sid == "" {
			sid = resp.GetSessionId()
			runtime.OpenSession(sid)
		}
		want := fmt.Sprintf("revision %d", i+1)
		deadline := time.Now().Add(40 * time.Second)
		for {
			b, _ := os.ReadFile(filepath.Join(workspace, "notes.txt"))
			if strings.Contains(string(b), want) && !runtime.SessionStore.Get().Busy {
				time.Sleep(700 * time.Millisecond)
				if !runtime.SessionStore.Get().Busy {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("turn %d did not finish, notes.txt = %q", i, b)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// Old and empty sessions for prune and maintenance.
	old := timestamppb.New(time.Now().Add(-200 * 24 * time.Hour))
	if _, err := svcs.Sessions.Import(ctx, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{
		{Session: &sessionsv1.Session{Id: "qa-old-1", Title: "Spring release notes", Source: "tui", Created: old, Updated: old, Ended: old, EndReason: "new_session"},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Draft the release notes", Time: old}}},
		{Session: &sessionsv1.Session{Id: "qa-old-2", Title: "Parser crash", Source: "tui", Created: old, Updated: old, Ended: old, EndReason: "new_session"},
			Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Why does it crash?", Time: old}}},
	}}); err != nil {
		t.Fatalf("Import: %v", err)
	}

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

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	text := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "console_FAILED.png")
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(30 * time.Millisecond)
			h.Advance(30 * time.Millisecond)
		}
	}
	settle := func() {
		time.Sleep(300 * time.Millisecond)
		h.Advance(150 * time.Millisecond)
	}
	// reveal scrolls the right pane until id is on screen.
	reveal := func(id string) *element.Host {
		t.Helper()
		wait(id, func() bool { return has(id) })
		el := h.Get(utility.Query{ID: id})
		h.Act(func() { el.ScrollIntoView(style.Center) })
		h.Advance(60 * time.Millisecond)
		return h.Get(utility.Query{ID: id})
	}
	click := func(id string) {
		t.Helper()
		h.Click(reveal(id))
		h.Advance(60 * time.Millisecond)
	}
	shot := func(name string) {
		h.Advance(12 * time.Second) // let toasts expire
		settle()
		savePNG(t, h, qaDir, name)
	}

	openPalette := func(query string) {
		t.Helper()
		clickID(t, h, "hdr-search")
		h.Type(query)
		h.Press("enter")
		h.Advance(150 * time.Millisecond)
	}

	// Live logs opens the Activity / Logs inline canvas.
	openPalette("Live logs")
	wait("live logs canvas", func() bool {
		return has("act-tab-logs") && has("log-lvl-all")
	})
	shot("console_00_logs.png")

	openPalette("Diagnostics")
	click("diag-tabs-status")
	wait("health", func() bool { return text("Server health") })
	shot("console_01_status.png")
	click("status-text")
	wait("status text", func() bool { return has("status-text-copy") })
	click("status-text-keys")
	shot("console_02_status_text.png")
	click("status-text-dialog-close")

	openPalette("Usage")
	wait("session card", func() bool { return has("ins-sess-details") && has("ins-sess-prompts") })
	wait("daily usage", func() bool { return text("By day") })
	shot("console_03_insights.png")
	click("ins-sess-details")
	shot("console_04_inventory.png")
	click("ins-inv-tools")
	shot("console_05_inventory_tools.png")
	click("ins-inv-prompt")
	settle()
	click("ins-inv-dialog-close")
	click("ins-sess-prompts")
	wait("prompt", func() bool { return text("Update it once more") })
	shot("console_06_prompts.png")
	click("ins-prompts-dialog-close")

	openPalette("Storage")
	reveal("prompts-check")
	shot("console_07_storage.png")
	click("prompts-check")
	wait("prompt check", func() bool { return text("no problems found") || text("not checked") || has("prompts-repair") })
	click("prompts-refresh")
	settle()
	if has("prompts-repair") {
		click("prompts-repair")
		click("prompts-repair-confirm-confirm")
		wait("prompt repair", func() bool { return !has("prompts-repair") })
	}
	click("maint-run")
	click("maint-confirm-confirm")
	wait("optimize", func() bool { return !has("maint-stop") && has("maint-run") })
	settle()
	shot("console_08_maintenance.png")
	click("maint-task")
	settle()
	shot("console_08b_maintenance_tasks.png")
	for range 5 {
		h.Press("down")
	}
	h.Press("enter")
	settle()
	click("maint-check")
	settle()
	click("maint-run")
	shot("console_08c_maintenance_confirm.png")
	click("maint-confirm-confirm")
	wait("delete empty", func() bool { return !has("maint-stop") })
	shot("console_08d_maintenance_done.png")
	click("prune-preview")
	wait("prune preview", func() bool { return has("prune-delete") })
	reveal("prune-delete")
	shot("console_09_prune.png")
	before, err := svcs.Sessions.Stats(ctx, &sessionsv1.StatsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	click("prune-delete")
	shot("console_10_prune_confirm.png")
	click("prune-confirm-confirm")
	wait("prune done", func() bool { return text("Deleted 2 sessions") })
	h.Advance(12 * time.Second)
	left, err := svcs.Sessions.Stats(ctx, &sessionsv1.StatsRequest{})
	if err != nil || left.GetSessions() != before.GetSessions()-2 {
		t.Errorf("sessions before prune %d, after %d (%v)", before.GetSessions(), left.GetSessions(), err)
	}

	// File undo (Checkpoints) opens CheckpointsDialog over any view.
	openPalette("File undo")
	wait("checkpoints", func() bool { return text("Diff") && has("cp-prune") })
	shot("console_11_checkpoints.png")
	h.Click(h.Find(utility.Query{Text: "Diff"})[0])
	wait("diff", func() bool { return has("cp-diff-dialog") && !text("Loading changes...") })
	shot("console_12_diff.png")
	click("cp-diff-dialog-close")
	if err := os.Rename(workspace, workspace+"-moved"); err != nil {
		t.Fatal(err)
	}
	click("cp-refresh")
	wait("missing project", func() bool { return text("folder missing") })
	click("cp-prune")
	wait("prune plan", func() bool { return text("Nothing to prune") && text("Select a missing project") })
	sw := h.Find(utility.Query{Role: "switch"})
	h.Click(sw[len(sw)-1])
	wait("prune selection", func() bool { return has("cp-prune-run") })
	shot("console_13_checkpoint_prune.png")
	click("cp-prune-run")
	click("cp-prune-confirm-confirm")
	wait("pruned", func() bool { return text("Pruned 1 project") })
	if err := os.Rename(workspace+"-moved", workspace); err != nil {
		t.Fatal(err)
	}
	h.Advance(12 * time.Second)
	click("cp-clear")
	shot("console_14_checkpoint_clear.png")
	click("cp-clear-confirm-confirm")
	wait("cleared", func() bool { return text("No checkpoints") })
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	scratch := filepath.Join(profile, "profiles", "default", "scratch-report.txt")
	if err := os.WriteFile(scratch, []byte("scratch data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Disk cleanup lives on Data / Storage -> Cleanup tab.
	openPalette("Storage")
	click("storage-tabs-cleanup")
	click("cleanup-path")
	h.Type(scratch)
	click("cleanup-category")
	settle()
	h.Press("down")
	h.Press("enter")
	settle()
	click("cleanup-track")
	wait("tracked path", func() bool { return has("cleanup-forget-0") })
	h.Advance(12 * time.Second)
	shot("console_15_cleanup.png")
	click("cleanup-forget-0")
	wait("untracked", func() bool { return !has("cleanup-forget-0") })
	h.Advance(12 * time.Second)
	click("cleanup-path")
	h.Type(scratch)
	click("cleanup-track")
	wait("tracked again", func() bool { return has("cleanup-delete-0") })
	h.Advance(12 * time.Second)
	click("cleanup-delete-0")
	shot("console_16_cleanup_delete.png")
	click("cleanup-delete-confirm-confirm")
	wait("deleted", func() bool { _, err := os.Stat(scratch); return os.IsNotExist(err) })

	openPalette("Monitoring")
	wait("exporters", func() bool { return has("mon-token-prometheus") })
	shot("console_17_monitoring.png")
	click("mon-token-prometheus")
	if has("mon-token-confirm") {
		click("mon-token-confirm-confirm")
	}
	wait("token", func() bool { return has("mon-token-copy") })
	shot("console_18_token.png")
	click("mon-token-dialog-close")
	click("mon-view-metrics")
	wait("metrics", func() bool { return text("Metrics") && !text("Loading metrics...") })
	shot("console_19_metrics.png")
	click("mon-view-events")
	wait("events", func() bool { return !text("Loading events...") })
	shot("console_20_events.png")

	openPalette("Storage")
	click("storage-tabs-trajectories")
	wait("trajectory file", func() bool { return text("Upload") })
	shot("console_21_trajectories.png")
	h.Click(h.Find(utility.Query{Text: "Upload"})[0])
	wait("upload form", func() bool { return has("traj-up-send") })
	shot("console_22_upload.png")
	click("traj-up-send")
	wait("token required", func() bool { return text("is required.") })
	inputs := h.Find(utility.Query{Role: "textbox"})
	h.Click(inputs[len(inputs)-1])
	h.Type("hf_qa")
	click("traj-up-send")
	wait("upload confirm", func() bool { return has("traj-up-confirm") })
	click("traj-up-confirm-confirm")
	wait("server refusal", func() bool { return text("Hugging Face rejected your token") })
	shot("console_23_upload_refused.png")
	click("traj-upload-dialog-close")

	openPalette("Diagnostics")
	click("diag-tabs-debug")
	click("debug-collect")
	wait("bundle", func() bool { return has("debug-share") })
	click("debug-share")
	click("debug-share-confirm-confirm")
	wait("shared link", func() bool { return has("debug-link-delete-0") })
	shot("console_24_shared_links.png")
	click("debug-link-delete-0")
	shot("console_25_link_delete.png")
	click("debug-link-confirm-confirm")
	select {
	case <-removed:
	case <-time.After(20 * time.Second):
		t.Error("the paste server got no delete request")
	}
	wait("link removed", func() bool { return !has("debug-link-delete-0") })
	openPalette("Storage")
	click("storage-tabs-trajectories")
	openPalette("Diagnostics")
	click("diag-tabs-debug")
	settle()
	if has("debug-link-delete-0") {
		t.Error("the deleted link is listed again")
	}
	h.Advance(12 * time.Second)
	click("diag-heap-dump")
	wait("dump", func() bool { return text("Dump memory") })
	click("diag-cpu-10")
	click("diag-cpu-record")
	wait("cpu profile", func() bool { return text("Recording...") })
	wait("cpu result", func() bool { return text("CPU in") })
	reveal("diag-heap-dump")
	shot("console_26_debug.png")

	h.Resize(style.Size{W: 80, H: 24})
	for _, sec := range []struct{ palette, tab, name string }{
		{"Logs", "", "logs"}, {"Diagnostics", "diag-tabs-status", "status"}, {"Usage", "", "insights"}, {"Storage", "", "storage"}, {"Checkpoints", "", "rollback"},
		{"Telemetry", "", "monitoring"}, {"Storage", "storage-tabs-trajectories", "trajectory"}, {"Diagnostics", "diag-tabs-debug", "debug"},
	} {
		openPalette(sec.palette)
		if sec.tab != "" {
			click(sec.tab)
		}
		settle()
		shot("console_80_" + sec.name + ".png")
		if sec.name == "logs" || sec.name == "rollback" {
			continue
		}
		for _, id := range map[string][]string{
			"status": {"status-text"}, "insights": {"ins-sess-details"}, "storage": {"maint-task", "prune-preview", "prompts-check"},
			"monitoring": {"mon-view-metrics"}, "debug": {"diag-cpu-record", "diag-heap-dump"},
		}[sec.name] {
			reveal(id)
			shot("console_80_" + sec.name + "_" + id + ".png")
			if id == "status-text" || id == "ins-sess-details" {
				click(id)
				shot("console_80_" + sec.name + "_dialog.png")
				h.Press("esc")
			}
		}
	}
}
