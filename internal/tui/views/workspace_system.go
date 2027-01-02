package views

import (
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
)

// SystemWorkspace unifies Security, Health & Ops, Storage & Undo, Preferences, and Developer diagnostics
// under one clean grouped sidebar in the System workspace.
var SystemWorkspace = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)

	resolveKey := func(r nav.Route) string {
		switch r.View {
		case nav.ViewSecurity:
			switch r.Section {
			case "security", "audit", "guidance":
				return "security"
			case "vault", "secrets", "egress":
				return r.Section
			default:
				return "approvals"
			}
		case nav.ViewTools:
			return "sandbox"
		case nav.ViewConsole:
			switch r.Section {
			case "logs", "warn":
				return "logs"
			case "status", "processes", "services", "insights", "rollback", "storage", "cleanup", "monitoring", "trajectory", "debug":
				return r.Section
			default:
				return "status"
			}
		default:
			switch strings.ToLower(strings.TrimSpace(r.Section)) {
			case "doctor":
				return "doctor"
			case "backup", "backups", "snapshot":
				return "backup"
			case "profiles":
				return "profiles"
			case "voice":
				return "voice"
			case "environment", "env", "variables":
				return "environment"
			case "setup":
				return "setup"
			case "programs", "packages":
				return "programs"
			case "update", "updates":
				return "update"
			case "migrate", "migrations":
				return "migrate"
			default:
				return "config"
			}
		}
	}

	activeKey := resolveKey(p.Route)
	items := []kit.SegmentOption{
		{ID: "sec-approvals", Label: "Approvals", Value: "approvals", Group: "Security"},
		{ID: "tools-nav-sandbox", Label: "Sandbox", Value: "sandbox", Group: "Security"},
		{ID: "sec-vault", Label: "Vault", Value: "vault", Group: "Security"},
		{ID: "sec-secrets", Label: "Secret sources", Value: "secrets", Group: "Security"},
		{ID: "sec-egress", Label: "Key isolation", Value: "egress", Group: "Security"},
		{ID: "sec-audit", Label: "Security audit", Value: "security", Group: "Security"},

		{ID: "ws-sys-doctor", Label: "Health doctor", Value: "doctor", Group: "Health & ops"},
		{ID: "con-nav-status", Label: "System status", Value: "status", Group: "Health & ops"},
		{ID: "con-nav-logs", Label: "Live logs", Value: "logs", Group: "Health & ops"},
		{ID: "con-nav-processes", Label: "Processes", Value: "processes", Group: "Health & ops"},
		{ID: "con-nav-services", Label: "Services", Value: "services", Group: "Health & ops"},
		{ID: "con-nav-insights", Label: "Usage", Value: "insights", Group: "Health & ops"},

		{ID: "con-nav-rollback", Label: "File undo", Value: "rollback", Group: "Storage & undo"},
		{ID: "con-nav-storage", Label: "Storage", Value: "storage", Group: "Storage & undo"},
		{ID: "con-nav-cleanup", Label: "Disk cleanup", Value: "cleanup", Group: "Storage & undo"},
		{ID: "ws-sys-backup", Label: "Backups", Value: "backup", Group: "Storage & undo"},

		{ID: "ws-sys-config", Label: "Settings", Value: "config", Group: "Preferences"},
		{ID: "ws-sys-profiles", Label: "Profiles", Value: "profiles", Group: "Preferences"},
		{ID: "ws-sys-voice", Label: "Voice", Value: "voice", Group: "Preferences"},
		{ID: "ws-sys-env", Label: "Environment", Value: "environment", Group: "Preferences"},
		{ID: "ws-sys-setup", Label: "Setup", Value: "setup", Group: "Preferences"},
		{ID: "ws-sys-programs", Label: "Programs", Value: "programs", Group: "Preferences"},
		{ID: "ws-sys-update", Label: "Updates", Value: "update", Group: "Preferences"},
		{ID: "ws-sys-migrate", Label: "Migrate", Value: "migrate", Group: "Preferences"},

		{ID: "con-nav-monitoring", Label: "Monitoring", Value: "monitoring", Group: "Developer"},
		{ID: "con-nav-trajectory", Label: "Datasets", Value: "trajectory", Group: "Developer"},
		{ID: "con-nav-debug", Label: "Debug bundle", Value: "debug", Group: "Developer"},
	}

	onSelect := func(val string) {
		if p.OnNavigate == nil {
			return
		}
		switch val {
		case "approvals", "vault", "secrets", "egress", "security":
			p.OnNavigate(nav.Route{View: nav.ViewSecurity, Section: val, Target: val})
		case "sandbox":
			p.OnNavigate(nav.Route{View: nav.ViewTools, Section: "sandbox", Target: "sandbox"})
		case "status", "logs", "processes", "services", "insights", "rollback", "storage", "cleanup", "monitoring", "trajectory", "debug":
			p.OnNavigate(nav.Route{View: nav.ViewConsole, Section: val, Target: val})
		default:
			target := val
			if val == "config" {
				target = "settings"
			}
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: val, Target: target})
		}
	}

	var right element.Node
	switch activeKey {
	case "approvals", "vault", "secrets", "egress", "security":
		sec := activeKey
		if p.Route.View == nav.ViewSecurity && p.Route.Section != "" {
			sec = p.Route.Section
		}
		right = SecurityView(SecurityViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: sec,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case "sandbox":
		right = ToolsView(ToolsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "sandbox",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	case "status", "logs", "processes", "services", "insights", "rollback", "storage", "cleanup", "monitoring", "trajectory", "debug":
		sec := activeKey
		if p.Route.View == nav.ViewConsole && p.Route.Section != "" {
			sec = p.Route.Section
		}
		right = ConsoleView(ConsoleViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: sec,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	default:
		sec := activeKey
		if p.Route.View == nav.ViewSettings && p.Route.Section != "" {
			sec = p.Route.Section
		}
		right = engines.SettingsView(engines.SettingsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: sec,
			FocusKey:   p.Route.Target,
			Argument:   p.Route.Argument,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	}

	return kit.SidebarWorkbench(t, "system-ws-split", p.Viewport, "System", items, activeKey, onSelect, nil, right)
})
