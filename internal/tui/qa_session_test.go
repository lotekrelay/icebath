package tui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// qaModelServer answers model lists and chat completions on this machine.
func qaModelServer(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"gpt-5","object":"model"},{"id":"gpt-5-mini","object":"model"}]}`)
		case strings.HasSuffix(req.URL.Path, "/chat/completions"):
			var in struct {
				Model  string
				Stream bool
			}
			_ = json.NewDecoder(req.Body).Decode(&in)
			if !in.Stream {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"1","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"Hello from QA"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1200,"completion_tokens":4,"total_tokens":1204}}`, in.Model)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hello from QA\"}}]}\n\n", in.Model)
			fmt.Fprintf(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1200,\"completion_tokens\":4,\"total_tokens\":1204}}\n\n", in.Model)
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

// TestQASession drives the session settings and context usage dialogs against a live isolated server.
func TestQASession(t *testing.T) {
	if os.Getenv("ICEBATH_QA_NETWORK") != "1" {
		// Public sites go to a closed local port; only the model server on this machine answers.
		for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			t.Setenv(name, "http://127.0.0.1:9")
		}
		t.Setenv("NO_PROXY", "127.0.0.1,localhost")
		t.Setenv("no_proxy", "127.0.0.1,localhost")
	}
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

	added, err := svcs.Providers.Connect(ctx, &providerv1.ConnectRequest{Spec: "custom", BaseUrl: qaModelServer(t), Title: "Work", Fields: map[string]string{"api_key": "qa-key-1"}})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	prov := added.GetProvider().GetName()
	if _, err := svcs.Providers.Connect(ctx, &providerv1.ConnectRequest{Provider: prov, Title: "Personal", Fields: map[string]string{"api_key": "qa-key-2"}}); err != nil {
		t.Fatalf("Connect second account: %v", err)
	}
	if _, err := svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: prov, Model: "gpt-5"}); err != nil {
		t.Fatalf("SetPrimary: %v", err)
	}

	runtime.RefreshProviders()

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
	shows := func(text string) bool { return len(h.Find(utility.Query{Text: text})) > 0 }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, 30*time.Second)
		if !cond() {
			savePNG(t, h, qaDir, "session_fail.png")
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	shot := func(name string) {
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, name)
	}
	open := func(query, dialog string) {
		t.Helper()
		h.Press("ctrl+k")
		waitFor("palette", func() bool { return has("command-palette-search") })
		h.Type(query)
		h.Advance(60 * time.Millisecond)
		h.Press("enter")
		waitFor(dialog, func() bool { return has(dialog) })
	}
	chat := func() *agentv1.ChatResponse {
		resp, err := svcs.Agent.Chat(ctx, &agentv1.ChatRequest{SessionId: runtime.ActiveSessionID()})
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		return resp
	}
	click := func(id string) {
		t.Helper()
		waitFor(id, func() bool { return has(id) })
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		clickID(t, h, id)
	}
	pick := func(id, label string) {
		t.Helper()
		click(id)
		waitFor("option "+label, func() bool { return len(h.Find(utility.Query{Role: "option", Label: label})) > 0 })
		h.Click(h.Find(utility.Query{Role: "option", Label: label})[0])
		h.Advance(60 * time.Millisecond)
	}

	// With no session open the dialog previews a new session.
	open("session settings", "session-settings-dialog")
	waitFor("settings", func() bool { return has("sessset-speed") })
	if runtime.ActiveSessionID() != "" {
		t.Fatal("opening the dialog created a session")
	}
	shot("session_01_new_dark.png")

	// The first change creates and opens the session.
	pick("sessset-speed", "Fast")
	waitFor("own speed", func() bool { return runtime.ActiveSessionID() != "" && has("sessset-speed-reset") })
	if c := chat(); !c.GetOwnSpeed() || c.GetSpeed() != "fast" {
		t.Fatalf("speed: %v", c)
	}
	pick("sessset-busy", "Queue")
	waitFor("own busy mode", func() bool { return has("sessset-busy-reset") })
	pick("sessset-effort", "High")
	waitFor("own effort", func() bool { return has("sessset-effort-reset") })
	pick("sessset-model-effort", "Low")
	waitFor("model effort", func() bool { return chat().GetModelEffort() == "low" })

	// Stricter edit approval applies at once; laxer asks first.
	pick("sessset-edits", "Always")
	waitFor("own edit approval", func() bool { return has("sessset-edits-reset") })
	pick("sessset-edits", "Protected files")
	waitFor("edit approval confirm", func() bool { return has("sessset-edits-confirm-confirm") })
	shot("session_02_edits_confirm_dark.png")
	click("sessset-edits-confirm-confirm")
	waitFor("laxer edit approval", func() bool { return !has("sessset-edits-confirm") && shows("Ask for secret files and .git paths") })
	shot("session_03_overrides_dark.png")

	click("sessset-speed-reset")
	waitFor("speed reset", func() bool { return !has("sessset-speed-reset") && !chat().GetOwnSpeed() })
	click("sessset-busy-reset")
	waitFor("busy reset", func() bool { return !has("sessset-busy-reset") && !chat().GetOwnBusy() })
	click("sessset-edits-reset")
	waitFor("edits reset", func() bool { return !has("sessset-edits-reset") })

	// Model
	click("sessset-model")
	waitFor("model dialog", func() bool { return has("sessmodel-model") })
	h.Advance(300 * time.Millisecond)
	pick("sessmodel-model", "gpt-5-mini")
	shot("session_04_model_dark.png")
	click("sessmodel-apply")
	waitFor("own model", func() bool { return chat().GetModel() == "gpt-5-mini" && has("sessset-model-reset") })
	click("sessset-model-reset")
	waitFor("model reset", func() bool { return !chat().GetOwnModel() && !has("sessset-model-reset") })

	// Account
	click("sessset-tab-account")
	waitFor("account section", func() bool { return has("sessset-account") })
	pick("sessset-account", "Personal")
	waitFor("own account", func() bool { return chat().GetAccount() != "" && has("sessset-account-reset") })
	pick("sessset-exhausted", "Use next account")
	waitFor("limit policy", func() bool { return shows("moves on to the next account") })
	click("sessset-fallbacks")
	waitFor("fallback check", func() bool { return shows("No fallback models configured") })
	click("sessset-retry-more")
	waitFor("retry menu", func() bool { return shows("Cancel scheduled retry") })
	h.Click(h.Find(utility.Query{Role: "option", Label: "Cancel scheduled retry"})[0])
	waitFor("retry answer", func() bool { return shows("No retry scheduled") })
	shot("session_05_account_dark.png")
	click("sessset-account-reset")
	waitFor("account reset", func() bool { return chat().GetAccount() == "" })

	// Esc closes only this dialog.
	h.Press("esc")
	waitFor("dialog to close", func() bool { return !has("session-settings-dialog") })

	// A real reply fills activity and context.
	if err := runtime.Send(ctx, "Say hello"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor("reply", func() bool { s := runtime.SessionStore.Get(); return !s.Busy && shows("Hello from QA") })

	// The size of the output area reaches the server and follows the viewport.
	size := func() (int32, int32) {
		tr := runtime.SessionStore.Get().Transcript
		return tr.State().GetColumns(), tr.State().GetRows()
	}
	waitFor("reported size", func() bool { w, _ := size(); return w > 0 })
	w, r := size()
	t.Logf("reported size at 144x44: %dx%d", w, r)
	shot("session_06_chat_dark.png")

	open("session settings", "session-settings-dialog")
	click("sessset-tab-account")
	click("sessset-retry")
	waitFor("retry", func() bool { return shows("Retrying the last message") })
	shot("session_06b_retry_dark.png")
	click("sessset-tab-info")
	waitFor("activity", func() bool { return shows("Working directory") && shows("from you") })
	click("sessset-env-reload")
	waitFor("env", func() bool { return shows("changed") })
	shot("session_07_info_dark.png")
	click("sessset-span-hour")
	click("session-settings-dialog-close")
	waitFor("dialog to close", func() bool { return !has("session-settings-dialog") })

	open("context usage", "context-usage-dialog")
	waitFor("context summary", func() bool { return shows("System prompt") })
	shot("session_08_context_dark.png")
	for _, tab := range []string{"tools", "skills", "files"} {
		click("ctxuse-tab-" + tab)
		shot("session_09_context_" + tab + "_dark.png")
	}
	h.Press("esc")
	waitFor("context dialog to close", func() bool { return !has("context-usage-dialog") })

	// Esc over another view closes the dialog and keeps the view.
	open("vault", "set-leaf-security.vault")
	open("session settings", "session-settings-dialog")
	h.Press("esc")
	waitFor("dialog to close", func() bool { return !has("session-settings-dialog") })
	if !has("set-leaf-security.vault") {
		t.Fatal("Esc also left the view behind the dialog")
	}
	clickID(t, h, "hdr-brand")

	// A configured fallback answers a live check, and a missing directory is repaired.
	if _, err := svcs.Config.Set(ctx, &configv1.SetRequest{Key: "agent.fallback_providers", Value: "['" + prov + ":gpt-5-mini']"}); err != nil {
		t.Fatalf("set fallbacks: %v", err)
	}
	answered := runtime.ActiveSessionID()
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	made, err := svcs.Sessions.Create(ctx, &sessionsv1.CreateRequest{Directory: gone, Title: "Missing directory"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	runtime.OpenSession(made.GetSession().GetId())
	open("session settings", "session-settings-dialog")
	click("sessset-tab-account")
	click("sessset-fallbacks-more")
	waitFor("fallback menu", func() bool { return shows("Send test requests") })
	h.Click(h.Find(utility.Query{Role: "option", Label: "Send test requests"})[0])
	waitFor("live fallback check", func() bool { return shows(prov + ":gpt-5-mini") })
	shot("session_10_fallback_dark.png")
	click("sessset-tab-info")
	click("sessset-dir-repair")
	waitFor("repaired directory", func() bool { return !has("sessset-dir-repair") && shows("moved to") })
	shot("session_10_repair_dark.png")
	click("session-settings-dialog-close")
	runtime.OpenSession(answered)
	waitFor("first session", func() bool { return shows("Hello from QA") })
	waitFor("size of the reopened session", func() bool { nw, nr := size(); return nw == w && nr == r })

	// 80x24
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(600 * time.Millisecond)
	waitFor("size after resize", func() bool { nw, nr := size(); return nw < w && nr < r })
	open("session settings", "session-settings-dialog")
	waitFor("settings", func() bool { return has("sessset-speed") })
	shot("session_10_settings_80x24.png")
	click("sessset-tab-account")
	shot("session_11_account_80x24.png")
	click("sessset-tab-info")
	shot("session_12_info_80x24.png")
	click("session-settings-dialog-close")
	open("context usage", "context-usage-dialog")
	waitFor("context summary", func() bool { return shows("System prompt") })
	shot("session_13_context_80x24.png")
}
