package settings

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// entry asks for one text in a dialog, which stays open with what was typed until the server takes it.
type entry struct {
	title  string
	about  string // What the text is for.
	label  string
	yes    string // The label of the button.
	start  string // What the field holds first.
	hint   string
	secret bool // The text shows as dots.
	long   bool // The text has several lines.
	blank  bool // An empty text is an answer.
	send   func(ctx context.Context, text string) error
	close  func()
}

var ask = component.New(func(c *state.Ctx, e entry) element.Node {
	width := style.Clamp(40, style.Full-6, 76)
	if e.long {
		width = style.Clamp(40, style.Full-6, 100)
	}
	var about element.Node
	if e.about != "" {
		about = component.Text(e.about, ui.Prose)
	}
	return ui.Dialog(component.DialogProps{Title: e.title, Width: width, Open: state.Bind(true, func(bool) { e.close() })},
		component.Form(component.FormProps[string]{Action: e.send, Field: component.Field[string]{Value: state.Default(e.start)},
			Render: func(text state.Binding[string]) element.Node {
				field := component.TextField{Field: component.Field[string]{Props: component.Props{Label: e.label, AutoFocus: true}, Value: text, Hint: e.hint, Required: !e.blank}}
				var input element.Node
				switch {
				case e.long:
					field.Hint = strings.TrimSpace(e.hint + " Ctrl+Enter saves, and Ctrl+G opens your editor.")
					input = component.TextArea(component.TextAreaProps{TextField: field, Rows: 9, MaxRows: 18, ExternalEditor: true})
				case e.secret:
					input = component.Input(component.InputProps{TextField: field, Mask: '•'})
				default:
					input = component.Input(component.InputProps{TextField: field})
				}
				return component.Col(component.Props{Gap: 1}, about, input,
					component.Row(component.Props{}, component.Button(component.ButtonProps{Label: e.yes, Submit: true})))
			}}))
})

// onDisk returns the path a person typed with ~ as the home folder.
func onDisk(path string) string {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}
