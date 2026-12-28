package kit

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Dialog is a box that shows above everything else until it is closed.
type Dialog struct {
	Title string                          // Heading
	Tone  style.Tone                      // Color and meaning
	Width style.Dimension                 // Width. If it is not set, the dialog is as wide as its content.
	Body  func(close func()) element.Node // Returns the content, which calls close when it is done
	Gone  func()                          // Called once after the dialog has closed, regardless of how it was closed
	id    int64
}

// Dialog shows a dialog and returns the function that closes it.
func (e *Env) Dialog(d Dialog) (close func()) {
	d.id = e.seq.Add(1)
	e.dialogs.Update(func(open []Dialog) []Dialog { return append(slices.Clone(open), d) })
	return func() { e.closeDialog(d.id) }
}

func (e *Env) closeDialog(id int64) {
	var gone func()
	e.dialogs.Update(func(open []Dialog) []Dialog {
		gone = nil
		return slices.DeleteFunc(slices.Clone(open), func(d Dialog) bool {
			if d.id == id {
				gone = d.Gone
			}
			return d.id == id
		})
	})
	if gone != nil {
		gone()
	}
}

// Dialogs shows the open dialogs. The program renders it once, at its root.
var Dialogs = component.View(func(c *state.Ctx) element.Node {
	env := Use(c)
	open := state.Use(c, env.dialogs)
	return element.Each(open, func(d Dialog) string { return itoa(d.id) }, func(i int, d Dialog) element.Node {
		shut := func() { env.closeDialog(d.id) }
		return component.Dialog(component.DialogProps{
			// A newer dialog is above the older ones, even when two open at the same moment.
			Props: component.Props{Style: style.Style{
				Width: d.Width, MaxWidth: style.Full - 4, MaxHeight: style.Full - 2, Surface: style.Surface{Tone: d.Tone}, ZIndex: 100 + i,
			}},
			Parts: component.Parts{Title: d.Title},
			Open: state.Bind(true, func(open bool) {
				if !open {
					shut()
				}
			}),
		}, element.Provide(within, d.id, d.Body(shut)))
	})
})

// within is the surrounding dialog's ID, or zero outside a dialog.
var within = state.NewContext(int64(0))

// front reports whether a component's actions respond to their keys right now, which means that no other dialog is open on top of
// it. A dialog takes the keys from the page behind it and from the dialog that opened it.
func front(c *state.Ctx, env *Env) bool {
	mine := state.Use(c, within)
	open := state.Use(c, env.dialogs)
	return len(open) == 0 || open[len(open)-1].id == mine
}

// Confirmation is a yes or no question to answer before something is done.
type Confirmation struct {
	Title string                          // The action to confirm, for the heading
	Body  string                          // The question, which also explains the consequences
	Tone  style.Tone                      // Color and meaning. Danger is for an action that destroys something.
	Yes   string                          // Label for the yes button. Empty means "Yes".
	No    string                          // Label for the no button. Empty means "No".
	Run   func(ctx context.Context) error // Does the work in the background after a yes. A failure shows in a toast.
	Else  func()                          // Called after a no, and when the dialog is closed without an answer
}

// Confirm asks a question, and calls Run if the answer is yes.
func (e *Env) Confirm(q Confirmation) {
	var said atomic.Bool
	gone := func() {
		if !said.Load() && q.Else != nil {
			q.Else()
		}
	}
	e.Dialog(Dialog{Title: q.Title, Tone: q.Tone, Width: 64, Gone: gone, Body: func(shut func()) element.Node {
		return component.Confirm(component.ConfirmProps{
			Props: component.Props{Style: style.Style{
				Surface: style.Surface{Material: style.Plain, Tone: q.Tone, Elevation: style.Flat},
			}},
			Yes: q.Yes, No: q.No,
			OnSubmit: func(yes bool) {
				said.Store(yes)
				shut()
				if yes && q.Run != nil {
					e.Go(q.Title, q.Run)
				}
			},
		}, component.Text(q.Body))
	}})
}

