package voice

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	spotifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/spotify/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/spotify/v1/spotifyv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// player makes the Spotify view's calls.
type player struct {
	desk
	reload func()
}

// api returns the Spotify service's client.
func (p player) api() spotifyv1connect.SpotifyServiceClient {
	return spotifyv1connect.NewSpotifyServiceClient(p.env.Conn())
}

// playing is Spotify's playback state and the time it was fetched.
type playing struct {
	*spotifyv1.PlayerResponse
	at time.Time
}

// spotify is the view for playback on the profile's Spotify account.
var spotify = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	d := desk{env: env}
	account := useAccount(c, d, "spotify")
	in := signedIn(account.Value)
	now := kit.UseQuery(c, func(ctx context.Context) (playing, error) {
		if !in {
			return playing{}, nil
		}
		answer, err := player{desk: d}.api().Player(ctx, &spotifyv1.PlayerRequest{})
		return playing{PlayerResponse: answer, at: time.Now()}, err
	}, in)
	devices := kit.UseQuery(c, func(ctx context.Context) (*spotifyv1.DevicesResponse, error) {
		if !in {
			return nil, nil
		}
		return player{desk: d}.api().Devices(ctx, &spotifyv1.DevicesRequest{})
	}, in)
	reload := func() {
		now.Reload()
		devices.Reload()
	}
	// Spotify does not announce changes, so the view polls and counts the seconds in between.
	state.UseInterval(c, 5*time.Second, func() {
		if in {
			now.Reload()
		}
	})
	p := player{desk: d, reload: reload}
	state.UseEffect(c, func() state.Cleanup {
		// These commands do not have a view and answer in text.
		switch verb, rest, _ := strings.Cut(strings.TrimSpace(arg), " "); strings.ToLower(verb) {
		case "queue", "recent", "playlists":
			env.RunCommand("/spotify " + arg)
		case "search", "find":
			if strings.TrimSpace(rest) != "" {
				env.RunCommand("/spotify " + arg)
			} else {
				p.search()
			}
		}
		return nil
	}, state.OnMount)

	off := !in
	accountActions := d.accountActions(account.Value, "spotify", kit.T("Spotify"), func() {
		account.Reload()
		reload()
	})
	var actions []kit.Action
	if in {
		toggle := kit.Action{Label: kit.T("Play"), Key: "p", Primary: true, Run: p.control("play", "", "")}
		if now.Value.GetPlaying() {
			toggle = kit.Action{Label: kit.T("Pause"), Key: "p", Primary: true, Run: p.control("pause", "", "")}
		}
		actions = []kit.Action{
			toggle,
			{Label: kit.T("Previous"), Key: "b", Run: p.control("previous", "", "")},
			{Label: kit.T("Next"), Key: "n", Run: p.control("next", "", "")},
			{Label: kit.T("Play something"), Key: "f", Do: p.play},
			{Label: kit.T("Quieter"), Key: "-", Run: p.control("volume", "-10", "")},
			{Label: kit.T("Louder"), Key: "+", Run: p.control("volume", "+10", "")},
			{Label: kit.T("Volume"), Key: "v", Do: func() { p.volume(now.Value.GetDevice()) }},
			{Label: kit.T("Go to a time"), Key: "k", Do: p.seek},
			{Label: kit.T("Shuffle"), Key: "s", Run: p.control("shuffle", flipped(now.Value.GetShuffle()), "")},
			{Label: kit.T("Repeat"), Key: "e", Do: func() { p.repeat(now.Value.GetRepeat()) }},
			{Label: kit.T("Search"), Key: "h", Do: p.search},
			{Label: kit.T("Queue"), Key: "q", Do: func() { env.RunCommand("/spotify queue") }},
			{Label: kit.T("Recent"), Key: "c", Do: func() { env.RunCommand("/spotify recent") }},
			{Label: kit.T("Playlists"), Key: "l", Do: func() { env.RunCommand("/spotify playlists") }},
		}
	}
	actions = append(append(actions, accountActions...), kit.Action{Label: kit.T("Reload"), Key: "r", Do: func() {
		account.Reload()
		reload()
	}})
	if off && account.Loaded {
		return kit.Body(kit.BodyProps{}, toolbar(actions), accountStanding(account.Value),
			kit.Quiet(kit.T("Sign in to see and control what plays. Playback needs Spotify Premium, and Spotify open on a phone, a computer or a speaker.")))
	}
	return kit.Body(kit.BodyProps{}, toolbar(actions), kit.Load(account, func(*signinv1.SignIn) element.Node {
		return scroll(kit.Quiet(kit.T("Signed in as %s.", kit.Or(account.Value.GetIdentity(), kit.T("an unknown user")))),
			quietly(now, func(now playing) element.Node { return nowPlaying(now) }),
			quietly(devices, func(r *spotifyv1.DevicesResponse) element.Node { return p.devices(r.GetDevices()) }))
	}))
})

