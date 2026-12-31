package kit

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type readingProps struct {
	title string
	shut  func()
	body  element.Node
}

// Reading is a dialog with the room to read or choose in. Draw it for as long as it is open. A [ui.Browser] works in it as on a page: Esc
// goes back from an item that takes the whole dialog, and closes the dialog otherwise.
func Reading(title string, shut func(), body element.Node) element.Node {
	return reading(readingProps{title, shut, body})
}

var reading = component.New(func(c *state.Ctx, p readingProps) element.Node {
	item, open := state.UseState(c, "")
	arriving := state.UseRef(c, true) // The person came to the dialog or to a part of it, and nothing there has the keyboard yet.
	move := func(to string) { arriving.Current = true; open(to) }
	// A person who presses a key goes on by themselves, so what comes later leaves the keyboard where they are.
	app.UseEvents(c, event.Listeners{Capture: event.Handlers{OnKeyDown: func(*event.KeyEvent) { arriving.Current = false }}})
	return ui.Dialog(component.DialogProps{Title: Plain(p.title), Width: style.Clamp(40, style.Full-4, 124), Height: style.Full - 4,
		Open: state.Bind(true, func(bool) {
			if item != "" {
				move("")
			} else {
				p.shut()
			}
		})}, element.Provide(ui.Here, ui.Trail{Item: item, Open: func(key, _ string) { move(key) }, Back: func() { move("") }, Come: func() { arriving.Current = true },
		Take: func() bool { free := arriving.Current; arriving.Current = false; return free }}, p.body))
})

type tabProps struct {
	id   string
	body element.Node
}

// Tab gives a list in a tab the items that were opened in it, for a page with a list in more than one tab. Without it each list takes an
// item of another one for an item of its own that is gone, and goes back.
func Tab(id string, body element.Node) element.Node { return tab(tabProps{id, body}) }

var tab = component.New(func(c *state.Ctx, p tabProps) element.Node {
	here := state.Use(c, ui.Here)
	inner, mark := here, p.id+"/"
	inner.Item = ""
	if key, mine := strings.CutPrefix(here.Item, mark); mine {
		inner.Item = key
	}
	inner.Open = func(key, name string) { here.Open(mark+key, name) }
	return element.Provide(ui.Here, inner, p.body)
})

// Said is a line that long work wrote.
type Said struct {
	Text  string
	State ui.State
	Head  bool // It is the heading of what follows.
	Quiet bool // It is a detail of the line before it.
}

// Log draws what long work wrote, with nothing cut.
func Log(lines []Said) element.Node {
	all := make([]element.Node, len(lines))
	for i, l := range lines {
		text := Plain(l.Text)
		switch {
		case l.Head:
			all[i] = ui.Heading(text, ui.Prose)
		case l.Quiet:
			all[i] = ui.Quiet(text, style.Style{TextWrap: style.WrapWord, Padding: style.Edges{Left: 2}})
		case l.State != ui.Plain:
			all[i] = ui.Status(l.State, text)
		default:
			all[i] = component.Text(text, style.Style{TextWrap: style.WrapWord})
		}
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// Facts collects the facts of an item and leaves out those without a value.
type Facts []ui.Fact

// Add adds a fact, with the notes that say something.
func (f *Facts) Add(label, value string, notes ...string) { f.Mark(ui.Plain, label, value, notes...) }

// Mark is [Facts.Add] for a fact that is good or bad.
func (f *Facts) Mark(mark ui.State, label, value string, notes ...string) {
	if value = Plain(value); value == "" {
		return
	}
	notes = slices.DeleteFunc(Plains(notes), func(n string) bool { return n == "" })
	*f = append(*f, ui.Fact{Label: label, Value: value, State: mark, Notes: notes})
}

// At writes a time where the person is, with how long ago or how far off it is, and nothing for a time that is not set. Within a day the
// distance alone says it best.
func At(words *lang.Language, t *timestamppb.Timestamp) string {
	if t == nil || t.AsTime().Unix() <= 0 {
		return ""
	}
	if time.Since(t.AsTime()).Abs() < 24*time.Hour {
		return Away(words, t)
	}
	local := t.AsTime().Local()
	return words.Day(local) + ", " + words.When(local) + ", " + Away(words, t)
}

// Away says how long ago or how far off a time is, and nothing for a time that is not set.
func Away(words *lang.Language, t *timestamppb.Timestamp) string {
	if t == nil || t.AsTime().Unix() <= 0 {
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

// UseFolder is a hook that returns the folder the window was started in, and nothing when the server is on another computer, where that
// folder means nothing.
func UseFolder(c *state.Ctx) string {
	away := state.Use(c, state.Use(c, link.Current).Server()).Remote()
	at := state.UseMemo(c, func() string { at, _ := os.Getwd(); return at }, state.OnMount)
	if away {
		return ""
	}
	return at
}

// Choice is a row of a [Menu].
type Choice struct {
	Label, About string
	Run          func()
}

type menuProps struct {
	title   string
	shut    func()
	choices []Choice
}

// Menu is a dialog that lists what a page can do besides its main commands, each with what it does. It closes as one is chosen.
func Menu(title string, shut func(), choices ...Choice) element.Node {
	return menu(menuProps{title, shut, choices})
}

var menu = component.New(func(_ *state.Ctx, p menuProps) element.Node {
	return ui.Dialog(component.DialogProps{Title: p.title, Width: style.Clamp(40, style.Full-4, 84), Open: state.Bind(true, func(bool) { p.shut() })},
		component.List(component.ListProps[Choice]{Collection: component.Collection[Choice]{Props: component.Props{Label: p.title, AutoFocus: true, MinHeight: 3},
			Items: p.choices, ItemKey: func(o Choice) string { return o.Label }, ItemText: func(o Choice) string { return o.Label },
			Selected:   state.Default(p.choices[0].Label),
			OnActivate: func(e component.Entry[Choice]) { p.shut(); e.Item.Run() }},
			RowHeight: func(Choice, int) int { return 2 },
			Render: func(e component.Entry[Choice]) element.Node {
				return component.Col(component.Props{MinWidth: style.Zero, FlexGrow: 1}, component.Text(e.Item.Label), ui.Quiet(e.Item.About, ui.Prose))
			}}))
})
