package install

import (
	"strconv"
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

// local converts a server time to this computer's time zone. It returns the zero time if at is not set.
func local(at *timestamppb.Timestamp) time.Time {
	if at == nil || at.AsTime().Unix() <= 0 {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when formats a time with its date. It returns an empty string if at is not set.
func when(at *timestamppb.Timestamp) string {
	t := local(at)
	if t.IsZero() {
		return ""
	}
	return kit.When(t)
}

// ago describes how long ago a time was. It returns an empty string if at is not set.
func ago(at *timestamppb.Timestamp) string {
	t := local(at)
	if t.IsZero() {
		return ""
	}
	return kit.Ago(t)
}

// yes returns "Yes" if on is true, and an empty string otherwise.
func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return ""
}

// count formats a number for a tab's badge. It returns an empty string for 0, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// pid formats a process ID. It returns an empty string if n is not a valid ID.
func pid[N int32 | int64](n N) string {
	if n <= 0 {
		return ""
	}
	return plain(int64(n))
}

// banner returns a banner, or nil if said is empty.
func banner(tone style.Tone, said string) element.Node {
	if said == "" {
		return nil
	}
	return kit.Banner(tone, said)
}

// column stacks nodes in a column that fills the remaining space.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks nodes in a scrollable column that fills the remaining space.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// bullets returns a bulleted list with one line for each sentence, or nil if lines is empty.
func bullets(lines []string) element.Node {
	if len(lines) == 0 {
		return nil
	}
	return component.Text("- " + strings.Join(lines, "\n- "))
}

// section returns content under a heading, or nil if content is nil.
func section(title string, content element.Node) element.Node {
	if content == nil {
		return nil
	}
	return kit.Section(title, content)
}

// toastMost is the maximum length for a toast. Longer text shows in a dialog.
const toastMost = 160

// tell shows the server's answer to a change. A single short line shows in a toast, and anything longer shows in a dialog that stays
// open.
func tell(env *kit.Env, title string, lines ...string) {
	var said []string
	for _, line := range strings.Split(strings.Join(lines, "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			said = append(said, line)
		}
	}
	if len(said) == 0 || len(said) == 1 && len(said[0]) <= toastMost {
		env.Notify(style.Success, title, strings.Join(said, ""))
		return
	}
	env.Show(title, component.Text(strings.Join(said, "\n")))
}

// once runs fn when the component first shows. It does not run fn again when the component returns from below another page.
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

// lead focuses content, usually a table, when it first shows, so that the arrow keys and Enter work in it right away. If a tab has
// the focus, the focus stays there, so that the user can keep moving through the tabs with the keyboard.
var lead = component.New(func(c *state.Ctx, content element.Node) element.Node {
	program := state.Use(c, app.Current)
	inside := state.UseRef(c, element.FragmentHandle{})
	state.UseEffect(c, func() state.Cleanup {
		if program == nil {
			return nil
		}
		if on := program.Read(app.ActiveElement); on == nil || on.Role() != "tab" {
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, content)
})

// toolbar shows actions as buttons and registers their keys. The views use it instead of kit.BodyProps.Actions because its button rows
// wrap without empty lines between them.
var toolbar = component.New(func(c *state.Ctx, actions []kit.Action) element.Node {
	env := kit.Use(c)
	kit.UseActions(c, kit.T("This view"), actions...)
	buttons := make([]element.Node, 0, len(actions))
	for _, a := range actions {
		if a.Hidden {
			continue
		}
		look := style.Style{Height: 1, Surface: style.Surface{Material: style.Tint, Tone: a.Tone}}
		if a.Primary {
			look.Surface.Material = style.Solid
		}
		buttons = append(buttons, component.Button(component.ButtonProps{Props: component.Props{
			Label: a.Label, Tooltip: a.Key, Disabled: a.Disabled, Style: look, Listeners: kit.OnClick(func() { env.Run(a) }),
		}}).Key(a.Label))
	}
	return component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off}, buttons...)
})

// working shows a spinner with a label while a change is running. It returns nil if doing is empty.
func working(doing string) element.Node {
	if doing == "" {
		return nil
	}
	return component.Row(component.Props{FlexShrink: style.Off}, component.Spinner(component.SpinnerProps{Label: doing}))
}

// question is a yes or no question from a background task that waits for the answer.
type question struct {
	title string
	body  string
	yes   string
	tone  style.Tone
}

// asked shows a question and calls answer exactly once, with the user's choice or with false if the dialog is closed.
func asked(env *kit.Env, q question, answer func(yes bool)) {
	env.Dialog(kit.Dialog{Title: q.title, Tone: q.tone, Width: 72, Body: func(shut func()) element.Node {
		return questionBody(questionProps{question: q, shut: shut, answer: answer})
	}})
}

type questionProps struct {
	question
	shut   func()
	answer func(yes bool)
}

var questionBody = component.New(func(c *state.Ctx, props questionProps) element.Node {
	answered := state.UseRef(c, false)
	answer := func(yes bool) {
		if !answered.Current {
			answered.Current = true
			props.answer(yes)
		}
	}
	state.UseEffect(c, func() state.Cleanup { return func() { answer(false) } }, state.OnMount)
	return component.Confirm(component.ConfirmProps{
		Props: component.Props{Style: style.Style{
			Surface: style.Surface{Material: style.Plain, Tone: props.tone, Elevation: style.Flat},
		}},
		Yes: props.yes, No: kit.T("Cancel"),
		OnSubmit: func(yes bool) {
			answer(yes)
			props.shut()
		},
	}, component.Text(props.body))
})

// plain formats a number without separators, which is the usual format for process IDs.
func plain(n int64) string {
	return strconv.FormatInt(n, 10)
}
