// Package link connects the terminal client to an icebath server and gives screens four ways to use it, so a screen never touches a
// goroutine, a timeout or a stream:
//
//   - [Live] and [LiveOf] follow something the server streams and hand it over as reactive state.
//   - [Load] reads something once and reads it again when the server, the profile, the language or its keys change.
//   - [Do] makes a change and reports the outcome in the server's own words.
//   - [Task] runs long work to its end, with progress and a way to stop it.
//
// [Session] follows a session. Its [Talk] names the session it follows now, which a compaction or a renewal changes.
//
// Everything a screen reads is a [Data], which says whether it is loading, ready, broken or ended. Everything a screen does ends in an
// [Outcome]. A screen makes its calls through the generated clients at the place of use:
//
//	pausev1connect.NewPauseServiceClient(conn).Pause(ctx, req)
//
// A [Link] is the window's one connection. Components find it with state.Use(c, link.Current).
package link

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1/statusv1connect"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
)

// Conn is the connection calls go through. It stays the same while the client moves between servers.
type Conn = *connect.Client

// Current provides the window's link to every component below the root window.
var Current = state.NewContext[*Link](nil)

// drawn provides the server of the drawing. The client moves on a goroutine of its own, so a component that read the store twice could get
// the old profile from one read and the new one from the other, and what it then reads for the old profile would stay under the new one.
// The root reads the store once and hands the answer down, so everything in a drawing agrees.
var drawn = state.NewContext[*Server](nil)

// here reads drawn. Without a root there is no answer, and an empty one would pass for a server.
var here = state.Select(drawn, func(s *Server) Server {
	if s == nil {
		panic("link: a component asks where the window works outside link.Provide")
	}
	return *s
})

type provideProps struct {
	link *Link
	body element.Node
}

// Provide gives a link, and where it works, to everything in body.
func Provide(l *Link, body element.Node) element.Node {
	return element.Provide(Current, l, provide(provideProps{l, body}))
}

var provide = component.New(func(c *state.Ctx, p provideProps) element.Node {
	now := state.Use(c, p.link.server)
	state.UseLayoutEffect(c, func() state.Cleanup { p.link.shown.Store(&now); return nil }, state.OnCommit)
	return element.Provide(drawn, &now, p.body)
})

// Server says where the window works. Whatever a screen reads belongs to one Server, and reads start over when it changes.
type Server struct {
	Join      int           // Counts every join, move and change of profile.
	Reach     icebath.Reach // Where the client reaches the server.
	Profile   string        // The profile the window works in.
	Language  string        // The language the server answers in.
	Connected bool          // False while the server does not answer or the client moves.
	Trouble   string        // Why the server is not connected, in a sentence.
	Version   string        // The server's release version, empty for a development build.
	Features  []string      // What the server offers, as its hello said.
}

// Remote reports whether the server runs outside this computer's settings folder.
func (s Server) Remote() bool { return s.Reach.Server != "" && !s.Reach.Local }

// Place names where the window works: a server and a profile of it. It stays the same while a server restarts, a connection breaks and comes back or
// the language changes. What a page holds of its own, such as the row chosen in it or a question that is open, belongs to one place.
func (s Server) Place() string {
	if s.Remote() {
		return s.Reach.Server + "\x00" + s.Profile
	}
	return "\x00" + s.Profile
}

// Name is a short name for the server: "local", or the host of a server the profile saved.
func (s Server) Name() string {
	if !s.Remote() {
		return "local"
	}
	name := s.Reach.Server
	if _, rest, found := strings.Cut(name, "://"); found {
		name = rest
	}
	name, _, _ = strings.Cut(name, "/")
	return name
}

// key identifies what reads depend on.
type key struct {
	Join              int
	Profile, Language string
}

func (s Server) key() key { return key{s.Join, s.Profile, s.Language} }

// Options say how a [Link] connects.
type Options struct {
	Connect func(ctx context.Context, client icebath.ClientOptions) (*icebath.Client, error) // Opens the client with the window's options.
	Version string                                                                           // The client's own release version, empty for a development build.
	File    string                                                                           // The file that keeps the client's own settings.
	Browser func(ctx context.Context, address string) error                                  // Opens a web address in the browser of the person at this computer ([ThisBrowser]).
}

