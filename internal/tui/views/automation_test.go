package views

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func isolateAutomationEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("mkdir home: %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("ICEBATH_HOME", filepath.Join(dir, "icebath"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "xdg-data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "xdg-cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "xdg-state"))
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	t.Setenv("BROWSER", "true")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")
	return filepath.Join(dir, "server")
}

func autoTestClickID(t *testing.T, h *utility.Harness, id string) {
	t.Helper()
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: id})) > 0 }, 8*time.Second)
	h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
	h.Advance(100 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: id}))
	h.Advance(80 * time.Millisecond)
}

func autoTestFill(t *testing.T, h *utility.Harness, id, val string) {
	t.Helper()
	autoTestClickID(t, h, id)
	h.Press("end")
	for range 40 {
		h.Press("backspace")
	}
	h.Type(val)
	h.Advance(80 * time.Millisecond)
}

func autoTestWaitText(t *testing.T, h *utility.Harness, txt string) {
	t.Helper()
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: txt})) > 0 }, 8*time.Second)
}

func TestAutoHelpers(t *testing.T) {
	if got := autoTruncatePreview("Line one\n\nLine two", 100); got != "Line one …" {
		t.Fatalf("autoTruncatePreview multi-paragraph = %q, want %q", got, "Line one …")
	}
	if got := autoTruncatePreview("abcdefghij", 6); got != "abcde…" {
		t.Fatalf("autoTruncatePreview long = %q, want %q", got, "abcde…")
	}
	if got := autoTruncatePreview("**Disk** 41% used", 100); got != "Disk 41% used" {
		t.Fatalf("autoTruncatePreview markdown = %q, want %q", got, "Disk 41% used")
	}
	if got := autoTruncatePreview("### [Report](https://example.com) `ok`", 100); got != "Report ok" {
		t.Fatalf("autoTruncatePreview heading/link/code = %q, want %q", got, "Report ok")
	}
	if got := autoShortTarget("File /home/nick/code/icebath/_work/tmp/digest.md"); got != "File digest.md" {
		t.Fatalf("autoShortTarget long file = %q, want %q", got, "File digest.md")
	}
	if got := autoShortTarget("Notice"); got != "Notice" {
		t.Fatalf("autoShortTarget short = %q, want %q", got, "Notice")
	}
	if got := autoCoalesceMeta(0, 0); got != "window default · max default" {
		t.Fatalf("autoCoalesceMeta(0, 0) = %q", got)
	}
	if got := autoCoalesceMeta(30, 0); got != "window 30s · max default" {
		t.Fatalf("autoCoalesceMeta(30, 0) = %q", got)
	}
	if got := autoWebhookDeliveryMeta(&webhooksv1.Delivery{Status: "accepted", Code: 202, Scheme: "generic"}); got != "accepted" {
		t.Fatalf("autoWebhookDeliveryMeta(202 generic) = %q, want %q", got, "accepted")
	}
	if got := autoWebhookDeliveryMeta(&webhooksv1.Delivery{Status: "refused", Code: 401, Scheme: "generic", Previous: true}); got != "refused · HTTP 401 · previous secret" {
		t.Fatalf("autoWebhookDeliveryMeta(401 previous) = %q", got)
	}

	// Paths containing commas must stay intact in autoParseLines.
	lines := autoParseLines("/tmp/a,b/dir\n  \n/tmp/c\n")
	if !slices.Equal(lines, []string{"/tmp/a,b/dir", "/tmp/c"}) {
		t.Fatalf("autoParseLines = %v", lines)
	}
	csv := autoParseCSV("push, pull_request\nissues")
	if !slices.Equal(csv, []string{"push", "pull_request", "issues"}) {
		t.Fatalf("autoParseCSV = %v", csv)
	}

	if secs, ok := autoParseDurationSecs("10m"); !ok || secs != 600 {
		t.Fatalf("autoParseDurationSecs(10m) = %d, %v", secs, ok)
	}
	if secs, ok := autoParseDurationSecs("90"); !ok || secs != 90 {
		t.Fatalf("autoParseDurationSecs(90) = %d, %v", secs, ok)
	}
	if _, ok := autoParseDurationSecs("-5s"); ok {
		t.Fatalf("expected negative duration to fail")
	}
	if _, ok := autoParseDurationSecs("bogus"); ok {
		t.Fatalf("expected bogus duration to fail")
	}
	if got := autoFormatDurationSecs(3600); got != "1h" {
		t.Fatalf("autoFormatDurationSecs(3600) = %q, want 1h", got)
	}

	for _, active := range []string{"waiting", "running", "left", "RUNNING"} {
		if !autoRunActive(&runnerv1.Run{State: active}) {
			t.Fatalf("expected state %q to be active", active)
		}
	}
	for _, inactive := range []string{"done", "failed", "stopped", "interrupted", ""} {
		if autoRunActive(&runnerv1.Run{State: inactive}) {
			t.Fatalf("expected state %q to be inactive", inactive)
		}
	}

	if got := autoIncidentKindLabel("rate_limit"); got != "Rate limit" {
		t.Fatalf("autoIncidentKindLabel(rate_limit) = %q", got)
	}
	if got := autoIncidentKindLabel("agent"); got != "Agent error" {
		t.Fatalf("autoIncidentKindLabel(agent) = %q", got)
	}
	if got := autoIncidentKindLabel("custom_problem"); got != "Custom problem" {
		t.Fatalf("autoIncidentKindLabel(custom_problem) = %q", got)
	}

	orig := &webhooksv1.Hook{
		Name:            "ci",
		Description:     "Build hook",
		Events:          []string{"push"},
		Prompt:          "Check {ref}",
		Skills:          []string{"git"},
		Deliver:         "notice",
		Filters:         `{"field":"ref","exists":true}`,
		CoalesceKey:     "ref",
		CoalesceWindow:  30,
		CoalesceMaxWait: 120,
		Restricted:      true,
		Toolsets:        []string{"files"},
		Writable:        []string{"/tmp/a,b"},
		Mirror:          true,
		Unsigned:        true,
		Scheme:          "github",
	}
	cp := autoHookCopy(orig)
	if cp.GetName() != "ci" || cp.GetCoalesceWindow() != 30 || !cp.GetMirror() || cp.GetScheme() != "" {
		t.Fatalf("autoHookCopy mismatch: %+v", cp)
	}
}

