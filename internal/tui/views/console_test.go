package views

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	monitoringv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestConMonitoringSummaries(t *testing.T) {
	// Never report fake success when signals fail or are skipped.
	failMsg := conFormatTestSummary("OTLP", []*monitoringv1.Tried{
		{Signal: "traces", Went: false, Said: "connection refused"},
	})
	if !strings.Contains(failMsg, "failed") || !strings.Contains(failMsg, "connection refused") {
		t.Errorf("conFormatTestSummary fail = %q", failMsg)
	}

	skipMsg := conFormatTestSummary("OTLP", []*monitoringv1.Tried{
		{Signal: "metrics", Skipped: true, Said: "disabled"},
	})
	if !strings.Contains(skipMsg, "skipped") {
		t.Errorf("conFormatTestSummary skip = %q", skipMsg)
	}

	partialMsg := conFormatTestSummary("OTLP", []*monitoringv1.Tried{
		{Signal: "traces", Went: true},
		{Signal: "logs", Went: false, Said: "timeout"},
	})
	if !strings.Contains(partialMsg, "1 passed, 1 failed") {
		t.Errorf("conFormatTestSummary partial = %q", partialMsg)
	}

	okMsg := conFormatTestSummary("OTLP", []*monitoringv1.Tried{
		{Signal: "traces", Went: true},
	})
	if !strings.Contains(okMsg, "1 signal sent") {
		t.Errorf("conFormatTestSummary ok = %q", okMsg)
	}

	flushFail := conFormatFlushSummary("Langfuse", []*monitoringv1.Flushed{
		{Export: "langfuse", Went: false, Said: "503 unavailable"},
	})
	if !strings.Contains(flushFail, "503 unavailable") {
		t.Errorf("conFormatFlushSummary fail = %q", flushFail)
	}
}

func TestConHistogramAndLabels(t *testing.T) {
	m := &monitoringv1.Measure{Kind: "histogram", Unit: "seconds"}
	pt := &monitoringv1.Point{
		Buckets: []uint64{1, 0, 2},
		Bounds:  []float64{0.1, 1.0},
		Sum:     3.0,
	}
	if got := metricPoint(m, pt); !strings.Contains(got, "3 samples") {
		t.Errorf("metricPoint = %q", got)
	}
	if got := metricPoint(m, &monitoringv1.Point{Buckets: []uint64{1}, Sum: 0.5}); !strings.Contains(got, "1 sample ·") {
		t.Errorf("singular metricPoint = %q", got)
	}
	bk := conHistogramBuckets(m, pt)
	if !strings.Contains(bk, "≤0.1s:1") || !strings.Contains(bk, "+Inf:2") {
		t.Errorf("conHistogramBuckets = %q", bk)
	}
	lbls := metricLabels([]*monitoringv1.Label{
		{Name: "profile", Value: "work", Sent: "p_9a8b"},
		{Name: "env", Value: "prod", Sent: "prod"},
	})
	if !strings.Contains(lbls, "profile=work (sent p_9a8b)") || strings.Contains(lbls, "env=prod (sent") {
		t.Errorf("metricLabels = %q", lbls)
	}
	evLbls := conEventLabels([]*monitoringv1.Label{
		{Name: "profile", Value: "work", Sent: "p_9a8b"},
		{Name: "env", Value: "prod", Sent: "prod"},
	})
	if strings.Contains(evLbls, "sent") || evLbls != "profile=work env=prod" {
		t.Errorf("conEventLabels = %q, want %q", evLbls, "profile=work env=prod")
	}
}

