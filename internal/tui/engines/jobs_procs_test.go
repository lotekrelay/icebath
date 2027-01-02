package engines

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func isolateTestEnv(t *testing.T) {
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

type stubRunner struct {
	runnerv1connect.RunnerServiceClient
	mu      sync.Mutex
	removed *runnerv1.RemoveJobRequest
	stopped *runnerv1.StopJobRequest
}

func (s *stubRunner) StopJob(_ context.Context, r *runnerv1.StopJobRequest) (*runnerv1.StopJobResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = r
	return &runnerv1.StopJobResponse{Done: "Stopped cleanly"}, nil
}

func (s *stubRunner) RemoveJob(_ context.Context, r *runnerv1.RemoveJobRequest) (*runnerv1.RemoveJobResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = r
	return &runnerv1.RemoveJobResponse{Done: "Removed job cleanly"}, nil
}

func (s *stubRunner) Jobs(_ context.Context, _ *runnerv1.JobsRequest) (*runnerv1.JobsResponse, error) {
	return &runnerv1.JobsResponse{}, nil
}

func (s *stubRunner) Services(_ context.Context, _ *runnerv1.ServicesRequest) (*runnerv1.ServicesResponse, error) {
	return &runnerv1.ServicesResponse{}, nil
}

func TestJobsPanelOpenRowActionsFactsPercentAndConfirm(t *testing.T) {
	isolateTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	stub := &stubRunner{}
	runtime.Services().Runner = stub

	jobs := []*runnerv1.Job{
		{
			Id: "j1", Owner: "batch", OwnerTitle: "Batches", Title: "Nightly eval", State: "running",
			Started: timestamppb.Now(),
			Done:    45, Total: 100, Unit: "percent",
			Facts: []*runnerv1.Fact{
				{Key: "model", Title: "Model", Value: "gpt-5"},
				{Key: "failed", Title: "Failed", Value: "0"},
				{Key: "dir", Title: "Folder", Value: "/tmp/out"},
			},
			Stoppable: true, Removable: true,
		},
		{
			Id: "j2", Owner: "batch", OwnerTitle: "Batches", Title: "Finished eval", State: "done",
			Phase: "Done",
		},
	}

	var openedID, noticeMsg string
	customClicked := false
	harnessComp := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		pending, setPending := state.UseState[*runnerv1.Job](c, nil)
		return component.Box(component.Props{Width: style.Full, Height: style.Full},
			renderJobsPanel(th, JobsPanelProps{
				Runtime:     runtime,
				FilterOwner: "batch",
				Title:       "Batches",
				OnNotice:    func(m string) { noticeMsg = m },
				OnOpen:      func(j *runnerv1.Job) { openedID = j.GetId() },
				RowActions: func(j *runnerv1.Job) []element.Node {
					if j.GetId() != "j1" {
						return nil
					}
					return []element.Node{kit.SecondaryBtn("custom-j1", "Inspect", style.ToneAuto, func() { customClicked = true })}
				},
			}, jobsSnapshot{Loaded: true, Jobs: jobs}, pending, setPending),
		)
	})
	h := utility.Render(t, harnessComp(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 130, H: 36}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	if len(h.Find(utility.Query{Text: "2 batches"})) == 0 {
		t.Fatal("batch panel subtitle should show '2 batches', not bare count")
	}
	if len(h.Find(utility.Query{Text: "45%"})) == 0 {
		t.Fatal("unit==percent should format as 45%")
	}
	if len(h.Find(utility.Query{Text: "45 / 100 percent"})) > 0 {
		t.Fatal("unit==percent should not render raw '45 / 100 percent'")
	}
	if len(h.Find(utility.Query{Text: "Model: gpt-5"})) > 0 {
		t.Fatal("batch list card with OnOpen should suppress raw Job.Facts wall")
	}
	if len(h.Find(utility.Query{Text: "done · Done"})) > 0 {
		t.Fatal("redundant 'done · Done' should be collapsed")
	}

	h.Click(h.Get(utility.Query{ID: "job-open-batch-j1"}))
	h.Click(h.Get(utility.Query{ID: "custom-j1"}))
	if openedID != "j1" || !customClicked {
		t.Fatalf("OnOpen=%q customClicked=%v", openedID, customClicked)
	}

	// Removing a running job with empty Deletes still opens confirmation dialog.
	h.Click(h.Get(utility.Query{ID: "job-rm-batch-j1"}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "job-remove-confirm-confirm"})) > 0 }, 3*time.Second)
	h.Click(h.Get(utility.Query{ID: "job-remove-confirm-confirm"}))
	h.WaitFor(func() bool { return noticeMsg == "Removed job cleanly" }, 3*time.Second)
	stub.mu.Lock()
	rem := stub.removed
	stub.mu.Unlock()
	if rem == nil || rem.GetRequestId() == "" || rem.GetOwner() != "batch" || rem.GetId() != "j1" {
		t.Fatalf("RemoveJob request unexpected: %+v", rem)
	}

	// Generic non-batch jobs without OnOpen render concise filtered facts (<=2, no zeros/paths, singular units) and '1 job' subtitle.
	genericJobs := []*runnerv1.Job{{
		Id: "g1", Owner: "index", OwnerTitle: "Index", Title: "Rebuild search index", State: "running",
		Facts: []*runnerv1.Fact{
			{Key: "failed", Title: "Failed", Value: "0"},
			{Key: "dir", Title: "Output folder", Value: "/tmp/index"},
			{Key: "chunks", Title: "Sub-batches", Value: "1", Unit: "sub-batches"},
			{Key: "model", Title: "Model", Value: "embed-v3"},
			{Key: "extra", Title: "Extra", Value: "ignored"},
		},
	}}
	genericComp := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		pending, setPending := state.UseState[*runnerv1.Job](c, nil)
		return component.Box(component.Props{Width: style.Full, Height: style.Full},
			renderJobsPanel(th, JobsPanelProps{Runtime: runtime, Title: "Background jobs"}, jobsSnapshot{Loaded: true, Jobs: genericJobs}, pending, setPending),
		)
	})
	hg := utility.Render(t, genericComp(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 130, H: 24}, Theme: theme.Dark},
	})
	hg.Advance(60 * time.Millisecond)
	if len(hg.Find(utility.Query{Text: "1 job"})) == 0 {
		t.Fatal("generic jobs panel subtitle should show '1 job'")
	}
	if len(hg.Find(utility.Query{Text: "Sub-batches: 1 sub-batch · Model: embed-v3"})) == 0 {
		t.Fatal("generic jobs panel should filter zeros/paths, singularize units, and cap at 2 facts")
	}
	if len(hg.Find(utility.Query{Text: "Failed: 0"})) > 0 || len(hg.Find(utility.Query{Text: "/tmp/index"})) > 0 || len(hg.Find(utility.Query{Text: "Extra:"})) > 0 {
		t.Fatal("generic jobs panel leaked zero, path, or overflow fact")
	}
}

