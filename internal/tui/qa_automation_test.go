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

	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

// standInModel answers the model list and chat completions with one short reply.
func standInModel(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"standin-1","object":"model","context_length":200000}]}`)
		return
	}
	var req struct {
		Stream bool `json:"stream"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	const usage = `"usage":{"prompt_tokens":1200,"completion_tokens":40,"total_tokens":1240}`
	const reply = "Two meetings today, both before noon."
	if !req.Stream {
		fmt.Fprintf(w, `{"id":"c1","object":"chat.completion","model":"standin-1","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],%s}`, reply, usage)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"standin-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q}}]}\n\n", reply)
	fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"standin-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],%s}\n\ndata: [DONE]\n\n", usage)
}

func TestQAAutomation(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dir := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()

	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	ptr := func(s string) *string { return &s }

	// Seed a script job that delivers to a file, an agent job that fails without a model, and one that succeeds.
	scripts := filepath.Join(dir, "profiles", "default", "scripts")
	must("scripts dir", os.MkdirAll(scripts, 0o755))
	must("script", os.WriteFile(filepath.Join(scripts, "disk.sh"), []byte("echo '**Disk** 41% used'\n"), 0o755))
	noAgent := true
	job, err := svcs.Cron.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{
		Name: ptr("Disk report"), Schedule: ptr("every 6h"), Script: ptr("disk.sh"), NoAgent: &noAgent,
		Deliver: ptr("file:" + filepath.Join(dir, "digest.md")),
	}})
	must("save script job", err)
	jobID := job.GetJob().GetId()
	_, err = svcs.Cron.Run(ctx, &cronv1.RunRequest{Id: jobID, Wait: true})
	must("run script job", err)
	failJob, err := svcs.Cron.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{
		Name: ptr("Mail triage"), Schedule: ptr("every 30m"), Prompt: ptr("Sort new mail"), Deliver: ptr("notice"),
	}})
	must("save failing job", err)
	failID := failJob.GetJob().GetId()
	_, err = svcs.Cron.Run(ctx, &cronv1.RunRequest{Id: failID, Wait: true})
	must("run failing job", err)

	// A file target that can't be written leaves a delivery to resend or drop.
	stuckJob, err := svcs.Cron.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{
		Name: ptr("Stuck report"), Schedule: ptr("every 12h"), Script: ptr("disk.sh"), NoAgent: &noAgent, Deliver: ptr("file:/dev/null/report.md"),
	}})
	must("save stuck job", err)
	_, err = svcs.Cron.Run(ctx, &cronv1.RunRequest{Id: stuckJob.GetJob().GetId()})
	must("run stuck job", err)

	// Connect a local stand-in model so agent runs can finish.
	model := httptest.NewServer(http.HandlerFunc(standInModel))
	defer model.Close()
	added, err := svcs.Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "standin", BaseUrl: model.URL + "/v1"})
	must("add provider", err)
	_, err = svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: added.GetProvider().GetName(), Model: "standin-1"})
	must("set model", err)
	agentJob, err := svcs.Cron.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{
		Name: ptr("Morning briefing"), Schedule: ptr("0 9 * * 1-5"), Prompt: ptr("Summarize my calendar"), Deliver: ptr("inbox"),
	}})
	must("save agent job", err)
	agentID := agentJob.GetJob().GetId()
	ran, err := svcs.Cron.Run(ctx, &cronv1.RunRequest{Id: agentID, Wait: true})
	must("run agent job", err)
	t.Logf("agent job: %s %s", ran.GetOutcome(), ran.GetFailure())
	sess, err := svcs.Sessions.Create(ctx, &sessionsv1.CreateRequest{Directory: dir, Title: "Deploy watch"})
	must("create session", err)
	sessID := sess.GetSession().GetId()
	dataset := filepath.Join(dir, "prompts.jsonl")
	must("dataset", os.WriteFile(dataset, []byte("{\"prompt\":\"Name a prime\"}\n{\"prompt\":\"Name a color\"}\n"), 0o644))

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

	hasID := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	hasText := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	waitText := func(s string) {
		t.Helper()
		for range 60 {
			if hasText(s) {
				h.Advance(100 * time.Millisecond)
				return
			}
			time.Sleep(100 * time.Millisecond)
			h.Advance(100 * time.Millisecond)
		}
		savePNG(t, h, qaDir, "auto_failed.png")
		t.Fatalf("expected %q on screen", s)
	}
	clickText := func(s string) {
		t.Helper()
		waitText(s)
		h.Click(h.Find(utility.Query{Text: s})[0])
		h.Advance(100 * time.Millisecond)
	}
	scrollClickID := func(id string) {
		t.Helper()
		h.WaitFor(func() bool { return hasID(id) }, 5*time.Second)
		el := h.Get(utility.Query{ID: id})
		el.ScrollIntoView(style.Center)
		h.Advance(60 * time.Millisecond)
		h.Click(el)
		h.Advance(60 * time.Millisecond)
	}
	fill := func(id, text string) {
		t.Helper()
		scrollClickID(id)
		h.Press("end")
		for range 24 {
			h.Press("backspace")
		}
		h.Type(text)
		h.Advance(60 * time.Millisecond)
	}
	// Move the pointer off any toast so it can time out.
	settle := func() {
		h.MoveMouse(style.Point{X: 40, Y: 1})
		h.Advance(5 * time.Second)
	}
	shot := func(name string) {
		settle()
		time.Sleep(200 * time.Millisecond)
		h.Advance(200 * time.Millisecond)
		savePNG(t, h, qaDir, "auto_"+name+".png")
	}
	compact := func(name string) {
		h.Resize(style.Size{W: 80, H: 24})
		shot(name + "_80x24")
		h.Resize(style.Size{W: 144, H: 44})
		h.Advance(1 * time.Second)
	}

	clickID(t, h, "hdr-search")
	h.Type("Schedules")
	h.Press("enter")

	// Cron: scheduler status, suggestions, tabbed form, preview, address check
	waitText("Disk report")
	waitText("Scheduler")
	waitText("1 unread")
	shot("01_cron")
	scrollClickID("cron-sug-more")
	waitText("No new suggestions")
	settle()
	scrollClickID("cron-sug-clear")
	waitText("Cleared 0 accepted suggestions")
	scrollClickID("cron-new-btn")
	fill("cron-new-sched", "0 9 * * 1-5")
	waitText("Next: ")
	fill("cron-new-deliver", "nowhere:x")
	waitText("nowhere")
	shot("02_cron_new_problem")
	fill("cron-new-deliver", "notice")
	h.Advance(350 * time.Millisecond)
	h.WaitFor(func() bool { return !hasText("nowhere") }, 5*time.Second)
	if hasText("→ Notice") {
		t.Fatalf("cron-new-deliver must not mirror valid delivery target below the input")
	}
	h.Press("esc")
	h.Advance(100 * time.Millisecond)

	// Templates (inside + New schedule split menu)
	clickID(t, h, "cron-new-btn-more")
	clickText("From template...")
	waitText("Create a cron job from a template")
	shot("03_templates")
	bps, err := svcs.Cron.Blueprints(ctx, &cronv1.BlueprintsRequest{})
	must("blueprints", err)
	clickID(t, h, "cron-tpl-"+bps.GetBlueprints()[0].GetKey())
	fill("cron-tpl-name", "From template")
	shot("04_template_form")
	clickID(t, h, "cron-tpl-submit")
	h.WaitFor(func() bool { return !hasID("cron-tpl-form") }, 5*time.Second)
	settle()

	// Job details: overview, runs, full output in run details, outputs, notes, incidents
	scrollClickID("cron-detail-" + jobID)
	waitText("completed ·")
	shot("05_job_runs")
	clickID(t, h, "cron-tab-overview")
	waitText("disk.sh")
	shot("05b_job_overview")
	clickID(t, h, "cron-tab-runs")
	attempts, err := svcs.Runner.Attempts(ctx, &runnerv1.AttemptsRequest{Source: "cron", Origin: jobID, Kind: "run"})
	must("attempts", err)
	clickID(t, h, "cron-hist-"+attempts.GetAttempts()[0].GetId())
	waitText("Attempt 1")
	waitText("41% used")
	shot("06_run_details")
	clickID(t, h, "run-detail-done")
	h.Advance(100 * time.Millisecond)
	clickID(t, h, "cron-tab-outputs")
	clickID(t, h, "cron-out-0")
	waitText("41% used")
	shot("07_job_output")
	clickID(t, h, "cron-tab-notes")
	clickID(t, h, "cron-note-new")
	fill("cron-note-key", "threshold")
	fill("cron-note-value", "80%")
	clickID(t, h, "cron-note-save")
	waitText("threshold")
	clickID(t, h, "cron-note-edit-threshold")
	fill("cron-note-key", "limit")
	shot("08_job_note_edit")
	clickID(t, h, "cron-note-save")
	h.WaitFor(func() bool { return hasID("cron-note-rm-limit") }, 5*time.Second)
	waitText("Edit job")
	shot("09_job_notes")
	clickID(t, h, "cron-note-rm-limit")
	clickID(t, h, "cron-note-rm-confirm-confirm")
	waitText("No notes")
	clickID(t, h, "cron-job-done")
	scrollClickID("cron-detail-" + failID)
	waitText("Mail triage")
	waitText("failed ·")
	clickID(t, h, "cron-tab-incidents")
	waitText("Agent error")
	waitText("Acknowledge")
	if hasText("1 failed run, last") {
		t.Fatalf("incidents tab must not repeat single-incident failure summary above the incident row")
	}
	shot("10_job_incidents")
	compact("10_job_incidents")
	clickID(t, h, "cron-job-done")

	// Edit an existing job: the form opens with the job's values and saves under the same ID.
	scrollClickID("cron-detail-" + jobID)
	clickID(t, h, "cron-job-edit")
	h.WaitFor(func() bool { return hasID("cron-new-name") && hasText("Edit cron job") }, 5*time.Second)
	fill("cron-new-name", "Renamed job")
	fill("cron-new-sched", "every 3h")
	shot("10b_job_edit")
	clickID(t, h, "cron-new-submit")
	h.WaitFor(func() bool {
		list, err := svcs.Cron.List(ctx, &cronv1.ListRequest{})
		if err != nil {
			return false
		}
		for _, j := range list.GetJobs() {
			if j.GetId() == jobID {
				return j.GetName() == "Renamed job" && strings.Contains(j.GetSchedule()+j.GetMeaning(), "3")
			}
		}
		return false
	}, 8*time.Second)
	waitText("Renamed job")
	waitText("every 3 hours")
	compact("01_cron")

	// Inbox: inline on Schedules & loops — Details shows the full agent reply inline
	waitText("1 unread")
	shot("11_inbox")
	inbox, err := svcs.Cron.Inbox(ctx, &cronv1.InboxRequest{})
	must("inbox", err)
	inboxSess := inbox.GetItems()[0].GetSession()
	scrollClickID("inbox-run-" + inboxSess)
	waitText("Two meetings today, both before noon.")
	waitText("Attempt 1")
	shot("11_inbox_run")
	clickID(t, h, "run-detail-done")
	scrollClickID("inbox-open-" + inboxSess + "-more")
	clickText("Mark read")
	waitText("0 unread")
	compact("11_inbox")

	// Loops: dedicated Loops sub-view in Automations canvas.
	clickID(t, h, "auto-tab-loops")
	scrollClickID("beat-new-btn")
	clickID(t, h, "loop-new-sess")
	clickText("Deploy watch")
	fill("loop-new-every", "45m")
	fill("loop-new-prompt", "Check the deploy")
	shot("12_heartbeat_new")
	clickID(t, h, "loop-new-submit")
	h.WaitFor(func() bool { return !hasID("loop-new-modal") }, 5*time.Second)
	scrollClickID("loop-detail-" + sessID + "-heartbeat")
	waitText("Check the deploy")
	if hasID("loop-detail-save") {
		t.Fatalf("Save folders must stay hidden while writable folders are clean")
	}
	fill("loop-writable", scripts)
	h.WaitFor(func() bool { return hasID("loop-detail-save") }, 5*time.Second)
	shot("13_loop_details")
	clickID(t, h, "loop-detail-save")
	h.WaitFor(func() bool { return !hasID("loop-detail-save") && hasID("loop-detail-done") }, 5*time.Second)
	clickID(t, h, "loop-detail-done")
	h.WaitFor(func() bool { return !hasID("loop-detail-modal") }, 5*time.Second)
	shot("14_loops")
	compact("14_loops")

	// Webhooks: listener banner, create, test modal, details, edit, rotate
	clickID(t, h, "auto-tab-webhooks")
	waitText("Turn on listener")
	clickID(t, h, "hook-new-btn")
	fill("hook-new-name", "ci")
	clickID(t, h, "hook-new-submit")
	waitText("Copy URL")
	clickID(t, h, "hook-secret-done")
	waitText("not reachable")
	clickID(t, h, "hook-test-ci")
	waitText("Test webhook ci")
	clickID(t, h, "hook-test-submit")
	waitText("HTTP ")
	clickID(t, h, "hook-test-close")
	clickID(t, h, "hook-detail-ci")
	waitText("accepted")
	if hasText("HTTP 202") || hasText("generic") {
		t.Fatalf("webhook delivery row must not inline HTTP 202 or generic scheme")
	}
	shot("15_hook_details")
	clickID(t, h, "hook-rotate")
	shot("16_hook_rotate_confirm")
	clickID(t, h, "hook-rotate-confirm-confirm")
	waitText("Webhook secret")
	clickID(t, h, "hook-secret-done")
	shot("17_webhooks")
	compact("17_webhooks")

	// Unattended runs & deliveries (Activity -> Overview runs)
	clickID(t, h, "hdr-search")
	h.Type("runs")
	h.Press("enter")
	h.Advance(200 * time.Millisecond)
	shot("18_runs")
	compact("18_runs")
	waitText("Targets")
	waitText("Sending")
	if hasText("Target: ") {
		t.Fatalf("deliveries list must not duplicate raw Target: lines")
	}
	shot("19_deliveries")
	compact("19_deliveries")
	scrollClickID("dlv-subtab-targets")
	waitText("Delivery targets")
	fill("dlv-check-addr", "notice")
	waitText("→ Notice")
	scrollClickID("dlv-subtab-deliveries")
	waitText("Sending")
	scrollClickID("dlv-filter-waiting")
	queue, err := svcs.Runner.Deliveries(ctx, &runnerv1.DeliveriesRequest{States: []string{"waiting"}})
	must("deliveries", err)
	stuckID := queue.GetDeliveries()[0].GetId()
	h.WaitFor(func() bool { return hasID("dlv-drop-" + stuckID) }, 5*time.Second)
	shot("19_deliveries_waiting")
	scrollClickID("dlv-drop-" + stuckID)
	clickID(t, h, "dlv-drop-confirm-confirm")
	waitText("No waiting deliveries")
	settle()
	scrollClickID("dlv-filter-failed")
	h.WaitFor(func() bool { return hasID("dlv-resend-" + stuckID) }, 5*time.Second)
	shot("19_deliveries_failed")
	scrollClickID("dlv-run-" + stuckID)
	waitText("Attempt 1")
	shot("19_deliveries_run")
	clickID(t, h, "run-detail-done")
	h.Advance(200 * time.Millisecond)
	if !hasID("dlv-resend-" + stuckID) {
		t.Fatalf("the Failed filter must survive opening run details")
	}
	scrollClickID("dlv-resend-" + stuckID)
	clickID(t, h, "dlv-resend-confirm-confirm")
	waitText("No failed deliveries")

	// Batches: Automations -> Batches sub-view
	clickID(t, h, "hdr-search")
	h.Type("Batches")
	h.Press("enter")
	h.Advance(150 * time.Millisecond)
	clickID(t, h, "batch-new-btn")
	clickID(t, h, "batch-form-tab-execution")
	waitText("Default (4)")
	clickID(t, h, "batch-form-tab-dataset")
	fill("batch-new-ds", dataset)
	fill("batch-new-name", "primes")
	shot("20_batch_new")
	clickID(t, h, "batch-new-submit")
	h.WaitFor(func() bool { return !hasID("batch-new-modal") }, 5*time.Second)
	clickID(t, h, "job-open-batches-primes")
	waitText("Output folder")
	shot("21_batch_summary")
	clickID(t, h, "batch-tab-rows")
	waitText("Row 1")
	for range 200 {
		got, err := svcs.Batch.Get(ctx, &batchv1.GetRequest{Name: "primes"})
		must("batch", err)
		if got.GetBatch().GetState() != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	waitText("discarded ·")
	if hasID("batch-detail-stop") {
		t.Fatalf("finished batch must not show stale Stop button on Rows tab")
	}
	shot("22_batch_rows")
	clickID(t, h, "batch-row-0")
	waitText("Attempt 1")
	clickID(t, h, "run-detail-done")
	clickID(t, h, "batch-tab-summary")
	waitText("API calls")
	waitText("Open trajectories")
	if !hasID("batch-copy-traj") {
		t.Fatalf("batch summary must show Copy path button for trajectories")
	}
	shot("22_batch_done")
	clickID(t, h, "batch-tab-log")
	if !hasID("batch-log-copy") {
		t.Fatalf("batch log tab must show Copy log button")
	}
	shot("23_batch_log")
	clickID(t, h, "batch-detail-done")
	shot("24_batches")
	compact("24_batches")
}

