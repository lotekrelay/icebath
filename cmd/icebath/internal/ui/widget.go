package ui

import (
	"fmt"
	"strings"
	"unicode"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	protocolv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/protocol/v1"
	"github.com/lotekrelay/icebath/v2/pkg/pictures"
)

// The size, in character cells, the window shows a widget at beside the conversation.
const (
	widgetCols = 32
	widgetRows = 12
)

// pictureLimit is the largest picture of a widget the window decodes.
const pictureLimit = 32 << 20

// widgetInk returns the window's color for a role that a widget gives its text.
func widgetInk(th m.Theme, role protocolv1.Role) m.Color {
	switch role {
	case protocolv1.Role_ROLE_PRIMARY, protocolv1.Role_ROLE_ACCENT:
		return th.Primary
	case protocolv1.Role_ROLE_MUTED:
		return th.FGSecondary
	case protocolv1.Role_ROLE_LABEL:
		return th.FGHighlight
	case protocolv1.Role_ROLE_OK:
		return th.Success
	case protocolv1.Role_ROLE_ERROR:
		return th.Error
	case protocolv1.Role_ROLE_WARN:
		return th.Warning
	}
	return th.FG
}

// widgetProps are the inputs for drawing a widget's body.
type widgetProps struct {
	shown core.Widget
	cols  int
}

// widgetBody draws what a widget rendered last: its lines of text in the colors their roles ask for, and its pictures.
var widgetBody = m.Component(func(c *m.Ctx, p widgetProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	view := p.shown.View
	// Pictures are decoded once for each view the widget renders.
	frames := m.UseMemo(c, func() map[int]*m.Framebuffer {
		decoded := map[int]*m.Framebuffer{}
		for n, line := range view.GetLines() {
			if len(line.GetPicture()) == 0 {
				continue
			}
			if picture, _, err := pictures.Read(line.GetPicture(), pictureLimit); err == nil {
				decoded[n] = m.FramebufferFromImage(picture)
			}
		}
		return decoded
	}, view)
	switch {
	case p.shown.Problem != "":
		return m.Text(p.shown.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case view == nil:
		return m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Opening")})
	}
	rows := make([]m.Node, 0, len(view.GetLines()))
	for n, line := range view.GetLines() {
		if frame := frames[n]; frame != nil {
			high := max(1, min(p.cols/2, frame.Height*p.cols/max(1, frame.Width)/2))
			rows = append(rows, m.ImageView(m.ImageViewProps{Framebuffer: frame, Fit: m.FitContain,
				Style: m.NewStyle().W(p.cols).H(high)}).Key(fmt.Sprint("picture", n)))
			continue
		}
		spans := make([]m.Span, 0, len(line.GetSpans()))
		for _, span := range line.GetSpans() {
			style := m.NewStyle().FGColor(widgetInk(th, span.GetRole()))
			if span.GetBold() {
				style = style.Bold()
			}
			if span.GetItalic() {
				style = style.Italic()
			}
			if span.GetUnderline() {
				style = style.Underline()
			}
			spans = append(spans, m.S(kit.Clean(span.GetText()), style))
		}
		if len(spans) == 0 {
			spans = []m.Span{m.S(" ")}
		}
		rows = append(rows, m.RichText(m.Props{Key: fmt.Sprint(n), Style: kit.Line().WPct(100)}, spans...))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
})

// widgetID converts a core widget key into a Matrix-safe element identifier without null bytes.
func widgetID(key string) string {
	return strings.ReplaceAll(key, "\x00", ":")
}

// widgetTitle returns what a widget is called.
func widgetTitle(shown core.Widget) string {
	for _, name := range []string{shown.Listed.GetSpec().GetId(), shown.Listed.GetKey()} {
		if strings.TrimSpace(name) != "" {
			return kit.OneLine(name)
		}
	}
	return ""
}

// ambientProps are the inputs for drawing a widget beside the conversation.
type ambientProps struct {
	app   *core.App
	shown core.Widget
	cols  int
}

// ambient draws a widget that shows beside the conversation while the user works: its name, a way to close it, and what it renders.
var ambient = m.Component(func(c *m.Ctx, p ambientProps) m.Node {
	th := m.UseTheme(c)
	key := p.shown.Key
	m.UseEffect(c, func() m.Cleanup {
		p.app.ResizeWidget(key, p.cols, widgetRows)
		return nil
	}, key, p.cols, p.shown.View != nil)
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
			m.Text(widgetTitle(p.shown), kit.Line().FGColor(kit.Faint(th)).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "widget-close-" + widgetID(key), Label: "×", Variant: m.ButtonText, Compact: true,
				OnClick: func() { p.app.CloseWidget(key) }}),
		),
		widgetBody(widgetProps{shown: p.shown, cols: p.cols}),
	)
})

