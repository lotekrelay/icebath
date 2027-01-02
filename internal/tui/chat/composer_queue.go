package chat

import (
	"fmt"
	"strconv"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type stripItem struct {
	label   string
	body    string
	buttons []element.Node
}

// renderStripRows renders the pre-composer status rows directly above the chat input.
func renderStripRows(t style.Theme, items []stripItem) []element.Node {
	if len(items) == 0 {
		return nil
	}
	rows := make([]element.Node, 0, len(items))
	for _, it := range items {
		rows = append(rows, stripRow(t, it))
	}
	return rows
}

// stripRow renders one quiet row of the dock above the composer: a bold label,
// its text, and right-aligned text buttons.
func stripRow(t style.Theme, it stripItem) element.Node {
	left := component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate},
		text.Span{Text: "↱ " + it.label + "  ", Ink: style.Ink{FG: t.FGSecondary, Attrs: style.Bold}},
		text.Span{Text: it.body, Ink: style.Ink{FG: t.FGSecondary}},
	)
	right := component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, it.buttons...)
	return component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            2,
		Padding:        style.Edges{Left: 2, Right: 2},
		FlexShrink:     style.Off,
	}, left, right)
}

// queueStripItems returns the messages waiting for the agent, in the order they are sent.
func queueStripItems(t style.Theme, q *agentv1.Queue, p ViewProps) []stripItem {
	msgs := q.GetMessages()
	if len(msgs) == 0 {
		return nil
	}
	btn := func(id, label string, fg style.Color, fn func()) element.Node {
		return kit.PlainBtn(id, label, fg, true, fn)
	}

	var rows []stripItem
	heldCount := 0
	for _, m := range msgs {
		if m.GetState() == agentv1.PendingState_PENDING_STATE_HELD {
			heldCount++
		}
	}
	held := heldCount > 0
	if held || len(msgs) > 1 {
		label := fmt.Sprintf("%d queued", len(msgs))
		body := ""
		var buttons []element.Node
		if held {
			label = fmt.Sprintf("%d held", heldCount)
			if why := cleanHeldReason(q.GetHeld()); why != "" {
				body = "· " + why
			}
			buttons = append(buttons, btn("queue-send-held", "Send now", t.Primary, p.Compose.OnSendHeld))
		}
		if len(msgs) > 1 {
			buttons = append(buttons, btn("queue-clear", "Clear all", t.FGSecondary, p.Compose.OnClearQueue))
		}
		rows = append(rows, stripItem{label: label, body: body, buttons: buttons})
	}

	// Steering messages come first and have no place in the queue order.
	steering := 0
	for _, m := range msgs {
		if m.GetState() == agentv1.PendingState_PENDING_STATE_STEERING {
			steering++
		}
	}
	places := len(msgs) - steering
	place := 0
	for _, qm := range msgs {
		msg := qm
		id := msg.GetId()
		var buttons []element.Node
		label, order := "Steering", ""
		if msg.GetState() != agentv1.PendingState_PENDING_STATE_STEERING {
			place++
			at := place
			label = "Queued"
			if msg.GetState() == agentv1.PendingState_PENDING_STATE_HELD {
				label = "Held"
			}
			if places > 1 {
				order = fmt.Sprintf(" %d/%d", at, places)
			}
			if p.Compose.OnMoveQueued != nil {
				if at > 1 {
					buttons = append(buttons, btn("queue-up-"+id, "Up", t.FGSecondary, func() { p.Compose.OnMoveQueued(id, at-1) }))
				}
				if at < places {
					buttons = append(buttons, btn("queue-down-"+id, "Down", t.FGSecondary, func() { p.Compose.OnMoveQueued(id, at+1) }))
				}
			}
			if !msg.GetResult() && msg.GetState() != agentv1.PendingState_PENDING_STATE_HELD {
				buttons = append(buttons, btn("queue-force-"+id, "Force", t.Primary, func() {
					if p.OnSteerQueued != nil {
						p.OnSteerQueued(id)
					}
				}))
			}
		}
		if p.Compose.EditingID == id {
			rows = append(rows, stripItem{
				label:   "Editing" + order,
				body:    `"` + msg.GetText() + `"`,
				buttons: []element.Node{btn("queue-edit-cancel-"+id, "Stop editing", t.FGSecondary, p.Compose.OnEditCancel)},
			})
			continue
		}
		if !msg.GetResult() {
			buttons = append(buttons, btn("queue-edit-"+id, "Edit", t.FGSecondary, func() {
				if p.Compose.OnEditStart != nil {
					p.Compose.OnEditStart(id, msg.GetText())
				}
			}))
		}
		buttons = append(buttons, btn("queue-drop-"+id, "Cancel", t.FGSecondary, func() {
			if p.OnDropQueued != nil {
				p.OnDropQueued(id)
			}
		}))
		rows = append(rows, stripItem{label: label + order, body: `"` + msg.GetText() + `"`, buttons: buttons})
	}
	return rows
}

func cleanHeldReason(why string) string {
	s := strings.TrimSpace(why)
	s = strings.TrimPrefix(s, "because ")
	s = strings.TrimPrefix(s, "Because ")
	if s == "" {
		return ""
	}
	return capitalizeFirst(s)
}

// attachmentStripItems returns the attachments the next message carries. The pages of one PDF share a row.
func attachmentStripItems(t style.Theme, staged []*agentv1.Staged, p ViewProps) []stripItem {
	if len(staged) == 0 {
		return nil
	}
	type group struct {
		name, meta string
		ids        []string
		first      int32
		last       int32
	}
	var groups []*group
	for _, s := range staged {
		if doc := s.GetDocument(); doc != "" {
			if n := len(groups); n > 0 && groups[n-1].name == doc && groups[n-1].last+1 == s.GetPage() {
				groups[n-1].ids = append(groups[n-1].ids, s.GetId())
				groups[n-1].last = s.GetPage()
				continue
			}
			groups = append(groups, &group{name: doc, ids: []string{s.GetId()}, first: s.GetPage(), last: s.GetPage()})
			continue
		}
		meta := kit.FormatBytes(s.GetSize())
		if s.GetWidth() > 0 && s.GetHeight() > 0 {
			meta = fmt.Sprintf("%d×%d · %s", s.GetWidth(), s.GetHeight(), meta)
		}
		groups = append(groups, &group{name: s.GetName(), meta: meta, ids: []string{s.GetId()}})
	}

	var rows []stripItem
	if len(groups) > 1 {
		rows = append(rows, stripItem{
			label:   strconv.Itoa(len(groups)) + " attachments",
			buttons: []element.Node{kit.PlainBtn("attach-remove-all", "Remove all", t.FGSecondary, true, p.Compose.OnDetachAll)},
		})
	}
	for _, g := range groups {
		ids := g.ids
		meta := g.meta
		if g.first > 0 {
			meta = fmt.Sprintf("page %d", g.first)
			if g.last > g.first {
				meta = fmt.Sprintf("pages %d-%d", g.first, g.last)
			}
		}
		rows = append(rows, stripItem{
			label: "Attached",
			body:  g.name + " · " + meta,
			buttons: []element.Node{
				kit.PlainBtn("attach-remove-"+ids[0], "Remove", t.FGSecondary, true, func() {
					if p.Compose.OnDetach != nil {
						p.Compose.OnDetach(ids)
					}
				}),
			},
		})
	}
	return rows
}
