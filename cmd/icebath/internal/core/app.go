// Package core is the working state of the terminal client: the server it reaches, the session it shows, the lists it follows and the
// prompts it answers. It draws nothing. The packages that draw read its stores and call its methods.
package core

import (
	"context"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	setupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
	updatev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Phase says how far the client got toward a server.
type Phase uint8

const (
	// Connecting says the client looks for a server
	Connecting Phase = iota
	// Connected says the client reaches a server
	Connected
	// Failed says the client did not find a server and gave up
	Failed
)

// Link is where the client works: the server it reaches and the profile it uses there.
type Link struct {
	// Phase says how far the client got toward a server
	Phase Phase
	// Problem says why no server was reached, in sentences
	Problem string
	// Reach is the server the client reaches and the profile it uses
	Reach icebath.Reach
	// Epoch counts the servers the client reached and the profiles it switched to. A view reads its data again when it changes
	Epoch uint64
	// Features are what the server offers
	Features []string
	// Restarting says the client waits for the settings folder's server to come back from a restart
	Restarting bool
}

// Has reports whether the server offers feature.
func (l Link) Has(feature string) bool {
	return slices.Contains(l.Features, feature)
}

// ErrOffline says the client has not reached a server yet.
var ErrOffline = lang.Errorf("icebath is still connecting. Try again in a moment.")

// App is one terminal client window and everything it knows about the server it reaches.
type App struct {
	ctx    context.Context
	cancel context.CancelFunc
	// Folder is the client's working folder at startup, where a new session starts
	Folder string
	// Home is this computer's settings folder, empty when it cannot be found
	Home string

	client   atomic.Pointer[icebath.Client]
	presence atomic.Pointer[icebath.Presence]
	touched  atomic.Int64

	mu     sync.Mutex
	files  sync.Mutex
	shown  *following
	notes  uint64
	acts   uint64
	joined bool
	shells map[string]context.CancelFunc
	// respeak ends the running language follower so it restarts with the newly chosen language
	respeak context.CancelFunc

	texts  stagedTexts
	resize resizer
	asks   asks
	list   listing
	topics topics
	voice  talking
	shows  showing
	term   terminal

	// Link is where the client works
	Link *m.Store[Link]
	// Words is the language the window speaks, with the client's own words in it
	Words *m.Store[*lang.Language]
	// Shown is the session the window shows
	Shown *m.Store[Shown]
	// Sessions are the profile's sessions
	Sessions *m.Store[Sessions]
	// Ready says whether the next message can be answered and what a new session starts with
	Ready *m.Store[*agentv1.ChatResponse]
	// Commands are the slash commands the server offers this window
	Commands *m.Store[[]*slashv1.Command]
	// Asks are the prompts outside the shown session's transcript that wait for the user
	Asks *m.Store[[]Ask]
	// Setup is the state of first-run setup
	Setup *m.Store[*setupv1.StateResponse]
	// Offer is the icebath version an update offers, empty when none is offered
	Offer *m.Store[string]
	// Notes are the notices the client tells the user, oldest first
	Notes *m.Store[[]Note]
	// Acts are the client actions slash commands asked for, oldest first
	Acts *m.Store[[]Act]
	// Prefs are the client's own settings
	Prefs *m.Store[Prefs]
	// Voice is the state of the voice conversation
	Voice *m.Store[Voice]
	// Widgets are the widgets the server lists and those the window shows
	Widgets *m.Store[Widgets]
	// Yolo says the sessions the window starts from now on begin with approvals off
	Yolo *m.Store[bool]
}

// New returns a window that connects in the background until ctx ends.
func New(ctx context.Context) *App {
	ctx, cancel := context.WithCancel(ctx)
	folder, _ := os.Getwd()
	home, _ := icebath.Home()
	a := &App{
		ctx:      ctx,
		cancel:   cancel,
		Folder:   folder,
		Home:     home,
		Link:     m.NewStore(Link{}),
		Words:    m.NewStore(lang.English()),
		Shown:    m.NewStore(Shown{}),
		Sessions: m.NewStore(Sessions{}),
		Ready:    m.NewStore[*agentv1.ChatResponse](nil),
		Commands: m.NewStore[[]*slashv1.Command](nil),
		Asks:     m.NewStore[[]Ask](nil),
		Setup:    m.NewStore[*setupv1.StateResponse](nil),
		Offer:    m.NewStore(""),
		Notes:    m.NewStore[[]Note](nil),
		Acts:     m.NewStore[[]Act](nil),
		Prefs:    m.NewStore(loadPrefs(home)),
		Voice:    m.NewStore(Voice{}),
		Widgets:  m.NewStore(Widgets{}),
		Yolo:     m.NewStore(false),
	}
	a.list.woke = make(chan struct{}, 1)
	a.touched.Store(time.Now().UnixNano())
	go a.connect()
	return a
}

// Close leaves the window's sessions, ends every stream and closes the connection.
func (a *App) Close() {
	a.depart()
	a.cancel()
	a.mu.Lock()
	shown := a.shown
	a.shown = nil
	a.mu.Unlock()
	if shown != nil {
		shown.stop()
	}
	a.stopVoice()
	a.closeWidgets()
	a.resize.stop()
	if c := a.client.Swap(nil); c != nil {
		_ = c.Close()
	}
}

// Context returns the context that ends when the window closes.
func (a *App) Context() context.Context {
	return a.ctx
}

// Client returns the client, nil while the window still connects.
func (a *App) Client() *icebath.Client {
	return a.client.Load()
}

// Conn is the connection every generated service client takes.
type Conn = *connect.Client

// Conn returns the window's connection, or ErrOffline while the window still connects.
func (a *App) Conn() (Conn, error) {
	c := a.client.Load()
	if c == nil {
		return nil, ErrOffline
	}
	return c.Conn(), nil
}

// Profile returns the profile the window works in.
func (a *App) Profile() string {
	return a.Link.Get().Reach.Profile
}

// connect reaches a server by the join rule and starts everything the window follows.
func (a *App) connect() {
	c, err := icebath.Connect(a.ctx, icebath.ConnectOptions{
		Client: icebath.ClientOptions{
			Label:      icebath.Label{Name: "icebath", Kind: icebath.KindTUI},
			Answers:    true,
			Features:   []string{icebath.FeatureOpen, icebath.FeatureWidgets},
			Events:     a.event,
			Restarting: a.restarting,
			Own:        a.own(),
			Device:     &icebath.DeviceOptions{Consent: a.consent},
		},
		Server:       icebath.ServerOptions{Events: a.served, Locales: locales},
		StartService: true,
	})
	if err != nil {
		if a.ctx.Err() == nil {
			a.Link.Set(Link{Phase: Failed, Problem: Said(err)})
		}
		return
	}
	if a.ctx.Err() != nil {
		_ = c.Close()
		return
	}
	a.client.Store(c)
	a.presence.Store(c.Presence(a.ctx, nil))
	a.reached(c.Reach(), nil, false)
	a.follow(c)
}

// reached records the active server and profile, incrementing Epoch when the destination changes or bump is true.
func (a *App) reached(reach icebath.Reach, hello *icebath.Hello, bump bool) {
	a.Link.Update(func(l Link) Link {
		moved := l.Phase != Connected || l.Reach.Server != reach.Server || l.Reach.Profile != reach.Profile || l.Reach.Local != reach.Local
		l.Phase, l.Problem, l.Reach, l.Restarting = Connected, "", reach, false
		if hello != nil {
			l.Features = hello.Features
		}
		if moved || bump {
			l.Epoch++
		}
		return l
	})
}

// event handles connection lifecycle events from the client.
func (a *App) event(ev icebath.Event) {
	switch ev.Kind {
	case icebath.EventJoined:
		a.mu.Lock()
		again := a.joined
		a.joined = true
		a.mu.Unlock()
		a.reached(ev.Reach, ev.Hello, again)
		if again {
			go a.rejoined()
		}
	case icebath.EventFell, icebath.EventAnswers:
		a.Link.Update(func(l Link) Link {
			l.Reach = ev.Reach
			return l
		})
		if ev.Text != "" {
			a.Notify(Note{Tone: ToneInfo, Title: a.Words.Get().T("Connection"), Text: ev.Text, Key: "reach"})
		}
	case icebath.EventProfile:
		a.reached(ev.Reach, nil, false)
		if ev.Text != "" {
			a.Notify(Note{Tone: ToneWarn, Title: a.Words.Get().T("Profile"), Text: ev.Text, Key: "profile"})
		}
		go a.refresh()
	case icebath.EventRestarting:
		a.restarting()
	case icebath.EventHostLeft:
		a.Link.Update(func(l Link) Link {
			l.Restarting = true
			return l
		})
	case icebath.EventNotice, icebath.EventRefused:
		text := ev.Text
		if text == "" && ev.Err != nil {
			text = Said(ev.Err)
		}
		if text != "" {
			a.Notify(Note{Tone: ToneWarn, Title: a.Words.Get().T("Server"), Text: text})
		}
	}
}

// served handles lifecycle events from an embedded server running in this process.
func (a *App) served(ev icebath.Event) {
	switch ev.Kind {
	case icebath.EventNotice:
		if ev.Text != "" {
			a.Notify(Note{Tone: ToneWarn, Title: a.Words.Get().T("Server"), Text: ev.Text})
		}
	case icebath.EventStopped:
		if ev.Err != nil && !ev.Restart {
			a.Notify(Note{Tone: ToneError, Title: a.Words.Get().T("Server"), Text: Said(ev.Err)})
		}
	}
}

// restarting marks the wait for the settings folder's server to come back.
func (a *App) restarting() {
	a.Link.Update(func(l Link) Link {
		l.Restarting = true
		return l
	})
}

// rejoined catches the window up on a server the client just reached: it says hello with its cursors in the shown session and reads
// again what no stream brings.
func (a *App) rejoined() {
	c := a.client.Load()
	if c == nil {
		return
	}
	var follower *icebath.SessionFollower
	a.mu.Lock()
	if a.shown != nil {
		follower = a.shown.follower
	}
	a.mu.Unlock()
	var cursors icebath.Cursors
	if follower != nil {
		cursors = icebath.CursorsOf(follower)
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	if hello, err := c.Hello(ctx, cursors); err == nil {
		a.reached(c.Reach(), hello, false)
	}
	a.refresh()
}

// follow starts every stream the window keeps for as long as it lives. Each follower moves with the client to another server and to
// another profile on its own.
func (a *App) follow(c *icebath.Client) {
	c.FollowChanges(a.ctx, &agentv1.ChangesRequest{}, func(change *agentv1.Change) {
		if profile := change.GetProfile(); profile != "" && profile != a.Profile() {
			return
		}
		switch topic := change.GetTopic(); topic {
		case "":
			go a.refresh()
			a.signal("")
		case "readiness":
			go a.readReady()
			a.signal(topic)
		case "skills", "extensions", "projects":
			go a.readCommands()
			a.signal(topic)
		default:
			a.signal(topic)
		}
	}, icebath.FollowOptions{})
	c.FollowSessions(a.ctx, func(*sessionsv1.WatchResponse) { a.list.wake() }, icebath.FollowOptions{})
	c.FollowOngoing(a.ctx, func(live []*agentv1.LiveSession) { a.setLive(live) }, icebath.FollowOptions{})
	c.FollowSetup(a.ctx, &setupv1.WatchRequest{}, func(state *setupv1.StateResponse) { a.Setup.Set(state) }, icebath.FollowOptions{})
	updates := c.FollowUpdates(a.ctx, &updatev1.WatchRequest{}, func(n icebath.UpdateNotice) {
		switch n.Kind {
		case icebath.UpdateOffered:
			a.Offer.Set(n.Version)
		default:
			if n.Text != "" {
				tone := ToneInfo
				switch n.Kind {
				case icebath.UpdateFailed:
					tone = ToneError
				case icebath.UpdateDone, icebath.UpdateCompleted:
					tone = ToneGood
				}
				a.Notify(Note{Tone: tone, Title: a.Words.Get().As("noun", "Update"), Text: n.Text, Key: "update"})
			}
		}
	}, nil, icebath.FollowOptions{})
	go func() {
		for {
			changed := updates.Standing()
			if offer, ok := updates.Offered(); ok {
				a.Offer.Set(offer.Version)
			} else {
				a.Offer.Set("")
			}
			select {
			case <-a.ctx.Done():
				return
			case <-updates.Done():
				return
			case <-changed:
			}
		}
	}()
	a.followAsks(c)
	a.followWidgets(c)
	go a.syncChecks(c)
	go a.speak(c)
	go a.list.run(a)
	go a.idle()
	a.refresh()
	a.resume()
}

// refresh reads again what no stream brings: whether the agent can answer and the slash commands.
func (a *App) refresh() {
	go a.readReady()
	go a.readCommands()
	a.list.wake()
}

// readReady asks whether the next message can be answered, for the shown session or for a new one.
func (a *App) readReady() {
	conn, err := a.Conn()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	epoch := a.Link.Get().Epoch
	answer, err := agentv1connect.NewAgentServiceClient(conn).Chat(ctx, &agentv1.ChatRequest{SessionId: a.Shown.Get().ID})
	if err != nil || a.Link.Get().Epoch != epoch {
		return
	}
	a.Ready.Set(answer)
}

// Touch records that the user gave input just now.
func (a *App) Touch() {
	a.touched.Store(time.Now().UnixNano())
}

// idle reports the window's activity while it lives: the session it shows and how long ago the user gave input.
func (a *App) idle() {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		a.report(false)
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// report sends the window's activity report.
func (a *App) report(away bool) {
	p := a.presence.Load()
	if p == nil {
		return
	}
	activity := icebath.Activity{Idle: time.Since(time.Unix(0, a.touched.Load())), Basis: icebath.BasisWindow, Away: away}
	if id := a.Shown.Get().ID; id != "" {
		activity.Sessions = []string{id}
	}
	p.Report(activity)
}
