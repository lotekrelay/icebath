package speak

import (
	"cmp"
	"strings"
	"time"

	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	icebath "github.com/lotekrelay/icebath-server/v2"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// holdFrom is how long the talk key is down before letting go of it ends what is said. A shorter press leaves the microphone open until the
// next one.
const holdFrom = 350 * time.Millisecond

// scene is what the strip shows: how voice stands, in words, and what can be done now.
type scene struct {
	mark  ui.State
	head  string       // The one thing that holds, such as "Listening".
	about string       // What it does with that.
	words string       // The words heard, or the sentence being read.
	tip   bool         // What it says there is how to go on.
	stage bool         // What it does with that says more than the words, where there is room for one of them.
	heard bool         // The words come as they are said, so the last ones show when there is no room for all.
	wrong bool         // The words say what failed.
	fault bool         // It is a failure, which shows whole.
	can   []ui.Command // The controls, with those that have a key first.
}

// Strip shows a voice conversation, a dictation, reading aloud or the wait for the wake phrase above the message field, and nothing while
// there is none.
func Strip() element.Node { return stripView() }

var stripView = component.View(func(c *state.Ctx) element.Node {
	if !state.Use(c, at).ready() {
		return nil
	}
	return strip()
})

var strip = component.View(func(c *state.Ctx) element.Node {
	l, chat, d, nav := state.Use(c, link.Current), state.Use(c, thread.Current), state.Use(c, at), state.Use(c, shell.Current)
	open, now := useOpen(c, d.sound.window), state.Use(c, d.told)
	holds := state.Use(c, app.Current).Capabilities().KittyKeyboard

	down := state.UseRef(c, time.Time{})
	do := func(act func(*icebath.Conversation) error) func() {
		return func() {
			if talks := l.Conversation(); talks != nil {
				complain(l, act(talks))
			}
		}
	}
	press := do((*icebath.Conversation).Press)
	talk := func() {
		down.Current = time.Now()
		press()
	}

	var s scene
	outcome, tried := d.opening.Outcome()
	_, reads := d.reading.On()
	switch {
	case d.writing.Pending():
		s = d.dictating(l, open)
	case d.voice.On:
		s = d.talking(now, open, holds, talk, do)
		if d.voice.Session != "" && d.voice.Session != chat.ID {
			if s.tip { // The keys say as much.
				s.about = ""
			}
			s.about = sentenceCase(strings.TrimSpace(s.about + " in another conversation"))
			s.can = append(s.can, ui.Can("Show it", "", func() { chat.Open(cmp.Or(now.woke.GetProfile(), chat.Profile), d.voice.Session) }))
		}
		if reads {
			s.can = append([]ui.Command{key("Stop reading", aloudKey, d.quiet)}, without(s.can, aloudKey)...)
		}
		if tried && !outcome.OK() { // Another way to talk was asked for and did not start, so this one goes on.
			s.words, s.wrong = outcome.Text(), true
		}
	case d.opening.Pending():
		s = scene{mark: ui.Working, head: "Starting voice"}
	case tried && !outcome.OK():
		s = d.failed(nav, chat, outcome.Text())
	case now.run > 0 && !now.closed:
		if text, plain := now.ending(d.voice); !plain {
			s = d.failed(nav, chat, text)
			if program := now.need.GetProgram(); program != "" {
				s.can = append([]ui.Command{ui.Can("Install it", "", func() { d.settle(); chat.Say("/programs install " + program) })}, s.can...)
			}
			if d.voice.Trigger == link.WakeWord || strings.Contains(strings.ToLower(text), "wake") {
				s.can = append([]ui.Command{ui.Can("Talk without the phrase", "", func() { d.begin(unwoken) })}, s.can...)
			}
		}
	case reads:
		s = scene{head: "Reading aloud", words: first(d.reading), can: []ui.Command{key("Stop reading", aloudKey, d.quiet)}}
	case d.standby.State().begun:
		s = d.waiting(now, open)
	}

	if (d.voice.On || d.opening.Pending()) && !d.writing.Pending() {
		s.can = append(s.can, ui.Can("End", voiceKey, d.end))
	}
	var commands []ui.Command
	for _, k := range s.can {
		if len(k.Keys) == 0 || k.Keys[0] != voiceKey { // The place registers that one for every page.
			commands = append(commands, k)
		}
	}
	idle := !d.voice.On && !d.opening.Pending() && !d.writing.Pending()
	if idle {
		commands = append(commands, key("Write by voice", micKey, func() {
			d.quiet()
			d.writing.Run(struct{}{})
		}))
		if reply := lastReply(chat); !reads {
			k := key("Read the last reply aloud", aloudKey, func() { d.read(reply) })
			k.Disabled = reply == ""
			commands = append(commands, k)
		}
	}
	useHeld(c, func() {
		if holds && !down.Current.IsZero() && time.Since(down.Current) >= holdFrom {
			do((*icebath.Conversation).Release)()
		}
		down.Current = time.Time{}
	})
	ui.UseCommands(c, commands...)
	if s.head == "" {
		return nil
	}
	return drawn(shown{scene: s, low: chat.Low})
})

// key returns a command that works while the person types.
func key(label, pattern string, run func()) ui.Command {
	k := ui.Can(label, pattern, run)
	k.Global = true
	return k
}

func without(all []ui.Command, pattern string) []ui.Command {
	var kept []ui.Command
	for _, k := range all {
		if len(k.Keys) == 0 || k.Keys[0] != pattern {
			kept = append(kept, k)
		}
	}
	return kept
}

// first returns the start of the text being read.
func first(reading link.Doing[string, struct{}]) string {
	text, _ := reading.On()
	line, _, _ := strings.Cut(spoken(text), "\n")
	return line
}

// talking shows a voice conversation at its stage.
func (d desk) talking(now told, open, holds bool, talk func(), do func(func(*icebath.Conversation) error) func()) scene {
	send := func(label string) ui.Command { return key(label, micKey, do((*icebath.Conversation).Release)) }
	drop := key("Drop it", aloudKey, do((*icebath.Conversation).Cancel))
	pause := func(pattern string) ui.Command {
		k := key("Pause", pattern, do((*icebath.Conversation).Pause))
		if pattern == "" {
			k = ui.Can("Pause", "", do((*icebath.Conversation).Pause))
		}
		return k
	}
	pushes := d.voice.Trigger == link.PushToTalk
	s := scene{mark: ui.Plain}
	stage := d.voice.Stage
	if now.broken {
		stage = speechv1.VoiceStage_VOICE_STAGE_UNSPECIFIED
	}
	switch stage {
	case speechv1.VoiceStage_VOICE_STAGE_IDLE:
		s.head, s.about = "Ready", "Press "+event.KeyName(micKey)+" to talk, and again to send"
		if holds {
			s.about = "Hold " + event.KeyName(micKey) + " to talk"
		}
		s.tip, s.words = true, cmp.Or(dropped(now.words), now.silent)
		s.can = []ui.Command{key("Talk", micKey, talk)}
	case speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		s.head, s.about = "Waiting", "for \""+d.voice.Phrase+"\""
		if now.ready.GetWakeCapture() == "local" {
			open = true
			s.about += " on the server's microphone"
		}
		if open {
			s.about = "Waiting " + s.about
		}
		s.words = cmp.Or(dropped(now.words), now.silent)
		s.can = []ui.Command{key("Talk now", micKey, talk), pause("")}
	case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
		s.mark, s.head = ui.Working, "Opening the microphone"
		s.tip, s.words = true, cmp.Or(now.part, dropped(now.words), now.silent)
		if pushes || d.voice.Trigger == link.WakeWord {
			s.can = []ui.Command{send("Send"), drop}
		} else {
			s.can = []ui.Command{pause(micKey)}
		}
		if open {
			s.about = "Say something"
		}
		if phrases := now.ready.GetStopPhrases(); len(phrases) > 0 && d.voice.Trigger == link.HandsFree && open {
			s.about = "Say \"" + phrases[0] + "\" to end"
		}
	case speechv1.VoiceStage_VOICE_STAGE_HEARING:
		s.head, s.about, s.words = "Hearing you", "", now.part
		if open {
			s.about = "Hearing you"
		}
		s.can = []ui.Command{send("Send"), drop}
		if !pushes {
			s.can = append(s.can, pause(""))
		}
	case speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING:
		s.mark, s.head, s.words = ui.Working, "Writing it down", now.part
	case speechv1.VoiceStage_VOICE_STAGE_THINKING:
		s.mark, s.head, s.words = ui.Working, "Thinking", now.words.GetText()
		if open {
			s.about = "Thinking"
		}
		s.can = []ui.Command{key("Talk", micKey, talk)}
		if now.ready.GetSpeak() {
			s.can = append(s.can, key("Stay quiet", aloudKey, do((*icebath.Conversation).Hush)))
		}
		if !pushes {
			s.can = append(s.can, pause(""))
		}
	case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		s.head, s.words = "Speaking", d.voice.Sentence
		if open {
			s.about = "Speaking"
		}
		s.can = []ui.Command{key("Talk", micKey, talk), key("Stop talking", aloudKey, do((*icebath.Conversation).Hush))}
		if !pushes {
			s.can = append(s.can, pause(""))
		}
	case speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		s.mark, s.head = ui.Off, "Paused"
		s.can = []ui.Command{key("Resume", micKey, do((*icebath.Conversation).Resume))}
	default:
		s.mark, s.head = ui.Working, "Starting voice"
		if now.broken {
			s.head = "Reaching the server again"
		}
	}
	s.heard = s.words != "" && s.words == now.part
	s.wrong = s.words != "" && s.words == sentence(now.words.GetError())
	s.stage = open && (stage == speechv1.VoiceStage_VOICE_STAGE_THINKING || stage == speechv1.VoiceStage_VOICE_STAGE_SPEAKING)
	// The word stands for as long as a microphone is open, whatever else goes on.
	if open {
		s.mark, s.head = ui.Attention, "Listening"
	}
	return s
}

// dropped says why the words said last went nowhere, and nothing when they did not.
func dropped(t *speechv1.Transcribed) string {
	switch {
	case t == nil:
		return ""
	case t.GetError() != "":
		return sentence(t.GetError())
	case t.GetEcho():
		return "That was the speaker, so it was dropped."
	case t.GetFiltered():
		return "That sounded like noise, so it was dropped."
	case t.GetDiscarded():
		return "That was too short or too quiet."
	case t.GetNoSpeech():
		return "No speech was heard."
	}
	return ""
}

// dictating shows a dictation.
func (d desk) dictating(l *link.Link, open bool) scene {
	now := d.writing.State()
	s := scene{mark: ui.Working, head: "Opening the microphone", words: now.words, heard: true}
	drop := key("Drop it", aloudKey, func() {
		if now.run != nil {
			complain(l, now.run.Cancel())
			return
		}
		d.writing.Cancel()
	})
	switch {
	case open && !now.ended:
		s.mark, s.head, s.about = ui.Attention, "Listening", "Writing by voice"
		s.can = []ui.Command{key("Done", micKey, func() { d.finish(l) }), drop}
	case now.run != nil:
		s.head, s.can = "Writing it down", []ui.Command{drop}
	default:
		s.can = []ui.Command{drop}
	}
	return s
}

// waiting shows the wait for the wake phrase outside a conversation.
func (d desk) waiting(now told, open bool) scene {
	at := d.standby.State()
	stop := ui.Can("Stop waiting", "", d.standby.Cancel)
	switch {
	case at.run == nil:
		return scene{mark: ui.Working, head: "Starting the wake word", can: []ui.Command{stop}}
	case now.asleep:
		return scene{mark: ui.Off, head: "Wake word paused", can: []ui.Command{ui.Do("Resume", "", d.pausing, false), stop}}
	}
	s := scene{mark: ui.Attention, head: "Listening", about: "Waiting for \"" + at.arming.GetPhrase() + "\"", can: []ui.Command{ui.Do("Pause", "", d.pausing, true), stop}}
	if at.arming.GetCapture() == "local" {
		s.about += " on the server's microphone"
	} else if !open {
		s.mark, s.head = ui.Working, "Opening the microphone"
	}
	return s
}

// failed shows why voice does not run and where to fix it.
func (d desk) failed(nav shell.Nav, chat thread.Chat, text string) scene {
	return scene{mark: ui.Failed, head: text, fault: true, can: []ui.Command{
		ui.Can("Set up voice", "", func() { d.settle(); setUp(nav) }), ui.Can("Dismiss voice", "", d.settle)}}
}

// setUp opens the page that sets the engines of voice up. Without one the server's own command answers in the conversation.
func setUp(nav shell.Nav) {
	if !nav.Open("voice", "") {
		nav.Say("/voice")
	}
}

type shown struct {
	scene
	low bool
}

var drawn = component.New(func(c *state.Ctx, s shown) element.Node {
	if s.fault {
		return component.Col(component.Props{Role: "alert", Label: "Voice"}, ui.Status(s.mark, s.head), ui.Buttons(false, s.can...))
	}
	if s.low && s.stage && !s.wrong {
		s.words = ""
	}
	var about, words, hints, failure element.Node
	if s.about != "" && !(s.low && s.words != "" && !s.wrong) {
		room := style.Style{FlexShrink: style.Off}
		if s.low {
			room = style.Style{MinWidth: style.Zero} // The keys come first.
		}
		about = ui.Quiet(s.about, ui.Line, room)
	}
	switch {
	case s.words == "":
	case s.wrong && s.low:
		failure = ui.Status(ui.Failed, s.words) // What failed shows whole, on a line of its own.
	case s.wrong:
		words = component.Row(ui.Filling(component.Props{Gap: 1}), ui.Mark(ui.Failed), component.Text(s.words, ui.Prose, ui.Fill))
	case s.heard:
		words = component.Responsive(ui.Filling(component.Props{Height: 1}), func(size style.Size) element.Node {
			return component.Text(tail(s.words, size.W), ui.Line)
		})
	default:
		words = component.Text(s.words, ui.Line, ui.Fill)
	}
	head := component.Row(component.Props{FlexShrink: style.Off}, ui.Status(s.mark, s.head))
	if s.low {
		// A key says itself in a few cells. A control without one is a button while there is room, and in the palette always.
		var keys []string
		var others []ui.Command
		for _, k := range s.can {
			if len(k.Keys) > 0 {
				keys = append(keys, event.KeyName(k.Keys[0])+" "+strings.ToLower(k.Label[:1])+k.Label[1:])
			} else {
				others = append(others, k)
			}
		}
		if len(keys) > 2 {
			others = nil
		}
		hints = component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, ui.Buttons(false, others...),
			ui.Quiet(strings.Join(keys, "  "), ui.Line, style.Style{FlexShrink: style.Off}))
		if words == nil {
			words = component.Col(component.Props{Style: ui.Fill})
		}
	}
	line := component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, head, about, words, hints)
	if s.low {
		return component.Col(component.Props{Role: "group", Label: "Voice"}, line, failure)
	}
	return component.Col(component.Props{Role: "group", Label: "Voice"}, line, ui.Buttons(false, s.can...))
})

// tail returns the last words of text that fit in width cells, behind "..." when some are left out.
func tail(said string, width int) string {
	words := strings.Fields(said)
	if whole := strings.Join(words, " "); text.Width(whole) <= width {
		return whole
	}
	for len(words) > 1 {
		words = words[1:]
		if short := "... " + strings.Join(words, " "); text.Width(short) <= width {
			return short
		}
	}
	return strings.Join(words, "")
}

const listeningID = "voice-listening"

// listening is the notice that stays up on the other pages while the microphone is open, for a voice conversation or for the wake phrase.
func listening(talks bool, show func()) component.Toast {
	body := "The microphone is open and waits for the wake phrase."
	if talks {
		body = "The microphone is open. " + event.KeyName(voiceKey) + " goes to the conversation and ends voice."
	}
	return component.Toast{Duration: -1, Notification: app.Notification{ID: listeningID, Title: "Listening", Tone: style.Warning, Body: body},
		Action: ui.Button(ui.Can("Show the conversation", "", show), false)}
}
