package automations

import (
	"context"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readMark is an inbox item, by its session, and whether it is to count as read.
type readMark struct {
	session string
	read    bool
}

// inbox lists the results that schedules filed for the person, the newest first. Opening one marks it read.
var inbox = component.New(func(c *state.Ctx, data jobsData) element.Node {
	words, nav, chat := link.Words(c), state.Use(c, shell.Current), useChat(c)
	useClock(c)
	jobs, _ := data.Value()
	filed := link.Load(c, func(ctx context.Context, conn link.Conn) (*cronv1.InboxResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Inbox(ctx, &cronv1.InboxRequest{Limit: 200})
	})
	state.UseEffect(c, func() state.Cleanup { filed.Reload(); return nil }, state.On(jobs)) // A run that ended can have filed its result.
	state.UseInterval(c, readEvery, filed.Reload)
	mark := link.Do(c, link.Act[readMark]{Name: "Mark the result", Done: func(readMark, link.Outcome) { filed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, m readMark) (link.Outcome, error) {
			_, err := cronv1connect.NewCronServiceClient(conn).MarkInbox(ctx, &cronv1.MarkInboxRequest{Session: m.session, Read: m.read})
			return link.Outcome{}, err
		}})
	return ui.Show(filed, func(r *cronv1.InboxResponse) element.Node {
		return ui.Page([]element.Node{ui.Quiet(words.N(int(r.GetUnread()), "One is not read", "%d are not read", int(r.GetUnread())))}, ui.Browse(ui.Browser[*cronv1.InboxItem]{Label: "Inbox", Items: r.GetItems(), Key: (*cronv1.InboxItem).GetSession,
			Row: func(i *cronv1.InboxItem) ui.Row {
				row := ui.Row{Name: first(i.GetJobName()), About: first(i.GetPreview()), Status: "read, " + away(words, i.GetDelivered())}
				switch {
				case i.GetFailure():
					row.State = ui.Failed
				case i.GetUnread():
					row.State = ui.Attention
				}
				if i.GetUnread() {
					row.Status = "new, " + away(words, i.GetDelivered())
				}
				return row
			},
			Commands: func(i *cronv1.InboxItem) []ui.Command {
				label := "Mark as read"
				if !i.GetUnread() {
					label = "Mark as new"
				}
				return []ui.Command{ui.Can("Open the conversation", "o", func() {
					if i.GetUnread() {
						mark.Run(readMark{i.GetSession(), true})
					}
					chat(i.GetSession())
				}), ui.Do(label, "m", mark, readMark{i.GetSession(), i.GetUnread()}), ui.Can("Its schedule", "g", func() { nav.Open("schedules", "show "+i.GetJob()) })}
			},
			Detail: func(i *cronv1.InboxItem) element.Node {
				return stack(ui.Quiet("Filed "+at(words, i.GetDelivered())), said(spoken{session: i.GetSession(), reply: i.GetPreview(), active: i.GetRunning()}))
			},
			Empty: ui.Empty("The inbox is empty", "A schedule that delivers to the inbox files each result here.", ui.Can("See the schedules", "", func() { nav.Open("schedules", "") }))}))
	})
})
