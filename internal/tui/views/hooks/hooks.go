// Package hooks has the views for everything that runs automatically around the agent: the shell hooks, hook folders and webhooks
// that react to its events, the incoming webhooks that start it when another service posts an event, and the loops and heartbeats
// that wake a session.
package hooks

import (
	"strings"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{
		{
			ID: "hooks", Title: kit.T("Hooks"), Group: kit.T("Automation"),
			About:    kit.T("Commands and webhooks that react to what the agent does"),
			Keywords: []string{"hook", "shell", "event", "command", "folder", "approve", "allow", "outbound", "matcher"},
			Render:   func(arg string) element.Node { return hooksView(arg) },
		},
		{
			ID: "webhooks", Title: kit.T("Webhooks"), Group: kit.T("Automation"),
			About:    kit.T("Addresses where other services post events to start the agent"),
			Keywords: []string{"webhook", "incoming", "delivery", "secret", "github", "graph", "subscription", "renew", "listener"},
			Render:   func(arg string) element.Node { return webhooksView(arg) },
		},
		{
			ID: "loops", Title: kit.T("Loops"), Group: kit.T("Automation"),
			About:    kit.T("Loops and heartbeats in every session"),
			Keywords: []string{"loop", "heartbeat", "repeat", "interval", "wakeup", "idle"},
			Render:   func(string) element.Node { return loopsView() },
		},
		{
			ID: "loop", Title: kit.T("Loop"), Group: kit.T("Automation"),
			About:    kit.T("Run a prompt repeatedly in this chat"),
			Keywords: []string{"repeat", "interval", "every", "wakeup"},
			Render:   func(arg string) element.Node { return chatLoop(chatLoopProps{kind: kindLoop, arg: arg}) },
		},
		{
			ID: "heartbeat", Title: kit.T("Heartbeat"), Group: kit.T("Automation"),
			About:    kit.T("Run a prompt whenever this chat is idle"),
			Aliases:  []string{"hb"},
			Keywords: []string{"idle", "interval", "wakeup"},
			Render:   func(arg string) element.Node { return chatLoop(chatLoopProps{kind: kindHeartbeat, arg: arg}) },
		},
	}
}

// desk is the context that all parts of these views share: the program and the view's profile.
type desk struct {
	env     *kit.Env
	profile string // Profile to work on. Empty means the window's profile.
}

// hooks returns the client for the server's shell hooks, hook folders and outgoing webhooks.
func (d desk) hooks() hooksv1connect.HooksServiceClient {
	return hooksv1connect.NewHooksServiceClient(d.env.Conn())
}

// webhooks returns the client for the server's incoming webhooks.
func (d desk) webhooks() webhooksv1connect.WebhooksServiceClient {
	return webhooksv1connect.NewWebhooksServiceClient(d.env.Conn())
}

// loops returns the client for the server's loops and heartbeats.
func (d desk) loops() loopsv1connect.LoopsServiceClient {
	return loopsv1connect.NewLoopsServiceClient(d.env.Conn())
}

// settings opens one of the profile's settings, or a section of the settings.
func (d desk) settings(key string) {
	if d.profile != "" {
		key = "@" + d.profile + " " + key
	}
	d.env.Open(kit.SettingsView, key)
}

// profileOf splits an argument such as "@work list" into the profile at its start and the rest.
func profileOf(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}