func TestAutomationLoopsNewSessionFromStartScreen(t *testing.T) {
	srvDir := isolateAutomationEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, srvDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	var notices []string
	h := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 120, H: 36},
		InitialSec: "loops",
		OnNotice:   func(s string) { notices = append(notices, s) },
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark}})
	h.Advance(200 * time.Millisecond)

	// Open "+ New loop" with no active session (Start Screen).
	autoTestClickID(t, h, "loop-new-btn")
	autoTestWaitText(t, h, "New session")

	// Empty prompt must show inline validation error and keep modal open (never silent no-op).
	autoTestClickID(t, h, "loop-new-submit")
	autoTestWaitText(t, h, "Prompt is required.")
	if len(h.Find(utility.Query{ID: "loop-new-modal"})) == 0 {
		t.Fatalf("modal closed on validation error")
	}

	// Fill prompt and submit with "New session" selected -> creates session and starts loop.
	autoTestFill(t, h, "loop-new-prompt", "Check build health")
	autoTestClickID(t, h, "loop-new-submit")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "loop-new-modal"})) == 0 }, 8*time.Second)

	list, err := runtime.Services().Loops.List(ctx, &loopsv1.ListRequest{})
	if err != nil {
		t.Fatalf("Loops.List: %v", err)
	}
	if len(list.GetLoops()) != 1 || list.GetLoops()[0].GetPrompt() != "Check build health" {
		t.Fatalf("expected 1 loop created on new session, got %+v", list.GetLoops())
	}
}

