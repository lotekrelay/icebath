package views

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
)

// ToolsWorkspace unifies Extensions, Skills, Memory, Built-in Tools, Session Access,
// MCP Servers, Browser, Web Search, Desktop, LSP, Hooks, Design System, and Spotify
// under one clean grouped sidebar in the Tools workspace.
var ToolsWorkspace = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)

	resolveKey := func(r nav.Route) string {
		switch r.View {
		case nav.ViewCapabilities:
			switch r.Section {
			case "skills", "curator", "memory", "journey", "hooks", "design", "pets", "hatch":
				if r.Section == "journey" {
					return "memory"
				}
				if r.Section == "pets" || r.Section == "hatch" {
					return "extensions"
				}
				return r.Section
			default:
				return "extensions"
			}
		case nav.ViewIntegrations:
			switch r.Section {
			case "web", "desktop", "computer", "spotify":
				return r.Section
			default:
				return "browser"
			}
		default:
			switch r.Section {
			case "places", "mcp", "lsp":
				return r.Section
			default:
				return "tools"
			}
		}
	}

	activeKey := resolveKey(p.Route)
	items := []kit.SegmentOption{
		{ID: "cap-extensions", Label: "Extensions", Value: "extensions", Group: "Capabilities"},
		{ID: "cap-skills", Label: "Skills", Value: "skills", Group: "Capabilities"},
		{ID: "cap-curator", Label: "Skill maintenance", Value: "curator", Group: "Capabilities"},
		{ID: "cap-memory", Label: "Memory", Value: "memory", Group: "Capabilities"},

		{ID: "tools-nav-tools", Label: "Tool groups", Value: "tools", Group: "Agent tools"},
		{ID: "tools-nav-places", Label: "Session access", Value: "places", Group: "Agent tools"},
		{ID: "tools-nav-mcp", Label: "MCP servers", Value: "mcp", Group: "Agent tools"},
		{ID: "int-browser", Label: "Browser", Value: "browser", Group: "Agent tools"},
		{ID: "int-web", Label: "Web search", Value: "web", Group: "Agent tools"},
		{ID: "int-desktop", Label: "Virtual desktop", Value: "desktop", Group: "Agent tools"},
		{ID: "int-computer", Label: "Computer use", Value: "computer", Group: "Agent tools"},
		{ID: "tools-nav-lsp", Label: "Language servers", Value: "lsp", Group: "Agent tools"},
		{ID: "cap-hooks", Label: "Hooks", Value: "hooks", Group: "Agent tools"},

		{ID: "cap-design", Label: "Design system", Value: "design", Group: "Extras"},
		{ID: "int-spotify", Label: "Spotify", Value: "spotify", Group: "Extras"},
	}

	onSelect := func(val string) {
		if p.OnNavigate == nil {
			return
		}
		switch val {
		case "extensions", "skills", "curator", "memory", "hooks", "design":
			p.OnNavigate(nav.Route{View: nav.ViewCapabilities, Section: val, Target: val})
		case "browser", "web", "desktop", "computer", "spotify":
			p.OnNavigate(nav.Route{View: nav.ViewIntegrations, Section: val, Target: val})
		default:
			p.OnNavigate(nav.Route{View: nav.ViewTools, Section: val, Target: val})
		}
	}

	var right element.Node
	switch activeKey {
	case "extensions", "skills", "curator", "memory", "hooks", "design":
		right = CapabilitiesView(CapabilitiesViewProps{
			Runtime:      p.Runtime,
			Viewport:     p.Viewport,
			InitialSec:   p.Route.Section,
			Argument:     p.Route.Argument,
			Target:       p.Route.Target,
			NavSeq:       p.Route.NavSeq,
			RefreshRev:   p.RefreshRev,
			Embedded:     true,
			OnNavigate:   p.OnNavigate,
			OnSignIn:     p.OnSignIn,
			OnOpenWidget: p.OnOpenWidget,
			OnNotice:     p.OnNotice,
		})
	case "browser", "web", "desktop", "computer", "spotify":
		right = IntegrationsView(IntegrationsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: activeKey,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	default:
		right = ToolsView(ToolsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: activeKey,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	}

	return kit.SidebarWorkbench(t, "tools-split", p.Viewport, "Tools", items, activeKey, onSelect, nil, right)
})
