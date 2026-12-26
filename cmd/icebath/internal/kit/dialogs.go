package kit

import (
	"context"

	m "github.com/lotekrelay/matrix"
)

// ConfirmProps describe a confirmation. Its texts are in the window's language already.
type ConfirmProps struct {
	// Title asks the question
	Title string
	// Detail says what the action affects, and About says what the action does
	Detail, About string
	// Action labels the button that goes ahead
	Action string
	// Danger marks an action that destroys something
	Danger bool
	// Run does the action. When it fails, the dialog stays open and shows what went wrong
	Run func(ctx context.Context) error
	// Close closes the dialog
	Close func()
}

// DialogWidth returns the dialog width capped at maxWidth and fitted inside windowWidth.
func DialogWidth(windowWidth, maxWidth int) int {
	return min(maxWidth, max(40, windowWidth-8))
}

// useMountContext returns a getter for a context canceled when the component unmounts.
func useMountContext(c *m.Ctx) func() context.Context {
	app := UseApp(c)
	ref := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		ref.Current = ctx
		return cancel
	}, m.OnMount)
	return func() context.Context {
		if ref.Current != nil {
			return ref.Current
		}
		return app.Context()
	}
}

// Confirm asks the user whether to go ahead with an action, runs it, and shows what went wrong when it fails.
var Confirm = m.Component(func(c *m.Ctx, p ConfirmProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := useMountContext(c)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	run := func() {
		if busy {
			return
		}
		ctx := mountCtx()
		setBusy(true)
		setProblem("")
		go func() {
			err := p.Run(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.Close()
		}()
	}
	role := m.RolePrimary
	if p.Danger {
		role = m.RoleDanger
	}
	wide := DialogWidth(win.W, 60)
	title, heading := Headed(th, p.Title, wide)
	rows := make([]m.Node, 0, 5)
	if heading != nil {
		rows = append(rows, heading)
	}
	if p.Detail != "" {
		rows = append(rows, m.Text(Clean(p.Detail), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord)))
	}
	if p.About != "" {
		rows = append(rows, m.Text(Clean(p.About), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	if problem != "" {
		rows = append(rows, m.Text(Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: wide, Role: role, OnClose: p.Close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "confirm-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, AutoFocus: p.Danger, OnClick: p.Close}),
			m.Button(m.ButtonProps{ID: "confirm-yes", Label: p.Action, Variant: m.ButtonSolid, Role: role, Compact: true, AutoFocus: !p.Danger,
				Loading: busy, OnClick: run}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// PromptProps describe a prompt for one line of text. Its texts are in the window's language already.
type PromptProps struct {
	// Title says what is asked for
	Title string
	// About explains it, and Hint shows in the empty field
	About, Hint string
	// Value is the field's starting text
	Value string
	// Secret masks what the user types
	Secret bool
	// Action labels the button that goes ahead
	Action string
	// Submit takes what the user typed. When it fails, the dialog stays open and shows what went wrong
	Submit func(ctx context.Context, value string) error
	// Close closes the dialog
	Close func()
}

// Prompt asks the user for one line of text, passes it to Submit, and shows what went wrong when that fails.
var Prompt = m.Component(func(c *m.Ctx, p PromptProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := useMountContext(c)
	value, setValue := m.UseState(c, p.Value)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	run := func() {
		if busy {
			return
		}
		ctx := mountCtx()
		setBusy(true)
		setProblem("")
		go func() {
			err := p.Submit(ctx, value)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.Close()
		}()
	}
	wide := DialogWidth(win.W, 64)
	title, heading := Headed(th, p.Title, wide)
	rows := make([]m.Node, 0, 4)
	if heading != nil {
		rows = append(rows, heading)
	}
	if p.About != "" {
		rows = append(rows, m.Text(Clean(p.About), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	rows = append(rows, m.Input(m.InputProps{ID: "prompt-field", AutoFocus: true, Value: &value, Placeholder: p.Hint, Password: p.Secret,
		OnChange: func(next string) { setValue(next); setProblem("") }, OnSubmit: func(string) { run() },
		Style: m.NewStyle().WPct(100)}))
	if problem != "" {
		rows = append(rows, m.Text(Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: wide, OnClose: p.Close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "prompt-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.Close}),
			m.Button(m.ButtonProps{ID: "prompt-yes", Label: p.Action, Variant: m.ButtonSolid, Compact: true, Loading: busy, OnClick: run}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// Headed places title in the dialog header when it fits, or returns a wrapping heading node for the body.
func Headed(th m.Theme, title string, width int) (string, m.Node) {
	title = Clean(title)
	if m.StringWidth(title) <= width-8 {
		return title, nil
	}
	return "", m.Text(title, m.NewStyle().Bold().FGColor(th.FGHighlight).WrapMode(m.WrapWord))
}
