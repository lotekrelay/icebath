package kanban

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// inSession is a subscription's app name when a session follows the task instead of a chat app.
const inSession = "session"

// noticesProps are the props of noticesTab.
type noticesProps struct {
	desk desk
	task string // Task to show notices for. Empty means the whole board.
}

// noticesTab shows the chats and sessions that are notified about a task, or about any task on the board, and the chat apps' home
// channels.
var noticesTab = component.New(func(c *state.Ctx, props noticesProps) element.Node {
	d, id := props.desk, props.task
	session := kit.UseSession(c)
	happened := usePulse(c, d)
	follows := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.SubscriptionsResponse, error) {
		return d.client().Subscriptions(ctx, &kanbanv1.SubscriptionsRequest{Board: d.board, Id: id})
	}, d.board, id, happened)
	homes := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.HomeChannelsResponse, error) {
		return d.client().HomeChannels(ctx, &kanbanv1.HomeChannelsRequest{Board: d.board, Id: id})
	}, d.board, id)
	reload := func() {
		follows.Reload()
		homes.Reload()
	}
	subscribe := func(ctx context.Context, request *kanbanv1.SubscribeRequest) error {
		answer, err := d.client().Subscribe(ctx, request)
		if err == nil {
			reload()
		}
		return d.told(answer.GetMessage(), err)
	}
	modes := []kit.Choice{
		{Value: "notify", Label: kit.T("Notify"), About: kit.T("a message when something happens")},
		{Value: "notify+wake", Label: kit.T("Notify and wake the agent"), About: kit.T("the agent responds to it as well")},
		{Value: "wake", Label: kit.T("Only wake the agent"), About: kit.T("no message, but the agent continues")},
	}
	here := kit.Action{Label: kit.T("Notify this chat"), Key: "a", Primary: true, Hidden: id == "", Disabled: session.ID == "", Do: func() {
		d.env.Choose(kit.Choosing{Title: kit.T("Notify this chat"), Options: modes, Pick: func(ctx context.Context, mode string) error {
			return subscribe(ctx, &kanbanv1.SubscribeRequest{Board: d.board, Id: id, Session: session.ID, Owner: session.Profile, Mode: mode})
		}})
	}}
	other := kit.Action{Label: kit.T("Notify a chat"), Key: "n", Hidden: id == "", Do: func() {
		apps := make([]kit.Choice, 0, len(homes.Value.GetChannels()))
		for _, h := range homes.Value.GetChannels() {
			apps = append(apps, kit.Choice{Value: h.GetApp(), Label: h.GetAppTitle()})
		}
		d.env.Ask(kit.T("Notify a chat"), kit.FormProps{
			Message: &kanbanv1.SubscribeRequest{Board: d.board, Id: id}, Hide: []string{"board", "id"}, Yes: kit.T("Notify"),
			Labels: map[string]string{
				"mode": kit.T("How"), "app": kit.T("Chat app"), "chat": kit.T("Chat"), "kind": kit.T("Kind of chat"), "user": kit.T("User"),
				"scope": kit.T("Server or workspace"), "session": kit.T("Or a session"), "owner": kit.T("Chat app profile"),
			},
			Hints: map[string]string{
				"app":     kit.T("The short name of the chat app, such as telegram."),
				"chat":    kit.T("The chat's ID in the app."),
				"session": kit.T("An icebath session ID, to use instead of a chat."),
				"owner":   kit.T("Leave it empty to use this window's profile."),
			},
			Choices: map[string][]kit.Choice{"mode": modes, "app": apps, "kind": {
				{Value: "dm", Label: kit.T("Direct messages")}, {Value: "group", Label: kit.T("Group")},
				{Value: "channel", Label: kit.T("Channel")}, {Value: "thread", Label: kit.T("Thread")},
			}},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				return subscribe(ctx, m.(*kanbanv1.SubscribeRequest))
			},
		})
	}}
	about := ""
	switch {
	case id == "":
		about = kit.T("These chats and sessions are notified about the board's tasks. To add another, open a task's page.")
	case session.ID == "":
		about = kit.T("The chat does not have a session yet, so it cannot be notified. Send a message there first.")
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about,
		Actions: []kit.Action{here, other, {Label: kit.T("Reload"), Key: "r", Do: reload}}},
		kit.Load(follows, func(r *kanbanv1.SubscriptionsResponse) element.Node {
			columns := []kit.Column[*kanbanv1.Subscription]{
				{Title: kit.T("Who is notified"), Width: style.Fr(2), Text: subscriber},
				{Title: kit.T("How"), Width: style.Fr(1), Text: func(s *kanbanv1.Subscription) string { return modeName(s.GetMode()) }},
				{Title: kit.T("Profile"), Width: 12, Text: (*kanbanv1.Subscription).GetOwner},
				{Title: kit.T("Failures"), Width: 12, Align: style.End, Text: func(s *kanbanv1.Subscription) string { return count(int(s.GetFailures())) },
					Tone: func(*kanbanv1.Subscription) style.Tone { return style.Danger }},
			}
			if id == "" {
				columns = slices.Insert(columns, 0, kit.Column[*kanbanv1.Subscription]{Title: kit.T("Task"), Width: 16, Text: (*kanbanv1.Subscription).GetTask})
			}
			return kit.Table(kit.TableProps[*kanbanv1.Subscription]{
				Label: kit.T("Who is notified"), Items: r.GetSubscriptions(), Columns: columns, Empty: kit.T("Nobody is notified."),
				Key: func(s *kanbanv1.Subscription) string {
					return strings.Join([]string{s.GetTask(), s.GetApp(), s.GetChat(), s.GetThread()}, "/")
				},
				OnOpen: func(s *kanbanv1.Subscription) {
					d.env.Show(kit.T("Who is notified"), kit.Detail(kit.DetailProps{Message: s}))
				},
				Actions: func(s *kanbanv1.Subscription) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Open the task"), Key: "t", Hidden: id != "", Do: func() { d.open(s.GetTask(), "") }},
						{Label: kit.T("Open the session"), Key: "o", Hidden: s.GetApp() != inSession,
							Do: func() { d.env.OpenSession(s.GetChat(), s.GetOwner()) }},
						{Label: kit.T("Stop notifying"), Key: "d", Tone: style.Danger,
							Confirm: kit.T("Stop notifying %s about the task?", subscriber(s)), Run: func(ctx context.Context) error {
								request := &kanbanv1.UnsubscribeRequest{Board: d.board, Id: s.GetTask(), RequestId: uuid.NewString()}
								if s.GetApp() == inSession {
									request.Session = s.GetChat()
								} else {
									request.App, request.Chat, request.Thread = s.GetApp(), s.GetChat(), s.GetThread()
								}
								answer, err := d.client().Unsubscribe(ctx, request)
								if err == nil {
									reload()
								}
								return d.told(answer.GetMessage(), err)
							}},
					}
				},
			})
		}),
		component.Col(component.Props{FlexShrink: style.Off}, homesView(homesProps{desk: d, task: id, homes: homes, reload: reload})))
})

