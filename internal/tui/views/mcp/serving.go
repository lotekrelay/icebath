package mcp

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Settings for the endpoint that lets other programs connect to icebath.
const (
	serveKey      = "tools.mcp.serve"
	serveEnabled  = serveKey + ".enabled"
	serveTools    = serveKey + ".tools"
	serveUnasked  = serveKey + ".accept_hooks"
	tabConnect    = "connect"
	tabServeTools = "tools"
)

// servingTab shows icebath as an MCP server: how another program connects to it, and the tools that it offers.
var servingTab = component.New(func(_ *state.Ctx, d desk) element.Node {
	return kit.Tabs(tabConnect,
		kit.Tab{ID: tabConnect, Label: kit.T("Connect a program"), Content: endpointTab(d)},
		kit.Tab{ID: tabServeTools, Label: kit.T("Tools it offers"), Content: offeredTab(d)},
	)
})

// endpointTab shows the endpoint's address and key, and turns the endpoint on and off.
var endpointTab = component.New(func(c *state.Ctx, d desk) element.Node {
	env := d.env
	shown, show := state.UseState(c, false)
	got := kit.UseQuery(c, func(ctx context.Context) (*mcpv1.EndpointResponse, error) {
		return d.api().Endpoint(ctx, &mcpv1.EndpointRequest{Profile: d.profile})
	}, d.profile)
	state.UseInterval(c, refreshEvery, got.Reload)
	r := got.Value
	address := kit.Or(r.GetUrl(), r.GetLocalUrl())
	if icebath.SameComputer(env.Client.Reach().Server) {
		address = kit.Or(r.GetLocalUrl(), r.GetUrl())
	}
	turn := func(on bool, key, yes, no string) kit.Action {
		label := yes
		if on {
			label = no
		}
		return kit.Action{Label: label, Run: func(ctx context.Context) error { return d.set(ctx, label, key, !on, got.Reload) }}
	}
	enable := turn(r.GetEnabled(), serveEnabled, kit.T("Turn the endpoint on"), kit.T("Turn the endpoint off"))
	enable.Key, enable.Primary = "o", !r.GetEnabled()
	reveal := kit.Action{Label: kit.T("Show the key"), Key: "s", Hidden: r.GetKey() == "", Do: func() { show(!shown) }}
	if shown {
		reveal.Label = kit.T("Hide the key")
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Serve icebath"),
		About: kit.T("Other programs that support MCP can use your chats and the agent's tools through this address."),
		Actions: []kit.Action{
			enable,
			turn(r.GetTools(), serveTools, kit.T("Offer the agent's tools"), kit.T("Leave out the agent's tools")),
			turn(r.GetAcceptHooks(), serveUnasked, kit.T("Run hooks without asking"), kit.T("Ask before running hooks")),
			{Label: kit.T("Copy the address"), Key: "c", Hidden: address == "", Do: func() { env.Copy(address) }},
			{Label: kit.T("Copy the key"), Key: "k", Hidden: r.GetKey() == "", Do: func() { env.Copy(r.GetKey()) }},
			{Label: kit.T("Copy a configuration"), Key: "j", Hidden: r.GetKey() == "" || address == "",
				Do: func() { env.Copy(clientSettings(address, r.GetKey())) }},
			reveal,
		}},
		kit.Load(got, func(r *mcpv1.EndpointResponse) element.Node {
			key := r.GetWithheld()
			if r.GetKey() != "" {
				key = strings.Repeat("•", 12)
				if shown {
					key = r.GetKey()
				}
			}
			standing, tone := kit.T("On"), style.Success
			if !r.GetEnabled() {
				standing, tone = kit.T("Off. Other programs cannot connect."), style.Warning
			}
			sample := ""
			if address != "" {
				sample = clientSettings(address, key)
			}
			var example element.Node
			if sample != "" {
				example = kit.Section(kit.T("Configuration for a program"), code(sample))
			}
			return scroll(
				kit.Facts(
					kit.Fact{Label: kit.T("Endpoint"), Value: standing, Tone: tone},
					kit.Fact{Label: kit.T("On the server's computer"), Value: kit.Or(r.GetLocalUrl(), kit.T("The server is not listening on any address."))},
					kit.Fact{Label: kit.T("From other computers"), Value: kit.Or(r.GetUrl(), r.GetProblem())},
					kit.Fact{Label: kit.T("Key"), Value: key, Hint: kit.T("A program sends it as a bearer token.")},
					kit.Fact{Label: kit.T("Key variable"), Value: r.GetKeyVariable()},
					kit.Fact{Label: kit.T("The agent's tools"), Value: offeredWords(r.GetTools())},
					kit.Fact{Label: kit.T("Hooks run without asking"), Value: yesNo(r.GetAcceptHooks())},
					kit.Fact{Label: kit.T("Open sessions"), Value: kit.Number(r.GetSessions())},
				),
				example,
				kit.Section(kit.T("Programs that cannot use an address"), component.Text(kit.T("Some programs start an MCP server themselves and talk to it over its "+
					"standard input and output. They need to start a small relay that passes each line to icebath with the McpService.Serve call. "+
					"A relay built with the icebath client for Go does this with ServeMCP. It signs in like any other client, so it does not need a key, "+
					"and it works while the endpoint is off. If a program can use an address, give it the address above and the key."))),
			)
		}))
})