// Show shows read-only content in a dialog.
func (e *Env) Show(title string, node element.Node) {
	e.Dialog(Dialog{Title: title, Width: style.Pct(80), Body: func(func()) element.Node {
		return component.ScrollView(component.ScrollViewProps{Props: component.Props{
			Style: style.Style{MaxHeight: style.Full, MinHeight: 3},
		}}, node)
	}})
}

// Prompt asks for a single text.
type Prompt struct {
	Title       string                                        // Heading, which says why the text is needed
	Label       string                                        // Field name
	Hint        string                                        // Help below the field
	Value       string                                        // Initial text
	Placeholder string                                        // Text to show while the field is empty
	Secret      bool                                          // Hides the typed text
	Lines       bool                                          // Allows several lines
	Optional    bool                                          // Allows an empty answer
	Yes         string                                        // Label for the submit button. Empty means "OK".
	Submit      func(ctx context.Context, value string) error // Receives the text. If it fails, the dialog stays open and shows the error.
}

// Prompt asks the user for a text and passes it to Submit.
func (e *Env) Prompt(p Prompt) {
	e.Dialog(Dialog{Title: p.Title, Width: 72, Body: func(shut func()) element.Node {
		return promptBody(promptProps{Prompt: p, shut: shut})
	}})
}

type promptProps struct {
	Prompt
	shut func()
}

var promptBody = component.New(func(c *state.Ctx, props promptProps) element.Node {
	value, setValue := state.UseState(c, props.Value)
	sending := useSubmit(c, props.shut)
	submit := func() {
		if value == "" && !props.Optional {
			return
		}
		sending.run(func(ctx context.Context) error { return props.Submit(ctx, value) })
	}
	field := component.TextField{
		Field: component.Field[string]{
			Props:    component.Props{Label: props.Label, AutoFocus: true},
			Value:    state.Bind(value, setValue),
			Hint:     props.Hint,
			Required: !props.Optional,
		},
		Placeholder: props.Placeholder,
		OnSubmit:    func(string) { submit() },
	}
	var input element.Node
	if props.Lines {
		input = component.TextArea(component.TextAreaProps{TextField: field, Rows: 4, MaxRows: 12})
	} else {
		in := component.InputProps{TextField: field}
		if props.Secret {
			in.Mask = '•'
		}
		input = component.Input(in)
	}
	return component.Col(component.Props{Gap: 1},
		input,
		sending.footer(or(props.Yes, T("OK")), style.Primary, submit),
	)
})

// Choice is one of the options that Choose offers.
type Choice struct {
	Value    string // Value that is passed to Pick
	Label    string // Name to show. Empty means the value.
	About    string // Secondary text
	Badge    string // Short text after the name
	Group    string // Heading in the list
	Disabled bool   // The option cannot be chosen
}

// Choosing asks the user to pick one of several options.
type Choosing struct {
	Title   string                                        // Heading, which says what to choose
	Options []Choice                                      // The options
	Custom  bool                                          // Also accepts the text in the search field as an answer
	Pick    func(ctx context.Context, value string) error // Receives the choice. If it fails, the dialog stays open and shows the error.
}

// Choose asks the user to pick one of several options and passes the choice to Pick.
func (e *Env) Choose(q Choosing) {
	e.Dialog(Dialog{Title: q.Title, Width: 72, Body: func(shut func()) element.Node {
		return chooseBody(chooseProps{Choosing: q, shut: shut})
	}})
}

type chooseProps struct {
	Choosing
	shut func()
}

