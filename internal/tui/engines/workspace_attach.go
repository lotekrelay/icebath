package engines

import (
	"context"
	"strings"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// AttachDialogProps configures the attach file dialog. OnAttach stages the file for the next message.
type AttachDialogProps struct {
	Runtime  *rt.Runtime
	Folder   string
	OnAttach func(ctx context.Context, path, pages string) error
	OnClose  func()
}

// AttachDialog asks for a file on this computer, and for a page range when it is a PDF.
var AttachDialog = component.New(func(c *state.Ctx, p AttachDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	path, setPath := state.UseState(c, "")
	pages, setPages := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
				cancelRef.Current = nil
			}
		}
	}, state.OnMount)

	isPDF := strings.HasSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(path), `'"`)), ".pdf")
	attach := func() {
		if busy {
			return
		}
		if strings.TrimSpace(path) == "" {
			setErrText("File path is required.")
			return
		}
		setBusy(true)
		setErrText("")
		rng := ""
		if isPDF {
			rng = strings.TrimSpace(pages)
		}
		parentCtx := context.Background()
		if p.Runtime != nil {
			parentCtx = p.Runtime.Ctx()
		}
		bg, cancel := context.WithTimeout(parentCtx, 60*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			err := p.OnAttach(bg, path, rng)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			if p.OnClose != nil {
				p.OnClose()
			}
		}()
	}

	input := func(id, label, placeholder string, auto bool, value state.Binding[string]) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        id,
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: auto,
							Disabled:  busy,
						},
						Value: value,
					},
					Placeholder: placeholder,
					OnSubmit:    func(string) { attach() },
				},
			}),
		)
	}

	body := []element.Node{input("attach-path", "File path", p.Folder, true, state.Bind(path, setPath))}
	if isPDF {
		body = append(body, input("attach-pages", "Pages (optional)", "2-5", false, state.Bind(pages, setPages)))
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Attaching..."))
	}
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "attach-dialog",
		Title:    "Attach file",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("attach-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("attach-start", "Attach", style.Primary, attach),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
