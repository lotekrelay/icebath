package settings_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/settings"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestRegistryInvariantsAndPanics(t *testing.T) {
	leaves := settings.DefaultRegistry.Leaves()
	if len(leaves) != 37 {
		t.Fatalf("DefaultRegistry leaf count = %d, want 37", len(leaves))
	}
	for _, lf := range leaves {
		if strings.Contains(lf.Title, "&") {
			t.Errorf("leaf %s title %q contains '&'", lf.Key(), lf.Title)
		}
		if strings.Contains(lf.Title, " ") {
			t.Errorf("leaf %s title %q must be a single word", lf.Key(), lf.Title)
		}
	}

	// Duplicate config claim must panic at init.
	t.Run("duplicate_claim_panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("expected Register to panic on duplicate config claim")
			}
		}()
		reg := settings.NewRegistry()
		reg.Register(settings.Leaf{Category: nav.SettingsGeneral, ID: "a", Title: "Alpha", Claims: []string{"agent"}})
		reg.Register(settings.Leaf{Category: nav.SettingsSystem, ID: "b", Title: "Beta", Claims: []string{"agent"}})
	})

	// Duplicate OPEN_VIEW must panic at init.
	t.Run("duplicate_open_view_panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("expected Register to panic on duplicate OPEN_VIEW")
			}
		}()
		reg := settings.NewRegistry()
		reg.Register(settings.Leaf{Category: nav.SettingsGeneral, ID: "a", Title: "Alpha", OpenViews: []string{"doctor"}})
		reg.Register(settings.Leaf{Category: nav.SettingsSystem, ID: "b", Title: "Beta", OpenViews: []string{"doctor"}})
	})

	// '&' in title must panic at init.
	t.Run("ampersand_title_panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("expected Register to panic on '&' title")
			}
		}()
		reg := settings.NewRegistry()
		reg.Register(settings.Leaf{Category: nav.SettingsSecurity, ID: "sec", Title: "Identity & Security"})
	})
}

func TestWayOutSingleOwnerPartitioning(t *testing.T) {
	sections := []*configv1.Section{
		{Key: "general", Area: true},
		{Key: "setup", Into: "general"},
		{Key: "terminal", Area: true},
		{Key: "proxy", Into: "terminal"},
		{Key: "providers", Area: true},
		{Key: "llamacpp", Into: "providers"},
		{Key: "language", Into: "general"},
		{Key: "extensions.myext", Parent: "extensions"},
		{Key: "future_feature", Area: true, Title: "Future"},
	}
	allSettings := []*configv1.Setting{
		{Key: "general.timezone", Section: "general"},
		{Key: "setup.mode", Section: "setup"},
		{Key: "language.use", Section: "language"},
		{Key: "agent.max_steps", Section: "agent"},
		{Key: "agent.personalities", Section: "agent"},
		{Key: "agent.model", Section: "agent"},
		{Key: "auxiliary.goal_judge.model", Section: "auxiliary"},
		{Key: "auxiliary.weekly_meeting_summary.model", Section: "auxiliary"},
		{Key: "terminal.shell", Section: "terminal"},
		{Key: "proxy.enabled", Section: "proxy"},
		{Key: "llamacpp.port", Section: "llamacpp"},
		{Key: "tools.worktrees.root", Section: "tools.worktrees"},
		{Key: "tools.mcp.timeout", Section: "tools.mcp"},
		{Key: "extensions.myext.enabled", Section: "extensions.myext"},
		{Key: "future_feature.enabled", Section: "future_feature"},
		{Key: "mystery_orphan.flag", Section: "mystery_orphan"},
		// Must be excluded:
		{Key: "internal.secret", Section: "general", Internal: true},
		{Key: "agent.provider", Section: "agent", CoveredBy: "agent.model"},
		{Key: "providers.openai.api_key", Section: "providers", EntryOf: "providers"},
	}

	part := settings.DefaultRegistry.PartitionSettings(sections, allSettings)

	// Verify single-owner uniqueness across all partitioned leaves.
	ownerOf := map[string]string{}
	for leafKey, list := range part.ByLeaf {
		for _, st := range list {
			if prev, dup := ownerOf[st.GetKey()]; dup {
				t.Fatalf("setting %q owned by both %q and %q", st.GetKey(), prev, leafKey)
			}
			ownerOf[st.GetKey()] = leafKey
		}
	}

	wantOwners := map[string]string{
		"general.timezone":                       "general.preferences",
		"setup.mode":                             "general.setup",
		"language.use":                           "general.preferences",
		"agent.max_steps":                        "general.defaults",
		"agent.personalities":                    "security.profiles",
		"agent.model":                            "integrations.providers",
		"auxiliary.goal_judge.model":             "general.defaults",
		"auxiliary.weekly_meeting_summary.model": "integrations.meetings",
		"terminal.shell":                         "security.sandbox",
		"proxy.enabled":                          "security.egress",
		"llamacpp.port":                          "integrations.providers",
		"tools.worktrees.root":                   "general.defaults",
		"tools.mcp.timeout":                      "extensions.mcp",
		"extensions.myext.enabled":               "extensions.plugins",
		"future_feature.enabled":                 "system.future_feature",
		"mystery_orphan.flag":                    "system.other",
	}
	for k, want := range wantOwners {
		if got := ownerOf[k]; got != want {
			t.Errorf("ownerOf[%q] = %q, want %q", k, got, want)
		}
	}
	for _, excluded := range []string{"internal.secret", "agent.provider", "providers.openai.api_key"} {
		if got, ok := ownerOf[excluded]; ok {
			t.Errorf("excluded setting %q was unexpectedly assigned to %q", excluded, got)
		}
	}
}

