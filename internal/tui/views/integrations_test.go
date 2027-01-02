package views

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	teamspipelinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func intgIsolateEnv(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	t.Setenv("HOME", home)
	t.Setenv("ICEBATH_HOME", filepath.Join(base, "icebath"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "xdg-data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "xdg-cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "xdg-state"))
	t.Setenv("GIT_CEILING_DIRECTORIES", base)
	t.Setenv("BROWSER", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "")
	return filepath.Join(base, "profile")
}

func TestIntgPairCodeRoundTrip(t *testing.T) {
	want := intgPairInvite{
		Address: "https://peer.example:8443",
		Profile: "work",
		Key:     "sk-secret-key",
	}
	code := intgEncodePairCode(want)
	if code == "" {
		t.Fatal("intgEncodePairCode returned empty string")
	}
	got, ok := intgDecodePairCode(code)
	if !ok {
		t.Fatalf("intgDecodePairCode(%q) failed", code)
	}
	if got != want {
		t.Fatalf("round trip mismatch: got %+v, want %+v", got, want)
	}

	for _, bad := range []string{"", "not-a-code", "icebath-pair:!!!", "icebath-pair:W10"} {
		if _, ok := intgDecodePairCode(bad); ok {
			t.Errorf("intgDecodePairCode(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestIntgFormatMillis(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{-500, "0:00"},
		{0, "0:00"},
		{5000, "0:05"},
		{65000, "1:05"},
		{3661000, "61:01"},
	}
	for _, tc := range cases {
		if got := intgFormatMillis(tc.ms); got != tc.want {
			t.Errorf("intgFormatMillis(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}

func TestIntgCleanProviderDesc(t *testing.T) {
	if got := cleanProviderDesc("Fast cloud image generator, requires an API key."); got != "Fast cloud image generator" {
		t.Errorf("cleanProviderDesc = %q", got)
	}
	if got := cleanProviderDesc("Runs locally with zero setup."); got != "Runs locally with zero setup." {
		t.Errorf("cleanProviderDesc altered clean string: %q", got)
	}
}

func TestIntgUXHelpers(t *testing.T) {
	if got := intgTitleWord("off"); got != "Off" {
		t.Errorf("intgTitleWord(off) = %q", got)
	}
	if got := intgTitleWord("track"); got != "Track" {
		t.Errorf("intgTitleWord(track) = %q", got)
	}
	msg := intgCleanNemoMsg("NeMo Relay is disabled for this profile. Enable it with /nemorelay on.")
	if strings.Contains(msg, "/nemorelay") || !strings.Contains(msg, "Turn on NeMo Relay to activate plugins.") {
		t.Errorf("intgCleanNemoMsg = %q", msg)
	}
}

func TestIntgNemoStatusDeduplicatesOff(t *testing.T) {
	profileDir := intgIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, profileDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	st := &nemorelayv1.Standing{
		Headline:      "Off",
		PhaseSaid:     "Off",
		InstalledSaid: "Not installed, installs when NeMo Relay is turned on",
	}
	harnessComp := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		nodes := intgNemoDetailCards(th, IntegrationsViewProps{Runtime: runtime}, st, nil, nil)
		return component.Col(component.Props{Width: style.Full}, nodes...)
	})
	h := utility.Render(t, harnessComp(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 100, H: 20}, Theme: theme.Dark},
	})
	h.Advance(50 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Runtime"})) == 0 {
		t.Error("expected Runtime row title when Headline duplicates PhaseSaid")
	}
	if len(h.Find(utility.Query{Text: "Off  Off"})) > 0 {
		t.Error("found duplicate 'Off  Off' in NeMo Relay status")
	}
}

type stubTeamsPipeline struct {
	teamspipelinev1connect.TeamsPipelineServiceClient
	mu      sync.Mutex
	jobReqs []*teamspipelinev1.JobRequest
	runReqs []*teamspipelinev1.RunRequest
}

func (s *stubTeamsPipeline) Job(_ context.Context, req *teamspipelinev1.JobRequest) (*teamspipelinev1.JobResponse, error) {
	s.mu.Lock()
	s.jobReqs = append(s.jobReqs, req)
	s.mu.Unlock()
	return &teamspipelinev1.JobResponse{
		Job: &teamspipelinev1.Job{
			Id:           req.GetId(),
			Title:        "Weekly Architecture Sync",
			Status:       "completed",
			Strategy:     "transcript_first",
			Tries:        2,
			JoinUrl:      "https://teams.microsoft.com/l/meetup-join/demo",
			Participants: []string{"Alice", "Bob"},
			Delivered:    []string{"telegram:42: sent"},
			Summary:      "Agreed to ship the new TUI fixes on Friday.",
			Start:        timestamppb.Now(),
		},
	}, nil
}

func (s *stubTeamsPipeline) Run(_ context.Context, req *teamspipelinev1.RunRequest) (*teamspipelinev1.JobResponse, error) {
	s.mu.Lock()
	s.runReqs = append(s.runReqs, req)
	s.mu.Unlock()
	return &teamspipelinev1.JobResponse{
		Said: "Re-ran job " + req.GetId(),
		Job: &teamspipelinev1.Job{
			Id:      req.GetId(),
			Title:   "Weekly Architecture Sync",
			Status:  "completed",
			Summary: "Agreed to ship the new TUI fixes on Friday.",
		},
	}, nil
}

func TestIntgTeamsJobDialogCallsJobAndForceRun(t *testing.T) {
	profileDir := intgIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, profileDir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	stub := &stubTeamsPipeline{}
	runtime.Services().TeamsPipeline = stub

	var notices []string
	var mu sync.Mutex
	onNotice := func(s string) {
		mu.Lock()
		notices = append(notices, s)
		mu.Unlock()
	}

	h := utility.Render(t, func() element.Node {
		return intgTeamsJobDialog(intgTeamsJobProps{
			Runtime:  runtime,
			JobID:    "job-42",
			OnNotice: onNotice,
			OnClose:  func() {},
		})
	}(), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 120, H: 40},
			Theme: theme.Dark,
		},
	})
	deadline := time.Now().Add(10 * time.Second)
	for len(h.Find(utility.Query{Text: "Weekly Architecture Sync"})) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for Teams job details to load")
		}
		time.Sleep(20 * time.Millisecond)
		h.Advance(20 * time.Millisecond)
	}
	for _, want := range []string{"Alice, Bob", "telegram:42: sent", "Agreed to ship the new TUI fixes on Friday.", "2 attempts"} {
		if len(h.Find(utility.Query{Text: want})) == 0 {
			t.Errorf("expected Teams job dialog to render %q", want)
		}
	}

	h.Click(h.Get(utility.Query{ID: "teams-job-force"}))
	h.Advance(60 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "teams-job-force-confirm-confirm"}))
	deadline = time.Now().Add(10 * time.Second)
	for {
		stub.mu.Lock()
		n := len(stub.runReqs)
		stub.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for TeamsPipelineService.Run(force=true)")
		}
		time.Sleep(20 * time.Millisecond)
		h.Advance(20 * time.Millisecond)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.jobReqs) == 0 || stub.jobReqs[0].GetId() != "job-42" {
		t.Fatalf("Job requests = %+v", stub.jobReqs)
	}
	if !stub.runReqs[0].GetForce() || stub.runReqs[0].GetRequestId() == "" {
		t.Fatalf("Run request = %+v (want Force=true and non-empty RequestId)", stub.runReqs[0])
	}
}
