// Package spotify is the Spotify page of the Toolbox: what plays on the account the agent controls, with its controls and devices.
package spotify

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	spotifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/spotify/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/spotify/v1/spotifyv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "spotify", Title: "Spotify", Aliases: []string{"music", "play", "podcast"},
		Areas: []string{"tools.spotify"},
		View:  func(v shell.Visit) element.Node { return view(v) }}
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Spotify", kit.UseTabs(c, v, "main", func(shell.Visit) string { return "main" }),
		ui.Part{ID: "main", Label: "Player", Content: kit.Tab("main", page())},
		settingsform.Part("spotify", v))
})

// account is the Spotify account, as SignInService names it.
var account = icebath.SignInSubject{Kind: icebath.SignInTool, Name: "spotify"}

// client is the setting of the Spotify app a sign-in goes through.
const client = "tools.spotify.client_id"

// page is the player once an account is signed in, and the one way to sign in until then.
var page = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	signing, sign := state.UseState(c, false)
	who := signin.Load(c, "", account, false)
	out := signin.UseSignOut(c, "", "Spotify", who.Reload)
	var dialog element.Node
	if signing {
		dialog = signin.Dialog(signin.DialogProps{Title: "Sign in to Spotify", Close: func() { sign(false) }, Props: signin.Props{Subject: account, Done: func(*icebath.SignedIn) { who.Reload() }}})
	}
	return element.Fragment(dialog, ui.Show(who, func(s *signinv1.SignIn) element.Node {
		leave := ui.Do("Sign out", "shift+o", out, account)
		if s.GetState() == signinv1.State_STATE_SIGNED_IN {
			return player(playerProps{kit.Plain(s.GetIdentity()), leave, s.GetMissingScopes()})
		}
		all := []ui.Command{ui.Can("Sign in", "i", func() { sign(true) })}
		if s.GetUnready() != "" { // No sign-in starts before the app it goes through is set.
			all = []ui.Command{ui.Can("Set the Client ID", "y", func() { nav.Setting(client) }), all[0]}
		}
		if s.GetSignsOut() {
			all = append(all, leave)
		}
		return stranger(strangerProps{all, signin.Facts(words, s), s.GetAbout()})
	}))
})

type strangerProps struct {
	commands []ui.Command
	facts    []ui.Fact
	about    string
}

// stranger is the page while no account can be used.
var stranger = component.New(func(c *state.Ctx, p strangerProps) element.Node {
	whole, first := state.UseRef[*element.Host](c, nil), state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return target{whole.Current, first.Current} })
	ui.UseCommands(c, p.commands...)
	return component.Col(component.Props{Ref: whole, Gap: 1}, ui.Title("No Spotify account"), component.Text(p.about, ui.Prose), ui.Sheet(p.facts...), element.FragmentWithRef(first, ui.Buttons(false, p.commands...)))
})

// target puts the focus on the first control of a part of the page.
type target struct {
	*element.Host
	first element.FragmentHandle
}

func (t target) Focus() { t.first.Focus() }

// order is something the player does. The verbs are those of SpotifyService.Control.
type order struct{ verb, value, device string }

// switched is a play or a pause that the server confirmed.
type switched struct {
	on bool
	at time.Time
}

type playerProps struct {
	who    string
	leave  ui.Command
	lacked []string
}

// again is how often the player is read, which no stream tells of.
const again = 5 * time.Second

