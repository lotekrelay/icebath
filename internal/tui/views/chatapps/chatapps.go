// Package chatapps has the chat app views: the apps with their connections, chats and setup, the people who may message the agent there,
// the relay connector that links accounts through shared bots, and sending a message to a chat.
package chatapps

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// View IDs that other views in this package open.
const (
	viewApps = "chatapps"
	viewSend = "send"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("Chat apps")
	return []kit.View{{
		ID: viewApps, Title: kit.T("Chat apps"), Group: group,
		About:    kit.T("The chat apps the agent answers in, their connections and their setup"),
		Keywords: []string{"platforms", "gateway", "telegram", "slack", "discord", "whatsapp", "handoff", "mute", "home chat", "bot"},
		Render:   func(arg string) element.Node { return appsView(arg) },
	}, {
		ID: "pairing", Title: kit.T("Chat app users"), Group: group,
		About:    kit.T("Who may message the agent in chat apps, who is waiting for approval, and who is blocked"),
		Keywords: []string{"access", "allowlist", "approve", "block", "code", "people"},
		Render:   func(arg string) element.Node { return pairingView(arg) },
	}, {
		ID: "connector", Title: kit.T("Connector"), Group: group,
		About:    kit.T("Chat accounts linked to the agent through a relay connector's shared bots"),
		Keywords: []string{"relay", "link", "shared bot", "account"},
		Render:   func(arg string) element.Node { return connectorView(arg) },
	}, {
		ID: viewSend, Title: kit.T("Send a message"), Group: group,
		About:    kit.T("Send a message or a reaction to a chat in a chat app"),
		Keywords: []string{"message", "react", "emoji", "deliver", "target", "attachment"},
		Render:   func(arg string) element.Node { return sendView(arg) },
	}}
}

// setup returns the client for setting up chat apps.
func setup(env *kit.Env) setupv1connect.ChatAppsServiceClient {
	return setupv1connect.NewChatAppsServiceClient(env.Conn())
}

// gateway returns the client for chat app connections.
func gateway(env *kit.Env) gatewayv1connect.GatewayServiceClient {
	return gatewayv1connect.NewGatewayServiceClient(env.Conn())
}

// Tabs in the chat apps view.
const (
	tabApps    = "apps"
	tabNotices = "notices"
	tabCatalog = "catalog"
	tabHandoff = "handoff"
)

// place is the part of the chat apps view that its argument opens.
type place struct {
	tab   string            // Tab to open first
	name  string            // Chat app or catalog app to select
	setup bool              // Shows the app's setup material instead of the tabs
	set   map[string]string // Setup material options
	save  bool              // Saves the material's files
}

// parse reads the /chatapps or /platforms argument: a verb and its operands, or a chat app's name.
func parse(arg string) place {
	words := split(arg)
	if len(words) == 0 {
		return place{tab: tabApps}
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	name := ""
	if len(rest) > 0 {
		name = rest[0]
	}
	switch verb {
	case "list", "status":
		return place{tab: tabApps}
	case "catalog", "add", "install":
		return place{tab: tabCatalog, name: name}
	case "handoff":
		return place{tab: tabHandoff, name: name}
	case "on", "off", "reconnect", "fix", "pause", "resume":
		return place{tab: tabApps, name: name}
	case "setup":
		return parseSetup(rest)
	}
	return place{tab: tabApps, name: words[0]}
}

// parseSetup reads the words after the verb setup: an app, any number of --set options with their values, and --save.
func parseSetup(words []string) place {
	at := place{tab: tabApps, set: map[string]string{}}
	set := func(given string) {
		if key, value, ok := strings.Cut(given, "="); ok && strings.TrimSpace(key) != "" {
			at.set[strings.TrimSpace(key)] = value
		}
	}
	for i := 0; i < len(words); i++ {
		word := words[i]
		switch {
		case word == "--save":
			at.save = true
		case word == "--set" && i+1 < len(words):
			i++
			set(words[i])
		case strings.HasPrefix(word, "--set="):
			set(strings.TrimPrefix(word, "--set="))
		case at.name == "":
			at.name = word
		}
	}
	at.setup = at.name != ""
	return at
}

// split returns a command line's words. Quotes keep words together.
func split(line string) []string {
	var words []string
	var word strings.Builder
	var quote rune
	inside := false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'' && !inside || r == '\'' && strings.HasSuffix(word.String(), "="):
			quote, inside = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inside {
				words = append(words, word.String())
				word.Reset()
				inside = false
			}
		default:
			word.WriteRune(r)
			inside = true
		}
	}
	if inside {
		words = append(words, word.String())
	}
	return words
}

// row is a chat app with its connection and its setup.
type row struct {
	name string
	link *gatewayv1.App   // Connection
	made *setupv1.ChatApp // Setup. Nil until the server has sent it.
}

// known is the server's data about the profile's chat apps.
type known struct {
	links kit.Query[*gatewayv1.ListResponse]
	setup kit.Query[*setupv1.ChatAppsResponse]
	rows  []row
	check func(ctx context.Context) error // Fetches both lists from the server right away
}

