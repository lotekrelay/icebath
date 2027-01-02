package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func assertNoPUAOrAmpersandHeaders(t *testing.T, label, screen string) {
	t.Helper()
	for _, r := range screen {
		if r >= 0xE000 && r <= 0xF8FF {
			t.Fatalf("%s rendered Nerd Font PUA rune U+%04X:\n%s", label, r, screen)
		}
	}
	for _, bad := range []string{"Identity & Security", "Providers & routing", "Usage & cost", "Projects & goals", "Schedules & loops", "Runs & batches", "Swarms & workers"} {
		if strings.Contains(screen, bad) {
			t.Fatalf("%s rendered forbidden '&' title %q:\n%s", label, bad, screen)
		}
	}
}

// TestCanonicalArchitectureAndVisualQA verifies all TUI_SPEC.md invariants end-to-end against a
// live isolated icebath-server and captures rendered PNGs across 144x44 Dark/Light, 80x24 Dark, and Pixel Mode.
func TestCanonicalArchitectureAndVisualQA(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}

	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ICEBATH_HOME", filepath.Join(home, ".icebath"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("GIT_CEILING_DIRECTORIES", home)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	sees := func(txt string) bool { return strings.Contains(h.Screen().String(), txt) }
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "arch_failed.png")
				t.Fatalf("timed out waiting for %s:\n%s", what, h.Screen().String())
			}
			time.Sleep(25 * time.Millisecond)
			h.Advance(25 * time.Millisecond)
		}
		time.Sleep(80 * time.Millisecond)
		h.Advance(50 * time.Millisecond)
	}

	// 1. Launch: Zero top-bar tabs, minimal header with ice|bath + Search Ctrl+K + Bell + ?, Welcome quick-jump strip, Configure model -> rail.
	wait("chat welcome ready", func() bool {
		return has("hdr-brand") && has("hdr-search") && has("welcome-quick-jump") && has("composer-configure-model")
	})
	if has("hdr-ws-chat") || has("hdr-ws-work") || has("hdr-ws-system") || has("hdr-ws-picker") {
		t.Fatalf("legacy top-bar workspace tabs must not exist")
	}
	assertNoPUAOrAmpersandHeaders(t, "chat_welcome_dark", h.Screen().String())
	savePNG(t, h, qaDir, "v2_01_chat_welcome_144x44_dark.png")

	// 1b. Light theme Welcome check
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "v2_02_chat_welcome_144x44_light.png")
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)

	// 2. Dual sidepanels (Sessions + Models) docked wide
	clickID(t, h, "chat-sessions-toggle")
	clickID(t, h, "chat-models-toggle")
	wait("both sidepanels open", func() bool {
		return has("side-sess-filter") && has("side-conv-subviews") && has("side-models-filter")
	})
	assertNoPUAOrAmpersandHeaders(t, "chat_dual_sidepanels", h.Screen().String())
	savePNG(t, h, qaDir, "v2_03_chat_dual_sidepanels_144x44_dark.png")
	clickID(t, h, "chat-sessions-toggle")
	clickID(t, h, "chat-models-toggle")

	// 3. Keybinding Service live rebind: rebinding CmdPalette immediately updates HeaderBar hint, Shortcuts modal, AND live key dispatch!
	if err := runtime.Keys.Set(keys.CmdPalette, []string{"ctrl+p"}); err != nil {
		t.Fatalf("Keys.Set: %v", err)
	}
	wait("header reflects rebound Ctrl+P", func() bool { return sees("Ctrl+P") })
	// Press rebound Ctrl+P -> opens Command Palette!
	h.Press("ctrl+p")
	wait("palette opened via rebound ctrl+p", func() bool {
		return has("command-palette") && sees("CANVASES") && sees("SETTINGS")
	})
	palBounds := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	assertNoPUAOrAmpersandHeaders(t, "palette_browse", h.Screen().String())
	savePNG(t, h, qaDir, "v2_04_palette_browse_144x44_dark.png")

	// Multi-token fuzzy search in Palette must preserve exact fixed geometry (zero jump).
	h.Type("request timeout")
	h.Advance(250 * time.Millisecond)
	palFiltered := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palFiltered.H != palBounds.H || palFiltered.Y != palBounds.Y {
		t.Fatalf("CommandPalette jumped on filter: browse=%+v filtered=%+v", palBounds, palFiltered)
	}
	savePNG(t, h, qaDir, "v2_05_palette_fuzzy_search_144x44_dark.png")
	// First Esc clears query; second Esc closes Palette.
	h.Press("esc")
	h.Advance(50 * time.Millisecond)
	h.Press("esc")
	wait("palette closed", func() bool { return !has("command-palette") })

	// Reset keybinding back to default Ctrl+K and open ? Shortcuts modal.
	if err := runtime.Keys.Reset(keys.CmdPalette); err != nil {
		t.Fatalf("Keys.Reset: %v", err)
	}
	wait("header restored Ctrl+K", func() bool { return sees("Ctrl+K") })
	clickID(t, h, "hdr-help")
	wait("shortcuts modal", func() bool { return has("shortcuts-dialog") && sees("Ctrl+K") })
	savePNG(t, h, qaDir, "v2_06_shortcuts_modal_144x44_dark.png")
	h.Press("esc")
	wait("shortcuts closed", func() bool { return !has("shortcuts-dialog") })

	// 4. Live Canvases: Work (Boards -> Configure -> Settings -> Esc returns warm to Work!)
	clickID(t, h, "welcome-jump-work")
	wait("work boards canvas", func() bool {
		return has("work-tab-boards") && has("work-tab-checkpoints") && has("work-sub-configure")
	})
	assertNoPUAOrAmpersandHeaders(t, "work_boards", h.Screen().String())
	savePNG(t, h, qaDir, "v2_07_work_boards_144x44_dark.png")

	// Click Configure defaults -> NavPush into Settings (General / Defaults) with <- Return to Work!
	clickID(t, h, "work-sub-configure")
	wait("settings general defaults with return", func() bool {
		return has("settings-return") && has("settings-tree-filter") && sees("Return to Work")
	})
	assertNoPUAOrAmpersandHeaders(t, "settings_defaults", h.Screen().String())

	// Esc pops navStack cleanly back to Work!
	h.Press("esc")
	wait("esc popped back to work", func() bool { return has("work-tab-boards") })

	// 5. Automations Live Canvas
	clickID(t, h, "hdr-search")
	wait("palette open for automations", func() bool { return has("command-palette") })
	h.Type("Automations")
	h.Press("enter")
	wait("automations schedules canvas", func() bool {
		return has("auto-tab-schedules") && has("auto-tab-loops") && has("auto-tab-webhooks") && has("auto-tab-batches")
	})
	assertNoPUAOrAmpersandHeaders(t, "automations_schedules", h.Screen().String())
	savePNG(t, h, qaDir, "v2_08_automations_schedules_144x44_dark.png")

	// 6. Activity Live Canvas (inline Overview with 4 KPIs + inline Subagents Live|Trees — zero modal!)
	clickID(t, h, "hdr-search")
	wait("palette open for activity", func() bool { return has("command-palette") })
	h.Type("Activity")
	h.Press("enter")
	wait("activity overview inline", func() bool {
		return has("act-tab-overview") && has("activity-kpis") && !has("activity-dialog")
	})
	assertNoPUAOrAmpersandHeaders(t, "activity_overview", h.Screen().String())
	savePNG(t, h, qaDir, "v2_09_activity_overview_144x44_dark.png")

	clickID(t, h, "act-tab-subagents")
	wait("activity subagents inline", func() bool {
		return has("act-sub-live") && has("act-sub-trees") && !has("subagents-dialog")
	})

	// 7. Settings workbench: General/Preferences (Keybindings), Integrations/Providers, General/Setup, System/Config
	clickID(t, h, "hdr-search")
	h.Type("Preferences")
	h.Press("enter")
	wait("settings preferences", func() bool { return has("settings-tree-filter") && has("keys-filter") })
	assertNoPUAOrAmpersandHeaders(t, "settings_preferences", h.Screen().String())
	savePNG(t, h, qaDir, "v2_10_settings_preferences_144x44_dark.png")

	// Light mode Settings check
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "v2_11_settings_preferences_144x44_light.png")
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)

	clickID(t, h, "set-leaf-integrations.providers")
	wait("settings providers", func() bool { return has("providers-tabs-providers") })
	assertNoPUAOrAmpersandHeaders(t, "settings_providers", h.Screen().String())
	savePNG(t, h, qaDir, "v2_12_settings_providers_144x44_dark.png")

	clickID(t, h, "set-leaf-general.setup")
	wait("settings setup", func() bool { return has("setup-mode-full") && sees("Setup preset") })
	assertNoPUAOrAmpersandHeaders(t, "settings_setup", h.Screen().String())
	savePNG(t, h, qaDir, "v2_13_settings_setup_144x44_dark.png")

	// Scroll left tree rail with mouse wheel to reveal System / Config
	for range 8 {
		h.Wheel(style.Point{X: 8, Y: 20}, style.Point{Y: 3})
	}
	wait("system config in tree", func() bool { return has("set-leaf-system.config") })
	clickID(t, h, "set-leaf-system.config")
	wait("system config raw files", func() bool { return has("env-edit-yaml") && has("env-edit-env") })
	savePNG(t, h, qaDir, "v2_14_settings_config_144x44_dark.png")

	// 8. Compact 80x24 Dark verification (Chat, Palette, Settings, Work Boards)
	clickID(t, h, "hdr-brand")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(100 * time.Millisecond)
	wait("compact chat", func() bool { return sees("Jump") && has("hdr-search") })
	assertNoPUAOrAmpersandHeaders(t, "compact_chat_80x24", h.Screen().String())
	savePNG(t, h, qaDir, "v2_15_compact_chat_80x24_dark.png")

	h.Press("ctrl+k")
	wait("compact palette", func() bool { return has("command-palette") })
	savePNG(t, h, qaDir, "v2_16_compact_palette_80x24_dark.png")
	h.Type("Preferences")
	h.Press("enter")
	wait("compact settings", func() bool { return has("settings-compact-leaf") && has("settings-compact-filter") })
	savePNG(t, h, qaDir, "v2_17_compact_settings_80x24_dark.png")

	h.Press("ctrl+k")
	wait("palette for compact boards", func() bool { return has("command-palette") })
	h.Type("Boards")
	h.Press("enter")
	wait("compact boards", func() bool { return has("work-tab-boards") })
	savePNG(t, h, qaDir, "v2_18_compact_boards_80x24_dark.png")

	// 9. Pixel Mode parity check (KittyGraphics: true)
	hPx := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				MouseSGR:      true,
				UnicodeCore:   true,
				KittyGraphics: true,
			},
		},
	})
	hPx.WaitFor(func() bool {
		return len(hPx.Find(utility.Query{ID: "hdr-brand"})) > 0 && len(hPx.Find(utility.Query{ID: "welcome-quick-jump"})) > 0
	}, 10*time.Second)
	savePNG(t, hPx, qaDir, "v2_19_pixel_mode_welcome_144x44_dark.png")
}
