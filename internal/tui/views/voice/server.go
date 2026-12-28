package voice

import (
	"context"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/google/uuid"

	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	icebath "github.com/lotekrelay/icebath-server/v2"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// serverTab runs voice mode on the server computer's microphone and speaker, without a window.
var serverTab = component.New(func(c *state.Ctx, d desk) element.Node {
	env := d.env
	here := kit.UseQuery(c, func(ctx context.Context) (*speechv1.HereState, error) {
		return d.voices().HereStatus(ctx, &speechv1.HereStatusRequest{Profile: d.profile})
	}, d.profile, useChanges(c, d))
	// The settings, another window or a phrase can also start and end voice mode.
	state.UseInterval(c, 5*time.Second, here.Reload)
	now := here.Value
	start := kit.Action{Label: kit.T("Start"), Key: "s", Primary: true, Do: func() { d.startHere(here.Reload) }}
	if now.GetRunning() {
		start = kit.Action{Label: kit.T("Stop"), Key: "s", Tone: style.Danger, Do: func() { d.stopHere(here.Reload) }}
	}
	about := kit.T("Talk with the agent at the server's computer, without a window.")
	if icebath.SameComputer(env.Client.Reach().Server) {
		about = kit.T("Talk with the agent at this computer, without a window. The server runs here.")
	}
	return stack(toolbar([]kit.Action{start, d.settings("voice.here"), {Label: kit.T("Reload"), Key: "r", Do: here.Reload}}),
		kit.Quiet(about),
		kit.Load(here, func(h *speechv1.HereState) element.Node {
			if !h.GetRunning() {
				return scroll(hereStanding(h), hereFacts(h), problems(h.GetProblems(), h.GetNotices()))
			}
			return stack(hereStanding(h), hereFacts(h), watched(watchProps{desk: d, id: h.GetConversation()}))
		}))
})

// hereStanding shows whether voice mode is running, or can run, on the server's computer.
func hereStanding(h *speechv1.HereState) element.Node {
	switch {
	case h.GetRunning() && h.GetSilent():
		return kit.Banner(style.Warning, kit.T("Voice mode is running, but its microphone picks up only silence."))
	case h.GetRunning():
		return kit.Banner(style.Success, joined(kit.T("Voice mode is running on the server's computer."), h.GetHint()))
	case h.GetAvailable():
		return kit.Banner(style.Neutral, joined(kit.T("Voice mode is not running on the server's computer. You can start it."), h.GetHint()))
	}
	return kit.Banner(style.Warning, joined(kit.T("Voice mode cannot run on the server's computer."), h.GetHint()))
}

// hereFacts lists the setup for voice mode on the server's computer.
func hereFacts(h *speechv1.HereState) element.Node {
	return kit.Facts(
		kit.Fact{Label: kit.T("Talk mode"), Value: triggerWords(h.GetTrigger())},
		kit.Fact{Label: kit.T("Wake phrase"), Value: h.GetPhrase()},
		kit.Fact{Label: kit.T("Microphone"), Value: kit.Or(h.GetInput().GetName(), h.GetInput().GetSelector(), kit.T("Default microphone"))},
		kit.Fact{Label: kit.T("Microphone problem"), Value: h.GetInput().GetError(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Speaker"), Value: kit.Or(h.GetOutput().GetName(), h.GetOutput().GetSelector(), kit.T("Default speaker"))},
		kit.Fact{Label: kit.T("Speaker problem"), Value: h.GetOutput().GetError(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Profile"), Value: h.GetProfile()},
		kit.Fact{Label: kit.T("Starts with the server"), Value: yesNo(h.GetEnabled())},
	)
}

// problems lists what keeps the server's computer from recording and playing, each with its fix, and then any other notices.
func problems(found []*speechv1.Problem, notices []string) element.Node {
	if len(found) == 0 && len(notices) == 0 {
		return nil
	}
	rows := make([]element.Node, 0, len(found)+len(notices))
	for _, p := range found {
		var commands element.Node
		if p.GetDetail() != "" {
			commands = component.CodeBlock(component.CodeBlockProps{Code: p.GetDetail(), Language: "sh"})
		}
		rows = append(rows, component.Col(component.Props{}, kit.Toned(p.GetCause(), style.Warning), component.Text(p.GetFix()), commands))
	}
	for _, n := range notices {
		rows = append(rows, kit.Quiet(n))
	}
	return kit.Section(kit.T("Sound on the server's computer"), component.Col(component.Props{Gap: 1}, rows...))
}

// startHere asks how to run voice mode on the server's computer, and starts it.
func (d desk) startHere(done func()) {
	title := kit.T("Start voice mode on the server's computer")
	d.env.Go(title, func(ctx context.Context) error {
		microphones, speakers, err := d.devices(ctx, keyHereInput)
		if err != nil {
			return err
		}
		d.env.Ask(title, kit.FormProps{
			Message: &speechv1.HereStartRequest{Profile: d.profile, SessionId: d.session()}, Yes: kit.T("Start"),
			Labels: map[string]string{
				"session_id": kit.T("Session"), "trigger": kit.T("Talk mode"), "input_device": kit.T("Microphone"),
				"output_device": kit.T("Speaker"), "persist": kit.T("Always start it with the server"),
			},
			Hints: map[string]string{
				"session_id":    kit.T("The session to talk in. The session open in the chat is already filled in. If you leave it empty, the settings decide."),
				"trigger":       kit.T("If you do not set this, the settings decide. \"Push\" listens only when a window tells it to."),
				"input_device":  kit.T("A microphone on the server's computer. If you do not choose a microphone, the settings decide."),
				"output_device": kit.T("A speaker on the server's computer. If you do not choose a speaker, the settings decide."),
			},
			Choices: map[string][]kit.Choice{"input_device": microphones, "output_device": speakers},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				answer, err := d.voices().StartHere(ctx, m.(*speechv1.HereStartRequest))
				if err != nil {
					return d.told(title, err)
				}
				said := answer.GetHint()
				if answer.GetPersisted() {
					said = joined(kit.T("It always starts with the server."), said)
				}
				d.env.Notify(style.Success, kit.T("Voice mode is running"), said)
				done()
				return nil
			},
		})
		return nil
	})
}

// stopHere asks whether voice mode on the server's computer should stay off, and stops it.
func (d desk) stopHere(done func()) {
	d.env.Choose(kit.Choosing{Title: kit.T("Stop voice mode on the server's computer"), Options: []kit.Choice{
		{Value: "once", Label: kit.T("Stop"), About: kit.T("The settings decide when it starts again")},
		{Value: "off", Label: kit.T("Stop and keep it off"), About: kit.T("It no longer starts with the server")},
	}, Pick: func(ctx context.Context, value string) error {
		_, err := d.voices().StopHere(ctx, &speechv1.HereStopRequest{Persist: value == "off", RequestId: uuid.NewString()})
		if err == nil {
			d.env.Notify(style.Success, kit.T("Voice mode has stopped"), "")
			done()
		}
		return err
	}})
}

// devices returns the server computer's microphones and speakers as choices.
func (d desk) devices(ctx context.Context, setting string) (microphones, speakers []kit.Choice, err error) {
	in, err := d.speech().Microphones(ctx, &speechv1.MicrophonesRequest{Profile: d.profile, Setting: setting})
	if err != nil {
		return nil, nil, err
	}
	out, err := d.speech().Speakers(ctx, &speechv1.SpeakersRequest{Profile: d.profile})
	if err != nil {
		return nil, nil, err
	}
	badge := func(standard bool) string {
		if standard {
			return kit.T("Default")
		}
		return ""
	}
	for _, m := range in.GetMicrophones() {
		microphones = append(microphones, kit.Choice{Value: m.GetValue(), Label: m.GetName(), About: m.GetHost(), Badge: badge(m.GetDefault())})
	}
	for _, s := range out.GetSpeakers() {
		speakers = append(speakers, kit.Choice{Value: s.GetValue(), Label: s.GetName(), About: s.GetHost(), Badge: badge(s.GetDefault())})
	}
	return microphones, speakers, nil
}