// row returns the chat app with the given name, ignoring case.
func (k known) row(name string) (row, bool) {
	for _, r := range k.rows {
		if strings.EqualFold(r.name, name) {
			return r, true
		}
	}
	return row{}, false
}

// asked is an answer the user requested. It is current until the follower delivers a newer value than it had at the time.
type asked[M any] struct {
	over, value *M
}

// latest returns the newest answer: the follower's value, or a requested answer that arrived since.
func (a asked[M]) latest(followed *M) *M {
	if a.value != nil && a.over == followed {
		return a.value
	}
	return followed
}

// useKnown follows the chat apps' connections and setup. The server sends each list again whenever something in it changes.
func useKnown(c *state.Ctx) known {
	env := kit.Use(c)
	links := kit.UseFollow(c, func(ctx context.Context, each func(*gatewayv1.ListResponse)) *icebath.Follower {
		return env.Client.FollowChatAppConnections(ctx, &gatewayv1.ListRequest{}, each, icebath.FollowOptions{}).Follower
	})
	// The follower delivers a list only when its signature has changed.
	made := kit.UseFollow(c, func(ctx context.Context, each func(*setupv1.ChatAppsResponse)) *icebath.Follower {
		return env.Client.FollowChatApps(ctx, &setupv1.ChatAppsRequest{}, each, icebath.FollowOptions{}).Follower
	})
	askedLinks, setLinks := state.UseState(c, asked[gatewayv1.ListResponse]{})
	askedSetup, setSetup := state.UseState(c, asked[setupv1.ChatAppsResponse]{})
	followedLinks, followedSetup := links.Value, made.Value
	links.Value, made.Value = askedLinks.latest(followedLinks), askedSetup.latest(followedSetup)
	links.Loaded, made.Loaded = links.Value != nil, made.Value != nil

	k := known{links: links, setup: made, check: func(ctx context.Context) error {
		listed, err := gateway(env).List(ctx, &gatewayv1.ListRequest{})
		if err != nil {
			return err
		}
		setLinks(asked[gatewayv1.ListResponse]{followedLinks, listed})
		apps, err := setup(env).List(ctx, &setupv1.ChatAppsRequest{})
		if err != nil {
			return err
		}
		if apps.GetSignature() != followedSetup.GetSignature() {
			setSetup(asked[setupv1.ChatAppsResponse]{followedSetup, apps})
		}
		env.Done(kit.T("The chat apps are up to date"))
		return nil
	}}
	byName := map[string]*setupv1.ChatApp{}
	for _, app := range made.Value.GetApps() {
		byName[app.GetName()] = app
	}
	for _, app := range links.Value.GetApps() {
		k.rows = append(k.rows, row{name: app.GetName(), link: app, made: byName[app.GetName()]})
	}
	return k
}

// appsView is the chat apps view: its tabs, or an app's setup if the argument requests it.
var appsView = component.New(func(c *state.Ctx, arg string) element.Node {
	at, goTo := state.UseState(c, parse(arg))
	k := useKnown(c)
	first := state.UseRef(c, true)
	if at.setup {
		back := kit.Action{Label: kit.T("All chat apps"), Key: "b", Do: func() { goTo(place{tab: tabApps, name: at.name}) }}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true},
			component.Col(component.Props{Key: "setup", Style: kit.Fill}, setupPage(setupProps{app: at.name, set: at.set, save: at.save})))
	}
	return kit.Body(kit.BodyProps{}, component.Col(component.Props{Key: "tabs", Style: kit.Fill},
		kit.Load(k.links, func(r *gatewayv1.ListResponse) element.Node {
			notices, catalog := k.setup.Value.GetNotices(), k.setup.Value.GetCatalog()
			return kit.Tabs(at.tab,
				kit.Tab{ID: tabApps, Label: kit.T("Apps"), Badge: count(int(r.GetConnected())), Content: appsTab(appsProps{known: k, name: at.name, first: first})},
				kit.Tab{ID: tabNotices, Label: kit.T("Needs attention"), Badge: count(len(notices)), Content: noticesTab(k)},
				kit.Tab{ID: tabCatalog, Label: kit.T("Catalog"), Badge: count(len(catalog)), Content: catalogTab(catalogProps{known: k, name: at.name, first: first})},
				kit.Tab{ID: tabHandoff, Label: kit.T("Hand off"), Content: handoffTab(handoffProps{known: k, app: at.name})},
			)
		})))
})

// noticesTab lists the setup notices that need the user's attention.
var noticesTab = component.New(func(c *state.Ctx, k known) element.Node {
	return kit.Load(k.setup, func(r *setupv1.ChatAppsResponse) element.Node {
		if len(r.GetNotices()) == 0 {
			return kit.Empty(kit.T("Nothing needs your attention."))
		}
		all := make([]element.Node, len(r.GetNotices()))
		for i, notice := range r.GetNotices() {
			all[i] = kit.Banner(style.Warning, notice)
		}
		return scroll(all...)
	})
})
