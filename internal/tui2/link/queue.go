package link

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/state"
)

// Request is something that waits for the person, in any session. Exactly one of the fields from Approval to Device is set.
type Request struct {
	Key      string    // Names the request while it waits.
	Session  string    // The session that waits, empty for work outside a session.
	Profile  string    // The session's profile, empty for the window's.
	Deadline time.Time // When it stops waiting, zero when it waits on.

	Approval   *agentv1.Approval         // An action to allow or deny.
	Questions  *agentv1.Questions        // Questions of the agent.
	Account    *agentv1.AccountExhausted // A provider account that ran out.
	Sudo       *terminalv1.SudoAsk       // A password for sudo.
	Secret     *skillsv1.SecretAsk       // A value a skill needs.
	Code       *browserv1.CodeAsk        // A one-time code a site sent.
	Connection *mcpv1.Operation          // Servers, extensions or skills to connect.
	Device     *Device                   // An action on this computer.
}

// Device is an action a server on another computer wants to take on this one.
type Device struct {
	icebath.DeviceConsent
	id     uint64
	answer chan icebath.DeviceDecision
}

// Answer settles the action. Later answers do nothing.
func (d *Device) Answer(with icebath.DeviceDecision) {
	select {
	case d.answer <- with:
	default:
	}
}

// queue gathers everything that waits for the person. Each source replaces its own part, and the lock is held for that alone.
type queue struct {
	mu    sync.Mutex
	parts map[string][]Request // The waiting requests by source.
	last  uint64
	all   *state.Store[[]Request]
}

func newQueue() *queue {
	return &queue{parts: map[string][]Request{}, all: state.NewStore[[]Request](nil)}
}

// Waiting provides everything that waits for the person, across every session of the window's profile, what stops waiting soonest
// first.
func (l *Link) Waiting() state.Usable[[]Request] { return l.queue.all }

// set replaces what source has waiting.
func (q *queue) set(source string, waiting []Request) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(waiting) == 0 && len(q.parts[source]) == 0 {
		return
	}
	if q.parts[source] = waiting; len(waiting) == 0 {
		delete(q.parts, source)
	}
	var all []Request
	seen := map[string]bool{}
	// Two sources can tell of one request. The same one of them counts each time.
	for _, name := range slices.Sorted(maps.Keys(q.parts)) {
		for _, r := range q.parts[name] {
			if !seen[r.Key] {
				seen[r.Key] = true
				all = append(all, r)
			}
		}
	}
	slices.SortFunc(all, func(a, b Request) int {
		switch {
		case a.Deadline.IsZero() != b.Deadline.IsZero():
			if a.Deadline.IsZero() {
				return 1
			}
			return -1
		case !a.Deadline.Equal(b.Deadline):
			return a.Deadline.Compare(b.Deadline)
		}
		return cmp.Compare(a.Key, b.Key)
	})
	q.all.Set(all)
}

// follow follows the requests that reach the window outside a session's own stream.
func (q *queue) follow(l *Link) {
	l.spawn(func(ctx context.Context) { q.of(ctx, l, "") })
}

