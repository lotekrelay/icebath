package messaging

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1/messagingv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type messageProps struct {
	app, title string
	to         string // The chat it goes to at first, as a target of the server. Empty takes the home chat.
	shut       func()
}

// letter is a message for a chat of an app.
type letter struct {
	to, other               string // The target, or "other" with the chat typed.
	text, subject, mentions string
}

// reaction is a reaction to a message in a chat.
type reaction struct {
	emoji, message string // An empty message means the one sent last.
	remove         bool
}

const other = "other"

// message sends a message to a chat of an app, such as to test it, and reacts to one there.
func message(p messageProps) element.Node {
	return box("Send a message in "+p.title, p.shut, messageForm(p))
}

var messageForm = component.New(func(c *state.Ctx, p messageProps) element.Node {
	targets := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*messagingv1.Target, error) {
		all, err := messagingv1connect.NewMessagingServiceClient(conn).Targets(ctx, &messagingv1.TargetsRequest{Platform: p.app})
		return slices.DeleteFunc(all.GetTargets(), func(t *messagingv1.Target) bool { return t.GetPlatform() != p.app }), err
	}, p.app)
	return ui.Show(targets, func(all []*messagingv1.Target) element.Node { return messageFields(fieldsProps{p, all}) })
})

type fieldsProps struct {
	messageProps
	targets []*messagingv1.Target
}

var messageFields = component.New(func(c *state.Ctx, p fieldsProps) element.Node {
	first := letter{to: other}
	for _, t := range p.targets {
		if t.GetTarget() == p.to || p.to == "" && (t.GetHome() || first.to == other) {
			first.to = t.GetTarget()
		}
	}
	if first.to == other {
		first.other = strings.TrimPrefix(p.to, p.app+":")
	}
	draft := state.UseBinding(c, state.Default(first))
	reacts, turnTo := state.UseState(c, false)
	last, sent := state.UseState(c, "") // The ID of the message sent last.
	target := func(a letter) (string, error) {
		if a.to != other {
			return a.to, nil
		}
		if strings.TrimSpace(a.other) == "" {
			return "", errors.New("Say which chat it goes to.")
		}
		return p.app + ":" + strings.TrimSpace(a.other), nil
	}
	send := link.Do(c, link.Act[letter]{Name: "Send the message", Inline: true, Call: func(ctx context.Context, conn link.Conn, a letter) (link.Outcome, error) {
		to, err := target(a)
		if err == nil && strings.TrimSpace(a.text) == "" {
			err = errors.New("Write the message first.")
		}
		if err != nil {
			return link.Outcome{}, err
		}
		request := &messagingv1.SendRequest{Target: to, Message: a.text, Subject: strings.TrimSpace(a.subject)}
		for _, name := range strings.Split(a.mentions, ",") {
			if name = strings.TrimSpace(name); name != "" {
				request.Mentions = append(request.Mentions, name)
			}
		}
		done, err := messagingv1connect.NewMessagingServiceClient(conn).Send(ctx, request)
		if err != nil {
			return link.Outcome{}, err
		}
		sent(done.GetMessageId())
		out := link.Did("It is sent to " + clean(done.GetTarget()) + ".")
		if done.GetHome() {
			out.Said = "It is sent to the home chat of " + p.title + "."
		}
		if len(done.GetDropped()) > 0 {
			out.Tone, out.Detail = link.Warned, strings.Join(done.GetDropped(), "\n")
		}
		return out, nil
	}, Done: func(letter, link.Outcome) { draft.Update(func(a letter) letter { a.text = ""; return a }) }})
	react := link.Do(c, link.Act[reaction]{Name: "React", Inline: true, Call: func(ctx context.Context, conn link.Conn, r reaction) (link.Outcome, error) {
		to, err := target(draft.Get())
		if err != nil {
			return link.Outcome{}, err
		}
		_, err = messagingv1connect.NewMessagingServiceClient(conn).React(ctx, &messagingv1.ReactRequest{Target: to, MessageId: cmp.Or(strings.TrimSpace(r.message), last), Emoji: strings.TrimSpace(r.emoji), Remove: r.remove})
		if r.remove {
			return link.Did("The reaction is gone."), err
		}
		return link.Did("The reaction is there."), err
	}})

	options := make([]component.Choice[string], 0, len(p.targets)+1)
	for _, t := range p.targets {
		badge := t.GetKind()
		if t.GetHome() {
			badge = "home chat"
		}
		options = append(options, component.Choice[string]{Item: component.Item{ID: t.GetTarget(), Label: flat(strings.Join(some(cmp.Or(t.GetName(), t.GetTarget()), t.GetTopic()), ", ")), Badge: badge, Description: t.GetTarget()}, Value: t.GetTarget()})
	}
	options = append(options, component.Choice[string]{Item: component.Item{ID: other, Label: "Another chat"}, Value: other})
	form := component.Form(component.FormProps[letter]{Field: component.Field[letter]{Value: draft}, Action: send.Submit, Render: func(a state.Binding[letter]) element.Node {
		var typed element.Node
		if a.Get().to == other {
			typed = component.Input(field("Chat", "The ID of the chat, or # and the name of a channel. Put :thread after it for a thread.", a.Field(func(a *letter) *string { return &a.other })))
		}
		words := component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Message", AutoFocus: true}, Hint: "Markdown works. MEDIA:/folder/picture.png sends a file of the server's computer.", Value: a.Field(func(a *letter) *string { return &a.text })}}})
		return formed("A message", ends(went(send), sends(sendsProps{yes: "Send it", busy: send.Pending(), shut: p.shut})),
			ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 12}}, Field: component.Field[string]{Props: component.Props{Label: "To"}, Value: a.Field(func(a *letter) *string { return &a.to })}}),
			typed, words, component.Input(field("First line", "Stands above the message, such as the title of an alert. It may stay empty.", a.Field(func(a *letter) *string { return &a.subject }))),
			component.Input(field("Mention", "Names, handles or IDs in the app, with commas between them. It may stay empty.", a.Field(func(a *letter) *string { return &a.mentions }))),
			ui.Buttons(false, ui.Can("React to a message there", "", func() { turnTo(true) })))
	}})
	if reacts {
		return reacting(reactingProps{react, last != "", func() { turnTo(false) }})
	}
	return form
})

type reactingProps struct {
	react link.Doing[reaction, struct{}]
	sent  bool
	back  func()
}

// reacting puts a reaction on a message in the chat the form above names, or takes it away.
var reacting = component.New(func(c *state.Ctx, p reactingProps) element.Node {
	which := "Empty takes the latest message of a person there."
	if p.sent {
		which = "Empty takes the message you sent last."
	}
	return component.Form(component.FormProps[reaction]{Field: component.Field[reaction]{Value: state.Default(reaction{emoji: "👍"})}, Action: p.react.Submit, Render: func(r state.Binding[reaction]) element.Node {
		emoji := field("Emoji", "The emoji, or its name where the app uses names, such as thumbsup.", r.Field(func(r *reaction) *string { return &r.emoji }))
		emoji.Required = true
		return column(arriving(emoji), component.Input(field("Message ID", which, r.Field(func(r *reaction) *string { return &r.message }))),
			component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: "Take the reaction away"}, Value: r.Field(func(r *reaction) *bool { return &r.remove })}}),
			went(p.react), sends(sendsProps{yes: "React", busy: p.react.Pending(), shut: p.back}))
	}})
})
