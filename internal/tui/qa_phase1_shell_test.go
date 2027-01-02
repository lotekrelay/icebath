package tui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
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
)

func TestQAPhase1ShellAndPalette(t *testing.T) {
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

	mockShell := rt.ShellSnapshot{
		Connected:   true,
		ServerName:  "local",
		Profile:     "default",
		Sessions: []*sessionsv1.Session{
			{Id: "s1", Title: "Refactor auth middleware", Directory: "/home/nick/code/icebath"},
			{Id: "s2", Title: "Fix command palette sizing", Directory: "/home/nick/code/icebath"},
			{Id: "s3", Title: "Set up Kanban swarm workers", Directory: "/home/nick/code/icebath"},
		},
		SlashCommands: []*slashv1.Command{
			{Name: "clear", Help: "Start a fresh conversation"},
			{Name: "compact", Help: "Summarize conversation to save context"},
			{Name: "kanban", Help: "Open Kanban boards", UiAction: &slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW, Target: "kanban"}},
			{Name: "architecture-diagram", Help: "Dark-themed SVG architecture diagram", Skill: true, Bundled: true},
			{Name: "codebase-inspection", Help: "Inspect codebases for LOC and language stats", Skill: true, Bundled: false, Uses: 3},
		},
	}

	activeWS := state.NewStore("chat")
	palOpen := state.NewStore(false)
	palQuery := state.NewStore("")

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		ws := state.Use(c, activeWS)
		open := state.Use(c, palOpen)
		q := state.Use(c, palQuery)

		return component.Col(component.Props{
			Width:   style.Full,
			Height:  style.Full,
			BG:      th.BG,
			Padding: style.Edges{Left: 2, Right: 2},
		},
			kit.HeaderBar(th, vp, kit.HeaderProps{
				Workspaces:        wsTabs,
				ActiveWorkspace:   ws,
				OnSelectWorkspace: func(id string) { activeWS.Set(id) },
				ActiveTasks:       2,
				OnActivity:        func() {},
				ServerName:        "local",
				ProfileName:       "default",
				VoiceEnabled:      true,
				HasUnread:         true,
				OnBackChat:        func() { activeWS.Set("chat") },
				OnServer:          func() {},
				OnProfile:         func() {},
				OnSearch:          func() { palOpen.Set(true) },
				OnToggleVoice:     func() {},
				OnNotifications:   func() {},
				OnShortcuts:       func() {},
			}),
			component.Box(component.Props{FlexGrow: 1, Padding: style.XY(2, 2)},
				component.Text("Active workspace: "+ws, style.Style{FG: th.FGSecondary}),
			),
			nav.CommandPalette(nav.PaletteProps{
				Open:         state.Bind(open, func(v bool) { palOpen.Set(v) }),
				InitialQuery: q,
				CurrentRoute: nav.Route{View: nav.ViewTasks, Section: "kanban"},
				Shell:        mockShell,
				BaseCmds: []component.Command{
					{Item: component.Item{ID: "sessions", Label: "Toggle sessions sidebar", Group: "Session"}, Keys: []string{"ctrl+b"}},
					{Item: component.Item{ID: "models-sidebar", Label: "Toggle models sidebar", Group: "Session"}, Keys: []string{"alt+m"}},
					{Item: component.Item{ID: "new-chat", Label: "New chat", Group: "Session"}, Keys: []string{"ctrl+n"}},
					{Item: component.Item{ID: "theme", Label: "Toggle dark or light theme", Group: "General"}, Keys: []string{"alt+t"}},
				},
				OnClose: func() { palOpen.Set(false) },
			}),
		)
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 40},
			Theme: theme.Dark,
		},
	})
	h.Advance(60 * time.Millisecond)

	// 1. Wide 144x40 HeaderBar
	savePNG(t, h, qaDir, "phase1_01_header_wide_144.png")

	// 2. Laptop 118x34 HeaderBar on Work tab
	activeWS.Set("work")
	h.Resize(style.Size{W: 118, H: 34})
	h.Advance(60 * time.Millisecond)
	savePNG(t, h, qaDir, "phase1_02_header_laptop_118.png")

	// 3. Compact 96x28 HeaderBar on Tools tab (all 7 tabs still visible!)
	activeWS.Set("tools")
	h.Resize(style.Size{W: 96, H: 28})
	h.Advance(60 * time.Millisecond)
	savePNG(t, h, qaDir, "phase1_03_header_compact_96.png")

	// 4. Narrow 76x26 HeaderBar with collapsed Workspace Picker open
	h.Resize(style.Size{W: 76, H: 26})
	h.Advance(60 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "hdr-ws-picker"}))
	h.Advance(60 * time.Millisecond)
	savePNG(t, h, qaDir, "phase1_04_header_narrow_76_picker.png")
	h.Press("esc")
	h.Advance(40 * time.Millisecond)

	// 5. Command Palette browse mode at 136x38
	h.Resize(style.Size{W: 136, H: 38})
	activeWS.Set("chat")
	palOpen.Set(true)
	h.Advance(60 * time.Millisecond)
	bBrowse := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	savePNG(t, h, qaDir, "phase1_05_palette_browse.png")

	// 6. Command Palette on Views tab, scrolled down (verify zero height/Y jump)
	h.Click(h.Get(utility.Query{ID: "pal-scope-views"}))
	h.Advance(40 * time.Millisecond)
	h.Wheel(style.Point{X: bBrowse.X + bBrowse.W/2, Y: bBrowse.Y + bBrowse.H/2}, style.Point{Y: 12})
	h.Advance(60 * time.Millisecond)
	bScrolled := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if bScrolled.H != bBrowse.H || bScrolled.Y != bBrowse.Y {
		t.Fatalf("palette jumped on Views scroll: browse=%+v scrolled=%+v", bBrowse, bScrolled)
	}
	savePNG(t, h, qaDir, "phase1_06_palette_views_scrolled.png")

	// 7. Command Palette filtered flat search ("relay") — verify zero height/Y jump and flat badges!
	h.Click(h.Get(utility.Query{ID: "pal-scope-all"}))
	h.Advance(30 * time.Millisecond)
	h.Type("relay")
	h.Advance(60 * time.Millisecond)
	bFiltered := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if bFiltered.H != bBrowse.H || bFiltered.Y != bBrowse.Y {
		t.Fatalf("palette jumped on search: browse=%+v filtered=%+v", bBrowse, bFiltered)
	}
	savePNG(t, h, qaDir, "phase1_07_palette_filtered_flat.png")
}
