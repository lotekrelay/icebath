package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// mcpServing draws the serving tab: the MCP HTTP server where other programs use this profile's tools, its address and key, its
// session defaults, and the tools it serves, which the user may try.
var mcpServing = m.Component(func(c *m.Ctx, p mcpTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	reveal, setReveal := m.UseState(c, false)
	endpoint := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.EndpointResponse, error) {
		return mcpService(conn).Endpoint(ctx, &mcpv1.EndpointRequest{Profile: p.profile})
	}, nil, p.profile)
	served := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.ServeToolsResponse, error) {
		return mcpService(conn).ServeTools(ctx, &mcpv1.ServeToolsRequest{Profile: p.profile, Tools: true})
	}, nil, p.profile)
	again := func() {
		endpoint.Reload()
		served.Reload()
	}
	at := endpoint.Value
	on := at.GetEnabled()
	address := cmp.Or(at.GetLocalUrl(), at.GetUrl())
	key := at.GetKey()

	// set turns the MCP HTTP server on or off and tells the user what changed.
	set := func(ctx context.Context, conn core.Conn) error {
		answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Profile: p.profile,
			Key: "tools.mcp.serve.enabled", Value: mcpBool(!on)})
		if err != nil {
			return err
		}
		said := w.T("The MCP HTTP server is off. Programs can no longer reach this profile over MCP.")
		if !on {
			said = w.T("The MCP HTTP server is on. Programs can reach this profile at its URL with its key.")
		}
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP HTTP server"), Text: strings.TrimSpace(said + " " + answer.GetNote()), Key: "mcp"})
		return nil
	}
	// Turning the MCP HTTP server on lets other programs use the profile's tools, so confirm first.
	turn := func() {
		if on {
			run.Do(w.T("MCP HTTP server"), set, again)
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn on the MCP HTTP server?"), Detail: address, Action: w.T("Turn on"), Close: close,
				About: w.T("Any program with the key can then use this profile's chat app tools, and the agent's tools when it asks for them, " +
					"the way an MCP client does. Give the key only to programs you trust."),
				Run: func(context.Context) error {
					_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (struct{}, error) { return struct{}{}, set(ctx, conn) })
					if err == nil {
						again()
					}
					return err
				}})
		})
	}
	try := func() {
		tools := served.Value.GetTools()
		options := make([]kit.Option, 0, len(tools))
		for _, tool := range tools {
			group := w.T("Chat app tools")
			if tool.GetAgent() {
				group = w.T("The agent's tools")
			}
			options = append(options, kit.Option{Value: tool.GetName(), Title: tool.GetName(), About: kit.OneLine(tool.GetDescription()), Group: group})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Try a served MCP tool"), Options: options, Close: close,
				Loading: !served.Ready && served.Problem == "", Problem: served.Problem,
				Submit: func(_ context.Context, name string) error {
					for _, tool := range tools {
						if tool.GetName() == name {
							mcpTry(nav, w, app, p.profile, tool)
						}
					}
					return nil
				}})
		})
	}

	keyShown := w.T("Hidden")
	switch {
	case key == "":
		keyShown = at.GetWithheld()
	case reveal:
		keyShown = key
	}
	gets := w.T("The chat app tools")
	if at.GetTools() {
		gets = w.T("The chat app tools and the agent's tools")
		if at.GetAcceptHooks() {
			gets = w.T("The chat app tools and the agent's tools, with hooks that run without asking")
		}
	}
	var chat, agent []string
	for _, tool := range served.Value.GetTools() {
		line := tool.GetName()
		if about := mcpBrief(tool.GetDescription(), 90); about != "" {
			line += "  " + about
		}
		if tool.GetAgent() {
			agent = append(agent, line)
		} else {
			chat = append(chat, line)
		}
	}
	sample := ""
	if address != "" {
		sample = address + "\nAuthorization: Bearer <key>"
	}

	var body m.Node
	switch {
	case !endpoint.Ready && endpoint.Problem == "":
		body = kit.Empty(kit.EmptyProps{Loading: true})
	case !endpoint.Ready:
		body = kit.Empty(kit.EmptyProps{Problem: endpoint.Problem})
	default:
		state, tone := w.T("Off. Programs cannot reach this profile through MCP."), core.ToneInfo
		if on {
			state, tone = w.T("On. Programs with the key reach this profile through MCP."), core.ToneGood
		}
		body = kit.Scroll("mcp-serving",
			kit.Heading(th, w.T("This profile's MCP HTTP server"),
				w.T("MCP clients reach this profile's tools at this URL over Streamable HTTP.")),
			kit.Facts([]kit.Fact{
				{Name: w.T("State"), Value: state, Tone: tone},
				{Name: w.T("Local address"), Value: at.GetLocalUrl(), Code: true},
				{Name: w.T("Remote address"), Value: cmp.Or(at.GetUrl(), at.GetProblem()), Code: at.GetUrl() != "",
					Tone: mcpWithheldTone(at.GetUrl())},
				{Name: w.As("credential", "Key"), Value: keyShown, Code: reveal && key != "", Tone: mcpWithheldTone(key)},
				{Name: w.T("Kept as"), Value: at.GetKeyVariable(), Code: true},
				{Name: w.T("A session gets"), Value: gets},
				{Name: w.T("Sessions open"), Value: mcpOpenSessions(w, at.GetSessions())},
			}),
			kit.Part(th, w.T("Connecting a program"),
				kit.Quiet(th, w.T("A program sends the key in an Authorization header with each request. Query parameters on the URL configure the "+
					"session: tools=1 or 0 includes or omits agent tools, accept_hooks=1 or 0 runs hooks without asking, and folder paths can be "+
					"passed as the working folder parameter.")),
				kit.Block(th, sample)),
			kit.Part(th, w.T("Instructions for clients"), kit.Quiet(th, served.Value.GetInstructions())),
			kit.Part(th, w.T("Chat app tools"), kit.Items(th, core.ToneInfo, chat...)),
			kit.Part(th, w.T("The agent's tools, for a session that asks for them"), kit.Items(th, core.ToneInfo, agent...)),
			kit.Quiet(th, served.Problem),
		)
	}
	return kit.Page(mcpFrame(w, p, run.Busy || endpoint.Loading || served.Loading, "", []kit.Action{
		{Key: "space", Title: mcpSwitchWord(w, on), Off: off(!endpoint.Ready, w.T("Still loading MCP HTTP server status.")), Run: turn},
		{Key: "c", Title: w.T("copy the address"), Off: off(address == "", cmp.Or(at.GetProblem(), w.T("The server is not listening on an address."))),
			Run: func() { mcpCopy(app, clip, address, w.T("Copied server address to clipboard.")) }},
		{Key: "K", Title: w.T("copy the key"), Off: off(key == "", cmp.Or(at.GetWithheld(), w.T("There is no key to copy."))), Run: func() {
			mcpCopy(app, clip, key, w.T("Copied key to clipboard."))
		}},
		{Key: "v", Title: mcpRevealWord(w, reveal), Off: off(key == "", cmp.Or(at.GetWithheld(), w.T("There is no key to show."))),
			Run: func() { setReveal(!reveal) }},
		{Key: "t", Title: w.T("try a tool"), Off: off(len(served.Value.GetTools()) == 0, w.T("There are no tools to try.")), Run: try},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.mcp.serve") }},
		{Key: "R", Title: w.T("refresh"), Quiet: true, Run: again},
	}), body)
})

