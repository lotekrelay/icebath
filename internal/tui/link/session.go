package link

import (
	"context"
	"slices"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/matrix/state"
)

// Talk is a followed session: its transcript, which the SDK keeps in step with the server, the session it follows now, which a
// compaction or a renewal changes, and a count that grows with every change to it.
type Talk struct {
	*icebath.Transcript
	Session string
	Rev     uint64
}

// Session follows a session while the component is on screen, and tells the server that the window shows it. Components that follow the
// same session share one stream. An empty id follows nothing and stays Loading.
func Session(c *state.Ctx, profile, id string) Data[Talk] {
	l := state.Use(c, Current)
	here := state.Use(c, l.Server())
	source := state.UseMemo(c, func() *state.Store[feed[Talk]] { return state.NewStore(feed[Talk]{}) }, state.On(here.key(), profile, id))
	state.UseEffect(c, func() state.Cleanup {
		if id == "" {
			return nil
		}
		h := l.sessions.hold(profile, id, "screen")
		copied := func() { source.Set(h.store.Get()) }
		stop := h.store.Subscribe(copied)
		copied()
		l.presence.show(id, true)
		return func() {
			stop()
			l.presence.show(id, false)
			l.sessions.release(h, "screen")
		}
	}, state.On(here.key(), profile, id))
	got := state.Use(c, source)
	return useKnown(c, Data[Talk]{value: got.value, has: got.has, phase: got.phase, err: got.err}, here, []any{profile, id})
}

// sessions are the sessions the window follows: those on screen, and those that wait for the person.
type sessions struct {
	link *Link

	mu    sync.Mutex
	held  map[string]*held
	asks  map[string]*scope             // The profiles other than the window's whose requests the window follows.
	codes map[string]context.CancelFunc // The sessions the window takes one-time codes for.
	links map[string]context.CancelFunc // The sessions the window answers requests for connections of.
}

// scope is a profile whose requests are followed for as long as a session of it is held.
type scope struct {
	holds int
	stop  context.CancelFunc
}

// held is one followed session, shared by everything that holds it.
type held struct {
	profile, id string
	holds       map[string]int // How often each reason holds it.
	stop        context.CancelFunc
	asks        bool // Its profile is one of sessions.asks.
	store       *state.Store[feed[Talk]]
}

// hold follows a session for a reason until release gives that reason back.
func (s *sessions) hold(profile, id, why string) *held {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := profile + "/" + id
	if h := s.held[name]; h != nil {
		h.holds[why]++
		return h
	}
	ctx, stop := context.WithCancel(s.link.life)
	h := &held{profile: profile, id: id, holds: map[string]int{why: 1}, stop: stop, store: state.NewStore(feed[Talk]{})}
	s.held[name] = h
	if h.asks = profile != "" && profile != s.link.Here().Profile; h.asks {
		s.ask(profile)
	}
	s.link.spawn(func(context.Context) { s.run(ctx, h) })
	return h
}

// release gives a reason to follow a session back, and ends the follow with the last one. It never waits for the follower.
func (s *sessions) release(h *held, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h.holds[why]--; h.holds[why] <= 0 {
		delete(h.holds, why)
	}
	if name := h.profile + "/" + h.id; len(h.holds) == 0 && s.held[name] == h {
		delete(s.held, name)
		h.stop()
		if h.asks {
			if of := s.asks[h.profile]; of.holds > 1 {
				of.holds--
			} else {
				delete(s.asks, h.profile)
				of.stop()
			}
		}
	}
}

// ask follows the requests of another profile for one more session. The caller holds mu.
func (s *sessions) ask(profile string) {
	if of := s.asks[profile]; of != nil {
		of.holds++
		return
	}
	ctx, stop := context.WithCancel(s.link.life)
	if s.asks == nil {
		s.asks = map[string]*scope{}
	}
	s.asks[profile] = &scope{holds: 1, stop: stop}
	s.link.spawn(func(context.Context) { s.link.queue.of(ctx, s.link, profile) })
}

