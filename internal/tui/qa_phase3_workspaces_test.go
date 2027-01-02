package tui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

func TestQAPhase3WorkModelsTools(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}

	wsTabs := make([]kit.WorkspaceTab, 0, len(nav.Workspaces))
	for _, ws := range nav.Workspaces {
		wsTabs = append(wsTabs, kit.WorkspaceTab{
			ID:          string(ws.ID),
			Label:       ws.Label,
			Description: ws.Description,
			Shortcut:    ws.Shortcut,
		})
	}

	r := rt.NewOffline()
	r.ShellStore.Set(rt.ShellSnapshot{Connected: true, ServerName: "local", Profile: "default"})
	routeStore := state.NewStore(nav.Route{View: nav.ViewTasks, Section: "swarms"})

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		rtCur := state.Use(c, routeStore)

		return component.Col(component.Props{
			Width:   style.Full,
			Height:  style.Full,
			BG:      th.BG,
			Padding: style.Edges{Left: 2, Right: 2},
		},
			kit.HeaderBar(th, vp, kit.HeaderProps{
				Workspaces:        wsTabs,
				ActiveWorkspace:   string(nav.WorkspaceFor(rtCur)),
				OnSelectWorkspace: func(string) {},
				ServerName:        "local",
				ProfileName:       "default",
				VoiceEnabled:      true,
				OnSearch:          func() {},
				OnToggleVoice:     func() {},
				OnNotifications:   func() {},
				OnShortcuts:       func() {},
			}),
			views.Render(views.RouterProps{
				Runtime:    r,
				Viewport:   vp,
				Route:      rtCur,
				OnNavigate: func(next nav.Route) { routeStore.Set(next) },
				OnNotice:   func(string) {},
			}),
		)
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 40},
			Theme: theme.Dark,
		},
	})
	h.Advance(80 * time.Millisecond)

	// 1. Work -> First-class Swarms & workers view (no longer buried in 7-tab Board modal!)
	if len(h.Find(utility.Query{Text: "Swarms & workers"})) == 0 {
		t.Fatalf("expected top-level Swarms & workers section in Work workspace:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase3_01_work_swarms.png")

	// 2. Models -> Flat Routing + Providers + Coding agents + Local + Media generation + API relay
	routeStore.Set(nav.Route{View: nav.ViewModels, Section: "providers"})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "API relay"})) == 0 || len(h.Find(utility.Query{Text: "Media generation"})) == 0 {
		t.Fatalf("expected Media generation and API relay in Models sidebar:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase3_02_models_unified.png")

	// 3. Tools -> Unified grouped sidebar (Capabilities + Agent tools + Extras)
	routeStore.Set(nav.Route{View: nav.ViewCapabilities, Section: "extensions"})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "MCP servers"})) == 0 || len(h.Find(utility.Query{Text: "Extensions"})) == 0 {
		t.Fatalf("expected unified Tools grouped sidebar:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase3_03_tools_unified.png")
}
