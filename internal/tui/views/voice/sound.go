package voice

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// soundProps are the props of soundTab.
type soundProps struct {
	desk desk
	rig  *rig
}

// sound is a table row for a microphone or a speaker.
type sound struct {
	name, host, value string
	standard, chosen  bool
}

// heardOn has the server computer's microphones and speakers.
type heardOn struct {
	in  *speechv1.MicrophonesReply
	out *speechv1.SpeakersReply
}

// here has this computer's microphones and speakers.
type here struct{ in, out []icebath.AudioDevice }

// soundTab shows the microphones and speakers on this computer and on the server's computer, and what keeps the server's computer from
// recording and playing.
var soundTab = component.New(func(c *state.Ctx, props soundProps) element.Node {
	d, r := props.desk, props.rig
	set := state.Use(c, r.setup)
	wake, setWake := state.UseState(c, false)
	setting := keyHereInput
	if wake {
		setting = keyWakeInput
	}
	changes := useChanges(c, d)
	environment := kit.UseQuery(c, func(ctx context.Context) (*speechv1.EnvironmentReply, error) {
		return d.speech().Environment(ctx, &speechv1.EnvironmentRequest{})
	})
	server := kit.UseQuery(c, func(ctx context.Context) (*heardOn, error) {
		in, err := d.speech().Microphones(ctx, &speechv1.MicrophonesRequest{Profile: d.profile, Setting: setting})
		if err != nil {
			return nil, err
		}
		out, err := d.speech().Speakers(ctx, &speechv1.SpeakersRequest{Profile: d.profile})
		if err != nil {
			return nil, err
		}
		return &heardOn{in: in, out: out}, nil
	}, d.profile, setting, changes)
	mine := kit.UseQuery(c, func(context.Context) (*here, error) {
		in, err := icebath.Microphones()
		if err != nil {
			return nil, err
		}
		out, err := icebath.Speakers()
		return &here{in: in, out: out}, err
	})
	what := kit.T("Show the wake word's microphone")
	if wake {
		what = kit.T("Show voice mode's microphone")
	}
	pick := func(title, picks, key string) func() {
		return func() {
			d.env.PickOption(kit.OptionPick{Title: title, Picks: picks, Key: key, Pick: func(ctx context.Context, o *configv1.Option) error {
				err := d.set(ctx, title, key, o.GetValue())
				if err == nil {
					server.Reload()
				}
				return err
			}})
		}
	}
	microphone, speaker := set.devices()
	return stack(toolbar([]kit.Action{
		{Label: kit.T("This window's microphone"), Key: "m", Do: r.chooseMicrophone},
		{Label: kit.T("This window's speaker"), Key: "s", Do: r.chooseSpeaker},
		{Label: kit.T("Server microphone"), Key: "n", Do: pick(kit.T("Server microphone"), "speech.microphone", setting)},
		{Label: kit.T("Server speaker"), Key: "k", Do: pick(kit.T("Server speaker"), "speech.speaker", keyHereSound)},
		{Label: what, Key: "w", Do: func() { setWake(!wake) }},
		{Label: kit.T("Reload"), Key: "r", Do: func() {
			environment.Reload()
			server.Reload()
			mine.Reload()
		}},
	}), scroll(
		kit.Section(kit.T("This computer"), quietly(mine, func(h *here) element.Node {
			return component.Col(component.Props{Gap: 1},
				kit.Quiet(kit.T("This window listens to: %s. It plays on: %s.", microphone, speaker)),
				soundTable(kit.T("This computer's microphones"), kit.T("This computer has no microphone."), ours(h.in, set.microphone)),
				soundTable(kit.T("This computer's speakers"), kit.T("This computer has no speaker."), ours(h.out, set.speaker)))
		})),
		kit.Section(kit.T("The server's computer"), quietly(server, func(h *heardOn) element.Node {
			return component.Col(component.Props{Gap: 1},
				warning(h.in.GetError(), h.in.GetWarning()),
				soundTable(kit.T("Server microphones"), kit.T("The server's computer has no microphone."), microphonesOf(h.in)),
				warning(h.out.GetError(), h.out.GetWarning()),
				soundTable(kit.T("Server speakers"), kit.T("The server's computer has no speaker."), speakersOf(h.out)))
		})),
		quietly(environment, surroundings),
	))
})

