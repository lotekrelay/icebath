package tui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// writeClaudeSession writes a session file in the Claude Code format.
func writeClaudeSession(t *testing.T, path, title string, turns int) {
	t.Helper()
	var b strings.Builder
	line := func(v map[string]any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(raw, '\n'))
	}
	line(map[string]any{"type": "summary", "summary": title})
	at := time.Now().Add(-3 * time.Hour)
	for i := range turns {
		for _, role := range []string{"user", "assistant"} {
			line(map[string]any{
				"type": role, "cwd": "/home/dev/webshop", "sessionId": title, "timestamp": at.Add(time.Duration(i) * time.Minute).UTC().Format(time.RFC3339),
				"message": map[string]any{"role": role, "content": fmt.Sprintf("%s %s message %d", title, role, i+1)},
			})
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestQASessions drives the session menu, dialogs, and palette commands against a live isolated server.
func TestQASessions(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	// Point every importer at test folders, never at this computer's own sessions.
	agents := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(agents, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(agents, "codex"))
	openclaw := filepath.Join(agents, "openclaw")
	if err := os.MkdirAll(openclaw, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCLAW_STATE_DIR", openclaw)
	for i := range 30 {
		writeClaudeSession(t, filepath.Join(agents, "claude", "projects", "webshop", fmt.Sprintf("s%02d.jsonl", i)), fmt.Sprintf("Checkout fix %02d", i), 15)
	}
	stray := filepath.Join(agents, "notes.jsonl")
	writeClaudeSession(t, stray, "Stray session", 2)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	sessions := runtime.Services().Sessions

	// Seed stored sessions through the server's own import.
	now := time.Now()
	var long []*sessionsv1.Message
	for i := range 60 {
		at := timestamppb.New(now.Add(time.Duration(i-120) * time.Minute))
		call := fmt.Sprintf("call-%d", i)
		reply := fmt.Sprintf("Reply %d: the retry loop now backs off.", i+1)
		result := "ok"
		if i == 58 {
			result = strings.Repeat("--- PASS: TestRetryBackoff (0.01s)\n", 60) + "END OF OUTPUT"
		}
		long = append(long,
			&sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Text: fmt.Sprintf("Prompt %d: check the retry loop", i+1), Time: at},
			&sessionsv1.Message{Role: sessionsv1.Role_ROLE_ASSISTANT, Time: at, ToolCalls: []*sessionsv1.ToolCall{{Id: call, Name: "terminal", Arguments: `{"command":"go test ./retry"}`}}},
			&sessionsv1.Message{Role: sessionsv1.Role_ROLE_TOOL, ToolName: "terminal", ToolCallId: call, Text: result, Time: at},
			&sessionsv1.Message{Role: sessionsv1.Role_ROLE_ASSISTANT, Text: reply, FinishReason: "stop", Time: at},
		)
	}
	old := timestamppb.New(now.Add(-40 * 24 * time.Hour))
	turn := func(text string, at *timestamppb.Timestamp) []*sessionsv1.Message {
		return []*sessionsv1.Message{
			{Role: sessionsv1.Role_ROLE_USER, Text: text, Time: at},
			{Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Done.", FinishReason: "stop", Time: at},
		}
	}
	made, err := sessions.Import(ctx, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{
		{Session: &sessionsv1.Session{Title: "Retry backoff", Directory: "/srv/api", GitBranch: "fix/retry", Model: "example-model", Created: timestamppb.New(now.Add(-2 * time.Hour)), Updated: timestamppb.New(now.Add(-time.Hour))}, Messages: long},
		{Session: &sessionsv1.Session{Title: "Cut short", Directory: "/srv/api", Created: timestamppb.New(now.Add(-4 * time.Hour)), Updated: timestamppb.New(now.Add(-3 * time.Hour))}, Messages: turn("Finish the migration", timestamppb.New(now.Add(-3*time.Hour)))[:1]},
		{Session: &sessionsv1.Session{Title: "Old spike", Directory: "/srv/spike", Created: old, Updated: old}, Messages: turn("Try the spike", old)},
		{Session: &sessionsv1.Session{Title: "Old notes", Directory: "/srv/notes", Created: old, Updated: old}, Messages: turn("Write the notes", old)},
	}})
	if err != nil || len(made.GetIds()) != 4 {
		t.Fatalf("Import: %v %v", made, err)
	}
	retryID, cutID, spikeID := made.GetIds()[0], made.GetIds()[1], made.GetIds()[2]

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
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 10*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "sessions_failed.png")
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "sessions_"+name+".png")
	}
	click := func(id string) {
		t.Helper()
		waitFor(id, func() bool { return has(id) })
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		h.Advance(60 * time.Millisecond)
		clickID(t, h, id)
	}
	retype := func(id, value string) {
		t.Helper()
		click(id)
		h.Press("end")
		h.Press("shift+home")
		h.Type(value)
	}
	menu := func(id, label string) {
		t.Helper()
		click("side-sess-menu-" + id)
		waitFor("session menu", func() bool { return has("sess-menu-list-" + id) })
		h.Click(h.Get(utility.Query{Role: "option", Label: label}))
		h.Advance(60 * time.Millisecond)
	}
	command := func(label string) {
		t.Helper()
		h.Press("ctrl+k")
		h.Advance(80 * time.Millisecond)
		h.Type(label)
		h.Advance(80 * time.Millisecond)
		h.Press("enter")
		h.Advance(80 * time.Millisecond)
	}

	runtime.RefreshSessions()
	h.Press("ctrl+b")
	waitFor("sidebar", func() bool { return has("side-sess-menu-" + retryID) })
	click("side-sess-menu-" + retryID)
	shot("01_menu")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// Rename.
	menu(spikeID, "Rename")
	waitFor("rename dialog", func() bool { return has("sess-rename-title") })
	retype("sess-rename-title", "Parser spike")
	shot("02_rename")
	click("sess-rename-save")
	waitFor("renamed session", func() bool { return !has("sess-rename-dialog") && text("Parser spike") })

	// Details: recap, prompts, jump, paging, and a full tool result.
	menu(retryID, "Session details")
	waitFor("recap", func() bool { return text("60 user · 120 assistant · 60 tool results") })
	shot("03_details_summary")
	click("sess-details-messages")
	waitFor("latest messages", func() bool { return text("Reply 60:") && has("sess-messages-older") })
	shot("04_details_messages")
	var expandID string
	for _, el := range h.Find(utility.Query{Role: "button"}) {
		if id := el.ID(); strings.HasPrefix(id, "sess-expand-") {
			expandID = id
		}
	}
	if expandID == "" {
		t.Fatal("no truncated tool result to expand")
	}
	click(expandID)
	waitFor("full tool result", func() bool { return text("END OF OUTPUT") })
	click("sess-messages-older")
	waitFor("older messages", func() bool { return text("Reply 48:") })
	click("sess-details-prompts")
	waitFor("prompts", func() bool { return text("Prompt 3: check") })
	shot("05_details_prompts")
	h.Click(h.Get(utility.Query{Label: "Prompt 20: check the retry loop"}))
	waitFor("jump", func() bool {
		return text("Reply 20:") && !text("Reply 60:") && has("sess-messages-newer") && has("sess-messages-older")
	})
	shot("06_details_jump")
	click("sess-messages-newer")
	waitFor("newer messages", func() bool { return text("Prompt 28:") && text("Reply 34:") })
	click("sess-messages-older")
	waitFor("messages before the jump", func() bool { return text("Reply 19:") })
	click("sess-details-done")

	// A session whose last turn has no reply, with no lost admission, does not offer Discard.
	menu(cutID, "Session details")
	waitFor("interrupted summary", func() bool { return text("1 user · 0 assistant") })
	shot("07_details_interrupted")
	if has("sess-details-discard") {
		t.Fatal("Discard button shown when Sessions.Lost has no admissions")
	}
	click("sess-details-done")

	// Upload: destinations come from the server, and a missing token is refused before anything is sent.
	menu(retryID, "Upload")
	waitFor("destinations", func() bool { return has("sess-upload-start") })
	shot("09_upload")
	click("sess-upload-start")
	waitFor("upload refusal", func() bool { return text("Nothing was uploaded") })
	shot("10_upload_refused")
	click("sess-upload-cancel")

	// Import: list, page, import, preview, and a file by path.
	command("Import sessions")
	waitFor("importable sessions", func() bool { return has("sess-import-add-0") })
	shot("11_import")
	click("sess-import-more")
	waitFor("second page", func() bool { return has("sess-import-add-29") })
	click("sess-import-add-0")
	waitFor("imported session", func() bool { return has("sess-import-open-0") })
	click("sess-import-preview-1")
	waitFor("preview", func() bool { return has("sess-import-adopt") && has("sess-import-preview-more") })
	shot("12_import_preview")
	click("sess-import-preview-more")
	waitFor("rest of the preview", func() bool { return text("assistant message 15") })
	click("sess-import-adopt")
	waitFor("imported from preview", func() bool { return has("sess-import-open") })
	click("sess-import-back")
	click("sess-import-path")
	h.Type(stray)
	h.Press("enter")
	waitFor("importer choices", func() bool {
		return has("sess-import-choice-claude-code") || has("sess-import-choice-claudecode") || has("sess-import-choice-claude")
	})
	shot("13_import_choices")
	for _, el := range h.Find(utility.Query{Label: "Select"}) {
		if strings.HasPrefix(el.ID(), "sess-import-choice-claude") {
			h.Click(el)
			break
		}
	}
	waitFor("preview by path", func() bool { return text("Stray session user message 1") })
	click("sess-import-back")
	click("sess-import-archive")
	waitFor("file import", func() bool { return has("archive-path") })
	h.Press("esc")
	waitFor("back to import", func() bool { return has("sess-import-agent-bar") })
	click("sess-import-close")

	// Archive: problems from the server, the match list, and the archive itself.
	command("Archive old sessions")
	waitFor("conditions", func() bool { return has("sess-archive-cond-idle") })
	shot("14_archive")
	retype("sess-archive-cond-idle", "whenever")
	click("sess-archive-find")
	waitFor("condition problem", func() bool { return text("is not a time") })
	shot("15_archive_problem")
	retype("sess-archive-cond-idle", "14")
	click("sess-archive-more")
	waitFor("all conditions", func() bool { return has("sess-archive-cond-ended") && has("sess-archive-cond-running") })
	shot("16_archive_all_conditions")
	click("sess-archive-find")
	waitFor("matches", func() bool { return text("2 sessions") && has("sess-archive-run") })
	shot("17_archive_matches")
	click("sess-archive-run")
	waitFor("archived", func() bool { return !has("sess-archive-dialog") && has("side-toggle-archived") })

	// Configure a primary model before testing new-session creation (gated when no model is configured).
	if _, err := runtime.Services().Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "qa", BaseUrl: "http://127.0.0.1:1/v1"}); err != nil {
		t.Fatalf("add provider: %v", err)
	}
	if _, err := runtime.Services().Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: "qa", Model: "qa-model"}); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	runtime.RefreshProviders()
	waitFor("primary model", func() bool { return runtime.ShellStore.Get().PrimaryModel == "qa-model" })

	// New session with a title, then continue it from an empty chat.
	// A repository of its own without a commit, so the server refuses a worktree and never touches this checkout.
	work := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", work).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	command("New session in folder")
	waitFor("new session dialog", func() bool { return has("sess-new-folder") })
	retype("sess-new-folder", work)
	click("sess-new-title")
	h.Type("Fresh start")
	click("sess-new-worktree")
	waitFor("worktree name", func() bool { return has("sess-new-worktree-name") })
	shot("18_new")
	click("sess-new-create")
	waitFor("worktree refusal", func() bool { return text("commit") && has("sess-new-dialog") })
	shot("19_new_refused")
	click("sess-new-worktree")
	click("sess-new-create")
	waitFor("created session", func() bool { return !has("sess-new-dialog") && runtime.ActiveSessionID() != "" })
	created := runtime.ActiveSessionID()
	got, err := sessions.Get(ctx, &sessionsv1.GetRequest{Id: created})
	if err != nil || got.GetSession().GetDirectory() != work || got.GetSession().GetTitle() != "Fresh start" {
		t.Fatalf("created session: %v %v", got.GetSession(), err)
	}
	h.Press("ctrl+n")
	waitFor("empty chat", func() bool { return runtime.ActiveSessionID() == "" })
	command("Continue last session")
	waitFor("continued session", func() bool { return runtime.ActiveSessionID() == created })

	// 80x24.
	h.Advance(5 * time.Second) // let the toasts expire
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(200 * time.Millisecond)
	if !has("side-sess-menu-" + retryID) {
		h.Press("ctrl+b")
	}
	waitFor("sidebar drawer", func() bool { return has("side-sess-menu-" + retryID) })
	click("side-sess-menu-" + retryID)
	shot("20_compact_menu")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)
	for _, d := range []struct{ label, ready, close, name string }{
		{"Rename", "sess-rename-title", "sess-rename-cancel", "21_compact_rename"},
		{"Session details", "sess-details-messages", "sess-details-done", "22_compact_details"},
		{"Upload", "sess-upload-start", "sess-upload-cancel", "23_compact_upload"},
	} {
		menu(retryID, d.label)
		waitFor(d.label, func() bool { return has(d.ready) && !text("Loading session...") })
		shot(d.name)
		click(d.close)
	}
	for _, d := range []struct{ label, ready, close, name string }{
		{"Import sessions", "sess-import-preview-0", "sess-import-close", "24_compact_import"},
		{"Archive old sessions", "sess-archive-cond-idle", "sess-archive-cancel", "25_compact_archive"},
		{"New session in folder", "sess-new-folder", "sess-new-cancel", "26_compact_new"},
	} {
		command(d.label)
		waitFor(d.label, func() bool { return has(d.ready) })
		shot(d.name)
		click(d.close)
	}
}

