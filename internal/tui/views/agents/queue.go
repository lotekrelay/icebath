package agents

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// queueAt is the user's place in the queue.
type queueAt struct {
	*desk
	first *state.Store[int] // Position of the message to select once the queue has loaded, or zero
}

// newQueueAt reads the /queue argument. A number, alone or after a verb such as edit, selects the message at that position.
func newQueueAt(arg string) *queueAt {
	at := &queueAt{desk: newDesk(""), first: state.NewStore(0)}
	for _, word := range strings.Fields(arg) {
		if n, err := strconv.Atoi(word); err == nil && n > 0 {
			at.first.Set(n)
			break
		}
	}
	return at
}

// queued is a waiting message with its position in the queue.
type queued struct {
	*agentv1.Pending
	place int // Position among all messages, starting at 1
	among int // Position among the movable messages, starting at 1, or zero if this message cannot be moved
	last  bool
}

// queuedAll returns the waiting messages with their positions.
func queuedAll(all []*agentv1.Pending) []queued {
	out := make([]queued, len(all))
	n := 0
	for i, p := range all {
		out[i] = queued{Pending: p, place: i + 1}
		if p.GetState() != agentv1.PendingState_PENDING_STATE_STEERING {
			n++
			out[i].among = n
		}
	}
	for i := range out {
		out[i].last = out[i].among == n
	}
	return out
}

// queue is the view for messages that wait for the current reply to end.
var queue = component.New(func(c *state.Ctx, at *queueAt) element.Node {
	env, s := kit.Use(c), kit.UseSession(c)
	beat := usePulse(c, s)
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.ListQueueResponse, error) {
		if s.ID == "" {
			return nil, nil
		}
		return service(env).ListQueue(ctx, &agentv1.ListQueueRequest{SessionId: s.ID, Profile: s.Profile})
	}, s.ID, s.Profile, beat.queue)
	all := queuedAll(listed.Value.GetMessages())
	key := func(q queued) string { return q.GetId() }
	state.UseEffect(c, func() state.Cleanup {
		if n := at.first.Get(); n > 0 && len(all) > 0 {
			at.row("queue").Set(all[min(n, len(all))-1].GetId())
			at.first.Set(0)
		}
		return nil
	}, state.On(len(all)))
	selected := useRow(c, at.row("queue"), keysOf(all, key))
	if s.ID == "" {
		return kit.Body(kit.BodyProps{}, nobody(env))
	}
	// said shows the server's confirmation in a toast, because the table does not always show the change, and reloads the queue.
	said := func(words string, err error) error {
		if err == nil {
			env.Notify(style.Success, kit.T("The queue has changed"), words)
			listed.Reload()
		}
		return err
	}
	held := slices.ContainsFunc(all, func(q queued) bool { return q.GetState() == agentv1.PendingState_PENDING_STATE_HELD })
	return kit.Body(kit.BodyProps{
		About: kit.T("Messages you send while the agent is replying wait here. Steering messages go first, then the others in order."),
		Actions: []kit.Action{
			{Label: kit.T("Add a message"), Key: "a", Do: func() { addQueued(env, listed.Reload) }},
			{Label: kit.T("Send held messages"), Key: "g", Primary: held, Disabled: !held, Run: func(ctx context.Context) error {
				r, err := service(env).ReleaseQueue(ctx, &agentv1.ReleaseQueueRequest{SessionId: s.ID, Profile: s.Profile, RequestId: newRequest()})
				return said(r.GetSaid(), err)
			}},
			{Label: kit.T("Clear the queue"), Key: "c", Tone: style.Danger, Disabled: len(all) == 0,
				Confirm: kit.N(len(all), "Remove the %d waiting message? It will never be sent.", "Remove all %d waiting messages? They will never be sent.", len(all)),
				Run: func(ctx context.Context) error {
					r, err := service(env).ClearQueue(ctx, &agentv1.ClearQueueRequest{SessionId: s.ID, Profile: s.Profile})
					return said(r.GetSaid(), err)
				}},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	}, kit.Load(listed, func(r *agentv1.ListQueueResponse) element.Node {
		var why element.Node
		if r.GetHeld() != "" {
			why = kit.Banner(style.Warning, kit.T("Messages are held because %s. They are sent with your next message, or when you send them here.",
				r.GetHeld()))
		}
		return column(why, focused(kit.Table(kit.TableProps[queued]{
			Label: kit.T("Waiting messages"), Items: all, Key: key, Selected: selected, NoSort: true,
			Empty:  kit.T("No messages are waiting."),
			OnOpen: func(q queued) { env.Show(kit.T("Message %d", q.place), queuedFacts(q)) },
			Actions: func(q queued) []kit.Action {
				move := func(to int) func(ctx context.Context) error {
					return func(ctx context.Context) error {
						_, err := moveQueued(ctx, env, s, q.GetId(), to)
						listed.Reload()
						return err
					}
				}
				return []kit.Action{
					{Label: kit.T("Edit"), Key: "e", Disabled: q.GetResult(), Do: func() { editQueued(env, s, q, listed.Reload) }},
					{Label: kit.T("Steer"), Key: "s", Disabled: q.GetResult() || q.among == 0, Run: func(ctx context.Context) error {
						r, err := service(env).SteerQueued(ctx, &agentv1.SteerQueuedRequest{SessionId: s.ID, Profile: s.Profile, Id: q.GetId(), RequestId: newRequest()})
						return said(r.GetSaid(), err)
					}},
					{Label: kit.T("Move up"), Key: "u", Disabled: q.among < 2, Run: move(q.among - 1)},
					{Label: kit.T("Move down"), Key: "n", Disabled: q.among == 0 || q.last, Run: move(q.among + 1)},
					{Label: kit.T("Move to"), Key: "m", Disabled: q.among == 0, Do: func() { askMove(env, s, q, listed.Reload) }},
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Confirm: kit.T("Remove this message? It will never be sent.\n\n%s", brief(q.GetText())),
						Run: func(ctx context.Context) error {
							_, err := service(env).RemoveQueued(ctx, &agentv1.RemoveQueuedRequest{SessionId: s.ID, Profile: s.Profile, Id: q.GetId(), RequestId: newRequest()})
							listed.Reload()
							return err
						}},
				}
			},
			Columns: []kit.Column[queued]{
				{Title: "#", Width: 4, Align: style.End, Text: func(q queued) string { return kit.Number(q.place) }},
				{Title: kit.T("State"), Width: 20, Text: func(q queued) string { said, _ := pendingState(q); return said },
					Tone: func(q queued) style.Tone { _, tone := pendingState(q); return tone }},
				{Title: kit.T("Message"), Width: style.Fr(1), Text: func(q queued) string { return line(q.GetText()) }},
			},
		})))
	}))
})

