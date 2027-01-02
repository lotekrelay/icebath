package tui_test

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestAll76OpenViewTargets(t *testing.T) {
	targets := []string{
		"resume", "search", "queue", "agents",
		"settings", "setup", "server", "system", "daemon", "doctor", "programs", "update", "backup", "snapshot", "migrate", "language", "voice", "profiles",
		"model", "providers", "llamacpp",
		"kanban", "projects", "goals", "verify",
		"cron", "loops", "webhooks", "runs", "batch",
		"rooms", "chatapps", "pairing", "bots",
		"tools", "mcp", "mcp-events", "connections", "lsp", "sandbox",
		"skills", "curator", "design", "memory", "journey", "hooks", "extensions", "pets", "hatch",
		"browser", "computer", "desktop", "web", "images", "videos", "meet", "spotify", "teams-pipeline", "peers", "relay", "nemorelay",
		"approvals", "security", "security-guidance", "egress", "vault", "secrets",
		"logs", "processes", "services", "monitoring", "langfuse", "insights", "size", "storage", "autoprune", "rollback", "trajectory", "disk-cleanup", "debug",
	}
	for _, tgt := range targets {
		r := nav.ResolveOpenView(tgt, "")
		if r.View == "" || r.Section == "" {
			t.Fatalf("target %q resolved to empty view/section: %+v", tgt, r)
		}
	}
}

func savePNG(t *testing.T, h *utility.Harness, dir, name string) {
	t.Helper()
	// Park cursor on neutral header spacer so previous click coordinates don't leave accidental hover highlights.
	w := h.Screen().Size.W
	h.MoveMouse(style.Point{X: w / 2, Y: 1})
	h.Advance(16 * time.Millisecond)
	savePNGKeepCursor(t, h, dir, name)
}

func savePNGKeepCursor(t *testing.T, h *utility.Harness, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	fb := h.Root().Image(image.Pt(10, 20))
	out := filepath.Join(dir, name)
	f, err := os.Create(out)
	if err != nil {
		t.Fatalf("create %s: %v", out, err)
	}
	defer f.Close()
	if err := png.Encode(f, fb); err != nil {
		t.Fatalf("encode %s: %v", out, err)
	}
}

func clickID(t *testing.T, h *utility.Harness, id string) {
	t.Helper()
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: id})) > 0
	}, 4*time.Second)
	el := h.Get(utility.Query{ID: id})
	h.Click(el)
	h.Advance(60 * time.Millisecond)
}

