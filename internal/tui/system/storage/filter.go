package storage

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// filtering is a filter of conversations a person writes as text, with what the server made of it.
type filtering struct {
	conditions link.Data[*sessionsv1.ConditionsResponse]
	values     map[string]string // The text of each condition, those the server starts with included.
	set        func(key, text string)
	reset      func()
	read       link.Data[*reading]
	settled    bool // read is about values, not about text from before the last change.
}

// reading is what the server read in the text of a filter.
type reading struct {
	text string
	*sessionsv1.ParseFilterResponse
}

// typingPause is how long a person stops typing before the server reads the filter.
const typingPause = 300 * time.Millisecond

// useFilter is a hook for a filter for use. The server names the conditions, reads their text and says what is wrong with it.
func useFilter(c *state.Ctx, use sessionsv1.FilterUse) filtering {
	typed, setTyped := state.UseState(c, map[string]string{})
	f := filtering{conditions: link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.ConditionsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Conditions(ctx, &sessionsv1.ConditionsRequest{Use: use})
	}, use), values: map[string]string{}}
	offered, has := f.conditions.Value()
	for _, condition := range offered.GetConditions() {
		text, changed := typed[condition.GetKey()]
		if !changed {
			text = condition.GetValue()
		}
		f.values[condition.GetKey()] = text
	}
	text := written(f.values)
	asked := state.UseDebounce(c, text, typingPause)
	f.read = link.Load(c, func(ctx context.Context, conn link.Conn) (*reading, error) {
		if !has {
			return &reading{text: asked}, nil
		}
		parsed, err := sessionsv1connect.NewSessionServiceClient(conn).ParseFilter(ctx, &sessionsv1.ParseFilterRequest{Use: use, Values: values(asked), Zone: zone()})
		return &reading{asked, parsed}, err
	}, use, asked, has)
	now, _ := f.read.Value()
	f.settled = has && now != nil && now.ParseFilterResponse != nil && now.text == text && f.read.Phase() == link.Ready
	f.set = func(key, text string) {
		next := maps.Clone(typed)
		next[key] = text
		setTyped(next)
	}
	f.reset = func() { setTyped(map[string]string{}) }
	return f
}

const (
	between = "\x1e" // Stands between two conditions of a written filter.
	within  = "\x1f" // Stands between the key of a condition and its text.
)

// written puts the conditions that have text into one string, which reads depend on.
func written(values map[string]string) string {
	var all []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if text := strings.TrimSpace(values[key]); text != "" {
			all = append(all, key+within+text)
		}
	}
	return strings.Join(all, between)
}

// values takes a written filter apart.
func values(written string) map[string]string {
	all := map[string]string{}
	for _, condition := range strings.Split(written, between) {
		if key, text, ok := strings.Cut(condition, within); ok {
			all[key] = text
		}
	}
	return all
}

// zone names the time zone of this computer, so a date means the person's day and not the server's. It is empty when this computer does
// not name it, and the server's own zone applies then.
func zone() string {
	if named := strings.TrimPrefix(os.Getenv("TZ"), ":"); named != "" && !strings.HasPrefix(named, "/") {
		return named
	}
	to, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	_, named, _ := strings.Cut(to, "zoneinfo/")
	return named
}

// problem returns what is wrong with a condition, or with the whole filter for an empty key.
func (f filtering) problem(key string) error {
	now, _ := f.read.Value()
	if now == nil || now.ParseFilterResponse == nil {
		return nil
	}
	for _, p := range now.GetProblems() {
		if p.GetKey() == key {
			return errors.New(p.GetError())
		}
	}
	return nil
}

// filter returns the filter the text makes, and false while there is none for the text that shows.
func (f filtering) filter() (*sessionsv1.Filter, bool) {
	if !f.settled {
		return nil, false
	}
	now, _ := f.read.Value()
	return now.GetFilter(), now.GetFilter() != nil && len(now.GetProblems()) == 0
}

