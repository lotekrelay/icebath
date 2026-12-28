package chatapps

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// appPage is a chat app's page: its connection, its actions and its chats.
var appPage = component.New(func(c *state.Ctx, name string) element.Node {
	k := useKnown(c)
	return kit.Load(k.links, func(*gatewayv1.ListResponse) element.Node {
		r, ok := k.row(name)
		if !ok {
			return kit.Empty(kit.T("This profile has no chat app named \"%s\".", name))
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0), Gap: 1})},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(r.link.GetTitle()), kit.Badge(r.link.GetStanding(), tone(r)), kit.Quiet(r.link.GetAbout())),
			kit.Tabs("",
				kit.Tab{ID: "connection", Label: kit.T("Connection"), Content: connection(connectionProps{row: r, check: k.check})},
				kit.Tab{ID: "chats", Label: kit.T("Chats"), Content: chatsTab(r)},
			))
	})
})

// connectionProps are the props of connection.
type connectionProps struct {
	row
	check func(ctx context.Context) error
}

// connection shows a chat app's connection and setup, with every available action.
var connection = component.New(func(c *state.Ctx, props connectionProps) element.Node {
	env := kit.Use(c)
	app, made := props.link, props.made
	actions := append(appActions(env, props.row, true),
		kit.Action{Label: kit.T("Remove the home chat"), Hidden: made.GetHome() == "", Tone: style.Danger,
			Confirm: kit.T("Remove the home chat from %s? Scheduled jobs and notices that do not specify another chat cannot be delivered there.", app.GetTitle()),
			Run:     func(ctx context.Context) error { return setHome(ctx, env, props.row, "") }},
		kit.Action{Label: kit.T("Copy the webhook address"), Key: "y", Hidden: app.GetWebhook() == "",
			Do: func() { env.Copy(app.GetWebhook()) }},
		kit.Action{Label: kit.T("Check again"), Key: "r", Run: props.check},
	)
	var asks element.Node
	if app.GetNote() != "" {
		asks = kit.Banner(style.Warning, app.GetNote())
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: app.GetTitle(), Actions: actions},
		asks, component.Col(component.Props{Key: "facts", Style: kit.Fill}, scroll(kit.Facts(connectionFacts(props.row)...))))
})

// connectionFacts describes a chat app's connection and setup.
func connectionFacts(r row) []kit.Fact {
	app, made := r.link, r.made
	tries := ""
	if app.GetAttempts() > 0 {
		tries = kit.N(app.GetAttempts(), "%d failed attempt since it was last connected", "%d failed attempts since it was last connected",
			app.GetAttempts())
	}
	next := ""
	if app.GetNext() != nil && !app.GetPaused() {
		next = when(app.GetNext())
	}
	failing, failingTone := ago(app.GetFailing()), style.ToneAuto
	if app.GetAttention() {
		failing, failingTone = kit.T("%s, which is longer than expected.", failing), style.Danger
	}
	setupSays := map[string]string{
		"configured": kit.T("Complete"), "incomplete": kit.T("Turned on, but settings are missing"), "off": kit.T("Turned off"),
	}[made.GetStatus()]
	links := ""
	if made.GetLinks() && !made.GetReady() {
		links = kit.T("Turn it on to link an account. The code to scan or the link to open then shows here.")
	}
	return []kit.Fact{
		{Label: kit.T("Status"), Value: app.GetStanding(), Tone: tone(r)},
		{Label: kit.T("Since"), Value: when(app.GetSince())},
		{Label: kit.T("Account"), Value: app.GetAccount()},
		{Label: kit.T("Problem"), Value: kit.Or(app.GetProblem(), made.GetProblem()), Tone: style.Danger},
		{Label: kit.T("Attempts"), Value: tries, Tone: style.Warning},
		{Label: kit.T("Failing since"), Value: failing, Tone: failingTone},
		{Label: kit.T("Next attempt"), Value: next},
		{Label: kit.T("Retries"), Value: pausedSays(app.GetPaused()), Tone: style.Warning},
		{Label: kit.T("Required program"), Value: app.GetNeeds(), Tone: style.Warning},
		{Label: kit.T("Available fix"), Value: app.GetFixAsk(), Tone: style.Warning},
		{Label: kit.T("Setup"), Value: setupSays},
		{Label: kit.T("Missing"), Value: made.GetMissing(), Tone: style.Warning},
		{Label: kit.T("Linking"), Value: links},
		{Label: kit.T("Home chat"), Value: kit.Or(made.GetHome(), kit.T("None"))},
		{Label: kit.T("Webhook address"), Value: app.GetWebhook()},
		{Label: kit.T("Settings"), Value: kit.Or(app.GetSection(), made.GetSettings())},
	}
}

// pausedSays returns the notice for an app with paused retries, or an empty string.
func pausedSays(paused bool) string {
	if paused {
		return kit.T("Stopped until you resume retrying.")
	}
	return ""
}