func TestRealE2ETextModeVisualQA(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Boot a REAL isolated in-process icebath-server so every RPC, follower, and setting runs live!
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	// Seed realistic recent sessions into shell view while keeping live server connected
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				KittyGraphics: false, // STRICT TEXT MODE FIRST
				RoundedCaps:   false,
				MouseSGR:      true,
				UnicodeCore:   true,
			},
		},
	})

	// Wait for initial server hydration (sessions + slash commands)
	h.Advance(250 * time.Millisecond)
	runtime.SeedShellFixture(func(s *rt.ShellSnapshot) {
		if len(s.Sessions) == 0 {
			now := time.Now()
			s.Sessions = []*sessionsv1.Session{
				{Id: "sess-1", Title: "refactor-device-bridge", Messages: 24, Updated: timestamppb.New(now.Add(-2 * time.Minute))},
				{Id: "sess-2", Title: "config-schema-hierarchy", Messages: 12, Updated: timestamppb.New(now.Add(-1 * time.Hour))},
				{Id: "sess-3", Title: "voice-duplex-oscilloscope", Messages: 9, Updated: timestamppb.New(now.Add(-26 * time.Hour))},
			}
		}
	})
	h.Advance(150 * time.Millisecond)

	// 01. Welcome Hero (Dark, Text Mode — capture 3 calm animation frames across 2.4s steps to verify subtle motion!)
	savePNG(t, h, qaDir, "01_welcome_dark.png")
	h.Advance(2400 * time.Millisecond)
	savePNG(t, h, qaDir, "01b_welcome_dark_frame2.png")
	h.Advance(2400 * time.Millisecond)
	savePNG(t, h, qaDir, "01c_welcome_dark_frame3.png")

	// 02. Welcome Hero (Light, Text Mode via Alt+T theme shortcut)
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "02_welcome_light.png")

	// Toggle back to Dark
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)

	// 03. Command Palette (Ctrl+K)
	clickID(t, h, "hdr-search")
	savePNG(t, h, qaDir, "03_palette_dark.png")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// 04. Keyboard Shortcuts Dialog (?)
	clickID(t, h, "hdr-help")
	savePNG(t, h, qaDir, "04_shortcuts_dark.png")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// 05. System -> Settings (unified grouped System sidebar + category Select + Theme Select + Dynamic Dark/Light/System + Searchable Timezone Select!)
	clickID(t, h, "hdr-search")
	h.Type("Settings")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "cfg-raw-yaml"})) > 0 &&
			len(h.Find(utility.Query{ID: "settings-theme"})) > 0 &&
			len(h.Find(utility.Query{ID: "settings-theme-system"})) > 0 &&
			len(h.Find(utility.Query{ID: "set-names-general.timezone"})) > 0 &&
			len(h.Find(utility.Query{Text: "Loading settings..."})) == 0 &&
			len(h.Find(utility.Query{ID: "settings-compact-sec"})) > 0
	}, 6*time.Second)
	for _, banned := range []string{"First-run setup", "Sign-in proxy", "Agent & Models", "Tools & Capabilities", "Safety & Secrets", "Voice & Media", "Sessions & Channels", "System & Advanced"} {
		if len(h.Find(utility.Query{Text: banned})) > 0 {
			t.Fatalf("banned/obsolete label %q must NOT appear in Settings sidebar", banned)
		}
	}
	for _, expected := range []string{"SECURITY", "HEALTH & OPS", "STORAGE & UNDO", "PREFERENCES"} {
		if len(h.Find(utility.Query{Text: expected})) == 0 {
			t.Fatalf("expected clean System workspace group %q", expected)
		}
	}
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "05_settings_config_dark.png")

	// Verify General -> Theme variant switches cleanly across Light, System, and Dark!
	clickID(t, h, "settings-theme-light")
	h.Advance(60 * time.Millisecond)
	clickID(t, h, "settings-theme-system")
	h.Advance(60 * time.Millisecond)
	clickID(t, h, "settings-theme-dark")
	h.Advance(60 * time.Millisecond)

	// Verify clicking @default header link navigates to Profiles!
	clickID(t, h, "hdr-profile")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "prof-new-input"})) > 0
	}, 5*time.Second)
	h.Advance(80 * time.Millisecond)

	// 05c. Verify Settings Search (ConfigService.Find) -> return to Settings -> type "browser" -> click result -> lands on Browser page!
	clickID(t, h, "ws-sys-config")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "settings-search"})) > 0
	}, 5*time.Second)
	clickID(t, h, "settings-search")
	h.Type("browser")
	h.Advance(250 * time.Millisecond)
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "cfg-hit-0"})) > 0
	}, 5*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "05b_settings_search_dark.png")

	// Click the Browser search result (verify it ACTUALLY navigates to Browser and does NOT bounce back to General!)
	clickID(t, h, "cfg-hit-0")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Location"})) > 0 && len(h.Find(utility.Query{Text: "Engine"})) > 0
	}, 5*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "05c_settings_browser_dark.png")

	// 06. Unified Settings -> Server (separate Connection card + Server controls card with 2 rows!)
	clickID(t, h, "hdr-server")
	time.Sleep(200 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	clickID(t, h, "device-mode-ask")
	h.Advance(100 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Server controls"})) == 0 || len(h.Find(utility.Query{Text: "Pause activity"})) == 0 {
		t.Fatalf("expected separate Share link and Pause activity rows under Server controls heading")
	}
	savePNG(t, h, qaDir, "06_settings_server_device_dark.png")

	// Dismiss transient info toast cleanly before next view
	h.Advance(5 * time.Second)

	// 07. Unified Settings -> Light theme
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "07_settings_server_light.png")
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)

	// 08. Unified Settings -> Doctor (jump via palette -> run real DoctorService.Run and wait for summary!)
	clickID(t, h, "hdr-search")
	h.Type("Doctor")
	h.Press("enter")
	h.Advance(150 * time.Millisecond)
	clickID(t, h, "doctor-run")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Running diagnostics..."})) == 0 && len(h.Find(utility.Query{Text: "good"})) > 0
	}, 25*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "08_settings_doctor_dark.png")

	// 09. Models -> Unified Remote Providers (loading spinner + loaded directory) -> SplitButton Popover + API Key Dialog -> Local Runtime & Catalog
	clickID(t, h, "hdr-search")
	h.Type("Models")
	h.Press("enter")
	h.Advance(16 * time.Millisecond)
	savePNG(t, h, qaDir, "09a_models_loading_dark.png")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Loading providers..."})) == 0 && len(h.Find(utility.Query{ID: "models-tree"})) > 0
	}, 6*time.Second)
	h.Advance(100 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "models-tree"})) == 0 {
		t.Fatalf("expected uniform component.Tree (models-tree) with Providers and Local folders")
	}
	if len(h.Find(utility.Query{Text: "Providers"})) == 0 || len(h.Find(utility.Query{Text: "Local"})) == 0 {
		t.Fatalf("expected Providers and Local tree folder labels in Models sidebar")
	}
	savePNG(t, h, qaDir, "09_models_providers_dark.png")
	if len(h.Find(utility.Query{ID: "models-add-prov"})) > 0 {
		clickID(t, h, "models-add-prov")
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{ID: "spec-signin-anthropic-more"})) > 0 || len(h.Find(utility.Query{Text: "▾"})) > 0
		}, 6*time.Second)
	}

	moreTarget := h.Find(utility.Query{ID: "spec-signin-anthropic-more"})
	if len(moreTarget) == 0 {
		moreTarget = h.Find(utility.Query{Text: "▾"})
	}
	if len(moreTarget) > 0 {
		h.Click(moreTarget[0])
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{ID: "spec-signin-anthropic-popover"})) > 0
		}, 3*time.Second)
		h.Advance(100 * time.Millisecond)
		savePNG(t, h, qaDir, "09c_models_split_popover_dark.png")

		// Anthropic popover exposes server-provided sign-in methods plus API key / env / command options.
		if len(h.Find(utility.Query{Text: "Claude subscription"})) == 0 ||
			len(h.Find(utility.Query{Text: "Add API key"})) == 0 ||
			len(h.Find(utility.Query{Text: "Use environment variable"})) == 0 ||
			len(h.Find(utility.Query{Text: "Use key command"})) == 0 {
			t.Fatalf("expected Anthropic popover options: Claude subscription, Add API key, Use environment variable, Use key command")
		}
		for range 4 {
			h.Press("down")
			h.Advance(40 * time.Millisecond)
		}
		h.Press("enter")
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{ID: "models-connect-dialog"})) > 0
		}, 3*time.Second)
		h.Advance(100 * time.Millisecond)
		savePNG(t, h, qaDir, "09d_models_add_key_dialog_dark.png")
		h.Press("esc")
		h.Advance(100 * time.Millisecond)
	}

	runtimeNodes := h.Find(utility.Query{Text: "Runtime"})
	if len(runtimeNodes) == 0 {
		t.Fatalf("expected Runtime leaf under Local folder in Models tree")
	}
	h.Click(runtimeNodes[0])
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "System memory"})) > 0 || len(h.Find(utility.Query{Text: "No local models downloaded"})) > 0
	}, 6*time.Second)
	h.Advance(100 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "(llama.cpp)"})) > 0 {
		t.Fatalf("Local Runtime header must NOT include '(llama.cpp)'")
	}
	savePNG(t, h, qaDir, "10_models_local_dark.png")

	catalogNodes := h.Find(utility.Query{Text: "Catalog"})
	if len(catalogNodes) == 0 {
		t.Fatalf("expected Catalog leaf under Local folder in Models tree")
	}
	h.Click(catalogNodes[0])
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "local-refresh"})) > 0
	}, 5*time.Second)
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "10b_models_catalog_dark.png")

	// 11. Spatial Kanban Board (via Ctrl+K -> Tasks, create a REAL task!)
	clickID(t, h, "hdr-search")
	h.Type("Tasks")
	h.Press("enter")
	time.Sleep(300 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "kanban-new-task"})) > 0 {
		h.Click(h.Get(utility.Query{ID: "kanban-new-task"}))
		h.Type("Audit Matrix text-mode contrast")
		clickID(t, h, "kanban-add-btn")
		time.Sleep(350 * time.Millisecond)
		h.Advance(150 * time.Millisecond)
	}
	savePNG(t, h, qaDir, "11_kanban_board_dark.png")
	if btns := h.Find(utility.Query{ID: "tk-mv-block"}); len(btns) > 0 {
		h.Click(btns[0])
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{ID: "kanban-move-reason"})) > 0
		}, 3*time.Second)
		h.Advance(100 * time.Millisecond)
		savePNG(t, h, qaDir, "11b_kanban_reason_modal_dark.png")
		h.Press("esc")
		h.Advance(100 * time.Millisecond)
	}

	// 12. Live Logs Console (via Ctrl+K -> Live logs)
	clickID(t, h, "hdr-search")
	h.Type("Live logs")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "logs-comp-select"})) > 0
	}, 5*time.Second)
	time.Sleep(350 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "12_console_logs_dark.png")

	// 12b. Console -> Storage tab
	clickID(t, h, "con-nav-storage")
	time.Sleep(250 * time.Millisecond)
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "12b_console_storage_dark.png")

	// 12c. Console -> Background services tab
	clickID(t, h, "con-nav-services")
	time.Sleep(250 * time.Millisecond)
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "12c_console_services_dark.png")

	// 13. Console -> Status tab (real StatusService.Report including tui client section via SidebarWorkbench!)
	clickID(t, h, "con-nav-status")
	time.Sleep(300 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "13_console_status_dark.png")

	// 14. Tools & MCP (via Ctrl+K -> Tools)
	clickID(t, h, "hdr-search")
	h.Type("Tools")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Loading tool groups..."})) == 0
	}, 5*time.Second)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "14_tools_mcp_dark.png")
	if len(h.Find(utility.Query{ID: "tools-nav-sandbox"})) > 0 {
		clickID(t, h, "tools-nav-sandbox")
		time.Sleep(250 * time.Millisecond)
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "14b_tools_sandbox_dark.png")
	}

	// 15. System -> Approvals & Security audit (via Ctrl+K -> Approvals)
	clickID(t, h, "hdr-search")
	h.Type("Approvals")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Approval mode"})) > 0
	}, 5*time.Second)
	if btns := h.Find(utility.Query{Text: "Always"}); len(btns) > 0 {
		h.Click(btns[0])
		time.Sleep(250 * time.Millisecond)
		h.Advance(100 * time.Millisecond)
	}
	savePNG(t, h, qaDir, "15_security_approvals_dark.png")
	clickID(t, h, "sec-audit")
	time.Sleep(250 * time.Millisecond)
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "15b_security_audit_dark.png")

	// 16. Capabilities -> Extensions & Skills (via Ctrl+K -> Extensions)
	clickID(t, h, "hdr-search")
	h.Type("Extensions")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "wig-enable-weather"})) > 0
	}, 5*time.Second)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "16_capabilities_extensions_dark.png")
	clickID(t, h, "cap-skills")
	time.Sleep(250 * time.Millisecond)
	h.Advance(120 * time.Millisecond)
	savePNG(t, h, qaDir, "16b_capabilities_skills_dark.png")

	// 17. Active Chat Full-Width Stream + Sidebar + Diff + Subagents + Queued Strip
	clickID(t, h, "hdr-ws-chat")
	runtime.SeedShellFixture(func(s *rt.ShellSnapshot) {
		now := time.Now()
		s.Sessions = []*sessionsv1.Session{
			{Id: "sess-1", Title: "refactor-device-bridge", Messages: 24, Updated: timestamppb.New(now.Add(-2 * time.Minute))},
			{Id: "sess-2", Title: "config-schema-hierarchy", Messages: 12, Updated: timestamppb.New(now.Add(-1 * time.Hour))},
			{Id: "sess-3", Title: "voice-duplex-oscilloscope", Messages: 9, Updated: timestamppb.New(now.Add(-26 * time.Hour))},
		}
	})
	tr := buildRichTranscript()
	runtime.SeedSessionFixture(func(s *rt.SessionSnapshot) {
		s.SessionID = "sess-1"
		s.Title = "refactor-device-bridge"
		s.Transcript = tr
		s.Busy = true
		s.Live = true
		s.Model = "claude-sonnet-4"
		s.Provider = "anthropic"
		s.Effort = "high"
		s.Speed = "fast"
		s.ContextUse = 62400
		s.ContextMax = 200000
		s.Activity = "Flowing..."
	})
	// Advance past any transient info toasts before capturing clean active chat screenshots
	// (Note: expired toast remains unread in notification history so we also visually verify the neutral centered unread dot!)
	h.Advance(5 * time.Second)
	h.Press("ctrl+b") // open collapsible Sessions sidebar
	h.Advance(150 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "composer-stop"})) == 0 {
		t.Fatalf("expected inline composer-stop icon while session is busy")
	}
	if len(h.Find(utility.Query{ID: "composer-activity-wave"})) == 0 {
		t.Fatalf("expected inline animated water/ice braille wave while session is busy")
	}
	if len(h.Find(utility.Query{Text: "Flowing..."})) > 0 {
		t.Fatalf("static Flowing... text must NOT appear in stream or composer")
	}
	if len(h.Find(utility.Query{ID: "side-sess-filter"})) == 0 {
		t.Fatalf("expected recessed Sessions filter input directly under Sessions header")
	}
	if len(h.Find(utility.Query{Text: "3 active"})) > 0 {
		t.Fatalf("useless '3 active · 0 archived' footer must NOT appear")
	}
	// Verify header mic icon is always visible (dim when voice is not yet enabled, opens Voice settings on click).
	if len(h.Find(utility.Query{ID: "hdr-voice"})) == 0 {
		t.Fatalf("expected always-discoverable header voice microphone icon (hdr-voice)")
	}
	savePNG(t, h, qaDir, "17_chat_active_stream_dark.png")

	// Advance 900ms to capture second animation phase of the inline water/ice braille breathing wave!
	h.Advance(900 * time.Millisecond)
	savePNG(t, h, qaDir, "17d_chat_active_wave_frame2.png")

	// 17b. Click vertical ellipsis (⋮) on active session to verify Pin / Clone / Copy / Export / Archive / Delete menu!
	if btns := h.Find(utility.Query{ID: "side-sess-menu-sess-1"}); len(btns) > 0 {
		h.Click(btns[0])
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{Text: "Clone session"})) > 0
		}, 3*time.Second)
		h.Advance(80 * time.Millisecond)
		savePNG(t, h, qaDir, "17b_chat_session_menu_dark.png")
		h.Press("esc")
		h.Advance(80 * time.Millisecond)
	}

	// 17e. Click header notification button (hdr-notifications) to verify Matrix Notification Center drawer opens cleanly!
	clickID(t, h, "hdr-notifications")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Notifications"})) > 0
	}, 3*time.Second)
	h.Advance(500 * time.Millisecond)
	savePNG(t, h, qaDir, "17e_notifications_drawer_dark.png")
	h.Press("esc")
	h.Advance(500 * time.Millisecond)

	// 17c. Active Chat Light mode verification (unified composer + inline wave + stop icon + unified sidebar rows + cleared unread dot)
	h.Press("alt+t")
	h.Advance(100 * time.Millisecond)
	savePNG(t, h, qaDir, "17c_chat_active_stream_light.png")
	h.Press("alt+t")
	h.Advance(100 * time.Millisecond)

	// 18. Active Chat + Enabled Header Voice Mic + Unified 7-Kind Prompt Dock (ZERO red VoiceHUD, ZERO Hearing · redundancy!)
	h.Press("ctrl+b") // close sidebar for full-width prompt dock
	runtime.Voice.SeedFixture(
		"HEARING",
		"verify every surface uses FramePad with zero borders on filled backgrounds",
		[]float64{0.2, 0.5, 0.85, 0.65, 0.4, 0.9, 0.7, 0.3, 0.55, 0.8, 0.45, 0.25},
	)
	beforeCfg := "server:\n  address: 127.0.0.1:7433\n  public_url: \"\"\n"
	afterCfg := "server:\n  address: 0.0.0.0:7433\n  public_url: \"https://icebath.internal\"\n"
	runtime.Prompts.SetSessionPrompts("sess-1", []*agentv1.Approval{
		{
			Id:       "appr-1",
			Title:    "Update remote server settings",
			Command:  "config.set server.public_url https://icebath.internal",
			Reason:   "Modifies profile network binding",
			Keys:     []string{"config:write"},
			Deadline: timestamppb.New(time.Now().Add(4 * time.Minute)),
			Edits: []*agentv1.Edit{
				{
					Path:   "profiles/default/config.yaml",
					Before: &beforeCfg,
					After:  &afterCfg,
				},
			},
		},
	}, &agentv1.Questions{
		Id: "q-batch-1",
		Questions: []*agentv1.Question{
			{
				Id:      "q1",
				Text:    "Apply this change to the default profile only?",
				Choices: []string{"Default profile only", "All profiles"},
			},
		},
	})
	h.Advance(150 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "hdr-voice"})) == 0 {
		t.Fatalf("expected header voice microphone icon (hdr-voice) when voice is enabled/active")
	}
	if len(h.Find(utility.Query{Text: "VOICE"})) > 0 || len(h.Find(utility.Query{Text: "HEARING"})) > 0 || len(h.Find(utility.Query{Text: "Hearing ·"})) > 0 {
		t.Fatalf("redundant VOICE/HEARING banner or composer prefix must NOT appear")
	}
	if len(h.Find(utility.Query{Text: "▲ 2"})) > 0 {
		t.Fatalf("cryptic header badge '▲ 2' must NOT appear; pending actions belong in the bell Notifications center")
	}
	if len(h.Find(utility.Query{Text: "Auto-denies in "})) == 0 {
		t.Fatalf("expected self-explanatory 'Auto-denies in ...' countdown label on Approval prompt")
	}
	savePNG(t, h, qaDir, "18_chat_voice_prompts_dark.png")

	// 18b. Open Notification Bell during active pending prompts to verify cohesive flat hairline drawer,
	// directly clickable Action required rows (untruncated!), per-item × dismiss, and section-level Clear!
	clickID(t, h, "hdr-notifications")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Action required"})) > 0
	}, 3*time.Second)
	h.Advance(120 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Esc to close"})) > 0 {
		t.Fatalf("redundant 'Esc to close' text must NOT appear in Notifications drawer")
	}
	if len(h.Find(utility.Query{Text: "Open in chat"})) > 0 {
		t.Fatalf("Action required rows should be directly clickable without redundant 'Open in chat' links")
	}
	if len(h.Find(utility.Query{Text: "Clear all"})) > 0 {
		t.Fatalf("ambiguous 'Clear all' label must NOT appear")
	}
	if len(h.Find(utility.Query{ID: "notif-clear-recent"})) == 0 {
		t.Fatalf("expected inline 'Clear' button on Recent section header")
	}
	if len(h.Find(utility.Query{ID: "notif-dismiss-0"})) == 0 {
		t.Fatalf("expected individual × dismiss trigger on clearable Recent notification row")
	}
	savePNG(t, h, qaDir, "18b_notifications_prompts_dark.png")

	// Also verify Light theme polarity on Notifications drawer!
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "18d_notifications_prompts_light.png")
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)

	// Verify individual × dismiss removes all clearable recent notices while keeping non-clearable Action required items intact!
	for range 10 {
		if len(h.Find(utility.Query{ID: "notif-dismiss-0"})) == 0 {
			break
		}
		clickID(t, h, "notif-dismiss-0")
		h.Advance(100 * time.Millisecond)
	}
	if len(h.Find(utility.Query{Text: "Action required"})) == 0 {
		t.Fatalf("dismissing recent notification must NEVER clear non-clearable Action required prompts")
	}
	if len(h.Find(utility.Query{ID: "notif-clear-recent"})) > 0 {
		t.Fatalf("Recent section Clear button should hide once all clearable recent notifications are dismissed")
	}
	savePNG(t, h, qaDir, "18c_notifications_actions_only_dark.png")
	h.Press("esc")
	h.Advance(100 * time.Millisecond)

	// Click Next ▸ on the prompt dock to visually verify the Questions prompt too!
	if len(h.Find(utility.Query{ID: "prompt-next"})) > 0 {
		clickID(t, h, "prompt-next")
		h.Advance(100 * time.Millisecond)
		savePNG(t, h, qaDir, "19_chat_prompt_questions_dark.png")
	}

	// 20. Compact 80x24 Terminal Stress Test (Active Chat + Voice HUD + Prompt Dock + Composer)
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "20_compact_80x24_dark.png")

	// Restore 144x44 and clear synthetic voice/prompts for remaining real domain views & modals
	h.Resize(style.Size{W: 144, H: 44})
	runtime.Voice.SeedFixture("", "", nil)
	runtime.Prompts.SetSessionPrompts("sess-1", nil, nil)
	h.Advance(150 * time.Millisecond)

	// 21. Rooms -> Rooms, New room modal, and live Gateway Chat apps
	clickID(t, h, "hdr-search")
	h.Type("Rooms")
	h.Press("enter")
	time.Sleep(350 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "21_rooms_dark.png")
	if len(h.Find(utility.Query{ID: "room-new-head"})) > 0 {
		clickID(t, h, "room-new-head")
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{ID: "rooms-create-modal"})) > 0
		}, 3*time.Second)
		h.Advance(100 * time.Millisecond)
		savePNG(t, h, qaDir, "21c_rooms_create_modal_dark.png")
		h.Press("esc")
		h.Advance(80 * time.Millisecond)
	}
	if len(h.Find(utility.Query{ID: "rooms-nav-chatapps"})) > 0 {
		clickID(t, h, "rooms-nav-chatapps")
		time.Sleep(300 * time.Millisecond)
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "21b_rooms_chatapps_dark.png")
	}

	// 22. Automation -> Cron jobs & Batches (via Ctrl+K -> Schedules)
	clickID(t, h, "hdr-search")
	h.Type("Schedules")
	h.Press("enter")
	time.Sleep(350 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "22_schedules_dark.png")
	if len(h.Find(utility.Query{ID: "auto-batch"})) > 0 {
		clickID(t, h, "auto-batch")
		time.Sleep(250 * time.Millisecond)
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "22b_automation_batches_dark.png")
	}
	// Light theme verification on Automation!
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "22c_automation_light.png")
	h.Press("alt+t")
	h.Advance(80 * time.Millisecond)

	// 23. Integrations -> Browser, Web search, Media generation, Model relay
	clickID(t, h, "hdr-search")
	h.Type("Browser")
	h.Press("enter")
	time.Sleep(350 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "23_integrations_dark.png")
	if len(h.Find(utility.Query{ID: "int-web"})) > 0 {
		clickID(t, h, "int-web")
		time.Sleep(250 * time.Millisecond)
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "23b_integrations_web_dark.png")
	}
	if len(h.Find(utility.Query{ID: "int-media"})) > 0 {
		clickID(t, h, "int-media")
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{Text: "Loading media generators..."})) == 0
		}, 8*time.Second)
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "23c_integrations_media_dark.png")
	}
	if len(h.Find(utility.Query{ID: "int-relay"})) > 0 {
		clickID(t, h, "int-relay")
		time.Sleep(250 * time.Millisecond)
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "23d_integrations_relay_dark.png")
	}

	// 24. Unified Settings -> Raw config.yaml Modal Editor
	clickID(t, h, "hdr-search")
	h.Type("Settings")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "cfg-raw-yaml"})) > 0
	}, 5*time.Second)
	clickID(t, h, "cfg-raw-yaml")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "settings-raw-dialog"})) > 0
	}, 5*time.Second)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "24_settings_raw_yaml_dark.png")
	h.Press("esc")
	h.Advance(100 * time.Millisecond)

	// 25. Capabilities -> Extensions -> Inline Enable disabled widget (NO disabled modal!) + Live Widget Dialog
	clickID(t, h, "hdr-search")
	h.Type("Extensions")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "wig-enable-weather"})) > 0
	}, 5*time.Second)
	h.Advance(150 * time.Millisecond)
	clickID(t, h, "wig-enable-weather")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "wig-open-weather"})) > 0
	}, 5*time.Second)
	if len(h.Find(utility.Query{ID: "widget-dialog"})) > 0 {
		t.Fatalf("clicking Enable on disabled weather widget must enable inline without opening a disabled modal")
	}
	h.Advance(5 * time.Second) // dismiss "Enabled weather" toast cleanly before screenshot
	clickID(t, h, "wig-open-weather")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "widget-dialog"})) > 0 || len(h.Find(utility.Query{ID: "wig-arg-open"})) > 0
	}, 5*time.Second)
	if len(h.Find(utility.Query{ID: "wig-arg-open"})) > 0 {
		clickID(t, h, "wig-arg-open")
		h.WaitFor(func() bool {
			return len(h.Find(utility.Query{ID: "widget-dialog"})) > 0
		}, 5*time.Second)
	}
	time.Sleep(500 * time.Millisecond)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "25_widget_dialog_dark.png")
	h.Press("esc")
	h.Advance(100 * time.Millisecond)

	// Verify Settings Search -> Widgets deep-link!
	clickID(t, h, "hdr-search")
	h.Type("Settings")
	h.Press("enter")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "settings-search"})) > 0
	}, 5*time.Second)
	clickID(t, h, "settings-search")
	h.Type("Fetch weather")
	h.Advance(350 * time.Millisecond) // fire search debounce on test clock
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{ID: "cfg-hit-0"})) > 0
	}, 5*time.Second)
	clickID(t, h, "cfg-hit-0")
	h.WaitFor(func() bool {
		return len(h.Find(utility.Query{Text: "Weather"})) > 0 && len(h.Find(utility.Query{ID: "cfg-hit-0"})) == 0
	}, 5*time.Second)
	h.Advance(150 * time.Millisecond)
	savePNG(t, h, qaDir, "25b_settings_widgets_dark.png")
}

