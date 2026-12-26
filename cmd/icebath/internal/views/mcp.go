package views

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// mcpView is the view for the profile's MCP servers: their state, sign-ins, tools and values, the catalog they install from, and icebath
// serving its own tools to other programs over MCP.
func mcpView() View {
	return View{
		Target: "mcp", Also: []string{"mcp-servers"}, Title: "MCP servers",
		About: "Add MCP servers, sign in to them, pick their tools, and serve MCP to other programs", Group: GroupExtend,
		Words:  "model context protocol tools catalog install sign in oauth values keys http server serve",
		Render: func(open Open) m.Node { return mcpPage(open) },
	}
}

// The MCP view's tabs.
const (
	mcpTabServers = "servers"
	mcpTabCatalog = "catalog"
	mcpTabValues  = "values"
	mcpTabServing = "serving"
)

// mcpPlace is the tab the MCP view shows and the item it chooses there.
type mcpPlace struct {
	// tab is the tab that shows
	tab string
	// item is the key for the item to choose on the tab. Without a key the tab chooses its first item
	item string
}

// mcpAsk reads the argument the MCP view opens with, word by word like /mcp: an optional @profile, then a verb and a server, an entry
// or a value, or just a server name.
func mcpAsk(argument string) (string, mcpPlace) {
	profile, rest := "", strings.TrimSpace(argument)
	if after, ok := strings.CutPrefix(rest, "@"); ok {
		profile, rest, _ = strings.Cut(after, " ")
		rest = strings.TrimSpace(rest)
	}
	place := mcpPlace{tab: mcpTabServers}
	words := strings.Fields(rest)
	if len(words) == 0 {
		return profile, place
	}
	switch strings.ToLower(words[0]) {
	case "catalog", "install":
		place.tab = mcpTabCatalog
	case "values", "value":
		place.tab = mcpTabValues
	case "serve":
		place.tab = mcpTabServing
		return profile, place
	case "list", "show", "test", "on", "off", "tools", "sign-in", "sign-out", "sign-in-all", "sign-out-all", "remove", "connect", "add":
	default:
		place.item = words[0]
		return profile, place
	}
	if len(words) > 1 {
		place.item = words[1]
	}
	return profile, place
}

// mcpTabProps are the parts that each tab in the MCP view draws.
type mcpTabProps struct {
	// open is how the view was opened
	open Open
	// profile is the profile the view acts on. Without a name the view acts on the window's profile
	profile string
	// place is the tab that shows and the item it chooses, and move shows another
	place mcpPlace
	move  func(mcpPlace)
	// listed is the profile's servers as last read
	listed kit.Load[*mcpv1.ListResponse]
}

// mcpPage draws the MCP view: the profile's servers, read once for every tab, and the tab the user is on.
var mcpPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	profile, asked := mcpAsk(open.Argument)
	place, move := m.UseState(c, asked)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.ListResponse, error) {
		return mcpService(conn).List(ctx, &mcpv1.ListRequest{Profile: profile})
	}, nil, profile)
	// No stream reports the end of a connection attempt, so poll periodically while any server is connecting.
	connecting := slices.ContainsFunc(listed.Value.GetServers(), func(s *mcpv1.Server) bool { return s.GetState() == "connecting" })
	m.UseEffect(c, func() m.Cleanup {
		if !connecting {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					listed.Reload()
				}
			}
		}()
		return cancel
	}, connecting)
	p := mcpTabProps{open: open, profile: profile, place: place, move: move, listed: listed}
	var body m.Node
	switch place.tab {
	case mcpTabCatalog:
		body = mcpCatalog(p)
	case mcpTabValues:
		body = mcpValues(p)
	case mcpTabServing:
		body = mcpServing(p)
	default:
		body = mcpServers(p)
	}
	return m.Box(m.Props{Key: place.tab, Style: kit.Fill()}, body)
})

