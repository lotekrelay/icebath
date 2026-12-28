package backup

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// given is a slash command's parsed argument: its plain words, and its option values by option name.
type given struct {
	words   []string
	options map[string][]string
}

// readLine parses a view's argument. The names in switches are the options without a value.
func readLine(line string, switches ...string) given {
	out := given{options: map[string][]string{}}
	var words []string
	if read, err := strs.Chat(line); err == nil {
		for _, w := range read {
			words = append(words, w.Text)
		}
	} else {
		words = strings.Fields(line)
	}
	for i := 0; i < len(words); i++ {
		name, isOption := strings.CutPrefix(words[i], "--")
		if !isOption || name == "" {
			out.words = append(out.words, words[i])
			continue
		}
		name, value, has := strings.Cut(name, "=")
		if !has && !slices.Contains(switches, name) && i+1 < len(words) {
			i++
			value = words[i]
		}
		out.options[name] = append(out.options[name], value)
	}
	return out
}

// has reports whether an option was given.
func (g given) has(name string) bool { return len(g.options[name]) > 0 }

// all returns every value of an option.
func (g given) all(name string) []string { return g.options[name] }

// value returns the last value of an option.
func (g given) value(name string) string {
	if all := g.options[name]; len(all) > 0 {
		return all[len(all)-1]
	}
	return ""
}

// tabs splits a view into tabs. The view can change the selected tab through the binding.
func tabs(selected state.Binding[string], all ...kit.Tab) element.Node {
	return tabbed(tabbedProps{selected: selected, all: all})
}

type tabbedProps struct {
	selected state.Binding[string]
	all      []kit.Tab
}

// onTabs reports whether the user opened the current tab from the tab bar.
var onTabs = state.NewContext(false)

var tabbed = component.New(func(c *state.Ctx, props tabbedProps) element.Node {
	chosen, setChosen := state.UseState(c, "")
	panels := make([]component.Panel, len(props.all))
	for i, t := range props.all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	now := props.selected.Get()
	return element.Provide(onTabs, chosen == now, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels,
		Selected: state.Bind(now, func(next string) {
			setChosen(next)
			props.selected.Set(next)
		}),
	}))
})

// lead focuses the table in content when it first shows, so that Enter opens the selected row right away. If the user is moving through
// the tab bar with the keyboard, the focus stays there.
func lead(content element.Node) element.Node {
	return leading(content)
}

var leading = component.New(func(c *state.Ctx, content element.Node) element.Node {
	program, byBar := state.Use(c, app.Current), state.Use(c, onTabs)
	inside := state.UseRef(c, element.FragmentHandle{})
	state.UseEffect(c, func() state.Cleanup {
		if program == nil {
			return nil
		}
		if on := program.Read(app.ActiveElement); !byBar || on == nil || on.Role() != "tab" {
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, content)
})

// column stacks its children in the remaining space, with an empty line between them.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// hold preserves the content's state when elements above it appear and disappear. Without a key, the state would be reset each time.
func hold(content element.Node) element.Node {
	return component.Col(component.Props{Key: "content", Style: kit.Fill}, content)
}

// scroll stacks its children in the remaining space and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// lines is a section with a line of text for each item. It returns nil if items is empty.
func lines(title string, items []string) element.Node {
	if len(items) == 0 {
		return nil
	}
	return kit.Section(title, component.Text(strings.Join(items, "\n")))
}

// once runs fn when the component first shows. It does not run fn again when a page on top of the component closes.
func once(c *state.Ctx, fn func()) {
	ran := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if !ran.Current {
			ran.Current = true
			fn()
		}
		return nil
	}, state.OnMount)
}

// first returns a table's initial selection, which is its first row, so that Enter works right away.
func first[R any](rows []R, key func(R) string) state.Prop[string] {
	if len(rows) == 0 {
		return state.Default("")
	}
	return state.Default(key(rows[0]))
}

// dialog lays out a dialog's content. The content scrolls if the terminal is too short, and the buttons below it are always visible.
func dialog(buttons element.Node, children ...element.Node) element.Node {
	return component.Col(component.Props{Gap: 1, MaxHeight: style.Full, MinHeight: style.Zero},
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MinHeight: 3}}},
			component.Col(component.Props{Gap: 1}, children...)),
		buttons)
}

// footer is the row of buttons at the bottom of a dialog.
func footer(yes string, tone style.Tone, off bool, cancel, send func()) element.Node {
	return component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off},
		component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.T("Cancel"), Style: style.Style{Height: 1}, Listeners: kit.OnClick(cancel),
		}}),
		component.Button(component.ButtonProps{Props: component.Props{
			Label: yes, Disabled: off, Listeners: kit.OnClick(send),
			Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: tone}},
		}}),
	)
}