// TestQASessionNotices starts the server on a damaged session database and checks that its notice is shown.
func TestQASessionNotices(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sessions.db"), []byte(strings.Repeat("not a database\n", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark, Capabilities: &app.Capabilities{ColorProfile: app.ProfileTrueColor, MouseSGR: true, UnicodeCore: true}},
	})
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "sessions.db"})) > 0 }, 10*time.Second)
	h.Press("alt+n")
	h.Advance(200 * time.Millisecond)
	savePNG(t, h, qaDir, "sessions_27_notices.png")
}

// TestQAChatNoModelAndEndedSelect verifies the no-model chat layout (top-left sidebar toggle,
// composer Open Models inlay without the redundant warning bar, gated + New / New in folder)
// and that the Archive Sessions Ended dropdown renders all options without truncation.
func TestQAChatNoModelAndEndedSelect(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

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
	h.WaitFor(func() bool { return runtime.ShellStore.Get().Connected }, 10*time.Second)
	// Dismiss first-run setup banner if shown so we inspect the clean no-model Welcome state.
	if btns := h.Find(utility.Query{ID: "chat-setup-dismiss"}); len(btns) > 0 {
		h.Click(btns[0])
		h.Advance(80 * time.Millisecond)
	}

	// Open Sessions sidebar and capture Welcome + no-model state.
	if len(h.Find(utility.Query{ID: "side-new"})) == 0 {
		h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
		h.Advance(100 * time.Millisecond)
	}
	if len(h.Find(utility.Query{Text: "No model configured for this profile."})) > 0 {
		t.Fatal("redundant brown no-model banner must not appear")
	}
	if !h.Get(utility.Query{ID: "side-new"}).State().Has(style.Disabled) {
		t.Fatal("+ New must be disabled when no model is configured")
	}
	comp := h.Get(utility.Query{ID: "chat-composer"}).Layout().Bounds
	stog := h.Get(utility.Query{ID: "chat-sessions-toggle"}).Layout().Bounds
	mtog := h.Get(utility.Query{ID: "chat-models-toggle"}).Layout().Bounds
	if stog.Y >= comp.Y || mtog.Y != stog.Y || mtog.X <= stog.X {
		t.Fatalf("side-panel toggles (%+v, %+v) must sit symmetrically above composer %+v", stog, mtog, comp)
	}
	savePNG(t, h, qaDir, "verify_01_chat_nomodel_open.png")

	// Open the ⋮ sidebar tools menu and verify disabled state.
	h.Click(h.Get(utility.Query{ID: "side-tools-btn"}))
	h.Advance(100 * time.Millisecond)
	if !h.Get(utility.Query{ID: "side-tools-list-item-new-folder"}).State().Has(style.Disabled) {
		t.Fatal("New in folder / worktree must be disabled when no model is configured")
	}
	savePNG(t, h, qaDir, "verify_02_sidebar_tools_disabled.png")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// Close sidebar via the composer toggle and capture closed state.
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "verify_03_chat_nomodel_closed.png")

	// Expand composer across multiple lines with newlines and capture both closed and open states.
	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Type("First line of a multi-line prompt")
	h.Press("shift+enter")
	h.Type("Second line with more detail")
	h.Press("shift+enter")
	h.Type("Third line to show how the composer grows")
	h.Press("shift+enter")
	h.Type("Fourth line at the bottom baseline")
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "verify_05_chat_multiline_closed.png")
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "verify_06_chat_multiline_open.png")
	// Open empty Models side panel alongside Sessions to verify empty state + dual split.
	h.Click(h.Get(utility.Query{ID: "chat-models-toggle"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "side-models-open-settings"})) > 0 }, 5*time.Second)
	savePNG(t, h, qaDir, "verify_07_chat_models_empty_dual.png")
	h.Click(h.Get(utility.Query{ID: "chat-models-toggle"}))
	h.Advance(60 * time.Millisecond)
	// Clear draft before opening Ctrl+K.
	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Press("ctrl+a")
	h.Press("backspace")
	h.Advance(60 * time.Millisecond)

	// Open Archive old sessions via Ctrl+K and open the Ended Select dropdown.
	h.Press("ctrl+k")
	h.Advance(80 * time.Millisecond)
	h.Type("Archive old sessions")
	h.Advance(80 * time.Millisecond)
	h.Press("enter")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "sess-archive-more"})) > 0 }, 10*time.Second)
	h.Click(h.Get(utility.Query{ID: "sess-archive-more"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "sess-archive-cond-ended"})) > 0 }, 10*time.Second)
	h.Act(func() { h.Get(utility.Query{ID: "sess-archive-cond-ended"}).ScrollIntoView(style.Center) })
	h.Advance(60 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "sess-archive-cond-ended"}))
	h.Advance(100 * time.Millisecond)
	scr := h.Screen().String()
	if !strings.Contains(scr, "Continued with summary") || strings.Contains(scr, "summ…") {
		t.Fatalf("Ended Select dropdown truncated or missing expected concise copy:\n%s", scr)
	}
	savePNG(t, h, qaDir, "verify_04_archive_ended_dropdown.png")
}

