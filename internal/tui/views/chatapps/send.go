package chatapps

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1/messagingv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the send view.
const (
	tabMessage  = "message"
	tabReaction = "reaction"
	tabTargets  = "targets"
)

// outgoing is the message or reaction entered in the send view.
type outgoing struct {
	target   string // Destination for a message or a reaction
	subject  string
	message  string
	mentions string // People, separated by commas
	files    []string
	reactTo  string // Message ID for the reaction
	emoji    string
	remove   bool // Removes the reaction
}

// parseSend reads the /send argument: a target and a message, list and a chat app, or react with a target and a message ID.
func parseSend(arg string) (tab, platform string, out outgoing) {
	first, rest, _ := strings.Cut(strings.TrimSpace(arg), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(first) {
	case "list":
		return tabTargets, strings.ToLower(rest), out
	case "react":
		out.target, out.reactTo, _ = strings.Cut(rest, " ")
		return tabReaction, "", out
	}
	out.target, out.message = first, rest
	return tabMessage, "", out
}

// messaging returns the client for sending messages to chat apps.
func messaging(env *kit.Env) messagingv1connect.MessagingServiceClient {
	return messagingv1connect.NewMessagingServiceClient(env.Conn())
}

// sendView sends a message to a chat, reacts to a message there, and lists where a message can go.
var sendView = component.New(func(c *state.Ctx, arg string) element.Node {
	start, platform, first := parseSend(arg)
	tab := state.UseBinding(c, state.Default(start))
	out := state.UseBinding(c, state.Default(first))
	target := out.Field(func(o *outgoing) *string { return &o.target })
	return kit.Body(kit.BodyProps{}, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Selected: tab, KeepMounted: true,
		Panels: []component.Panel{
			{Item: component.Item{ID: tabMessage, Label: kit.T("Message")}, Content: composer(composerProps{out: out, react: func(to, id string) {
				out.Update(func(o outgoing) outgoing {
					o.target, o.reactTo = to, id
					return o
				})
				tab.Set(tabReaction)
			}})},
			{Item: component.Item{ID: tabReaction, Label: kit.T("Reaction")}, Content: reaction(out)},
			{Item: component.Item{ID: tabTargets, Label: kit.T("Destinations")}, Content: targetsTab(targetsProps{
				platform: platform,
				write: func(to string) {
					target.Set(to)
					tab.Set(tabMessage)
				},
				react: func(to string) {
					target.Set(to)
					tab.Set(tabReaction)
				},
			})},
		},
	}))
})

// targetField asks for the destination chat and offers the known chats to choose from.
func targetField(env *kit.Env, target state.Binding[string]) element.Node {
	return withPick(kit.T("To"), kit.T("A chat app's name alone means its home chat. For another chat, add a colon and its ID or #name, optionally followed by a thread."),
		kit.T("Choose"), target, func() {
			env.PickOption(kit.OptionPick{Title: kit.T("Send to"), Picks: "chat", Pick: func(_ context.Context, o *configv1.Option) error {
				target.Set(o.GetValue())
				return nil
			}})
		})
}

// composerProps are the props of composer.
type composerProps struct {
	out   state.Binding[outgoing]
	react func(target, message string) // Opens the reaction tab for a message
}

