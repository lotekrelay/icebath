// Package mcp has the views for connecting icebath with other programs over MCP: the servers that give the agent tools, their catalog and
// values, icebath as a server for other programs, the events that servers send, and the connections that the agent asks the user to make.
package mcp

import (
	"context"
	"strings"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{
		{
			ID: "mcp", Title: kit.T("MCP servers"), Group: kit.T("Extensions"),
			About:    kit.T("Connect programs and services that give the agent tools, or offer icebath to other programs"),
			Keywords: []string{"mcp", "server", "tools", "catalog", "connector", "token", "endpoint", "serve"},
			Render:   func(arg string) element.Node { return root(arg) },
		},
		{
			ID: "mcp-events", Title: kit.T("MCP events"), Group: kit.T("Extensions"),
			About:    kit.T("MCP server events that start work for the agent"),
			Keywords: []string{"mcp", "event", "subscription", "webhook", "trigger"},
			Render:   func(arg string) element.Node { return eventsView(arg) },
		},
		{
			ID: "connections", Title: kit.T("Connections"), Group: kit.T("Extensions"),
			About:    kit.T("Servers, plugins and skills that the agent asks you to connect"),
			Keywords: []string{"mcp", "connect", "sign in", "approve", "prompt"},
			Render:   func(arg string) element.Node { return connectionsView(arg) },
		},
	}
}

// refreshEvery is how often a view reloads data that the server does not stream.
const refreshEvery = 3 * time.Second

// desk is the context that the views share: the Env, and the profile to show servers for. An empty profile means the window's profile.
type desk struct {
	env     *kit.Env
	profile string
}

// api returns the MCP service client.
func (d desk) api() mcpv1connect.McpServiceClient {
	return mcpv1connect.NewMcpServiceClient(d.env.Conn())
}

// signIns returns the sign-in service client.
func (d desk) signIns() signinv1connect.SignInServiceClient {
	return signinv1connect.NewSignInServiceClient(d.env.Conn())
}

// settings returns the settings service client.
func (d desk) settings() configv1connect.ConfigServiceClient {
	return configv1connect.NewConfigServiceClient(d.env.Conn())
}

// place is a location in the servers view: one of its tabs, or a server's page.
type place struct {
	Profile string // Profile to show. Empty means the window's profile.
	Server  string // Server to show the page for. Empty means the tabs.
	Tab     string // Tab to open first, in the view or on the server's page
	Row     string // Row to select in the tab
	Add     bool   // Opens the form for a new server first
}

// Tabs in the servers view and on a server's page.
const (
	tabServers  = "servers"
	tabCatalog  = "catalog"
	tabValues   = "values"
	tabServing  = "serving"
	tabOverview = "overview"
	tabTools    = "tools"
	tabSettings = "settings"
)

// parse reads the /mcp argument: an optional profile that starts with @, then a verb and its operands. A first word that is not a verb is
// a server's name.
func parse(arg string) place {
	words := strings.Fields(arg)
	at := place{Tab: tabServers}
	if len(words) > 0 && len(words[0]) > 1 && words[0][0] == '@' {
		at.Profile, words = words[0][1:], words[1:]
	}
	if len(words) == 0 {
		return at
	}
	name := ""
	if len(words) > 1 {
		name = words[1]
	}
	page := func(tab string) {
		if name != "" {
			at.Server, at.Tab = name, tab
		}
	}
	switch strings.ToLower(words[0]) {
	case "list", "remove", "sign-in-all", "sign-out-all", "help":
	case "show", "on", "off", "connect", "sign-in", "sign-out":
		page(tabOverview)
	case "test", "tools":
		page(tabTools)
	case "add":
		at.Row, at.Add = name, name == ""
	case "install":
		// An installed server has the same name as its entry. Without a name, the catalog opens so that the user can choose an entry.
		at.Row = name
		if name == "" {
			at.Tab = tabCatalog
		}
	case "catalog":
		at.Tab = tabCatalog
	case "value", "values":
		at.Tab, at.Row = tabValues, name
	case "serve":
		at.Tab = tabServing
	default:
		at.Server, at.Tab = words[0], tabOverview
	}
	return at
}

// useServers returns the profile's servers and reloads them regularly while the component is mounted. A server can connect or fail at any
// time, and there is no stream that reports it.
func useServers(c *state.Ctx, d desk) kit.Query[*mcpv1.ListResponse] {
	listed := kit.UseQuery(c, func(ctx context.Context) (*mcpv1.ListResponse, error) {
		return d.api().List(ctx, &mcpv1.ListRequest{Profile: d.profile})
	}, d.profile)
	state.UseInterval(c, refreshEvery, listed.Reload)
	return asked(c, listed, "")
}

// serverOf returns the server with the given name, or nil.
func serverOf(r *mcpv1.ListResponse, name string) *mcpv1.Server {
	for _, s := range r.GetServers() {
		if strings.EqualFold(s.GetName(), name) {
			return s
		}
	}
	return nil
}

// root is the servers view: its tabs, or the page for the server in its argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	at, goTo := state.UseState(c, parse(arg))
	d := desk{env: kit.Use(c), profile: at.Profile}
	listed := useServers(c, d)
	home := func() { goTo(place{Profile: at.Profile, Tab: tabServers}) }
	back := kit.Action{Label: kit.T("All servers"), Key: "b", Do: home}
	var whose element.Node
	if at.Profile != "" {
		whose = kit.Banner(style.Secondary, kit.T("These are the servers in the profile %s.", at.Profile))
	}
	if at.Add {
		return addForm(addProps{desk: d, leave: home})
	}
	return kit.Body(kit.BodyProps{}, whose, kit.Load(listed, func(r *mcpv1.ListResponse) element.Node {
		if at.Server != "" {
			s := serverOf(r, at.Server)
			if s == nil {
				return kit.Empty(kit.T("There is no MCP server called %s.", at.Server), back)
			}
			return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}},
				serverView(serverProps{desk: d, server: s, tab: at.Tab, leave: home}))
		}
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabServers, Label: kit.T("Servers"), Badge: count(len(r.GetServers())),
				Content: serversTab(serversProps{desk: d, listed: r, row: at.Row})},
			kit.Tab{ID: tabCatalog, Label: kit.T("Catalog"), Content: catalogTab(catalogProps{desk: d})},
			kit.Tab{ID: tabValues, Label: kit.T("Values"), Content: valuesTab(valuesProps{desk: d, listed: r, row: at.Row})},
			kit.Tab{ID: tabServing, Label: kit.T("Serve icebath"), Content: servingTab(d)},
		)
	}))
})