var player = component.New(func(c *state.Ctx, p playerProps) element.Node {
	tell := kit.UseTell(c)
	asking, ask := state.UseState(c, "") // The verb whose value the person types.
	playing := link.Load(c, func(ctx context.Context, conn link.Conn) (heard, error) {
		now, err := spotifyv1connect.NewSpotifyServiceClient(conn).Player(ctx, &spotifyv1.PlayerRequest{})
		return heard{now, time.Now()}, err
	})
	devices := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*spotifyv1.Device, error) {
		all, err := spotifyv1connect.NewSpotifyServiceClient(conn).Devices(ctx, &spotifyv1.DevicesRequest{})
		return all.GetDevices(), err
	})
	reread := func() { playing.Reload(); devices.Reload() }
	state.UseInterval(c, again, reread)
	turned, turn := state.UseState(c, switched{}) // What the person switched since the player was read.
	control := func(ctx context.Context, conn link.Conn, o order) (link.Outcome, error) {
		done, err := spotifyv1connect.NewSpotifyServiceClient(conn).Control(ctx, &spotifyv1.ControlRequest{Verb: o.verb, Value: o.value, Device: o.device, RequestId: rand.Text()})
		return link.Did(kit.Plain(done.GetSaid())), err
	}
	act := link.Act[order]{Name: "Spotify", Inline: true, Call: control, Done: func(o order, _ link.Outcome) {
		if o.verb == "play" || o.verb == "pause" {
			turn(switched{o.verb == "play", time.Now()})
		}
		reread()
	}}
	// One of each kind can be under way, so a louder does not wait for a skip.
	does, sounds, modes := link.Do(c, act), link.Do(c, act), link.Do(c, act)
	typed := link.Do(c, link.Act[order]{Name: "Spotify", Call: control, Done: func(_ order, out link.Outcome) { reread(); tell("Spotify", out) }})

	now, _ := playing.Value()
	key := func(label, key, verb, value string) ui.Command {
		run := does
		switch verb {
		case "volume":
			run = sounds
		case "shuffle", "repeat":
			run = modes
		}
		return ui.Do(label, key, run, order{verb: verb, value: value})
	}
	toggle := key("Play", "p", "play", "")
	plays := now.GetPlaying()
	if turned.at.After(now.at) {
		plays = turned.on
	}
	if plays {
		toggle = key("Pause", "p", "pause", "")
	}
	next := map[string]string{"off": "context", "context": "track", "track": "off"}[cmp.Or(now.GetRepeat(), "off")]
	first := []ui.Command{toggle, key("Next", "n", "next", ""), key("Previous", "b", "previous", ""), ui.Can("Play something", "o", func() { ask("play") })}
	rest := []ui.Command{key("Back 15 s", "[", "seek", "-15"), key("On 15 s", "]", "seek", "+15"), ui.Can("Go to a time", "g", func() { ask("seek") }),
		key("Shuffle "+onOff(!now.GetShuffle()), "s", "shuffle", onOff(!now.GetShuffle())),
		key(map[string]string{"off": "Repeat off", "context": "Repeat all", "track": "Repeat this one"}[next], "r", "repeat", next)}
	sound := []ui.Command{key("Quieter", "-", "volume", "-10"), key("Louder", "+", "volume", "+10"), ui.Can("Set the volume", "v", func() { ask("volume") }), p.leave}
	commands := slices.Concat(first, rest, sound)
	ui.UseCommands(c, commands...)

	var dialog element.Node
	if f, ok := forms[asking]; ok {
		dialog = kit.Ask(kit.AskProps[string]{Title: f.title, Yes: f.yes, Shut: func() { ask("") },
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Entry{Label: f.label, Example: f.example, Hint: f.hint, First: true, Needed: true}.In(value)
			},
			Send: func(ctx context.Context, value string) error {
				return typed.Submit(ctx, order{verb: asking, value: value})
			}})
	}
	var lacks element.Node
	if len(p.lacked) > 0 {
		lacks = ui.Status(ui.Attention, "The sign-in lacks permissions: "+strings.Join(p.lacked, ", ")+". Sign out and in again to give them.")
	}
	return element.Fragment(dialog, ui.Page([]element.Node{ui.Quiet("Signed in as " + cmp.Or(p.who, "an account without a name"))}, lacks,
		component.Col(component.Props{FlexShrink: style.Off}, ui.Show(playing, func(h heard) element.Node { return track(h) })),
		component.Col(component.Props{FlexShrink: style.Off}, ui.Buttons(false, commands...)), ui.Outcome(newest(does, sounds, modes)),
		ui.Show(devices, func(all []*spotifyv1.Device) element.Node {
			return ui.Browse(ui.Browser[*spotifyv1.Device]{Label: "Devices", Items: all, Key: func(d *spotifyv1.Device) string { return cmp.Or(d.GetId(), d.GetName()) }, Row: row,
				Commands: func(d *spotifyv1.Device) []ui.Command {
					if d.GetActive() || d.GetRestricted() {
						return nil
					}
					return []ui.Command{ui.Do("Play here", "h", does, order{"transfer", "play", cmp.Or(d.GetId(), d.GetName())}), ui.Do("Move here", "m", does, order{"transfer", "", cmp.Or(d.GetId(), d.GetName())})}
				},
				Detail: func(d *spotifyv1.Device) element.Node {
					facts := []ui.Fact{{Label: "Kind", Value: kit.Plain(d.GetType())}, {Label: "Volume", Value: volume(d)}}
					if d.GetRestricted() {
						facts = append(facts, ui.Fact{Label: "Control", Value: "This device takes no commands", State: ui.Attention})
					}
					if d.GetPrivate() {
						facts = append(facts, ui.Fact{Label: "Private session", Value: "Yes"})
					}
					return ui.Sheet(facts...)
				},
				Empty: ui.Empty("No devices", "Open Spotify on a phone, a computer or a speaker, and it shows here.", ui.Can("Look again", "", reread))})
		})))
})