func TestAutomationWebhooksEditToggleTestAndListenerBanner(t *testing.T) {
	srvDir := isolateAutomationEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, srvDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	h := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 128, H: 40},
		InitialSec: "webhooks",
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 128, H: 40}, Theme: theme.Dark}})
	h.Advance(250 * time.Millisecond)

	// Listener is off by default -> banner with "Turn on listener" must be visible.
	autoTestWaitText(t, h, "Turn on listener")

	// Create webhook -> empty name shows inline validation error and keeps modal open.
	autoTestClickID(t, h, "hook-new-btn")
	autoTestClickID(t, h, "hook-new-submit")
	autoTestWaitText(t, h, "Webhook name is required.")

	autoTestFill(t, h, "hook-new-name", "ci_hook")
	autoTestFill(t, h, "hook-f-desc", "CI notifications")
	autoTestClickID(t, h, "hook-new-submit")

	// Secret modal shows Copy URL + Copy secret.
	autoTestWaitText(t, h, "Webhook secret")
	if len(h.Find(utility.Query{ID: "hook-secret-copy-url"})) == 0 {
		t.Fatalf("expected Copy URL button on secret modal")
	}
	autoTestClickID(t, h, "hook-secret-done")

	// Row must say "not reachable" while listener is off (never green active).
	autoTestWaitText(t, h, "not reachable")

	// Open Details -> Config & Setup tabs + Edit flow (sends Original + Revision).
	autoTestClickID(t, h, "hook-detail-ci_hook")
	autoTestWaitText(t, h, "Copy URL")
	autoTestClickID(t, h, "hook-detail-tab-setup")
	autoTestWaitText(t, h, "Signing instructions")
	autoTestClickID(t, h, "hook-detail-tab-config")
	autoTestWaitText(t, h, "CI notifications")

	// Toggle disabled from Details modal.
	autoTestClickID(t, h, "hook-detail-toggle")
	h.WaitFor(func() bool {
		resp, err := runtime.Services().Webhooks.List(ctx, &webhooksv1.ListRequest{})
		return err == nil && len(resp.GetHooks()) == 1 && resp.GetHooks()[0].GetDisabled()
	}, 8*time.Second)

	// Edit webhook from Details modal.
	autoTestClickID(t, h, "hook-detail-edit")
	autoTestWaitText(t, h, "Edit webhook ci_hook")
	autoTestFill(t, h, "hook-f-desc", "Updated CI hook")
	autoTestClickID(t, h, "hook-new-submit")
	h.WaitFor(func() bool {
		if len(h.Find(utility.Query{ID: "hook-new-modal"})) > 0 {
			return false
		}
		resp, err := runtime.Services().Webhooks.List(ctx, &webhooksv1.ListRequest{})
		return err == nil && len(resp.GetHooks()) == 1 && resp.GetHooks()[0].GetDescription() == "Updated CI hook"
	}, 8*time.Second)

	// Test modal allows custom JSON payload and renders HTTP status/answer.
	autoTestClickID(t, h, "hook-test-ci_hook")
	autoTestWaitText(t, h, "Test webhook ci_hook")
	autoTestFill(t, h, "hook-test-payload", "{invalid")
	autoTestClickID(t, h, "hook-test-submit")
	autoTestWaitText(t, h, "Payload must be valid JSON.")
	autoTestFill(t, h, "hook-test-payload", `{"ok":true}`)
	autoTestClickID(t, h, "hook-test-submit")
	autoTestWaitText(t, h, "HTTP ")
	autoTestClickID(t, h, "hook-test-close")
}

func TestAutomationRunDetailOutputAndCronDeepLink(t *testing.T) {
	srvDir := isolateAutomationEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, srvDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()

	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"object":"list","data":[{"id":"standin-1","object":"model","context_length":200000}]}`)
			return
		}
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		const reply = "Two meetings today, both before noon."
		const usage = `"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}`
		if !req.Stream {
			fmt.Fprintf(w, `{"id":"c1","object":"chat.completion","model":"standin-1","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],%s}`, reply, usage)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"standin-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q}}]}\n\n", reply)
		fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"standin-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],%s}\n\ndata: [DONE]\n\n", usage)
	}))
	defer model.Close()

	added, err := svcs.Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "standin", BaseUrl: model.URL + "/v1"})
	if err != nil {
		t.Fatalf("add provider: %v", err)
	}
	if _, err := svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: added.GetProvider().GetName(), Model: "standin-1"}); err != nil {
		t.Fatalf("set model: %v", err)
	}
	name, sched, prompt, deliver := "Morning briefing", "0 9 * * 1-5", "Summarize my calendar", "inbox"
	saved, err := svcs.Cron.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: &name, Schedule: &sched, Prompt: &prompt, Deliver: &deliver}})
	if err != nil {
		t.Fatalf("Cron.Save: %v", err)
	}
	if _, err := svcs.Cron.Run(ctx, &cronv1.RunRequest{Id: saved.GetJob().GetId(), Wait: true}); err != nil {
		t.Fatalf("Cron.Run: %v", err)
	}
	inbox, err := svcs.Cron.Inbox(ctx, &cronv1.InboxRequest{})
	if err != nil || len(inbox.GetItems()) != 1 {
		t.Fatalf("Cron.Inbox: %v %+v", err, inbox)
	}
	inboxSess := inbox.GetItems()[0].GetSession()

	// 1. Inbox Details must render the full run output inside runDetailDialog.
	h := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 128, H: 40},
		InitialSec: "inbox",
		OnNavigate: func(nav.Route) {},
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 128, H: 40}, Theme: theme.Dark}})
	autoTestClickID(t, h, "inbox-run-"+inboxSess)
	autoTestWaitText(t, h, "Two meetings today, both before noon.")
	if len(h.Find(utility.Query{ID: "run-detail-copy"})) == 0 {
		t.Fatalf("expected Copy output button in runDetailDialog")
	}
	autoTestClickID(t, h, "run-detail-done")

	// 2. Deep-link via Argument opens the target cron job modal directly and Overview shows the prompt.
	h2 := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 128, H: 40},
		InitialSec: "cron",
		Argument:   "Morning briefing",
		NavSeq:     1,
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 128, H: 40}, Theme: theme.Dark}})
	autoTestWaitText(t, h2, "Morning briefing")
	autoTestClickID(t, h2, "cron-tab-overview")
	autoTestWaitText(t, h2, "Summarize my calendar")
	// Esc inside note editor must return to Notes list rather than closing cronJobDialog.
	// Tabs must also be hidden while editing a note so clicking a tab cannot silently discard edits.
	autoTestClickID(t, h2, "cron-tab-notes")
	autoTestClickID(t, h2, "cron-note-new")
	autoTestWaitText(t, h2, "Save note")
	if len(h2.Find(utility.Query{ID: "cron-tab-runs"})) > 0 {
		t.Fatalf("cron tabs must be hidden while editing a note")
	}
	h2.Press("esc")
	h2.Advance(100 * time.Millisecond)
	if len(h2.Find(utility.Query{ID: "cron-job-modal"})) == 0 {
		t.Fatalf("Esc inside note editor closed the entire cronJobDialog")
	}
	autoTestWaitText(t, h2, "+ New note")
	if len(h2.Find(utility.Query{ID: "cron-job-run"})) == 0 || len(h2.Find(utility.Query{ID: "cron-job-pause"})) == 0 {
		t.Fatalf("expected quick Run now and Pause actions in cronJobDialog")
	}
}

