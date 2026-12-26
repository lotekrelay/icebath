package kit

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"
)

// FieldKind says how a form asks for one value.
type FieldKind uint8

const (
	// FieldText asks for one line of text
	FieldText FieldKind = iota
	// FieldSecret asks for one line of text and masks it
	FieldSecret
	// FieldLong asks for text of several lines
	FieldLong
	// FieldToggle asks for on or off, and its value is "true" or "false"
	FieldToggle
	// FieldChoice asks for one of the field's options
	FieldChoice
)

// Option is one choice a user picks.
type Option struct {
	// Value is what the choice stands for
	Value string
	// Title is the choice's name, About says what it means, and Badge is a short tag beside it
	Title, About, Badge string
	// Group heads the choices that belong together
	Group string
	// Off keeps the choice from being picked
	Off bool
}

// Field is one value a form asks for. Its texts are in the window's language already.
type Field struct {
	// Key is the field's key in the values the form submits
	Key string
	// Label says what the value is, Help explains it, and Hint shows in an empty text field
	Label, Help, Hint string
	// Kind says how the form asks for the value
	Kind FieldKind
	// Value is the field's value when the form opens
	Value string
	// Options are the choices a FieldChoice field offers
	Options []Option
	// Needed keeps the form from being sent while the field is empty
	Needed bool
}

// FormProps describe a form. Its texts are in the window's language already.
type FormProps struct {
	// Title says what the form makes or changes, and About explains it
	Title, About string
	// Fields are the values the form asks for, in order
	Fields []Field
	// Action labels the button that sends the form
	Action string
	// Submit takes the values by field key. When it fails, the form stays open and shows what went wrong
	Submit func(ctx context.Context, values map[string]string) error
	// Close closes the form
	Close func()
	// Back goes one step back in a form that is one of several steps. It gets a button, and esc goes back too
	Back func()
}

