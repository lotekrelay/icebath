package rooms

import (
	"context"

	"github.com/google/uuid"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// waiting is an item that needs the user's decision before the room can continue: a member's request for approval, or a reply that did
// not finish normally.
type waiting struct {
	approval *roomsv1.Approval
	pending  *roomsv1.Pending
}

// waitingFor returns the items in a room that need the user's decision. Approvals come first.
func waitingFor(r *roomsv1.Room) []waiting {
	var out []waiting
	for _, a := range r.GetStatus().GetApprovals() {
		if a.GetChoice() == "" {
			out = append(out, waiting{approval: a})
		}
	}
	for _, p := range r.GetStatus().GetPending() {
		out = append(out, waiting{pending: p})
	}
	return out
}

// key returns the item's key in the table.
func (w waiting) key() string {
	if w.approval != nil {
		return w.approval.GetTask() + "/" + w.approval.GetRequest()
	}
	return w.pending.GetTask()
}

// title describes the item in a sentence.
func (w waiting) title(known cast) string {
	if a := w.approval; a != nil {
		if a.GetCommand() != "" {
			return kit.T("%s asks to run a command.", known.name(a.GetMember()))
		}
		return kit.T("%s asks for your approval.", known.name(a.GetMember()))
	}
	switch who := known.name(w.pending.GetMember()); w.pending.GetStatus() {
	case "deferred":
		return kit.T("%s's reply is postponed.", who)
	case "indeterminate":
		return kit.T("It is unclear whether %s has replied.", who)
	}
	return kit.T("The room could not prepare its replies.")
}

// why returns the reason for the item.
func (w waiting) why() string {
	if a := w.approval; a != nil {
		return kit.Or(a.GetReason(), a.GetTitle())
	}
	return w.pending.GetReasonWords()
}

// actions returns the user's choices for the item.
func (w waiting) actions(env *kit.Env, r *roomsv1.Room, known cast) []kit.Action {
	var out []kit.Action
	if a := w.approval; a != nil {
		for _, choice := range a.GetChoices() {
			act := kit.Action{Label: kit.Humanize(choice), Run: func(ctx context.Context) error {
				_, err := service(env).Approve(ctx, &roomsv1.ApproveRequest{
					Room: r.GetId(), Member: a.GetMember(), Task: a.GetTask(), Generation: a.GetGeneration(), Request: a.GetRequest(),
					Choice: choice, RequestId: uuid.NewString(),
				})
				if err == nil {
					told(env, r, kit.T("Your answer was sent to %s", known.name(a.GetMember())))
				}
				return err
			}}
			switch choice {
			case "once":
				act.Label, act.Key, act.Tone, act.Primary = kit.T("Allow once"), "y", style.Success, true
			case "session":
				act.Label, act.Key, act.Tone = kit.T("Allow in this session"), "o", style.Primary
			case "always":
				act.Label, act.Key, act.Tone = kit.T("Always allow"), "l", style.Warning
			case "deny":
				act.Label, act.Key, act.Tone = kit.T("Do not allow"), "n", style.Danger
			}
			out = append(out, act)
		}
		return out
	}
	p := w.pending
	if p.GetRetry() {
		out = append(out, kit.Action{Label: kit.T("Try again"), Key: "t", Primary: true, Run: func(ctx context.Context) error {
			_, err := service(env).Retry(ctx, &roomsv1.RetryRequest{
				Room: r.GetId(), Task: p.GetTask(), Generation: p.GetGeneration(), Cancels: p.GetCancels(), RequestId: uuid.NewString(),
			})
			if err == nil {
				told(env, r, kit.T("Trying again"))
			}
			return err
		}})
	}
	if p.GetDiscard() {
		out = append(out, kit.Action{
			Label: kit.T("Continue without it"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Drop %s's reply? The discussion continues without it.", known.name(p.GetMember())),
			Run: func(ctx context.Context) error {
				_, err := service(env).Discard(ctx, &roomsv1.DiscardRequest{
					Room: r.GetId(), Task: p.GetTask(), Generation: p.GetGeneration(), Cancels: p.GetCancels(), RequestId: uuid.NewString(),
				})
				if err == nil {
					told(env, r, kit.T("The reply was dropped"))
				}
				return err
			},
		})
	}
	return out
}

// attentionProps are the props of attention.
type attentionProps struct {
	room  *roomsv1.Room
	known cast
	more  func() // Shows every waiting item
}

// attention shows the room's activity and the first item that needs the user's decision. It appears below the conversation.
var attention = component.New(func(c *state.Ctx, props attentionProps) element.Node {
	env := kit.Use(c)
	theme := state.Use(c, app.Theme)
	r := props.room
	all := waitingFor(r)
	var actions []kit.Action
	if len(all) > 0 && live(r) {
		actions = all[0].actions(env, r, props.known)
		actions = append(actions, kit.Action{
			Label: kit.N(len(all)-1, "%d more waiting", "%d more waiting", len(all)-1), Key: "g", Hidden: len(all) == 1, Do: props.more,
		})
	}
	kit.UseActions(c, kit.T("Waiting for you"), actions...)

	var first element.Node
	if len(all) > 0 {
		var command, why element.Node
		if said := all[0].approval.GetCommand(); said != "" {
			command = component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 5}}},
				component.Text(said, style.Style{Ink: style.Ink{FG: theme.FGHighlight}, TextWrap: style.WrapChar}))
		}
		if said := all[0].why(); said != "" {
			why = component.Text(said)
		}
		first = component.Col(component.Props{
			Padding: style.XY(1, 0), FlexShrink: style.Off,
			Border: style.Border{Frame: style.FrameRounded, Color: theme.Tone(style.Warning), Title: all[0].title(props.known)},
		}, why, command, kit.Facts(kit.Fact{Label: kit.T("Until"), Value: when(all[0].approval.GetDeadline())}), kit.Buttons(actions...))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, first, paused(r), working(r, props.known))
})

// paused shows a banner while a room's discussion is paused at its limit.
func paused(r *roomsv1.Room) element.Node {
	p := r.GetStatus().GetPause()
	if !p.GetPaused() || !live(r) {
		return nil
	}
	left := p.GetMost() - p.GetGrants()
	if left <= 0 {
		return kit.Banner(style.Warning, kit.T("The discussion has reached its limit and cannot continue. Write something to start a new discussion."))
	}
	return kit.Banner(style.Warning, kit.N(left, "The discussion is paused at its limit. It can continue %d more time.",
		"The discussion is paused at its limit. It can continue %d more times.", left))
}

// working shows who is replying in a room and who is next. It is nil when no replies are running or queued.
func working(r *roomsv1.Room, known cast) element.Node {
	var now, next []string
	for _, t := range r.GetStatus().GetTasks() {
		name := known.name(t.GetMember())
		switch {
		case t.GetStatus() == "queued":
			next = append(next, name)
		case t.GetStatus() == "running" && t.GetTool() != "":
			now = append(now, kit.T("%s is replying and uses %s.", name, t.GetTool()))
		case t.GetStatus() == "running":
			now = append(now, kit.T("%s is replying.", name))
		case t.GetStatus() == "stopping":
			now = append(now, kit.T("%s is stopping.", name))
		}
	}
	said := ""
	for _, s := range now {
		said += s + " "
	}
	if len(next) > 0 {
		said += kit.T("Next: %s.", list(next))
	}
	if said == "" {
		return nil
	}
	return component.Row(component.Props{Padding: style.XY(1, 0), FlexShrink: style.Off},
		component.Spinner(component.SpinnerProps{Props: component.Props{Label: said}}))
}