// modalProps are the inputs for drawing a widget that takes every key.
type modalProps struct {
	app   *core.App
	shown core.Widget
}

// modal draws a widget that takes every key until it closes, in a dialog over the window. Ctrl+C always closes it, so a widget can
// never keep the window.
var modal = m.Component(func(c *m.Ctx, p modalProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	key := p.shown.Key
	cols, rows := max(20, min(96, win.W-12)), max(4, min(30, win.H-10))
	m.UseEffect(c, func() m.Cleanup {
		p.app.ResizeWidget(key, cols, rows)
		return nil
	}, key, cols, rows, p.shown.View != nil)
	shut := func() { p.app.CloseWidget(key) }
	keys := func(ev *m.KeyEvent) {
		ev.StopPropagation()
		ev.PreventDefault()
		if ev.Matches("ctrl+c") {
			shut()
			return
		}
		if pressed := widgetKey(ev); pressed != nil {
			p.app.PressWidget(key, pressed)
		}
	}
	return m.Dialog(m.DialogProps{Open: true, Title: widgetTitle(p.shown), Width: cols + 6, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyEnd)},
			kit.Hints(th, kit.Hint{Key: "ctrl+c", Does: w.T("close"), Run: shut}))},
		m.Box(m.Props{ID: "widget-" + widgetID(key), Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MinH(rows), OnKeyDownCapture: keys,
			OnPaste: func(ev *m.PasteEvent) {
				ev.StopPropagation()
				ev.PreventDefault()
				p.app.PressWidget(key, &protocolv1.Key{Text: ev.Text, Paste: true})
			}},
			widgetBody(widgetProps{shown: p.shown, cols: cols})))
})

// widgetNames are the names a widget uses for keys that type nothing.
var widgetNames = map[m.Key]string{
	m.KeyEscape: "esc", m.KeyEnter: "enter", m.KeyTab: "tab", m.KeyBackTab: "tab", m.KeyBackspace: "backspace", m.KeyDelete: "delete",
	m.KeyInsert: "insert", m.KeySpace: "space", m.KeyUp: "up", m.KeyDown: "down", m.KeyLeft: "left", m.KeyRight: "right",
	m.KeyHome: "home", m.KeyEnd: "end", m.KeyPageUp: "pgup", m.KeyPageDown: "pgdn",
}

// widgetKey converts a key the user pressed into the form a widget takes. It returns nil when widgets have no name for the key.
func widgetKey(ev *m.KeyEvent) *protocolv1.Key {
	pressed := &protocolv1.Key{Ctrl: ev.Mod&m.ModCtrl != 0, Alt: ev.Mod&m.ModAlt != 0, Shift: ev.Mod&m.ModShift != 0 || ev.Key == m.KeyBackTab}
	switch {
	case ev.Key == m.KeyRune && ev.Rune != 0:
		pressed.Name = string(unicode.ToLower(ev.Rune))
		if !pressed.GetCtrl() && !pressed.GetAlt() {
			pressed.Text = string(ev.Rune)
		}
	case ev.Key >= m.KeyF1 && ev.Key <= m.KeyF24:
		pressed.Name = fmt.Sprintf("f%d", int(ev.Key-m.KeyF1)+1)
	default:
		name, known := widgetNames[ev.Key]
		if !known {
			return nil
		}
		pressed.Name = name
		if ev.Key == m.KeySpace && !pressed.GetCtrl() && !pressed.GetAlt() {
			pressed.Text = " "
		}
	}
	return pressed
}