// Form asks the user for several values in a dialog, submits them, and shows what went wrong when that fails.
var Form = m.Component(func(c *m.Ctx, p FormProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := useMountContext(c)
	values, setValues := m.UseStateInit(c, func() map[string]string {
		first := make(map[string]string, len(p.Fields))
		for _, field := range p.Fields {
			first[field.Key] = field.Value
		}
		return first
	})
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	// lacking is the needed field's key when that field was empty at the last attempt to send. Its row shows the reason.
	lacking, setLacking := m.UseState(c, "")
	handle := m.UseApp(c)
	set := func(key, value string) {
		next := make(map[string]string, len(values))
		for k, v := range values {
			next[k] = v
		}
		next[key] = value
		setValues(next)
		setProblem("")
		setLacking("")
	}
	missing := ""
	for _, field := range p.Fields {
		if field.Needed && strings.TrimSpace(values[field.Key]) == "" && missing == "" {
			missing = field.Key
		}
	}
	send := func() {
		if busy {
			return
		}
		if missing != "" {
			// The empty field says what it needs and takes the keys, so the user types the value where it belongs.
			setLacking(missing)
			handle.SetFocus("form-" + missing)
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

	rows := make([]m.Node, 0, len(p.Fields)*3+2)
	if p.About != "" {
		rows = append(rows, m.Text(Clean(p.About), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	for n, field := range p.Fields {
		key, value := field.Key, values[field.Key]
		id := "form-" + key
		var control m.Node
		switch field.Kind {
		case FieldToggle:
			on := value == "true"
			control = m.Switch(m.SwitchProps{ID: id, AutoFocus: n == 0, Checked: &on, Label: field.Label, OnChange: func(next bool) {
				if next {
					set(key, "true")
				} else {
					set(key, "false")
				}
			}})
		case FieldChoice:
			choices := make([]m.Choice[string], 0, len(field.Options))
			for _, option := range field.Options {
				choices = append(choices, m.Choice[string]{Label: cmp.Or(option.Title, option.Value), Value: option.Value, Description: option.About,
					Badge: option.Badge, Group: option.Group, Disabled: option.Off})
			}
			control = m.Select(m.SelectProps[string]{ID: id, AutoFocus: n == 0, Options: choices, Value: &value, Compact: true,
				Filterable: len(choices) > 8, Placeholder: field.Hint, OnChange: func(next string) { set(key, next) }, Style: m.NewStyle().WPct(100)})
		case FieldLong:
			control = m.TextArea(m.TextAreaProps{ID: id, AutoFocus: n == 0, Value: &value, Placeholder: field.Hint, MinRows: 3, MaxRows: 10,
				SoftWrap: true, OnChange: func(next string) { set(key, next) }, Style: m.NewStyle().WPct(100)})
		default:
			control = m.Input(m.InputProps{ID: id, AutoFocus: n == 0, Value: &value, Placeholder: field.Hint, Password: field.Kind == FieldSecret,
				OnChange: func(next string) { set(key, next) }, OnSubmit: func(string) { send() }, Style: m.NewStyle().WPct(100)})
		}
		part := make([]m.Node, 0, 3)
		if field.Kind != FieldToggle {
			label := []m.Span{m.S(field.Label, m.NewStyle().FGColor(th.FG))}
			if field.Needed {
				// Required fields are labeled up front before submission.
				label = append(label, m.S("  "+w.T("required"), m.NewStyle().FGColor(Faint(th))))
			}
			part = append(part, m.RichText(m.Props{Style: Line()}, label...))
		}
		part = append(part, control)
		if key == lacking {
			part = append(part, m.Text(w.T("%s is required.", field.Label), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
		}
		if field.Help != "" {
			part = append(part, m.Text(Clean(field.Help), m.NewStyle().FGColor(Faint(th)).WrapMode(m.WrapWord)))
		}
		rows = append(rows, m.Col(m.Props{Key: key, Style: m.NewStyle().WPct(100)}, part...))
	}
	// Enter sends from a single-line field. Multi-line fields reserve Enter for newlines, so formSend submits from anywhere.
	long := false
	for _, field := range p.Fields {
		long = long || field.Kind == FieldLong
	}
	keys := func(ev *m.KeyEvent) {
		if ev.Matches(formSend) {
			ev.StopPropagation()
			ev.PreventDefault()
			send()
		}
	}
	footer := make([]m.Node, 0, 5)
	if long {
		footer = append(footer, m.Text(w.T("%s to submit", formSend), Line().FGColor(Faint(th))))
	}
	footer = append(footer, m.Spacer())
	leave := p.Close
	if p.Back != nil {
		footer = append(footer, m.Button(m.ButtonProps{ID: "form-back", Label: w.T("Back"), Variant: m.ButtonFlat, Compact: true, OnClick: p.Back}))
		leave = p.Back
	}
	footer = append(footer,
		m.Button(m.ButtonProps{ID: "form-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.Close}),
		m.Button(m.ButtonProps{ID: "form-yes", Label: p.Action, Variant: m.ButtonSolid, Compact: true, Loading: busy, OnClick: send}))
	// A failed submit shows its reason above the buttons so it stays visible while scrolling fields.
	var failed m.Node
	if problem != "" {
		failed = m.Text(Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	wide := DialogWidth(win.W, 76)
	title, heading := Headed(th, p.Title, wide)
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: wide, OnClose: leave, HideClose: true,
		Footer: m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, failed,
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, footer...)),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1), OnKeyDownCapture: keys}, heading,
		m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-14))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))))
})

// formSend is the key that sends a form from any of its fields.
const formSend = "ctrl+s"

// PickProps describe a picker. Its texts are in the window's language already.
type PickProps struct {
	// Title says what is picked
	Title string
	// Options are the choices, and Current the value of the one that holds now
	Options []Option
	Current string
	// Loading shows that the choices are still being read, and Problem says why reading them failed
	Loading bool
	Problem string
	// Custom lets the user pick what they typed when no choice matches it
	Custom bool
	// Find hears what the user typed, for a picker where the server does the search. Nil makes the picker narrow Options itself
	Find func(query string)
	// About is a quiet line over the choices that explains them
	About string
	// Submit takes the value picked. When it fails, the picker stays open and shows what went wrong
	Submit func(ctx context.Context, value string) error
	// Close closes the picker
	Close func()
}

// pickShown is how many choices a picker shows at once.
const pickShown = 14

// pickColumn is the maximum width of a picker's title column. pickFrame is the part of a row's width that text cannot use: the dialog's
// frame and padding, the mark and the gaps.
const (
	pickColumn = 28
	pickFrame  = 14
)

// Pick lets the user pick one of many choices in a dialog: they type to narrow the list, move with the arrow keys and pick with
// Enter.
var Pick = m.Component(func(c *m.Ctx, p PickProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := useMountContext(c)
	query, setQuery := m.UseState(c, "")
	at, setAt := m.UseState(c, -1)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")

	needle := strings.ToLower(strings.TrimSpace(query))
	shown := make([]Option, 0, len(p.Options)+1)
	for _, option := range p.Options {
		if needle == "" || p.Find != nil || matches(needle, option.Title+" "+option.Value+" "+option.About+" "+option.Group+" "+option.Badge) {
			shown = append(shown, option)
		}
	}
	if p.Custom && needle != "" {
		exact := false
		for _, option := range shown {
			exact = exact || strings.EqualFold(option.Value, strings.TrimSpace(query))
		}
		if !exact {
			shown = append(shown, Option{Value: strings.TrimSpace(query), Title: strings.TrimSpace(query), Badge: w.T("as typed")})
		}
	}
	choice := at
	if choice < 0 {
		choice = 0
		for n, option := range shown {
			if option.Value == p.Current {
				choice = n
			}
		}
	}
	choice = max(0, min(choice, len(shown)-1))
	pick := func(n int) {
		if busy || n < 0 || n >= len(shown) || shown[n].Off {
			return
		}
		value := shown[n].Value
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
	keys := func(ev *m.KeyEvent) {
		took := true
		switch {
		case ev.Key == m.KeyDown || ev.Matches("ctrl+n"):
			setAt(min(len(shown)-1, choice+1))
		case ev.Key == m.KeyUp || ev.Matches("ctrl+p"):
			setAt(max(0, choice-1))
		case ev.Key == m.KeyPageDown:
			setAt(min(len(shown)-1, choice+pickShown))
		case ev.Key == m.KeyPageUp:
			setAt(max(0, choice-pickShown))
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	type pickRow struct {
		heading string
		option  Option
		index   int
	}
	entries := make([]pickRow, 0, len(shown)+8)
	group := ""
	choiceRow := 0
	for n, option := range shown {
		if option.Group != group {
			group = option.Group
			if group != "" {
				entries = append(entries, pickRow{heading: group, index: -1})
			}
		}
		if n == choice {
			choiceRow = len(entries)
		}
		entries = append(entries, pickRow{option: option, index: n})
	}

	rows := make([]m.Node, 0, pickShown+2)
	first := max(0, min(choiceRow-pickShown/2, len(entries)-pickShown))
	end := min(len(entries), first+pickShown)
	// Titles share a column so descriptions beside them line up.
	wide := DialogWidth(win.W, 84)
	column, tags := 0, 0
	for _, option := range shown {
		column = max(column, m.StringWidth(cmp.Or(option.Title, option.Value)))
		tags = max(tags, m.StringWidth(option.Badge))
	}
	column = min(column, pickColumn, wide/2)
	// about is the row width left for an option description, and whole holds the full highlighted description when truncated.
	about, whole := wide-pickFrame-column-tags, ""
	for i := first; i < end; i++ {
		entry := entries[i]
		if entry.index < 0 {
			rows = append(rows, m.Text(entry.heading, Line().FGColor(Faint(th)).PadXY(1, 0)).Key("group:"+strconv.Itoa(i)+":"+entry.heading))
			continue
		}
		n, option := entry.index, entry.option
		style := m.NewStyle().WPct(100).H(1).Fixed().PadXY(1, 0).GapAll(2).CursorShape(m.MouseShapePointer)
		ink := th.FG
		if option.Off {
			ink = th.FGDisabled
		}
		if n == choice {
			style, ink = style.BGColor(th.FGHighlightBG), th.FGHighlight
		}
		mark := " "
		if option.Value == p.Current {
			mark = "●"
		}
		said := OneLine(option.About)
		if n == choice && m.StringWidth(said) > about {
			whole = Clean(option.About)
		}
		cells := []m.Node{
			m.Text(mark, m.NewStyle().W(1).Fixed().FGColor(th.Primary)),
			m.Text(cmp.Or(option.Title, option.Value), Line().FGColor(ink).Shrink(1).MinW(max(8, column))),
			m.Text(said, Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		}
		if option.Badge != "" {
			cells = append(cells, m.Text(option.Badge, Line().FGColor(th.FGSecondary)))
		}
		rows = append(rows, m.Row(m.Props{Key: "option:" + strconv.Itoa(n) + ":" + option.Value, Style: style, OnClick: func(*m.MouseEvent) { pick(n) }}, cells...))
	}
	switch {
	case p.Loading && len(shown) == 0:
		rows = append(rows, m.Box(m.Props{Style: m.NewStyle().PadXY(1, 0)}, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})))
	case p.Problem != "":
		rows = append(rows, m.Text(Clean(p.Problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord).PadXY(1, 0)))
	case len(shown) == 0:
		rows = append(rows, m.Text(w.T("No matches"), Line().FGColor(th.FGSecondary).PadXY(1, 0)))
	}
	if problem != "" {
		rows = append(rows, m.Text(Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord).PadXY(1, 0)))
	}
	var explained, described m.Node
	if p.About != "" {
		explained = m.Text(Clean(p.About), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord))
	}
	if whole != "" {
		described = m.Text(whole, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord).PadXY(1, 0))
	}
	title, heading := Headed(th, p.Title, wide)
	return m.Dialog(m.DialogProps{Open: true, Title: title, Width: wide, OnClose: p.Close, HideClose: true},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			heading,
			explained,
			m.Input(m.InputProps{ID: "pick-find", AutoFocus: true, Value: &query, Placeholder: w.T("Type to filter..."),
				OnChange: func(next string) {
					setQuery(next)
					setAt(-1)
					if p.Find != nil {
						p.Find(next)
					}
				},
				OnSubmit: func(string) { pick(choice) }, OnKeyDown: keys, Style: m.NewStyle().WPct(100)}),
			m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...),
			described,
		))
})

// matches reports whether text holds every word of needle, in any letter case.
func matches(needle, text string) bool {
	text = strings.ToLower(text)
	for _, word := range strings.Fields(needle) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}