// TestQAChatModelPickerSidebar verifies the right-side provider-grouped, filterable Model Picker
// panel against a live isolated server with multiple providers, simultaneous Sessions+Models splits,
// live model selection, and drag-to-collapse on the right split divider.
func TestQAChatModelPickerSidebar(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	for _, name := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "DEEPSEEK_API_KEY"} {
		t.Setenv(name, "")
	}

	lm := fakeLMStudio()
	defer lm.Close()

	profDir := filepath.Join(dir, "profiles", "default")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`
agent:
  provider: deepseek
  model: deepseek-chat
providers:
  deepseek:
    type: deepseek
    discover: false
    models: [deepseek-chat, deepseek-reasoner]
    accounts:
      main: {title: Main, api_key: sk-qa-deepseek}
  studio:
    type: lmstudio
    title: LM Studio
    base_url: %s/v1
    accounts:
      main: {title: Main, api_key: sk-qa-studio}
  openai:
    type: openai
    accounts:
      team: {title: Team}
`, lm.URL)
	if err := os.WriteFile(filepath.Join(profDir, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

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
	h.WaitFor(func() bool { return runtime.ShellStore.Get().Connected && runtime.ShellStore.Get().PrimaryModel == "deepseek-chat" }, 10*time.Second)

	// Open Models sidebar via the right-side toggle ◨ and wait for live provider-grouped models.
	h.Click(h.Get(utility.Query{ID: "chat-models-toggle"}))
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "side-model-deepseek-deepseek-chat"})) > 0 &&
			len(h.Find(utility.Query{ID: "side-model-studio-qwen3-8b"})) > 0
	}, 10*time.Second)
	savePNG(t, h, qaDir, "verify_08_models_sidebar_open.png")

	// Open Sessions sidebar on the left simultaneously + type multi-line text in the full-width charcoal bar.
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(100 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Type("First line spanning the full composer width")
	h.Press("shift+enter")
	h.Type("Second line with zero left icon margin")
	h.Press("shift+enter")
	h.Type("Third line aligned cleanly across both side panels")
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "verify_09_dual_sidebars_multiline.png")

	// Filter models across providers and select qwen3-8b from LM Studio.
	h.Click(h.Get(utility.Query{ID: "side-models-filter"}))
	h.Type("qwen3")
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "side-model-studio-qwen3-8b"})) == 0 {
		t.Fatalf("filter 'qwen3' did not match studio/qwen3-8b:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{ID: "side-model-deepseek-deepseek-chat"})) > 0 {
		t.Fatal("non-matching model should be hidden while filtering")
	}
	savePNG(t, h, qaDir, "verify_10_models_sidebar_filtered.png")

	h.Click(h.Get(utility.Query{ID: "side-model-studio-qwen3-8b"}))
	h.WaitFor(func() bool { return runtime.ShellStore.Get().PrimaryModel == "qwen3-8b" }, 10*time.Second)
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// Drag the right split divider shut and verify the Models sidebar collapses cleanly.
	mdiv := h.Get(utility.Query{ID: "chat-models-split"}).Layout().Bounds
	h.Drag(style.Point{X: mdiv.X, Y: mdiv.Y + 6}, style.Point{X: 141, Y: mdiv.Y + 6})
	h.Advance(100 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "side-models-filter"})) > 0 {
		t.Fatalf("dragging right split divider shut did not collapse Models sidebar:\n%s", h.Screen().String())
	}

	// Verify /clear and /new in an active session actually renew the session and clear the old messages.
	sessions := runtime.Services().Sessions
	now := time.Now()
	imp, err := sessions.Import(ctx, &sessionsv1.ImportRequest{
		Transcripts: []*sessionsv1.Transcript{{
			Session: &sessionsv1.Session{Title: "Old noisy session", Source: "cli", Created: timestamppb.New(now), Updated: timestamppb.New(now)},
			Messages: []*sessionsv1.Message{
				{Role: sessionsv1.Role_ROLE_USER, Text: "old message before clear", Time: timestamppb.New(now)},
				{Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "old reply before clear", Time: timestamppb.New(now)},
			},
		}},
	})
	if err != nil || len(imp.GetIds()) == 0 {
		t.Fatalf("Import seed session failed: %v", err)
	}
	oldID := imp.GetIds()[0]
	runtime.OpenSession(oldID)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "old reply before clear"})) > 0 }, 10*time.Second)
	// Close Sessions sidebar to capture active stream with new toolbar bar above composer.
	if len(h.Find(utility.Query{ID: "side-sess-filter"})) > 0 {
		h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
		h.Advance(80 * time.Millisecond)
	}
	savePNG(t, h, qaDir, "verify_11_active_stream_bar.png")

	// Clear composer and type /clear + Enter -> must renew session and remove old messages!
	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Press("ctrl+a")
	h.Press("backspace")
	h.Type("/clear")
	h.Advance(150 * time.Millisecond)
	h.Press("enter")
	h.WaitFor(func() bool {
		cur := runtime.ActiveSessionID()
		return cur != "" && cur != oldID && len(h.Find(utility.Query{Text: "old reply before clear"})) == 0
	}, 10*time.Second)
	afterClearID := runtime.ActiveSessionID()

	// Now type /new + Enter -> must renew again into another fresh session!
	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Type("/new")
	h.Advance(150 * time.Millisecond)
	h.Press("enter")
	h.WaitFor(func() bool {
		cur := runtime.ActiveSessionID()
		return cur != "" && cur != afterClearID
	}, 10*time.Second)
}