// words says the filter in words, or that it has problems.
func (f filtering) words() element.Node {
	now, _ := f.read.Value()
	switch {
	case f.conditions.Err() != nil:
		return ui.Show(f.conditions, func(*sessionsv1.ConditionsResponse) element.Node { return nil })
	case f.read.Err() != nil:
		return ui.Show(f.read, func(*reading) element.Node { return nil })
	case now == nil || now.ParseFilterResponse == nil:
		return nil
	case len(now.GetProblems()) > 0:
		about := now.GetProblems()[0]
		title := ""
		offered, _ := f.conditions.Value()
		for _, condition := range offered.GetConditions() {
			if condition.GetKey() == about.GetKey() {
				title = condition.GetTitle() + ": "
			}
		}
		return ui.Status(ui.Failed, title+about.GetError())
	}
	return component.Text("Conversations "+clean(cmp.Or(now.GetSummary(), "of every kind"))+".", ui.Prose)
}

// conditionsForm shows a control for each condition, with its help while it has the focus and its problem under it.
var conditionsForm = component.New(func(c *state.Ctx, f filtering) element.Node {
	about, tell := state.UseState(c, "")
	return ui.Show(f.conditions, func(offered *sessionsv1.ConditionsResponse) element.Node {
		rows, help := make([]element.Node, len(offered.GetConditions())), "Each condition you fill in leaves fewer conversations."
		for i, condition := range offered.GetConditions() {
			key := condition.GetKey()
			if key == about {
				help = condition.GetHelp()
			}
			rows[i] = component.Col(component.Props{Key: key, FlexShrink: style.Off, OnFocus: func(*event.FocusEvent) { tell(key) }},
				control(condition, f.problem(key), state.Bind(f.values[key], func(text string) { f.set(key, text) })))
		}
		var whole element.Node
		if err := f.problem(""); err != nil {
			whole = ui.Status(ui.Failed, err.Error())
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}),
			component.ScrollView(component.ScrollViewProps{Label: "Conditions", Style: ui.Fill, TabIndex: -1}, component.Col(component.Props{FlexShrink: style.Off}, rows...)),
			whole,
			component.Col(component.Props{Height: 3, FlexShrink: style.Off, Overflow: style.OverflowHidden}, ui.Quiet(help, ui.Prose)))
	})
})

// control draws the control a kind of condition takes, with what is wrong with its text.
func control(condition *sessionsv1.Condition, wrong error, value state.Binding[string]) element.Node {
	props := component.Props{Label: condition.GetTitle()}
	switch condition.GetKind() {
	case sessionsv1.ConditionKind_CONDITION_KIND_SWITCH:
		return component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: condition.GetHelp()}, Err: wrong,
			Value: value.Map(func(text string) bool { return text == "true" }, func(on bool) string { return map[bool]string{true: "true", false: "false"}[on] })}})
	case sessionsv1.ConditionKind_CONDITION_KIND_CHOICE:
		options := []component.Choice[string]{{Label: "Any"}}
		for _, choice := range condition.GetChoices() {
			options = append(options, component.Choice[string]{Label: choice.GetTitle(), Description: choice.GetHelp(), Value: choice.GetValue()})
		}
		return ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: props, Value: value, Err: wrong}, Choices: component.Choices[string]{Options: options}})
	}
	hint := map[sessionsv1.ConditionKind]string{sessionsv1.ConditionKind_CONDITION_KIND_TIME: "30, 5h, 2w or a date", sessionsv1.ConditionKind_CONDITION_KIND_RANGE: "10, 10-200, 10+",
		sessionsv1.ConditionKind_CONDITION_KIND_AMOUNT: "0.50, 1+, -2", sessionsv1.ConditionKind_CONDITION_KIND_FOLDER: "/folder or ~/folder"}[condition.GetKind()]
	return component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: props, Value: value, Err: wrong}, Placeholder: hint}, Suffix: unit(condition)})
}

func unit(condition *sessionsv1.Condition) string {
	if condition.GetUnit() == "" {
		return ""
	}
	return " " + condition.GetUnit()
}

// conditionsDialog shows the form over the page, for a window without room for it beside the page.
func conditionsDialog(f filtering, open bool, close func()) element.Node {
	return dialog("Which conversations", 72, open, close, component.Col(component.Props{Gap: 1, Height: style.Clamp(12, style.Full, 34)}, f.words(), conditionsForm(f),
		ui.Buttons(false, ui.Can("Done", "", close), ui.Can("Start over", "", f.reset))))
}