// mcpFrame returns the MCP view's frame on the tab p shows, with that tab's actions.
func mcpFrame(w *lang.Language, p mcpTabProps, busy bool, note string, actions []kit.Action) kit.PageProps {
	if p.profile != "" {
		note = strings.TrimSpace(w.T("Profile %s", p.profile) + "  " + note)
	}
	return kit.PageProps{
		Title: w.T("MCP servers"), Note: note, Busy: busy, Close: p.open.Close, Actions: actions, Tab: p.place.tab,
		Tabs: []kit.Tab{
			{ID: mcpTabServers, Title: w.T("Servers"), Count: len(p.listed.Value.GetServers())},
			{ID: mcpTabCatalog, Title: w.T("Catalog")},
			{ID: mcpTabValues, Title: w.T("Values")},
			{ID: mcpTabServing, Title: w.T("Serving")},
		},
		OnTab: func(id string) { p.move(mcpPlace{tab: id}) },
	}
}

// mcpServers draws the servers tab: the profile's servers with their state, sign-in, tools and settings, and what a user does with each.
var mcpServers = m.Component(func(c *m.Ctx, p mcpTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	listed := p.listed
	chosen, setChosen := m.UseState(c, p.place.item)

	servers := slices.Clone(listed.Value.GetServers())
	slices.SortStableFunc(servers, func(a, b *mcpv1.Server) int {
		return strings.Compare(a.GetExtension(), b.GetExtension())
	})
	extended := slices.ContainsFunc(servers, func(s *mcpv1.Server) bool { return s.GetExtension() != "" })
	var picked *mcpv1.Server
	for _, server := range servers {
		if server.GetName() == chosen {
			picked = server
		}
	}
	live := picked.GetEnabled() && picked.GetState() == "connected"
	tools := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.ProbeResponse, error) {
		if !live {
			return nil, nil
		}
		return mcpService(conn).Probe(ctx, &mcpv1.ProbeRequest{Profile: p.profile, Name: chosen, Live: true})
	}, nil, p.profile, chosen, live, picked.GetTools())

	again := func() {
		listed.Reload()
		tools.Reload()
	}

	// added reads the servers again after an add and chooses the server it added.
	added := func(name string) {
		listed.Reload()
		p.move(mcpPlace{tab: mcpTabServers, item: name})
	}
	// add asks how the server is reached, and then for the server. The step after the first goes back to it.
	var add func()
	add = func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{
				Title: w.T("Add an MCP server"), Close: close,
				Options: []kit.Option{
					{Value: "command", Title: w.T("A command"), About: w.T("A local program run by the server")},
					{Value: "address", Title: w.T("An address"), About: w.T("A server that answers MCP over HTTP")},
					{Value: "catalog", Title: w.T("From the catalog"), About: w.T("A server icebath knows how to install")},
					{Value: "settings", Title: w.T("From settings"), About: w.T("A server you describe in JSON settings")},
				},
				Submit: func(_ context.Context, way string) error {
					switch way {
					case "command":
						mcpAddCommand(nav, w, p.profile, nil, "", added, add)
					case "address":
						mcpAddAddress(nav, w, p.profile, nil, "", added, add)
					case "catalog":
						p.move(mcpPlace{tab: mcpTabCatalog})
					case "settings":
						nav.Ask(func(close func()) m.Node {
							return mcpSettings(mcpSettingsProps{Profile: p.profile, Named: true, Settings: "{\n  \"command\": \"\",\n  \"args\": []\n}",
								Done: listed.Reload, Close: close})
						})
					}
					return nil
				},
			})
		})
	}

	reconnect := func() {
		rev := listed.Value.GetRev()
		run.Do(w.T("MCP servers"), func(ctx context.Context, conn core.Conn) error {
			answer, err := mcpService(conn).Reload(ctx, &mcpv1.ReloadRequest{Profile: p.profile, Session: shown, Ask: true, Rev: rev,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if !answer.GetConfirmRequired() {
				mcpReloaded(app, w, answer)
				return nil
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Form(kit.FormProps{
					Title: w.T("Reconnect every MCP server?"), About: answer.GetMessage(), Action: w.T("Reconnect"), Close: close,
					Fields: []kit.Field{{Key: "always", Label: w.T("Reconnect without asking from now on"), Kind: kit.FieldToggle, Value: "false"}},
					Submit: func(ctx context.Context, values map[string]string) error {
						done, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.ReloadResponse, error) {
							return mcpService(conn).Reload(ctx, &mcpv1.ReloadRequest{Profile: p.profile, Session: shown, Always: values["always"] == "true",
								Rev: rev, RequestId: uuid.NewString()})
						})
						if err == nil {
							mcpReloaded(app, w, done)
							again()
						}
						return err
					},
				})
			})
			return nil
		}, again)
	}

	signOutAll := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{
				Title: w.T("Sign out of every MCP server?"), Danger: true, Action: w.T("Sign out"), Close: close,
				About: w.T("Every saved sign-in is cleared. The settings stay, and each server needs a new sign-in before its tools work."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.LogoutResponse, error) {
						return mcpService(conn).Logout(ctx, &mcpv1.LogoutRequest{Profile: p.profile, All: true})
					})
					if err == nil {
						cleared := answer.GetCleared()
						said := w.T("No MCP server had a saved sign-in.")
						if len(cleared) > 0 {
							said = w.T("Signed out of %s.", w.List(cleared...))
						}
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP servers"), Text: said, Key: "mcp"})
						again()
					}
					return err
				},
			})
		})
	}

	signInAll := func() {
		var pending []string
		for _, server := range servers {
			if server.GetEnabled() && (server.GetNeedsAuth() || (server.GetOauth() && !server.GetSignedIn())) {
				pending = append(pending, server.GetName())
			}
		}
		var next func(i int)
		next = func(i int) {
			if i >= len(pending) {
				return
			}
			name := pending[i]
			title := w.T("Sign in to %s", name)
			if len(pending) > 1 {
				title = w.T("Sign in to %s (%d of %d)", name, i+1, len(pending))
			}
			succeeded := false
			nav.Ask(func(close func()) m.Node {
				return mcpSignin(mcpSigninProps{
					Title: title, Profile: p.profile, Server: name,
					Done: func() {
						succeeded = true
						again()
					},
					Close: func() {
						close()
						if succeeded && i+1 < len(pending) {
							next(i + 1)
						}
					},
				})
			})
		}
		next(0)
	}

	note := ""
	on, signed, unsigned := 0, false, false
	for _, server := range servers {
		if server.GetEnabled() && server.GetState() == "connected" {
			on++
		}
		signed = signed || server.GetSignedIn()
		unsigned = unsigned || (server.GetEnabled() && (server.GetNeedsAuth() || (server.GetOauth() && !server.GetSignedIn())))
	}
	if listed.Ready && len(servers) > 0 {
		note = w.N(on, "%d server connected", "%d servers connected", on)
	}
	none := off(len(servers) == 0, w.T("No MCP servers are configured yet."))
	return kit.Browse(kit.BrowseProps[*mcpv1.Server]{
		Page: mcpFrame(w, p, run.Busy || (listed.Loading && listed.Ready), note, []kit.Action{
			{Key: "n", Title: w.T("add"), Run: add},
			{Key: "l", Title: w.T("reconnect all"), Off: none, Run: reconnect},
			{Key: "A", Title: w.T("sign in to all"), Quiet: true, Off: cmp.Or(none, off(!unsigned, w.T("No servers are waiting for sign-in."))),
				Run: signInAll},
			{Title: w.T("sign out of all"), Danger: true, Quiet: true, Off: cmp.Or(none, off(!signed, w.T("No servers have a saved sign-in."))),
				Run: signOutAll},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.mcp") }},
			{Key: "R", Title: w.T("refresh"), Quiet: true, Run: again},
		}),
		ID:     "mcp-servers",
		Items:  servers,
		Choose: p.place.item,
		Chosen: func(server *mcpv1.Server) { setChosen(server.GetName()) },
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No MCP servers yet"),
			About:  w.T("An MCP server gives the agent more tools: a program it starts, or a service at an address."),
			Action: &kit.Action{Title: w.T("Add a server"), Run: add}},
		Row: func(server *mcpv1.Server) kit.Row {
			row := kit.Row{Key: server.GetName(), Title: server.GetName(), Note: mcpServerNote(w, server), Tone: mcpServerTone(server),
				Busy: server.GetState() == "connecting", Dim: !server.GetEnabled(),
				Find: strings.Join([]string{server.GetUrl(), server.GetCommand(), server.GetExtension(), server.GetShown()}, " ")}
			switch server.GetTransport() {
			case "stdio":
				row.Badge = w.T("local")
			case "http", "sse":
				row.Badge = w.T("remote")
			}
			if extended {
				row.Group = w.T("Yours")
				if extension := server.GetExtension(); extension != "" {
					row.Group = w.T("From the extension %s", extension)
				}
			}
			return row
		},
		Detail: func(server *mcpv1.Server) m.Node {
			var probe *mcpv1.ProbeResponse
			if server.GetName() == chosen {
				probe = tools.Value
			}
			return mcpServerDetail(th, w, server, probe, mcpCloned(server))
		},
		Actions: func(server *mcpv1.Server) []kit.Action {
			return mcpServerActions(mcpServerHands{app: app, w: w, nav: nav, run: run, clip: clip, profile: p.profile, again: again},
				server, mcpCloned(server))
		},
	})
})

