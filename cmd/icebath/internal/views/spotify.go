package views

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	spotifyv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/spotify/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/spotify/v1/spotifyv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// spotifyView shows what plays on the profile's Spotify account and its devices, controls playback and signs the account in.
func spotifyView() View {
	return View{
		Target: "spotify", Title: "Spotify", About: "See and control what plays on your Spotify account, and sign it in",
		Group: GroupChannels, Words: "music player playback song track playlist queue devices volume",
		Render: func(open Open) m.Node { return spotifyPage(open) },
	}
}

// spotifyEvery is how often the view reads the player again while it shows what plays. The server does not stream playback state.
const spotifyEvery = 5 * time.Second

// spotifyKinds are the kinds of thing Spotify plays and finds, as /spotify play and search take them.
var spotifyKinds = []string{"track", "album", "playlist", "artist", "show", "episode"}

// spotifyPlayed is the last player state the view read and when it read it, so the progress can count on from that moment.
type spotifyPlayed struct {
	// player is the playback state
	player *spotifyv1.PlayerResponse
	// at is when the view read it
	at time.Time
}

// spotifyClock writes a position in a track as m:ss, or h:mm:ss for an hour or more.
func spotifyClock(ms int64) string {
	seconds := max(ms, 0) / 1000
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// spotifyKindOptions are the kinds a play or search form offers.
func spotifyKindOptions(w *lang.Language) []kit.Option {
	titles := map[string]string{"track": w.As("music", "Track"), "album": w.T("Album"), "playlist": w.T("Playlist"), "artist": w.T("Artist"),
		"show": w.T("Podcast"), "episode": w.T("Episode")}
	options := make([]kit.Option, 0, len(spotifyKinds))
	for _, kind := range spotifyKinds {
		options = append(options, kit.Option{Value: kind, Title: titles[kind]})
	}
	return options
}

// spotifyRepeat says how the player repeats.
func spotifyRepeat(w *lang.Language, repeat string) string {
	switch repeat {
	case "track":
		return w.T("The track")
	case "context":
		return w.T("The album or playlist")
	}
	return w.T("Off")
}

// spotifyPage draws what plays with the player's controls, the account's devices and its sign-in, and runs the controls, moves
// playback between devices, signs in and out, and shows the queue, recent tracks, playlists and searches.
var spotifyPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	words := strings.Fields(open.Argument)
	verb := ""
	if len(words) > 0 {
		verb, words = strings.ToLower(words[0]), words[1:]
	}
	first := "playing"
	switch verb {
	case "devices", "transfer", "move":
		first = "devices"
	case "signin", "login", "signout", "logout":
		first = "account"
	}
	tab, setTab := m.UseState(c, first)
	acted := m.UseRef(c, false)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*spotifyv1.StatusResponse, error) {
		return spotifyv1connect.NewSpotifyServiceClient(conn).Status(ctx, &spotifyv1.StatusRequest{})
	}, nil)
	signed := status.Value.GetSignedIn()
	played := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (spotifyPlayed, error) {
		if !signed {
			return spotifyPlayed{}, nil
		}
		answer, err := spotifyv1connect.NewSpotifyServiceClient(conn).Player(ctx, &spotifyv1.PlayerRequest{})
		return spotifyPlayed{player: answer, at: time.Now()}, err
	}, nil, signed)
	devices := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*spotifyv1.Device, error) {
		if !signed || tab != "devices" {
			return nil, nil
		}
		answer, err := spotifyv1connect.NewSpotifyServiceClient(conn).Devices(ctx, &spotifyv1.DevicesRequest{})
		return answer.GetDevices(), err
	}, nil, signed, tab)
	player := played.Value.player
	playing := player.GetActive() && player.GetPlaying()
	every := time.Duration(0)
	if signed && tab == "playing" {
		every = spotifyEvery
	}
	m.UseInterval(c, every, played.Reload)
	m.UseStopwatch(c, playing && tab == "playing", time.Second)

	tell := func(text string) {
		if text != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Spotify"), Text: text, Key: "spotify"})
		}
	}
	// control runs a playback control on device, the active device when empty, and reads the player and the devices again.
	control := func(verb, value, device string) {
		run.Do(w.T("Spotify"), func(ctx context.Context, conn core.Conn) error {
			answer, err := spotifyv1connect.NewSpotifyServiceClient(conn).Control(ctx, &spotifyv1.ControlRequest{Verb: verb, Value: value,
				Device: device, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			tell(answer.GetSaid())
			played.Reload()
			devices.Reload()
			return nil
		})
	}
	// command runs the /spotify words that no other call covers, and shows the answer in a dialog when title is set.
	command := func(title, line string) {
		run.Do(w.T("Spotify"), func(ctx context.Context, conn core.Conn) error {
			answer, err := spotifyv1connect.NewSpotifyServiceClient(conn).Command(ctx, &spotifyv1.CommandRequest{Line: line, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if title == "" {
				tell(answer.GetSaid())
				played.Reload()
				return nil
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: title, Text: answer.GetSaid(), Close: close})
			})
			return nil
		})
	}
	playSomething := func(what string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Play on Spotify"), Action: w.T("Play"), Close: close,
				About: w.T("Type what to play, or paste a Spotify link. Leave it out to resume playback."),
				Fields: []kit.Field{
					{Key: "what", Label: w.T("What to play"), Hint: w.T("A name, a link or a Spotify URI"), Value: what},
					{Key: "kind", Label: w.T("Kind"), Kind: kit.FieldChoice, Options: spotifyKindOptions(w), Value: "track"},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					typed, kind := strings.TrimSpace(values["what"]), values["kind"]
					if typed == "" || kind == "" || kind == "track" {
						control("play", typed, "")
						return nil
					}
					command("", "play "+typed+" --type "+kind)
					return nil
				}})
		})
	}
	search := func(what string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Search Spotify"), Action: w.T("Search"), Close: close,
				Fields: []kit.Field{
					{Key: "what", Label: w.T("Search for"), Value: what, Needed: true},
					{Key: "kind", Label: w.T("Kind"), Kind: kit.FieldChoice, Options: spotifyKindOptions(w), Value: "track"},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					typed := strings.TrimSpace(values["what"])
					command(w.T("Found on Spotify"), "search "+typed+" --type "+values["kind"]+" --limit 20")
					return nil
				}})
		})
	}
	enqueue := func(what string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Add to the queue"), Value: what, Hint: w.T("A track name, a link or a Spotify URI"),
				About: w.T("The track or episode plays after the current one."), Action: w.T("Add"), Close: close,
				Submit: func(_ context.Context, typed string) error {
					if typed = strings.TrimSpace(typed); typed != "" {
						command("", "queue add "+typed)
					}
					return nil
				}})
		})
	}
	signIn := func() {
		nav.Ask(func(close func()) m.Node {
			return spotifySignIn(spotifySignInProps{done: status.Reload, close: close})
		})
	}
	paste := func(address string) {
		id := status.Value.GetSigning()
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Finish the Spotify sign-in"), Value: address, Hint: w.T("The address your browser ended on"),
				About: w.T("Paste the full address that your browser shows once Spotify is done."), Action: w.T("Finish"), Close: close,
				Submit: func(ctx context.Context, typed string) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*spotifyv1.PasteResponse, error) {
						return spotifyv1connect.NewSpotifyServiceClient(conn).Paste(ctx, &spotifyv1.PasteRequest{Id: id, Pasted: strings.TrimSpace(typed),
							RequestId: uuid.NewString()})
					})
					if err == nil {
						status.Reload()
					}
					return err
				}})
		})
	}
	cancelSignIn := func() {
		id := status.Value.GetSigning()
		run.Do(w.T("Spotify"), func(ctx context.Context, conn core.Conn) error {
			_, err := spotifyv1connect.NewSpotifyServiceClient(conn).CancelSignIn(ctx, &spotifyv1.CancelSignInRequest{Id: id})
			return err
		}, status.Reload)
	}
	signOut := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Sign out of Spotify?"), Danger: true, Action: w.T("Sign out"), Close: close,
				About: w.T("The profile forgets the Spotify account. The agent cannot play music until you sign in again."),
				Run: func(ctx context.Context) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*spotifyv1.SignOutResponse, error) {
						return spotifyv1connect.NewSpotifyServiceClient(conn).SignOut(ctx, &spotifyv1.SignOutRequest{})
					})
					if err == nil {
						status.Reload()
					}
					return err
				}})
		})
	}

	// Once the sign-in was read, a /spotify verb that does something runs or opens its dialog.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !status.Ready {
			return nil
		}
		acted.Current = true
		rest := strings.Join(words, " ")
		switch verb {
		case "signin", "login":
			switch {
			case rest != "" && status.Value.GetSigning() != "":
				paste(rest)
			case rest == "":
				signIn()
			}
		case "signout", "logout":
			if signed {
				signOut()
			}
		case "play", "resume":
			if rest == "" {
				control("play", "", "")
			} else {
				playSomething(rest)
			}
		case "pause", "stop":
			control("pause", "", "")
		case "toggle":
			control("toggle", "", "")
		case "next", "skip":
			control("next", "", "")
		case "previous", "prev", "back":
			control("previous", "", "")
		case "shuffle", "repeat":
			control(verb, rest, "")
		case "volume", "vol":
			if rest != "" {
				control("volume", rest, "")
			}
		case "seek":
			if rest != "" {
				control("seek", rest, "")
			}
		case "queue":
			if len(words) > 0 && strings.EqualFold(words[0], "add") {
				enqueue(strings.Join(words[1:], " "))
			} else {
				command(w.T("Queue"), "queue")
			}
		case "search", "find":
			search(rest)
		case "recent":
			command(w.T("Recently played"), strings.TrimSpace("recent "+rest))
		case "playlists":
			command(w.T("Playlists"), strings.TrimSpace("playlists "+rest))
		}
		return nil
	}, status.Ready)

	note := ""
	switch {
	case !status.Ready:
	case !signed:
		note = w.T("Not signed in")
	default:
		note = w.T("Signed in as %s", cmp.Or(status.Value.GetName(), status.Value.GetUser()))
	}
	page := kit.PageProps{Title: w.T("Spotify"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close, Busy: run.Busy,
		Tabs: []kit.Tab{{ID: "playing", Title: w.As("noun", "Playing")}, {ID: "devices", Title: w.T("Devices"), Count: len(devices.Value)},
			{ID: "account", Title: w.T("Account")}}}
	signInAct := kit.Action{Key: "a", Title: w.T("sign in"), Main: !signed, Off: off(status.Value.GetUnready() != "", status.Value.GetUnready()),
		Run: signIn}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.spotify") }}
	notSigned := kit.EmptyProps{Loading: !status.Ready && status.Problem == "", Problem: status.Problem, Title: w.T("Not signed in to Spotify"),
		About:  cmp.Or(status.Value.GetUnready(), w.T("Sign in to see and control what plays on your account.")),
		Action: &kit.Action{Title: w.T("Sign in"), Run: signIn}}
	if status.Value.GetUnready() != "" {
		notSigned.Action = &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}
	}
	// The Spotify app the user makes needs the address Spotify sends the browser back to, so the view copies it while not signed in.
	redirect := status.Value.GetRedirect()
	copyRedirect := kit.Action{Key: "c", Title: w.T("copy redirect address"), Off: off(redirect == "", w.T("The server did not send a redirect address.")),
		Run: func() {
			clip.Copy(redirect)
			tell(w.T("Copied %s.", redirect))
		}}

	switch tab {
	case "devices":
		page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: devices.Reload}, settings}
		if !signed {
			page.Actions = []kit.Action{signInAct, settings, copyRedirect}
			return m.Fragment(kit.Page(page, kit.Empty(notSigned))).Key("devices")
		}
		choose := ""
		if verb == "transfer" || verb == "move" {
			for _, device := range devices.Value {
				if strings.Contains(strings.ToLower(device.GetName()), strings.ToLower(strings.Join(words, " "))) {
					choose = device.GetId()
					break
				}
			}
		}
		ready := "0"
		if devices.Ready {
			ready = "1"
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*spotifyv1.Device]{
			Page: page, ID: "spotify-devices", Items: devices.Value, Choose: choose,
			Empty: kit.EmptyProps{Loading: !devices.Ready && devices.Problem == "", Problem: devices.Problem, Title: w.T("No devices"),
				About:  w.T("Open Spotify on a phone, a computer or a speaker, and it shows up here."),
				Action: &kit.Action{Title: w.T("Refresh"), Run: devices.Reload}},
			Row: func(device *spotifyv1.Device) kit.Row {
				row := kit.Row{Key: device.GetId(), Title: kit.OneLine(device.GetName()), Note: kit.OneLine(device.GetType()), Tone: core.ToneGood,
					Dim: device.GetRestricted()}
				if device.GetActive() {
					row.Badge = w.T("playing here")
				} else {
					row.Plain = true
				}
				if device.GetVolume() >= 0 {
					row.Note = w.T("%[1]s, volume %[2]d%%", row.Note, device.GetVolume())
				}
				return row
			},
			Detail: func(device *spotifyv1.Device) m.Node {
				volume := ""
				if device.GetVolume() >= 0 {
					volume = w.T("%d%%", device.GetVolume())
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(device.GetName()), device.GetType()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Playing here"), Value: chatappsWhen(device.GetActive(), w.T("Yes"))},
						{Name: w.T("Volume"), Value: volume},
						{Name: w.T("Private session"), Value: chatappsWhen(device.GetPrivate(), w.T("Yes"))},
						{Name: w.T("Remote control"), Value: chatappsWhen(device.GetRestricted(), w.T("Spotify does not let icebath control this device")),
							Tone: core.ToneWarn},
					}))
			},
			Actions: func(device *spotifyv1.Device) []kit.Action {
				id := device.GetId()
				locked := off(device.GetRestricted(), w.T("Spotify does not let icebath control this device."))
				quiet := off(device.GetVolume() < 0, w.T("This device does not report its volume."))
				return []kit.Action{
					{Key: "enter", Title: w.T("play here"), Main: true, Off: locked, Run: func() { control("transfer", "play", id) }},
					{Key: "m", Title: w.T("move here"), Off: locked, Run: func() { control("transfer", "", id) }},
					{Key: "+", Title: w.T("louder"), Off: cmp.Or(locked, quiet), Run: func() { control("volume", "+10", id) }},
					{Key: "-", Title: w.T("quieter"), Off: cmp.Or(locked, quiet), Run: func() { control("volume", "-10", id) }},
				}
			},
		})).Key("devices" + ready)
	case "account":
		account := status.Value
		page.Actions = []kit.Action{signInAct}
		if signed {
			page.Actions = []kit.Action{{Key: "a", Title: w.T("sign in again"), Run: signIn}, {Key: "d", Title: w.T("sign out"), Danger: true, Run: signOut}}
		}
		if account.GetSigning() != "" {
			page.Actions = append(page.Actions,
				kit.Action{Key: "v", Title: w.T("paste address"), Run: func() { paste("") }},
				kit.Action{Key: "x", Title: w.T("cancel sign-in"), Run: cancelSignIn})
		}
		page.Actions = append(page.Actions, settings, kit.Action{Key: "R", Title: w.T("refresh"), Run: status.Reload})
		if !signed {
			page.Actions = append(page.Actions, copyRedirect)
		}
		if !status.Ready {
			return m.Fragment(kit.Page(page, kit.Empty(notSigned))).Key("account")
		}
		heading, about := w.T("Not signed in"), cmp.Or(account.GetUnready(), w.T("Sign in so the agent can play music on your account."))
		if signed {
			heading = w.T("Signed in as %s", cmp.Or(account.GetName(), account.GetUser()))
			about = w.T("The agent may see and control what plays on this account.")
		}
		token := ""
		if expires := chatappsTime(account.GetExpires()); !expires.IsZero() {
			token = w.T("Valid until %s", roomsClock(w, expires))
			if account.GetRenews() {
				token = w.T("%s, renews automatically", token)
			}
		}
		return m.Fragment(kit.Page(page, kit.Scroll("spotify-account",
			kit.Heading(th, heading, about),
			kit.Facts([]kit.Fact{
				{Name: w.T("Spotify user"), Value: account.GetUser(), Code: true},
				{Name: w.T("Refused"), Value: account.GetRefused(), Tone: core.ToneError},
				{Name: w.T("Missing permissions"), Value: strings.Join(account.GetMissing(), ", "), Tone: core.ToneWarn},
				{Name: w.T("Sign-in"), Value: token},
				{Name: w.T("Waiting sign-in"), Value: chatappsWhen(account.GetSigning() != "", w.T("Waiting for the browser to come back"))},
				{Name: w.T("Client ID"), Value: account.GetClientId(), Code: true},
				{Name: w.T("Returns to"), Value: account.GetRedirect(), Code: true},
			}),
			kit.Part(th, w.T("Permissions"), kit.Items(th, core.ToneGood, account.GetScopes()...)),
			kit.Buttons("spotify-account-act", page.Actions...),
		))).Key("account")
	}

	toggle := w.T("play")
	if playing {
		toggle = w.T("pause")
	}
	controls := []kit.Action{
		{Key: "space", Title: toggle, Main: true, Run: func() { control("toggle", "", "") }},
		{Key: ">", Title: w.As("music", "next"), Run: func() { control("next", "", "") }},
		{Key: "<", Title: w.As("music", "previous"), Run: func() { control("previous", "", "") }},
		{Key: "+", Title: w.T("louder"), Run: func() { control("volume", "+10", "") }},
		{Key: "-", Title: w.T("quieter"), Run: func() { control("volume", "-10", "") }},
		{Key: "f", Title: w.T("forward 15 seconds"), Run: func() { control("seek", "+15", "") }},
		{Key: "b", Title: w.T("rewind 15 seconds"), Run: func() { control("seek", "-15", "") }},
		{Key: "x", Title: w.T("shuffle"), Run: func() { control("shuffle", "", "") }},
		{Key: "l", Title: w.T("repeat"), Run: func() { control("repeat", "", "") }},
	}
	page.Actions = append(append([]kit.Action(nil), controls...),
		kit.Action{Key: "p", Title: w.T("play something"), Run: func() { playSomething("") }},
		kit.Action{Key: "n", Title: w.T("add to queue"), Run: func() { enqueue("") }},
		kit.Action{Key: "q", Title: w.T("queue"), Run: func() { command(w.T("Queue"), "queue") }},
		kit.Action{Key: "F", Title: w.T("search"), Run: func() { search("") }},
		kit.Action{Key: "h", Title: w.T("recently played"), Run: func() { command(w.T("Recently played"), "recent 30") }},
		kit.Action{Key: "L", Title: w.T("playlists"), Run: func() { command(w.T("Playlists"), "playlists 50") }},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: played.Reload},
		settings,
	)
	if !signed {
		page.Actions = []kit.Action{signInAct, settings, copyRedirect}
		return m.Fragment(kit.Page(page, kit.Empty(notSigned))).Key("playing")
	}
	item := player.GetItem()
	if !player.GetActive() || item == nil {
		if !played.Ready && played.Problem == "" {
			return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))).Key("playing")
		}
		return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Problem: played.Problem, Title: w.T("Nothing is playing right now"),
			About:  w.T("Open Spotify on a phone, a computer or a speaker, then play from here."),
			Action: &kit.Action{Title: w.T("Play something"), Run: func() { playSomething("") }}}))).Key("playing")
	}
	progress := player.GetProgressMs()
	if playing {
		progress += time.Since(played.Value.at).Milliseconds()
	}
	length := item.GetDurationMs()
	if length > 0 {
		progress = min(progress, length)
	}
	share := 0.0
	if length > 0 {
		share = float64(progress) / float64(length)
	}
	by := item.GetBy()
	if album := item.GetAlbum(); album != "" {
		by = w.T("%[1]s, from %[2]s", by, album)
	}
	state, tone := w.T("Paused"), core.ToneInfo
	if playing {
		state, tone = w.As("state", "Playing"), core.ToneGood
	}
	device := player.GetDevice()
	on := kit.OneLine(device.GetName())
	if device.GetVolume() >= 0 {
		on = w.T("%[1]s, volume %[2]d%%", on, device.GetVolume())
	}
	return m.Fragment(kit.Page(page, kit.Scroll("spotify-playing",
		kit.Heading(th, kit.OneLine(item.GetName()), by),
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
			kit.Meter(th, share, 40),
			m.Text(w.T("%[1]s of %[2]s", spotifyClock(progress), spotifyClock(length)), kit.Line().FGColor(th.FGSecondary)),
		),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: tone},
			{Name: w.T("Device"), Value: on},
			{Name: w.T("Shuffle"), Value: w.OnOff(player.GetShuffle())},
			{Name: w.T("Repeat"), Value: spotifyRepeat(w, player.GetRepeat())},
			{Name: w.T("Playing from"), Value: player.GetContext(), Code: true},
			{Name: w.T("Spotify URI"), Value: item.GetUri(), Code: true},
		}),
		kit.Buttons("spotify-act", controls...),
	))).Key("playing")
})