// Link is the window's connection to a server, with the state every screen shares.
type Link struct {
	client  *icebath.Client
	version string
	kept    *file
	browser func(ctx context.Context, address string) error

	life context.Context
	stop context.CancelFunc
	work sync.WaitGroup
	gate sync.Mutex // Held while work starts, so none starts once Close waits.

	server  *state.Store[Server]
	shown   atomic.Pointer[Server] // The server of the drawing on screen, nil before the first.
	words   *state.Store[*lang.Language]
	pause   *state.Store[*pausev1.GetResponse]
	update  *state.Store[icebath.UpdateNotice]
	ongoing *state.Store[[]*agentv1.LiveSession]
	topics  *state.Store[map[string]uint64]
	display *state.Store[app.Capabilities]
	voice   *voice

	queue    *queue
	desk     *desk
	sessions *sessions
	presence *presence
	joined   chan struct{} // Closed once the first join was heard.
	ready    chan struct{} // Closed once client is set, which the client's first events may come before.
	first    sync.Once
}

// Open connects the window and starts following what every screen shares. ctx bounds the connect only. The link lives until Close.
func Open(ctx context.Context, opts Options) (*Link, error) {
	l := &Link{
		version: opts.Version,
		kept:    openFile(opts.File),
		browser: opts.Browser,
		server:  state.NewStore(Server{}),
		words:   state.NewStore(lang.English()),
		pause:   state.NewStore[*pausev1.GetResponse](nil),
		update:  state.NewStore(icebath.UpdateNotice{}),
		ongoing: state.NewStore[[]*agentv1.LiveSession](nil),
		topics:  state.NewStore(map[string]uint64{}),
		display: state.NewStore(app.Capabilities{}),
		queue:   newQueue(),
		desk:    newDesk(),
		joined:  make(chan struct{}),
		ready:   make(chan struct{}),
	}
	l.life, l.stop = context.WithCancel(context.Background())
	l.sessions, l.voice = &sessions{link: l, held: map[string]*held{}}, &voice{link: l, store: state.NewStore(Voice{})}
	client, err := opts.Connect(ctx, icebath.ClientOptions{
		Label:    icebath.Label{Name: "icebath", Kind: icebath.KindTUI, Version: opts.Version},
		Answers:  true,
		Features: []string{icebath.FeatureOpen, icebath.FeatureWidgets},
		Own:      l.own(),
		Device:   &icebath.DeviceOptions{Consent: l.queue.consent},
		Events:   l.heard,
	})
	if err != nil {
		l.stop()
		return nil, err
	}
	l.client = client
	close(l.ready)
	select {
	case <-l.joined:
	case <-ctx.Done():
		l.stop()
		return nil, errors.Join(context.Cause(ctx), client.Close())
	}
	l.presence = newPresence(l)
	l.follow()
	return l, nil
}

// Close leaves the server: it tells the server the person is gone, lets go of the window's sessions, and ends every stream and call.
func (l *Link) Close() error {
	l.voice.end()
	l.leave()
	l.gate.Lock()
	l.stop()
	l.gate.Unlock()
	err := l.client.Close()
	l.work.Wait()
	return err
}

// spawn runs work until it returns. Close waits for it.
func (l *Link) spawn(work func(ctx context.Context)) {
	l.gate.Lock()
	defer l.gate.Unlock()
	if l.life.Err() == nil {
		l.work.Go(func() { work(l.life) })
	}
}

// Client returns the SDK client for an event handler that needs one of its settings, such as DeviceMode. Calls belong in [Load], [Do],
// [Live] and [Task].
func (l *Link) Client() *icebath.Client { return l.client }

// Server provides where the window works. It is the same for everything in one drawing, whenever the window moves. A component outside
// [Provide] panics.
func (l *Link) Server() state.Usable[Server] { return here }

// Here returns where the window works now, which can be ahead of what is on screen. A call an action makes works where the person saw it,
// which [Link.At] tells.
func (l *Link) Here() Server { return l.server.Get() }

// Version returns the client's own release version, empty for a development build.
func (l *Link) Version() string { return l.version }

