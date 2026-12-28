package hooks

import (
	"context"
	"sync/atomic"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// scroll stacks children in the remaining space and scrolls when they need more.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// code shows program text unchanged and wraps its long lines. It returns nil when the text is empty.
func code(language, text string) element.Node {
	if text == "" {
		return nil
	}
	return component.CodeBlock(component.CodeBlockProps{
		Props: component.Props{TextWrap: style.WrapChar, FlexShrink: style.Off}, Code: text, Language: language,
	})
}

// useRow keeps a table's selected row as state, starting with the row that has the key start. It returns that row for the content
// beside the table. It returns the first row until the user selects a row, and again when the selected row is gone.
func useRow[R any](c *state.Ctx, start string, items []R, key func(R) string) (state.Binding[string], *R) {
	selected, choose := state.UseState(c, start)
	for i := range items {
		if key(items[i]) == selected {
			return state.Bind(selected, choose), &items[i]
		}
	}
	if len(items) == 0 {
		return state.Bind("", choose), nil
	}
	return state.Bind("", choose), &items[0]
}

// saving is an editor's save state: whether a save is running, and the error from the last save.
type saving struct {
	env     *kit.Env
	busy    bool
	failed  string
	setBusy func(bool)
	setFail func(string)
	shows   *atomic.Bool
}

// useSaving returns an editor's save state.
func useSaving(c *state.Ctx) saving {
	busy, setBusy := state.UseState(c, false)
	failed, setFail := state.UseState(c, "")
	// An editor moves on after a save only if it is still open. A closed editor has nothing left to close.
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)
	return saving{env: kit.Use(c), busy: busy, failed: failed, setBusy: setBusy, setFail: setFail, shows: shows}
}

// run saves in the background. A failure shows in the editor. After a success, run calls then if the editor is still open.
func (s saving) run(work func(ctx context.Context) error, then func()) {
	if s.busy {
		return
	}
	s.setBusy(true)
	s.setFail("")
	go func() {
		err := work(s.env.Life())
		s.setBusy(false)
		if err != nil {
			s.setFail(kit.Said(err))
			return
		}
		if s.shows.Load() {
			then()
		}
	}()
}

// status shows a spinner while a save is running, or the error from the last save.
func (s saving) status() element.Node {
	switch {
	case s.busy:
		return component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
	case s.failed != "":
		return kit.Banner(style.Danger, s.failed)
	}
	return nil
}

// actions returns an editor's actions: save and cancel. Canceling asks for confirmation when something was changed. A nil cancel hides
// that action.
func (s saving) actions(label string, changed bool, save, cancel func()) []kit.Action {
	leave := kit.Action{Label: kit.T("Cancel"), Hidden: cancel == nil, Do: cancel}
	if changed && cancel != nil {
		leave.Confirm = kit.T("Leave the editor? Your changes will not be saved.")
	}
	return []kit.Action{
		{Label: label, Key: "ctrl+s", Global: true, Primary: true, Disabled: s.busy, Do: save},
		leave,
	}
}

// form builds the controls for editing a draft.
type form[D any] struct {
	desk
	draft state.Binding[D]
}

// text returns an input for a text in the draft.
func (f form[D]) text(label, hint, place string, at func(*D) *string) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{
		Field:       component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.draft.Field(at)},
		Placeholder: place,
	}})
}

// secret returns an input for a text in the draft and hides what the user types.
func (f form[D]) secret(label, hint string, at func(*D) *string) element.Node {
	return component.Input(component.InputProps{Mask: '•', TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.draft.Field(at)},
	}})
}

// lines returns an input for a text in the draft that can have several lines.
func (f form[D]) lines(label, hint string, rows int, at func(*D) *string) element.Node {
	return component.TextArea(component.TextAreaProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.draft.Field(at)},
	}, Rows: rows, MaxRows: 12})
}