func TestConUXHelpers(t *testing.T) {
	fileChoices := []component.Choice[string]{
		{Item: component.Item{Label: "icebath"}, Value: "icebath"},
		{Item: component.Item{Label: "extension-lifecycle-mgr"}, Value: "extension-lifecycle-mgr"},
	}
	if got := conActiveSelectWidth(fileChoices, "icebath", 10, 24); got != 13 {
		t.Errorf("conActiveSelectWidth(icebath) = %d, want 13", got)
	}
	if got := conActiveSelectWidth([]component.Choice[string]{
		{Item: component.Item{Label: "All"}, Value: ""},
		{Item: component.Item{Label: "runner"}, Value: "runner"},
	}, "", 9, 24); got != 9 {
		t.Errorf("conActiveSelectWidth(All) = %d, want 9", got)
	}
	w := conSelectWidth([]component.Choice[string]{
		{Item: component.Item{Label: "All"}, Value: ""},
		{Item: component.Item{Label: "runner"}, Value: "runner"},
	}, 9, 34)
	if w < 9 {
		t.Errorf("conSelectWidth All = %d, want >= 9", w)
	}
	longW := conSelectWidth([]component.Choice[string]{
		{Item: component.Item{Label: "All"}, Value: ""},
		{Item: component.Item{Label: "extension-lifecycle-mgr"}, Value: "extension-lifecycle-mgr"},
	}, 9, 34)
	if longW <= w || longW > 34 {
		t.Errorf("conSelectWidth long = %d, want in (%d, 34]", longW, w)
	}
	if got := conHumanizeKey("identity"); got != "Identity" {
		t.Errorf("conHumanizeKey(identity) = %q", got)
	}
	if got := conHumanizeKey("mcp_tools"); got != "MCP tools" {
		t.Errorf("conHumanizeKey(mcp_tools) = %q", got)
	}
	cleaned := conCleanMonitoringHint("Telemetry export is off. Enable it in /settings monitoring to send to a collector.", true)
	if strings.Contains(cleaned, "/settings") {
		t.Errorf("conCleanMonitoringHint left CLI slash command: %q", cleaned)
	}
}

func TestConCleanupAndTrajectoryHelpers(t *testing.T) {
	if got := conCleanupCategoryLabel("chrome-profile"); got != "Chrome profile" {
		t.Errorf("category label = %q", got)
	}
	if got := conCleanupCategoryLabel("cron-output"); got != "Cron output" {
		t.Errorf("category label = %q", got)
	}
	if got := conCleanupCategoryLabel("temp"); got != "Temporary" {
		t.Errorf("category label = %q", got)
	}
	if got := conFormatCleanupRun(&diskcleanupv1.RunResponse{
		Run: &diskcleanupv1.Run{Deleted: 1, Freed: 2048, Errors: []string{"/tmp/locked: permission denied"}},
	}); !strings.Contains(got, "1 path") || !strings.Contains(got, "permission denied") {
		t.Errorf("conFormatCleanupRun = %q", got)
	}
	if got := conTrajectoryKindLabel("turns"); got != "conversations" {
		t.Errorf("trajectory kind = %q", got)
	}
	if got := conTrajectoryKindLabel("failed"); got != "failed replies" {
		t.Errorf("trajectory kind = %q", got)
	}
}

func TestConLogFilters(t *testing.T) {
	if !conLogMatchesLevel("info", "WARN") || !conLogMatchesLevel("info", "ERROR") || !conLogMatchesLevel("info", "PANIC") {
		t.Error("info level must include warn, error, and panic")
	}
	if conLogMatchesLevel("info", "DEBUG") || conLogMatchesLevel("info", "TRACE") {
		t.Error("info level must exclude debug and trace")
	}
	if !conLogMatchesLevel("error", "PANIC") || !conLogMatchesLevel("warn", "PANIC") {
		t.Error("warn/error filters must include PANIC")
	}
	rec := &logsv1.Record{
		Session: "sess-abc123",
		Caller:  "gateway/router.go:42",
		Fields:  []*logsv1.Field{{Name: "request_id", Value: "req-999"}},
	}
	if !conLogMatchesQuery(rec, "INFO", "gateway", "handled message", "req-999") {
		t.Error("log query should match structured fields")
	}
	if !conLogMatchesQuery(rec, "INFO", "gateway", "handled message", "sess-abc123") {
		t.Error("log query should match session ID")
	}
}