// brief returns the start of a text on one line.
func brief(text string) string {
	words := []rune(line(text))
	if len(words) <= 200 {
		return string(words)
	}
	return string(words[:197]) + "..."
}

// pendingState describes why a message is waiting.
func pendingState(q queued) (string, style.Tone) {
	switch {
	case q.GetState() == agentv1.PendingState_PENDING_STATE_STEERING:
		return kit.T("Read at next step"), style.Primary
	case q.GetState() == agentv1.PendingState_PENDING_STATE_HELD && q.GetResult():
		return kit.T("Held result"), style.Warning
	case q.GetState() == agentv1.PendingState_PENDING_STATE_HELD:
		return kit.T("Held"), style.Warning
	}
	return kit.T("After this reply"), style.Neutral
}

// queuedFacts shows a waiting message in full.
func queuedFacts(q queued) element.Node {
	said, tone := pendingState(q)
	who := ""
	if q.among == 0 {
		who = kit.Or(q.GetSubagent(), kit.T("The agent and its running subagents"))
	}
	return component.Col(component.Props{Gap: 1},
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Read by"), Value: who},
			kit.Fact{Label: kit.T("Already read by"), Value: strings.Join(q.GetReached(), ", ")},
		),
		component.Text(q.GetText()),
	)
}

// addQueued asks for a message and adds it to the end of the queue. An idle session sends it right away.
func addQueued(env *kit.Env, reload func()) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Add a message to the queue"), Label: kit.T("Message"), Lines: true, Yes: kit.T("Add"),
		Hint: kit.T("It is sent after the current reply and the messages ahead of it, or right away if no reply is running."),
		Submit: func(ctx context.Context, text string) error {
			_, err := env.Command(ctx, "/queue add "+text)
			if err == nil {
				reload()
			}
			return err
		},
	})
}

// editQueued asks for a waiting message's new text.
func editQueued(env *kit.Env, s kit.Session, q queued, reload func()) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Edit the message"), Label: kit.T("Message"), Value: q.GetText(), Lines: true, Yes: kit.T("Save"),
		Hint: kit.T("The message keeps its attachments."),
		Submit: func(ctx context.Context, text string) error {
			_, err := service(env).EditQueued(ctx, &agentv1.EditQueuedRequest{SessionId: s.ID, Profile: s.Profile, Id: q.GetId(), Text: text})
			if err == nil {
				reload()
			}
			return err
		},
	})
}

// moveQueued moves a message to another position in the queue and returns the server's confirmation.
func moveQueued(ctx context.Context, env *kit.Env, s kit.Session, id string, to int) (string, error) {
	r, err := service(env).MoveQueued(ctx, &agentv1.MoveQueuedRequest{SessionId: s.ID, Profile: s.Profile, Id: id, To: int32(to)})
	return r.GetSaid(), err
}

// askMove asks for a message's new position.
func askMove(env *kit.Env, s kit.Session, q queued, reload func()) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Move the message"), Label: kit.T("New position"), Value: strconv.Itoa(q.among), Yes: kit.T("Move"),
		Hint: kit.T("The position among the waiting messages, starting at 1. Steering messages are not counted."),
		Submit: func(ctx context.Context, typed string) error {
			to, err := strconv.Atoi(strings.TrimSpace(typed))
			if err != nil {
				return errors.New(kit.T("Enter a whole number."))
			}
			_, err = moveQueued(ctx, env, s, q.GetId(), to)
			if err == nil {
				reload()
			}
			return err
		},
	})
}