// quietly renders a query like kit.Load, but only as high as its content.
func quietly[R any](q kit.Query[R], render func(R) element.Node) element.Node {
	switch {
	case q.Loaded:
		return render(q.Value)
	case q.Err != nil:
		return kit.Failed(q.Err, q.Reload)
	}
	return kit.Loading("")
}

// warning shows a problem with a device list or with the chosen device.
func warning(failed, doubtful string) element.Node {
	switch {
	case failed != "":
		return kit.Banner(style.Danger, failed)
	case doubtful != "":
		return kit.Banner(style.Warning, doubtful)
	}
	return nil
}

// ours returns this computer's devices as rows and marks the window's device as chosen.
func ours(found []icebath.AudioDevice, chosen device) []sound {
	rows := make([]sound, len(found))
	for i, one := range found {
		rows[i] = sound{
			name: one.Name, host: one.Host, value: one.Value, standard: one.Default,
			chosen: one.Value == chosen.value || chosen.value == "" && one.Default,
		}
	}
	return rows
}

// microphonesOf returns the server computer's microphones as rows.
func microphonesOf(r *speechv1.MicrophonesReply) []sound {
	rows := make([]sound, len(r.GetMicrophones()))
	for i, m := range r.GetMicrophones() {
		rows[i] = sound{name: m.GetName(), host: m.GetHost(), value: m.GetValue(), standard: m.GetDefault(), chosen: m.GetSelected()}
	}
	return rows
}

// speakersOf returns the server computer's speakers as rows.
func speakersOf(r *speechv1.SpeakersReply) []sound {
	rows := make([]sound, len(r.GetSpeakers()))
	for i, s := range r.GetSpeakers() {
		rows[i] = sound{name: s.GetName(), host: s.GetHost(), value: s.GetValue(), standard: s.GetDefault(), chosen: s.GetSelected()}
	}
	return rows
}

// soundTable lists microphones or speakers.
func soundTable(label, empty string, rows []sound) element.Node {
	return kit.Table(kit.TableProps[sound]{
		Label: label, Items: rows, Empty: empty, Rows: 8, Key: func(s sound) string { return s.host + "/" + s.value },
		Columns: []kit.Column[sound]{
			{Title: label, Width: style.Fr(1), Text: func(s sound) string { return s.name }},
			{Title: kit.T("Sound system"), Width: 16, Quiet: true, Text: func(s sound) string { return s.host }},
			{Title: "", Width: 18, Tone: func(sound) style.Tone { return style.Success }, Text: func(s sound) string {
				switch {
				case s.chosen && s.standard:
					return kit.T("In use, default")
				case s.chosen:
					return kit.T("In use")
				case s.standard:
					return kit.T("Default")
				}
				return ""
			}},
		},
	})
}

// surroundings shows whether the server's computer can record and play, and why not.
func surroundings(e *speechv1.EnvironmentReply) element.Node {
	var runs []string
	for _, one := range []struct {
		so   bool
		name string
	}{
		{e.GetContainer(), kit.T("a container")}, {e.GetSsh(), kit.T("an SSH session")}, {e.GetWsl(), "WSL"}, {e.GetTermux(), "Termux"},
	} {
		if one.so {
			runs = append(runs, one.name)
		}
	}
	return component.Col(component.Props{Gap: 1},
		kit.Section(kit.T("Sound support on the server's computer"), kit.Facts(
			kit.Fact{Label: kit.T("Can record"), Value: yesNo(e.GetAvailable()), Tone: good(e.GetAvailable())},
			kit.Fact{Label: kit.T("Sound library"), Value: yesNo(e.GetPortaudio()), Tone: good(e.GetPortaudio())},
			kit.Fact{Label: kit.T("Microphone"), Value: yesNo(e.GetInput()), Tone: good(e.GetInput())},
			kit.Fact{Label: kit.T("Speaker"), Value: yesNo(e.GetOutput()), Tone: good(e.GetOutput())},
			kit.Fact{Label: kit.T("Sound server"), Value: yesNo(e.GetForwarded())},
			kit.Fact{Label: kit.T("Audio players"), Value: strings.Join(e.GetPlayers(), ", ")},
			kit.Fact{Label: kit.T("Runs in"), Value: strings.Join(runs, ", ")},
		)),
		problems(e.GetProblems(), e.GetNotices()))
}