// mcpTry asks for arguments to a served MCP tool, runs it once like an MCP client, and shows the result.
func mcpTry(nav kit.Nav, w *lang.Language, app *core.App, profile string, tool *mcpv1.ServeTool) {
	name := tool.GetName()
	fields := []kit.Field{{Key: "arguments", Label: w.T("Arguments"), Kind: kit.FieldLong, Value: "{}",
		Help: w.T("A JSON object that matches the schema below.") + "\n" + mcpPretty(tool.GetSchema())}}
	about := w.T("A chat app tool. It runs right away, the same way it runs for an MCP client.")
	if tool.GetAgent() {
		fields = append(fields, kit.Field{Key: "folder", Label: w.T("Folder"), Hint: w.T("The profile's folder for new sessions"),
			Help: w.T("The folder on the server host where the tool runs.")})
		about = w.T("One of the agent's tools. It runs right away without approvals, the same way it runs for an MCP client.")
	}
	if described := kit.OneLine(tool.GetDescription()); described != "" {
		about = described + "\n\n" + about
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Try %s", name), About: about,
			Action: w.As("verb", "Run"), Close: close, Fields: fields,
			Submit: func(ctx context.Context, values map[string]string) error {
				arguments := cmp.Or(strings.TrimSpace(values["arguments"]), "{}")
				result, failed := "", false
				if tool.GetAgent() {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.CallToolResponse, error) {
						return mcpService(conn).CallTool(ctx, &mcpv1.CallToolRequest{Profile: profile, Name: name, Arguments: arguments,
							Directory: strings.TrimSpace(values["folder"]), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					result, failed = answer.GetResult(), answer.GetFailed()
				} else {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.BridgeResponse, error) {
						return mcpService(conn).Bridge(ctx, &mcpv1.BridgeRequest{Profile: profile, Name: name, Arguments: arguments,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					result, failed = mcpPretty(answer.GetResult()), answer.GetFailed()
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("What %s returned", name), Text: cmp.Or(result, w.T("It returned nothing.")),
						Failed: failed, Close: close})
				})
				return nil
			}})
	})
}

// mcpWithheldTone returns the tone for a fact the MCP HTTP server may withhold or lack: quiet when present, warning otherwise.
func mcpWithheldTone(given string) core.Tone {
	if given == "" {
		return core.ToneWarn
	}
	return core.ToneInfo
}

// mcpOpenSessions formats how many MCP sessions are open on the HTTP server, or returns empty when zero.
func mcpOpenSessions(w *lang.Language, sessions int32) string {
	if sessions <= 0 {
		return ""
	}
	return w.Number(sessions)
}

// mcpRevealWord is the title of the action that shows or hides the key, by whether it shows.
func mcpRevealWord(w *lang.Language, shown bool) string {
	if shown {
		return w.T("hide the key")
	}
	return w.T("show the key")
}
