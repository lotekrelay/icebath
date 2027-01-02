package views

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// secInputProps configures one labeled text field in a Security dialog.
type secInputProps struct {
	ID          string
	Label       string
	Hint        string
	Placeholder string
	Secret      bool
	Focus       bool
	Value       string
	Set         func(string)
	Submit      func()
}

// secSecretInput renders a masked secret input with a Show/Hide reveal toggle so users can verify pasted secrets.
var secSecretInput = component.New(func(c *state.Ctx, p secInputProps) element.Node {
	t := state.Use(c, app.Theme)
	reveal, setReveal := state.UseState(c, false)
	var mask rune
	if !reveal {
		mask = '•'
	}
	toggleLbl := "Show"
	if reveal {
		toggleLbl = "Hide"
	}
	return component.Col(component.Props{Key: p.ID, Width: style.Full, Gap: 0, FlexShrink: style.Off},
		kit.TextOrNil(p.Label, style.Style{FG: t.FGSecondary}),
		kit.TextOrNil(p.Hint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        p.ID,
							FlexGrow:  1,
							FlexBasis: style.Zero,
							MinWidth:  style.Zero,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: p.Focus,
						},
						Value: state.Bind(p.Value, p.Set),
					},
					Placeholder: p.Placeholder,
					OnSubmit: func(string) {
						if p.Submit != nil {
							p.Submit()
						}
					},
				},
				Mask: mask,
			}),
			kit.SecondaryBtn(p.ID+"-reveal", toggleLbl, style.ToneAuto, func() { setReveal(!reveal) }),
		),
	)
})

func secInput(t style.Theme, p secInputProps) element.Node {
	if p.Secret {
		return secSecretInput(p).Key(p.ID)
	}
	return component.Col(component.Props{Key: p.ID, Width: style.Full, Gap: 0, FlexShrink: style.Off},
		kit.TextOrNil(p.Label, style.Style{FG: t.FGSecondary}),
		kit.TextOrNil(p.Hint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        p.ID,
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: p.Focus,
					},
					Value: state.Bind(p.Value, p.Set),
				},
				Placeholder: p.Placeholder,
				OnSubmit: func(string) {
					if p.Submit != nil {
						p.Submit()
					}
				},
			},
		}),
	)
}

func secTextArea(t style.Theme, p secInputProps, maxRows int) element.Node {
	if maxRows <= 0 {
		maxRows = 4
	}
	return component.Col(component.Props{Key: p.ID, Width: style.Full, Gap: 0, FlexShrink: style.Off},
		kit.TextOrNil(p.Label, style.Style{FG: t.FGSecondary}),
		kit.TextOrNil(p.Hint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
		kit.AutoTextArea(kit.AutoTextAreaProps{
			ID:            p.ID,
			Value:         state.Bind(p.Value, p.Set),
			Placeholder:   p.Placeholder,
			MinRows:       1,
			MaxRows:       maxRows,
			SubmitOnEnter: p.Submit != nil,
			AutoFocus:     p.Focus,
			InModal:       true,
			OnSubmit: func(string) {
				if p.Submit != nil {
					p.Submit()
				}
			},
		}),
	)
}

func secSelect(t style.Theme, id, label, hint, value string, opts []component.Choice[string], set func(string)) element.Node {
	return component.Col(component.Props{Key: id, Width: style.Full, Gap: 0, FlexShrink: style.Off},
		kit.TextOrNil(label, style.Style{FG: t.FGSecondary}),
		kit.TextOrNil(hint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat},
				Value: state.Bind(value, set),
			},
			Choices:     component.Choices[string]{Options: opts},
			Placeholder: "Choose an option",
		}),
	)
}

func secErrorPanel(t style.Theme, msg string) element.Node {
	if msg == "" {
		return nil
	}
	return kit.TintPanel(t, style.Danger, 2, 0, component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
}