// toggle returns a switch for a setting in the draft.
func (f form[D]) toggle(label, hint string, at func(*D) *bool) element.Node {
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Label: label}, Hint: hint, Value: f.draft.Field(at),
	}})
}

// choose returns a list for choosing the value of a text in the draft.
func (f form[D]) choose(label, hint string, at func(*D) *string, options ...kit.Choice) element.Node {
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.draft.Field(at)},
		Choices: component.Choices[string]{Options: choices(options), Filter: component.Filter{Show: len(options) > 8}},
	})
}

// several returns a list for choosing any number of values in the draft.
func (f form[D]) several(label, hint string, at func(*D) *[]string, options ...kit.Choice) element.Node {
	return component.MultiSelect(component.MultiSelectProps[string]{
		Field: component.Field[[]string]{
			Props: component.Props{Label: label, MaxHeight: 12}, Hint: hint, Value: f.draft.Field(at),
		},
		Choices: component.Choices[string]{Options: choices(options), Filter: component.Filter{Show: len(options) > 8}},
	})
}

// choices converts options into the choices for a form's list.
func choices(options []kit.Choice) []component.Choice[string] {
	out := make([]component.Choice[string], len(options))
	for i, o := range options {
		out[i] = component.Choice[string]{
			Item:  component.Item{ID: kit.Or(o.Value, "default"), Label: kit.Or(o.Label, o.Value), Description: o.About, Group: o.Group},
			Value: o.Value,
		}
	}
	return out
}

// pick returns a text field with a button that opens a server picker. The function put adds the picked choice to the text and returns
// the result.
func (f form[D]) pick(label, hint, picks string, at func(*D) *string, put func(now, picked string) string) element.Node {
	value := f.draft.Field(at)
	return withButton(kit.T("Choose"), label, component.Input(component.InputProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value},
	}}), func() {
		f.env.PickOption(kit.OptionPick{Title: label, Picks: picks, Pick: func(_ context.Context, o *configv1.Option) error {
			value.Update(func(now string) string { return put(now, o.GetValue()) })
			return nil
		}})
	})
}

// list edits a list with one item per line, with a button that offers items to add. A nil add hides the button.
func (f form[D]) list(label, hint string, at func(*D) *string, add func(value state.Binding[string])) element.Node {
	value := f.draft.Field(at)
	area := component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 8, TextField: component.TextField{
		Field:       component.Field[string]{Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value},
		Placeholder: kit.T("One per line"),
	}})
	if add == nil {
		return withButton("", label, area, nil)
	}
	return withButton(kit.T("Add"), label, area, func() { add(value) })
}

// offer returns an add function for list that offers options.
func (f form[D]) offer(title string, options []kit.Choice) func(state.Binding[string]) {
	return func(value state.Binding[string]) {
		f.env.Choose(kit.Choosing{Title: title, Options: options, Custom: true, Pick: func(_ context.Context, picked string) error {
			value.Update(func(now string) string { return addTo(now, "\n", "", picked) })
			return nil
		}})
	}
}

// folders edits the folders that something can write to without asking. They are folders on the server's computer, so the button for
// choosing a folder shows only when the server runs on this computer.
func (f form[D]) folders(label, hint string, at func(*D) *string) element.Node {
	var add func(state.Binding[string])
	if icebath.SameComputer(f.env.Client.Reach().Server) {
		add = func(value state.Binding[string]) {
			f.env.PickFile(kit.FilePick{Title: label, Folder: true, Pick: func(_ context.Context, path string) error {
				value.Update(func(now string) string { return addTo(now, "\n", "", path) })
				return nil
			}})
		}
	}
	return f.list(label, hint, at, add)
}

// withButton shows a button beside a field, one row below the label so that it lines up with the text. An empty name leaves the button
// out.
func withButton(name, about string, field element.Node, press func()) element.Node {
	var button element.Node
	if name != "" {
		button = component.Button(component.ButtonProps{Props: component.Props{
			Label: name, Tooltip: about, Listeners: kit.OnClick(press),
			Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
		}})
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, field, button)
}