// mcpServerHands are the window's means that the actions on one server use.
type mcpServerHands struct {
	// app is the window, w its language, nav the way around it and run how work runs in the background
	app *core.App
	w   *lang.Language
	nav kit.Nav
	run kit.Run
	// clip is the clipboard
	clip m.ClipboardHandle
	// profile is the profile the server belongs to. Without a name the server belongs to the window's profile
	profile string
	// again reads the servers again after a change
	again func()
}

// mcpServerActions returns what a user does with one server. cloned says a catalog install cloned a folder for it.
func mcpServerActions(h mcpServerHands, server *mcpv1.Server, cloned bool) []kit.Action {
	w, nav, name := h.w, h.nav, server.GetName()
	waits := server.GetNeedsAuth() || (server.GetOauth() && !server.GetSignedIn())
	reach := server.GetUrl()
	if reach == "" {
		reach = mcpCommandLine(server.GetCommand(), server.GetArgs())
	}
	enable := func(on bool) {
		h.run.Do(w.T("MCP servers"), func(ctx context.Context, conn core.Conn) error {
			if _, err := mcpService(conn).Enable(ctx, &mcpv1.EnableRequest{Profile: h.profile, Name: name, Enabled: on}); err != nil {
				return err
			}
			said := w.T("Turned %s off. Open sessions stop using it with their next message.", name)
			if on {
				said = w.T("Turned %s on. Open sessions get it with their next message.", name)
			}
			h.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP servers"), Text: said, Key: "mcp"})
			return nil
		}, h.again)
	}
	test := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: w.T("Testing %s", name), Close: close, Done: h.again,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					tell(w.T("Connecting to %s once to list what it offers.", name))
					got, err := mcpService(conn).Get(ctx, &mcpv1.GetRequest{Profile: h.profile, Name: name, Probe: true})
					if err != nil {
						return "", err
					}
					return mcpTested(w, got.GetProbe(), tell)
				}})
		})
	}
	remove := func(purge bool) {
		about := w.T("Its settings, its sign-in and its event subscriptions are removed.")
		switch {
		case server.GetExtension() != "":
			about = w.T("It comes with the extension %s, so only your changes to its settings are dropped. It goes when the extension goes.",
				server.GetExtension())
		case purge:
			about = w.T("Its settings, its sign-in, its event subscriptions and its cloned install folder are removed.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", name), About: about, Danger: true, Action: w.T("Remove"), Close: close,
				Run: func(ctx context.Context) error {
					_, err := core.Call(h.app, func(_ context.Context, conn core.Conn) (*mcpv1.RemoveResponse, error) {
						return mcpService(conn).Remove(ctx, &mcpv1.RemoveRequest{Profile: h.profile, Name: name, Purge: purge})
					})
					if err == nil {
						h.again()
					}
					return err
				}})
		})
	}
	acts := []kit.Action{
		{Key: "T", Title: w.T("pick tools"), Main: !waits, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return mcpTools(mcpToolsProps{Profile: h.profile, Name: name, Done: h.again, Close: close})
			})
		}},
		{Key: "space", Title: mcpSwitchWord(w, server.GetEnabled()), Run: func() { enable(!server.GetEnabled()) }},
		{Key: "t", Title: w.T("test"), Run: test},
		{Key: "a", Title: w.T("sign in"), Main: waits, Quiet: !server.GetOauth(), Off: off(!server.GetOauth(), w.T("This server does not sign in with OAuth.")),
			Run: func() {
				nav.Ask(func(close func()) m.Node {
					return mcpSignin(mcpSigninProps{Title: w.T("Sign in to %s", name), Profile: h.profile, Server: name, Done: h.again, Close: close})
				})
			}},
		{Title: w.T("sign out"), Danger: true, Quiet: true, Off: off(!server.GetSignedIn(), w.T("No sign-in is saved for this server.")),
			Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Sign out of %s?", name), Danger: true, Action: w.T("Sign out"), Close: close,
						About: w.T("Its saved sign-in is cleared. Its settings stay, and it needs a new sign-in before its tools work again."),
						Run: func(ctx context.Context) error {
							_, err := core.Call(h.app, func(_ context.Context, conn core.Conn) (*mcpv1.LogoutResponse, error) {
								return mcpService(conn).Logout(ctx, &mcpv1.LogoutRequest{Profile: h.profile, Name: name})
							})
							if err == nil {
								h.again()
							}
							return err
						}})
				})
			}},
		{Key: "e", Title: w.T("edit"), Run: func() { mcpReach(nav, w, h.app, h.profile, server, h.again) }},
		{Key: "E", Title: w.T("edit as JSON"), Quiet: true, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return mcpSettings(mcpSettingsProps{Profile: h.profile, Name: name, Settings: server.GetSettings(), Done: h.again, Close: close})
			})
		}},
		{Key: "f", Title: w.T("filter tools"), Quiet: true, Run: func() { mcpFilter(nav, w, h.app, h.profile, server, h.again) }},
		{Key: "K", Title: w.T("save a key"), Quiet: true, Run: func() { mcpKey(nav, w, h.app, h.profile, server, h.again) }},
		{Key: "v", Title: w.T("values"), Quiet: len(server.GetMissing()) == 0, Off: off(len(server.GetValues()) == 0, w.T("Its settings reference no values.")),
			Run: func() { mcpServerValues(nav, w, h.app, h.profile, server, h.again) }},
		{Key: "c", Title: w.T("copy"), Quiet: true, Off: off(reach == "", w.T("It has no address or command to copy.")), Run: func() {
			mcpCopy(h.app, h.clip, reach, w.T("Copied %s to clipboard.", name))
		}},
		{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { remove(false) }},
	}
	if cloned && server.GetExtension() == "" {
		acts = append(acts, kit.Action{Title: w.T("remove with its folder"), Danger: true, Run: func() { remove(true) }})
	}
	return acts
}