// Pause provides the emergency stops as they affect the window's profile, nil until the server said.
func (l *Link) Pause() state.Usable[*pausev1.GetResponse] { return l.pause }

// Update provides the newer version the server offers, with an empty Version while it offers none.
func (l *Link) Update() state.Usable[icebath.UpdateNotice] { return l.update }

// Ongoing provides the sessions the server runs for the window's profile.
func (l *Link) Ongoing() state.Usable[[]*agentv1.LiveSession] { return l.ongoing }

// Words returns the window's language, which formats numbers, sizes, durations and times in it.
func Words(c *state.Ctx) *lang.Language {
	l := state.Use(c, Current)
	if l == nil {
		return lang.English()
	}
	return state.Use(c, l.words)
}

// SetDisplay tells the link what the terminal can do, which the client's own checks report.
func (l *Link) SetDisplay(can app.Capabilities) { l.display.Set(can) }

// Switch moves the window to a profile. It fails with a sentence that says what holds the switch when work on this server would be cut
// off.
func (l *Link) Switch(ctx context.Context, profile string) error {
	here := l.Here()
	// A window on a saved server switches among the profiles of that server, which this computer's folder may not have.
	if here.Remote() && !l.client.NeedsReconnect(profile) {
		l.client.Use(profile)
		l.moved(profile)
		return nil
	}
	return l.client.Switch(ctx, profile)
}

// Return goes back to the server the profile saved, once it answers again.
func (l *Link) Return(ctx context.Context) error {
	var open []icebath.Open
	for _, s := range l.sessions.shown() {
		open = append(open, icebath.Open{Profile: s.profile, ID: s.id})
	}
	return l.client.Move(ctx, open)
}

// moved records that the window works in another profile on the same server.
func (l *Link) moved(profile string) {
	l.server.Update(func(s Server) Server {
		s.Join++
		s.Profile, s.Reach.Profile = profile, profile
		return s
	})
}

// heard takes each event of the client, in order.
func (l *Link) heard(e icebath.Event) {
	switch e.Kind {
	case icebath.EventJoined:
		l.server.Update(func(s Server) Server {
			s.Join++
			s.Reach, s.Profile = e.Reach, e.Reach.Profile
			s.Connected, s.Trouble, s.Version = true, "", ""
			if e.Hello != nil {
				s.Features = e.Hello.Features
			}
			return s
		})
		l.first.Do(func() { close(l.joined) })
		l.spawn(l.readVersion)
	case icebath.EventHostLeft:
		l.lost(e.Text)
	case icebath.EventProfile:
		l.moved(e.Profile)
		l.Tell(Notice{Tone: Note, Title: "Profile changed", Body: e.Text})
	case icebath.EventFell:
		l.reached(e.Reach)
		l.Tell(Notice{ID: "server", Tone: Warned, Title: "Using another server", Body: e.Text})
	case icebath.EventAnswers:
		l.reached(e.Reach)
		l.Tell(Notice{ID: "server", Tone: Note, Title: "The saved server answers again", Body: e.Text,
			Label: "Go back to it", Run: func() {
				l.spawn(func(ctx context.Context) { l.report("Go back to the saved server", l.Return(ctx)) })
			}})
	case icebath.EventRestarting:
		l.Tell(Notice{ID: "server", Tone: Note, Title: "Waiting for the server", Body: e.Text})
	case icebath.EventRefused:
		l.Tell(Notice{ID: "server", Tone: Broke, Title: "The server refused this window", Body: e.Text})
	case icebath.EventNotice:
		l.Tell(Notice{ID: "server-notice", Tone: Warned, Title: "Notice from the server", Body: e.Text})
	}
}

// reached records where the client reaches a server without starting reads over.
func (l *Link) reached(at icebath.Reach) {
	l.server.Update(func(s Server) Server { s.Reach = at; return s })
}

// lost records that the server does not answer.
func (l *Link) lost(why string) {
	l.server.Update(func(s Server) Server { s.Connected, s.Trouble = false, why; return s })
}

// back records that the server answers.
func (l *Link) back() {
	if !l.Here().Connected {
		l.server.Update(func(s Server) Server { s.Connected, s.Trouble = true, ""; return s })
	}
}

