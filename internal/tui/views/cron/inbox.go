package cron

import (
	"context"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// inboxMost is the server's limit for the number of listed items.
const inboxMost = 200

// inboxProps are the props for inboxTab.
type inboxProps struct {
	inbox   kit.Query[*cronv1.InboxResponse]
	most    int // Maximum number of items requested. Zero means the server's default, which is 50.
	setMost func(int)
}

// inboxTab lists the job results in the profile's inbox.
var inboxTab = component.New(func(c *state.Ctx, props inboxProps) element.Node {
	env := kit.Use(c)
	items := props.inbox.Value.GetItems()
	selected, _ := useRow(c, items, (*cronv1.InboxItem).GetSession)
	mark := func(ctx context.Context, read bool, items ...*cronv1.InboxItem) error {
		defer props.inbox.Reload()
		for _, i := range items {
			if i.GetUnread() != read {
				continue
			}
			if _, err := service(env).MarkInbox(ctx, &cronv1.MarkInboxRequest{Session: i.GetSession(), Read: read}); err != nil {
				return err
			}
		}
		return nil
	}
	open := func(i *cronv1.InboxItem) {
		env.Go(kit.T("Mark as read"), func(ctx context.Context) error { return mark(ctx, true, i) })
		env.OpenSession(i.GetSession(), "")
	}
	asked := props.most
	if asked <= 0 {
		asked = 50
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Results from jobs that deliver to the inbox. Each result is a chat that you can continue."),
		Actions: []kit.Action{
			{Label: kit.T("Mark all as read"), Key: "w", Disabled: props.inbox.Value.GetUnread() == 0,
				Run: func(ctx context.Context) error { return mark(ctx, true, items...) }},
			{Label: kit.T("Show more"), Key: "m", Hidden: asked >= inboxMost || len(items) < asked, Do: func() { props.setMost(inboxMost) }},
			{Label: kit.T("Reload"), Key: "r", Do: props.inbox.Reload},
		},
	},
		kit.Load(props.inbox, func(*cronv1.InboxResponse) element.Node {
			return kit.Table(kit.TableProps[*cronv1.InboxItem]{
				Label: kit.T("Inbox"), Items: items, Key: (*cronv1.InboxItem).GetSession, Selected: selected, Filter: len(items) > 8,
				Empty: kit.T("The inbox is empty. Set a job to deliver to \"inbox\" to see its results here."),
				Columns: []kit.Column[*cronv1.InboxItem]{
					{Title: kit.T("State"), Width: 10, Text: func(i *cronv1.InboxItem) string { return first(inboxState(i)) },
						Tone: func(i *cronv1.InboxItem) style.Tone { return second(inboxState(i)) }},
					{Title: kit.T("Job"), Width: style.Fr(1), Text: (*cronv1.InboxItem).GetJobName},
					{Title: kit.T("Result"), Width: style.Fr(3), Text: (*cronv1.InboxItem).GetPreview},
					{Title: kit.T("Arrived"), Width: 16, Quiet: true, Text: func(i *cronv1.InboxItem) string { return ago(i.GetDelivered()) }},
				},
				OnOpen: open,
				Actions: func(i *cronv1.InboxItem) []kit.Action {
					label := kit.T("Mark as unread")
					if i.GetUnread() {
						label = kit.T("Mark as read")
					}
					return []kit.Action{
						{Label: kit.T("Open the chat"), Key: "o", Primary: true, Do: func() { open(i) }},
						{Label: label, Key: "u", Run: func(ctx context.Context) error { return mark(ctx, i.GetUnread(), i) }},
						{Label: kit.T("Open the job"), Key: "j", Hidden: i.GetJob() == "",
							Do: func() { env.Push(i.GetJobName(), jobPage(i.GetJob())) }},
					}
				},
			})
		}))
})

// inboxState returns an item's state and its tone: replying, new, read or a failure.
func inboxState(i *cronv1.InboxItem) (string, style.Tone) {
	switch {
	case i.GetRunning():
		return kit.T("Replying"), style.Primary
	case i.GetFailure() && i.GetUnread():
		return kit.T("Failure"), style.Danger
	case i.GetUnread():
		return kit.T("New"), style.Success
	case i.GetFailure():
		return kit.T("Failure"), style.Neutral
	}
	return kit.T("Read"), style.Neutral
}