// mcpServerDetail draws what one server is and how it is doing: its state, what it runs or reaches, its sign-in, its tools and its
// settings. probe is what its running connection offers, nil while it is not connected. cloned says a catalog install cloned a folder
// for it.
func mcpServerDetail(th m.Theme, w *lang.Language, server *mcpv1.Server, probe *mcpv1.ProbeResponse, cloned bool) m.Node {
	signTone := core.ToneInfo
	if server.GetNeedsAuth() || (server.GetOauth() && !server.GetSignedIn()) {
		signTone = core.ToneWarn
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: server.GetShown(), Tone: mcpServerTone(server)},
		{Name: w.T("Reached"), Value: mcpTransportWords(w, server.GetTransport())},
		{Name: w.T("Address"), Value: server.GetUrl(), Code: true},
		{Name: w.T("Command"), Value: mcpCommandLine(server.GetCommand(), server.GetArgs()), Code: true},
		{Name: w.T("Variables"), Value: strings.Join(server.GetEnv(), ", "), Code: true},
		{Name: w.T("Sign-in"), Value: mcpSignWords(w, server), Tone: signTone},
		{Name: w.T("Tools"), Value: mcpCount(w, server.GetTools())},
		{Name: w.T("Tool filter"), Value: mcpFilterWords(w, server)},
		{Name: w.T("Values it uses"), Value: strings.Join(server.GetValues(), ", "), Code: true},
		{Name: w.T("Values missing"), Value: strings.Join(server.GetMissing(), ", "), Tone: core.ToneWarn},
		{Name: w.T("Extension"), Value: server.GetExtension()},
		{Name: w.T("Model requests"), Value: mcpOutcomes(w, server.GetSampling())},
		{Name: w.T("Questions asked"), Value: mcpOutcomes(w, server.GetElicitation())},
		{Name: w.T("Last error"), Value: server.GetError(), Tone: core.ToneError},
	}
	if cloned {
		facts = append(facts, kit.Fact{Name: w.T("Installed"), Value: w.T("From source, cloned into its own folder")})
	}
	var on, offTools []string
	for _, tool := range probe.GetTools() {
		line := tool.GetName()
		if about := mcpBrief(tool.GetDescription(), 100); about != "" {
			line += "  " + about
		}
		if tool.GetEnabled() {
			on = append(on, line)
		} else {
			offTools = append(offTools, line)
		}
	}
	var toolsPart m.Node
	switch {
	case probe.GetOk():
		toolsPart = kit.Part(th, w.T("Tools the agent may use"), kit.Items(th, core.ToneGood, on...),
			kit.Quiet(th, off(len(on) == 0, w.T("None enabled. Pick tools to enable them."))))
	case !server.GetEnabled():
		toolsPart = kit.Part(th, w.T("Tools"), kit.Quiet(th, w.T("Turn this server on or test it to list its tools.")))
	default:
		toolsPart = kit.Part(th, w.T("Tools"), kit.Quiet(th, w.T("Test this server to connect once and list its tools.")))
	}
	offered := ""
	if prompts, resources := probe.GetPrompts(), probe.GetResources(); prompts > 0 || resources > 0 {
		offered = w.T("%s and %s.", w.N(prompts, "%d prompt", "%d prompts", prompts), w.N(resources, "%d resource", "%d resources", resources))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, server.GetName(), ""),
		kit.Facts(facts),
		toolsPart,
		kit.Part(th, w.T("Tools turned off"), kit.Items(th, core.ToneInfo, offTools...)),
		kit.Part(th, w.T("Prompts and resources"), kit.Quiet(th, offered)),
		kit.Part(th, w.T("Settings"), kit.Block(th, mcpPretty(server.GetSettings()))),
	)
}