// readVersion asks the server for its release version. A server that does not say keeps the version empty.
func (l *Link) readVersion(ctx context.Context) {
	select {
	case <-l.ready:
	case <-ctx.Done():
		return
	}
	join := l.Here().Join
	health, err := statusv1connect.NewStatusServiceClient(l.client.Conn()).Health(ctx, &statusv1.HealthRequest{Public: true})
	if err != nil {
		return
	}
	l.server.Update(func(s Server) Server {
		if s.Join == join {
			if s.Version = health.GetVersion(); s.Version == "dev" {
				s.Version = ""
			}
		}
		return s
	})
}

// follow starts the streams every screen shares. Each follower opens again by itself after a break, a move or a change of profile.
func (l *Link) follow() {
	w, ctx := l.client, l.life
	pulse := icebath.FollowOptions{Events: func(e icebath.FollowEvent) {
		switch e.Kind {
		case icebath.FollowOpened, icebath.FollowResumed:
			l.back()
		case icebath.FollowBroke:
			if e.Err != nil {
				l.lost(sentence(e.Err))
			}
		}
	}}
	l.keep(w.FollowOngoing(ctx, func(live []*agentv1.LiveSession) {
		l.ongoing.Set(live)
		l.sessions.attend(live)
	}, pulse).Follower, "running sessions")
	l.keep(w.FollowPause(ctx, nil, l.pause.Set, icebath.FollowOptions{}).Follower, "emergency stops")
	l.keep(w.FollowChanges(ctx, &agentv1.ChangesRequest{}, func(change *agentv1.Change) { l.changed(change.GetTopic()) },
		icebath.FollowOptions{}), "changes")
	l.keep(w.FollowSessions(ctx, func(*sessionsv1.WatchResponse) { l.changed(TopicSessions) }, icebath.FollowOptions{}), "stored sessions")
	l.spawn(func(ctx context.Context) { l.followUpdates(ctx) })
	l.spawn(func(ctx context.Context) {
		err := w.FollowLanguage(ctx, icebath.Speaking{Spoken: func(picked icebath.Picked, words *lang.Language) {
			l.words.Set(words)
			l.server.Update(func(s Server) Server { s.Language = picked.ID; return s })
		}})
		l.ended("language", err)
	})
	l.queue.follow(l)
}

// followUpdates keeps the version the server offers.
func (l *Link) followUpdates(ctx context.Context) {
	follow := l.client.FollowUpdates(ctx, &updatev1.WatchRequest{}, func(n icebath.UpdateNotice) {
		if n.Kind != icebath.UpdateOffered && n.Text != "" {
			l.Tell(Notice{ID: "update", Tone: Note, Title: "icebath update", Body: n.Text})
		}
	}, nil, icebath.FollowOptions{})
	for {
		standing := follow.Standing()
		offered, _ := follow.Offered()
		l.update.Set(offered)
		select {
		case <-standing:
		case <-follow.Done():
			l.ended("updates", follow.Err())
			return
		}
	}
}

// keep waits for a shared follower and says so when it ended for good while the window still runs.
func (l *Link) keep(f *icebath.Follower, what string) {
	l.spawn(func(context.Context) { l.ended(what, f.Wait()) })
}

// ended tells the person that a shared stream stopped for good, since what it feeds no longer changes.
func (l *Link) ended(what string, err error) {
	if err == nil || l.life.Err() != nil || errors.Is(err, icebath.ErrClosed) || connect.CodeOf(err) == connect.CodeUnimplemented {
		return
	}
	l.Tell(Notice{Tone: Broke, Title: "This window stopped following " + what, Body: sentence(err)})
}

// TopicSessions is the topic of the stored sessions, beside the topics AgentService.Changes names, such as "skills" and "cron".
const TopicSessions = "sessions"

// changed counts a change of topic. An empty topic says that anything may have changed.
func (l *Link) changed(topic string) {
	l.topics.Update(func(all map[string]uint64) map[string]uint64 {
		next := make(map[string]uint64, len(all)+1)
		for name, n := range all {
			next[name] = n
		}
		next[topic]++
		return next
	})
}

// leaveWait bounds the calls that say goodbye, so a server that is gone never holds the terminal.
const leaveWait = 2 * time.Second
