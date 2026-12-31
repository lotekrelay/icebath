package tasks

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often a page on screen reads again what no stream tells, such as why ready cards wait.
const readEvery = 5 * time.Second

// firm keeps a part at its own size.
var firm = style.Style{FlexShrink: style.Off}

// request returns the ID of a request, so one that is sent again after its answer was lost does nothing twice.
func request() string { return rand.Text() }

// safe shows the hidden characters of text that a model, a tool or another person wrote.
func safe(text string) string { return safetext.Reveal(text) }

// flat is safe text on one line.
func flat(text string) string { return safe(strings.Join(strings.Fields(text), " ")) }

// sentence ends text with a period when it has no end of its own, and starts it with a capital.
func sentence(words *lang.Language, text string) string {
	if text = strings.TrimSpace(text); text == "" || strings.ContainsAny(text[len(text)-1:], ".!?") {
		return words.Capital(text)
	}
	return words.Capital(text) + "."
}

// counted writes a number of things.
func counted(words *lang.Language, n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return words.Number(n) + " " + many
}

// ago says how long ago a time was, and nothing for no time.
func ago(words *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return words.Ago(time.Since(at.AsTime()))
}

// linesOf returns the lines of text that hold something.
func linesOf(text string) []string {
	var all []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			all = append(all, line)
		}
	}
	return all
}

// some returns the texts that say something.
func some(all ...string) []string {
	var kept []string
	for _, text := range all {
		if strings.TrimSpace(text) != "" {
			kept = append(kept, text)
		}
	}
	return kept
}

// warned splits the message of a change into what was done and what the server warns of, which it marks with a sign.
func warned(message string) link.Outcome {
	said, warning, found := strings.Cut(message, "⚠")
	if !found {
		return link.Did(strings.TrimSpace(message))
	}
	return link.Outcome{Tone: link.Warned, Said: strings.TrimSpace(said), Detail: strings.TrimSpace(strings.ReplaceAll(warning, "⚠", ""))}
}

// quiet is the outcome of a change the page shows by itself: only what the server warns of is said.
func quiet(message string) link.Outcome {
	if out := warned(message); out.Tone == link.Warned {
		return out
	}
	return link.Outcome{}
}

// say tells the person how something went that a form sent, once the form is gone. An action without a form tells it by itself.
func say(l *link.Link, name string, form bool, out link.Outcome) {
	if form && out.Text() != "" {
		l.Tell(link.Notice{ID: name, Tone: out.Tone, Title: name, Body: out.Text()})
	}
}

// section is a heading with what stands under it, and nothing when there is nothing.
func section(title string, body ...element.Node) element.Node {
	var kept []element.Node
	for _, node := range body {
		if node != nil {
			kept = append(kept, node)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{ui.Heading(title)}, kept...)...)
}

// spaced puts a blank row over a part.
func spaced(part element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off, Padding: style.Edges{Top: 1}}, part)
}

// footed shows what can be done on a page without an item under its list, and not while an item is open in its place.
func footed(here ui.Trail, list element.Node, commands ...ui.Command) element.Node {
	var foot element.Node
	if here.Item == "" {
		foot = ui.Buttons(false, commands...)
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), list, foot)
}

// within gives a part of a page its own share of the page's place in the history, so an item that one part opens is not taken for an item
// of another.
func within(here ui.Trail, name string, body element.Node) element.Node {
	prefix, inner := name+":", here
	item, mine := strings.CutPrefix(here.Item, prefix)
	if inner.Item = ""; mine {
		inner.Item = item
	}
	inner.Open = func(key, title string) { here.Open(prefix+key, title) }
	return element.Provide(ui.Here, inner, body)
}

// dialogProps is a form in a dialog. It stays open with what the person typed until the server accepts it.
type dialogProps[T any] struct {
	title, about, yes string
	start             T
	danger            bool
	shut              func()
	submit            func(context.Context, T) error
	fields            func(state.Binding[T]) element.Node
}

// dialog shows a form in a dialog.
func dialog[T any](p dialogProps[T]) element.Node {
	return frame(p.title, p.shut, element.New(renderDialog[T], p))
}

// lid is a form or a list that is open over a page.
type lid[T any] struct {
	of  T
	key string // Tells it from another one of its kind, so nothing typed in one stands in the next.
}

// useLid is a hook that keeps what is open over a page: what it is, nil for nothing, what opens another one, and what shuts this one. A form
// that finishes shuts itself alone, and never the one the person opened in the meantime.
func useLid[T any](c *state.Ctx) (now *lid[T], open func(T), shut func()) {
	over := state.UseBinding(c, state.Default[*lid[T]](nil))
	now = over.Get()
	return now, func(of T) { over.Set(&lid[T]{of, request()}) }, func() {
		over.Update(func(at *lid[T]) *lid[T] {
			if at == now {
				return nil
			}
			return at
		})
	}
}

// frame is a dialog that is open for as long as it is drawn.
func frame(title string, shut func(), body element.Node) element.Node {
	return ui.Dialog(component.DialogProps{Title: flat(title), Width: style.Clamp(40, style.Full-4, 80), Open: state.Bind(true, func(bool) { shut() })}, body)
}

func renderDialog[T any](c *state.Ctx, p dialogProps[T]) element.Node {
	value := state.UseBinding(c, state.Default(p.start))
	var about element.Node
	if p.about != "" {
		about = ui.Quiet(p.about, ui.Prose)
	}
	return component.Form(component.FormProps[T]{Field: component.Field[T]{Value: value}, Action: p.submit,
		Render: func(value state.Binding[T]) element.Node {
			return component.Col(component.Props{Gap: 1}, about, p.fields(value),
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, send(sendProps{p.yes, p.danger}), ui.Button(ui.Can("Cancel", "", p.shut), false)))
		}})
}