// composer is the form for writing and sending a message.
var composer = component.New(func(c *state.Ctx, props composerProps) element.Node {
	env := kit.Use(c)
	sending := useWork(c)
	sent, setSent := state.UseState(c, (*messagingv1.SendResponse)(nil))
	out := props.out
	now := out.Get()
	// The files are on the server's computer, and only a client on that computer may send them.
	here := icebath.SameComputer(env.Client.Reach().Server)
	send := func() {
		if strings.TrimSpace(now.target) == "" {
			sending.setFail(kit.T("Choose a chat first."))
			return
		}
		if strings.TrimSpace(now.message) == "" && len(now.files) == 0 {
			sending.setFail(kit.T("Write a message, or add a file."))
			return
		}
		setSent(nil)
		sending.run(func(ctx context.Context) error {
			answer, err := messaging(env).Send(ctx, &messagingv1.SendRequest{
				Target: strings.TrimSpace(now.target), Message: withFiles(now.message, now.files), Subject: strings.TrimSpace(now.subject),
				Mentions: listed(now.mentions), RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			setSent(answer)
			out.Update(func(o outgoing) outgoing {
				o.subject, o.message, o.mentions, o.files = "", "", "", nil
				return o
			})
			return nil
		})
	}
	files := make([]element.Node, len(now.files))
	for i, path := range now.files {
		files[i] = component.Row(component.Props{Key: path, Gap: 1, FlexShrink: style.Off}, kit.Quiet(path), kit.Buttons(kit.Action{
			Label: kit.T("Remove"), Do: func() {
				out.Field(func(o *outgoing) *[]string { return &o.files }).Update(func(all []string) []string {
					return slices.DeleteFunc(slices.Clone(all), func(other string) bool { return other == path })
				})
			},
		}))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Message"), Actions: []kit.Action{
		{Label: kit.T("Send"), Key: "ctrl+s", Global: true, Primary: true, Disabled: sending.busy, Do: send},
		{Label: kit.T("Add a file"), Key: "f", Hidden: !here, Do: func() {
			env.PickFile(kit.FilePick{Title: kit.T("File to send"), Pick: func(_ context.Context, path string) error {
				if !filepath.IsAbs(path) {
					path = env.ExpandPath(path)
				}
				if strings.ContainsAny(path, "\"\n") {
					return errors.New(kit.T("A file with a quote or a line break in its name cannot be sent. Rename it first."))
				}
				out.Field(func(o *outgoing) *[]string { return &o.files }).Update(func(all []string) []string {
					if slices.Contains(all, path) {
						return all
					}
					return append(slices.Clone(all), path)
				})
				return nil
			}})
		}},
		{Label: kit.T("Add a reaction"), Key: "e", Hidden: sent.GetMessageId() == "", Do: func() { props.react(sent.GetTarget(), sent.GetMessageId()) }},
	}},
		component.Col(component.Props{Key: "said", FlexShrink: style.Off}, sending.status(), sentSays(sent)),
		component.Col(component.Props{Key: "fields", Style: kit.Fill}, scroll(
			targetField(env, out.Field(func(o *outgoing) *string { return &o.target })),
			component.TextArea(component.TextAreaProps{Rows: 4, MaxRows: 12, TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Message")}, Hint: messageHint(here),
				Value: out.Field(func(o *outgoing) *string { return &o.message }),
			}, OnSubmit: func(string) { send() }}}),
			component.Col(component.Props{Key: "files", FlexShrink: style.Off}, files...),
			input(kit.T("Heading"), kit.T("An optional first line above the message, such as an alert's title."), "",
				out.Field(func(o *outgoing) *string { return &o.subject }), nil),
			input(kit.T("Mention"), kit.T("People's names, handles or IDs in the chat app, separated by commas."), "",
				out.Field(func(o *outgoing) *string { return &o.mentions }), nil),
		)),
	)
})

// messageHint describes how to write a message. If the server is on another computer, it also explains why files cannot be added.
func messageHint(here bool) string {
	if here {
		return kit.T("You can use Markdown.")
	}
	return kit.T("You can use Markdown. The server is on another computer, so send a link instead of a file.")
}

// sentSays describes where a message went and which parts were dropped.
func sentSays(sent *messagingv1.SendResponse) element.Node {
	if sent == nil {
		return nil
	}
	said := kit.T("Sent to %s.", sent.GetTarget())
	if sent.GetHome() {
		said = kit.T("Sent to the home chat, %s.", sent.GetTarget())
	}
	if sent.GetMessageId() != "" {
		said = joined(said, kit.T("The message ID is %s.", sent.GetMessageId()))
	}
	if sent.GetMirrored() {
		said = joined(said, kit.T("It was also added to that chat's sessions."))
	}
	tone := style.Success
	if len(sent.GetDropped()) > 0 {
		tone = style.Warning
		said += "\n" + strings.Join(sent.GetDropped(), "\n")
	}
	return kit.Banner(tone, said)
}

// withFiles returns a message with an added line for each file. Quotes keep a path with spaces together.
func withFiles(message string, files []string) string {
	lines := []string{message}
	for _, path := range files {
		lines = append(lines, "MEDIA:\""+path+"\"")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// listed splits a text at its commas and drops the empty parts.
func listed(text string) []string {
	var all []string
	for _, part := range strings.Split(text, ",") {
		if part = strings.TrimSpace(part); part != "" {
			all = append(all, part)
		}
	}
	return all
}

// reaction adds an emoji to a message in a chat, or removes it.
var reaction = component.New(func(c *state.Ctx, out state.Binding[outgoing]) element.Node {
	env := kit.Use(c)
	sending := useWork(c)
	did, setDid := state.UseState(c, "")
	now := out.Get()
	react := func() {
		setDid("")
		sending.run(func(ctx context.Context) error {
			answer, err := messaging(env).React(ctx, &messagingv1.ReactRequest{
				Target: strings.TrimSpace(now.target), MessageId: strings.TrimSpace(now.reactTo), Emoji: strings.TrimSpace(now.emoji),
				Remove: now.remove, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			said := kit.T("The reaction was added to message %s in %s.", answer.GetMessageId(), answer.GetTarget())
			if now.remove {
				said = kit.T("The reaction was removed from message %s in %s.", answer.GetMessageId(), answer.GetTarget())
			}
			setDid(said)
			return nil
		})
	}
	label := kit.T("React")
	if now.remove {
		label = kit.T("Remove the reaction")
	}
	var done element.Node
	if did != "" {
		done = kit.Banner(style.Success, did)
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Reaction"), Actions: []kit.Action{
		{Label: label, Key: "ctrl+s", Global: true, Primary: true, Disabled: sending.busy, Do: react},
	}},
		component.Col(component.Props{Key: "said", FlexShrink: style.Off}, sending.status(), done),
		component.Col(component.Props{Key: "fields", Style: kit.Fill}, scroll(
			targetField(env, out.Field(func(o *outgoing) *string { return &o.target })),
			input(kit.T("Emoji"), kit.T("An emoji, or its name in Slack and Mattermost, such as thumbsup."), "",
				out.Field(func(o *outgoing) *string { return &o.emoji }), react),
			input(kit.T("Message ID"), kit.T("If you leave it empty, the reaction goes to the latest message from a person in the chat."), "",
				out.Field(func(o *outgoing) *string { return &o.reactTo }), react),
			component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{Label: kit.T("Remove the reaction")}, Value: out.Field(func(o *outgoing) *bool { return &o.remove }),
			}}),
		)),
	)
})

