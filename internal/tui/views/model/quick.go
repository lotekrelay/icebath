package model

import (
	"context"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Quick command types.
const (
	quickExec  = "exec"
	quickAlias = "alias"
)

// quickTab lists the user's own slash commands.
var quickTab = component.New(func(c *state.Ctx, set *settings) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.QuickCommandsResponse, error) {
		return agent(env).QuickCommands(ctx, &agentv1.QuickCommandsRequest{})
	})
	useReload(c, listed.Reload, set)
	edit := func(q *agentv1.QuickCommand) { editQuick(env, q, true, listed.Reload) }
	return kit.Body(kit.BodyProps{
		Plain:   true,
		About:   kit.T("A quick command is your own slash command. The model does not see a shell command's output."),
		Actions: []kit.Action{{Label: kit.T("New quick command"), Key: "a", Primary: true, Do: func() { editQuick(env, &agentv1.QuickCommand{Type: quickExec}, false, listed.Reload) }}},
	}, kit.Load(listed, func(r *agentv1.QuickCommandsResponse) element.Node {
		return landed(len(r.GetCommands()) > 0, kit.Table(kit.TableProps[*agentv1.QuickCommand]{
			Label: kit.T("Quick commands"), Items: r.GetCommands(), Key: (*agentv1.QuickCommand).GetName, Filter: len(r.GetCommands()) > 8,
			Empty: kit.T("There are no quick commands."),
			Columns: []kit.Column[*agentv1.QuickCommand]{
				{Title: kit.T("Command"), Width: 18, Text: func(q *agentv1.QuickCommand) string { return "/" + q.GetName() }},
				{Title: kit.T("Type"), Width: 15, Quiet: true, Text: func(q *agentv1.QuickCommand) string { return quickKind(q.GetType()) }},
				{Title: kit.T("Command to run"), Width: style.Fr(2), Text: (*agentv1.QuickCommand).GetCommand},
				{Title: kit.T("Description"), Width: style.Fr(1), Quiet: true, Text: (*agentv1.QuickCommand).GetDescription},
			},
			OnOpen: edit,
			Actions: func(q *agentv1.QuickCommand) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Run"), Key: "u", Primary: true, Do: func() { env.RunCommand("/" + q.GetName()) }},
					{Label: kit.T("Edit"), Key: "e", Do: func() { edit(q) }},
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Confirm: kit.T("Remove the quick command /%s?", q.GetName()),
						Run: func(ctx context.Context) error {
							answer, err := agent(env).RemoveQuickCommand(ctx, &agentv1.RemoveQuickCommandRequest{Name: q.GetName()})
							if err != nil {
								return err
							}
							gone(env, answer.GetRemoved(), kit.T("Quick command removed"))
							listed.Reload()
							return nil
						}},
				}
			},
		}))
	}))
})

// quickKind returns the display name for a quick command type.
func quickKind(kind string) string {
	if kind == quickAlias {
		return kit.T("Slash command")
	}
	return kit.T("Shell command")
}

// editQuick asks for a quick command's details and saves them. An existing command keeps its name.
func editQuick(env *kit.Env, q *agentv1.QuickCommand, there bool, done func()) {
	title := kit.T("New quick command")
	var hide []string
	if there {
		title, hide = kit.T("Edit /%s", q.GetName()), []string{"name"}
	}
	env.Ask(title, kit.FormProps{
		Message: q, Hide: hide, Yes: kit.T("Save"),
		Labels: map[string]string{
			"name": kit.T("Name"), "type": kit.T("Type"), "command": kit.T("Command to run"), "description": kit.T("Description"),
		},
		Hints: map[string]string{
			"name":        kit.T("Lowercase letters, digits, hyphens and underscores, for example disk."),
			"type":        kit.T("A shell command runs on the server's computer."),
			"command":     kit.T("For example, df -h for a shell command, or /model quick for a slash command."),
			"description": kit.T("A short description for the list."),
		},
		Choices: map[string][]kit.Choice{"type": {{Value: quickExec, Label: quickKind(quickExec)}, {Value: quickAlias, Label: quickKind(quickAlias)}}},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := agent(env).SaveQuickCommand(ctx, &agentv1.SaveQuickCommandRequest{Command: m.(*agentv1.QuickCommand)})
			if err == nil {
				env.Notify(style.Success, kit.T("Quick command saved"), kit.T("Run it with /%s.", answer.GetCommand().GetName()))
				done()
			}
			return err
		},
	})
}