// offeredWords describes whether programs get the agent's tools.
func offeredWords(on bool) string {
	if on {
		return kit.T("Offered, unless a program declines them")
	}
	return kit.T("Left out, unless a program asks for them")
}

// yesNo returns the word for yes or for no.
func yesNo(yes bool) string {
	if yes {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// clientSettings returns the configuration that connects a program to icebath at an address, in the common mcpServers format.
func clientSettings(address, key string) string {
	encoded, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"icebath": map[string]any{
		"type": "http", "url": address, "headers": map[string]any{"Authorization": "Bearer " + key},
	}}}, "", "  ")
	return string(encoded)
}

// set saves an on or off setting. If the server requires the user's consent first, a confirmation shows the server's own message.
func (d desk) set(ctx context.Context, title, key string, on bool, done func()) error {
	write := func(ctx context.Context, consented bool) error {
		answer, err := d.settings().Set(ctx, &configv1.SetRequest{
			Profile: d.profile, Key: key, Value: strconv.FormatBool(on), Consented: consented,
		})
		if err == nil {
			d.env.Notify(style.Success, title, kit.Or(answer.GetNote(), kit.T("Saved.")))
			done()
		}
		return err
	}
	err := write(ctx, false)
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Marked(icebath.DetailConfigConsent) {
		d.env.Confirm(kit.Confirmation{Title: title, Body: refusal.Message, Tone: style.Warning, Run: func(ctx context.Context) error {
			return write(ctx, true)
		}})
		return nil
	}
	return err
}

// offeredTab lists the tools that icebath serves and lets the user call them by hand.
var offeredTab = component.New(func(c *state.Ctx, d desk) element.Node {
	agent, setAgent := state.UseState(c, true)
	got := kit.UseQuery(c, func(ctx context.Context) (*mcpv1.ServeToolsResponse, error) {
		return d.api().ServeTools(ctx, &mcpv1.ServeToolsRequest{Profile: d.profile, Tools: agent})
	}, d.profile, agent)
	which := kit.Action{Label: kit.T("Show the agent's tools"), Key: "a", Do: func() { setAgent(!agent) }}
	if agent {
		which.Label = kit.T("Leave out the agent's tools")
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Serve icebath"), Actions: []kit.Action{
		which,
		{Label: kit.T("Instructions for programs"), Key: "i", Disabled: got.Value.GetInstructions() == "", Do: func() {
			d.env.Show(kit.T("Instructions for programs"), component.Markdown(component.MarkdownProps{Content: got.Value.GetInstructions()}))
		}},
		{Label: kit.T("Approve every hook"), Key: "h", Tone: style.Danger,
			Confirm: kit.T("Approve every hook in this profile? They then run without asking when other programs call tools."),
			Run: func(ctx context.Context) error {
				_, err := d.api().ServeTools(ctx, &mcpv1.ServeToolsRequest{Profile: d.profile, Tools: true, AcceptHooks: true})
				if err == nil {
					d.env.Done(kit.T("Every hook is approved"))
				}
				return err
			}},
	}}, kit.Load(got, func(r *mcpv1.ServeToolsResponse) element.Node {
		open := func(t *mcpv1.ServeTool) { d.env.Push(t.GetName(), callPage(callProps{desk: d, tool: t})) }
		return kit.Table(kit.TableProps[*mcpv1.ServeTool]{
			Label: kit.T("Tools that icebath offers"), Items: r.GetTools(), Key: (*mcpv1.ServeTool).GetName, Filter: true,
			Columns: []kit.Column[*mcpv1.ServeTool]{
				{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*mcpv1.ServeTool).GetName},
				{Title: kit.T("Kind"), Width: 10, Text: toolKind},
				{Title: kit.T("Description"), Width: style.Fr(4), Text: (*mcpv1.ServeTool).GetDescription, Quiet: true},
			},
			OnOpen: open,
			Actions: func(t *mcpv1.ServeTool) []kit.Action {
				return []kit.Action{{Label: kit.T("Call it by hand"), Key: "t", Do: func() { open(t) }}}
			},
		})
	}))
})

