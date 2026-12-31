package messaging

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

var off, on = style.Off, style.On

// often is how long a page waits before it reads again what the server has no stream for.
const often = 5 * time.Second

// clean shows the hidden characters of a text somebody else wrote as escapes.
func clean(text string) string { return safetext.Reveal(text) }

// flat is clean on one line.
func flat(text string) string { return clean(strings.Join(strings.Fields(text), " ")) }

// prose shows what an agent or a person elsewhere wrote. A link in it opens only once the person chose it.
func prose(l *link.Link, text string) element.Node {
	return component.Markdown(component.MarkdownProps{Content: clean(text), OnLinkClick: l.Follow})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// some returns the texts that say something.
func some(texts ...string) []string {
	var all []string
	for _, text := range texts {
		if strings.TrimSpace(text) != "" {
			all = append(all, text)
		}
	}
	return all
}

// facts leaves out the facts without a value.
func facts(all ...ui.Fact) element.Node {
	var kept []ui.Fact
	for _, f := range all {
		if f.Value != "" {
			kept = append(kept, f)
		}
	}
	return ui.Sheet(kept...)
}

// ago says how long ago something was, and nothing for a time the server did not give.
func ago(words *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return words.Ago(max(time.Since(at.AsTime()), 0))
}

func when(words *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return words.When(at.AsTime().Local())
}

type untilProps struct {
	at     time.Time
	before string // Stands before how long is left, such as "Runs out in".
	over   string // What stands there afterwards.
}

// until counts down to a moment.
var until = component.New(func(c *state.Ctx, p untilProps) element.Node {
	now, tick := state.UseState(c, time.Now())
	state.UseInterval(c, time.Second, func() { tick(time.Now()) })
	words := link.Words(c)
	if left := p.at.Sub(now); left > 0 {
		return ui.Status(ui.Working, p.before+" "+words.Span(rough(left)))
	}
	return ui.Status(ui.Attention, p.over)
})

// rough rounds what is left to what a person reads: seconds in the last two minutes, and whole minutes before.
func rough(left time.Duration) time.Duration {
	if left > 2*time.Minute {
		return left.Round(time.Minute)
	}
	return left.Round(time.Second)
}

// went shows how an action of a form went once it worked. The form itself shows why it did not.
func went[P, S any](d link.Doing[P, S]) element.Node {
	if out, over := d.Outcome(); !over || !out.OK() {
		return nil
	}
	return ui.Outcome(d)
}

// unsaved says that a form with refused values saved none of them.
func unsaved(n int) string {
	if n == 1 {
		return "Nothing was saved. Correct the marked value."
	}
	return "Nothing was saved. Correct the marked values."
}

// column stacks the parts of a detail.
func column(parts ...element.Node) element.Node {
	return component.Col(component.Props{Gap: 1, FlexShrink: off}, parts...)
}

// section is a heading with what belongs to it.
func section(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: off}, append([]element.Node{ui.Heading(title)}, body...)...)
}

// bullets lists sentences, one per line.
func bullets(all []string) element.Node {
	lines := make([]element.Node, len(all))
	for i, text := range all {
		lines[i] = component.Text(clean(text), ui.Prose)
	}
	return component.Col(component.Props{FlexShrink: off}, lines...)
}

// scrolled is a part of a page that scrolls when its content is longer than the room for it.
func scrolled(label string, body ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Label: label, Style: ui.Fill}, column(body...))
}

var address = regexp.MustCompile(`https?://[^\s<>"']+[^\s<>"'.,;:!?)]`)

// addressIn returns the first web address in a sentence of the server, empty when there is none.
func addressIn(text string) string { return address.FindString(text) }

// useCopy is a hook that puts a text on the clipboard and says so.
func useCopy(c *state.Ctx) func(what, text string) {
	program, l := state.Use(c, app.Current), state.Use(c, link.Current)
	return func(what, text string) {
		if err := program.Clipboard().Write(text); err != nil {
			l.Tell(link.Notice{ID: "copy", Tone: link.Warned, Title: "The terminal does not let programs use the clipboard", Body: "Select the text and copy it with the terminal's own keys."})
			return
		}
		l.Tell(link.Notice{ID: "copy", Tone: link.Good, Title: "Copied " + what})
	}
}

// box is a dialog. What is in it takes the keyboard as it appears.
func box(title string, shut func(), body element.Node) element.Node {
	return signin.Frame(title, shut, body)
}

// The part of a page that is open in place of its list stands in the window's history as an item of its own, so Esc leads back.
const deeper = "in:"

