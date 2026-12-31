package system

import (
	"cmp"
	"context"
	"strings"
	"time"

	debugv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1/debugv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// wanting says what goes into a report.
type wanting struct {
	full  bool // Setup details and the ends of the logs, with secrets masked, in place of the public summary.
	alone bool // The full logs stay out.
}

// support collects a report, shows it whole before anything leaves the computer, uploads it, and takes uploads back.
var support = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	full, setFull := state.UseState(c, false)
	alone, setAlone := state.UseState(c, false)
	collected, keep := state.UseState[*debugv1.CollectResponse](c, nil)
	shared, setShared := state.UseState[*debugv1.ShareResponse](c, nil)

	online := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*debugv1.Link, error) {
		pending, err := debugv1connect.NewDebugServiceClient(conn).Pending(ctx, &debugv1.PendingRequest{})
		return pending.GetLinks(), err
	})
	collect := link.Do(c, link.Act[wanting]{Name: "Collect a report", Inline: true, Call: func(ctx context.Context, conn link.Conn, w wanting) (link.Outcome, error) {
		report, err := debugv1connect.NewDebugServiceClient(conn).Collect(ctx, &debugv1.CollectRequest{Full: w.full, Alone: w.alone})
		if err == nil {
			keep(report)
			setShared(nil)
		}
		return link.Outcome{}, err
	}})
	share := link.Do(c, link.Act[*debugv1.CollectResponse]{Name: "Share the report", Inline: true, Done: func(*debugv1.CollectResponse, link.Outcome) { online.Reload() },
		Ask: func(r *debugv1.CollectResponse) *link.Question {
			return &link.Question{Title: "Put this report online?", Text: r.GetNotice(), Yes: "Share it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, r *debugv1.CollectResponse) (link.Outcome, error) {
			done, err := debugv1connect.NewDebugServiceClient(conn).Share(ctx, &debugv1.ShareRequest{Token: r.GetToken()})
			if err != nil {
				return link.Outcome{}, err
			}
			setShared(done)
			failures := strings.Join(done.GetFailures(), "\n")
			switch {
			case len(done.GetLinks()) == 0:
				return link.Judge(false, failures, ""), nil
			case failures != "":
				return link.Outcome{Tone: link.Warned, Said: failures}, nil
			}
			return link.Did("The report is online."), nil
		}})
	remove := link.Do(c, link.Act[string]{Name: "Take the report offline", Inline: true, Done: func(string, link.Outcome) { online.Reload() },
		Call: func(ctx context.Context, conn link.Conn, address string) (link.Outcome, error) {
			done, err := debugv1connect.NewDebugServiceClient(conn).Delete(ctx, &debugv1.DeleteRequest{Addresses: []string{address}})
			out := link.Outcome{}
			var said []string
			for _, d := range done.GetDeleted() {
				said = append(said, d.GetSaid())
				if !d.GetDone() {
					out.Tone = link.Broke
				}
			}
			out.Said = strings.Join(said, "\n")
			return out, err
		}})

	gather := ui.Do("Collect a report", "a", collect, wanting{full, full && alone})
	commands := []ui.Command{gather}
	var preview element.Node = ui.Quiet("Collect a report to see what is in it. Nothing leaves this computer until you share it.", ui.Prose)
	if collected != nil {
		send := ui.Do("Share it", "s", share, collected)
		commands = append(commands, send)
		panels := make([]component.Panel, len(collected.GetParts()))
		for i, part := range collected.GetParts() {
			panels[i] = component.Panel{Item: component.Item{Label: part.GetTitle()}, Content: component.Stream(component.StreamProps{Label: part.GetTitle(),
				Content: strings.Split(part.GetText(), "\n"), Style: style.Merge(ui.Fill, style.Style{TextWrap: style.WrapWord})})}
		}
		preview = component.Tabs(component.TabsProps{Label: "Parts of the report", Panels: panels, Style: ui.Fill})
	}
	ui.UseCommands(c, commands...)
	var only element.Node
	if full {
		only = component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: "Leave the full logs out"}, Value: state.Bind(alone, setAlone)}})
	}
	return ui.Page([]element.Node{
		component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: "With setup details and logs"}, Value: state.Bind(full, setFull)}}), only,
		ui.Buttons(false, commands...)},
		ui.Outcome(collect), ui.Outcome(share), links(words, shared.GetLinks(), nil),
		preview,
		component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("Online now"),
			ui.Show(online, func(all []*debugv1.Link) element.Node {
				if len(all) == 0 {
					return ui.Quiet("Nothing you shared is online.")
				}
				return links(words, all, func(l *debugv1.Link) ui.Command {
					return ui.Do("Take it offline", "", remove, l.GetAddress())
				})
			}), ui.Outcome(remove)))
})

// links lists uploads with where they are and until when.
func links(words interface{ When(time.Time) string }, all []*debugv1.Link, command func(*debugv1.Link) ui.Command) element.Node {
	rows := make([]element.Node, len(all))
	for i, l := range all {
		until := "stays online"
		if l.GetUntil() != nil {
			until = "until " + words.When(l.GetUntil().AsTime().Local())
		}
		var button element.Node
		if command != nil {
			button = ui.Button(command(l), false)
		}
		rows[i] = component.Row(component.Props{Key: l.GetAddress(), Gap: 2}, component.Text(l.GetAddress(), style.Style{Ink: style.Ink{Link: l.GetAddress()}}),
			ui.Quiet(cmp.Or(l.GetTitle(), "Report")+" at "+l.GetService()+", "+until, ui.Line), button)
	}
	if len(rows) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, rows...)
}