// mcpTested tells what a connection to a server found, each tool on a line, and returns how it went: what it offers, or why it did
// not connect and what to do about it.
func mcpTested(w *lang.Language, probe *mcpv1.ProbeResponse, tell func(string)) (string, error) {
	if !probe.GetOk() {
		return "", errors.New(strings.TrimSpace(cmp.Or(probe.GetError(), w.T("Connection failed.")) + "\n" + probe.GetNextStep()))
	}
	for _, tool := range probe.GetTools() {
		line := tool.GetName()
		if about := mcpBrief(tool.GetDescription(), 100); about != "" {
			line += "  " + about
		}
		if !tool.GetEnabled() {
			line += "  " + w.T("(off)")
		}
		tell(line)
	}
	if prompts, resources := probe.GetPrompts(), probe.GetResources(); prompts > 0 || resources > 0 {
		tell(w.T("It offers %s and %s.", w.N(prompts, "%d prompt", "%d prompts", prompts), w.N(resources, "%d resource", "%d resources", resources)))
	}
	if probe.GetOauth() && !probe.GetSignedIn() {
		tell(w.T("Responded without sign-in, but requires OAuth sign-in for tool calls."))
	}
	tools := len(probe.GetTools())
	return w.N(tools, "Connected. It offers %d tool.", "Connected. It offers %d tools.", tools), nil
}