func TestQAAutomationOpenChat(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()
	name, sched, prompt, deliver := "Morning briefing", "0 9 * * 1-5", "Summarize my calendar", "inbox"
	model := httptest.NewServer(http.HandlerFunc(standInModel))
	defer model.Close()
	added, err := svcs.Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "standin", BaseUrl: model.URL + "/v1"})
	if err != nil {
		t.Fatalf("add provider: %v", err)
	}
	if _, err := svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: added.GetProvider().GetName(), Model: "standin-1"}); err != nil {
		t.Fatalf("set model: %v", err)
	}
	job, err := svcs.Cron.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: &name, Schedule: &sched, Prompt: &prompt, Deliver: &deliver}})
	if err != nil {
		t.Fatalf("save job: %v", err)
	}
	if _, err := svcs.Cron.Run(ctx, &cronv1.RunRequest{Id: job.GetJob().GetId(), Wait: true}); err != nil {
		t.Fatalf("run job: %v", err)
	}
	inbox, err := svcs.Cron.Inbox(ctx, &cronv1.InboxRequest{})
	if err != nil || len(inbox.GetItems()) != 1 {
		t.Fatalf("inbox: %v %v", inbox, err)
	}
	sess := inbox.GetItems()[0].GetSession()

	var went nav.Route
	h := utility.Render(t, views.AutomationView(views.AutomationViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "inbox",
		OnNavigate: func(r nav.Route) { went = r },
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark}})
	clickID(t, h, "inbox-open-"+sess)
	if went.View != nav.ViewConversations || runtime.ActiveSessionID() != sess {
		t.Fatalf("Open chat went to %q with session %q, want %q", went.View, runtime.ActiveSessionID(), sess)
	}
}
