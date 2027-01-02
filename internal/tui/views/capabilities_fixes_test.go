package views

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1/curatorv1connect"
	designv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1/designv1connect"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func capTestIsolateEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("ICEBATH_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	t.Setenv("BROWSER", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("no_proxy", "")
	return dir
}

func TestCapHookChangeNotice(t *testing.T) {
	msg := capHookChangeNotice(&hooksv1.ChangeResponse{
		Said:    "Allowed hook.",
		Unsaved: true,
		Runs:    true,
	})
	if !strings.Contains(msg, "Allowed hook.") || !strings.Contains(msg, "memory only") || !strings.Contains(msg, "automatic approval") {
		t.Fatalf("unexpected change notice: %q", msg)
	}
}

func TestCapDesignEngineSource(t *testing.T) {
	if got := capDesignEngineSource("managed"); got != "managed by icebath" {
		t.Fatalf("got %q, want managed by icebath", got)
	}
	if got := capDesignEngineSource("path"); got != "system PATH" {
		t.Fatalf("got %q, want system PATH", got)
	}
}

func TestCapCuratorSkillMeta(t *testing.T) {
	sk := &curatorv1.Skill{
		State:      "active",
		Provenance: "agent",
		Uses:       3,
		Views:      2,
		Patches:    1,
		LastActive: timestamppb.Now(),
		Pinned:     true,
		Locked:     true,
		Needed:     true,
	}
	got := curatorSkillMeta(sk)
	for _, want := range []string{"active", "agent", "3 uses", "2 views", "1 patch", "active just now", "pinned", "locked", "in use"} {
		if !strings.Contains(got, want) {
			t.Fatalf("meta %q missing %q", got, want)
		}
	}
}

type capStubDesignClient struct {
	designv1connect.DesignServiceClient
}

func (s *capStubDesignClient) Status(context.Context, *designv1.StatusRequest) (*designv1.StatusResponse, error) {
	return &designv1.StatusResponse{
		Folder:         "/tmp/design-packs",
		Checks:         true,
		LintEverywhere: true,
		Node:           "/usr/bin/node",
		Overrides:      []string{"ICEBATH_DESIGN_ENGINE"},
		Engine:         &designv1.Engine{Program: "", Pinned: "1.2.3", Error: "impeccable not found"},
		Tallies: []*designv1.Tally{
			{Check: "impeccable_edit", Outcome: "clean", Count: 4, Said: "4 clean edits"},
		},
		Packs: []*designv1.Pack{
			{Name: "egm", Title: "Editorial Grid", About: "Design tokens pack", Version: "1.0.0", Author: "Nick", License: "MIT", On: true, Skills: []string{"layout", "type"}, Setting: "skills.design.egm"},
		},
	}, nil
}

type capStubPackagesHandler struct {
	packagesv1connect.UnimplementedPackageServiceHandler
	mu     sync.Mutex
	names  []string
	events []*packagesv1.Event
}

