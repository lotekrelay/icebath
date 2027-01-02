package nav_test

import (
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestResolveOpenViewAll127Keys(t *testing.T) {
	cases := []struct {
		target   string
		arg      string
		wantView nav.ViewID
		wantCat  nav.SettingsCategory
		wantLeaf string
		wantTab  string
	}{
		// Conversations:Chat (7)
		{"resume", "", nav.ViewConversations, "", "chat", ""},
		{"search", "foo", nav.ViewConversations, "", "chat", ""},
		{"queue", "", nav.ViewConversations, "", "chat", ""},
		{"model", "", nav.ViewConversations, "", "chat", ""},
		{"context", "", nav.ViewConversations, "", "chat", ""},
		{"history", "", nav.ViewConversations, "", "chat", ""},
		{"reasoning", "", nav.ViewConversations, "", "chat", ""},

		// Conversations:Rooms / Bots / Meetings (3)
		{"rooms", "", nav.ViewConversations, "", "rooms", ""},
		{"bots", "", nav.ViewConversations, "", "bots", ""},
		{"meet", "", nav.ViewConversations, "", "meetings", ""},

		// Work (10)
		{"kanban", "", nav.ViewWork, "", "boards", "kanban"},
		{"swarms", "", nav.ViewWork, "", "boards", "swarms"},
		{"projects", "", nav.ViewWork, "", "projects", ""},
		{"project", "p1", nav.ViewWork, "", "projects", ""},
		{"verify", "", nav.ViewWork, "", "projects", "verify"},
		{"worktree", "main", nav.ViewWork, "", "files", "worktrees"},
		{"worktrees", "", nav.ViewWork, "", "files", "worktrees"},
		{"rollback", "", nav.ViewWork, "", "checkpoints", ""},
		{"goals", "", nav.ViewWork, "", "goals", ""},
		{"goal", "g1", nav.ViewWork, "", "goals", ""},

		// Automations (7)
		{"cron", "", nav.ViewAutomations, "", "schedules", ""},
		{"inbox", "", nav.ViewAutomations, "", "schedules", "inbox"},
		{"loops", "", nav.ViewAutomations, "", "loops", ""},
		{"loop", "", nav.ViewAutomations, "", "loops", ""},
		{"heartbeat", "", nav.ViewAutomations, "", "loops", ""},
		{"webhooks", "", nav.ViewAutomations, "", "webhooks", ""},
		{"batch", "", nav.ViewAutomations, "", "batches", ""},

		// Activity (7)
		{"runs", "", nav.ViewActivity, "", "overview", "runs"},
		{"services", "", nav.ViewActivity, "", "overview", "services"},
		{"deliveries", "", nav.ViewActivity, "", "overview", "deliveries"},
		{"teams-pipeline", "", nav.ViewActivity, "", "overview", "teams-pipeline"},
		{"agents", "", nav.ViewActivity, "", "subagents", ""},
		{"processes", "", nav.ViewActivity, "", "processes", ""},
		{"logs", "", nav.ViewActivity, "", "logs", ""},

		// Overlays (4)
		{"setup", "", nav.ViewSettings, nav.SettingsGeneral, "setup", ""},
		{"pause", "", nav.ViewConversations, "", "chat", ""},
		{"desktop", "", nav.ViewActivity, "", "desktop", ""},
		{"connections", "", nav.ViewSettings, nav.SettingsExtensions, "mcp", "connections"},

		// Settings:General (12)
		{"settings", "", nav.ViewSettings, nav.SettingsGeneral, "preferences", ""},
		{"language", "", nav.ViewSettings, nav.SettingsGeneral, "preferences", ""},
		{"size", "", nav.ViewSettings, nav.SettingsGeneral, "defaults", ""},
		{"agent.quick_commands", "", nav.ViewSettings, nav.SettingsGeneral, "defaults", ""},
		{"voice", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"speech", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"speech.tts", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"speech.stt", "custom", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"speech.live", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"speech.wake", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"recognition", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},
		{"wake", "", nav.ViewSettings, nav.SettingsGeneral, "voice", ""},

		// Settings:Security (12)
		{"profiles", "", nav.ViewSettings, nav.SettingsSecurity, "profiles", ""},
		{"personality", "", nav.ViewSettings, nav.SettingsSecurity, "profiles", ""},
		{"agent.personalities", "", nav.ViewSettings, nav.SettingsSecurity, "profiles", ""},
		{"secrets", "", nav.ViewSettings, nav.SettingsSecurity, "credentials", ""},
		{"vault", "", nav.ViewSettings, nav.SettingsSecurity, "vault", ""},
		{"approvals", "", nav.ViewSettings, nav.SettingsSecurity, "approvals", ""},
		{"sandbox", "", nav.ViewSettings, nav.SettingsSecurity, "sandbox", ""},
		{"terminal", "", nav.ViewSettings, nav.SettingsSecurity, "sandbox", ""},
		{"egress", "", nav.ViewSettings, nav.SettingsSecurity, "egress", ""},
		{"security", "", nav.ViewSettings, nav.SettingsSecurity, "audit", ""},
		{"guard", "", nav.ViewSettings, nav.SettingsSecurity, "audit", ""},
		{"security-guidance", "", nav.ViewSettings, nav.SettingsSecurity, "audit", "guidance"},

		// Settings:Integrations (27 + peers:runs)
		{"providers", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "providers"},
		{"models", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "providers"},
		{"add", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "providers"},
		{"add-provider", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "providers"},
		{"templates", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "providers"},
		{"routing", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "providers"},
		{"llamacpp", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "local"},
		{"local", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "local"},
		{"catalog", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "local"},
		{"model-catalog", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "local"},
		{"codex", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "bridges"},
		{"codex-app", "foo", nav.ViewSettings, nav.SettingsIntegrations, "providers", "bridges"},
		{"acp", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "bridges"},
		{"agent.aliases", "", nav.ViewSettings, nav.SettingsIntegrations, "providers", "aliases"},
		{"chatapps", "", nav.ViewSettings, nav.SettingsIntegrations, "channels", ""},
		{"connector", "", nav.ViewSettings, nav.SettingsIntegrations, "channels", ""},
		{"pairing", "", nav.ViewSettings, nav.SettingsIntegrations, "channels", "pairing"},
		{"relay", "", nav.ViewSettings, nav.SettingsIntegrations, "relays", ""},
		{"signin_proxy", "", nav.ViewSettings, nav.SettingsIntegrations, "relays", ""},
		{"signin-proxy", "", nav.ViewSettings, nav.SettingsIntegrations, "relays", ""},
		{"peers", "", nav.ViewSettings, nav.SettingsIntegrations, "peers", ""},
		{"peers", "runs", nav.ViewActivity, "", "peers", ""},
		{"web", "", nav.ViewSettings, nav.SettingsIntegrations, "search", ""},
		{"images", "", nav.ViewSettings, nav.SettingsIntegrations, "media", "images"},
		{"videos", "", nav.ViewSettings, nav.SettingsIntegrations, "media", "videos"},
		{"generate.images", "sunset", nav.ViewSettings, nav.SettingsIntegrations, "media", "images"},
		{"generate.videos", "", nav.ViewSettings, nav.SettingsIntegrations, "media", "videos"},
		{"spotify", "", nav.ViewSettings, nav.SettingsIntegrations, "media", "playback"},

		// Settings:Extensions (13)
		{"tools", "", nav.ViewSettings, nav.SettingsExtensions, "tools", ""},
		{"tools.places", "", nav.ViewSettings, nav.SettingsExtensions, "tools", "places"},
		{"mcp", "", nav.ViewSettings, nav.SettingsExtensions, "mcp", ""},
		{"mcp-events", "", nav.ViewSettings, nav.SettingsExtensions, "mcp", "events"},
		{"lsp", "", nav.ViewSettings, nav.SettingsExtensions, "lsp", ""},
		{"browser", "", nav.ViewSettings, nav.SettingsExtensions, "browser", ""},
		{"computer", "", nav.ViewSettings, nav.SettingsExtensions, "desktop", ""},
		{"skills", "", nav.ViewSettings, nav.SettingsExtensions, "skills", ""},
		{"curator", "", nav.ViewSettings, nav.SettingsExtensions, "skills", "curator"},
		{"design", "", nav.ViewSettings, nav.SettingsExtensions, "skills", "design"},
		{"hooks", "", nav.ViewSettings, nav.SettingsExtensions, "hooks", ""},
		{"nemorelay", "", nav.ViewSettings, nav.SettingsExtensions, "hooks", "nemo"},
		{"extensions", "", nav.ViewSettings, nav.SettingsExtensions, "plugins", ""},

		// Settings:Data (11)
		{"memory", "", nav.ViewSettings, nav.SettingsData, "memory", ""},
		{"journey", "", nav.ViewSettings, nav.SettingsData, "memory", "journey"},
		{"storage", "", nav.ViewSettings, nav.SettingsData, "storage", ""},
		{"autoprune", "", nav.ViewSettings, nav.SettingsData, "storage", ""},
		{"disk-cleanup", "", nav.ViewSettings, nav.SettingsData, "storage", "cleanup"},
		{"trajectory", "", nav.ViewSettings, nav.SettingsData, "storage", "trajectory"},
		{"backup", "", nav.ViewSettings, nav.SettingsData, "backups", ""},
		{"snapshot", "", nav.ViewSettings, nav.SettingsData, "backups", ""},
		{"migrate", "", nav.ViewSettings, nav.SettingsData, "migration", ""},
		{"insights", "", nav.ViewSettings, nav.SettingsData, "usage", ""},
		{"usage", "", nav.ViewSettings, nav.SettingsData, "usage", ""},

		// Settings:System (14)
		{"server", "", nav.ViewSettings, nav.SettingsSystem, "server", ""},
		{"service", "", nav.ViewSettings, nav.SettingsSystem, "server", ""},
		{"daemon", "", nav.ViewSettings, nav.SettingsSystem, "server", ""},
		{"webapp", "", nav.ViewSettings, nav.SettingsSystem, "server", "webapp"},
		{"programs", "", nav.ViewSettings, nav.SettingsSystem, "packages", ""},
		{"path", "", nav.ViewSettings, nav.SettingsSystem, "packages", "path"},
		{"update", "", nav.ViewSettings, nav.SettingsSystem, "updates", ""},
		{"uninstall", "", nav.ViewSettings, nav.SettingsSystem, "updates", "uninstall"},
		{"doctor", "", nav.ViewSettings, nav.SettingsSystem, "diagnostics", ""},
		{"system", "", nav.ViewSettings, nav.SettingsSystem, "diagnostics", "status"},
		{"debug", "", nav.ViewSettings, nav.SettingsSystem, "diagnostics", "debug"},
		{"monitoring", "", nav.ViewSettings, nav.SettingsSystem, "telemetry", ""},
		{"langfuse", "", nav.ViewSettings, nav.SettingsSystem, "telemetry", ""},
		{"environment", "", nav.ViewSettings, nav.SettingsSystem, "config", ""},
	}
	if len(cases) != 128 { // 127 unique keys + peers(arg=runs)
		t.Fatalf("expected 128 test cases (127 keys + peers:runs), got %d", len(cases))
	}
	for _, tc := range cases {
		got := nav.ResolveOpenView(tc.target, tc.arg)
		if got.EffectiveView() != tc.wantView || got.Category != tc.wantCat || got.EffectiveLeaf() != tc.wantLeaf || got.Tab != tc.wantTab {
			t.Errorf("ResolveOpenView(%q, %q) = {View:%q Cat:%q Leaf:%q Tab:%q}, want {View:%q Cat:%q Leaf:%q Tab:%q}",
				tc.target, tc.arg, got.EffectiveView(), got.Category, got.EffectiveLeaf(), got.Tab,
				tc.wantView, tc.wantCat, tc.wantLeaf, tc.wantTab)
		}
	}
}

func TestNoAmpersandsInNavTitles(t *testing.T) {
	for _, cv := range nav.Canvases {
		if strings.Contains(cv.Title, "&") {
			t.Errorf("Canvas title contains '&': %q", cv.Title)
		}
	}
	for _, cat := range nav.SettingsCategories {
		if strings.Contains(cat.Title, "&") {
			t.Errorf("Settings category title contains '&': %q", cat.Title)
		}
	}
	for _, e := range nav.PaletteEntries {
		if strings.Contains(e.Title, "&") || strings.Contains(e.Group, "&") {
			t.Errorf("PaletteEntry %q contains '&' in title/group (%q / %q)", e.ID, e.Title, e.Group)
		}
	}
}

func TestStackPushReplaceResetPop(t *testing.T) {
	s := nav.NewStack(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
	if s.CanPop() {
		t.Fatalf("fresh stack should not be poppable")
	}
	s = s.Push(nav.CanvasRoute(nav.ViewWork, "boards", "kanban", "kanban", ""))
	if !s.CanPop() || s.OriginLabel() != "Chat" {
		t.Fatalf("after Push Work: CanPop=%v Origin=%q", s.CanPop(), s.OriginLabel())
	}
	// Replace keeps origin intact.
	s = s.Replace(nav.CanvasRoute(nav.ViewWork, "projects", "", "projects", ""))
	if s.OriginLabel() != "Chat" || s.Current().EffectiveLeaf() != "projects" {
		t.Fatalf("after Replace: Origin=%q Leaf=%q", s.OriginLabel(), s.Current().EffectiveLeaf())
	}
	// Push Settings from Work.
	s = s.Push(nav.SettingsRoute(nav.SettingsGeneral, "defaults", "kanban", ""))
	if s.OriginLabel() != "Work" {
		t.Fatalf("after Push Settings from Work: Origin=%q, want Work", s.OriginLabel())
	}
	// Pop returns to Work:projects.
	var ok bool
	s, ok = s.Pop()
	if !ok || s.Current().EffectiveView() != nav.ViewWork || s.Current().EffectiveLeaf() != "projects" {
		t.Fatalf("after Pop: ok=%v cur=%+v", ok, s.Current())
	}
	// Reset clears stack.
	s = s.Reset(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
	if s.CanPop() {
		t.Fatalf("Reset must clear back stack")
	}
}

func TestCommandPaletteFixedGeometryCanvasesSettingsAndConfigSearch(t *testing.T) {
	var routed nav.Route
	shell := rt.ShellSnapshot{
		ConfigSettings: []*configv1.Setting{
			{Key: "agent.max_steps", Section: "agent", Title: "Max steps", Description: "Maximum steps per turn"},
		},
		SlashCommands: []*slashv1.Command{
			{Name: "compact", Help: "Compact the current conversation"},
		},
	}

	wrap := func(p nav.PaletteProps) element.Node {
		return element.Provide(component.KeyBindings, keys.DefaultMap(), nav.CommandPalette(p))
	}

	// Empty All browse shows CANVASES (4) + SETTINGS (6) immediately above the fold.
	h := utility.Render(t, wrap(nav.PaletteProps{
		Open:    state.Bind(true, func(bool) {}),
		Shell:   shell,
		OnRoute: func(r nav.Route) { routed = r },
	}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 40}, Theme: theme.Dark},
	})
	h.Advance(30 * time.Millisecond)
	palBrowse := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palBrowse.Y > 8 {
		t.Fatalf("expected top-anchored CommandPalette, got Y=%d", palBrowse.Y)
	}
	scr := h.Screen().String()
	for _, want := range []string{"CANVASES", "Conversations", "Work", "Automations", "Activity", "SETTINGS", "General", "Security", "Integrations", "Extensions", "Data", "System"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("expected %q visible above the fold on empty All browse:\n%s", want, scr)
		}
	}

	// Switch to Settings tab (43 items): height and Y MUST stay identical!
	h.Click(h.Get(utility.Query{ID: "pal-scope-settings"}))
	h.Advance(30 * time.Millisecond)
	palSettings := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palSettings.H != palBrowse.H || palSettings.Y != palBrowse.Y || palSettings.W != palBrowse.W {
		t.Fatalf("palette resized on Settings tab: browse=%+v settings=%+v", palBrowse, palSettings)
	}

	// Mouse wheel scrolls without changing dialog height or Y.
	h.Wheel(style.Point{X: palSettings.X + palSettings.W/2, Y: palSettings.Y + palSettings.H/2}, style.Point{Y: 6})
	h.Advance(30 * time.Millisecond)
	palScrolled := h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palScrolled.H != palBrowse.H || palScrolled.Y != palBrowse.Y {
		t.Fatalf("palette jumped during mouse wheel scroll: before=%+v after=%+v", palBrowse, palScrolled)
	}

	// 0ms local ConfigService search jumps straight to the owning Settings leaf & key.
	h2 := utility.Render(t, wrap(nav.PaletteProps{
		Open:         state.Bind(true, func(bool) {}),
		InitialQuery: "max_steps",
		Shell:        shell,
		OnRoute:      func(r nav.Route) { routed = r },
	}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 40}, Theme: theme.Dark},
	})
	h2.Advance(30 * time.Millisecond)
	if len(h2.Find(utility.Query{Text: "Max steps"})) == 0 {
		t.Fatalf("expected 0ms local ConfigIndex hit 'Max steps':\n%s", h2.Screen().String())
	}
	h2.Press("enter")
	h2.Advance(20 * time.Millisecond)
	if routed.View != nav.ViewSettings || routed.Category != nav.SettingsGeneral || routed.Leaf != "defaults" || routed.Target != "agent.max_steps" {
		t.Fatalf("config key jump routed to %+v, want Settings General/defaults target=agent.max_steps", routed)
	}

	// Zero matches preserves exact fixed height & Y.
	h3 := utility.Render(t, wrap(nav.PaletteProps{
		Open:         state.Bind(true, func(bool) {}),
		InitialQuery: "zzzz_no_such_command_xyz",
		Shell:        shell,
	}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 40}, Theme: theme.Dark},
	})
	h3.Advance(30 * time.Millisecond)
	palEmpty := h3.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
	if palEmpty.H != palBrowse.H || palEmpty.Y != palBrowse.Y {
		t.Fatalf("palette collapsed on empty search: browse=%+v empty=%+v", palBrowse, palEmpty)
	}

	// Leading '/' boosts /Commands non-destructively without changing scope, and deleting '/' restores All browse!
	h4 := utility.Render(t, wrap(nav.PaletteProps{
		Open:  state.Bind(true, func(bool) {}),
		Shell: shell,
	}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 40}, Theme: theme.Dark},
	})
	h4.Advance(30 * time.Millisecond)
	h4.Type("/comp")
	h4.Advance(30 * time.Millisecond)
	if len(h4.Find(utility.Query{Text: "/compact"})) == 0 {
		t.Fatalf("expected '/comp' to surface '/compact':\n%s", h4.Screen().String())
	}
	for range 5 {
		h4.Press("backspace")
	}
	h4.Advance(30 * time.Millisecond)
	if len(h4.Find(utility.Query{Text: "CANVASES"})) == 0 {
		t.Fatalf("expected Backspace after '/comp' to restore CANVASES browse (non-destructive scope):\n%s", h4.Screen().String())
	}
}
