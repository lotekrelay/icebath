package runs

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// local converts a server time to this computer's time zone. It returns the zero time when at is nil.
func local(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when formats a time with its date and how long ago it was. It returns an empty string when at is nil.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	t := local(at)
	if time.Since(t) < 0 {
		return kit.When(t)
	}
	return kit.T("%s (%s)", kit.When(t), kit.Ago(t))
}

// short formats a time for a table column. It returns an empty string when at is nil.
func short(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.Short(local(at))
}

// took returns the time from started to ended, or to the present when ended is nil. It returns an empty string when started is nil.
func took(started, ended *timestamppb.Timestamp) string {
	if started == nil {
		return ""
	}
	d := time.Since(started.AsTime())
	if ended != nil {
		d = ended.AsTime().Sub(started.AsTime())
	}
	if d < 0 {
		return ""
	}
	return length(d)
}

// length formats a duration to fit a narrow column, such as 4s, 3m 10s or 2h 5m.
func length(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return kit.T("%ds", int(d.Seconds()))
	case d < time.Hour:
		return kit.T("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return kit.T("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

// count formats a number for a tab's badge. It returns an empty string for zero, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// number formats a number for a fact. It returns an empty string for zero, which hides the fact.
func number[N int32 | int64](n N) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// money formats a cost in US dollars. It returns an empty string for zero.
func money(cost float64) string {
	switch {
	case cost == 0:
		return ""
	case cost < 0.01:
		return fmt.Sprintf("$%.4f", cost)
	}
	return fmt.Sprintf("$%.2f", cost)
}

// said is a state's label and tone.
type said struct {
	word string
	tone style.Tone
}

// stateOf returns the label and tone for a run, job, batch, batch row, delivery or ledger entry in the given state.
func stateOf(state string) said {
	switch state {
	case "waiting":
		return said{kit.T("Waiting"), style.Secondary}
	case "claimed":
		return said{kit.T("Starting"), style.Primary}
	case "running":
		return said{kit.T("Running"), style.Primary}
	case "sending":
		return said{kit.T("Sending"), style.Primary}
	case "left":
		return said{kit.T("Left behind"), style.Warning}
	case "done", "completed":
		return said{kit.T("Done"), style.Success}
	case "delivered":
		return said{kit.T("Delivered"), style.Success}
	case "failed":
		return said{kit.T("Failed"), style.Danger}
	case "stopped", "cancelled":
		return said{kit.T("Stopped"), style.Warning}
	case "paused":
		return said{kit.T("Paused"), style.Warning}
	case "interrupted":
		return said{kit.T("Interrupted"), style.Warning}
	case "cut":
		return said{kit.T("Cut off"), style.Warning}
	case "discarded":
		return said{kit.T("Discarded"), style.Warning}
	case "missed":
		return said{kit.T("Missed"), style.Warning}
	case "unknown":
		return said{kit.T("Unknown"), style.Warning}
	}
	return said{kit.Humanize(state), style.Neutral}
}

// stateColumn is the table column that shows each item's state.
func stateColumn[R any](state func(R) string) kit.Column[R] {
	return kit.Column[R]{
		Title: kit.T("State"), Width: 12,
		Text: func(item R) string { return stateOf(state(item)).word },
		Tone: func(item R) style.Tone { return stateOf(state(item)).tone },
	}
}

// choices returns states as options to choose from.
func choices(states ...string) []kit.Choice {
	all := make([]kit.Choice, len(states))
	for i, s := range states {
		all[i] = kit.Choice{Value: s, Label: stateOf(s).word}
	}
	return all
}

// splitProfile splits an argument into its leading @profile, if any, and the remaining text.
func splitProfile(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// cutWord returns a text's first word and the remaining text. A word in quotes can contain spaces.
func cutWord(text string) (word, rest string) {
	text = strings.TrimSpace(text)
	if text != "" && (text[0] == '"' || text[0] == '\'') {
		if end := strings.IndexByte(text[1:], text[0]); end >= 0 {
			return text[1 : end+1], strings.TrimSpace(text[end+2:])
		}
	}
	word, rest, _ = strings.Cut(text, " ")
	return word, strings.TrimSpace(rest)
}

// aboutProfile shows which profile a view is about, unless it is the window's profile.
func aboutProfile(profile string) element.Node {
	if profile == "" {
		return nil
	}
	return kit.Banner(style.Primary, kit.T("Showing the profile %s.", profile))
}

// scroll stacks children in the remaining space, and scrolls when they need more.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// fit renders a table for the available width. A terminal with 80 columns is not roomy.
func fit(render func(roomy bool) element.Node) element.Node {
	return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node { return render(size.W >= 90) })
}

// without removes the columns with the given titles.
func without[R any](columns []kit.Column[R], titles ...string) []kit.Column[R] {
	return slices.DeleteFunc(columns, func(col kit.Column[R]) bool { return oneOf(col.Title, titles...) })
}

// column stacks children in the remaining space.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// heading is the line at the top of a page, with its title and status.
func heading(title string, s said, more string) element.Node {
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(title), kit.Badge(s.word, s.tone), kit.Quiet(more))
}

// firstRow returns a table's initial selection. It is the first row, so that Enter works right away.
func firstRow[R any](rows []R, key func(R) string) state.Prop[string] {
	if len(rows) == 0 {
		return state.Default("")
	}
	return state.Default(key(rows[0]))
}

// onBar is whether the user reached the current content through the tab bar around it. If a tab has the focus, it is then a tab on that
// bar.
var onBar = state.NewContext(false)

// tabsProps are the props of tabbed.
type tabsProps struct {
	start string
	all   []kit.Tab
}

// tabs shows one of several view parts, like kit.Tabs. It also lets the table in each part know whether the user is on the tab bar.
func tabs(start string, all ...kit.Tab) element.Node {
	return tabbed(tabsProps{start: start, all: all})
}

var tabbed = component.New(func(c *state.Ctx, props tabsProps) element.Node {
	now, setNow := state.UseState(c, kit.Or(props.start, props.all[0].ID))
	chosen, setChosen := state.UseState(c, "")
	panels := make([]component.Panel, len(props.all))
	for i, t := range props.all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	return element.Provide(onBar, chosen == now, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels,
		Selected: state.Bind(now, func(next string) {
			setChosen(next)
			setNow(next)
		}),
	}))
})

