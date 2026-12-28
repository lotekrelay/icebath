package voice

import (
	"slices"
	"strconv"
	"strings"

	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// tale is a conversation's history so far. It is a value: tell returns the next tale and leaves the current tale unchanged.
type tale struct {
	ready   *speechv1.VoiceReady
	stage   speechv1.VoiceStage
	session string // The conversation's session
	fresh   bool   // The conversation started that session
	partial string // Words heard so far while the user is talking
	lines   []said
	next    int
	ended   *speechv1.VoiceEnded
}

// said is a line in a conversation: words from one side, or an event.
type said struct {
	key      int
	who      side
	text     string
	note     string     // Extra information about the words
	tone     style.Tone // Tone for the note, or for an event's text
	sentence int32      // Sentence number in a reply, starting at 1. Zero means the line is not a single sentence.
	reply    int32      // Reply number
}

// side is a line's source.
type side int

const (
	happened side = iota
	person
	agent
)

// saidMost is the maximum number of lines in a tale.
const saidMost = 500

// tell returns the tale with an event applied.
func (t tale) tell(e *speechv1.DuplexEvent) tale {
	switch e := e.GetEvent().(type) {
	case *speechv1.DuplexEvent_Ready:
		t.ready = e.Ready
		if e.Ready.GetSessionId() != "" {
			t.session = e.Ready.GetSessionId()
		}
		if e.Ready.GetResumed() {
			t = t.add(said{text: kit.T("The connection is back, and the conversation continues."), tone: style.Success})
		}
	case *speechv1.DuplexEvent_State:
		t.stage = e.State.GetStage()
		if !hears(t.stage) && t.stage != speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING {
			t.partial = ""
		}
	case *speechv1.DuplexEvent_Partial:
		t.partial = e.Partial
	case *speechv1.DuplexEvent_Transcribed:
		t.partial = ""
		t = t.heard(e.Transcribed)
	case *speechv1.DuplexEvent_Submitted:
		if e.Submitted.GetSessionId() != "" {
			t.session, t.fresh = e.Submitted.GetSessionId(), t.fresh || e.Submitted.GetNewSession()
		}
		if e.Submitted.GetNewSession() {
			t = t.add(said{text: kit.T("Your words started a new session.")})
		}
	case *speechv1.DuplexEvent_Reply:
		t = t.replied(e.Reply)
	case *speechv1.DuplexEvent_Sentence:
		// The sentences replace the reply's full text.
		t.lines = slices.DeleteFunc(slices.Clone(t.lines), func(l said) bool {
			return l.who == agent && l.reply == e.Sentence.GetReply() && l.sentence == 0
		})
		t = t.add(said{who: agent, text: e.Sentence.GetText(), sentence: e.Sentence.GetIndex() + 1, reply: e.Sentence.GetReply()})
	case *speechv1.DuplexEvent_Cut:
		t = t.cut(e.Cut)
	case *speechv1.DuplexEvent_Woke:
		words := kit.T("Heard \"%s\".", e.Woke.GetPhrase())
		if e.Woke.GetProfile() != "" {
			words = kit.T("Heard \"%s\", the wake phrase for the profile %s.", e.Woke.GetPhrase(), e.Woke.GetProfile())
		}
		t = t.add(said{text: words, tone: style.Success})
	case *speechv1.DuplexEvent_Install:
		t = t.add(said{text: declined(e.Install), tone: style.Warning})
	case *speechv1.DuplexEvent_Notice:
		t = t.add(said{text: e.Notice})
	case *speechv1.DuplexEvent_Ended:
		t.ended, t.partial = e.Ended, ""
		words, tone := ending(e.Ended)
		t = t.add(said{text: words, tone: tone})
	}
	return t
}

// add returns the tale with one more line.
func (t tale) add(l said) tale {
	t.next++
	l.key = t.next
	t.lines = append(slices.Clone(t.lines), l)
	if over := len(t.lines) - saidMost; over > 0 {
		t.lines = t.lines[over:]
	}
	return t
}

// heard returns the tale with the user's transcribed words, or with the reason they were not used.
func (t tale) heard(h *speechv1.Transcribed) tale {
	switch {
	case h.GetError() != "":
		return t.add(said{text: h.GetError(), tone: style.Danger})
	case h.GetEcho():
		return t.add(said{text: kit.T("The microphone picked up the reply, so it was ignored.")})
	case h.GetDiscarded():
		return t.add(said{text: kit.T("That was too short or too quiet to understand.")})
	case h.GetFiltered():
		return t.add(said{text: kit.T("That sounded like noise, so it was ignored.")})
	case h.GetText() == "":
		return t.add(said{text: kit.T("No words were heard.")})
	}
	line := said{who: person, text: h.GetText()}
	switch {
	case h.GetStopPhrase():
		line.note = kit.T("stop phrase")
	case h.GetBarge():
		line.note = kit.T("interrupted the reply")
	}
	return t.add(line)
}

// replied returns the tale with more of a reply's text. The text shows until the reply's first sentence is spoken, and stays if the
// reply is never spoken.
func (t tale) replied(r *speechv1.ReplyText) tale {
	for i, l := range t.lines {
		if l.who != agent || l.reply != r.GetReply() {
			continue
		}
		if l.sentence > 0 {
			return t
		}
		t.lines = slices.Clone(t.lines)
		if r.GetRestart() {
			t.lines[i].text = ""
		}
		t.lines[i].text += r.GetDelta()
		return t
	}
	if r.GetDelta() == "" {
		return t
	}
	return t.add(said{who: agent, text: r.GetDelta(), reply: r.GetReply()})
}

// cut returns the tale after a spoken reply was stopped. It marks the sentences the user did not hear.
func (t tale) cut(cut *speechv1.Cut) tale {
	t.lines = slices.Clone(t.lines)
	playing := cut.GetSentence() + 1
	last := int32(0)
	for _, l := range t.lines {
		last = max(last, l.reply)
	}
	for i, l := range t.lines {
		if l.sentence == 0 || l.reply != last || l.sentence < playing {
			continue
		}
		t.lines[i].tone = style.Warning
		if l.sentence == playing && cut.GetPlayedMs() > 0 {
			t.lines[i].note = kit.T("cut off")
		} else {
			t.lines[i].note = kit.T("not spoken")
		}
	}
	words := kit.T("The reply was cut off because you talked over it.")
	switch {
	case cut.GetHushed():
		words = kit.T("The reply was hushed.")
	case cut.GetPhase() == speechv1.CutPhase_CUT_PHASE_GENERATION:
		words = kit.T("The reply was stopped before any of it was spoken.")
	}
	if cut.GetHeard() != "" {
		words = joined(words, kit.T("You heard: \"%s\"", strings.TrimSpace(cut.GetHeard())))
	}
	return t.add(said{text: words, tone: style.Warning})
}

// hears reports whether a conversation is listening to the user in a stage.
func hears(stage speechv1.VoiceStage) bool {
	return stage == speechv1.VoiceStage_VOICE_STAGE_LISTENING || stage == speechv1.VoiceStage_VOICE_STAGE_HEARING
}

// stageWords returns a conversation stage in words, and its tone.
func stageWords(stage speechv1.VoiceStage) (string, style.Tone) {
	switch stage {
	case speechv1.VoiceStage_VOICE_STAGE_IDLE:
		return kit.T("Ready to listen"), style.Neutral
	case speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		return kit.T("Waiting for the wake phrase"), style.Neutral
	case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
		return kit.T("Listening"), style.Success
	case speechv1.VoiceStage_VOICE_STAGE_HEARING:
		return kit.T("Hearing you"), style.Success
	case speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING:
		return kit.T("Transcribing what you said"), style.Secondary
	case speechv1.VoiceStage_VOICE_STAGE_THINKING:
		return kit.T("The agent is thinking"), style.Secondary
	case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		return kit.T("Speaking"), style.Primary
	case speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		return kit.T("Paused"), style.Warning
	}
	return kit.T("Getting ready"), style.Neutral
}

// triggerWords returns a talk mode's name.
func triggerWords(trigger speechv1.Trigger) string {
	switch trigger {
	case speechv1.Trigger_TRIGGER_OPEN:
		return kit.T("Hands-free")
	case speechv1.Trigger_TRIGGER_WAKE_SERVER, speechv1.Trigger_TRIGGER_WAKE_CLIENT:
		return kit.T("Wake word")
	}
	return kit.T("Push to talk")
}

// ending explains why a conversation ended, and returns the tone for it.
func ending(e *speechv1.VoiceEnded) (string, style.Tone) {
	switch e.GetReason() {
	case speechv1.EndReason_END_REASON_STOP_PHRASE:
		return kit.T("The conversation ended because of the stop phrase \"%s\".", e.GetSaid()), style.Neutral
	case speechv1.EndReason_END_REASON_SILENT:
		return kit.T("The conversation ended because nothing was said for a while."), style.Neutral
	case speechv1.EndReason_END_REASON_REFUSED:
		return kit.T("The conversation ended because something it needs was not installed."), style.Warning
	case speechv1.EndReason_END_REASON_FAILED:
		return kit.Or(e.GetError(), kit.T("The conversation failed.")), style.Danger
	case speechv1.EndReason_END_REASON_REPLACED:
		return kit.T("Another window took over the conversation."), style.Warning
	case speechv1.EndReason_END_REASON_UNAVAILABLE:
		return kit.Or(e.GetError(), kit.T("Voice conversations cannot run with the current settings or devices.")), style.Danger
	}
	return kit.T("The conversation ended."), style.Neutral
}

// declined explains which install the user did not allow.
func declined(i *speechv1.Install) string {
	return joined(kit.T("Speech needs %s, but it was not installed.", i.GetProgram()), i.GetAbout())
}

// taleView shows a conversation's lines, latest at the bottom.
var taleView = component.New(func(c *state.Ctx, t tale) element.Node {
	theme := state.Use(c, app.Theme)
	lines := t.lines
	if t.partial != "" {
		lines = append(slices.Clone(lines), said{key: -1, who: person, text: t.partial + " ..."})
	}
	if len(lines) == 0 {
		return component.Col(component.Props{Style: kit.Fill}, kit.Quiet(kit.T("The conversation appears here.")))
	}
	you, icebath := kit.T("You"), kit.T("icebath")
	return component.List(component.ListProps[said]{
		Collection: component.Collection[said]{
			Props: component.Props{Label: kit.T("Conversation"), Style: kit.Fill},
			Items: lines, FollowEnd: true,
			ItemKey:  func(l said) string { return strconv.Itoa(l.key) },
			ItemText: func(l said) string { return l.text },
		},
		Render: func(e component.Entry[said]) element.Node {
			l := e.Item
			grow := style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}
			if l.who == happened {
				grow.Ink.FG = theme.FGSecondary
				if l.tone != style.ToneAuto && l.tone != style.Neutral {
					grow.Ink.FG = theme.Tone(l.tone)
				}
				return component.Row(component.Props{Gap: 1}, component.Text("·", style.Style{Width: 8, FlexShrink: style.Off}), component.Text(l.text, grow))
			}
			name, ink := you, style.Ink{FG: theme.Primary, Attrs: style.Bold}
			if l.who == agent {
				name, ink.FG = icebath, theme.FGHighlight
			}
			var note element.Node
			if l.note != "" {
				note = kit.Badge(l.note, l.tone)
			}
			return component.Row(component.Props{Gap: 1},
				component.Text(name, style.Style{Ink: ink, Width: 8, FlexShrink: style.Off}), component.Text(l.text, grow), note)
		},
	})
})

