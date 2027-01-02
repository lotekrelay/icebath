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

func TestQAPhase4ConnectAutomateSystem(t *testing.T) {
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
	routeStore := state.NewStore(nav.WorkspaceByID(nav.WorkspaceConnect).DefaultRoute)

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

	// 1. Connect -> Web interface promoted to #1 in Connect workspace
	if len(h.Find(utility.Query{Text: "Web interface"})) == 0 {
		t.Fatalf("expected Web interface promoted in Connect workspace:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{Text: "Access control"})) == 0 || len(h.Find(utility.Query{Text: "Peer machines"})) == 0 {
		t.Fatalf("expected unified Connect grouped sidebar:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase4_01_connect_web_interface.png")

	// 2. Automate -> Grouped sidebar (Triggers / Activity / Datasets)
	routeStore.Set(nav.WorkspaceByID(nav.WorkspaceAutomate).DefaultRoute)
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Inbound webhooks"})) == 0 || len(h.Find(utility.Query{Text: "TRIGGERS"})) == 0 {
		t.Fatalf("expected grouped Automate sidebar:\n%s", h.Screen().String())
	}
	savePNG(t, h, qaDir, "phase4_02_automate_grouped.png")

	// 3. System -> Unified grouped sidebar + embedded Preferences (zero double sidebar!)
	routeStore.Set(nav.WorkspaceByID(nav.WorkspaceSystem).DefaultRoute)
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "SECURITY"})) == 0 || len(h.Find(utility.Query{Text: "HEALTH & OPS"})) == 0 {
		t.Fatalf("expected grouped System sidebar:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{ID: "settings-split"})) != 0 {
		t.Fatalf("expected NO nested settings-split double sidebar inside System workspace")
	}
	savePNG(t, h, qaDir, "phase4_03_system_unified.png")

	// 4. System -> Embedded Security (Approvals)
	routeStore.Set(nav.Route{View: nav.ViewSecurity, Section: "approvals"})
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "sec-split"})) != 0 {
		t.Fatalf("expected NO nested sec-split double sidebar inside System workspace")
	}
	savePNG(t, h, qaDir, "phase4_04_system_security.png")
}
