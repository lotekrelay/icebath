// Package speak is voice in the conversation: talking with the agent, writing by voice, reading a reply aloud, and waiting for the wake
// phrase.
//
// [Provide] holds what runs, so it goes on while the panel is closed, and gives it to the parts below it: [Strip] above the message
// field, the panel [Voice], and [UseAloud] for a reply that is read. A [Sound] says what the window hears and plays with. Nothing opens a
// microphone or a speaker without one. [Command] is the key that starts and ends voice from every page.
//
// Two keys do the work and the strip says what each does now: Alt+W is the person's voice (talk, send, pause, write by voice) and Alt+Y
// is the other voice (stop talking, drop what was heard, read aloud). Alt+V starts and ends voice.
package speak

import (
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// The keys of voice.
const (
	voiceKey = "alt+v"
	micKey   = "alt+w"
	aloudKey = "alt+y"
)

// linger is how long the microphone stays open after the conversation stopped needing it.
const linger = 300 * time.Millisecond

// desk is everything of voice that runs in the conversation.
type desk struct {
	sound   Sound
	chosen  state.Binding[choices]        // What the person chose for the next voice conversation.
	device  state.Binding[pair]           // The microphone and the speaker of this computer, kept by the client.
	voice   link.Voice                    // The voice conversation.
	told    *state.Store[told]            // What the voice conversation told.
	opening link.Doing[way, link.Trigger] // Starts a voice conversation.
	writing link.Doing[struct{}, writing] // Writes by voice.
	reading link.Doing[string, struct{}]  // Reads aloud.
	read    func(string)                  // Reads text in place of what is being read.
	quiet   func()                        // Stops reading.
	standby link.Doing[bool, standby]     // Waits for the wake phrase outside a voice conversation.
	pausing link.Doing[bool, struct{}]    // Pauses the listener of standby, or resumes it.
	begin   func(way)                     // Starts a voice conversation.
	end     func()                        // Ends it.
	settle  func()                        // Forgets how the last one ended.
}

// ready reports whether the desk was provided.
func (d desk) ready() bool { return d.told != nil }

// at provides the desk to the parts below [Provide].
var at = state.NewContext(desk{})

// pair is the microphone and the speaker the person picked, empty for the default of this computer.
type pair struct {
	Microphone string `json:"microphone,omitempty"`
	Speaker    string `json:"speaker,omitempty"`
}

// choices are what the person chose for the next voice conversation. An empty one leaves it to the profile's settings.
type choices struct {
	aloud string // Whether replies are read aloud: "yes" or "no".
	scope string // Which replies are read, as voice.speak_scope says it.
	again string // Whether it listens again after a reply: "yes" or "no".
	fresh string // Whether a wake phrase starts a new conversation: "yes" or "no".
}

// said turns a choice into what the SDK takes, nil for what the profile says.
func said(choice string) *bool {
	if choice == "" {
		return nil
	}
	return new(choice == "yes")
}

type provideProps struct {
	sound    Sound
	children []element.Node
}

// Provide holds voice for the parts of the conversation inside it. It belongs inside [thread.Page], around the page's body.
func Provide(sound Sound, children ...element.Node) element.Node {
	return provide(provideProps{sound, children})
}

var provide = component.New(func(c *state.Ctx, p provideProps) element.Node {
	l, chat := state.Use(c, link.Current), state.Use(c, thread.Current)
	none := state.UseMemo(c, newWindow, state.OnMount)
	if p.sound.window == nil {
		p.sound.window = none
	}
	d := desk{
		sound:  p.sound,
		chosen: state.UseBinding(c, state.Default(choices{})),
		device: link.Keep(c, "chat.voice", pair{}),
		voice:  state.Use(c, l.Voice()),
		told:   state.UseMemo(c, func() *state.Store[told] { return state.NewStore(told{}) }, state.OnMount),
	}
	useReading(c, l, chat, &d)
	useWriting(c, l, chat, &d)
	useTalking(c, l, chat, &d)
	useStandby(c, chat, &d)
	state.UseLayoutEffect(c, func() state.Cleanup {
		p.sound.window.shown.Set(true)
		return func() { p.sound.window.shown.Set(false) }
	}, state.On(p.sound.window))

	// Alt+V comes as a visit of the page, which takes the focus from where it was.
	shell.UseVisit(c, chat.Visit, func(v shell.Visit) {
		if v.Target != thread.Talk {
			return
		}
		chat.Field.Current.Focus()
		switch {
		case d.voice.On, d.opening.Pending():
			d.end()
		default:
			d.begin(asSet)
		}
	})
	return element.Provide(at, d, element.Fragment(p.children...))
})

// Command is a hook for the command that starts voice from every page and ends it. While another page shows it also keeps a notice up for
// as long as the microphone is open, since the strip that says so is out of sight.
func Command(c *state.Ctx, nav shell.Nav, sound Sound) component.Command {
	l, toasts := state.Use(c, link.Current), state.Use(c, component.Toasts)
	none := state.UseMemo(c, newWindow, state.OnMount)
	w := sound.window
	if w == nil {
		w = none
	}
	voice := state.Use(c, l.Voice())
	away := useOpen(c, w) && !state.Use(c, w.shown)
	state.UseEffect(c, func() state.Cleanup {
		if !away {
			return nil
		}
		toasts.Push(listening(voice.On, func() { nav.Go("chat") }))
		return func() { toasts.Dismiss(listeningID) }
	}, state.On(away, voice.On))
	label := "Talk"
	if voice.On {
		label = "End voice"
	}
	return component.Command{Item: component.Item{Label: label, Description: "Voice with the agent, the way the profile's settings say", Keywords: []string{"voice", "speak", "microphone"}},
		Keys: []string{voiceKey}, Global: true, Run: func() { nav.Open(thread.Talk, "") }}
}

// Aloud reads text aloud.
type Aloud struct {
	Read func(text string) // Reads text in place of what is being read.
	Stop func()            // Stops reading.
	On   bool              // Something is being read.
	Text string            // What is being read, as it was given.
}

// UseAloud is a hook that gives a part of the conversation the voice that reads aloud. One text is read at a time, whoever asked.
func UseAloud(c *state.Ctx) Aloud {
	d := state.Use(c, at)
	if !d.ready() {
		return Aloud{Read: func(string) {}, Stop: func() {}}
	}
	text, on := d.reading.On()
	return Aloud{Read: d.read, Stop: d.quiet, On: on, Text: text}
}

// lastReply returns the newest reply of the conversation, empty when there is none.
func lastReply(chat thread.Chat) string {
	talk, has := chat.Now()
	if !has {
		return ""
	}
	return newest(talk.Entries())
}

func newest(entries []icebath.Entry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		if m := entries[i].Message; m != nil && m.GetRole() == sessionsv1.Role_ROLE_ASSISTANT && m.GetText() != "" && m.GetDisplay() != "hidden" {
			return m.GetText()
		}
	}
	return ""
}

// useHeld is a hook that lets a key of voice count once while it is held down. A terminal sends it again and again.
func useHeld(c *state.Ctx, up func()) {
	app.UseEvents(c, event.Listeners{Capture: event.Handlers{
		OnKeyDown: func(ev *event.KeyEvent) {
			if ev.Repeat && (ev.Matches(micKey) || ev.Matches(aloudKey) || ev.Matches(voiceKey)) {
				ev.PreventDefault()
				ev.StopPropagation()
			}
		},
		OnKeyUp: func(ev *event.KeyEvent) {
			if ev.Rune == 'w' || ev.Rune == 'W' {
				up()
			}
		},
	}})
}