var chooseBody = component.New(func(c *state.Ctx, props chooseProps) element.Node {
	sending := useSubmit(c, props.shut)
	query, setQuery := state.UseState(c, "")
	pick := func(value string) {
		sending.run(func(ctx context.Context) error { return props.Pick(ctx, value) })
	}
	label := func(o Choice) string { return or(o.Label, o.Value) }
	var custom element.Node
	if props.Custom && query != "" {
		custom = component.Button(component.ButtonProps{Props: component.Props{
			Label: T("Use \"%s\"", query), Style: style.Style{Height: 1},
			Listeners: listen(func() { pick(query) }),
		}})
	}
	searched := len(props.Options) > 8 || props.Custom
	var typing event.Listeners
	if searched {
		typing = typed(query, setQuery)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: 6, Listeners: typing},
		component.List(component.ListProps[Choice]{
			Collection: component.Collection[Choice]{
				Props: component.Props{Label: props.Title, AutoFocus: true, Style: style.Style{MaxHeight: 16, MinHeight: 3}},
				Items: props.Options,
				// An option can have an empty value, which is not a valid row key.
				ItemKey:  func(o Choice) string { return "=" + o.Value },
				ItemText: func(o Choice) string { return label(o) + " " + o.About },
				Filter:   component.Filter{Show: searched, Query: state.Bind(query, setQuery)},
				OnActivate: func(e component.Entry[Choice]) {
					if !e.Item.Disabled {
						pick(e.Item.Value)
					}
				},
			},
			Group: func(o Choice) string { return o.Group },
			Render: func(e component.Entry[Choice]) element.Node {
				return component.Row(component.Props{Gap: 1},
					component.Text(label(e.Item), style.Style{FlexShrink: style.Off}),
					Badge(e.Item.Badge, style.Neutral),
					Quiet(e.Item.About),
				)
			},
		}),
		custom,
		sending.status(),
	)
})

// typed returns listeners that send typed text to a list's search while the list has the focus, so that the user can find a choice
// by typing its name without moving to the search field first. The arrow keys and Enter still go to the list.
func typed(query string, set func(string)) event.Listeners {
	return event.Listeners{Capture: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
		if ev.Target != nil {
			if role := ev.Target.Role(); role == "searchbox" || role == "textbox" {
				return
			}
		}
		next := query
		switch {
		case ev.Key == event.KeyBackspace && ev.Mod == 0 && query != "":
			runes := []rune(query)
			next = string(runes[:len(runes)-1])
		case ev.Key == event.KeySpace && ev.Mod == 0 && query != "":
			next += " "
		case ev.Key == event.KeyRune && ev.Mod&^event.ModShift == 0 && ev.Rune != ' ' && (ev.Rune != '/' || query != ""):
			// A slash before any other text goes to the search field, like in every list.
			if ev.Text != "" {
				next += ev.Text
			} else {
				next += string(ev.Rune)
			}
		default:
			return
		}
		ev.StopPropagation()
		ev.PreventDefault()
		set(next)
	}}}
}

// submit is the state of a dialog that submits something: whether the work is running, and the error if it failed.
type submit struct {
	busy    bool
	failed  string
	env     *Env
	setBusy func(bool)
	setFail func(string)
	shut    func()
}

// useSubmit returns the state for a dialog that closes with shut after its work succeeds.
func useSubmit(c *state.Ctx, shut func()) submit {
	busy, setBusy := state.UseState(c, false)
	failed, setFail := state.UseState(c, "")
	return submit{busy: busy, failed: failed, env: Use(c), setBusy: setBusy, setFail: setFail, shut: shut}
}

// run does the work in the background. The dialog closes if it succeeds, and shows the error if it fails.
func (s submit) run(work func(ctx context.Context) error) {
	if s.busy {
		return
	}
	s.setBusy(true)
	s.setFail("")
	go func() {
		err := work(s.env.life)
		s.setBusy(false)
		if err != nil {
			s.setFail(Said(err))
			return
		}
		s.shut()
	}()
}

// status shows the error, or a spinner while the work is running.
func (s submit) status() element.Node {
	switch {
	case s.busy:
		return component.Spinner(component.SpinnerProps{Props: component.Props{Label: T("Working")}})
	case s.failed != "":
		return Banner(style.Danger, s.failed)
	}
	return nil
}

// footer is the status and the buttons at the bottom of the dialog.
func (s submit) footer(yes string, tone style.Tone, send func()) element.Node {
	return component.Col(component.Props{Gap: 1},
		s.status(),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Props: component.Props{
				Label: T("Cancel"), Style: style.Style{Height: 1}, Listeners: listen(s.shut),
			}}),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: yes, Disabled: s.busy, Listeners: listen(send),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: tone}},
			}}),
		),
	)
}