// mcpReloaded tells the user what reconnecting the profile's servers did.
func mcpReloaded(app *core.App, w *lang.Language, answer *mcpv1.ReloadResponse) {
	lines := []string{w.T("Reconnected the MCP servers.")}
	if answer.GetCoalesced() {
		lines = []string{w.T("A reconnect that ended a moment ago already loaded these settings, so the servers were not reconnected again.")}
	}
	if names := answer.GetReconnected(); len(names) > 0 {
		lines = append(lines, w.T("Reconnected %s.", w.List(names...)))
	}
	if names := answer.GetAdded(); len(names) > 0 {
		lines = append(lines, w.T("Added %s.", w.List(names...)))
	}
	if names := answer.GetRemoved(); len(names) > 0 {
		lines = append(lines, w.T("Removed %s.", w.List(names...)))
	}
	tone := core.ToneGood
	if servers, tools := answer.GetServers(), answer.GetTools(); servers > 0 {
		lines = append(lines, w.T("%s ready across %s.", w.N(tools, "%d tool", "%d tools", tools), w.N(servers, "%d server", "%d servers", servers)))
	} else {
		lines = append(lines, w.T("No MCP server is connected."))
	}
	if session := answer.GetSessionServers(); len(session) > 0 {
		lines = append(lines, w.T("This session uses %s.", w.List(session...)))
	}
	if failed := answer.GetFailed(); len(failed) > 0 {
		tone = core.ToneWarn
		lines = append(lines, w.T("%s failed to connect. Test each server to see why.", w.List(failed...)))
	}
	app.Notify(core.Note{Tone: tone, Title: w.T("MCP servers"), Text: strings.Join(lines, " "), Key: "mcp"})
}

