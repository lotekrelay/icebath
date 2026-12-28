package chatapps

import (
	"context"
	"time"

	"github.com/google/uuid"

	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// handoffProps are the props of handoffTab.
type handoffProps struct {
	known
	app string // Chat app from the argument
}

// handoffTab moves the chat's session to a chat app's home chat and shows the handoff's progress.
var handoffTab = component.New(func(c *state.Ctx, props handoffProps) element.Node {
	env := kit.Use(c)
	session := kit.UseSession(c)
	stage := kit.UseQuery(c, func(ctx context.Context) (*gatewayv1.HandoffStateResponse, error) {
		if session.ID == "" {
			return nil, nil
		}
		return gateway(env).HandoffState(ctx, &gatewayv1.HandoffStateRequest{Session: session.ID})
	}, session.ID)
	now := stage.Value.GetState()
	waiting := now == gatewayv1.HandoffStatus_HANDOFF_STATUS_PENDING
	// The server does not stream a handoff's progress, so its state is polled: often while the handoff is in progress, and rarely
	// otherwise.
	pace := 5 * time.Second
	if waiting || now == gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING {
		pace = time.Second
	}
	if session.ID == "" {
		pace = 0
	}
	state.UseInterval(c, pace, stage.Reload)
	if session.ID == "" {
		return kit.Empty(kit.T("The chat has no session. Send a message in the chat or open a session, then return here to hand off the session."))
	}

	choose := func() {
		if r, ok := props.row(props.app); ok {
			handOver(env, r, stage.Reload)
			return
		}
		var options []kit.Choice
		for _, r := range props.rows {
			if r.link.GetState() != gatewayv1.State_STATE_OFF {
				options = append(options, kit.Choice{Value: r.name, Label: r.link.GetTitle(), Badge: r.link.GetStanding(),
					About: kit.Or(r.made.GetHome(), kit.T("No home chat"))})
			}
		}
		if len(options) == 0 {
			env.Notify(style.Warning, kit.T("No chat app is turned on"), kit.T("Turn one on under \"Apps\" first."))
			return
		}
		env.Choose(kit.Choosing{Title: kit.T("Hand off the session to a chat app"), Options: options, Pick: func(_ context.Context, name string) error {
			if r, ok := props.row(name); ok {
				handOver(env, r, stage.Reload)
			}
			return nil
		}})
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Hand off"),
		About: kit.T("The session continues in a chat app's home chat, with the whole conversation so far. After that, messages typed here are not sent."),
		Actions: []kit.Action{
			{Label: kit.T("Hand off the session"), Key: "m", Primary: true, Disabled: pace == time.Second, Do: choose},
			{Label: kit.T("Stop waiting"), Key: "x", Tone: style.Danger, Hidden: !waiting, Do: func() { stopWaiting(env, session.ID, stage.Reload) }},
			{Label: kit.T("Reload"), Key: "r", Do: stage.Reload},
		},
	}, component.Col(component.Props{Key: "stage", Style: kit.Fill}, kit.Load(stage, func(r *gatewayv1.HandoffStateResponse) element.Node {
		words, tone := handoffWords(r.GetState())
		to := r.GetApp()
		if known, ok := props.row(to); ok {
			to = known.link.GetTitle()
		}
		return kit.Facts(
			kit.Fact{Label: kit.T("Session"), Value: kit.Or(session.Title, session.ID)},
			kit.Fact{Label: kit.T("Handoff"), Value: words, Tone: tone},
			kit.Fact{Label: kit.T("Chat app"), Value: to},
			kit.Fact{Label: kit.T("Error"), Value: r.GetError(), Tone: style.Danger},
		)
	})))
})

// handoffWords describes a handoff's state and returns its tone.
func handoffWords(stage gatewayv1.HandoffStatus) (string, style.Tone) {
	switch stage {
	case gatewayv1.HandoffStatus_HANDOFF_STATUS_PENDING:
		return kit.T("Waiting for an icebath process that is connected to the chat app"), style.Warning
	case gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING:
		return kit.T("The session is being moved"), style.Primary
	case gatewayv1.HandoffStatus_HANDOFF_STATUS_COMPLETED:
		return kit.T("Moved to the home chat, where the session continues"), style.Success
	case gatewayv1.HandoffStatus_HANDOFF_STATUS_FAILED:
		return kit.T("The session was not moved"), style.Danger
	}
	return kit.T("The session was not handed off"), style.Neutral
}

// handOver asks whether to move the chat's session to a chat app, and moves it. Afterwards it calls done, or opens the handoff tab if
// done is nil.
func handOver(env *kit.Env, r row, done func()) {
	session := env.Session()
	if session.ID == "" {
		env.Notify(style.Warning, kit.T("The chat has no session"), kit.T("Send a message in the chat or open a session first."))
		return
	}
	env.Confirm(kit.Confirmation{
		Title: kit.T("Hand off to %s", r.link.GetTitle()), Yes: kit.T("Hand off"), No: kit.T("Cancel"),
		Body: kit.T("Continue \"%s\" in %s's home chat? After that, messages typed here are not sent.",
			kit.Or(session.Title, session.ID), r.link.GetTitle()),
		Run: func(ctx context.Context) error {
			answer, err := gateway(env).Handoff(ctx, &gatewayv1.HandoffRequest{Session: session.ID, App: r.name, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			env.Notify(style.Success, kit.Or(answer.GetAppTitle(), r.link.GetTitle()), answer.GetMessage())
			if done == nil {
				env.Open(viewApps, "handoff")
			} else {
				done()
			}
			return nil
		},
	})
}

// stopWaiting fails a handoff that no process has picked up, with an optional reason from the user.
func stopWaiting(env *kit.Env, session string, done func()) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Stop waiting"), Label: kit.T("Reason"), Optional: true, Yes: kit.T("Stop waiting"),
		Hint: kit.T("Optional. The session stays here and keeps the reason you enter."),
		Submit: func(ctx context.Context, reason string) error {
			answer, err := gateway(env).HandoffFail(ctx, &gatewayv1.HandoffFailRequest{Session: session, Error: reason})
			if err != nil {
				return err
			}
			if answer.GetFailed() {
				env.Done(kit.T("The session stays here"))
			} else {
				words, tone := handoffWords(answer.GetState())
				env.Notify(tone, kit.T("It was too late to stop the handoff"), words)
			}
			done()
			return nil
		},
	})
}
