// Package models is the Models place: what can answer, on which account, and what it costs. It connects and repairs providers, chooses the
// model new chats start on and what stands in for it, runs models on the server's computer, and turns sharing with other programs on and
// off. Long settings of a provider are left to the web client.
package models

import (
	"context"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
)

// Place returns the Models place with its pages in the order of the rail. It also brings what the window shows when an action needs a
// sign-in or a model first.
func Place() shell.Place {
	return shell.Place{ID: "models", Title: "Models", Letter: "m",
		Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: signin.Needed, link.NeedModel: setup.Needed},
		Pages: []shell.Page{
			{
				ID: "providers", Title: "Providers", Aliases: []string{"accounts", "api keys", "sign in", "default model", "fallbacks", "codex", "model overrides", "context window"},
				Targets: []string{"model", "models", "provider", "login", "logout", "codex"},
				Areas: []string{"providers", "models", "credentials", "tokenizers", "codex_app",
					"agent.provider", "agent.model", "agent.fallback_providers"},
				View: func(v shell.Visit) element.Node { return providers(v) }, Count: troubled,
			},
			{
				ID: "local-models", Title: "On this computer", Aliases: []string{"local models", "llama.cpp", "download a model", "gpu"},
				Targets: []string{"llamacpp"},
				Areas:   []string{"llamacpp"},
				View:    func(v shell.Visit) element.Node { return local(v) },
			},
			{
				ID: "usage", Title: "Usage and cost", Aliases: []string{"limits", "quota", "tokens", "spending"},
				Targets: []string{"insights"},
				View:    func(shell.Visit) element.Node { return usage() },
			},
			{
				ID: "relay", Title: "Share with other apps", Aliases: []string{"relay", "sign-in proxy", "openai compatible"},
				Targets: []string{"signin-proxy"},
				Areas:   []string{"relay", "signin_proxy"},
				View:    func(v shell.Visit) element.Node { return sharing(v) },
			},
		}}
}

// topic is what the server says changed when a provider or an account can answer now or no longer can.
const topic = "readiness"

// readEvery is how often a page on screen reads again what no stream tells, such as an account that a provider refused just now.
const readEvery = 5 * time.Second

// useProviders is a hook that reads the providers of the profile.
func useProviders(c *state.Ctx) link.Data[*providerv1.ListResponse] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (*providerv1.ListResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{})
	}).On(c, topic)
}

// troubled counts the providers whose accounts need the person.
func troubled(c *state.Ctx) shell.Count {
	all, _ := useProviders(c).Value()
	n := 0
	for _, p := range all.GetProviders() {
		if !p.GetDisabled() && trouble(p) != "" {
			n++
		}
	}
	return shell.Count{N: n, Urgent: n > 0}
}

// scrolled is a pane of facts that scrolls.
func scrolled(label string, body ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Label: label, Style: fill}}, component.Col(component.Props{Gap: 1, FlexShrink: off}, body...))
}
