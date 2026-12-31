package link

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/lotekrelay/matrix/state"
)

// Notice is something the person is told while they do something else. A notice that says something broke stays until it is dismissed.
type Notice struct {
	ID    string // Replaces an earlier notice with the same ID.
	Tone  Tone
	Title string
	Body  string
	Label string // The label of what the person can do about it, empty for nothing.
	Run   func() // Runs for Label.
}

// Asked is a question that waits for the person's answer.
type Asked struct {
	Question
	ID     uint64
	Late   bool       // The person did something else since they started the action, so the question must not take the focus.
	Answer func(bool) // Answers the question. Later answers do nothing.
}

// Wanted is something the person has to do before an action can work.
type Wanted struct {
	Need    Need
	Profile string // The profile it is about, empty for the window's.
	Text    string // The server's sentence.
	Late    bool   // The person did something else since they started the action, so asking for it must not take the focus.
	Retry   func() // Runs the action again.
}

// desk holds what the client puts in front of the person. The root window shows it.
type desk struct {
	ids     atomic.Uint64
	notices *state.Store[[]Notice]
	asked   *state.Store[[]Asked]
	wanted  *state.Store[*Wanted]
}

func newDesk() *desk {
	return &desk{notices: state.NewStore[[]Notice](nil), asked: state.NewStore[[]Asked](nil), wanted: state.NewStore[*Wanted](nil)}
}

func (d *desk) need(w Wanted) { d.wanted.Set(&w) }

// Tell puts a notice in front of the person.
func (l *Link) Tell(n Notice) {
	l.desk.notices.Update(func(all []Notice) []Notice { return append(slices.Clip(all), n) })
}

// tell turns the outcome of the action name into a notice, when there is something to say.
func (l *Link) tell(name string, out Outcome) {
	if out.Need != NeedNone || out.Text() == "" {
		return
	}
	n := Notice{ID: name, Tone: out.Tone, Title: name, Body: out.Text()}
	if out.Tone == Broke {
		n.Title = name + " failed"
	}
	l.Tell(n)
}

// report tells the person that the action name failed with err, and nothing when it worked.
func (l *Link) report(name string, err error) {
	if err != nil {
		l.tell(name, refused(err, nil))
	}
}

// ask puts a question in front of the person and waits for the answer to an action that began at began. It returns false when ctx ends
// first.
func (l *Link) ask(ctx context.Context, q Question, began time.Time) bool {
	answer := make(chan bool, 1)
	asked := Asked{Question: q, ID: l.desk.ids.Add(1), Late: l.presence.since(began), Answer: func(yes bool) {
		select {
		case answer <- yes:
		default:
		}
	}}
	l.desk.asked.Update(func(all []Asked) []Asked { return append(slices.Clip(all), asked) })
	defer l.desk.asked.Update(func(all []Asked) []Asked {
		return slices.DeleteFunc(slices.Clone(all), func(a Asked) bool { return a.ID == asked.ID })
	})
	select {
	case yes := <-answer:
		return yes
	case <-ctx.Done():
		return false
	}
}

// Notices provides the notices the root window has not taken yet.
func (l *Link) Notices() state.Usable[[]Notice] { return l.desk.notices }

// TakeNotices returns the notices that wait and leaves none.
func (l *Link) TakeNotices() []Notice {
	var taken []Notice
	l.desk.notices.Update(func(all []Notice) []Notice { taken = all; return nil })
	return taken
}

// Asked provides the questions that wait for an answer, oldest first.
func (l *Link) Asked() state.Usable[[]Asked] { return l.desk.asked }

// Wanted provides what the person has to do before the last action can work, nil when nothing.
func (l *Link) Wanted() state.Usable[*Wanted] { return l.desk.wanted }

// Settle forgets what Wanted holds.
func (l *Link) Settle() { l.desk.wanted.Set(nil) }
