package speak

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Voice is the panel of voice: the ways to talk with what they need, voice mode on the server's own computer, and every open voice
// conversation of the profile.
func Voice() element.Node { return voiceView() }

var voiceView = component.View(func(c *state.Ctx) element.Node {
	if !state.Use(c, at).ready() {
		return ui.Quiet("This window has no sound.")
	}
	return voicePanel()
})

var voicePanel = component.View(func(c *state.Ctx) element.Node {
	part := state.UseBinding(c, state.Default("talk"))
	return ui.Parts("Voice", part, ui.Part{ID: "talk", Label: "Talk", Content: talkPart()},
		ui.Part{ID: "here", Label: "On the server", Content: herePart()}, ui.Part{ID: "open", Label: "Open", Content: openPart()})
})

// standing is what the server says about voice in the profile.
type standing struct {
	voice *speechv1.VoiceReply
	wake  *speechv1.WakeStatusReply
	live  *speechv1.TalkReply
}

// talkPart starts each way to talk, says whether what it needs can run, and holds the choices for the next conversation.
var talkPart = component.View(func(c *state.Ctx) element.Node {
	chat, d := state.Use(c, thread.Current), state.Use(c, at)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (standing, error) {
		speech := speechv1connect.NewSpeechServiceClient(conn)
		voice, err := speech.Voice(ctx, &speechv1.VoiceRequest{Profile: chat.Profile})
		if err != nil {
			return standing{}, err
		}
		wake, err := speech.WakeStatus(ctx, &speechv1.WakeStatusRequest{Profile: chat.Profile, ClientCapture: true})
		if err != nil {
			return standing{}, err
		}
		live, err := speech.Talk(ctx, &speechv1.TalkRequest{Profile: chat.Profile})
		return standing{voice, wake, live}, err
	}, chat.Profile)
	// Starting and ending either changes what the server says about them. What shows stays until the answer is there.
	waits := d.standby.State().run != nil
	was := state.UseRef(c, [2]bool{waits, d.voice.On})
	state.UseEffect(c, func() state.Cleanup {
		if now := [2]bool{waits, d.voice.On}; now != was.Current {
			was.Current = now
			read.Reload()
		}
		return nil
	}, state.On(waits, d.voice.On))
	return ui.Show(read, func(s standing) element.Node { return talkView(s) })
})

var talkView = component.New(func(c *state.Ctx, s standing) element.Node {
	d, nav := state.Use(c, at), state.Use(c, shell.Current)
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	now := state.Use(c, d.told)
	mode, wake := s.voice.GetMode(), s.voice.GetWake()

	usual := asSet.trigger(s.voice)
	start := func(label, letter string, how way) ui.Command {
		k := ui.Can(label, letter, func() { d.begin(how) })
		k.Busy = d.opening.Pending()
		return k
	}
	var ways []element.Node
	add := func(k ui.Command, about string, trigger link.Trigger) {
		if d.voice.On && d.voice.Trigger == trigger {
			k = ui.Can("End voice", k.Keys[0], d.end)
		} else if usual == trigger {
			about = event.KeyName(voiceKey) + " starts this one. " + about
		}
		ui.UseCommands(c, k)
		ways = append(ways, component.Row(component.Props{Key: k.Keys[0], Gap: 2, FlexShrink: style.Off},
			component.Col(component.Props{Width: 21, FlexShrink: style.Off, AlignItems: style.Start}, ui.Button(k, false)), ui.Quiet(about, ui.Prose, ui.Fill)))
	}
	add(start("Hands-free", "h", handsFree), "It listens all the time, and again after each reply.", link.HandsFree)
	add(start("Push to talk", "p", pushing), "It listens while you press the talk key.", link.PushToTalk)
	add(start("Wake word", "w", waking), "It waits for \""+wake.GetPhrase()+"\" before each exchange.", link.WakeWord)

	wait := ui.Do("Wait for the phrase", "l", d.standby, !wake.GetEnabled())
	about := "It listens for the phrase while you type, and voice starts when you say it."
	waits := []ui.Command{wait}
	if d.standby.State().begun {
		pause := ui.Do("Pause", "u", d.pausing, true)
		if now.asleep {
			about, pause = "It is paused.", ui.Do("Resume", "u", d.pausing, false)
		} else if at := d.standby.State(); at.run != nil {
			about = "It listens for \"" + at.arming.GetPhrase() + "\"."
		}
		waits = []ui.Command{ui.Can("Stop waiting", "l", d.standby.Cancel), pause}
	}
	setup := ui.Can("Set up voice", "s", func() { setUp(nav) })
	ui.UseCommands(c, append(waits, setup)...)

	return component.ScrollView(component.ScrollViewProps{Label: "Ways to talk", Style: style.Merge(ui.Fill, style.Style{Gap: 1})},
		element.FragmentWithRef(first, component.Col(component.Props{FlexShrink: style.Off}, ways...)),
		component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("What it runs on"), ui.Sheet(facts(s)...),
			component.Row(component.Props{Padding: style.Edges{Top: 1}}, ui.Button(setup, false))),
		component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("Without a conversation"), ui.Quiet(about, ui.Prose), steady(waits...)),
		choose(mode, wake), equipment())
})

