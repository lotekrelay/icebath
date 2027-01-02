package chat

import (
	"fmt"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// messageTarget opens the message menu on right-click and shows the message's reactions under it.
func messageTarget(t style.Theme, msg *sessionsv1.Message, p StreamProps, body element.Node) element.Node {
	if msg.GetId() == 0 || p.OnMessageMenu == nil {
		return body
	}
	var marks []string
	for _, r := range msg.GetReactions() {
		mark := r.GetEmoji()
		if by := r.GetAuthor(); by != "" && by != "user" {
			mark += " " + by
		}
		marks = append(marks, mark)
	}
	return component.Col(component.Props{
		ID:    fmt.Sprintf("msg-%d", msg.GetId()),
		Width: style.Full,
		Gap:   0,
		OnContextMenu: func(ev *event.MouseEvent) {
			ev.StopPropagation()
			p.OnMessageMenu(msg, ev.Point)
		},
	},
		body,
		kit.TextOrNil(strings.Join(marks, "   "), style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}}),
	)
}

type msgMenuTriggerProps struct {
	ID     string
	Dot    bool
	Msg    *sessionsv1.Message
	OnMenu func(*sessionsv1.Message, style.Point)
}

var msgMenuTrigger = component.New(func(c *state.Ctx, p msgMenuTriggerProps) element.Node {
	t := state.Use(c, app.Theme)
	ref := state.UseRef[*element.Host](c, nil)

	triggerPoint := func() style.Point {
		if h := ref.Current; h != nil {
			b := h.Layout().Bounds
			return style.Point{X: b.X, Y: b.Y + max(b.H-1, 0)}
		}
		return style.Point{}
	}

	if p.Dot {
		return component.Box(component.Props{
			Key:        p.ID,
			Ref:        ref,
			ID:         p.ID,
			Label:      "Message actions",
			Tooltip:    "Message actions (click or right-click)",
			Role:       "button",
			Focusable:  true,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered:      {Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
				style.FocusVisible: {Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
			},
			OnClick: func(ev *event.MouseEvent) { p.OnMenu(p.Msg, ev.Point) },
			OnKeyDown: func(ev *event.KeyEvent) {
				if ev.Key == event.KeyEnter || ev.Key == event.KeySpace || ev.Rune == ' ' {
					ev.PreventDefault()
					ev.StopPropagation()
					p.OnMenu(p.Msg, triggerPoint())
				}
			},
		}, component.Text("●", style.Style{FlexShrink: style.Off}))
	}

	return component.Box(component.Props{
		Key:        p.ID,
		Ref:        ref,
		ID:         p.ID,
		Label:      "Message actions",
		Tooltip:    "Message actions",
		Role:       "button",
		Focusable:  true,
		FlexShrink: style.Off,
		MouseShape: style.MouseShapePointer,
		FG:         t.FGDisabled,
		When: style.When{
			style.Hovered:      {Ink: style.Ink{FG: t.FGHighlight}},
			style.FocusVisible: {Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
		},
		OnClick: func(ev *event.MouseEvent) {
			ev.StopPropagation()
			p.OnMenu(p.Msg, ev.Point)
		},
		OnKeyDown: func(ev *event.KeyEvent) {
			if ev.Key == event.KeyEnter || ev.Key == event.KeySpace || ev.Rune == ' ' {
				ev.PreventDefault()
				ev.StopPropagation()
				p.OnMenu(p.Msg, triggerPoint())
			}
		},
	}, component.Text("⋮", style.Style{TextWrap: style.WrapNone}))
})

// messageDot is the reply's ● marker; clicking or activating it with Enter/Space opens the message menu.
func messageDot(t style.Theme, msg *sessionsv1.Message, p StreamProps) element.Node {
	if msg.GetId() == 0 || p.OnMessageMenu == nil {
		return component.Text("●", style.Style{FG: t.Primary, FlexShrink: style.Off})
	}
	id := fmt.Sprintf("msg-dot-%d", msg.GetId())
	return component.Box(component.Props{Key: id, FlexShrink: style.Off}, msgMenuTrigger(msgMenuTriggerProps{
		ID:     id,
		Dot:    true,
		Msg:    msg,
		OnMenu: p.OnMessageMenu,
	}))
}

// messageActionTrigger renders a subtle keyboard-focusable "⋮" trigger on user messages so actions are never mouse-only.
func messageActionTrigger(_ style.Theme, msg *sessionsv1.Message, p StreamProps) element.Node {
	if msg.GetId() == 0 || p.OnMessageMenu == nil {
		return nil
	}
	id := fmt.Sprintf("msg-actions-%d", msg.GetId())
	return component.Box(component.Props{Key: id, FlexShrink: style.Off}, msgMenuTrigger(msgMenuTriggerProps{
		ID:     id,
		Dot:    false,
		Msg:    msg,
		OnMenu: p.OnMessageMenu,
	}))
}

// renderSide shows a side question or background task that is still running, or a finished task's session.
// The answer itself arrives in the stream as a notice.
func renderSide(t style.Theme, side *agentv1.SideResult, p StreamProps) element.Node {
	id := side.GetTaskId()
	label := "Side question"
	if side.GetKind() == "background" {
		label = "Background task"
	}
	nodes := []element.Node{
		component.Text("◇ "+label, style.Style{FG: t.FGSecondary, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(strings.Join(strings.Fields(side.GetQuestion()), " "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}),
	}
	if sid := side.GetSessionId(); sid != "" {
		nodes = append(nodes,
			kit.PlainBtn("side-open-"+id, "Open session", t.Primary, true, func() {
				if p.OnOpenSession != nil {
					p.OnOpenSession(sid)
				}
			}),
			kit.PlainBtn("side-close-"+id, "×", t.FGSecondary, true, func() {
				if p.OnDismissSide != nil {
					p.OnDismissSide(id)
				}
			}),
		)
	} else {
		nodes = append(nodes, component.Text("Running...", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}))
	}
	return component.Row(component.Props{ID: "side-" + id, Width: style.Full, Gap: 2, AlignItems: style.Center}, nodes...)
}