// enter opens a part of the page in place of its list: verb says which, and about what it shows.
func enter(here ui.Trail, verb, about, name string) { here.Open(deeper+verb+" "+about, name) }

// entered returns what [enter] opened, and empty strings while the list shows.
func entered(here ui.Trail) (verb, about string) {
	rest, ok := strings.CutPrefix(here.Item, deeper)
	if !ok {
		return "", ""
	}
	verb, about, _ = strings.Cut(rest, " ")
	return verb, about
}

type layersProps struct {
	list, deep element.Node
}

// layers shows the list of a page, or the part that is open in its place. The list stays as the person left it.
func layers(list, deep element.Node) element.Node { return layered(layersProps{list, deep}) }

var layered = component.New(func(c *state.Ctx, p layersProps) element.Node {
	here := state.Use(c, ui.Here)
	outer := here
	var open element.Node
	if p.deep != nil {
		outer.Item = ""
		open = deep(deepProps{here.Item, p.deep}).Key(here.Item)
	}
	return element.Fragment(element.Activity(p.deep == nil, element.Provide(ui.Here, outer, p.list)), open)
})

type deepProps struct {
	item string
	body element.Node
}

// deep is a part of a page that is open. The list gets the keyboard back when it goes.
var deep = component.New(func(c *state.Ctx, p deepProps) element.Node {
	here := state.Use(c, ui.Here)
	state.UseLayoutEffect(c, func() state.Cleanup { return here.Come }, state.OnMount)
	_, about, _ := strings.Cut(p.item, " ")
	shell.UseCarry(c, func() shell.Carry { return shell.Carry{Argument: about} })
	return p.body
})

// arriving is a field that takes the keyboard as it appears.
func arriving(p component.InputProps) element.Node { return arrives(p) }

var arrives = component.New(func(c *state.Ctx, p component.InputProps) element.Node {
	input := state.UseRef(c, component.TextHandle{})
	ui.UseArrival(c, func() ui.Target { return input.Current })
	p.Ref = input
	return component.Input(p)
})

// nothing is the empty state of a list. An item that was open when the last one went is closed with it.
func nothing(title, why string, fill ui.Command) element.Node {
	return emptied(emptiedProps{title, why, fill})
}

type emptiedProps struct {
	title, why string
	fill       ui.Command
}

var emptied = component.New(func(c *state.Ctx, p emptiedProps) element.Node {
	here := state.Use(c, ui.Here)
	state.UseEffect(c, func() state.Cleanup {
		if here.Item != "" {
			here.Back()
		}
		return nil
	}, state.On(here.Item))
	return ui.Empty(p.title, p.why, p.fill)
})

type buttonsProps struct {
	above    element.Node
	commands []ui.Command
}

// arrivingButtons is a dialog's text with buttons that take the keyboard.
func arrivingButtons(above element.Node, commands ...ui.Command) element.Node {
	return pressed(buttonsProps{above, commands})
}

var pressed = component.New(func(c *state.Ctx, p buttonsProps) element.Node {
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	return column(p.above, element.FragmentWithRef(first, ui.Buttons(false, p.commands...)))
})

// field returns the props of a field for one line of text.
func field(label, hint string, value state.Prop[string]) component.InputProps {
	return component.InputProps{Label: label, Hint: hint, Value: value}
}

type sendsProps struct {
	yes    string
	busy   bool
	unable bool
	shut   func() // Nil shows no way out.
}

// sends is the row that ends a form.
func sends(p sendsProps) element.Node {
	var out element.Node
	if p.shut != nil {
		out = ui.Button(ui.Can("Cancel", "", p.shut), false)
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: off},
		component.Button(component.ButtonProps{Label: p.yes, Submit: true, Material: style.Solid, Tone: style.Primary, State: style.Busy.If(p.busy), Disabled: p.unable}), out)
}

type wanted struct {
	v     shell.Visit
	ready bool
	open  func(argument string)
}

// useWanted is a hook that opens what the page was opened for once its list is there.
func useWanted(c *state.Ctx, w wanted) {
	waits, wait := state.UseState(c, "")
	shell.UseVisit(c, w.v, func(v shell.Visit) { wait(strings.TrimSpace(v.Argument)) })
	open := state.UseEffectEvent(c, w.open)
	state.UseEffect(c, func() state.Cleanup {
		if waits != "" && w.ready {
			wait("")
			open(waits)
		}
		return nil
	}, state.On(waits, w.ready))
}
