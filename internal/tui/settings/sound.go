package settings

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The settings that name a sound device of the server's computer.
const (
	modeMicrophone = "voice.here.input_device"
	modeSpeaker    = "voice.here.output_device"
	wakeMicrophone = "wake_word.input_device"
)

// hearing is everything the Sound tab reads at once.
type hearing struct {
	*speechv1.EnvironmentReply
	mode, wake *speechv1.MicrophonesReply
	speakers   *speechv1.SpeakersReply
}

// device is a line of the Sound tab: a problem with sound, a microphone or a speaker.
type device struct {
	key, group  string
	name, about string
	state       ui.State
	uses        []string // What uses it.
	value       string   // What a setting names it by.
	settings    []string // The settings that can name it.
	detail      []string
}

// useOf names what a device setting is for.
var useOf = map[string]string{modeMicrophone: "voice mode", modeSpeaker: "voice mode", wakeMicrophone: "the wake word"}

// devices lists the problems first, then the microphones and the speakers.
func (h hearing) devices() []device {
	var all []device
	for i, p := range h.GetProblems() {
		all = append(all, device{key: "problem " + strconv.Itoa(i), group: "Needs attention", name: p.GetCause(), about: p.GetFix(), state: ui.Attention, detail: []string{p.GetFix(), p.GetDetail()}})
	}
	trouble := func(group string, said ...string) {
		for _, text := range said {
			if text != "" {
				all = append(all, device{key: group + text, group: group, name: text, state: ui.Attention})
			}
		}
	}
	const microphones, speakers = "Microphones", "Speakers"
	trouble(microphones, h.mode.GetError(), h.mode.GetWarning(), h.wake.GetWarning())
	for i, m := range h.mode.GetMicrophones() {
		d := device{key: "microphone " + strconv.Itoa(i), group: microphones, name: m.GetName(), about: m.GetHost(), value: m.GetValue(), settings: []string{modeMicrophone, wakeMicrophone}}
		if m.GetSelected() {
			d.uses = append(d.uses, useOf[modeMicrophone])
		}
		if i < len(h.wake.GetMicrophones()) && h.wake.GetMicrophones()[i].GetSelected() {
			d.uses = append(d.uses, useOf[wakeMicrophone])
		}
		if m.GetDefault() {
			d.detail = append(d.detail, "The computer uses it when nothing is chosen.")
		}
		all = append(all, d)
	}
	trouble(speakers, h.speakers.GetError(), h.speakers.GetWarning())
	for i, s := range h.speakers.GetSpeakers() {
		d := device{key: "speaker " + strconv.Itoa(i), group: speakers, name: s.GetName(), about: s.GetHost(), value: s.GetValue(), settings: []string{modeSpeaker}}
		if s.GetSelected() {
			d.uses = append(d.uses, useOf[modeSpeaker])
		}
		if s.GetDefault() {
			d.detail = append(d.detail, "The computer uses it when nothing is chosen.")
		}
		all = append(all, d)
	}
	return all
}

// aimed is a device setting and the device it gets, empty for the computer's own choice.
type aimed struct{ setting, device string }

// sound says whether the server's computer can hear and play, and picks the devices that voice mode and the wake word use there.
var sound = component.View(func(c *state.Ctx) element.Node {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (hearing, error) {
		service := speechv1connect.NewSpeechServiceClient(conn)
		var h hearing
		var err error
		if h.EnvironmentReply, err = service.Environment(ctx, &speechv1.EnvironmentRequest{}); err != nil {
			return h, err
		}
		if h.mode, err = service.Microphones(ctx, &speechv1.MicrophonesRequest{Setting: modeMicrophone}); err != nil {
			return h, err
		}
		if h.wake, err = service.Microphones(ctx, &speechv1.MicrophonesRequest{Setting: wakeMicrophone}); err != nil {
			return h, err
		}
		h.speakers, err = service.Speakers(ctx, &speechv1.SpeakersRequest{})
		return h, err
	})
	use := link.Do(c, link.Act[aimed]{Name: "Choose the device", Done: func(aimed, link.Outcome) { read.Reload() }, Call: func(ctx context.Context, conn link.Conn, a aimed) (link.Outcome, error) {
		value := icebath.ResetValue
		if a.device != "" {
			var err error
			if value, err = icebath.EncodeValue(a.device); err != nil {
				return link.Outcome{}, err
			}
		}
		saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: a.setting, Value: value, Consented: link.Consented(ctx)})
		return link.Did(saved.GetNote()), err
	}})
	return ui.Show(read, func(h hearing) element.Node {
		at, words := ui.Good, "The server's computer can record and play."
		switch {
		case !h.GetInput() && !h.GetOutput():
			at, words = ui.Off, "The server's computer has no microphone and no speaker."
		case !h.GetAvailable() || !h.GetInput():
			at, words = ui.Attention, "The server's computer cannot record."
		case !h.GetOutput():
			at, words = ui.Attention, "The server's computer cannot play."
		}
		notes := slices.Clone(h.GetNotices())
		if here.Remote() {
			notes = append(notes, "These devices belong to "+here.Name()+", not to the computer you sit at. A voice conversation in this window uses the devices of this computer.")
		}
		page := []ui.Command{ui.Can("Look again", "r", read.Reload), ui.Do("Voice mode: the computer's own microphone", "", use, aimed{modeMicrophone, ""}),
			ui.Do("Voice mode: the computer's own speaker", "", use, aimed{modeSpeaker, ""}), ui.Do("Wake word: the computer's own microphone", "", use, aimed{wakeMicrophone, ""})}
		return component.Col(ui.Filling(component.Props{Gap: 1}),
			component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, words), element.Each(notes, func(note string) string { return note }, func(_ int, note string) element.Node { return ui.Quiet(note, ui.Prose) })),
			ui.Browse(ui.Browser[device]{Label: "devices", Items: h.devices(), Key: func(d device) string { return d.key }, Group: func(d device) string { return d.group }, Page: page,
				Row: func(d device) ui.Row {
					row := ui.Row{State: d.state, Name: d.name, About: d.about}
					if len(d.uses) > 0 {
						row.State, row.Status = ui.Good, "used by "+strings.Join(d.uses, " and ")
					}
					return row
				},
				Detail: func(d device) element.Node {
					facts := []ui.Fact{}
					if d.value != "" {
						facts = append(facts, ui.Fact{Label: "Sound system", Value: d.about}, ui.Fact{Label: "Used by", Value: cmp.Or(strings.Join(d.uses, " and "), "Nothing")})
					}
					return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, component.Text(strings.TrimSpace(strings.Join(d.detail, "\n")), ui.Prose), ui.Sheet(facts...))
				},
				Commands: func(d device) []ui.Command {
					var commands []ui.Command
					for i, setting := range d.settings {
						hint := ""
						if i > 0 {
							hint = "w"
						}
						commands = append(commands, ui.Do("Use it for "+useOf[setting], hint, use, aimed{setting, d.value}))
					}
					return commands
				},
				Empty: ui.Empty("No sound devices", "The server's computer lists no microphone and no speaker.", ui.Can("Look again", "", read.Reload))}))
	})
})
