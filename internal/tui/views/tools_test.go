package views

import (
	"context"
	"testing"
	"time"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

type stubToolsSearchClient struct {
	toolsv1connect.ToolServiceClient
	searching *toolsv1.Searching
}

func (s *stubToolsSearchClient) List(context.Context, *toolsv1.ListRequest) (*toolsv1.ListResponse, error) {
	return &toolsv1.ListResponse{
		Searching: s.searching,
		Groups: []*toolsv1.Group{
			{Title: "Files", On: 5, Total: 5},
		},
	}, nil
}

func TestToolsSearchDisplayStates(t *testing.T) {
	th := style.Theme{
		FG:          style.RGB(230, 235, 240),
		FGSecondary: style.RGB(170, 180, 190),
		FGDisabled:  style.RGB(110, 120, 130),
		Primary:     style.RGB(90, 185, 245),
		Success:     style.RGB(95, 210, 135),
	}

	standby := toolsSearchDisplay(th, &toolsv1.Searching{
		When:      "auto",
		On:        false,
		Found:     10,
		Tokens:    3513,
		Threshold: 12800,
	})
	if standby.StatusLabel != "Standby (Auto)" || !standby.ShowBar || standby.BarTone != style.Primary || standby.DotColor != th.Primary {
		t.Fatalf("unexpected standby display: %+v", standby)
	}
	if standby.Desc != "Defers loading tool schemas until needed once they exceed the token limit." {
		t.Fatalf("standby desc = %q", standby.Desc)
	}
	if standby.Telemetry != "3,513 / 12,800 tok · 10 deferrable tools" {
		t.Fatalf("standby telemetry = %q", standby.Telemetry)
	}

	activeAuto := toolsSearchDisplay(th, &toolsv1.Searching{
		When:      "auto",
		On:        true,
		Found:     22,
		Tokens:    15400,
		Threshold: 12800,
	})
	if activeAuto.StatusLabel != "Active (Auto)" || !activeAuto.ShowBar || activeAuto.BarTone != style.Success || activeAuto.DotColor != th.Success {
		t.Fatalf("unexpected active auto display: %+v", activeAuto)
	}
	if activeAuto.Desc != "Tool schemas load on demand when the agent searches for them." {
		t.Fatalf("active auto desc = %q", activeAuto.Desc)
	}
	if activeAuto.Telemetry != "15,400 / 12,800 tok · 22 deferrable tools" {
		t.Fatalf("active auto telemetry = %q", activeAuto.Telemetry)
	}

	alwaysOn := toolsSearchDisplay(th, &toolsv1.Searching{
		When:   "on",
		On:     true,
		Found:  10,
		Tokens: 3513,
	})
	if alwaysOn.StatusLabel != "Always on" || alwaysOn.ShowBar || alwaysOn.DotColor != th.Success {
		t.Fatalf("unexpected always-on display: %+v", alwaysOn)
	}
	if alwaysOn.Telemetry != "3,513 tok · 10 deferrable tools" {
		t.Fatalf("always-on telemetry = %q", alwaysOn.Telemetry)
	}

	disabled := toolsSearchDisplay(th, &toolsv1.Searching{
		When:      "off",
		On:        false,
		Found:     10,
		Tokens:    3513,
		Threshold: 12800,
	})
	if disabled.StatusLabel != "Disabled" || disabled.ShowBar || disabled.DotColor != th.FGDisabled {
		t.Fatalf("unexpected disabled display: %+v", disabled)
	}
	if disabled.Desc != "All enabled tool schemas are loaded upfront in every prompt." {
		t.Fatalf("disabled desc = %q", disabled.Desc)
	}
}

func TestToolsViewSearchCardRendersAndNavigates(t *testing.T) {
	dir := toolsTestIsolateEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	runtime.Services().Tools = &stubToolsSearchClient{
		searching: &toolsv1.Searching{
			When:      "auto",
			On:        false,
			Found:     10,
			Tokens:    3513,
			Threshold: 12800,
		},
	}

	var navigated nav.Route
	h := utility.Render(t, ToolsView(ToolsViewProps{
		Runtime:    runtime,
		Viewport:   style.Size{W: 128, H: 40},
		InitialSec: "tools",
		OnNavigate: func(r nav.Route) { navigated = r },
	}), &utility.Options{Options: app.Options{Size: style.Size{W: 128, H: 40}, Theme: theme.Dark}})

	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Standby (Auto)"})) > 0
	}, 4*time.Second)

	if len(h.Find(utility.Query{Text: "Defers loading tool schemas until needed once they exceed the token limit."})) == 0 {
		t.Fatal("expected plain explanation line in On-demand tool search card")
	}
	if len(h.Find(utility.Query{Text: "3,513 / 12,800 tok · 10 deferrable tools"})) == 0 {
		t.Fatal("expected token budget telemetry in On-demand tool search card")
	}
	if len(h.Find(utility.Query{Role: "progressbar"})) == 0 {
		t.Fatal("expected progress bar in On-demand tool search card")
	}

	btns := h.Find(utility.Query{ID: "tools-search-settings"})
	if len(btns) == 0 {
		t.Fatal("expected Configure button with ID tools-search-settings")
	}
	h.Click(btns[0])
	h.Advance(30 * time.Millisecond)

	want := nav.Route{View: nav.ViewSettings, Section: "tools.tool_search", Target: "tools.tool_search"}
	if navigated != want {
		t.Fatalf("Configure navigated to %+v, want %+v", navigated, want)
	}
}