// flipped returns the word for a switch's opposite state.
func flipped(on bool) string {
	if on {
		return "off"
	}
	return "on"
}

// control returns work that sends Spotify a command for a device. An empty device means the active device.
func (p player) control(verb, value, device string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		answer, err := p.api().Control(ctx, &spotifyv1.ControlRequest{Verb: verb, Value: value, Device: device, RequestId: uuid.NewString()})
		if err == nil {
			p.env.Notify(style.Success, answer.GetSaid(), "")
			p.reload()
		}
		return err
	}
}

// ask asks for a text and sends it to Spotify with a command.
func (p player) ask(verb, title, label, start, hint string) {
	p.env.Prompt(kit.Prompt{Title: title, Label: label, Value: start, Hint: hint, Submit: func(ctx context.Context, text string) error {
		return p.control(verb, text, "")(ctx)
	}})
}

// play asks what to play.
func (p player) play() {
	p.ask("play", kit.T("Play something"), kit.T("Name or address"), "",
		kit.T("The name of a song, an album, an artist or a playlist, or its Spotify address."))
}

// volume asks for the device's volume.
func (p player) volume(d *spotifyv1.Device) {
	start := ""
	if d != nil && d.GetVolume() >= 0 {
		start = fmt.Sprint(d.GetVolume())
	}
	p.ask("volume", kit.T("Volume"), kit.T("Percent"), start, kit.T("From 0 to 100, or a step such as +10 or -10."))
}

// seek asks for a position in the track.
func (p player) seek() {
	p.ask("seek", kit.T("Go to a time"), kit.T("Time"), "", kit.T("A time such as 1:30, or a number of seconds to skip, such as +15 or -15."))
}

// repeat asks what to repeat.
func (p player) repeat(now string) {
	options := []kit.Choice{
		{Value: "off", Label: kit.T("Nothing")}, {Value: "track", Label: kit.T("This track")}, {Value: "context", Label: kit.T("The album or playlist")},
	}
	for i := range options {
		if options[i].Value == now {
			options[i].Badge = kit.T("Current")
		}
	}
	p.env.Choose(kit.Choosing{Title: kit.T("Repeat"), Options: options, Pick: func(ctx context.Context, value string) error {
		return p.control("repeat", value, "")(ctx)
	}})
}

// search asks for search words and shows Spotify's results.
func (p player) search() {
	p.env.Prompt(kit.Prompt{Title: kit.T("Search Spotify"), Label: kit.T("Words"), Submit: func(_ context.Context, words string) error {
		p.env.RunCommand("/spotify search " + words)
		return nil
	}})
}

