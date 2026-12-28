package chatapps

import (
	"context"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// local converts a server time to this computer's time zone. An unset time becomes the zero time.
func local(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when formats a time with its date. An unset time becomes an empty string.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(local(at))
}

// ago formats how long ago a time was. An unset time becomes an empty string.
func ago(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.Ago(local(at))
}

// count formats a number for a tab's badge. Zero becomes an empty string, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// yes returns "Yes" for true and an empty string for false.
func yes(is bool) string {
	if is {
		return kit.T("Yes")
	}
	return ""
}

// chatKind returns the label for a kind of chat.
func chatKind(kind string) string {
	switch kind {
	case "":
		return ""
	case "dm":
		return kit.T("Direct chat")
	case "group":
		return kit.T("Group")
	case "channel":
		return kit.T("Channel")
	}
	return kit.Humanize(kind)
}

// lengthOf parses a duration typed by the user, such as 30m, 2h or 1d.
func lengthOf(text string) (time.Duration, bool) {
	text = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(text)), " ", "")
	if days, ok := strings.CutSuffix(text, "d"); ok {
		n, err := strconv.ParseInt(days, 10, 16)
		return time.Duration(n) * 24 * time.Hour, err == nil && n > 0
	}
	d, err := time.ParseDuration(text)
	return d, err == nil && d > 0
}

// scroll stacks children in the remaining space, and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// joined joins the sentences that are not empty into one text.
func joined(sentences ...string) string {
	var all []string
	for _, s := range sentences {
		if s = strings.TrimSpace(s); s != "" {
			all = append(all, s)
		}
	}
	return strings.Join(all, " ")
}

// input is a text field. Enter calls submit unless it is nil.
func input(label, hint, place string, value state.Binding[string], submit func()) element.Node {
	field := component.TextField{
		Field:       component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value},
		Placeholder: place,
	}
	if submit != nil {
		field.OnSubmit = func(string) { submit() }
	}
	return component.Input(component.InputProps{TextField: field})
}

// withPick is a text field with a button beside it that opens a list of values to choose from.
func withPick(label, hint, button string, value state.Binding[string], pick func()) element.Node {
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value,
		}}}),
		// The button is on the same line as the text, below the label's line.
		component.Button(component.ButtonProps{Props: component.Props{
			Label: button, Tooltip: label, Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
			Listeners: kit.OnClick(pick),
		}}),
	)
}

// useKept returns a query that keeps its last answer for the same subject, of, while it fetches again. The view that shows the answer
// stays unchanged until the new answer arrives.
func useKept[M any](c *state.Ctx, q kit.Query[*M], of string) kit.Query[*M] {
	type kept struct {
		of    string
		value *M
	}
	last := state.UseRef(c, kept{})
	if q.Loaded {
		last.Current = kept{of, q.Value}
	} else if last.Current.value != nil && last.Current.of == of {
		q.Value, q.Loaded = last.Current.value, true
	}
	return q
}

// useFocus reports whether a table takes the focus when it mounts. Only the first table that a view shows does. Later tables leave the
// focus alone, so that the arrow keys keep moving between the tabs.
func useFocus(c *state.Ctx, first *state.RefObject[bool]) bool {
	return state.UseMemo(c, func() bool {
		if first == nil || !first.Current {
			return false
		}
		first.Current = false
		return true
	}, state.OnMount)
}

// work is the state of a request that a page sends to the server: whether it is running, and its error.
type work struct {
	busy    bool
	failed  string
	env     *kit.Env
	setBusy func(bool)
	setFail func(string)
}

// useWork returns the state for a page's request.
func useWork(c *state.Ctx) work {
	busy, setBusy := state.UseState(c, false)
	failed, setFail := state.UseState(c, "")
	return work{busy: busy, failed: failed, env: kit.Use(c), setBusy: setBusy, setFail: setFail}
}

// run sends the request in the background and keeps its error for status to show.
func (w work) run(do func(ctx context.Context) error) {
	if w.busy {
		return
	}
	w.setBusy(true)
	w.setFail("")
	go func() {
		err := do(w.env.Life())
		w.setBusy(false)
		w.setFail(kit.Said(err))
	}()
}

// status shows the error, or a spinner while the request is running.
func (w work) status() element.Node {
	switch {
	case w.busy:
		return component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Working")}})
	case w.failed != "":
		return kit.Banner(style.Danger, w.failed)
	}
	return nil
}