// spotifySignInProps are the data for drawing the Spotify sign-in dialog.
type spotifySignInProps struct {
	// done hears that the account signed in, and close closes the dialog
	done, close func()
}

// spotifySignIn runs a Spotify sign-in: it opens the sign-in link in the user's browser, takes the address the browser ended on when
// that page cannot reach the server, and says how the sign-in ended. Closing it before the end cancels the sign-in.
var spotifySignIn = m.Component(func(c *m.Ctx, p spotifySignInProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	mount := viewMountContext(c)
	link, setLink := m.UseState(c, "")
	redirect, setRedirect := m.UseState(c, "")
	ended, setEnded := m.UseState(c, "")
	failed, setFailed := m.UseState(c, "")
	pasted, setPasted := m.UseState(c, "")
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	flow := m.UseRef(c, new(atomic.Pointer[string]))
	over := m.UseRef(c, new(atomic.Bool))
	flowID := func() string {
		if id := flow.Current.Load(); id != nil {
			return *id
		}
		return ""
	}
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			conn, err := app.Conn()
			if err != nil {
				setFailed(app.Say(err))
				return
			}
			stream, err := spotifyv1connect.NewSpotifyServiceClient(conn).SignIn(ctx, &spotifyv1.SignInRequest{})
			if err != nil {
				if ctx.Err() == nil {
					setFailed(app.Say(err))
				}
				return
			}
			defer stream.Close()
			opened := false
			for {
				event, err := stream.Receive()
				if errors.Is(err, io.EOF) || ctx.Err() != nil {
					return
				}
				if err != nil {
					setFailed(app.Say(err))
					return
				}
				if id := event.GetId(); id != "" {
					flow.Current.Store(&id)
				}
				if address := event.GetLink(); address != "" && !opened {
					opened = true
					setLink(address)
					setRedirect(event.GetRedirect())
					nav.Link(address)
				}
				if event.GetDone() {
					over.Current.Store(true)
					if why := event.GetError(); why != "" {
						setFailed(why)
						return
					}
					setEnded(w.T("Signed in to Spotify as %s.", cmp.Or(event.GetName(), w.T("your account"))))
					if p.done != nil {
						p.done()
					}
					return
				}
			}
		}()
		return func() {
			cancel()
			if id := flowID(); id != "" && !over.Current.Load() {
				go func() {
					_, _ = core.Call(app, func(ctx context.Context, conn core.Conn) (*spotifyv1.CancelSignInResponse, error) {
						return spotifyv1connect.NewSpotifyServiceClient(conn).CancelSignIn(ctx, &spotifyv1.CancelSignInRequest{Id: id})
					})
				}()
			}
		}
	}, m.OnMount)
	send := func() {
		address := strings.TrimSpace(pasted)
		id := flowID()
		if busy || address == "" || id == "" {
			return
		}
		setBusy(true)
		setProblem("")
		ctx := mount()
		go func() {
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*spotifyv1.PasteResponse, error) {
				return spotifyv1connect.NewSpotifyServiceClient(conn).Paste(ctx, &spotifyv1.PasteRequest{Id: id, Pasted: address,
					RequestId: uuid.NewString()})
			})
			if ctx.Err() != nil {
				return
			}
			setBusy(false)
			if err != nil {
				setProblem(app.Say(err))
			}
		}()
	}

	rows := make([]m.Node, 0, 6)
	switch {
	case ended != "":
		rows = append(rows, m.Text(ended, m.NewStyle().FGColor(th.Success).WrapMode(m.WrapWord)))
	case failed != "":
		rows = append(rows, m.Text(failed, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case link == "":
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Starting the sign-in")}))
	default:
		rows = append(rows,
			kit.Quiet(th, w.T("Your browser opens the Spotify sign-in. Allow icebath there, and this window hears when you are done.")),
			kit.Facts([]kit.Fact{{Name: w.T("Link"), Value: link, Code: true}, {Name: w.T("Returns to"), Value: redirect, Code: true}}),
			kit.Quiet(th, w.T("When icebath runs on another computer, the address Spotify sends your browser back to does not load. Paste that address here.")),
			m.Input(m.InputProps{ID: "spotify-pasted", Value: &pasted, Placeholder: w.T("The address your browser ended on"), Error: problem,
				OnChange: func(next string) {
					setPasted(next)
					setProblem("")
				},
				OnSubmit: func(string) { send() }, Style: m.NewStyle().WPct(100)}),
			m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Waiting for Spotify")}),
		)
	}
	buttons := make([]m.Node, 0, 4)
	if link != "" && ended == "" && failed == "" {
		buttons = append(buttons,
			m.Button(m.ButtonProps{ID: "spotify-copy", Label: w.T("Copy link"), Variant: m.ButtonFlat, Compact: true, OnClick: func() { clip.Copy(link) }}),
			m.Button(m.ButtonProps{ID: "spotify-open", Label: w.T("Open link"), Variant: m.ButtonFlat, Compact: true, OnClick: func() { nav.Link(link) }}),
			m.Button(m.ButtonProps{ID: "spotify-send", Label: w.T("Send address"), Variant: m.ButtonFlat, Compact: true, Loading: busy,
				Disabled: strings.TrimSpace(pasted) == "", OnClick: send}),
		)
	}
	label := w.T("Cancel")
	if ended != "" || failed != "" {
		label = w.T("Close")
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "spotify-close", Label: label, Variant: m.ButtonSolid, Compact: true,
		AutoFocus: ended != "" || failed != "", OnClick: p.close}))
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Sign in to Spotify"), Width: kit.DialogWidth(win.W, 84), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})