// targetsProps are the props of targetsTab.
type targetsProps struct {
	platform     string // Chat app to list first. Empty means all chat apps.
	write, react func(target string)
}

// targetsTab lists where a message can go.
var targetsTab = component.New(func(c *state.Ctx, props targetsProps) element.Node {
	env := kit.Use(c)
	platform := state.UseBinding(c, state.Default(props.platform))
	only := platform.Get()
	// The available chats change when an app connects or disconnects.
	reach := kit.UseFollow(c, func(ctx context.Context, each func(*gatewayv1.ListResponse)) *icebath.Follower {
		return env.Client.FollowChatAppConnections(ctx, &gatewayv1.ListRequest{}, each, icebath.FollowOptions{}).Follower
	})
	found := kit.UseQuery(c, func(ctx context.Context) (*messagingv1.TargetsResponse, error) {
		return messaging(env).Targets(ctx, &messagingv1.TargetsRequest{Platform: only})
	}, only, reach.Value.GetConnected())
	found = useKept(c, found, only)
	choose := func() {
		options := []kit.Choice{{Value: "*", Label: kit.T("All chat apps")}}
		for _, name := range found.Value.GetPlatforms() {
			options = append(options, kit.Choice{Value: name, Label: platformTitle(found.Value, name)})
		}
		env.Choose(kit.Choosing{Title: kit.T("Choose a chat app"), Options: options, Pick: func(_ context.Context, picked string) error {
			platform.Set(strings.TrimPrefix(picked, "*"))
			return nil
		}})
	}
	label := kit.T("All chat apps")
	if only != "" {
		label = kit.T("Only %s", platformTitle(found.Value, only))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Destinations"), Actions: []kit.Action{
		{Label: label, Key: "p", Do: choose},
		{Label: kit.T("Reload"), Key: "r", Do: found.Reload},
	}}, component.Col(component.Props{Key: "targets", Style: kit.Fill}, kit.Load(found, func(r *messagingv1.TargetsResponse) element.Node {
		empty := kit.T("No chat app is set up for this profile. Turn one on under \"Chat apps\".")
		if len(r.GetPlatforms()) > 0 {
			empty = kit.T("No chats are known here. You can still write to the home chat in %s, or to a chat by its ID.",
				strings.Join(r.GetPlatforms(), ", "))
		}
		return kit.Table(kit.TableProps[*messagingv1.Target]{
			Label: kit.T("Destinations"), Items: r.GetTargets(), Key: (*messagingv1.Target).GetTarget, Filter: len(r.GetTargets()) > 8, Empty: empty,
			Columns: []kit.Column[*messagingv1.Target]{
				{Title: kit.T("Chat"), Width: style.Fr(2), Text: func(t *messagingv1.Target) string { return kit.Or(t.GetName(), t.GetTarget()) }},
				{Title: kit.T("Topic"), Width: style.Fr(1), Text: (*messagingv1.Target).GetTopic},
				{Title: kit.T("Chat app"), Width: 16, Text: func(t *messagingv1.Target) string { return kit.Or(t.GetPlatformTitle(), t.GetPlatform()) }},
				{Title: kit.T("Kind"), Width: 12, Text: func(t *messagingv1.Target) string { return chatKind(t.GetKind()) }},
				{Title: kit.T("Home"), Width: 6, Text: func(t *messagingv1.Target) string { return yes(t.GetHome()) },
					Tone: func(*messagingv1.Target) style.Tone { return style.Success }},
				{Title: kit.T("Address"), Width: style.Fr(2), Quiet: true, Text: (*messagingv1.Target).GetTarget},
			},
			OnOpen: func(t *messagingv1.Target) { props.write(t.GetTarget()) },
			Actions: func(t *messagingv1.Target) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Write a message"), Key: "w", Primary: true, Do: func() { props.write(t.GetTarget()) }},
					{Label: kit.T("Add a reaction"), Key: "e", Do: func() { props.react(t.GetTarget()) }},
					{Label: kit.T("Copy the address"), Key: "y", Do: func() { env.Copy(t.GetTarget()) }},
				}
			},
		})
	})))
})

// platformTitle returns a chat app's title, taken from one of its chats.
func platformTitle(r *messagingv1.TargetsResponse, name string) string {
	for _, t := range r.GetTargets() {
		if t.GetPlatform() == name && t.GetPlatformTitle() != "" {
			return t.GetPlatformTitle()
		}
	}
	return kit.Humanize(name)
}
