package extensions

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"

	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// keyNamed returns the key with the given name.
func keyNamed(name string) *protocolv1.Key {
	return &protocolv1.Key{Name: name}
}

func TestBuiltInWidget(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, kit.WidgetView, "", wide)
	w.see("/weather")
	w.see("/ticker")
	w.see("/pet")
	w.print("widgets")
	w.to(kit.WidgetView, "icebath\nweather\n")
	w.see("weather")
	w.gone("Opening the widget")
	w.gone("Looking for the widget")
	w.print("weather")
	w.to(kit.WidgetView, "icebath\nnothing\n")
	w.see("does not have a widget")
}

// TestWidgetKeys opens an extension's widget, sends it keys, resizes it and lets it close itself.
func TestWidgetKeys(t *testing.T) {
	env := kittest.Start(t, Views()...)
	installDemo(t, env)
	w := open(t, env, kit.WidgetView, "demo\ncounter\nhello", wide)
	w.see("last=hello")
	w.print("opened")
	w.Press("x")
	w.see("last=x")
	w.see("Count 1")
	w.Press("tab")
	w.see("last=tab")
	w.Press("esc")
	w.see("last=esc")
	w.Press("ctrl+d")
	w.see("last=ctrl+d")
	w.Paste("some text")
	w.see("last=paste:some text")
	w.Resize(small)
	w.see("Count 5")
	w.print("after keys")
	w.Press("q")
	w.see("No page is open")

	// An argument that the widget does not accept shows its usage.
	w.to(kit.WidgetView, "demo\ncounter\nwrong")
	w.see("Usage: /counter [word]")

	// The program can close the widget regardless of the keys it accepts.
	w.to(kit.WidgetView, "")
	w.see("/counter")
	w.to(kit.WidgetView, "demo\ncounter\n")
	w.see("Count 0")
	w.Press("x")
	w.see("Count 1")
	w.to("tools", "")
	w.see("All tools")
	w.back()
	w.see("Count 0")
	w.Press("x")
	w.see("Count 1")
	w.Press("ctrl+w")
	w.see("No page is open")
}

// TestWidgetTicks shows a widget that changes on its own and contains a picture.
func TestWidgetTicks(t *testing.T) {
	env := kittest.Start(t, Views()...)
	installDemo(t, env)
	w := open(t, env, kit.WidgetView, "demo\nclock\n", small)
	w.see("it has ticked")
	w.print("ticked")
	red, rows := style.RGB(255, 0, 0), 0
	screen := w.Screen()
	for y := range screen.H {
		for x := range screen.W {
			if cell := screen.At(style.Point{X: x, Y: y}); cell.BG == red || cell.FG == red {
				rows++
				break
			}
		}
	}
	if rows < 10 {
		t.Errorf("the picture takes %d rows", rows)
	}
}

func TestKeyOf(t *testing.T) {
	for _, one := range []struct {
		pressed event.KeyEvent
		want    *protocolv1.Key
	}{
		{event.KeyEvent{Key: event.KeyRune, Rune: 'a'}, &protocolv1.Key{Name: "a", Text: "a"}},
		{event.KeyEvent{Key: event.KeyRune, Rune: 'a', ShiftedRune: 'A', Mod: event.ModShift},
			&protocolv1.Key{Name: "a", Text: "A", Shift: true}},
		{event.KeyEvent{Key: event.KeyRune, Rune: 'c', Mod: event.ModCtrl}, &protocolv1.Key{Name: "c", Ctrl: true}},
		{event.KeyEvent{Key: event.KeySpace}, &protocolv1.Key{Name: "space", Text: " "}},
		{event.KeyEvent{Key: event.KeyBackTab}, &protocolv1.Key{Name: "tab", Shift: true}},
		{event.KeyEvent{Key: event.KeyF12}, &protocolv1.Key{Name: "f12"}},
		{event.KeyEvent{Key: event.KeyRune, Rune: 'a', Mod: event.ModSuper}, nil},
		{event.KeyEvent{Key: event.KeyMenu}, nil},
	} {
		got := keyOf(&one.pressed)
		if (got == nil) != (one.want == nil) || got.String() != one.want.String() {
			t.Errorf("keyOf(%s) = %v, want %v", one.pressed.String(), got, one.want)
		}
	}
}

func TestFitted(t *testing.T) {
	room := style.Size{W: 40, H: 10}
	for picture, want := range map[style.Size]style.Size{
		{W: 100, H: 100}: {W: 20, H: 10},
		{W: 400, H: 100}: {W: 40, H: 5},
		{W: 1, H: 1000}:  {W: 1, H: 10},
	} {
		if got := fitted(picture, room); got != want {
			t.Errorf("fitted(%v) = %v, want %v", picture, got, want)
		}
	}
}

// TestIcon reads icons that contain a PNG file or a bitmap.
func TestIcon(t *testing.T) {
	icon := func(picture []byte) []byte {
		out := []byte{0, 0, 1, 0, 1, 0, 2, 2, 0, 0, 1, 0, 32, 0}
		out = binary.LittleEndian.AppendUint32(out, uint32(len(picture)))
		out = binary.LittleEndian.AppendUint32(out, 22)
		return append(out, picture...)
	}
	red := color.NRGBA{R: 255, A: 255}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, red)
	var file bytes.Buffer
	if err := png.Encode(&file, img); err != nil {
		t.Fatal(err)
	}
	// A bitmap's rows start at the bottom, and its pixels are blue, green, red and opacity.
	bitmap := binary.LittleEndian.AppendUint32(nil, 40)
	bitmap = binary.LittleEndian.AppendUint32(bitmap, 2)
	bitmap = binary.LittleEndian.AppendUint32(bitmap, 4)
	bitmap = append(bitmap, 1, 0, 32, 0)
	bitmap = append(bitmap, make([]byte, 24)...)
	bitmap = append(bitmap, make([]byte, 8)...)
	bitmap = append(bitmap, 0, 0, 255, 255, 0, 0, 0, 0)
	bitmap = append(bitmap, make([]byte, 8)...)
	for name, data := range map[string][]byte{"png": icon(file.Bytes()), "bitmap": icon(bitmap)} {
		at, kind, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || kind != "ico" || at.Width != 2 || at.Height != 2 {
			t.Errorf("%s: DecodeConfig = %v, %s, %v", name, at, kind, err)
			continue
		}
		got, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if c := color.NRGBAModel.Convert(got.At(0, 0)); c != red {
			t.Errorf("%s: the first pixel is %v", name, c)
		}
		if _, _, _, a := got.At(1, 1).RGBA(); a != 0 {
			t.Errorf("%s: the last pixel is not transparent", name)
		}
	}
	if _, _, err := image.Decode(bytes.NewReader(icon([]byte("short")))); err == nil {
		t.Error("a broken icon was read")
	}
}
