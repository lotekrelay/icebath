package ui

import (
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Seen is how much of what a scroll view holds was on screen, counted from its start without a gap. What a person approves has to be seen
// whole first.
type Seen struct {
	about              string // What it was.
	width, rows, total int
}

// Done reports whether all of it was on screen.
func (s Seen) Done() bool { return s.total > 0 && s.rows >= s.total }

// Hidden returns how many rows have not been on screen.
func (s Seen) Hidden() int { return max(s.total-s.rows, 0) }

// Next returns the row to scroll to for the first one that has not been on screen, with the one before it for the eye to go on from. After a
// jump to the end it leads back up.
func (s Seen) Next() int { return max(s.rows-1, 0) }

// UseSeen is a hook that keeps how much of what a scroll view holds was on screen. about names what it holds: when that changes, the view
// goes back to the start, and what was on screen before does not count. A view that has not been laid out was not seen.
func UseSeen(c *state.Ctx, view *state.RefObject[*element.Host], about string) Seen {
	was, set := state.UseState(c, Seen{about: about})
	at := state.Use(c, element.WatchLayout(view))
	if was.about != about {
		was = Seen{about: about}
	}
	now := was.after(at)
	state.UseLayoutEffect(c, func() state.Cleanup { set(now); return nil }, state.On(now))
	first := state.UseRef(c, about)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if first.Current != about {
			first.Current = about
			view.Current.ScrollTo(style.Point{})
		}
		return nil
	}, state.On(about))
	return now
}

func (s Seen) after(at element.Layout) Seen {
	page := min(at.Content.H, at.Visible.H)
	if at.Bounds.Empty() || page <= 0 {
		return s
	}
	total := at.ScrollMax.Y + at.Content.H
	if s.width != at.Content.W { // The lines wrap in other places. What was seen whole stays seen.
		if s.Done() {
			s.rows = total
		} else {
			s.rows = 0
		}
		s.width = at.Content.W
	}
	if s.total = total; at.Scroll.Y <= s.rows {
		s.rows = min(max(s.rows, at.Scroll.Y+page), total)
	}
	return s
}
