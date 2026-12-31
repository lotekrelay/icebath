package compose

import (
	"maps"
	"slices"

	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// How much the client remembers of what was sent from one profile.
const (
	pastMost  = 200
	pastBytes = 1 << 20
)

// recalling walks through the messages sent earlier.
type recalling struct {
	writing
	profile string
	past    state.Binding[map[string][]thread.Draft] // By profile, the oldest first.
	at      *state.RefObject[recalled]
}

// recalled is where the walk stands.
type recalled struct {
	talk string
	back int    // How many messages back, 0 while none is recalled.
	text string // The text as it was recalled. An edited one starts the walk over.
}

func useRecall(c *state.Ctx, w writing) recalling {
	l := state.Use(c, link.Current)
	profile := w.chat.Profile
	if profile == "" {
		profile = state.Use(c, l.Server()).Profile
	}
	return recalling{w, profile, link.Keep(c, "chat.history", map[string][]thread.Draft{}), state.UseRef(c, recalled{})}
}

// some reports whether there is anything to recall.
func (r recalling) some() bool { return len(r.past.Get()[r.profile]) > 0 }

// on reports whether the field shows a recalled message as it was.
func (r recalling) on() bool {
	at := r.at.Current
	return at.back > 0 && at.talk == talk(r.chat) && at.text == r.get().Text
}

// add remembers a message that was sent.
func (r recalling) add(d thread.Draft) {
	r.at.Current = recalled{}
	d = thread.Draft{Text: d.Text, Folds: d.Folds}
	all := maps.Clone(r.past.Get())
	if all == nil {
		all = map[string][]thread.Draft{}
	}
	past := slices.DeleteFunc(slices.Clone(all[r.profile]), func(old thread.Draft) bool { return old.Full() == d.Full() })
	past = append(past, d)
	past = past[max(0, len(past)-pastMost):]
	size := 0
	for i := len(past) - 1; i >= 0; i-- {
		if size += len(past[i].Full()); size > pastBytes && i < len(past)-1 {
			past = past[i+1:]
			break
		}
	}
	all[r.profile] = past
	r.past.Set(all)
}

// move goes by messages back, or forward when negative, and reports whether there was one. Going forward past the newest brings the draft
// back.
func (r recalling) move(by int) bool {
	past, back := r.past.Get()[r.profile], 0
	if r.on() {
		back = r.at.Current.back
	}
	to := back + by
	if to < 0 || to > len(past) || to == back {
		return false
	}
	now := r.get()
	if back == 0 && plain(now) && !now.Empty() {
		r.keep(now)
	}
	if to == 0 {
		r.at.Current = recalled{}
		r.set(thread.Draft{Edits: now.Edits, Queued: now.Queued})
		return true
	}
	d := past[len(past)-to]
	r.at.Current = recalled{talk(r.chat), to, d.Text}
	d.Edits, d.Queued = now.Edits, now.Queued
	r.set(d)
	return true
}
