package views

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
)

// ConnectWorkspace unifies Web interface, Servers & remote, Peer machines,
// Chat apps, Access control, Group rooms, Agent handles, Google Meet, and Teams meetings
// under one clean grouped sidebar in the Connect workspace.
var ConnectWorkspace = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)

	resolveKey := func(r nav.Route) string {
		switch r.View {
		case nav.ViewSettings:
			if r.Section == "webapp" || r.Target == "webapp" {
				return "webapp"
			}
			return "server"
		case nav.ViewIntegrations:
			switch r.Section {
			case "meet", "teams":
				return r.Section
			default:
				return "peers"
			}
		default:
			switch r.Section {
			case "chatapps", "pairing", "bots":
				return r.Section
			default:
				return "rooms"
			}
		}
	}

	activeKey := resolveKey(p.Route)
	items := []kit.SegmentOption{
		{ID: "ws-conn-webapp", Label: "Web interface", Value: "webapp", Group: "Access"},
		{ID: "ws-conn-server", Label: "Servers & remote", Value: "server", Group: "Access"},
		{ID: "int-peers", Label: "Peer machines", Value: "peers", Group: "Access"},

		{ID: "rooms-nav-chatapps", Label: "Chat apps", Value: "chatapps", Group: "Messaging"},
		{ID: "rooms-nav-pairing", Label: "Access control", Value: "pairing", Group: "Messaging"},
		{ID: "rooms-nav-rooms", Label: "Group rooms", Value: "rooms", Group: "Messaging"},
		{ID: "rooms-nav-bots", Label: "Agent handles", Value: "bots", Group: "Messaging"},

		{ID: "int-meet", Label: "Google Meet", Value: "meet", Group: "Meetings"},
		{ID: "int-teams", Label: "Teams meetings", Value: "teams", Group: "Meetings"},
	}

	onSelect := func(val string) {
		if p.OnNavigate == nil {
			return
		}
		switch val {
		case "webapp":
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "webapp", Target: "webapp"})
		case "server":
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "server", Target: "server"})
		case "peers", "meet", "teams":
			p.OnNavigate(nav.Route{View: nav.ViewIntegrations, Section: val, Target: val})
		default:
			p.OnNavigate(nav.Route{View: nav.ViewRooms, Section: val, Target: val})
		}
	}

	var right element.Node
	switch activeKey {
	case "webapp", "server":
		right = engines.SettingsView(engines.SettingsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: activeKey,
			FocusKey:   p.Route.Target,
			Argument:   p.Route.Argument,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case "peers", "meet", "teams":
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
		right = RoomsView(RoomsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: activeKey,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	}

	return kit.SidebarWorkbench(t, "connect-ws-split", p.Viewport, "Connect", items, activeKey, onSelect, nil, right)
})