func (s *capStubPackagesHandler) Install(_ context.Context, r *packagesv1.InstallRequest, stream packagesv1connect.PackageServiceInstallServerStream) error {
	s.mu.Lock()
	s.names = append(s.names, r.GetNames()...)
	s.mu.Unlock()
	for _, ev := range s.events {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

type capStubCuratorHandler struct {
	curatorv1connect.UnimplementedCuratorServiceHandler
	mu         sync.Mutex
	undoCalled bool
}

func (s *capStubCuratorHandler) State(context.Context, *curatorv1.StateRequest) (*curatorv1.StateResponse, error) {
	now := timestamppb.Now()
	return &curatorv1.StateResponse{
		Enabled:      true,
		Consolidate:  true,
		Runs:         1,
		ArchiveAfter: 30,
		LastRun:      now,
		LockHold:     &curatorv1.LockHold{Enforced: true, Text: "Protected by OS permissions"},
		History: []*curatorv1.Run{
			{
				Id:       "run-1",
				Started:  now,
				Ended:    now,
				Snapshot: "snap-1",
				Summary:  "Archived 1 stale skill",
				Archived: []string{"old-helper"},
			},
		},
	}, nil
}

func (s *capStubCuratorHandler) Run(_ context.Context, _ *curatorv1.RunRequest, stream curatorv1connect.CuratorServiceRunServerStream) error {
	events := []*curatorv1.RunEvent{
		{Kind: &curatorv1.RunEvent_Status{Status: "Scanning skills..."}},
		{Kind: &curatorv1.RunEvent_Line{Line: &curatorv1.Line{Text: "Would archive old-helper", Tone: curatorv1.Tone_TONE_WARN}}},
		{Kind: &curatorv1.RunEvent_Done{Done: &curatorv1.Run{Id: "preview-1", Preview: true, Summary: "Preview complete"}}},
	}
	for _, ev := range events {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

func (s *capStubCuratorHandler) Undo(context.Context, *curatorv1.UndoRequest) (*curatorv1.ChangeResponse, error) {
	s.mu.Lock()
	s.undoCalled = true
	s.mu.Unlock()
	return &curatorv1.ChangeResponse{Message: "Undone"}, nil
}

func TestCapDesignCuratorAndResizePersistence(t *testing.T) {
	dir := capTestIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	pkgHandler := &capStubPackagesHandler{
		events: []*packagesv1.Event{
			{Kind: &packagesv1.Event_Line{Line: &packagesv1.Line{Text: "Downloading impeccable..."}}},
			{Kind: &packagesv1.Event_Done{Done: &packagesv1.Done{Ok: true}}},
		},
	}
	curHandler := &capStubCuratorHandler{}

	inProc := connect.NewServer()
	packagesv1connect.RegisterPackageServiceHandler(inProc, pkgHandler)
	curatorv1connect.RegisterCuratorServiceHandler(inProc, curHandler)
	inProcCli := connect.NewClient(connectinprocess.New(inProc))

	svcs := runtime.Services()
	svcs.Design = &capStubDesignClient{}
	svcs.Packages = packagesv1connect.NewPackageServiceClient(inProcCli)
	svcs.Curator = curatorv1connect.NewCuratorServiceClient(inProcCli)

	render := func(node element.Node) *utility.Harness {
		h := utility.Render(t, component.Col(component.Props{Width: style.Full, Height: style.Full}, node), &utility.Options{
			Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
		})
		h.Advance(100 * time.Millisecond)
		return h
	}
	click := func(h *utility.Harness, id string) {
		t.Helper()
		h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: id})) > 0 }, 4*time.Second)
		h.Click(h.Get(utility.Query{ID: id}))
		h.Advance(80 * time.Millisecond)
	}

	// 1. P0-7: Design System renders Engine, Node, Checks/Overrides, Packs, Settings link, and installs impeccable.
	h := render(CapabilitiesView(CapabilitiesViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "design",
		OnNavigate: func(nav.Route) {},
		OnNotice:   func(string) {},
	}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Impeccable engine"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "/usr/bin/node"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "4 clean edits"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Editorial Grid"})) > 0 }, 4*time.Second)
	click(h, "des-install-engine")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "des-install-dialog"})) > 0 }, 4*time.Second)
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Impeccable engine installed."})) > 0 }, 4*time.Second)
	pkgHandler.mu.Lock()
	gotPkg := strings.Join(pkgHandler.names, ",")
	pkgHandler.mu.Unlock()
	if gotPkg != "impeccable" {
		t.Fatalf("PackageService.Install called with %q, want impeccable", gotPkg)
	}

	// 2. P0-8: Curator Preview streams Line events visibly, and Undo requires confirmation.
	h = render(CapabilitiesView(CapabilitiesViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "curator",
		OnNavigate: func(nav.Route) {},
		OnNotice:   func(string) {},
	}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Archived: old-helper"})) > 0 }, 4*time.Second)
	click(h, "cur-preview")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "Would archive old-helper"})) > 0 }, 4*time.Second)
	click(h, "cur-undo-run-1")
	curHandler.mu.Lock()
	undoneEarly := curHandler.undoCalled
	curHandler.mu.Unlock()
	if undoneEarly {
		t.Fatal("CuratorService.Undo executed without confirmation")
	}
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "cur-undo-confirm-confirm"})) > 0 }, 4*time.Second)
	click(h, "cur-undo-confirm-confirm")
	h.WaitFor(func() bool {
		curHandler.mu.Lock()
		defer curHandler.mu.Unlock()
		return curHandler.undoCalled
	}, 4*time.Second)

	// 3. P0-1 & P1-9: InitialSec="hatch" opens pets-dialog on Hatch tab and survives 144->80 resize!
	h = render(CapabilitiesView(CapabilitiesViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 144, H: 44},
		InitialSec: "hatch",
		OnNavigate: func(nav.Route) {},
		OnNotice:   func(string) {},
	}))
	h.WaitFor(func() bool { return len(h.Find(utility.Query{ID: "pets-dialog"})) > 0 }, 4*time.Second)
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(100 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "pets-dialog"})) == 0 {
		t.Fatal("pets-dialog was destroyed on 144->80 resize")
	}
}

func TestCapUXHelpers(t *testing.T) {
	ext := &extensionsv1.Extension{
		Version:       "1.0.0",
		Standing:      extensionsv1.Standing_STANDING_NEEDS_VALUES,
		StandingLabel: "Needs values",
	}
	if got := capExtStandingLabel(ext); got != "Needs configuration" {
		t.Fatalf("capExtStandingLabel = %q, want Needs configuration", got)
	}
	if got := extStandingMeta(ext); got != "1.0.0 · needs setup" {
		t.Fatalf("extStandingMeta = %q, want 1.0.0 · needs setup", got)
	}

	if got := capCleanWidgetHelp("weather", "Current weather for a place, from Open-Meteo"); got != "Current weather (Open-Meteo)" {
		t.Fatalf("capCleanWidgetHelp(weather) = %q", got)
	}
	if got := capCleanWidgetHelp("ticker", "Symbol prices over the day, from the chosen ticker sources"); got != "Intraday stock prices" {
		t.Fatalf("capCleanWidgetHelp(ticker) = %q", got)
	}
	if got := capCleanMemoryAbout("Hosted memory that recalls by meaning and stores files"); got != "Hosted semantic memory and file storage" {
		t.Fatalf("capCleanMemoryAbout = %q", got)
	}

	if got := capWebhookEventsHeight(24); got != 4 {
		t.Fatalf("capWebhookEventsHeight(24) = %d, want 4", got)
	}
	if got := capWebhookEventsHeight(44); got != 6 {
		t.Fatalf("capWebhookEventsHeight(44) = %d, want 6", got)
	}
	choices := hookEventChoices([]*hooksv1.Point{{Name: "pre_tool_call", Title: "Before tool call", Group: "Tools"}})
	if len(choices) != 1 || choices[0].Description != "" || choices[0].Label != "Before tool call" {
		t.Fatalf("hookEventChoices leaked raw description: %+v", choices)
	}

	flags := capSkillStatusFlags(&skillsv1.Skill{Shown: "On", State: "active", Pinned: true})
	if strings.Join(flags, " · ") != "Enabled · pinned" {
		t.Fatalf("capSkillStatusFlags = %v, want [Enabled pinned]", flags)
	}
}
