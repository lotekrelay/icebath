package extensions

import (
	"bytes"
	"image"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type drawnProps struct {
	view  *protocolv1.WidgetView
	size  style.Size // Room available to the widget
	label string     // Description to show when a picture cannot be shown
}

// drawn draws a widget view: a row for each line of text, and pictures in the remaining rows.
var drawn = component.New(func(c *state.Ctx, props drawnProps) element.Node {
	theme := state.Use(c, app.Theme)
	pictures := 0
	for _, l := range props.view.GetLines() {
		if len(l.GetPicture()) > 0 {
			pictures++
		}
	}
	rows := 0
	if pictures > 0 {
		rows = max(1, (props.size.H-(len(props.view.GetLines())-pictures))/pictures)
	}
	lines := make([]element.Node, len(props.view.GetLines()))
	for i, l := range props.view.GetLines() {
		key := strconv.Itoa(i)
		if data := l.GetPicture(); len(data) > 0 {
			lines[i] = picture(pictureProps{data: data, label: props.label,
				room: style.Size{W: props.size.W, H: rows}}).Key("picture" + key)
			continue
		}
		spans := make([]text.Span, 0, len(l.GetSpans())+1)
		for _, s := range l.GetSpans() {
			spans = append(spans, text.Span{Text: s.GetText(), Ink: inkOf(theme, s)})
		}
		if len(spans) == 0 {
			// An empty line takes up its row as well.
			spans = append(spans, text.Span{Text: " "})
		}
		lines[i] = component.RichText(component.Props{Key: "line" + key, TextWrap: style.WrapTruncate, FlexShrink: style.Off}, spans...)
	}
	return component.Col(component.Props{}, lines...)
})

// inkOf returns the style for a widget span: its role's color in the theme, and its emphasis.
func inkOf(theme style.Theme, s *protocolv1.Span) style.Ink {
	ink := style.Ink{FG: theme.FG}
	switch s.GetRole() {
	case protocolv1.Role_ROLE_PRIMARY:
		ink.FG = theme.Primary
	case protocolv1.Role_ROLE_ACCENT:
		ink.FG = theme.Secondary
	case protocolv1.Role_ROLE_MUTED:
		ink.FG = theme.FGSecondary
	case protocolv1.Role_ROLE_LABEL:
		ink.FG = theme.FGHighlight
	case protocolv1.Role_ROLE_OK:
		ink.FG = theme.Success
	case protocolv1.Role_ROLE_ERROR:
		ink.FG = theme.Danger
	case protocolv1.Role_ROLE_WARN:
		ink.FG = theme.Warning
	}
	if s.GetBold() {
		ink.Attrs |= style.Bold
	}
	if s.GetItalic() {
		ink.Attrs |= style.Italic
	}
	if s.GetUnderline() {
		ink.Underline = style.UnderlineSingle
	}
	return ink
}

type pictureProps struct {
	data  []byte
	label string
	room  style.Size // Maximum size in cells
}

// picture shows a widget's picture at the largest size that fits the room, without distorting it. It is drawn again only when the
// picture or the room has changed, because an animation sends the same pictures repeatedly.
var picture = component.MemoFunc(component.New(func(c *state.Ctx, props pictureProps) element.Node {
	look := style.Style{Height: style.Cells(props.room.H), FlexShrink: style.Off}
	if at, _, err := image.DecodeConfig(bytes.NewReader(props.data)); err == nil {
		fit := fitted(style.Size{W: at.Width, H: at.Height}, props.room)
		look.Width, look.Height = style.Cells(fit.W), style.Cells(fit.H)
	}
	return kit.Picture(props.data, props.label, look)
}), func(prev, next pictureProps) bool {
	return prev.room == next.room && prev.label == next.label && bytes.Equal(prev.data, next.data)
})

// fitted returns the largest size in cells for a picture, given its size in pixels, that fits the room and keeps the picture's
// shape. A cell is about twice as high as it is wide.
func fitted(picture, room style.Size) style.Size {
	if picture.W < 1 || picture.H < 1 {
		return room
	}
	fit := style.Size{W: 2 * room.H * picture.W / picture.H, H: room.H}
	if fit.W > room.W {
		fit = style.Size{W: room.W, H: room.W * picture.H / (2 * picture.W)}
	}
	return style.Size{W: max(fit.W, 1), H: max(fit.H, 1)}
}

// keyNames maps keys without a character to their names in the widget protocol.
var keyNames = map[event.Key]string{
	event.KeyEnter: icebath.KeyEnter, event.KeyTab: icebath.KeyTab, event.KeyBackTab: icebath.KeyTab,
	event.KeyBackspace: icebath.KeyBackspace,
	event.KeyEscape:    icebath.KeyEsc, event.KeySpace: icebath.KeySpace, event.KeyUp: icebath.KeyUp, event.KeyDown: icebath.KeyDown,
	event.KeyLeft: icebath.KeyLeft, event.KeyRight: icebath.KeyRight, event.KeyHome: icebath.KeyHome, event.KeyEnd: icebath.KeyEnd,
	event.KeyPageUp: icebath.KeyPageUp, event.KeyPageDown: icebath.KeyPageDown, event.KeyInsert: icebath.KeyInsert,
	event.KeyDelete: icebath.KeyDelete,
}

// keyOf converts a pressed key to the widget protocol, or returns nil if the protocol does not have that key.
func keyOf(ev *event.KeyEvent) *protocolv1.Key {
	if ev.Mod.Has(event.ModSuper) {
		return nil
	}
	key := &protocolv1.Key{Ctrl: ev.Mod.Has(event.ModCtrl), Alt: ev.Mod.Has(event.ModAlt),
		Shift: ev.Mod.Has(event.ModShift) || ev.Key == event.KeyBackTab}
	plain := !key.Ctrl && !key.Alt
	switch name, named := keyNames[ev.Key]; {
	case named:
		key.Name = name
		if ev.Key == event.KeySpace && plain {
			key.Text = " "
		}
	case ev.Key >= event.KeyF1 && ev.Key <= event.KeyF24:
		key.Name = icebath.FunctionKey(int(ev.Key-event.KeyF1) + 1)
	case ev.Key == event.KeyRune && ev.Rune != 0:
		typed := ev.Rune
		if key.Shift && ev.ShiftedRune != 0 {
			typed = ev.ShiftedRune
		}
		if unicode.IsUpper(typed) {
			key.Shift = true
		}
		key.Name = strings.ToLower(string(typed))
		if utf8.RuneCountInString(key.Name) != 1 {
			key.Name = string(typed)
		}
		if plain {
			key.Text = kit.Or(ev.Text, string(typed))
		}
	default:
		return nil
	}
	return key
}
