package compose

import (
	"context"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// cloneKey goes on in a clone of a conversation another window holds.
const cloneKey = "alt+enter"

// cloned is a conversation to clone, and once it is there the clone.
type cloned struct{ from, id, profile, made string }

// useClone gives the composer the way on from a conversation another window holds: a clone of it, which this window writes to. What is
// typed goes along, whatever was typed while the clone was made included.
func useClone(c *state.Ctx, w writing) func() {
	chat, l := w.chat, state.Use(c, link.Current)
	clone := link.Task(c, link.Job[cloned, cloned]{Name: "Clone the conversation", Run: func(ctx context.Context, client *icebath.Client, a cloned, tell func(cloned)) (link.Outcome, error) {
		session, err := client.Reread(a.id, link.In(ctx, a.profile))(ctx)
		if err != nil {
			return link.Outcome{}, err
		}
		made, err := thread.Branch(ctx, client, session, 0)
		if err != nil {
			return link.Outcome{}, err
		}
		a.made = made.GetId()
		tell(a)
		return link.Outcome{}, nil
	}})
	// What was typed goes along also when the person is elsewhere by the time the clone is there.
	left := state.UseRef(c, thread.Draft{})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if a, going := clone.On(); going && a.from == talk(chat) {
			left.Current = chat.Draft.Get()
		}
		return nil
	}, state.OnCommit)
	arrive := state.UseEffectEvent(c, func() {
		switch a := clone.State(); {
		case a.made == "":
		case a.from != talk(chat): // The person went to another conversation meanwhile, and stays there.
			chat.Keep(a.profile, a.made, plainly(left.Current))
			chat.Keep(a.profile, a.id, thread.Draft{})
			l.Tell(link.Notice{ID: "clone", Title: "The clone is ready", Body: "It has what you wrote in its message field.", Label: "Open it", Run: func() { chat.Open(a.profile, a.made) }})
		default:
			chat.OpenWith(a.profile, a.made, plainly(w.get()))
			chat.Keep(a.profile, a.id, thread.Draft{}) // Only once it stands in the clone.
		}
	})
	state.UseEffect(c, func() state.Cleanup { arrive(); return nil }, state.On(clone.State().made))
	return func() { clone.Run(cloned{from: talk(chat), id: chat.ID, profile: chat.Profile}) }
}

// plainly is what is typed as a message of its own, without the message of the old conversation it was to replace and without why it came back.
func plainly(d thread.Draft) thread.Draft { return thread.Draft{Text: d.Text, Folds: d.Folds} }