// subscriber returns the display name for a chat or a session that is notified about a task.
func subscriber(s *kanbanv1.Subscription) string {
	if s.GetApp() == inSession {
		return kit.T("Session %s", s.GetChat())
	}
	name := s.GetApp() + ":" + s.GetChat()
	if s.GetThread() != "" {
		name += ":" + s.GetThread()
	}
	return name
}

// homesProps are the props of homesView.
type homesProps struct {
	desk   desk
	task   string
	homes  kit.Query[*kanbanv1.HomeChannelsResponse]
	reload func()
}

// homesView lists each chat app's home channel. On a task's page, notices can be turned on or off for each channel.
var homesView = component.New(func(c *state.Ctx, props homesProps) element.Node {
	d, id, q := props.desk, props.task, props.homes
	switch {
	case q.Err != nil:
		return kit.Banner(style.Warning, kit.Said(q.Err))
	case !q.Loaded && q.Pending:
		return kit.Loading(kit.T("Asking the chat apps for their home channels"))
	}
	columns := []kit.Column[*kanbanv1.HomeChannel]{
		{Title: kit.T("Chat app"), Width: 16, Text: (*kanbanv1.HomeChannel).GetAppTitle},
		{Title: kit.T("Home channel"), Width: style.Fr(1), Text: (*kanbanv1.HomeChannel).GetName},
		{Title: kit.T("Address"), Width: style.Fr(1), Quiet: true, Text: (*kanbanv1.HomeChannel).GetTarget},
	}
	if id != "" {
		columns = append(columns, kit.Column[*kanbanv1.HomeChannel]{Title: kit.T("Notified"), Width: 11,
			Text: func(h *kanbanv1.HomeChannel) string { return yes(h.GetSubscribed()) }})
	}
	return kit.Section(kit.T("Home channels"), kit.Table(kit.TableProps[*kanbanv1.HomeChannel]{
		Label: kit.T("Home channels"), Items: q.Value.GetChannels(), Key: (*kanbanv1.HomeChannel).GetTarget, Columns: columns, Rows: 5,
		Empty: kit.T("No chat app has a home channel. To make a chat the home channel, send /sethome there."),
		Actions: func(h *kanbanv1.HomeChannel) []kit.Action {
			turn := kit.Action{Label: kit.T("Notify the home channel"), Key: "h", Hidden: id == ""}
			call := d.client().HomeSubscribe
			if h.GetSubscribed() {
				turn.Label, call = kit.T("Stop notifying the home channel"), d.client().HomeUnsubscribe
			}
			turn.Run = func(ctx context.Context) error {
				answer, err := call(ctx, &kanbanv1.HomeSubscribeRequest{Board: d.board, Id: id, App: h.GetApp(), RequestId: uuid.NewString()})
				if err == nil {
					props.reload()
				}
				return d.told(answer.GetMessage(), err)
			}
			return []kit.Action{turn}
		},
	}))
})