func TestAutomationUXFixes(t *testing.T) {
	srvDir := isolateAutomationEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, srvDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	// 1. Loops form: toggling "No run limit" must hide "Max runs".
	hLoops := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 120, H: 36},
		InitialSec: "loops",
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 120, H: 36}, Theme: theme.Dark}})
	autoTestClickID(t, hLoops, "loop-new-btn")
	autoTestWaitText(t, hLoops, "Max runs (optional)")
	autoTestClickID(t, hLoops, "loop-new-forever")
	hLoops.WaitFor(func() bool { return len(hLoops.Find(utility.Query{ID: "loop-new-times"})) == 0 }, 4*time.Second)

	// 2. Webhooks listener-off banner must not render a duplicate "Open settings" button when top Settings exists.
	hHooks := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 128, H: 36},
		InitialSec: "webhooks",
		OnNavigate: func(nav.Route) {},
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 128, H: 36}, Theme: theme.Dark}})
	autoTestWaitText(t, hHooks, "Turn on listener")
	if len(hHooks.Find(utility.Query{ID: "hook-settings"})) == 0 {
		t.Fatalf("expected top-level Settings button on Webhooks header")
	}
	if len(hHooks.Find(utility.Query{ID: "hook-listener-settings"})) > 0 {
		t.Fatalf("listener-off banner must not duplicate Open settings when top Settings button is shown")
	}
	autoTestClickID(t, hHooks, "hook-new-btn")
	autoTestWaitText(t, hHooks, "Send output to (optional)")
	if len(hHooks.Find(utility.Query{Text: "Deliver to (optional)"})) > 0 {
		t.Fatalf("webhook form should use 'Send output to (optional)' instead of 'Deliver to (optional)'")
	}

	// 3. Cron form: clear output/error labels and deliverCheck only shows errors, never echoing valid addresses.
	hCron := utility.Render(t, AutomationView(AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 128, H: 40},
		InitialSec: "cron",
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 128, H: 40}, Theme: theme.Dark}})
	autoTestClickID(t, hCron, "cron-new-btn")
	autoTestWaitText(t, hCron, "Send output to (optional)")
	if len(hCron.Find(utility.Query{Text: "Deliver to (optional)"})) > 0 {
		t.Fatalf("cron form should use 'Send output to (optional)' instead of 'Deliver to (optional)'")
	}
	autoTestFill(t, hCron, "cron-new-deliver", "nowhere:bad")
	hCron.Advance(350 * time.Millisecond)
	autoTestWaitText(t, hCron, "nowhere")
	autoTestFill(t, hCron, "cron-new-deliver", "notice")
	hCron.Advance(350 * time.Millisecond)
	hCron.WaitFor(func() bool { return len(hCron.Find(utility.Query{Text: "nowhere"})) == 0 }, 5*time.Second)
	if len(hCron.Find(utility.Query{Text: "→ Notice"})) > 0 {
		t.Fatalf("cron form must not mirror valid delivery address below the input")
	}
	autoTestClickID(t, hCron, "cron-form-tab-delivery")
	autoTestWaitText(t, hCron, "Send errors to (optional)")
}