// terms shows a conversation's values in force.
func terms(t tale) element.Node {
	r := t.ready
	if r == nil {
		return nil
	}
	capture := ""
	switch r.GetWakeCapture() {
	case "client":
		capture = kit.T("The window's microphone")
	case "local":
		capture = kit.T("The server computer's microphone")
	}
	return component.Col(component.Props{Gap: 1},
		kit.Facts(
			kit.Fact{Label: kit.T("Talk mode"), Value: triggerWords(r.GetTrigger())},
			kit.Fact{Label: kit.T("Session"), Value: kit.Or(t.session, kit.T("A new session, started by your first words"))},
			kit.Fact{Label: kit.T("Profile"), Value: r.GetProfile()},
			kit.Fact{Label: kit.T("Recognizer"), Value: r.GetRecognizer()},
			kit.Fact{Label: kit.T("Voice"), Value: r.GetVoice()},
			kit.Fact{Label: kit.T("Wake phrase"), Value: r.GetPhrase()},
			kit.Fact{Label: kit.T("Wake word engine"), Value: r.GetWakeEngine()},
			kit.Fact{Label: kit.T("Wake phrase microphone"), Value: capture},
			kit.Fact{Label: kit.T("Reads replies aloud"), Value: yesNo(r.GetSpeak())},
			kit.Fact{Label: kit.T("Listens again after a reply"), Value: yesNo(r.GetContinuous())},
			kit.Fact{Label: kit.T("You can interrupt replies"), Value: yesNo(r.GetBarging().GetEnabled())},
			kit.Fact{Label: kit.T("Stop phrases"), Value: strings.Join(r.GetStopPhrases(), ", ")},
			kit.Fact{Label: kit.T("Conversation"), Value: r.GetConversation()},
		),
		kit.Section(kit.T("All values in force"), kit.Detail(kit.DetailProps{Message: r, Skip: []string{"stop_phrases", "conversation"}})),
	)
}
