package chat

import (
	"context"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Standing describes whether the profile can answer a new message, and what first-run setup needs from the user.
type Standing struct {
	Known     bool              // The server has answered the check
	Ready     bool              // A new message can be answered
	Why       string            // The server's explanation when Ready is false, with the remedy
	Model     string            // Model for new sessions, with its provider
	Due       bool              // Setup is due
	Attention setupv1.Attention // Kind of attention that setup needs from the user
	Step      string            // Remaining step, when setup needs only a single step
}

// Check asks the server whether a new message can be answered and what setup needs. The welcome screen and the status line show the
// result.
func (c *Controller) Check(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	next := Standing{}
	if chat, err := c.agent.Chat(ctx, &agentv1.ChatRequest{}); err == nil {
		next.Known, next.Ready, next.Why = true, chat.GetReady(), chat.GetUnready()
		next.Model = chat.GetModel()
		if title := chat.GetProviderTitle(); title != "" && next.Model != "" {
			next.Model = title + " " + next.Model
		}
	}
	if setup, err := setupv1connect.NewSetupServiceClient(c.env.Conn()).State(ctx, &setupv1.StateRequest{}); err == nil {
		next.Due, next.Attention, next.Step = setup.GetDue(), setup.GetAttention(), setup.GetAttentionStep()
	}
	c.standing.Set(next)
}

// Standing returns the last check's result.
func (c *Controller) Standing() Standing {
	return c.standing.Get()
}

// needs shows why the profile cannot answer and which setup steps remain, with a button for each problem. It is empty when messages
// can be answered and setup is complete.
var needs = component.New(func(c *state.Ctx, ctrl *Controller) element.Node {
	theme := state.Use(c, app.Theme)
	now := state.Use(c, ctrl.standing)
	env := ctrl.env
	if !now.Known {
		return nil
	}
	button := func(label string, primary bool, run func()) element.Node {
		material := style.Plain
		if primary {
			material = style.Solid
		}
		return component.Button(component.ButtonProps{Props: component.Props{
			Label: label, TabIndex: -1, Listeners: kit.OnClick(run),
			Style: style.Style{Height: 1, Surface: style.Surface{Material: material, Tone: style.Primary}},
		}})
	}
	var rows []element.Node
	if !now.Ready {
		rows = append(rows,
			component.Text(kit.Or(now.Why, kit.T("No model is ready to answer.")), style.Style{Ink: style.Ink{FG: theme.Warning}}),
		)
	}
	var ways []element.Node
	switch {
	case now.Attention == setupv1.Attention_ATTENTION_RUN:
		rows = append(rows, component.Text(kit.T("Setup is not finished. It guides you through everything icebath needs, step by step.")))
		ways = append(ways, button(kit.T("Run setup"), true, func() { env.Open("setup", "") }))
	case now.Attention == setupv1.Attention_ATTENTION_STEP && now.Step != "":
		rows = append(rows, component.Text(kit.T("Setup needs you for one step: %s.", now.Step)))
		ways = append(ways, button(kit.T("Continue setup"), true, func() { env.Open("setup", now.Step) }))
	}
	if !now.Ready {
		ways = append(ways, button(kit.T("Providers"), len(ways) == 0, func() { env.Open("providers", "") }))
	}
	if len(rows) == 0 {
		return nil
	}
	return component.Col(component.Props{Gap: 1, Padding: style.XY(1, 0), Border: style.Border{
		Frame: style.FrameRounded, Color: theme.Border,
	}}, component.Col(component.Props{}, rows...), component.Row(component.Props{Gap: 1}, ways...))
})
