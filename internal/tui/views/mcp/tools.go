package mcp

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// toolsTab shows a server's tools and turns them on and off for the agent.
var toolsTab = component.New(func(c *state.Ctx, props serverProps) element.Node {
	d, s := props.desk, props.server
	name := s.GetName()
	// A connected server's tools come from its existing connection. For any other server, a connection is made once to read them.
	probed := asked(c, kit.UseQuery(c, func(ctx context.Context) (*mcpv1.ProbeResponse, error) {
		return d.api().Probe(ctx, &mcpv1.ProbeRequest{Profile: d.profile, Name: name, Live: true})
	}, d.profile, name), filterWords(s))
	filter := func(label string, request *mcpv1.SetFilterRequest) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			if _, err := d.api().SetFilter(ctx, request); err != nil {
				return err
			}
			changed()
			d.env.Done(label)
			return nil
		}
	}
	tools := probed.Value.GetTools()
	turn := func(on map[string]bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := d.api().SetTools(ctx, &mcpv1.SetToolsRequest{Profile: d.profile, Name: name, Tools: on})
			if err != nil {
				return err
			}
			changed()
			d.env.Done(kit.T("%d of %d tools are on", answer.GetOn(), answer.GetTotal()))
			return nil
		}
	}
	none := map[string]bool{}
	for _, t := range tools {
		none[t.GetName()] = false
	}
	actions := []kit.Action{
		{Label: kit.T("Turn all on"), Key: "a", Disabled: len(tools) == 0,
			Run: filter(kit.T("Every tool is on"), &mcpv1.SetFilterRequest{Profile: d.profile, Name: name, Clear: true})},
		{Label: kit.T("Turn all off"), Key: "n", Disabled: len(tools) == 0, Run: turn(none),
			Confirm: kit.T("Turn off every tool from %s? This replaces the filter, and the agent cannot use any of the server's tools.", name)},
		{Label: kit.T("Edit the filter"), Key: "f", Do: func() { d.editFilter(s) }},
		{Label: kit.T("Reload the tools"), Key: "r", Do: probed.Reload},
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This server"), Actions: actions},
		kit.Quiet(kit.T("The agent may use: %s", filterWords(s))),
		kit.Load(probed, func(r *mcpv1.ProbeResponse) element.Node {
			if !r.GetOk() && len(r.GetTools()) == 0 {
				return component.Col(component.Props{Gap: 1},
					kit.Banner(style.Danger, kit.Or(r.GetError(), kit.T("Could not connect to the server."))),
					kit.Quiet(r.GetNextStep()))
			}
			return kit.Table(kit.TableProps[*mcpv1.ToolSummary]{
				Label: kit.T("Tools from %s", name), Items: r.GetTools(), Key: (*mcpv1.ToolSummary).GetName, Filter: len(r.GetTools()) > 8,
				Empty: kit.T("The server does not offer any tools."),
				Columns: []kit.Column[*mcpv1.ToolSummary]{
					{Title: kit.T("Agent"), Width: 9, Text: func(t *mcpv1.ToolSummary) string { return onOff(t.GetEnabled()) },
						Tone: func(t *mcpv1.ToolSummary) style.Tone { return onTone(t.GetEnabled()) }},
					{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*mcpv1.ToolSummary).GetName},
					{Title: kit.T("Description"), Width: style.Fr(4), Text: (*mcpv1.ToolSummary).GetDescription, Quiet: true},
					{Title: kit.T("Behavior"), Width: style.Fr(2), Text: func(t *mcpv1.ToolSummary) string { return hintWords(t.GetHints()) }, Quiet: true},
				},
				OnOpen: func(t *mcpv1.ToolSummary) {
					d.env.Show(t.GetName(), component.Col(component.Props{Gap: 1},
						component.Markdown(component.MarkdownProps{Content: t.GetDescription()}),
						kit.Facts(
							kit.Fact{Label: kit.T("Agent"), Value: onOff(t.GetEnabled()), Tone: onTone(t.GetEnabled())},
							kit.Fact{Label: kit.T("Behavior"), Value: hintWords(t.GetHints()), Hint: kit.T("Reported by the server.")},
							kit.Fact{Label: kit.T("Size"), Value: sizeWords(r.GetSchemaChars()[t.GetName()]),
								Hint: kit.T("The space its description and its schema use in each model request.")},
						)))
				},
				Actions: func(t *mcpv1.ToolSummary) []kit.Action {
					label := kit.T("Turn on")
					if t.GetEnabled() {
						label = kit.T("Turn off")
					}
					return []kit.Action{{Label: label, Key: "o", Run: turn(map[string]bool{t.GetName(): !t.GetEnabled()})}}
				},
			})
		}))
})

// onOff returns the word for on or for off.
func onOff(on bool) string {
	if on {
		return kit.T("On")
	}
	return kit.T("Off")
}

// onTone returns the tone for on or for off.
func onTone(on bool) style.Tone {
	if on {
		return style.Success
	}
	return style.Neutral
}

// sizeWords returns a number of characters in words. It returns an empty string for zero.
func sizeWords(chars int32) string {
	if chars == 0 {
		return ""
	}
	return kit.N(chars, "%s character", "%s characters", kit.Number(chars))
}

// editFilter edits the names and patterns in a server's tool filter.
func (d desk) editFilter(s *mcpv1.Server) {
	request := &mcpv1.SetFilterRequest{Profile: d.profile, Name: s.GetName(), Mode: "include", Values: s.GetInclude()}
	if !s.GetIncluded() {
		request.Mode, request.Values = "exclude", s.GetExclude()
	}
	d.env.Ask(kit.T("Tool filter for %s", s.GetName()), kit.FormProps{
		Message: request, Only: []string{"mode", "values", "clear"}, Yes: kit.T("Save"), Tone: style.Primary,
		Labels: map[string]string{"mode": kit.T("The agent may use"), "values": kit.T("Tools"), "clear": kit.T("Remove the filter")},
		Hints: map[string]string{
			"mode":   kit.T("Whether the list contains the tools that are on or the tools that are off."),
			"values": kit.T("Names and patterns such as read_*, one per line."), "clear": kit.T("Turns every tool on and ignores the list."),
		},
		Choices: map[string][]kit.Choice{"mode": {
			{Value: "include", Label: kit.T("Only the tools in the list")}, {Value: "exclude", Label: kit.T("All tools except those in the list")},
		}},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			filled := m.(*mcpv1.SetFilterRequest)
			filled.Values = trimmed(strings.Join(filled.GetValues(), "\n"))
			if _, err := d.api().SetFilter(ctx, filled); err != nil {
				return err
			}
			changed()
			d.env.Done(kit.T("The filter is saved"))
			return nil
		},
	})
}