// toolKind describes whether a tool belongs to the agent or is for chats.
func toolKind(t *mcpv1.ServeTool) string {
	if t.GetAgent() {
		return kit.T("Agent")
	}
	return kit.T("Chats")
}

// callProps are the props of callPage.
type callProps struct {
	desk desk
	tool *mcpv1.ServeTool
}

// callPage calls a tool that icebath serves, in the same way as another program, and shows the result.
var callPage = component.New(func(c *state.Ctx, props callProps) element.Node {
	d, t := props.desk, props.tool
	args, setArgs := state.UseState(c, template(t.GetSchema()))
	folder, setFolder := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	result, setResult := state.UseState(c, "")
	failed, setFailed := state.UseState(c, "")
	run := func(ctx context.Context) error {
		setBusy(true)
		setFailed("")
		setResult("")
		defer setBusy(false)
		text, bad, err := d.call(ctx, t, args, folder)
		switch {
		case err != nil:
			setFailed(kit.Said(err))
		case bad:
			setFailed(kit.T("The tool reported a failure."))
			setResult(text)
		default:
			setResult(kit.Or(text, kit.T("The tool returned nothing.")))
		}
		return nil
	}
	call := kit.Action{Label: kit.T("Call"), Key: "ctrl+s", Global: true, Primary: true, Tone: style.Primary, Disabled: busy, Run: run}
	if t.GetAgent() || t.GetName() == "messages_send" || t.GetName() == "permissions_respond" {
		call.Confirm = kit.T("Call %s? It runs right away, without asking for approval.", t.GetName())
	}
	var where, problem element.Node
	if t.GetAgent() {
		where = component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: kit.T("Folder")}, Value: state.Bind(folder, setFolder),
			Hint: kit.T("The tool's working folder on the server's computer. If you leave it empty, the profile's folder for new sessions is used."),
		}}})
	}
	if failed != "" {
		problem = kit.Banner(style.Danger, failed)
	}
	answer := kit.Quiet(kit.T("The tool's result appears here."))
	switch {
	case busy:
		answer = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Running the tool")}})
	case result != "":
		answer = code(result)
	case failed != "":
		answer = nil
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{call}}, kit.Split("mcp-call", 0.5,
		scroll(
			component.TextArea(component.TextAreaProps{Rows: 4, MaxRows: 12, ExternalEditor: true, TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Arguments"), AutoFocus: true}, Value: state.Bind(args, setArgs), Hint: kit.T("A JSON object."),
				},
			}}),
			where,
			component.Text(t.GetDescription()),
			kit.Section(kit.T("Argument schema"), code(t.GetSchema())),
		),
		scroll(kit.Strong(kit.T("Result")), problem, answer),
	))
})

// call runs a tool with arguments. Only the agent's tools use the folder.
func (d desk) call(ctx context.Context, t *mcpv1.ServeTool, args, folder string) (result string, failed bool, err error) {
	if t.GetAgent() {
		answer, err := d.api().CallTool(ctx, &mcpv1.CallToolRequest{
			Profile: d.profile, Name: t.GetName(), Arguments: args, Directory: folder, RequestId: uuid.NewString(),
		})
		return answer.GetResult(), answer.GetFailed(), err
	}
	answer, err := d.api().Bridge(ctx, &mcpv1.BridgeRequest{Profile: d.profile, Name: t.GetName(), Arguments: args, RequestId: uuid.NewString()})
	return answer.GetResult(), answer.GetFailed(), err
}

// template returns a JSON object with a default or empty value for each argument that a tool's schema requires.
func template(schema string) string {
	var s struct {
		Properties map[string]struct {
			Type    any `json:"type"`
			Default any `json:"default"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if json.Unmarshal([]byte(schema), &s) != nil || len(s.Required) == 0 {
		return "{}"
	}
	args := map[string]any{}
	for _, name := range s.Required {
		p := s.Properties[name]
		switch {
		case p.Default != nil:
			args[name] = p.Default
		case p.Type == "integer", p.Type == "number":
			args[name] = 0
		case p.Type == "boolean":
			args[name] = false
		case p.Type == "array":
			args[name] = []any{}
		case p.Type == "object":
			args[name] = map[string]any{}
		default:
			args[name] = ""
		}
	}
	encoded, err := json.MarshalIndent(args, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
