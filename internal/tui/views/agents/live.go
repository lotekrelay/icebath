package agents

import (
	"context"
	"slices"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// pulse records when parts of a session last changed, so that a view knows when to reload them. The numbers are only useful for
// detecting a change.
type pulse struct {
	agents int64 // The session's subagents
	queue  int64 // The waiting messages
	goal   int64 // The session's goal and automations
	todos  int64 // The session's task list
	turns  int64 // Replies that started or ended, and the session's folder and model
	busy   bool  // Whether a reply is running
	recent []*sessionsv1.Message
}

// recentMost is the maximum number of recent messages in a pulse.
const recentMost = 40

// pulseEvery is the minimum time between two pulses, so that a busy session does not make a view reload constantly.
const pulseEvery = 250 * time.Millisecond

// usePulse follows a session while the component is mounted. Without a session it returns an empty pulse.
func usePulse(c *state.Ctx, s kit.Session) pulse {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(pulse)) error {
		if s.ID == "" {
			<-ctx.Done()
			return nil
		}
		var mu sync.Mutex
		var next pulse
		heard := make(chan struct{}, 1)
		follower := env.Client.FollowSession(ctx, s.ID, icebath.SessionOptions{Profile: s.Profile, Events: func(e icebath.SessionEvent) {
			mu.Lock()
			told := next.take(e)
			mu.Unlock()
			if told {
				select {
				case heard <- struct{}{}:
				default:
				}
			}
		}})
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-follower.Done():
				return nil
			case <-heard:
			}
			now := follower.Transcript()
			mu.Lock()
			next.busy, next.recent = now.Busy(), latest(now.Entries())
			out := next
			mu.Unlock()
			emit(out)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(pulseEvery):
			}
		}
	}, s.ID, s.Profile).Value
}

// take records an event's effect and reports whether a view may have to reload something. An opening snapshot counts once, at its
// end, as a change to everything.
func (p *pulse) take(e icebath.SessionEvent) bool {
	at := time.Now().UnixNano()
	switch e.Event.GetEvent().(type) {
	case *agentv1.WatchResponse_SnapshotEnd:
		p.agents, p.queue, p.goal, p.todos, p.turns = at, at, at, at, at
		return true
	}
	if e.Snapshot {
		return false
	}
	switch e.Event.GetEvent().(type) {
	case *agentv1.WatchResponse_Subagent:
		p.agents = at
	case *agentv1.WatchResponse_Queue:
		p.queue = at
	case *agentv1.WatchResponse_Control:
		p.goal = at
	case *agentv1.WatchResponse_Todos:
		p.todos = at
	case *agentv1.WatchResponse_State:
		p.goal, p.turns = at, at
	case *agentv1.WatchResponse_Busy, *agentv1.WatchResponse_Turn, *agentv1.WatchResponse_TurnStarted, *agentv1.WatchResponse_Continued,
		*agentv1.WatchResponse_Rewind:
		p.agents, p.queue, p.goal, p.turns = at, at, at, at
	case *agentv1.WatchResponse_Message, *agentv1.WatchResponse_Changed:
	default:
		return false
	}
	return true
}

// latest returns the most recent stored messages from the user and the agent, newest first.
func latest(entries []icebath.Entry) []*sessionsv1.Message {
	var out []*sessionsv1.Message
	for _, e := range slices.Backward(entries) {
		m := e.Message
		if m.GetId() == 0 || m.GetRole() != sessionsv1.Role_ROLE_USER && m.GetRole() != sessionsv1.Role_ROLE_ASSISTANT || line(m.GetText()) == "" {
			continue
		}
		if out = append(out, m); len(out) == recentMost {
			break
		}
	}
	return out
}

// useOthers returns a different value whenever any of the profile's running sessions changes.
func useOthers(c *state.Ctx) any {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*[]*agentv1.LiveSession)) *icebath.Follower {
		return env.Client.FollowOngoing(ctx, func(all []*agentv1.LiveSession) { each(&all) }, icebath.FollowOptions{}).Follower
	}).Value
}

// desk is what a view remembers while another page is open on top of it: the current tab and the selected rows.
type desk struct {
	tab  *state.Store[string]
	mu   sync.Mutex
	rows map[string]*state.Store[string]
}

// newDesk returns a desk that starts on the given tab.
func newDesk(tab string) *desk {
	return &desk{tab: state.NewStore(tab), rows: map[string]*state.Store[string]{}}
}

// row returns the store for the selected row in the named table.
func (d *desk) row(name string) *state.Store[string] {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.rows[name] == nil {
		d.rows[name] = state.NewStore("")
	}
	return d.rows[name]
}

// useRow keeps a table's selection on an existing row. When the selected row disappears, the row in its place is selected.
func useRow(c *state.Ctx, store *state.Store[string], keys []string) state.Binding[string] {
	last := state.UseRef(c, 0)
	selected := state.Use(c, store.Binding())
	state.UseEffect(c, func() state.Cleanup {
		if len(keys) == 0 {
			return nil
		}
		if at := slices.Index(keys, store.Get()); at >= 0 {
			last.Current = at
		} else {
			store.Set(keys[min(last.Current, len(keys)-1)])
		}
		return nil
	}, state.On(keys, selected.Get()))
	return selected
}

// keysOf returns each item's key.
func keysOf[R any](items []R, key func(R) string) []string {
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = key(item)
	}
	return keys
}

// landing records whether the focus has moved to the content since a page with tabs opened.
type landing struct {
	done bool
}

// landings provides the surrounding page's landing to a component, or nil on a page without tabs.
var landings = state.NewContext[*landing](nil)

// focused moves the focus to the first focusable element in its child, once, when it appears. The focus stays where it is if the
// user is typing in a field or has moved to another tab with the keyboard.
var focused = component.View(func(c *state.Ctx) element.Node {
	inside := state.UseRef(c, element.FragmentHandle{})
	env, page := kit.Use(c), state.Use(c, landings)
	state.UseEffect(c, func() state.Cleanup {
		role := ""
		if p := env.Program(); p != nil {
			role = p.Read(app.ActiveElement).Role()
		}
		if role == "textbox" || role == "tab" && page != nil && page.done {
			return nil
		}
		if page != nil {
			page.done = true
		}
		inside.Current.Focus()
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, element.Children(c)...)
})

// tabsProps are the props for tabs.
type tabsProps struct {
	at  *state.Store[string] // The current tab's ID
	all []kit.Tab
}

// tabs is kit.Tabs with the current tab kept in a store, so that the same tab is open when the user returns from another page.
var tabs = component.New(func(c *state.Ctx, props tabsProps) element.Node {
	page := state.UseMemo(c, func() *landing { return &landing{} }, state.OnMount)
	panels := make([]component.Panel, len(props.all))
	for i, t := range props.all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	return element.Provide(landings, page, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Use(c, props.at.Binding()),
	}))
})