// facts say what recognizes, what speaks and what wakes, and whether each can run.
func facts(s standing) []ui.Fact {
	heard, spoken, wake := s.voice.GetRecognition(), s.voice.GetSpeaking(), s.voice.GetWake()
	service := func(label, title, state string, h *speechv1.Hindrance, on bool) ui.Fact {
		f := ui.Fact{Label: label, Value: strings.TrimSpace(cmp.Or(title, "None") + ", " + strings.ToLower(cmp.Or(state, "ready"))), State: ui.Good}
		if h != nil || !on {
			f.State, f.Notes = ui.Failed, []string{sentence(lacking(h, "it is off")), remedy(h)}
			if h.GetLack() == speechv1.Lack_LACK_INSTALL {
				f.State = ui.Attention
			}
		}
		return f
	}
	hears := service("Hears you", cmp.Or(heard.GetTitle(), heard.GetProvider()), heard.GetState(), heard.GetHindrance(), heard.GetEnabled())
	if hears.State == ui.Good && heard.GetLive() {
		hears.Notes = []string{"It writes the words as you say them."}
	}
	speaks := service("Reads aloud", cmp.Or(spoken.GetTitle(), spoken.GetVoice()), spoken.GetState(), spoken.GetHindrance(), true)
	phrase := ui.Fact{Label: "Wake word", Value: "\"" + wake.GetPhrase() + "\"", State: ui.Good}
	if engine := s.wake.GetProvider(); engine != "" {
		phrase.Notes = append(phrase.Notes, "Heard by "+engine+".")
	}
	switch {
	case !s.wake.GetAvailable():
		phrase.State, phrase.Notes = ui.Failed, append(phrase.Notes, sentence(s.wake.GetHint()))
	case !wake.GetEnabled():
		phrase.State, phrase.Notes = ui.Off, append(phrase.Notes, "The wake word is off in this profile.")
	}
	all := []ui.Fact{hears, speaks, phrase}
	if phrases := s.voice.GetMode().GetStopPhrases(); len(phrases) > 0 {
		all = append(all, ui.Fact{Label: "Ends when you say", Value: strings.Join(phrases, ", ")})
	}
	if s.live.GetMode() == "live" {
		live := ui.Fact{Label: "Live voice", Value: cmp.Or(s.live.GetTitle(), "None"), Notes: []string{"A web browser talks with it. This window records, writes down, answers and reads."}}
		if !s.live.GetAvailable() {
			live.State, live.Notes = ui.Attention, append([]string{sentence(s.live.GetReason())}, live.Notes...)
		}
		all = append(all, live)
	}
	return slices.Clip(all)
}

type chooseProps struct {
	mode *speechv1.Mode
	wake *speechv1.Wake
}

func choose(mode *speechv1.Mode, wake *speechv1.Wake) element.Node {
	return chooseView(chooseProps{mode, wake})
}

