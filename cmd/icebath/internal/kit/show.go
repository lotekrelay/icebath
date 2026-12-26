package kit

import (
	"cmp"
	"context"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"
)

// ShowProps configure a dialog that shows something to read. Its title is in the window's language already.
type ShowProps struct {
	// Title says what is shown
	Title string
	// Prose is Markdown to show, and Text is plain text to show as written, such as a file or a command's output. One of them is set
	Prose, Text string
	// Failed draws the dialog as bad news
	Failed bool
	// Close closes the dialog
	Close func()
}

// Show draws something to read in a dialog that scrolls: what a command answered, the contents of a file, a report.
var Show = m.Component(func(c *m.Ctx, p ShowProps) m.Node {
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	role := m.RoleDefault
	if p.Failed {
		role = m.RoleDanger
	}
	var body m.Node
	if strings.TrimSpace(p.Prose) != "" {
		body = m.Markdown(m.MarkdownProps{Content: p.Prose, SoftWrapCode: true, Style: m.NewStyle().WPct(100)})
	} else {
		body = m.Text(Clean(p.Text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapChar))
	}
	wide := DialogWidth(win.W, 110)
	title, heading := Headed(th, p.Title, wide)
	return m.Dialog(m.DialogProps{Open: true, Title: title, Width: wide, Role: role, OnClose: p.Close},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, heading,
			m.ScrollView(m.ScrollViewProps{ID: "show", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-10))}, body)))
})

// ManyProps configure a picker that takes any number of choices. Its texts are in the window's language already.
type ManyProps struct {
	// Title says what is picked
	Title string
	// About explains it
	About string
	// Options are the choices, and Chosen the values picked at first
	Options []Option
	Chosen  []string
	// Loading says the choices are still being read, and Problem why reading them failed
	Loading bool
	Problem string
	// Action labels the button that takes the choices
	Action string
	// Submit takes the values picked. When it fails, the picker stays open and shows what went wrong
	Submit func(ctx context.Context, values []string) error
	// Close closes the picker
	Close func()
}

// Many lets the user pick any number of choices in a dialog: space marks a choice, Enter takes the marked choices.
var Many = m.Component(func(c *m.Ctx, p ManyProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := useMountContext(c)
	chosen, setChosen := m.UseState(c, slices.Clone(p.Chosen))
	dirty := m.UseRef(c, false)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	m.UseEffect(c, func() m.Cleanup {
		if !p.Loading && !dirty.Current {
			setChosen(slices.Clone(p.Chosen))
		}
		return nil
	}, p.Loading, len(p.Chosen))
	send := func(values []string) {
		if busy {
			return
		}
		ctx := mountCtx()
		setBusy(true)
		setProblem("")
		go func() {
			err := p.Submit(ctx, values)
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
	choices := make([]m.Choice[string], 0, len(p.Options))
	for _, option := range p.Options {
		choices = append(choices, m.Choice[string]{Label: cmp.Or(option.Title, option.Value), Value: option.Value, Description: option.About,
			Badge: option.Badge, Group: option.Group, Disabled: option.Off})
	}
	wide := DialogWidth(win.W, 80)
	title, heading := Headed(th, p.Title, wide)
	rows := make([]m.Node, 0, 4)
	if heading != nil {
		rows = append(rows, heading)
	}
	if p.About != "" {
		rows = append(rows, m.Text(Clean(p.About), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	switch {
	case p.Problem != "":
		rows = append(rows, m.Text(Clean(p.Problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case p.Loading && len(choices) == 0:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	case len(choices) == 0:
		rows = append(rows, m.Text(w.T("No options available"), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	default:
		rows = append(rows, m.MultiSelect(m.MultiSelectProps[string]{ID: "many-list", AutoFocus: true, Options: choices, Value: &chosen,
			Filterable: len(choices) > 8, Height: max(3, min(len(choices), win.H-16)),
			OnChange: func(next []string) { dirty.Current = true; setChosen(next) },
			OnSubmit: send,
			Style:    m.NewStyle().WPct(100)}))
	}
	if problem != "" {
		rows = append(rows, m.Text(Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: wide, OnClose: p.Close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "many-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.Close}),
			m.Button(m.ButtonProps{ID: "many-yes", Label: p.Action, Variant: m.ButtonSolid, Compact: true, Loading: busy,
				OnClick: func() { send(chosen) }}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})