// of follows the requests of one profile, empty for the window's, until ctx ends. The server tells each window those of one profile at a
// time, and a conversation of another profile can be on screen.
func (q *queue) of(ctx context.Context, l *Link, profile string) {
	var all sync.WaitGroup
	defer all.Wait()
	ended := func(what string, err error) {
		if ctx.Err() == nil {
			l.ended(what, err)
		}
	}
	all.Go(func() {
		defer q.set("sudo/"+profile, nil)
		ended("password requests", watch(func(changed func()) *icebath.SudoFollower {
			return l.client.FollowSudo(ctx, &terminalv1.SudoAsksRequest{Profile: profile}, func(*terminalv1.SudoAsksResponse) { changed() }, icebath.FollowOptions{})
		}, func(f *icebath.SudoFollower) {
			q.set("sudo/"+profile, each(f.Pending(), func(ask *terminalv1.SudoAsk) Request {
				return Request{Key: "sudo:" + ask.GetId(), Session: ask.GetSession(), Profile: ask.GetProfile(), Sudo: ask}
			}))
		}))
	})
	all.Go(func() {
		defer q.set("secret/"+profile, nil)
		ended("skill secret requests", watch(func(changed func()) *icebath.SecretsFollower {
			return l.client.FollowSecrets(ctx, &skillsv1.SecretsRequest{Scope: &skillsv1.Scope{Profile: profile}}, func(*skillsv1.SecretsResponse) { changed() }, icebath.FollowOptions{})
		}, func(f *icebath.SecretsFollower) {
			q.set("secret/"+profile, each(f.Pending(), func(ask *skillsv1.SecretAsk) Request {
				return Request{Key: "secret:" + ask.GetId(), Session: ask.GetSession(), Profile: ask.GetProfile(),
					Deadline: millis(ask.GetExpires()), Secret: ask}
			}))
		}))
	})
	all.Go(func() { ended("connection requests", q.connections(ctx, l, profile, "")) })
}

// connections follows the requests for connections of a profile, or of one session. The server holds the agent up for an answer only where a window
// follows that very session, and goes on without asking everywhere else.
func (q *queue) connections(ctx context.Context, l *Link, profile, session string) error {
	source := "connection/" + profile + "/" + session
	defer q.set(source, nil)
	return watch(func(changed func()) *icebath.ConnectionsFollower {
		return l.client.FollowConnections(ctx, &mcpv1.WatchRequest{Profile: profile, Session: session}, func(*mcpv1.Operation, bool) { changed() }, icebath.FollowOptions{})
	}, func(f *icebath.ConnectionsFollower) {
		q.set(source, each(f.Open(), func(op *mcpv1.Operation) Request {
			r := Request{Key: "connection:" + op.GetId(), Session: op.GetSession(), Profile: profile, Connection: op}
			if op.GetDeadline() != nil {
				r.Deadline = op.GetDeadline().AsTime()
			}
			return r
		}))
	})
}

// consent waits for the person's answer to an action on this computer. It denies the action when ctx ends first.
func (q *queue) consent(ctx context.Context, ask icebath.DeviceConsent) icebath.DeviceDecision {
	q.mu.Lock()
	q.last++
	device := &Device{DeviceConsent: ask, id: q.last, answer: make(chan icebath.DeviceDecision, 1)}
	q.mu.Unlock()
	source := "device:" + strconv.FormatUint(device.id, 10)
	q.set(source, []Request{{Key: source, Session: ask.Session, Profile: ask.Profile, Device: device}})
	defer q.set(source, nil)
	select {
	case decision := <-device.answer:
		return decision
	case <-ctx.Done():
		return icebath.DeviceDeny
	}
}

// asks returns what waits in a followed session.
func asks(session, profile string, t *icebath.Transcript) []Request {
	waiting := each(t.Approvals(), func(ask *agentv1.Approval) Request {
		r := Request{Key: "approval:" + session + ":" + ask.GetId(), Session: session, Profile: profile, Approval: ask}
		if ask.GetDeadline() != nil {
			r.Deadline = ask.GetDeadline().AsTime()
		}
		return r
	})
	if q := t.Questions(); q.GetId() != "" {
		waiting = append(waiting, Request{Key: "questions:" + session + ":" + q.GetId(), Session: session, Profile: profile, Questions: q})
	}
	if out := t.Exhausted(); out != nil {
		waiting = append(waiting, Request{Key: "account:" + session, Session: session, Profile: profile, Account: out})
	}
	return waiting
}

func each[T any](items []T, to func(T) Request) []Request {
	all := make([]Request, 0, len(items))
	for _, item := range items {
		all = append(all, to(item))
	}
	return all
}

func millis(at int64) time.Time {
	if at == 0 {
		return time.Time{}
	}
	return time.UnixMilli(at)
}
