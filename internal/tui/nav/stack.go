package nav

import "slices"

const maxStackDepth = 16

// Stack manages a bounded, deduplicated navigation history with explicit Push, Replace, Reset, and Pop semantics.
// Value semantics make it safe to hold directly inside Matrix state.UseState.
type Stack struct {
	current Route
	back    []Route
	seq     uint64
}

// NewStack initializes a navigation stack rooted at initial.
func NewStack(initial Route) Stack {
	if initial.View == "" {
		initial.View = ViewConversations
	}
	return Stack{current: initial, seq: 1}
}

// Current returns the active Route.
func (s Stack) Current() Route {
	if s.current.View == "" {
		cp := s.current
		cp.View = ViewConversations
		return cp
	}
	return s.current
}

// CanPop reports whether there is a prior Route on the back stack.
func (s Stack) CanPop() bool {
	return len(s.back) > 0
}

// Origin returns the most recent Route on the back stack, if any.
func (s Stack) Origin() (Route, bool) {
	if len(s.back) == 0 {
		return Route{}, false
	}
	return s.back[len(s.back)-1], true
}

// OriginLabel returns a concise human-readable label for the return destination (e.g. "Chat", "Work", "Automations").
func (s Stack) OriginLabel() string {
	origin, ok := s.Origin()
	if !ok {
		return ""
	}
	return origin.Title()
}

// Push records the current Route onto the back stack and navigates to next.
// Consecutive identical locations are deduplicated so NavPush never creates duplicate back entries.
func (s Stack) Push(next Route) Stack {
	if next.View == "" {
		next.View = ViewConversations
	}
	s.seq++
	next.NavSeq = s.seq

	cur := s.Current()
	back := slices.Clone(s.back)
	if !cur.SameLocation(next) {
		if len(back) == 0 || !back[len(back)-1].SameLocation(cur) {
			back = append(back, cur)
			if len(back) > maxStackDepth {
				back = back[len(back)-maxStackDepth:]
			}
		}
	}
	return Stack{current: next, back: back, seq: s.seq}
}

// Replace updates the current Route in place without modifying the back stack.
// Used for intra-surface tab switches and Settings tree navigation so "Return" keeps its original caller.
func (s Stack) Replace(next Route) Stack {
	if next.View == "" {
		next.View = ViewConversations
	}
	s.seq++
	next.NavSeq = s.seq
	return Stack{current: next, back: slices.Clone(s.back), seq: s.seq}
}

// Reset clears the back stack and navigates directly to next (e.g. clicking the ice┃bath brand).
func (s Stack) Reset(next Route) Stack {
	if next.View == "" {
		next.View = ViewConversations
	}
	s.seq++
	next.NavSeq = s.seq
	return Stack{current: next, back: nil, seq: s.seq}
}

// Pop returns to the most recent Route on the back stack.
// If the back stack is empty, Pop returns (s, false).
func (s Stack) Pop() (Stack, bool) {
	if len(s.back) == 0 {
		return s, false
	}
	n := len(s.back) - 1
	prev := s.back[n]
	s.seq++
	prev.NavSeq = s.seq
	back := slices.Clone(s.back[:n])
	return Stack{current: prev, back: back, seq: s.seq}, true
}
