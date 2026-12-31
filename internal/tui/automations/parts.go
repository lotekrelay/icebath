package automations

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often a page reads again what no stream sends.
const readEvery = 5 * time.Second

// marks says how a thing in each state the server names is doing: runs, deliveries, attempts, calls and rows. The word beside the mark is
// the server's own.
var marks = map[string]ui.State{
	"running": ui.Working, "sending": ui.Working, "active": ui.Good, "scheduled": ui.Good,
	"done": ui.Good, "completed": ui.Good, "delivered": ui.Good, "accepted": ui.Good, "ok": ui.Good, "silent": ui.Good, "local": ui.Good, "no_change": ui.Good, "resolved": ui.Good,
	"left": ui.Attention, "held": ui.Attention, "unknown": ui.Attention, "missed": ui.Attention, "interrupted": ui.Attention, "discarded": ui.Attention,
	"partly delivered": ui.Attention, "detected": ui.Attention,
	"failed": ui.Failed, "error": ui.Failed, "refused": ui.Failed, "given up": ui.Failed, "alerted": ui.Failed,
	"waiting": ui.Off, "queued": ui.Off, "claimed": ui.Off, "paused": ui.Off, "stopped": ui.Off, "cancelled": ui.Off, "ignored": ui.Off, "duplicate": ui.Off,
	"busy": ui.Off, "withheld": ui.Off, "closed": ui.Off, "received": ui.Plain, "coalesced": ui.Plain,
}

// word writes a state the way the server spells it, without the underscores of a code.
func word(state string) string { return strings.ReplaceAll(state, "_", " ") }

// reveal writes characters that hide or turn text as escapes. What a run said, a sender sent or a model wrote goes through it.
func reveal(text string) string { return safetext.Reveal(text) }

// first is the first line of a text, for a place with one line.
func first(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return reveal(line)
}

// useClock is a hook that draws the component again as time passes, so "in 5 minutes" stays true.
func useClock(c *state.Ctx) {
	_, tick := state.UseState(c, time.Time{})
	state.UseInterval(c, 15*time.Second, func() { tick(time.Now()) })
}

// away says how far a time is from now, empty for a time that is not set.
func away(words *lang.Language, t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	left := time.Until(t.AsTime())
	if left < time.Second {
		return words.Ago(-left)
	}
	for _, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		if left >= unit {
			left = left.Truncate(unit)
			break
		}
	}
	return words.T("in %s", words.Span(left))
}

// at writes a time in the time zone of the person with how far away it is, empty for a time that is not set. A time to come has its day of the
// week too.
func at(words *lang.Language, t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	local := t.AsTime().Local()
	said := words.When(local) + ", " + away(words, t)
	if time.Until(local) > 0 {
		said = words.Day(local) + ", " + said
	}
	return said
}

// took says how long something lasted, empty while either end is not known.
func took(words *lang.Language, from, to *timestamppb.Timestamp) string {
	if from == nil || to == nil {
		return ""
	}
	d := to.AsTime().Sub(from.AsTime())
	if d >= time.Second {
		return words.Span(d.Truncate(time.Second))
	}
	return words.Span(d.Truncate(time.Millisecond))
}

// sheet collects the facts of an item and leaves out those with no value.
type sheet []ui.Fact

func (s *sheet) add(label, value string, notes ...string) { s.mark(ui.Plain, label, value, notes...) }

func (s *sheet) mark(state ui.State, label, value string, notes ...string) {
	if value == "" {
		return
	}
	notes = slices.DeleteFunc(notes, func(n string) bool { return n == "" })
	*s = append(*s, ui.Fact{Label: label, Value: value, State: state, Notes: notes})
}

// spent writes tokens and what they cost, empty when nothing was counted.
func spent(words *lang.Language, in, out int64, cost float64) string {
	if in == 0 && out == 0 {
		return ""
	}
	said := words.Number(in) + " tokens in, " + words.Number(out) + " out"
	if cost > 0 {
		said += ", $" + strconv.FormatFloat(cost, 'f', 4, 64)
	}
	return said
}

// spelled returns an address as it is written when its label leaves a part of it out, and nothing when the label says it all.
func spelled(shown, address string) string {
	_, rest, _ := strings.Cut(address, ":")
	if shown == "" || shown == address || rest != "" && strings.Contains(shown, rest) || rest == "" {
		return ""
	}
	return reveal(address)
}

// stack stands parts one under the other with a blank row between.
func stack(parts ...element.Node) element.Node {
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

// part is a heading with what stands under it.
func part(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{ui.Heading(title)}, body...)...)
}

// prose writes text that came from outside, wrapped, with its hidden characters as escapes.
func prose(text string) element.Node {
	return component.Text(reveal(text), style.Style{TextWrap: style.WrapWord, MinWidth: style.Zero})
}

// block is text from outside to read in full, such as what a run said. It is a stop of the Tab key and scrolls with the keys.
func block(label, text string) element.Node {
	return component.ScrollView(component.ScrollViewProps{Label: label, Style: ui.Fill}, prose(text))
}