type sendProps struct {
	label  string
	danger bool
}

// send is the button that sends a form.
var send = component.New(func(c *state.Ctx, p sendProps) element.Node {
	form := state.Use(c, component.FormStatus)
	props := component.ButtonProps{Label: p.label, Submit: true, Material: style.Solid, Tone: style.Primary, State: style.Busy.If(form.Pending)}
	if p.danger {
		props.Tone = style.Danger
	}
	return component.Button(props)
})

// entry is a field of one line.
type entry struct {
	label, example, hint string
	first, needed        bool
	check                func(string) error
	suggest              []string
}

func (e entry) draw(value state.Binding[string]) element.Node {
	return component.Input(component.InputProps{Suggestions: e.suggest, TextField: component.TextField{Placeholder: e.example, Field: component.Field[string]{
		Props: component.Props{Label: e.label, AutoFocus: e.first}, Value: value, Required: e.needed, Hint: e.hint, Validate: e.check}}})
}

// prose is a field of several lines. Ctrl+Enter sends its form.
func (e entry) prose(value state.Binding[string], rows int) element.Node {
	return component.TextArea(component.TextAreaProps{Rows: rows, MaxRows: rows + 4, ExternalEditor: true, TextField: component.TextField{Placeholder: e.example,
		Field: component.Field[string]{Props: component.Props{Label: e.label, AutoFocus: e.first}, Value: value, Required: e.needed, Hint: e.hint, Validate: e.check}}})
}

// flag is a switch with a sentence about it.
func flag(label, about string, value state.Binding[bool]) element.Node {
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: label}, Hint: about, Value: value}})
}

// pick is a field with choices.
func pick(label, hint string, first bool, value state.Binding[string], options []component.Choice[string]) element.Node {
	return ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: component.Props{Label: label, AutoFocus: first}, Hint: hint, Value: value},
		Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 8, Placeholder: "Search"}}})
}

func choice(value, label, about string) component.Choice[string] {
	return component.Choice[string]{Item: component.Item{ID: "=" + value, Label: label, Description: about}, Value: value}
}

// offer is a row of a [menu].
type offer struct {
	title, about string
	run          func()
}

type menuProps struct {
	label string
	all   []offer
	shut  func()
}

// menu is a dialog with things to choose from, where Enter takes one.
func menu(title string, shut func(), all []offer) element.Node {
	return frame(title, shut, offers(menuProps{title, all, shut}))
}

var offers = component.New(func(c *state.Ctx, p menuProps) element.Node {
	first := ""
	if len(p.all) > 0 {
		first = p.all[0].title
	}
	at, choose := state.UseState(c, first)
	props := component.ListProps[offer]{Render: func(e component.Entry[offer]) element.Node {
		var about element.Node
		if e.Item.about != "" {
			about = ui.Quiet(e.Item.about, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero})
		}
		return component.Row(ui.Filling(component.Props{Gap: 2}), component.Text(e.Item.title, ui.Line, firm), about)
	}}
	props.Label, props.AutoFocus, props.Items, props.Selected = flat(p.label), true, p.all, state.Bind(at, choose)
	props.Height = style.Cells(min(max(len(p.all), 1), 16))
	props.ItemKey = func(o offer) string { return o.title }
	props.OnActivate = func(e component.Entry[offer]) {
		p.shut()
		e.Item.run()
	}
	return component.List(props)
})

// talks reads the conversations a person can choose from, the one that was active last first.
func talks(c *state.Ctx) link.Data[[]*sessionsv1.Session] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Session, error) {
		all, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Limit: 100}})
		return all.GetSessions(), err
	}).On(c, link.TopicSessions)
}

// titled is what a list calls a conversation.
func titled(words *lang.Language, s *sessionsv1.Session) string {
	return cmp.Or(flat(s.GetTitle()), flat(s.GetPreview()), "A conversation without a title")
}

type conversationProps struct {
	label, hint, none string
	first             bool
	value             state.Binding[string]
}

// conversation is a field that takes one of the conversations.
var conversation = component.New(func(c *state.Ctx, p conversationProps) element.Node {
	words := link.Words(c)
	all := talks(c)
	var options []component.Choice[string]
	if p.none != "" {
		options = append(options, choice("", p.none, ""))
	}
	sessions, _ := all.Value()
	for _, s := range sessions {
		options = append(options, choice(s.GetId(), titled(words, s), ""))
	}
	var trouble element.Node
	if all.Phase() == link.Broken {
		trouble = ui.Status(ui.Failed, "The conversations could not be read. "+link.Sentence(all.Err()))
	}
	return component.Col(component.Props{}, pick(p.label, p.hint, p.first, p.value, options), trouble)
})

type readerProps struct {
	label string
	live  bool
	read  func(ctx context.Context, conn link.Conn) (string, error)
	keys  string // What read depends on.
	none  string
}

// reader shows a long text in a dialog, and reads it again while it grows.
var reader = component.New(func(c *state.Ctx, p readerProps) element.Node {
	text := link.Load(c, p.read, p.keys)
	state.UseInterval(c, 2*time.Second, func() {
		if p.live {
			text.Reload()
		}
	})
	return component.Col(component.Props{Height: 28, When: style.When{style.MaxHeight(34): {Height: 16}}}, ui.Show(text, func(text string) element.Node {
		if strings.TrimSpace(text) == "" {
			return ui.Quiet(p.none, ui.Prose)
		}
		props := component.StreamProps{Content: strings.Split(safe(strings.TrimRight(safetext.StripANSI(text), "\n")), "\n")}
		props.Label, props.AutoFocus, props.Style = p.label, true, style.Merge(ui.Fill, style.Style{TextWrap: style.WrapChar})
		return component.Stream(props)
	}))
})