// chatsTab lists an app's chats, with actions to mute a chat, make it the home chat, or write to it.
var chatsTab = component.New(func(c *state.Ctx, r row) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*gatewayv1.ChatsResponse, error) {
		return gateway(env).Chats(ctx, &gatewayv1.ChatsRequest{App: r.name})
	}, r.name, r.link.GetState(), r.made.GetHome())
	listed = useKept(c, listed, r.name)
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Chats"), Actions: []kit.Action{
		{Label: kit.T("Mute a chat by its address"), Key: "a", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Mute a chat"), Label: kit.T("Chat address"), Yes: kit.T("Next"),
				Hint: kit.T("The chat's ID. To mute only a thread, add a colon and the thread's ID."),
				Submit: func(_ context.Context, address string) error {
					mute(env, r, address, listed.Reload)
					return nil
				},
			})
		}},
		{Label: kit.T("Unmute a chat by its address"), Key: "n", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Unmute a chat"), Label: kit.T("Chat address"), Yes: kit.T("Unmute"),
				Submit: func(ctx context.Context, address string) error { return unmute(ctx, env, r, address, listed.Reload) },
			})
		}},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, component.Col(component.Props{Key: "chats", Style: kit.Fill}, kit.Load(listed, func(answer *gatewayv1.ChatsResponse) element.Node {
		return kit.Table(kit.TableProps[*gatewayv1.Chat]{
			Label: kit.T("Chats"), Items: answer.GetChats(), Key: (*gatewayv1.Chat).GetAddress, Filter: len(answer.GetChats()) > 8,
			Empty: kit.T("No chats yet. A chat appears once the app is connected and someone has written there."),
			Columns: []kit.Column[*gatewayv1.Chat]{
				{Title: kit.T("Chat"), Width: style.Fr(2), Text: func(c *gatewayv1.Chat) string { return kit.Or(c.GetTitle(), c.GetAddress()) }},
				{Title: kit.T("Kind"), Width: 12, Text: func(c *gatewayv1.Chat) string { return chatKind(c.GetKind()) }},
				{Title: kit.T("Address"), Width: style.Fr(2), Quiet: true, Text: (*gatewayv1.Chat).GetAddress},
				{Title: kit.T("Home"), Width: 6, Text: func(c *gatewayv1.Chat) string { return yes(c.GetHome()) },
					Tone: func(*gatewayv1.Chat) style.Tone { return style.Success }},
				{Title: kit.T("Muted"), Width: 22, Text: muted, Tone: func(*gatewayv1.Chat) style.Tone { return style.Warning }},
			},
			OnOpen: func(chat *gatewayv1.Chat) { env.Open(viewSend, r.name+":"+chat.GetAddress()) },
			Actions: func(chat *gatewayv1.Chat) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Write a message"), Key: "w", Primary: true, Do: func() { env.Open(viewSend, r.name+":"+chat.GetAddress()) }},
					{Label: kit.T("Mute"), Key: "m", Hidden: chat.GetMuted(), Do: func() { mute(env, r, chat.GetAddress(), listed.Reload) }},
					{Label: kit.T("Unmute"), Key: "m", Hidden: !chat.GetMuted(), Run: func(ctx context.Context) error {
						return unmute(ctx, env, r, chat.GetAddress(), listed.Reload)
					}},
					{Label: kit.T("Set as home chat"), Key: "h", Hidden: chat.GetHome(), Run: func(ctx context.Context) error {
						return setHome(ctx, env, r, chat.GetAddress())
					}},
					{Label: kit.T("Copy the address"), Key: "y", Do: func() { env.Copy(chat.GetAddress()) }},
				}
			},
		})
	})))
})

// muted describes how long a chat is muted. It returns an empty string if the chat is not muted.
func muted(chat *gatewayv1.Chat) string {
	switch {
	case !chat.GetMuted():
		return ""
	case chat.GetMutedUntil() == nil:
		return kit.T("Until unmuted")
	}
	return kit.T("Until %s", kit.Short(local(chat.GetMutedUntil())))
}

// mute asks how long to mute a chat, then mutes it.
func mute(env *kit.Env, r row, address string, done func()) {
	const forever = "forever"
	env.Choose(kit.Choosing{
		Title: kit.T("Mute %s (choose or type a duration, such as 45m)", address), Custom: true,
		Options: []kit.Choice{
			{Value: "30m", Label: kit.T("30 minutes")}, {Value: "2h", Label: kit.T("2 hours")}, {Value: "8h", Label: kit.T("8 hours")},
			{Value: "1d", Label: kit.T("1 day")}, {Value: forever, Label: kit.T("Until I unmute it")},
		},
		Pick: func(ctx context.Context, picked string) error {
			var length time.Duration
			if picked != forever {
				var ok bool
				if length, ok = lengthOf(picked); !ok {
					return errors.New(kit.T("Enter a duration such as 45m, 3h or 2d."))
				}
			}
			answer, err := gateway(env).Mute(ctx, &gatewayv1.MuteRequest{App: r.name, Chat: address, Duration: durationpb.New(length)})
			if err != nil {
				return err
			}
			env.Notify(style.Success, address, answer.GetMessage())
			done()
			return nil
		},
	})
}

// unmute unmutes a chat.
func unmute(ctx context.Context, env *kit.Env, r row, address string, done func()) error {
	answer, err := gateway(env).Mute(ctx, &gatewayv1.MuteRequest{App: r.name, Chat: address, Off: true})
	if err != nil {
		return err
	}
	tone := style.Success
	if answer.GetMuted() {
		tone = style.Warning
	}
	env.Notify(tone, address, answer.GetMessage())
	done()
	return nil
}