// nowPlaying shows the track and its progress. It counts the seconds on its own between two Spotify answers.
var nowPlaying = component.New(func(c *state.Ctx, now playing) element.Node {
	_, tick := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	state.UseInterval(c, time.Second, func() {
		if now.GetPlaying() {
			tick(struct{}{})
		}
	})
	item := now.GetItem()
	if !now.GetActive() || item == nil {
		return kit.Banner(style.Neutral, kit.T("Nothing is playing. Open Spotify on a phone, a computer or a speaker, and play something."))
	}
	at, whole := time.Duration(now.GetProgressMs())*time.Millisecond, time.Duration(item.GetDurationMs())*time.Millisecond
	if now.GetPlaying() {
		at = min(at+time.Since(now.at), whole)
	}
	words, tone := kit.T("Playing"), style.Success
	if !now.GetPlaying() {
		words, tone = kit.T("Paused"), style.Warning
	}
	share := 0.0
	if whole > 0 {
		share = float64(at) / float64(whole)
	}
	repeats := kit.T("Nothing")
	switch now.GetRepeat() {
	case "track":
		repeats = kit.T("This track")
	case "context":
		repeats = kit.T("The album or playlist")
	}
	by := kit.T("Artist")
	if item.GetKind() == "episode" {
		by = kit.T("Show")
	}
	device, volume := now.GetDevice(), ""
	if device != nil && device.GetVolume() >= 0 {
		volume = kit.T("%d%%", device.GetVolume())
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Row(component.Props{Gap: 1}, kit.Badge(words, tone), kit.Strong(item.GetName())),
		component.Row(component.Props{Gap: 1}, component.Text(clock(at)),
			component.Progress(component.ProgressProps{Props: component.Props{Label: item.GetName(), Style: kit.Fill}, Value: share}),
			component.Text(clock(whole))),
		kit.Facts(
			kit.Fact{Label: by, Value: item.GetBy()},
			kit.Fact{Label: kit.T("Album"), Value: item.GetAlbum()},
			kit.Fact{Label: kit.T("Plays on"), Value: device.GetName()},
			kit.Fact{Label: kit.T("Volume"), Value: volume},
			kit.Fact{Label: kit.T("Shuffle"), Value: onOff(now.GetShuffle())},
			kit.Fact{Label: kit.T("Repeats"), Value: repeats},
			kit.Fact{Label: kit.T("Played from"), Value: now.GetContext()},
			kit.Fact{Label: kit.T("Address"), Value: item.GetUri()},
		))
})

// clock formats a duration as minutes and seconds, with hours if there are any.
func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// devices lists the available Spotify devices.
func (p player) devices(devices []*spotifyv1.Device) element.Node {
	move := func(d *spotifyv1.Device, start string) func(context.Context) error {
		return p.control("transfer", start, kit.Or(d.GetId(), d.GetName()))
	}
	return kit.Section(kit.T("Devices"), kit.Table(kit.TableProps[*spotifyv1.Device]{
		Label: kit.T("Devices"), Items: devices, Rows: 8, Key: func(d *spotifyv1.Device) string { return kit.Or(d.GetId(), d.GetName()) },
		Empty: kit.T("Spotify is not open on any device."),
		Columns: []kit.Column[*spotifyv1.Device]{
			{Title: kit.T("Device"), Width: style.Fr(1), Text: (*spotifyv1.Device).GetName},
			{Title: kit.T("Kind"), Width: 14, Quiet: true, Text: (*spotifyv1.Device).GetType},
			{Title: kit.T("Volume"), Width: 8, Align: style.End, Text: func(d *spotifyv1.Device) string {
				if d.GetVolume() < 0 {
					return "-"
				}
				return kit.T("%d%%", d.GetVolume())
			}},
			{Title: kit.T("State"), Width: 24, Text: deviceState, Tone: func(d *spotifyv1.Device) style.Tone {
				if d.GetActive() {
					return style.Success
				}
				return style.Neutral
			}},
		},
		OnOpen: func(d *spotifyv1.Device) { p.env.Go(kit.T("Move playback"), move(d, "")) },
		Actions: func(d *spotifyv1.Device) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Move playback here"), Key: "m", Disabled: d.GetActive() || d.GetRestricted(), Run: move(d, "")},
				{Label: kit.T("Play here"), Key: "a", Disabled: d.GetRestricted(), Run: move(d, "play")},
			}
		},
	}))
}

// deviceState describes whether a device is in use or cannot be controlled.
func deviceState(d *spotifyv1.Device) string {
	switch {
	case d.GetActive() && d.GetPrivate():
		return kit.T("In use, private session")
	case d.GetActive():
		return kit.T("In use")
	case d.GetRestricted():
		return kit.T("Cannot be controlled")
	}
	return ""
}