func TestConStatusHelpers(t *testing.T) {
	if got := conFormatStatusValue("Device bridge", "ask"); got != "Ask" {
		t.Errorf("Device bridge ask = %q, want Ask", got)
	}
	var sb strings.Builder
	conFormatStatusRows(&sb, []*statusv1.Row{
		{
			Label: "Device bridge",
			Value: "ask",
			Notes: []string{"prompts before running commands"},
			Rows:  []*statusv1.Row{{Label: "Nested", Value: "nested-val"}},
		},
	}, 0)
	out := sb.String()
	if !strings.Contains(out, "- Device bridge: Ask") || !strings.Contains(out, "  - Nested: nested-val") {
		t.Errorf("conFormatStatusRows output = %q", out)
	}

	// Nil MemoryStall with non-nil IoStall must not print fake 0.0% memory stall.
	rows := healthRows(&statusv1.HealthResponse{
		State: "running",
		Memory: &statusv1.MemoryHealth{
			Pressure: "ok",
			IoStall:  &statusv1.PressureStall{SomeAvg10: 1.5, SomeAvg60: 2.3, FullAvg60: 0.4},
		},
		Platforms: []*statusv1.PlatformHealth{
			{Key: "telegram", State: "retrying", ErrorCode: "rate_limited", RetryingSince: timestamppb.Now()},
		},
		Report: &statusv1.ReportDelivery{Enabled: true, Sender: true, Outcome: "stored", StatusCode: 200, Seq: 7},
	})
	joined := ""
	for _, r := range rows {
		joined += r.GetLabel() + ": " + r.GetValue() + "\n"
	}
	if strings.Contains(joined, "memory 0.0%") {
		t.Errorf("healthRows printed fake memory 0.0%% stall:\n%s", joined)
	}
	if !strings.Contains(joined, "disk 2.3%") || !strings.Contains(joined, "rate_limited") || !strings.Contains(joined, "HTTP 200") || !strings.Contains(joined, "seq 7") {
		t.Errorf("healthRows missing expected detail:\n%s", joined)
	}
}

func TestConDiffFiles(t *testing.T) {
	patch := "diff --git a/notes.txt b/notes.txt\n--- a/notes.txt\n+++ b/notes.txt\n@@ -1 +1 @@\n-a\n+b\ndiff --git a/src/app.go b/src/app.go\n+++ b/src/app.go\n"
	files := conDiffFiles(patch)
	if len(files) != 2 || files[0] != "notes.txt" || files[1] != "src/app.go" {
		t.Fatalf("conDiffFiles = %v", files)
	}
}

type stubTrajectories struct {
	trajectoriesv1connect.TrajectoriesServiceClient
	mu      sync.Mutex
	jobReqs []*trajectoriesv1.JobRequest
}

func (s *stubTrajectories) Job(_ context.Context, req *trajectoriesv1.JobRequest) (*trajectoriesv1.JobResponse, error) {
	s.mu.Lock()
	s.jobReqs = append(s.jobReqs, req)
	s.mu.Unlock()
	return &trajectoriesv1.JobResponse{
		Job: &trajectoriesv1.Job{
			Id:          req.GetId(),
			State:       "done",
			Total:       10,
			Done:        10,
			Compressed:  8,
			Skipped:     1,
			Failed:      1,
			Timeouts:    0,
			Summaries:   8,
			Output:      "/tmp/out/compressed.jsonl",
			MetricsFile: "/tmp/out/compression_metrics.json",
			Metrics: &trajectoriesv1.Metrics{
				TokensBefore:    120000,
				TokensAfter:     40000,
				TokensSaved:     80000,
				Ratio:           3.0,
				TurnsBefore:     50,
				TurnsAfter:      20,
				TurnsRemoved:    30,
				OverLimit:       1,
				SuccessRate:     0.9,
				DurationSeconds: 12.4,
			},
		},
	}, nil
}

func TestConTrajectoryJobDialogCallsJobRPC(t *testing.T) {
	profileDir := intgIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, profileDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	stub := &stubTrajectories{}
	runtime.Services().Trajectories = stub

	h := utility.Render(t, conTrajectoryJobDialog(conTrajectoryJobProps{
		Runtime:  runtime,
		JobID:    "traj-job-7",
		OnClose:  func() {},
		OnNotice: func(string) {},
	}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 120, H: 40},
			Theme: theme.Dark,
		},
	})
	deadline := time.Now().Add(10 * time.Second)
	for len(h.Find(utility.Query{Text: "Compression metrics"})) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for TrajectoriesService.Job metrics to render")
		}
		time.Sleep(20 * time.Millisecond)
		h.Advance(20 * time.Millisecond)
	}
	for _, want := range []string{"8 compressed", "80.0k", "compression_metrics.json", "1 over limit"} {
		if len(h.Find(utility.Query{Text: want})) == 0 {
			t.Errorf("expected trajectory job dialog to render %q", want)
		}
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.jobReqs) == 0 || stub.jobReqs[0].GetId() != "traj-job-7" {
		t.Fatalf("Trajectories.Job requests = %+v", stub.jobReqs)
	}
}