// newest returns the action that began last.
func newest(all ...link.Doing[order, struct{}]) link.Doing[order, struct{}] {
	return slices.MaxFunc(all, func(a, b link.Doing[order, struct{}]) int { return a.Began().Compare(b.Began()) })
}

// form is what a control asks for.
type form struct{ title, yes, label, example, hint string }

var forms = map[string]form{
	"play":   {"Play something", "Play", "What to play", "Clair de Lune", "A track to search for, or a Spotify link"},
	"seek":   {"Go to a time", "Go there", "Time", "1:30", "Minutes and seconds, or +30 and -30 from here"},
	"volume": {"Set the volume", "Set it", "Volume in percent", "40", "From 0 to 100"},
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func volume(d *spotifyv1.Device) string {
	if d.GetVolume() < 0 {
		return "Not told"
	}
	return strconv.Itoa(int(d.GetVolume())) + "%"
}

func row(d *spotifyv1.Device) ui.Row {
	r := ui.Row{Name: kit.Plain(d.GetName()), About: kit.Plain(d.GetType()), Status: "Volume " + volume(d)}
	if d.GetActive() {
		r.State, r.Status = ui.Good, "Plays here, "+volume(d)
	}
	return r
}

// heard is what played at a moment.
type heard struct {
	*spotifyv1.PlayerResponse
	at time.Time
}

// track is what plays, with a bar that goes on between two reads.
var track = component.New(func(c *state.Ctx, h heard) element.Node {
	now, tick := state.UseState(c, time.Now())
	pause := time.Duration(0)
	if h.GetPlaying() {
		pause = time.Second
	}
	state.UseInterval(c, pause, func() { tick(time.Now()) })
	x := h.GetItem()
	if !h.GetActive() || x == nil {
		return ui.Status(ui.Off, "Nothing plays. Open Spotify on a phone, a computer or a speaker to play.")
	}
	at := h.GetProgressMs()
	if h.GetPlaying() {
		at += max(now.Sub(h.at), 0).Milliseconds()
	}
	at = min(at, x.GetDurationMs())
	mark, word := ui.Good, "Playing"
	if !h.GetPlaying() {
		mark, word = ui.Off, "Paused"
	}
	by := []string{x.GetBy(), x.GetAlbum()}
	modes := []string{word + " on " + h.GetDevice().GetName()}
	if h.GetShuffle() {
		modes = append(modes, "shuffled")
	}
	switch h.GetRepeat() {
	case "track":
		modes = append(modes, "repeating this one")
	case "context":
		modes = append(modes, "repeating all")
	}
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Title(kit.Plain(x.GetName()), ui.Line),
		ui.Quiet(kit.Plain(strings.Join(slices.DeleteFunc(by, func(s string) bool { return s == "" }), " · ")), ui.Line), ui.Status(mark, kit.Plain(strings.Join(modes, ", "))),
		component.Row(component.Props{Gap: 1}, ui.Quiet(clock(at)), component.Progress(component.ProgressProps{Props: component.Props{Style: style.Style{MaxWidth: 50, FlexGrow: 1}}, Value: float64(at), Max: float64(max(x.GetDurationMs(), 1))}), ui.Quiet(clock(x.GetDurationMs()))))
})

func clock(ms int64) string { return fmt.Sprintf("%d:%02d", ms/60000, ms/1000%60) }