// run follows a session until nothing holds it.
func (s *sessions) run(ctx context.Context, h *held) {
	source := "session:" + h.profile + "/" + h.id
	defer s.link.queue.set(source, nil)
	var rev uint64
	tell := func(change func(*feed[Talk])) {
		h.store.Update(func(f feed[Talk]) feed[Talk] { change(&f); return f })
	}
	err := watch(func(changed func()) *icebath.SessionFollower {
		return s.link.client.FollowSession(ctx, h.id, icebath.SessionOptions{Profile: h.profile,
			Events: func(icebath.SessionEvent) { changed() },
			Follow: icebath.FollowOptions{Events: func(e icebath.FollowEvent) {
				switch e.Kind {
				case icebath.FollowBroke:
					tell(func(f *feed[Talk]) { f.phase, f.err = Broken, broke(e.Err) })
				case icebath.FollowResumed:
					changed()
				}
			}}})
	}, func(w *icebath.SessionFollower) {
		rev++
		t := w.Transcript()
		tell(func(f *feed[Talk]) {
			f.value = Talk{t, w.Session(), rev}
			if t.Settled() {
				f.has, f.phase, f.err = true, Ready, nil
			}
		})
		s.link.queue.set(source, asks(h.id, h.profile, t))
	})
	if ctx.Err() == nil {
		tell(func(f *feed[Talk]) { f.phase, f.err = Ended, err })
	}
}

// waitsOn are the values of LiveSession.waiting_on that a session's own stream tells more about.
var waitsOn = []string{"approval", "questions", "account"}

// attend answers requests for connections of every session the window holds, wherever the person is. It follows the sessions that wait for the person and lets go of those that no longer do. It takes one-time codes for a session
// unless another window shows it, since the codes a site sent go to one window alone.
func (s *sessions) attend(live []*agentv1.LiveSession) {
	const why = "waiting"
	waiting, codes, links := map[string]bool{}, map[string]string{}, map[string]string{}
	for _, session := range live {
		name := session.GetProfile() + "/" + session.GetSessionId()
		if session.GetWaiting() && slices.Contains(waitsOn, session.GetWaitingOn()) {
			waiting[name] = true
			s.mu.Lock()
			h := s.held[name]
			follows := h != nil && h.holds[why] > 0
			s.mu.Unlock()
			if !follows {
				s.hold(session.GetProfile(), session.GetSessionId(), why)
			}
		}
		if session.GetWatchers() == 0 || session.GetMine() || session.GetTouched() {
			codes[session.GetSessionId()] = session.GetProfile()
		}
		if session.GetMine() {
			links[session.GetSessionId()] = session.GetProfile()
		}
	}
	s.mu.Lock()
	var done []*held
	for name, h := range s.held {
		if h.holds[why] > 0 && !waiting[name] {
			done = append(done, h)
		}
	}
	s.codes = s.keep(s.codes, codes, s.follow)
	s.links = s.keep(s.links, links, func(ctx context.Context, profile, id string) { _ = s.link.queue.connections(ctx, s.link, profile, id) })
	s.mu.Unlock()
	for _, h := range done {
		s.release(h, why)
	}
}

// keep has run going for each session of wanted, a profile by ID, and ends it for every other. It returns what goes on. The caller holds mu.
func (s *sessions) keep(going map[string]context.CancelFunc, wanted map[string]string, run func(ctx context.Context, profile, id string)) map[string]context.CancelFunc {
	if going == nil {
		going = map[string]context.CancelFunc{}
	}
	for id, stop := range going {
		if _, stays := wanted[id]; !stays {
			stop()
			delete(going, id)
		}
	}
	for id, profile := range wanted {
		if going[id] == nil {
			ctx, stop := context.WithCancel(s.link.life)
			going[id] = stop
			s.link.spawn(func(context.Context) { run(ctx, profile, id) })
		}
	}
	return going
}

// follow takes the one-time codes the browser of a session asks for.
func (s *sessions) follow(ctx context.Context, profile, id string) {
	source := "code:" + id
	defer s.link.queue.set(source, nil)
	// A session that ends takes its requests along, so how the follow ended is nothing to tell.
	_ = watch(func(changed func()) *icebath.CodesFollower {
		return s.link.client.FollowCodes(ctx, &browserv1.CodesRequest{Session: id, Profile: profile},
			func(*browserv1.CodeAsk) { changed() }, icebath.FollowOptions{})
	}, func(f *icebath.CodesFollower) {
		s.link.queue.set(source, each(f.Pending(), func(ask *browserv1.CodeAsk) Request {
			r := Request{Key: "code:" + ask.GetId(), Session: ask.GetSession(), Profile: ask.GetProfile(), Code: ask}
			if at := ask.GetDeadline(); at > 0 {
				r.Deadline = time.UnixMilli(int64(at * 1000))
			}
			return r
		}))
	})
}

// shown returns the sessions a screen holds.
func (s *sessions) shown() []*held {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []*held
	for _, h := range s.held {
		if h.holds["screen"] > 0 {
			all = append(all, h)
		}
	}
	return all
}
