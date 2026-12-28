// Package tui is icebath's terminal client. It joins a server, shows the conversation with the agent, and provides a view for each
// part of the server.
package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/views"
)

// Theme is the client's look: a deep blue background with an ice blue accent. The terminal decides whether it is dark or light.
var Theme = style.Seed{Background: 0x0B0F14, Primary: 0x6CC6F5, Secondary: 0x8FA3B8}

// program is the state for a running client.
type program struct {
	ctx    context.Context
	folder string

	asks  *chat.Asks
	stage *state.Store[stage]  // Connection progress
	lang  *state.Store[string] // The window's language ID
	input atomic.Int64         // Time of the last user input, in nanoseconds
	last  atomic.Int64         // Time of the last Ctrl+C that had nothing to stop, in nanoseconds
	told  []icebath.Event      // Events that arrived before the window could show them
	mu    sync.Mutex
	env   *kit.Env
	ctrl  *chat.Controller
	root  *app.Root
	// unspeak stops the running language follower.
	unspeak context.CancelFunc
}

// stage is the progress of joining a server.
type stage struct {
	env    *kit.Env
	ctrl   *chat.Controller
	failed error
}

// Run runs the client in the process's terminal until the user quits or ctx ends. It joins the settings folder's server, or starts
// a server in this process, and shows the chat.
func Run(ctx context.Context) error {
	folder, err := os.Getwd()
	if err != nil {
		folder, _ = os.UserHomeDir()
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	p := &program{
		ctx: ctx, folder: folder, asks: chat.NewAsks(),
		stage: state.NewStore(stage{}), lang: state.NewStore("en"),
	}
	p.input.Store(time.Now().UnixNano())
	root, err := app.CreateRoot(&app.Options{
		WindowProps: app.WindowProps{Title: "icebath"},
		Theme:       Theme,
		Filter:      p.filter,
	})
	if err != nil {
		return err
	}
	p.root = root
	root.Render(top(p))
	joined := make(chan *icebath.Client, 1)
	go func() {
		client, err := p.join(ctx)
		if err != nil {
			p.stage.Set(stage{failed: err})
			joined <- nil
			return
		}
		joined <- client
	}()
	err = root.Run(ctx)
	// The server hears that the window is gone while the client can still reach it, and then the client disconnects.
	leave := func(client *icebath.Client) {
		if client == nil {
			return
		}
		if p.ctrl != nil && ctx.Err() == nil {
			bye, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			for _, line := range p.ctrl.Depart(bye) {
				os.Stderr.WriteString(line + "\n")
			}
			cancel()
		}
		stop()
		_ = client.Close()
	}
	select {
	case client := <-joined:
		leave(client)
	default:
		// The user quit while the program was still looking for a server.
		stop()
		select {
		case client := <-joined:
			leave(client)
		case <-time.After(10 * time.Second):
		}
	}
	if errors.Is(err, app.ErrInterrupted) {
		return nil
	}
	return err
}

// join connects to a server and sets up the chat and the views on it.
func (p *program) join(ctx context.Context) (*icebath.Client, error) {
	client, err := icebath.Connect(ctx, icebath.ConnectOptions{
		StartService: true,
		Client: icebath.ClientOptions{
			Label:    icebath.Label{Name: "icebath", Kind: icebath.KindTUI},
			Answers:  true,
			Features: []string{icebath.FeatureOpen, icebath.FeatureWidgets},
			Events:   p.heard,
			Own:      p.own(),
			Device:   &icebath.DeviceOptions{Consent: p.asks.Consent},
			TimedOut: p.timedOut,
		},
		Server: icebath.ServerOptions{Events: p.heard},
	})
	if err != nil {
		return nil, err
	}
	p.start(ctx, client)
	return client, nil
}

// start sets up the chat and the views on a client, and shows them.
func (p *program) start(ctx context.Context, client *icebath.Client) {
	env := kit.NewEnv(ctx, client, p.folder, views.All())
	ctrl := chat.NewController(env, p.asks, func() {
		if p.root != nil {
			p.root.Quit()
		}
	})
	env.Bind(kit.Hooks{
		OpenSession: ctrl.Open,
		NewSession:  ctrl.New,
		Send:        ctrl.Submit,
		SwitchProfile: func(ctx context.Context, name string) error {
			if err := client.Switch(ctx, name); err != nil {
				return err
			}
			ctrl.New()
			env.SetProfile(client.Reach().Profile)
			go func() { _ = ctrl.LoadCommands(p.ctx) }()
			go ctrl.Check(p.ctx)
			return nil
		},
		Draft: ctrl.Write,
		Spoke: func(own, id string) {
			// The language follower restarts, because the window's own choice takes priority over the profile's language.
			p.speak(ctx, client, own)
			p.lang.Set(id)
		},
	})
	p.mu.Lock()
	p.env, p.ctrl = env, ctrl
	early := p.told
	p.told = nil
	p.mu.Unlock()
	p.asks.Follow(ctx, client)
	p.follow(ctx, client, env, ctrl)
	go func() { _ = ctrl.LoadCommands(ctx) }()
	go ctrl.Check(ctx)
	go p.present(ctx, client)
	go p.carry(ctx, client)
	p.speak(ctx, client, "")
	p.stage.Set(stage{env: env, ctrl: ctrl})
	for _, e := range early {
		p.heard(e)
	}
}

// heard handles an event from the client or from a server in this process.
func (p *program) heard(e icebath.Event) {
	p.mu.Lock()
	env, ctrl := p.env, p.ctrl
	if env == nil {
		p.told = append(p.told, e)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	switch e.Kind {
	case icebath.EventJoined:
		// The client reached another server, which does not know anything about the views' data.
		if env.Profile() != e.Reach.Profile {
			env.SetProfile(e.Reach.Profile)
		} else {
			env.Refresh()
		}
		ctrl.Reopen()
		go func() {
			// Say hello again with the current position in the open session, so that the server sends only new events and asks the
			// window again for its share of the doctor and the status report.
			var shown []*icebath.SessionFollower
			if follower := ctrl.Follower(); follower != nil {
				shown = append(shown, follower)
			}
			_, _ = env.Client.Hello(p.ctx, icebath.CursorsOf(shown...))
			_ = ctrl.LoadCommands(p.ctx)
		}()
		go ctrl.Check(p.ctx)
		if e.Text != "" {
			env.Notify(style.Neutral, kit.T("Server"), e.Text)
		}
	case icebath.EventProfile:
		env.SetProfile(e.Profile)
		go ctrl.Check(p.ctx)
		env.Notify(style.Warning, kit.T("Profile"), e.Text)
	case icebath.EventFell, icebath.EventHostLeft, icebath.EventRefused:
		env.Notify(style.Warning, kit.T("Server"), kit.Or(e.Text, kit.Said(e.Err)))
	case icebath.EventAnswers:
		env.Confirm(kit.Confirmation{
			Title: kit.T("The saved server is back"),
			Body:  kit.Or(e.Text, kit.T("Move back to it?")),
			Yes:   kit.T("Move"),
			Run: func(ctx context.Context) error {
				var open []icebath.Open
				if id, profile := ctrl.Session(); id != "" {
					open = append(open, icebath.Open{ID: id, Profile: profile})
				}
				return env.Client.Move(ctx, open)
			},
		})
	case icebath.EventRestarting:
		env.Notify(style.Neutral, kit.T("Server"), kit.T("Waiting for the server to restart."))
	case icebath.EventNotice, icebath.EventUpdate, icebath.EventUnshared, icebath.EventYielded, icebath.EventHosting,
		icebath.EventClaimed, icebath.EventPublished:
		if e.Text != "" && e.Kind != icebath.EventPublished {
			env.Notify(style.Neutral, kit.T("Server"), e.Text)
		}
	case icebath.EventStopped:
		if e.Err != nil && !e.Restart {
			env.Notify(style.Danger, kit.T("The server in this program stopped"), kit.Said(e.Err))
		}
	}
}

// follow keeps the program current with the server's signals: a change to something the client lists, a newer version of icebath,
// or a running update.
func (p *program) follow(ctx context.Context, client *icebath.Client, env *kit.Env, ctrl *chat.Controller) {
	var waits atomic.Bool
	client.FollowChanges(ctx, &agentv1.ChangesRequest{}, func(change *agentv1.Change) {
		if profile := change.GetProfile(); profile != "" && profile != env.Profile() {
			return
		}
		if topic := change.GetTopic(); topic == "readiness" || topic == "" {
			go ctrl.Check(ctx)
		}
		// Several signals in quick succession cause a single refresh.
		if waits.CompareAndSwap(false, true) {
			time.AfterFunc(250*time.Millisecond, func() {
				waits.Store(false)
				if ctx.Err() == nil {
					env.Changed()
				}
			})
		}
	}, icebath.FollowOptions{})
	client.FollowUpdates(ctx, &updatev1.WatchRequest{}, func(notice icebath.UpdateNotice) {
		said := notice.Text
		if said == "" && notice.Version != "" {
			said = kit.T("icebath %s", notice.Version)
		}
		if !notice.Until.IsZero() {
			said = strings.TrimSpace(said + " " + kit.T("Until %s.", kit.Short(notice.Until)))
		}
		switch notice.Kind {
		case icebath.UpdateOffered:
			env.Notify(style.Primary, kit.T("A newer icebath is available"), kit.Or(said, kit.T("Open Updates to install it.")))
		case icebath.UpdateFailed:
			env.Notify(style.Danger, kit.T("The update failed"), said)
		case icebath.UpdateDone, icebath.UpdateCompleted:
			env.Notify(style.Success, kit.T("icebath is updated"), said)
		default:
			if said != "" {
				env.Notify(style.Neutral, kit.T("Update"), said)
			}
		}
	}, nil, icebath.FollowOptions{})
}

// timedOut asks the user whether to resend a call that the server did not answer in time.
func (p *program) timedOut(call *icebath.TimedOut) bool {
	p.mu.Lock()
	env := p.env
	p.mu.Unlock()
	if env == nil {
		return false
	}
	answer := make(chan bool, 1)
	shut := env.Dialog(kit.Dialog{Title: kit.T("The server did not answer"), Tone: style.Warning, Width: 72,
		Body: func(shut func()) element.Node {
			return component.Confirm(component.ConfirmProps{
				Props: component.Props{Style: style.Style{Surface: style.Surface{Material: style.Plain, Elevation: style.Flat}}},
				Yes:   kit.T("Send again"), No: kit.T("Give up"),
				OnSubmit: func(yes bool) {
					select {
					case answer <- yes:
					default:
					}
					shut()
				},
			}, component.Text(call.Said()))
		}})
	select {
	case again := <-answer:
		return again
	case <-time.After(5 * time.Minute):
		shut()
		return false
	case <-p.ctx.Done():
		return false
	}
}

// filter receives every event before the tree does. It keeps Ctrl+C from ending the program while there is something else to stop,
// and records the time of the user's last input.
func (p *program) filter(ev event.Event) event.Event {
	switch ev.(type) {
	case *event.KeyEvent, *event.MouseEvent, *event.WheelEvent, *event.ClipboardEvent:
		p.input.Store(time.Now().UnixNano())
	}
	key, ok := ev.(*event.KeyEvent)
	if !ok || key.Release || !key.Matches("ctrl+c") {
		return ev
	}
	p.mu.Lock()
	env, ctrl := p.env, p.ctrl
	p.mu.Unlock()
	if ctrl == nil {
		return ev
	}
	switch {
	case ctrl.Transcript().Busy():
		ctrl.Stop()
	case ctrl.Draft() != "":
		ctrl.SetDraft("")
	case time.Since(time.Unix(0, p.last.Load())) < 2*time.Second:
		return ev
	default:
		p.last.Store(time.Now().UnixNano())
		env.Notify(style.Neutral, kit.T("Press Ctrl+C again to quit"), "")
	}
	return nil
}

// present reports to the server whether the user is active in this window, and which session is open.
func (p *program) present(ctx context.Context, client *icebath.Client) {
	reporter := client.Presence(ctx, nil)
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		activity := icebath.Activity{Idle: time.Since(time.Unix(0, p.input.Load())), Basis: icebath.BasisWindow}
		if id, _ := p.ctrl.Session(); id != "" {
			activity.Sessions = []string{id}
		}
		reporter.Report(activity)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// carry sends the client's own text to the server, so that a translator finds it among the text that still needs a translation.
// Text is registered when it is first shown, so carry sends the text again whenever there is more of it.
func (p *program) carry(ctx context.Context, client *icebath.Client) {
	known := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		if words := kit.Texts(); len(words) != known {
			if _, err := client.Carry(ctx, icebath.Catalogs{Texts: words}); err == nil {
				known = len(words)
			}
		}
	}
}

// speak keeps the window in its language, replacing the previous follower. The window's own choice in own comes first, then the
// profile's language, then this computer's language.
func (p *program) speak(ctx context.Context, client *icebath.Client, own string) {
	ctx, stop := context.WithCancel(ctx)
	p.mu.Lock()
	if p.unspeak != nil {
		p.unspeak()
	}
	p.unspeak = stop
	p.mu.Unlock()
	go func() {
		_ = client.FollowLanguage(ctx, icebath.Speaking{Own: own, Spoken: func(picked icebath.Picked, words *lang.Language) {
			if ctx.Err() != nil {
				return
			}
			kit.Speak(words)
			p.lang.Set(picked.ID)
		}})
	}()
}

// top is the root of the tree. It shows the connection progress until a server is reached, and the program after that.
func top(p *program) element.Node {
	return root(p)
}

var root = component.New(func(c *state.Ctx, p *program) element.Node {
	now := state.Use(c, p.stage)
	spoken := state.Use(c, p.lang)
	theme := state.Use(c, app.Theme)
	switch {
	case now.failed != nil:
		return component.Col(component.Props{Width: style.Full, Height: style.Full, Padding: style.XY(3, 1), Gap: 1},
			component.Text("icebath", style.Style{Ink: style.Ink{FG: theme.Primary, Attrs: style.Bold}}),
			component.Text(kit.T("icebath could not reach a server."), style.Style{Ink: style.Ink{FG: theme.Danger}}),
			component.Text(kit.Said(now.failed)),
			component.Text(kit.T("Press Ctrl+C to quit."), style.Style{Ink: style.Ink{FG: theme.FGSecondary}}),
		)
	case now.env == nil:
		return component.Col(component.Props{Width: style.Full, Height: style.Full, Padding: style.XY(3, 1), Gap: 1},
			component.Text("icebath", style.Style{Ink: style.Ink{FG: theme.Primary, Attrs: style.Bold}}),
			component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Connecting to the server")}}),
		)
	}
	// A language change mounts everything again, so that all text appears in the new language.
	return kit.Provide(now.env, shell(shellProps{env: now.env, ctrl: now.ctrl, asks: p.asks}).Key(spoken))
})