func TestWidgetErrorParsingAndTitle(t *testing.T) {
	if got := widgetDisplayTitle(&extensionsv1.Widget{Key: "weather"}); got != "Weather" {
		t.Fatalf("widgetDisplayTitle(weather) = %q, want Weather", got)
	}
	if got := widgetDisplayTitle(&extensionsv1.Widget{Key: "my_custom-panel"}); got != "My custom panel" {
		t.Fatalf("widgetDisplayTitle = %q, want My custom panel", got)
	}

	view := &protocolv1.WidgetView{
		Lines: []*protocolv1.WidgetLine{{
			Spans: []*protocolv1.Span{{
				Text: "▲ pass a place like /weather Paris, or set one with /settings widgets.weather.place",
				Role: protocolv1.Role_ROLE_WARN,
			}},
		}},
	}
	rawErr := widgetViewErrorText(view)
	if rawErr == "" {
		t.Fatal("expected widgetViewErrorText to detect /settings hint line")
	}
	msg, needsSet, key := parseWidgetError(rawErr, "weather")
	if !needsSet || key != "widgets.weather.place" {
		t.Fatalf("parseWidgetError = (%q, %v, %q), want needsSetting=true key=widgets.weather.place", msg, needsSet, key)
	}
	if strings.Contains(msg, "/settings") {
		t.Fatalf("parseWidgetError leaked raw /settings command: %q", msg)
	}
	if strings.HasSuffix(key, ".enabled") {
		t.Fatalf("non-boolean setting key %q should not be treated as .enabled", key)
	}

	enMsg, enNeeds, enKey := parseWidgetError("weather widget disabled. Enable with /settings widgets.weather.enabled true", "weather")
	if !enNeeds || enKey != "widgets.weather.enabled" || strings.Contains(enMsg, "/settings") {
		t.Fatalf("parseWidgetError(enabled) = (%q, %v, %q)", enMsg, enNeeds, enKey)
	}

	normalView := &protocolv1.WidgetView{
		Lines: []*protocolv1.WidgetLine{
			{Spans: []*protocolv1.Span{{Text: "Paris 18C"}}},
			{Spans: []*protocolv1.Span{{Text: "Clear sky"}}},
			{Spans: []*protocolv1.Span{{Text: "Humidity 52%"}}},
		},
	}
	if got := widgetViewErrorText(normalView); got != "" {
		t.Fatalf("normal 3-line view misclassified as error: %q", got)
	}
}

func TestRunningProcessSessionIDs(t *testing.T) {
	got := runningProcessSessionIDs([]*terminalv1.Process{
		{Id: "p1", SessionId: "sess-a", Status: "running"},
		{Id: "p2", SessionId: "sess-a", Status: "running"},
		{Id: "p3", SessionId: "sess-b", Status: "running"},
		{Id: "p4", SessionId: "", Status: "running"},
		{Id: "p5", SessionId: "sess-done", Status: "exited"},
	})
	want := []string{"sess-a", "sess-b", ""}
	if !slices.Equal(got, want) {
		t.Fatalf("runningProcessSessionIDs = %v, want %v", got, want)
	}

	empty := runningProcessSessionIDs(nil)
	if !slices.Equal(empty, []string{""}) {
		t.Fatalf("runningProcessSessionIDs(nil) = %v, want [\"\"]", empty)
	}
}