func buildRichTranscript() *icebath.Transcript {
	var tr icebath.Transcript
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Title{Title: "refactor-device-bridge"},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_State{
			State: &agentv1.State{
				Model:           "claude-sonnet-4",
				Provider:        "anthropic",
				ReasoningEffort: "high",
				Speed:           "fast",
				ContextUsed:     62400,
				ContextMax:      200000,
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Message{
			Message: &sessionsv1.Message{
				Id:   1,
				Role: sessionsv1.Role_ROLE_USER,
				Text: "Audit the device bridge handshake and wire full-width conversation streaming with live subagent trees.",
				Attachments: []*sessionsv1.Attachment{
					{Reference: "@file:internal/tui/chat/stream.go"},
				},
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Message{
			Message: &sessionsv1.Message{
				Id:   2,
				Role: sessionsv1.Role_ROLE_ASSISTANT,
				Text: "Wired Client.FollowSession into the reactive transcript store so prose, typed diffs, code blocks, and nested delegation trees span the full terminal width flush left.",
				ToolCalls: []*sessionsv1.ToolCall{
					{Id: "tc-1", Name: "read_file", Arguments: `{"path":"internal/tui/rt/runtime.go"}`},
					{Id: "tc-2", Name: "edit_file", Arguments: `{"path":"internal/tui/chat/stream.go"}`},
				},
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Message{
			Message: &sessionsv1.Message{
				Id:         3,
				Role:       sessionsv1.Role_ROLE_TOOL,
				ToolCallId: "tc-1",
				ToolName:   "read_file",
				Result: &toolsv1.ToolResult{
					Kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ,
					Text: "package rt",
				},
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Message{
			Message: &sessionsv1.Message{
				Id:         4,
				Role:       sessionsv1.Role_ROLE_TOOL,
				ToolCallId: "tc-2",
				ToolName:   "edit_file",
				Shown:      "--- a/internal/tui/chat/stream.go\n+++ b/internal/tui/chat/stream.go\n@@ -1,4 +1,3 @@\n func streamBox() {\n-\tmaxWidth := 96\n-\talign := Center\n+\twidth := style.Full\n }",
				Result: &toolsv1.ToolResult{
					Kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF,
					Diff: []*toolsv1.DiffLine{
						{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_HUNK, Text: "@@ -1,4 +1,3 @@"},
						{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_CONTEXT, Text: " func streamBox() {"},
						{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED, Text: "-\tmaxWidth := 96"},
						{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED, Text: "-\talign := Center"},
						{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED, Text: "+\twidth := style.Full"},
						{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_CONTEXT, Text: " }"},
					},
				},
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Subagent{
			Subagent: &agentv1.Subagent{
				Id:           "sub-1",
				Kind:         "start",
				Role:         "SDK Auditor",
				Goal:         "Audit SDK followers & typed refusals",
				Status:       "Reading refusal.go",
				InputTokens:  12400,
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Subagent{
			Subagent: &agentv1.Subagent{
				Id:          "sub-2",
				Kind:        "complete",
				Role:        "Visual Verifier",
				Goal:        "Render Text-Mode visual QA suite",
				Status:      "Completed · 20 snapshots verified",
				InputTokens: 6400,
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Queue{
			Queue: &agentv1.Queue{
				Messages: []*agentv1.Pending{
					{Id: "q-1", Text: "run the visual snapshot suite across 80x24 next"},
				},
			},
		},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Busy{Busy: true},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Activity{Activity: "Flowing..."},
	})
	return &tr
}