// input is a single-line text field.
func input(label, hint, place string, value state.Prop[string]) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value}, Placeholder: place,
	}})
}

// toggle is a switch with a label.
func toggle(label, hint string, value state.Prop[bool]) element.Node {
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Label: label}, Hint: hint, Value: value,
	}})
}

// withButton puts a button next to a field, aligned with the text instead of the label above it.
func withButton(field element.Node, label, tip string, do func()) element.Node {
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Col(component.Props{Style: kit.Fill}, field),
		component.Button(component.ButtonProps{Props: component.Props{
			Label: label, Tooltip: tip, Listeners: kit.OnClick(do),
			Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
		}}),
	)
}

// profilePicks is a field for choosing any number of profiles.
func profilePicks(label, hint string, names []string, value state.Prop[[]string]) element.Node {
	options := make([]component.Choice[string], len(names))
	for i, name := range names {
		options[i] = component.Choice[string]{Item: component.Item{Label: name}, Value: name}
	}
	return component.MultiSelect(component.MultiSelectProps[string]{
		Field: component.Field[[]string]{
			Props: component.Props{Label: label, Style: style.Style{MaxHeight: 8}}, Hint: hint, Value: value,
		},
		Choices: component.Choices[string]{Options: options},
	})
}

// useProfiles returns the server's profile names.
func useProfiles(c *state.Ctx) []string {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*profilev1.ListResponse, error) {
		return profilev1connect.NewProfileServiceClient(env.Conn()).List(ctx, &profilev1.ListRequest{})
	})
	var names []string
	for _, p := range listed.Value.GetProfiles() {
		names = append(names, p.GetName())
	}
	return names
}

// ask asks a yes or no question during a task and waits for the answer. It returns false if the user closes the question or ctx ends.
func ask(ctx context.Context, env *kit.Env, title, body string, tone style.Tone) bool {
	answers := make(chan bool, 1)
	answer := func(yes bool) {
		select {
		case answers <- yes:
		default:
		}
	}
	shown := make(chan struct{})
	question := func(mounted func()) kit.Dialog {
		return kit.Dialog{Title: title, Tone: tone, Width: 72, Body: func(shut func()) element.Node {
			return questionBody(questionProps{body: body, tone: tone, mounted: mounted, submit: func(yes bool) {
				answer(yes)
				shut()
			}})
		}}
	}
	// When several dialogs open in the same frame, the newest can end up behind the others, for example behind the running task's log. So
	// the question is opened a second time once it shows, because the other dialogs are open by then.
	shut := env.Dialog(question(sync.OnceFunc(func() { close(shown) })))
	select {
	case yes := <-answers:
		return yes
	case <-ctx.Done():
		shut()
		return false
	case <-shown:
	}
	last := question(nil)
	last.Gone = func() { answer(false) }
	again := env.Dialog(last)
	shut()
	select {
	case yes := <-answers:
		again()
		return yes
	case <-ctx.Done():
		again()
		return false
	}
}

type questionProps struct {
	body    string
	tone    style.Tone
	mounted func() // Called when the question shows. Optional.
	submit  func(yes bool)
}

// questionBody is the content of ask's dialog.
var questionBody = component.New(func(c *state.Ctx, props questionProps) element.Node {
	state.UseEffect(c, func() state.Cleanup {
		if props.mounted != nil {
			props.mounted()
		}
		return nil
	}, state.OnMount)
	return component.Confirm(component.ConfirmProps{
		Props: component.Props{Style: style.Style{
			Surface: style.Surface{Material: style.Plain, Tone: props.tone, Elevation: style.Flat},
		}},
		OnSubmit: props.submit,
	}, component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 12}}}, component.Text(props.body)))
})

// steady returns a query's previous answer while the query runs again with other parameters. This preserves a list's scroll position and
// selection. It starts over when the profile or the server changes.
func steady[M any](c *state.Ctx, q kit.Query[*M]) kit.Query[*M] {
	from := [2]string{kit.Use(c).Client.Reach().Server, kit.UseProfile(c)}
	type answer struct {
		from  [2]string
		value *M
	}
	last := state.UseRef(c, answer{})
	switch {
	case q.Value != nil:
		last.Current = answer{from: from, value: q.Value}
	case last.Current.value != nil && last.Current.from == from:
		q.Value, q.Loaded = last.Current.value, true
	}
	return q
}

// at converts a timestamp from the server. It returns the zero time if t is nil.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// moment formats a timestamp as a date and a relative time. It returns an empty string if t is nil.
func moment(t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	return kit.T("%s (%s)", kit.When(at(t)), kit.Ago(at(t)))
}

// count formats a number for a tab's badge. It returns an empty string if n is zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// plain returns an untrusted path as a single line that is safe to display.
func plain(path string) string {
	return strings.Join(strings.Fields(safetext.CleanText(path)), " ")
}