// mcpServerNote is the quiet note on a server's row: its state in words, and the tools it offers.
func mcpServerNote(w *lang.Language, server *mcpv1.Server) string {
	note := server.GetShown()
	if tools := server.GetTools(); tools > 0 && server.GetEnabled() {
		note = strings.TrimSpace(note + "  " + w.N(tools, "%d tool", "%d tools", tools))
	}
	return note
}

// mcpServerTone is how a server is doing, which its mark shows.
func mcpServerTone(server *mcpv1.Server) core.Tone {
	switch {
	case !server.GetEnabled():
		return core.ToneInfo
	case server.GetState() == "failed":
		return core.ToneError
	case server.GetNeedsAuth() || len(server.GetMissing()) > 0 || (server.GetOauth() && !server.GetSignedIn()):
		return core.ToneWarn
	case server.GetState() == "connected":
		return core.ToneGood
	}
	return core.ToneInfo
}

// mcpTransportWords says how a server is reached, by its transport.
func mcpTransportWords(w *lang.Language, transport string) string {
	switch transport {
	case "stdio":
		return w.T("Local command on the server host")
	case "http":
		return w.T("An address, over HTTP")
	case "sse":
		return w.T("An address, over server-sent events")
	}
	return transport
}

// mcpSignWords says how a server signs in and whether a sign-in is saved.
func mcpSignWords(w *lang.Language, server *mcpv1.Server) string {
	switch {
	case server.GetNeedsAuth():
		return w.T("Sign-in required.")
	case server.GetOauth() && server.GetSignedIn():
		return w.T("Signed in with OAuth")
	case server.GetOauth():
		return w.T("Not signed in.")
	case server.GetAuth() == "header":
		return w.T("API key in request header")
	}
	return ""
}

// mcpFilterWords says which of a server's tools its filter lets the agent use.
func mcpFilterWords(w *lang.Language, server *mcpv1.Server) string {
	switch {
	case server.GetIncluded() && len(server.GetInclude()) == 0:
		return w.T("Only the tools listed, and none are listed")
	case server.GetIncluded():
		return w.T("Only %s", w.List(server.GetInclude()...))
	case len(server.GetExclude()) > 0:
		return w.T("Every tool but %s", w.List(server.GetExclude()...))
	}
	return w.T("Every tool")
}

// mcpOutcomes lists, for one kind of request a server sends, how many ended each way, and nothing while every count is zero.
func mcpOutcomes(w *lang.Language, counts map[string]int32) string {
	parts := make([]string, 0, len(counts))
	for _, outcome := range slices.Sorted(maps.Keys(counts)) {
		n := counts[outcome]
		if n <= 0 {
			continue
		}
		switch outcome {
		case "requests":
			parts = append(parts, w.N(n, "%d request", "%d requests", n))
		case "errors":
			parts = append(parts, w.T("%d failed", n))
		case "tokens_used":
			parts = append(parts, w.N(n, "%d token", "%d tokens", n))
		case "tool_use_count":
			parts = append(parts, w.N(n, "%d tool use", "%d tool uses", n))
		case "accepted":
			parts = append(parts, w.T("%d answered", n))
		case "declined":
			parts = append(parts, w.T("%d declined", n))
		default:
			parts = append(parts, strings.ReplaceAll(outcome, "_", " ")+" "+w.Number(n))
		}
	}
	return strings.Join(parts, ", ")
}

// mcpCount returns the number of tools in words, and nothing for zero tools.
func mcpCount(w *lang.Language, tools int32) string {
	if tools <= 0 {
		return ""
	}
	return w.N(tools, "%d tool", "%d tools", tools)
}

// mcpSwitchWord is the title of the action that turns something on or off, by whether it is on.
func mcpSwitchWord(w *lang.Language, on bool) string {
	if on {
		return w.T("turn off")
	}
	return w.T("turn on")
}

// mcpService returns the MCP service at conn.
func mcpService(conn core.Conn) mcpv1connect.McpServiceClient {
	return mcpv1connect.NewMcpServiceClient(conn)
}

