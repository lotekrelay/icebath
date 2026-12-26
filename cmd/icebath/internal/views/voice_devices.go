package views

import (
	"cmp"
	"context"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// voiceWindowValue begins a picker choice's value when the choice picks this computer's device for this window, not a setting.
const voiceWindowValue = "window\x00"

// voiceServerDevices are the server's microphones and speakers, each marked when a voice setting picks it.
type voiceServerDevices struct {
	// microphones are resolved for wake_word.input_device, and here for voice.here.input_device
	microphones, here *speechv1.MicrophonesReply
	// speakers are resolved for voice.here.output_device
	speakers *speechv1.SpeakersReply
}

// voiceReadDevices reads the server's microphones and speakers, marked where profile's settings pick them.
func voiceReadDevices(ctx context.Context, conn core.Conn, profile string) (voiceServerDevices, error) {
	speech := speechv1connect.NewSpeechServiceClient(conn)
	microphones, err := speech.Microphones(ctx, &speechv1.MicrophonesRequest{Profile: profile, Setting: voiceWakeInput})
	if err != nil {
		return voiceServerDevices{}, err
	}
	here, err := speech.Microphones(ctx, &speechv1.MicrophonesRequest{Profile: profile, Setting: voiceHereInput})
	if err != nil {
		return voiceServerDevices{}, err
	}
	speakers, err := speech.Speakers(ctx, &speechv1.SpeakersRequest{Profile: profile})
	if err != nil {
		return voiceServerDevices{}, err
	}
	return voiceServerDevices{microphones: microphones, here: here, speakers: speakers}, nil
}

// voiceWindowDevices are this computer's microphones and speakers.
type voiceWindowDevices struct {
	// microphones and speakers are the devices in system order
	microphones, speakers []icebath.AudioDevice
	// problem says why they could not be listed
	problem string
}

// voiceDevice is one row in the devices part: the server's sound, or one microphone or speaker.
type voiceDevice struct {
	// key tells the row from the others
	key string
	// sound marks the row about the server's sound
	sound bool
	// server says the device is on the server's computer, and speaker that it plays rather than hears
	server, speaker bool
	// name and host describe the device, and value selects it in a setting or a voice helper
	name, host, value string
	// standard marks the device the system uses when nothing is chosen
	standard bool
	// wake, here and window say the wake word, voice mode on the server's computer, or this window's trials use it
	wake, here, window bool
}

// voiceDevicesPart lists the server's sound and the microphones and speakers on the server's computer and on this computer, and picks
// the devices the wake word, voice mode on the server's computer and this window use.
var voiceDevicesPart = m.Component(func(c *m.Ctx, p voiceProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	link := kit.UseLink(c)
	chosen := m.UseStoreSelect(c, app.Prefs, voiceChosen)
	server := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (voiceServerDevices, error) {
		return voiceReadDevices(ctx, conn, p.profile)
	}, nil, p.profile, p.tick)
	sound := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.EnvironmentReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Environment(ctx, &speechv1.EnvironmentRequest{})
	}, nil, p.tick)
	own := kit.UseLoad(c, func(context.Context, core.Conn) (voiceWindowDevices, error) {
		return voiceReadWindowDevices(app, w), nil
	}, nil)
	remote := !link.Reach.Local && link.Reach.Server != ""
	done := p.reload
	use := func(key, value string) func() {
		return func() {
			run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
				said, err := voiceSet(ctx, conn, p.profile, key, value)
				voiceSaid(app, said)
				return err
			}, done)
		}
	}
	pick := func(key, picks, title string, speaker bool) func() {
		return func() {
			nav.Ask(func(close func()) m.Node {
				return voiceDevicePicker(voiceDevicePickerProps{profile: p.profile, key: key, picks: picks, title: title, speaker: speaker, remote: remote,
					done: done, close: close})
			})
		}
	}

	items := []voiceDevice{{key: "sound", sound: true}}
	devices := server.Value
	for _, microphone := range devices.microphones.GetMicrophones() {
		here := false
		for _, candidate := range devices.here.GetMicrophones() {
			here = here || candidate.GetValue() == microphone.GetValue() && candidate.GetSelected()
		}
		items = append(items, voiceDevice{key: "server-microphone:" + microphone.GetValue(), server: true, name: microphone.GetName(),
			host: microphone.GetHost(), value: microphone.GetValue(), standard: microphone.GetDefault(), wake: microphone.GetSelected(), here: here,
			window: !remote && chosen.microphone == microphone.GetValue()})
	}
	for _, speaker := range devices.speakers.GetSpeakers() {
		items = append(items, voiceDevice{key: "server-speaker:" + speaker.GetValue(), server: true, speaker: true, name: speaker.GetName(),
			host: speaker.GetHost(), value: speaker.GetValue(), standard: speaker.GetDefault(), here: speaker.GetSelected(),
			window: !remote && chosen.speaker == speaker.GetValue()})
	}
	if remote {
		for _, microphone := range own.Value.microphones {
			items = append(items, voiceDevice{key: "window-microphone:" + microphone.Value, name: microphone.Name, host: microphone.Host,
				value: microphone.Value, standard: microphone.Default, window: chosen.microphone == microphone.Value})
		}
		for _, speaker := range own.Value.speakers {
			items = append(items, voiceDevice{key: "window-speaker:" + speaker.Value, speaker: true, name: speaker.Name, host: speaker.Host,
				value: speaker.Value, standard: speaker.Default, window: chosen.speaker == speaker.Value})
		}
	}
	page := p.frame(w, nav, "voice.here", run.Busy || server.Loading && server.Ready,
		kit.Action{Key: "m", Title: w.T("wake microphone"), Run: pick(voiceWakeInput, "speech.microphone", w.T("Wake word microphone"), false)},
		kit.Action{Key: "h", Title: w.T("voice mode microphone"), Run: pick(voiceHereInput, "speech.microphone",
			w.T("Microphone for voice mode on the server's computer"), false)},
		kit.Action{Key: "p", Title: w.T("voice mode speaker"), Run: pick(voiceHereOutput, "speech.speaker",
			w.T("Speaker for voice mode on the server's computer"), true)},
	)
	if !server.Ready && !sound.Ready {
		problem := cmp.Or(server.Problem, sound.Problem)
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: problem == "", Problem: problem}))
	}

	return kit.Browse(kit.BrowseProps[voiceDevice]{
		Page:  page,
		ID:    "voice-devices",
		Items: items,
		Row: func(device voiceDevice) kit.Row {
			if device.sound {
				row := kit.Row{Key: device.key, Title: w.T("Sound on the server's computer"), Tone: core.ToneGood, Note: w.T("records and plays")}
				switch {
				case !sound.Ready:
					row.Busy, row.Note = sound.Problem == "", sound.Problem
				case !sound.Value.GetAvailable():
					row.Tone = core.ToneWarn
					row.Note = w.N(len(sound.Value.GetProblems()), "%d problem", "%d problems", len(sound.Value.GetProblems()))
				}
				return row
			}
			var uses []string
			if device.wake {
				uses = append(uses, w.T("wake word"))
			}
			if device.here {
				uses = append(uses, w.T("voice mode there"))
			}
			if device.window {
				uses = append(uses, w.T("this window"))
			}
			row := kit.Row{Key: device.key, Title: kit.OneLine(cmp.Or(device.name, device.value)), Note: w.List(uses...), Group: voiceDeviceGroup(w, device),
				Badge: voiceIf(device.standard, w.T("default")), Tone: core.ToneGood, Plain: len(uses) == 0, Find: device.host}
			return row
		},
		Detail: func(device voiceDevice) m.Node {
			if device.sound {
				return voiceSoundDetail(sound)
			}
			warning, failed := devices.microphones.GetWarning(), devices.microphones.GetError()
			if device.speaker {
				warning, failed = devices.speakers.GetWarning(), devices.speakers.GetError()
			}
			if !device.server {
				warning, failed = "", own.Value.problem
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(device.name, device.value)), voiceDeviceGroup(w, device)),
				kit.Facts([]kit.Fact{
					{Name: w.T("Audio system"), Value: device.host},
					{Name: w.T("System default"), Value: llamacppYes(w, device.standard)},
					{Name: w.T("Wake word"), Value: llamacppYes(w, device.wake)},
					{Name: w.T("Voice mode there"), Value: llamacppYes(w, device.here)},
					{Name: w.T("This window"), Value: llamacppYes(w, device.window)},
					{Name: w.T("Selected as"), Value: device.value, Code: true},
					{Name: w.T("Warning"), Value: warning, Tone: core.ToneWarn},
					{Name: w.T("Problem"), Value: failed, Tone: core.ToneError},
				}),
			)
		},
		Actions: func(device voiceDevice) []kit.Action {
			if device.sound {
				commands := ""
				for _, problem := range sound.Value.GetProblems() {
					if detail := strings.TrimSpace(problem.GetDetail()); detail != "" {
						commands = strings.TrimSpace(commands + "\n" + detail)
					}
				}
				return []kit.Action{{Key: "c", Title: w.T("copy fixes"), Quiet: commands == "",
					Off: off(commands == "", w.T("No problem has commands that fix it.")), Run: func() {
						clip.Copy(commands)
						app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Copied"),
							Text: w.T("Copied sound fix commands to clipboard. Run them on the server's computer.")})
					}}}
			}
			window := kit.Action{Key: "w", Title: w.T("use in this window"), Off: off(device.window, w.T("This window uses this device already.")),
				Run: func() {
					app.SetPrefs(func(prefs *core.Prefs) {
						if device.speaker {
							prefs.Speaker = device.value
						} else {
							prefs.Microphone = device.value
						}
					})
				}}
			switch {
			case !device.server:
				window.Key, window.Main = "enter", true
				return []kit.Action{window}
			case device.speaker:
				acts := []kit.Action{{Key: "enter", Title: w.T("use for voice mode there"), Main: true,
					Off: off(device.here, w.T("Voice mode there uses this speaker already.")), Run: use(voiceHereOutput, device.value)}}
				if !remote {
					acts = append(acts, window)
				}
				return acts
			}
			acts := []kit.Action{
				{Key: "enter", Title: w.T("use for the wake word"), Main: true, Off: off(device.wake, w.T("The wake word hears this microphone already.")),
					Run: use(voiceWakeInput, device.value)},
				{Key: "u", Title: w.T("use for voice mode there"), Off: off(device.here, w.T("Voice mode there hears this microphone already.")),
					Run: use(voiceHereInput, device.value)},
			}
			if !remote {
				acts = append(acts, window)
			}
			return acts
		},
	})
})