// chooseView holds what the next conversation does otherwise than the profile says.
var chooseView = component.New(func(c *state.Ctx, p chooseProps) element.Node {
	d := state.Use(c, at)
	yes := func(on bool) string {
		if on {
			return "yes"
		}
		return "no"
	}
	either := func(set bool) []component.Choice[string] {
		return []component.Choice[string]{{Item: component.Item{Label: "As set (" + yes(set) + ")"}}, {Item: component.Item{Label: "Yes"}, Value: "yes"}, {Item: component.Item{Label: "No"}, Value: "no"}}
	}
	scopes := map[string]string{"all": "Every reply", "voice_only": "Replies to what I said"}
	replies := []component.Choice[string]{{Item: component.Item{Label: "As set (" + strings.ToLower(cmp.Or(scopes[p.mode.GetSpeakScope()], p.mode.GetSpeakScope())) + ")"}},
		{Item: component.Item{Label: scopes["all"]}, Value: "all"}, {Item: component.Item{Label: scopes["voice_only"]}, Value: "voice_only"}}
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("The next conversation"),
		pick("Reads replies aloud", d.chosen.Field(func(o *choices) *string { return &o.aloud }), either(p.mode.GetSpeak())),
		pick("Which replies", d.chosen.Field(func(o *choices) *string { return &o.scope }), replies),
		pick("Listens again after a reply", d.chosen.Field(func(o *choices) *string { return &o.again }), either(p.mode.GetHandsFree())),
		pick("New chat per wake phrase", d.chosen.Field(func(o *choices) *string { return &o.fresh }), either(p.wake.GetNewSession())))
})

// pick is a labelled choice on one line.
func pick(label string, value state.Binding[string], options []component.Choice[string]) element.Node {
	props := component.SelectProps[string]{Choices: component.Choices[string]{Options: options}}
	props.Label, props.Value = label, value
	return ui.Select(props)
}

// equipment picks the microphone and the speaker of this computer. It lists them and opens neither.
var equipment = component.View(func(c *state.Ctx) element.Node {
	if state.Use(c, at).sound.devices == nil {
		return nil
	}
	return picks()
})

var picks = component.View(func(c *state.Ctx) element.Node {
	d := state.Use(c, at)
	found := link.Load(c, func(context.Context, link.Conn) (devices, error) { return d.sound.devices() })
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("This computer"), ui.Show(found, func(all devices) element.Node {
		return component.Col(component.Props{},
			pick("Microphone", d.device.Field(func(p *pair) *string { return &p.Microphone }), offered(all.microphones, d.device.Get().Microphone)),
			pick("Speaker", d.device.Field(func(p *pair) *string { return &p.Speaker }), offered(all.speakers, d.device.Get().Speaker)))
	}))
})

// offered lists devices behind the default of the system. A device that was picked and is gone stays in the list and says so.
func offered(all []icebath.AudioDevice, picked string) []component.Choice[string] {
	usual := "The system's default"
	options := []component.Choice[string]{{}}
	for _, one := range all {
		if one.Default {
			usual += " (" + one.Name + ")"
		}
		options = append(options, component.Choice[string]{Item: component.Item{ID: one.Value, Label: one.Value}, Value: one.Value})
	}
	options[0].Label = usual
	if picked != "" && !slices.ContainsFunc(all, func(one icebath.AudioDevice) bool { return one.Value == picked }) {
		options = append(options, component.Choice[string]{Item: component.Item{ID: picked, Label: picked + " (not connected)"}, Value: picked})
	}
	return options
}

// steady shows commands in a row in which a control keeps the keyboard while its command turns into the other half of it, as from Start to
// Stop. The two halves have the same key.
func steady(commands ...ui.Command) element.Node {
	return component.Row(component.Props{Gap: 1, FlexWrap: style.On, FlexShrink: style.Off},
		element.Each(commands, func(k ui.Command) string { return k.Keys[0] }, func(_ int, k ui.Command) element.Node { return ui.Button(k, false) }))
}
