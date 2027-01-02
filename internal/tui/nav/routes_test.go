package nav_test

import (
	"testing"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestResolveOpenViewMappings(t *testing.T) {
	cases := []struct {
		target   string
		arg      string
		wantView nav.ViewID
		wantSec  string
		wantTgt  string
		wantArg  string
	}{
		{"codex", "", nav.ViewModels, "codex", "codex", ""},
		{"codex-app", "foo", nav.ViewModels, "codex", "codex-app", "foo"},
		{"models", "", nav.ViewModels, "providers", "models", ""},
		{"worktree", "main", nav.ViewTasks, "worktrees", "worktree", "main"},
		{"worktrees", "", nav.ViewTasks, "worktrees", "worktrees", ""},
		{"project", "p1", nav.ViewTasks, "projects", "project", "p1"},
		{"goal", "g1", nav.ViewTasks, "goals", "goal", "g1"},
		{"loop", "", nav.ViewSchedules, "loops", "loop", ""},
		{"heartbeat", "", nav.ViewSchedules, "loops", "heartbeat", ""},
		{"service", "", nav.ViewSettings, "server", "service", ""},
		{"path", "", nav.ViewSettings, "server", "path", ""},
		{"speech", "", nav.ViewSettings, "voice", "speech", "speech"},
		{"speech.tts", "", nav.ViewSettings, "voice", "speech.tts", "speech.tts"},
		{"speech.stt", "custom", nav.ViewSettings, "voice", "speech.stt", "custom"},
		{"speech.live", "", nav.ViewSettings, "voice", "speech.live", "speech.live"},
		{"speech.wake", "", nav.ViewSettings, "voice", "speech.wake", "speech.wake"},
		{"recognition", "", nav.ViewSettings, "voice", "recognition", "recognition"},
		{"wake", "", nav.ViewSettings, "voice", "wake", "wake"},
		{"generate.images", "sunset", nav.ViewIntegrations, "media", "images", "sunset"},
		{"generate.videos", "", nav.ViewIntegrations, "media", "videos", ""},
		{"connector", "", nav.ViewRooms, "chatapps", "connector", ""},
		{"guard", "", nav.ViewSecurity, "security", "guard", ""},
		{"terminal", "", nav.ViewTools, "sandbox", "terminal", ""},
		{"tools.places", "", nav.ViewTools, "places", "tools.places", ""},
		{"pets", "", nav.ViewCapabilities, "pets", "pets", ""},
		{"hatch", "", nav.ViewCapabilities, "hatch", "hatch", ""},
		{"pause", "", nav.ViewChat, "pause", "pause", ""},
		{"context", "", nav.ViewChat, "context", "context", ""},
		{"usage", "", nav.ViewConsole, "insights", "usage", ""},
		{"reasoning", "", nav.ViewChat, "session-settings", "reasoning", ""},
		{"personality", "", nav.ViewChat, "personalities", "personality", ""},
		{"agent.personalities", "", nav.ViewChat, "personalities", "agent.personalities", ""},
		{"agent.aliases", "", nav.ViewChat, "aliases", "agent.aliases", ""},
		{"agent.quick_commands", "", nav.ViewChat, "quick-commands", "agent.quick_commands", ""},
		{"history", "", nav.ViewChat, "history", "history", ""},
	}
	for _, tc := range cases {
		got := nav.ResolveOpenView(tc.target, tc.arg)
		if got.View != tc.wantView || got.Section != tc.wantSec || got.Target != tc.wantTgt || got.Argument != tc.wantArg {
			t.Errorf("ResolveOpenView(%q, %q) = {View:%q Section:%q Target:%q Argument:%q}, want {View:%q Section:%q Target:%q Argument:%q}",
				tc.target, tc.arg, got.View, got.Section, got.Target, got.Argument,
				tc.wantView, tc.wantSec, tc.wantTgt, tc.wantArg)
		}
	}
}

func TestCommandPaletteFixedGeometryAndSearch(t *testing.T) {
	// Default empty query opens cleanly with Workspaces, fixed top-anchored geometry, and always-mounted footer.
	h := utility.Render(t, nav.CommandPalette(nav.PaletteProps{
		Open: state.Bind(true, func(bool) {}),
	}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 120, H: 36},
			Theme: theme.Dark,
		},
	})
	h.Advance(30 * time.Millisecond)
	palBrowse := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palBrowse.Y > 8 {
		t.Fatalf("expected top-anchored CommandPalette, got Y=%d", palBrowse.Y)
	}
	if len(h.Find(utility.Query{Text: "Work"})) == 0 || len(h.Find(utility.Query{Text: "Tools"})) == 0 {
		t.Fatalf("expected top-level workspaces on empty All browse:\n%s", h.Screen().String())
	}

	// Switch to Views tab (70+ items): height and Y MUST stay identical to empty All browse!
	h.Click(h.Get(utility.Query{ID: "pal-scope-views"}))
	h.Advance(30 * time.Millisecond)
	palViews := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palViews.H != palBrowse.H || palViews.Y != palBrowse.Y || palViews.W != palBrowse.W {
		t.Fatalf("palette resized on Views tab: browse=%+v views=%+v", palBrowse, palViews)
	}
	if len(h.Find(utility.Query{Text: "of "})) == 0 {
		t.Fatalf("expected range counter 'X–Y of N' when Views overflows:\n%s", h.Screen().String())
	}

	// Mouse wheel scrolls Views cleanly WITHOUT changing dialog height or Y!
	h.Wheel(style.Point{X: palViews.X + palViews.W/2, Y: palViews.Y + palViews.H/2}, style.Point{Y: 6})
	h.Advance(30 * time.Millisecond)
	palScrolled := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palScrolled.H != palBrowse.H || palScrolled.Y != palBrowse.Y {
		t.Fatalf("palette jumped during mouse wheel scroll: before=%+v after=%+v", palBrowse, palScrolled)
	}

	// InitialQuery seeds search box, renders flat ranked matches, and preserves exact same height & Y!
	h2 := utility.Render(t, nav.CommandPalette(nav.PaletteProps{
		Open:         state.Bind(true, func(bool) {}),
		InitialQuery: "nemo",
	}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 120, H: 36},
			Theme: theme.Dark,
		},
	})
	h2.Advance(30 * time.Millisecond)
	if len(h2.Find(utility.Query{Text: "NeMo Relay"})) == 0 {
		t.Fatalf("expected InitialQuery 'nemo' to match 'NeMo Relay'")
	}
	palFiltered := h2.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palFiltered.H != palBrowse.H || palFiltered.Y != palBrowse.Y {
		t.Fatalf("palette changed height/Y when filtered: browse=%+v filtered=%+v", palBrowse, palFiltered)
	}

	// Zero matches ALSO preserves identical height & Y (no collapse to 3 rows).
	h3 := utility.Render(t, nav.CommandPalette(nav.PaletteProps{
		Open:         state.Bind(true, func(bool) {}),
		InitialQuery: "zzzz_no_such_command_xyz",
	}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 120, H: 36},
			Theme: theme.Dark,
		},
	})
	h3.Advance(30 * time.Millisecond)
	palEmpty := h3.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palEmpty.H != palBrowse.H || palEmpty.Y != palBrowse.Y {
		t.Fatalf("palette collapsed on empty search: browse=%+v empty=%+v", palBrowse, palEmpty)
	}
}