type dialogProps struct {
	title string
	wide  bool // It holds something to read, so it takes most of the window.
	shut  func()
	body  func() element.Node
}

// dialog shows body over the page. It is drawn only while it is open, so what it holds starts anew each time.
func dialog(title string, shut func(), body func() element.Node) element.Node {
	return framed(dialogProps{title: title, shut: shut, body: body})
}

// reading is a dialog with the room to read in. A [ui.Browser] works in it as on a page: Esc goes back from an item that takes the whole
// dialog, and closes the dialog otherwise.
func reading(title string, shut func(), body func() element.Node) element.Node {
	return framed(dialogProps{title: title, wide: true, shut: shut, body: body})
}

var framed = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	item, open := state.UseState(c, "")
	back := func() { open("") }
	props := component.DialogProps{Title: reveal(p.title), Width: style.Clamp(40, style.Full-6, 84), Open: state.Bind(true, func(bool) {
		if item != "" {
			back()
		} else {
			p.shut()
		}
	})}
	if p.wide {
		props.Width, props.Height = style.Clamp(40, style.Full-4, 124), style.Full-4
	}
	return ui.Dialog(props, element.Provide(ui.Here, ui.Trail{Item: item, Open: func(key, _ string) { open(key) }, Back: back, Come: func() {},
		Take: func() bool { return true }}, p.body()))
})

// submit is the button that sends a form. It stands at the end, where the form says why the server refused, and brings that into view.
func submit(label string) element.Node { return sending(label) }

var sending = component.New(func(c *state.Ctx, label string) element.Node {
	form, button := state.Use(c, component.FormStatus), state.UseRef[*element.Host](c, nil)
	state.UseEffect(c, func() state.Cleanup {
		if form.Err != nil {
			button.Current.ScrollIntoView(style.Start) // The reason stands right under it.
		}
		return nil
	}, state.On(form.Err != nil, form.Pending))
	return component.Button(component.ButtonProps{Ref: button, Label: label, Submit: true, Material: style.Solid, Tone: style.Primary, AlignSelf: style.Start})
})

// more keeps the fields most people leave alone behind a button.
func more(fields ...element.Node) element.Node { return further(fields) }

var further = component.New(func(c *state.Ctx, fields []element.Node) element.Node {
	open, turn := state.UseState(c, false)
	label := "More options"
	if open {
		label = "Fewer options"
	}
	button := ui.Buttons(false, ui.Can(label, "", func() { turn(!open) }))
	if !open {
		return button
	}
	return component.Col(component.Props{Gap: 1}, append([]element.Node{button}, fields...)...)
})

// useCopy is a hook that puts text on the clipboard and says so. what names the text.
func useCopy(c *state.Ctx) func(what, text string) {
	program, l := state.Use(c, app.Current), state.Use(c, link.Current)
	return func(what, text string) {
		if err := program.Clipboard().Write(text); err != nil {
			l.Tell(link.Notice{ID: "copy", Tone: link.Warned, Title: "Not copied", Body: "The terminal does not let programs use the clipboard. Select the text instead."})
			return
		}
		l.Tell(link.Notice{ID: "copy", Title: "Copied", Body: "The " + what + " is on the clipboard."})
	}
}

// useChat is a hook that opens a conversation, or says where it is in a window without one.
func useChat(c *state.Ctx) func(session string) {
	nav, l := state.Use(c, shell.Current), state.Use(c, link.Current)
	return func(session string) {
		if !nav.Chat("", session) {
			l.Tell(link.Notice{ID: "chat", Tone: link.Warned, Title: "This window has no conversation page", Body: "The ID of the conversation is " + session + "."})
		}
	}
}

// named returns what a slash command names after its verb, such as the job in "show digest", or the only word there is.
func named(argument string) string {
	words := slices.DeleteFunc(strings.Fields(argument), func(w string) bool { return strings.HasPrefix(w, "@") || strings.HasPrefix(w, "--") })
	switch {
	case len(words) > 1:
		return strings.Join(words[1:], " ")
	case len(words) == 1 && !slices.Contains([]string{"list", "status", "help", "show"}, words[0]):
		return words[0]
	}
	return ""
}

// useAimed is a hook that opens the item a page was opened for, once the list that holds it arrived. find returns the item's key and name.
// It returns the function that aims at an item, such as one that was just made and arrives with the next list.
func useAimed(c *state.Ctx, v shell.Visit, ready any, find func(wanted string) (key, name string)) func(wanted string) {
	here := state.Use(c, ui.Here)
	wanted, want := state.UseState(c, "")
	shell.UseVisit(c, v, func(v shell.Visit) {
		want(named(v.Argument))
	})
	key, name := "", ""
	if wanted != "" {
		key, name = find(wanted)
	}
	state.UseEffect(c, func() state.Cleanup {
		if key != "" {
			want("")
			if here.Item != key {
				here.Open(key, name)
			}
		}
		return nil
	}, state.On(key, ready))
	return want
}

// actions is a row of buttons that takes the keyboard as it appears, for a dialog with nothing to fill in.
func actions(commands ...ui.Command) element.Node { return signin.Buttons(false, commands...) }