// mcpCloned reports whether server appears to have been cloned from source into the profile's mcp-installs folder.
func mcpCloned(server *mcpv1.Server) bool {
	if server.GetExtension() != "" || server.GetTransport() != "stdio" {
		return false
	}
	return strings.Contains(server.GetSettings(), "mcp-installs")
}

// mcpCopy puts text on the clipboard and notifies the user.
func mcpCopy(app *core.App, clip m.ClipboardHandle, text, said string) {
	clip.Copy(text)
	app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Copied"), Text: said, Key: "copy"})
}

// mcpWhen returns the time in a timestamp in local time, or the zero time without a timestamp.
func mcpWhen(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// mcpBrief returns text on one line: its first sentence when that is short enough, and otherwise the text cut at a word before most
// runes.
func mcpBrief(text string, most int) string {
	line := kit.OneLine(text)
	if end := strings.Index(line, ". "); end > 0 && len([]rune(line[:end+1])) <= most {
		return line[:end+1]
	}
	runes := []rune(line)
	if len(runes) <= most {
		return line
	}
	cut := string(runes[:most])
	if at := strings.LastIndexByte(cut, ' '); at > most/2 {
		cut = cut[:at]
	}
	return strings.TrimRight(cut, " ,.;:")
}

// mcpPretty returns JSON indented to read, or the text unchanged when it is not JSON.
func mcpPretty(text string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(strings.TrimSpace(text)), "", "  "); err != nil {
		return text
	}
	return out.String()
}

// mcpCommandLine writes a command and its arguments on one line, with quotes around the words that need them, as mcpSplit reads.
func mcpCommandLine(command string, args []string) string {
	if command == "" {
		return ""
	}
	words := make([]string, 0, len(args)+1)
	for _, word := range append([]string{command}, args...) {
		if word == "" || strings.ContainsFunc(word, func(r rune) bool { return unicode.IsSpace(r) || r == '"' || r == '\'' || r == '\\' }) {
			word = `"` + strings.ReplaceAll(strings.ReplaceAll(word, `\`, `\\`), `"`, `\"`) + `"`
		}
		words = append(words, word)
	}
	return strings.Join(words, " ")
}

// mcpSplit splits a command line into its words the way a shell reads plain words, words in single or double quotes, and backslashes.
func mcpSplit(w *lang.Language, line string) ([]string, error) {
	var words []string
	var word strings.Builder
	in, escaped := false, false
	quote := rune(0)
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped, in = false, true
		case r == '\\' && quote != '\'':
			escaped, in = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, in = r, true
		case unicode.IsSpace(r):
			if in {
				words = append(words, word.String())
				word.Reset()
				in = false
			}
		default:
			word.WriteRune(r)
			in = true
		}
	}
	if quote != 0 || escaped {
		return nil, errors.New(w.T("A quote in the command is not closed."))
	}
	if in {
		words = append(words, word.String())
	}
	return words, nil
}

// mcpNames splits text into the names it lists, separated by spaces or commas.
func mcpNames(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// mcpPairs writes variables as NAME=value lines, by name.
func mcpPairs(values map[string]string) string {
	lines := make([]string, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		lines = append(lines, name+"="+values[name])
	}
	return strings.Join(lines, "\n")
}

// mcpParsePairs reads NAME=value lines, and says which line is not one.
func mcpParsePairs(w *lang.Language, text string) (map[string]string, error) {
	pairs := map[string]string{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, errors.New(w.T("Write each variable as NAME=value, not %s.", line))
		}
		pairs[strings.TrimSpace(name)] = value
	}
	if len(pairs) == 0 {
		return nil, nil
	}
	return pairs, nil
}

// mcpSeconds writes a number of seconds for a form, and nothing when the number is zero.
func mcpSeconds(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	return strconv.FormatFloat(seconds, 'f', -1, 64)
}

// mcpParseSeconds reads a number of seconds a user typed, zero when they typed none.
func mcpParseSeconds(w *lang.Language, text string) (float64, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil || seconds <= 0 {
		return 0, errors.New(w.T("Give the wait as a number of seconds, such as 30."))
	}
	return seconds, nil
}

// mcpBool writes a toggle's value for a form.
func mcpBool(on bool) string {
	return strconv.FormatBool(on)
}