// voiceReadWindowDevices lists this computer's microphones and speakers.
func voiceReadWindowDevices(app *core.App, w *lang.Language) voiceWindowDevices {
	var held voiceWindowDevices
	microphones, err := icebath.Microphones()
	if err != nil {
		held.problem = app.Say(err)
	}
	speakers, err := icebath.Speakers()
	if err != nil && held.problem == "" {
		held.problem = app.Say(err)
	}
	if held.problem != "" {
		held.problem = w.T("This computer's devices could not be listed: %s", held.problem)
	}
	held.microphones, held.speakers = microphones, speakers
	return held
}

// voiceDeviceGroup returns a device's group heading.
func voiceDeviceGroup(w *lang.Language, device voiceDevice) string {
	switch {
	case device.server && device.speaker:
		return w.T("The server's speakers")
	case device.server:
		return w.T("The server's microphones")
	case device.speaker:
		return w.T("This computer's speakers")
	}
	return w.T("This computer's microphones")
}

// voiceSoundDetail draws whether the server's computer can record and play sound, the problems that keep it from doing so, and the fix
// for each.
var voiceSoundDetail = m.Component(func(c *m.Ctx, sound kit.Load[*speechv1.EnvironmentReply]) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	if !sound.Ready {
		if sound.Problem != "" {
			return m.Text(sound.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
		}
		return m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	}
	env := sound.Value
	var where []string
	for _, place := range []struct {
		holds bool
		word  string
	}{{env.GetTermux(), w.T("Termux")}, {env.GetWsl(), w.T("WSL")}, {env.GetSsh(), w.T("an SSH session")},
		{env.GetContainer(), w.T("a container")}} {
		if place.holds {
			where = append(where, place.word)
		}
	}
	about := w.T("The server's computer records and plays sound.")
	if !env.GetAvailable() {
		about = w.T("Something keeps the server's computer from recording sound.")
	}
	nodes := []m.Node{
		kit.Heading(th, w.T("Sound on the server's computer"), about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Sound library"), Value: w.OnOff(env.GetPortaudio())},
			{Name: w.T("Microphone"), Value: w.OnOff(env.GetInput())},
			{Name: w.T("Speaker"), Value: w.OnOff(env.GetOutput())},
			{Name: w.T("Sound server"), Value: voiceIf(env.GetForwarded(), w.T("reached"))},
			{Name: w.T("Players"), Value: w.List(env.GetPlayers()...)},
			{Name: w.T("Runs in"), Value: w.List(where...)},
		}),
	}
	for n, problem := range env.GetProblems() {
		rows := []m.Node{m.Text(kit.Clean(problem.GetCause()), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord))}
		if fix := kit.Quiet(th, problem.GetFix()); fix != nil {
			rows = append(rows, fix)
		}
		if block := kit.Block(th, problem.GetDetail()); block != nil {
			rows = append(rows, block)
		}
		nodes = append(nodes, m.Col(m.Props{Key: "problem:" + w.Number(n), Style: m.NewStyle().WPct(100)}, rows...))
	}
	if items := kit.Items(th, core.ToneInfo, env.GetNotices()...); items != nil {
		nodes = append(nodes, kit.Part(th, w.T("Good to know"), items))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// voiceDevicePickerProps configure the picker for a device setting.
type voiceDevicePickerProps struct {
	// profile is the profile to change the setting in, empty to change the window's profile
	profile string
	// key is the setting, picks its picker kind, and title what the picker asks
	key, picks, title string
	// speaker says the setting picks a speaker rather than a microphone
	speaker bool
	// remote says this window runs on a different computer from the server
	remote bool
	// done hears that the choice changed, and close closes the picker
	done, close func()
}

// voiceDevicePicker lists the choices the server gives for a device setting. When the window runs on another computer and the picker
// prefers the client's own devices, it also lists this computer's devices, which this window's trials then use.
var voiceDevicePicker = m.Component(func(c *m.Ctx, p voiceDevicePickerProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	chosen := m.UseStoreSelect(c, app.Prefs, voiceChosen)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: p.profile, Key: p.key, Picks: p.picks})
	}, nil)
	own := kit.UseLoad(c, func(context.Context, core.Conn) (voiceWindowDevices, error) {
		if !p.remote {
			return voiceWindowDevices{}, nil
		}
		return voiceReadWindowDevices(app, w), nil
	}, nil)
	current := ""
	options := make([]kit.Option, 0, len(listed.Value.GetOptions()))
	for _, option := range listed.Value.GetOptions() {
		if option.GetCurrent() {
			current = option.GetValue()
		}
		options = append(options, kit.Option{Value: option.GetValue(), Title: kit.OneLine(cmp.Or(option.GetTitle(), option.GetValue())),
			About: kit.OneLine(option.GetDescription()), Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
	}
	if p.remote && listed.Value.GetLocality() == configv1.PickerLocality_PICKER_LOCALITY_CLIENT_PREFERRED {
		devices := own.Value.microphones
		held := chosen.microphone
		if p.speaker {
			devices, held = own.Value.speakers, chosen.speaker
		}
		for _, device := range devices {
			badge := voiceIf(device.Default, w.T("default"))
			if device.Value == held {
				badge = w.T("this window")
			}
			options = append(options, kit.Option{Value: voiceWindowValue + device.Value, Title: kit.OneLine(cmp.Or(device.Name, device.Value)),
				About: device.Host, Badge: badge, Group: w.T("This computer, for this window")})
		}
	}
	problem := listed.Problem
	if problem == "" && listed.Value.GetNote() != "" && len(options) == 0 {
		problem = listed.Value.GetNote()
	}
	return kit.Pick(kit.PickProps{
		Title: p.title, Options: options, Current: current, Loading: !listed.Ready && listed.Problem == "", Problem: problem,
		Custom: listed.Value.GetAllowCustom(), Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			if device, ok := strings.CutPrefix(value, voiceWindowValue); ok {
				app.SetPrefs(func(prefs *core.Prefs) {
					if p.speaker {
						prefs.Speaker = device
					} else {
						prefs.Microphone = device
					}
				})
				return nil
			}
			var sets map[string]string
			for _, option := range listed.Value.GetOptions() {
				if option.GetValue() == value {
					sets = option.GetSets()
				}
			}
			said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
				return voicePickSet(ctx, conn, p.profile, p.key, value, sets)
			})
			if err == nil {
				voiceSaid(app, said)
				p.done()
			}
			return err
		},
	})
})

// voicePickSet saves a picker's choice to key, together with the settings the choice sets beside it in one write, and returns what the
// server said about the change.
func voicePickSet(ctx context.Context, conn core.Conn, profile, key, value string, sets map[string]string) (string, error) {
	if len(sets) == 0 {
		return voiceSet(ctx, conn, profile, key, value)
	}
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return "", err
	}
	values := []*configv1.KeyValue{{Key: key, Value: encoded}}
	for beside, set := range sets {
		values = append(values, &configv1.KeyValue{Key: beside, Value: set})
	}
	answer, err := configv1connect.NewConfigServiceClient(conn).SetAll(ctx, &configv1.SetAllRequest{Profile: profile, Values: values})
	return answer.GetNote(), err
}
