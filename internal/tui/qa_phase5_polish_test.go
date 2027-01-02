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

func TestQAPhase5Polish(t *testing.T) {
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
	r.ShellStore.Set(rt.ShellSnapshot{Connected: true, Local: true, ServerName: "local", Profile: "default"})
	routeStore := state.NewStore(nav.Route{View: nav.ViewSecurity, Section: "egress"})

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

	// 1. System -> Sandbox key isolation (plain English, no iron-proxy wall / Egress key proxy jargon)
	if len(h.Find(utility.Query{Text: "Sandbox key isolation"})) == 0 {
		t.Fatalf("expected plain-English Sandbox key isolation heading:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase5_01_system_key_isolation.png")

	// 2. Work -> Swarms (plain English subtitle, clean Active swarms header)
	routeStore.Set(nav.Route{View: nav.ViewTasks, Section: "swarms"})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Active swarms"})) == 0 {
		t.Fatalf("expected clean Active swarms heading:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase5_02_work_swarms_clean.png")

	// 3. Connect -> Access control (renamed from Pairing) & zero "icebath-server" binary leak
	routeStore.Set(nav.Route{View: nav.ViewRooms, Section: "pairing"})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Access control"})) == 0 {
		t.Fatalf("expected plain-English Access control heading:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{Text: "icebath-server"})) > 0 {
		t.Fatalf("expected zero internal icebath-server binary leak:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase5_03_connect_access_control.png")

	// 4. System -> Health doctor (single Run doctor button, no duplicate in empty state!)
	routeStore.Set(nav.Route{View: nav.ViewSettings, Section: "doctor"})
	h.Advance(80 * time.Millisecond)
	runBtns := h.Find(utility.Query{Text: "Run doctor"})
	if len(runBtns) != 1 {
		t.Fatalf("expected exactly 1 Run doctor button in empty state, got %d:\n%s", len(runBtns), h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase5_04_system_doctor_single_cta.png")
}