// lead focuses a table once it has rows, so that the arrow keys and Enter work right away. The focus does not move while the user is going
// through the tabs with the keys or typing in a field.
func lead(rows int, content element.Node) element.Node {
	key := "rows"
	if rows == 0 {
		key = "empty"
	}
	// A table is mounted again when it gets its first rows, so that its first row is selected.
	return leading(leadProps{rows: rows, content: content}).Key(key)
}

// leadProps are the props of leading.
type leadProps struct {
	rows    int
	content element.Node
}

var leading = component.New(func(c *state.Ctx, props leadProps) element.Node {
	program, byBar := state.Use(c, app.Current), state.Use(c, onBar)
	inside := state.UseRef(c, element.FragmentHandle{})
	state.UseEffect(c, func() state.Cleanup {
		if program == nil || props.rows == 0 {
			return nil
		}
		on := program.Read(app.ActiveElement)
		if on == nil || on.Role() != "textbox" && !(byBar && on.Role() == "tab") {
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, props.content)
})

// withPick returns a text field with a button next to it that offers values to fill in. The button is left out when pick is nil.
func withPick(label, hint, place string, value state.Binding[string], pick func()) element.Node {
	var button element.Node
	if pick != nil {
		button = component.Button(component.ButtonProps{Props: component.Props{
			// The button is level with the text, one row below the label.
			Label: kit.T("Choose"), Tooltip: label, Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
			Listeners: kit.OnClick(pick),
		}})
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Input(component.InputProps{TextField: component.TextField{Placeholder: place, Field: component.Field[string]{
			Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value,
		}}}),
		button)
}

// anything is the value for a choice that does not filter. With an empty value, the arrow keys could not distinguish that choice from no
// selection.
const anything = "anything"

// chosen returns a choice's value, or an empty string for the choice that does not filter.
func chosen(value string) string {
	if value == anything {
		return ""
	}
	return strings.TrimSpace(value)
}

// oneOf reports whether word is one of words.
func oneOf(word string, words ...string) bool {
	return slices.Contains(words, word)
}