func TestSettingsViewAndKeybindingsEndToEnd(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("ICEBATH_HOME", filepath.Join(dir, ".icebath"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, ".local", "state"))
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, filepath.Join(dir, "server"), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	wrap := func(route nav.Route, vp style.Size) element.Node {
		return element.Provide(component.KeyBindings, runtime.Keys.Map(),
			element.Provide(keys.Current, runtime.Keys,
				settings.View(settings.ViewProps{
					Runtime:     runtime,
					Viewport:    vp,
					Route:       route,
					ReturnLabel: "Chat",
					OnReturn:    func() {},
				}),
			),
		)
	}

	// 1. Wide 144x44 renders permanent 2-level Tree with sticky filter + all 6 one-word categories (scrolling reveals SYSTEM) + Keybindings editor.
	h := utility.Render(t, wrap(nav.SettingsRoute(nav.SettingsGeneral, "preferences", "", ""), style.Size{W: 144, H: 44}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
	})
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "settings-tree-filter"})) > 0 && len(h.Find(utility.Query{Text: "Keybindings"})) > 0
	}, 15*time.Second)
	scr := h.Screen().String()
	for _, cat := range []string{"GENERAL", "SECURITY", "INTEGRATIONS", "EXTENSIONS"} {
		if !strings.Contains(scr, cat) {
			t.Fatalf("wide Settings tree missing category %q:\n%s", cat, scr)
		}
	}
	if strings.Contains(scr, "Edit config.yaml") {
		t.Fatalf("raw YAML editor must only appear in System / Config, not General / Preferences")
	}
	// Wheel scroll inside the left tree rail reveals DATA and SYSTEM while keeping filter input pinned!
	for range 8 {
		h.Wheel(style.Point{X: 8, Y: 20}, style.Point{Y: 3})
	}
	h.WaitFor(func() bool {
		s := h.Screen().String()
		return strings.Contains(s, "DATA") && strings.Contains(s, "SYSTEM") && strings.Contains(s, "Filter...")
	}, 5*time.Second)

	// 2. KeybindingsPanel live rebind persists to client-local keys.Service and updates UI cleanly.
	if err := runtime.Keys.Set(keys.CmdPalette, []string{"ctrl+p"}); err != nil {
		t.Fatalf("runtime.Keys.Set: %v", err)
	}
	hRebound := utility.Render(t, wrap(nav.SettingsRoute(nav.SettingsGeneral, "preferences", "", ""), style.Size{W: 144, H: 44}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
	})
	hRebound.WaitFor(func() bool {
		return strings.Contains(hRebound.Screen().String(), "Ctrl+P")
	}, 5*time.Second)
	if err := runtime.Keys.Reset(keys.CmdPalette); err != nil {
		t.Fatalf("runtime.Keys.Reset: %v", err)
	}

	// 3. Integrations / Providers renders cleanly inline with zero double sidebar and zero '&' headers.
	hProv := utility.Render(t, wrap(nav.SettingsRoute(nav.SettingsIntegrations, "providers", "", ""), style.Size{W: 144, H: 44}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
	})
	hProv.WaitFor(func() bool {
		s := hProv.Screen().String()
		return strings.Contains(s, "Providers") && strings.Contains(s, "Aliases") && len(hProv.Find(utility.Query{ID: "providers-tabs-providers"})) > 0
	}, 15*time.Second)
	provScr := hProv.Screen().String()
	if strings.Contains(provScr, "Providers & routing") || strings.Contains(provScr, "Usage & cost") {
		t.Fatalf("Integrations / Providers rendered legacy inner sidebar:\n%s", provScr)
	}

	// 4. System / Config exposes raw file editors + EnvironmentPanel.
	hCfg := utility.Render(t, wrap(nav.SettingsRoute(nav.SettingsSystem, "config", "", ""), style.Size{W: 144, H: 44}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
	})
	hCfg.WaitFor(func() bool {
		return len(hCfg.Find(utility.Query{ID: "env-edit-yaml"})) > 0 && len(hCfg.Find(utility.Query{ID: "env-edit-env"})) > 0
	}, 15*time.Second)

	// 5. Compact 80x24 renders Select + Filter cleanly without panicking or losing access to leaves.
	hCompact := utility.Render(t, wrap(nav.SettingsRoute(nav.SettingsGeneral, "preferences", "", ""), style.Size{W: 80, H: 24}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 80, H: 24}, Theme: theme.Dark},
	})
	hCompact.WaitFor(func() bool {
		return len(hCompact.Find(utility.Query{ID: "settings-compact-leaf"})) > 0 && len(hCompact.Find(utility.Query{ID: "settings-compact-filter"})) > 0
	}, 15*time.Second)
}
