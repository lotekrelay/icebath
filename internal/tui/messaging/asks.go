package messaging

import (
	"context"
	"strings"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// answers are the choices of an approval the server documents, with their keys. A choice it adds shows by its own word.
var answers = map[string]struct{ label, key string }{
	"once": {"Allow once", "y"}, "session": {"Allow for this chat", "s"}, "always": {"Always allow", "a"}, "deny": {"Deny", "n"},
}

type approvalProps struct {
	room string
	ask  *roomsv1.Approval
	who  string // What the member that asks is called.
	shut func()
}

// approval asks the person about something a member of a room wants to do.
func approval(p approvalProps) element.Node {
	title := p.who + " asks"
	if p.ask.GetTitle() != "" {
		title += ": " + flat(p.ask.GetTitle())
	}
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-4, 100), Open: state.Bind(true, func(bool) { p.shut() })}, approvalBody(p))
}

var approvalBody = component.New(func(c *state.Ctx, p approvalProps) element.Node {
	a := p.ask
	give := link.Do(c, link.Act[string]{Name: "Answer the request", Inline: true, Done: func(string, link.Outcome) { p.shut() }, Call: func(ctx context.Context, conn link.Conn, choice string) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Approve(ctx, &roomsv1.ApproveRequest{Room: p.room, Member: a.GetMember(), Task: a.GetTask(), Generation: a.GetGeneration(), Request: a.GetRequest(), Choice: choice})
		return link.Outcome{}, err
	}})
	var commands []ui.Command
	grants := map[string]bool{}
	for _, choice := range a.GetChoices() {
		is, known := answers[choice]
		if !known {
			is.label = clean(choice)
		}
		k := ui.Do(is.label, is.key, give, choice)
		if choice != "deny" {
			grants[k.Label] = true
		}
		commands = append(commands, k)
	}
	var limit element.Node
	if a.GetDeadline() != nil {
		limit = until(untilProps{a.GetDeadline().AsTime(), "Waits", "It no longer waits."})
	}
	// The keyboard lands on none of the answers, so Enter by habit allows nothing.
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Focusable: true, AutoFocus: true, TabIndex: -1, Role: "group", Label: "What it asks"}, limit,
		shell.Judge(shell.Judged{About: strings.Join([]string{p.room, a.GetTask(), a.GetRequest(), a.GetTitle(), a.GetReason(), a.GetCommand()}, "\x00"),
			Body: []element.Node{component.Text(clean(a.GetReason()), ui.Prose), shell.CommandWhole(a.GetCommand())}, Commands: commands, Grants: grants}), ui.Outcome(give))
})
