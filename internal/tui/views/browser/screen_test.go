package browser

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// put appends numbers and bytes in the protocol's byte order.
func put(out *bytes.Buffer, all ...any) {
	for _, v := range all {
		_ = binary.Write(out, binary.BigEndian, v)
	}
}

// rect appends a rectangle's header.
func rect(out *bytes.Buffer, x, y, w, h int, encoding int32) {
	put(out, uint16(x), uint16(y), uint16(w), uint16(h), encoding)
}

// serve simulates a desktop of 80 by 70 pixels. It accepts a handshake that the server's input gate allows, sends the next update for each
// request, and passes all other viewer messages to got.
func serve(t *testing.T, conn net.Conn, updates [][]byte, got chan<- []byte) {
	defer conn.Close()
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(conn, b); err != nil {
			return nil
		}
		return b
	}
	_, _ = io.WriteString(conn, "RFB 003.008\n")
	if v := read(12); string(v) != "RFB 003.008\n" {
		t.Errorf("the viewer says %q", v)
	}
	_, _ = conn.Write([]byte{2, 2, 1})
	if v := read(1); v == nil || v[0] != 1 {
		t.Errorf("the viewer chose %v", v)
	}
	_, _ = conn.Write([]byte{0, 0, 0, 0})
	read(1)
	var hello bytes.Buffer
	put(&hello, uint16(80), uint16(70), make([]byte, 16), uint32(4), []byte("test"))
	_, _ = conn.Write(hello.Bytes())
	for {
		kind := read(1)
		if kind == nil {
			return
		}
		switch kind[0] {
		case rfbSetPixelFormat:
			read(19)
		case rfbSetEncodings:
			head := read(3)
			read(4 * int(binary.BigEndian.Uint16(head[1:])))
		case rfbAskUpdate:
			read(9)
			if len(updates) > 0 {
				_, _ = conn.Write(updates[0])
				updates = updates[1:]
			}
		case rfbKey:
			got <- append(kind, read(7)...)
		case rfbPointer:
			got <- append(kind, read(5)...)
		default:
			t.Errorf("the viewer sent a message %d", kind[0])
			return
		}
	}
}

// recorded returns desktop messages in every encoding that the viewer requests.
func recorded() [][]byte {
	red, green, blue := []byte{255, 0, 0}, []byte{0, 255, 0}, []byte{0, 0, 255}
	// A bell and text for the clipboard come first. Then raw pixels make the top left 2 by 1 red and green.
	var first bytes.Buffer
	put(&first, uint8(rfbBell), uint8(rfbCutText), [3]byte{}, uint32(2), []byte("hi"))
	put(&first, uint8(rfbUpdate), uint8(0), uint16(2))
	rect(&first, 0, 0, 2, 1, rfbRaw)
	put(&first, red, uint8(0), green, uint8(0))
	rect(&first, 10, 10, 2, 1, rfbCopyRect)
	put(&first, uint16(0), uint16(0))

	// The rectangles share one compressed stream and use every kind of tile.
	var packed bytes.Buffer
	stream := zlib.NewWriter(&packed)
	part := func(tiles ...any) []byte {
		packed.Reset()
		var plain bytes.Buffer
		put(&plain, tiles...)
		_, _ = stream.Write(plain.Bytes())
		_ = stream.Flush()
		return bytes.Clone(packed.Bytes())
	}
	var second bytes.Buffer
	put(&second, uint8(rfbUpdate), uint8(0), uint16(5))
	add := func(x, y, w, h int, tiles ...any) {
		rect(&second, x, y, w, h, rfbZRLE)
		data := part(tiles...)
		put(&second, uint32(len(data)), data)
	}
	// 80 by 2 is two tiles: the first has a single color, and the second has runs without a palette.
	add(0, 20, 80, 2, uint8(1), blue, uint8(128), red, uint8(15), green, uint8(15))
	add(0, 30, 3, 2, uint8(2), red, blue, []byte{0b01000000, 0b10100000}) // A palette of two colors, a bit for each pixel
	add(0, 40, 3, 1, uint8(3), red, green, blue, []byte{0b00011000})      // A palette of three colors, two bits for each pixel
	add(0, 50, 5, 1, uint8(130), red, green, []byte{0, 0x81, 2, 0})       // Runs with a palette: red, three green, red
	add(0, 60, 2, 1, uint8(0), green, blue)                               // Uncompressed pixels
	return [][]byte{first.Bytes(), second.Bytes()}
}

func TestPictures(t *testing.T) {
	viewer, desktop := net.Pipe()
	defer viewer.Close()
	go serve(t, desktop, recorded(), make(chan []byte, 16))
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	frames := make(chan *frame, 4)
	go func() { _ = pictures(ctx, viewer, func(f *frame) { frames <- f }) }()
	next := func() *frame {
		select {
		case f := <-frames:
			return f
		case <-time.After(10 * time.Second):
			t.Fatal("no picture arrived")
			return nil
		}
	}
	black, red := color.NRGBA{A: 255}, color.NRGBA{R: 255, A: 255}
	green, blue := color.NRGBA{G: 255, A: 255}, color.NRGBA{B: 255, A: 255}
	check := func(f *frame, want map[image.Point]color.NRGBA) {
		t.Helper()
		for at, c := range want {
			if got := f.picture.NRGBAAt(at.X, at.Y); got != c {
				t.Errorf("%v is %v, not %v", at, got, c)
			}
		}
	}
	f := next()
	if f.name != "test" || f.picture.Rect != image.Rect(0, 0, 80, 70) {
		t.Fatalf("got %q %v", f.name, f.picture.Rect)
	}
	check(f, map[image.Point]color.NRGBA{{}: red, {X: 1}: green, {X: 2}: black, {X: 10, Y: 10}: red, {X: 11, Y: 10}: green})
	check(next(), map[image.Point]color.NRGBA{
		{}: red, {Y: 20}: blue, {X: 63, Y: 21}: blue, {X: 64, Y: 20}: red, {X: 79, Y: 20}: red, {X: 64, Y: 21}: green, {X: 79, Y: 21}: green,
		{X: 0, Y: 30}: red, {X: 1, Y: 30}: blue, {X: 2, Y: 30}: red, {X: 0, Y: 31}: blue, {X: 1, Y: 31}: red, {X: 2, Y: 31}: blue,
		{X: 0, Y: 40}: red, {X: 1, Y: 40}: green, {X: 2, Y: 40}: blue,
		{X: 0, Y: 50}: red, {X: 1, Y: 50}: green, {X: 3, Y: 50}: green, {X: 4, Y: 50}: red, {X: 0, Y: 60}: green, {X: 1, Y: 60}: blue,
	})
}

func TestPicturesRefuseNonsense(t *testing.T) {
	outside, unknown := &bytes.Buffer{}, &bytes.Buffer{}
	put(outside, uint8(rfbUpdate), uint8(0), uint16(1))
	rect(outside, 70, 60, 20, 20, rfbRaw)
	put(unknown, uint8(99))
	for name, update := range map[string][]byte{"a rectangle outside the picture": outside.Bytes(), "an unknown message": unknown.Bytes()} {
		viewer, desktop := net.Pipe()
		go serve(t, desktop, [][]byte{update}, make(chan []byte, 16))
		if err := pictures(context.Background(), viewer, func(*frame) { t.Errorf("%s made a picture", name) }); err == nil {
			t.Errorf("%s did not return an error", name)
		}
		viewer.Close()
	}
}

func TestCopyOverlaps(t *testing.T) {
	r := &rfbClient{}
	if err := r.resize(1, 4); err != nil {
		t.Fatal(err)
	}
	for y := range 4 {
		r.screen.Pix[4*y] = uint8(y + 1)
	}
	var in bytes.Buffer
	put(&in, uint16(0), uint16(0))
	session := &rfbClient{screen: r.screen}
	session.in = readerOf(in.Bytes())
	if err := session.copied(image.Rect(0, 1, 1, 4)); err != nil {
		t.Fatal(err)
	}
	for y, want := range []uint8{1, 1, 2, 3} {
		if got := r.screen.Pix[4*y]; got != want {
			t.Errorf("row %d is %d, not %d", y, got, want)
		}
	}
}

func TestChords(t *testing.T) {
	for _, test := range []struct {
		name string
		ev   event.KeyEvent
		held []uint32
		keys []uint32
	}{
		{"a", event.KeyEvent{Key: event.KeyRune, Rune: 'a', Text: "a"}, nil, []uint32{'a'}},
		{"A", event.KeyEvent{Key: event.KeyRune, Rune: 'a', Mod: event.ModShift}, nil, []uint32{'A'}},
		{"ctrl+c", event.KeyEvent{Key: event.KeyRune, Rune: 'c', Mod: event.ModCtrl}, []uint32{symCtrl}, []uint32{'c'}},
		{"ctrl+shift+t", event.KeyEvent{Key: event.KeyRune, Rune: 't', Mod: event.ModCtrl | event.ModShift}, []uint32{symCtrl, symShift}, []uint32{'T'}},
		{"shift+tab", event.KeyEvent{Key: event.KeyBackTab}, []uint32{symShift}, []uint32{0xff09}},
		{"f5", event.KeyEvent{Key: event.KeyF5}, nil, []uint32{0xffc2}},
		{"a Greek letter", event.KeyEvent{Key: event.KeyRune, Rune: 'λ', Text: "λ"}, nil, []uint32{0x010003bb}},
	} {
		k, ok := chordOf(&test.ev)
		if !ok || !slices.Equal(k.held, test.held) || !slices.Equal(k.keys, test.keys) {
			t.Errorf("%s: got %x %x", test.name, k.held, k.keys)
		}
	}
	for text, want := range map[string]int{"ctrl+alt+delete": 6, "alt+f4": 4, "super": 2, "ctrl++": 4, "x": 2} {
		k, ok := chordNamed(text)
		if got := len(k.messages()) / 8; !ok || got != want {
			t.Errorf("%s: got %d messages, want %d", text, got, want)
		}
	}
	for _, text := range []string{"", "nothing", "hyper+a", "f99"} {
		if k, ok := chordNamed(text); ok {
			t.Errorf("%q is %x", text, k)
		}
	}
	if got := len(typed("a\r\nb\x1b")) / 8; got != 6 {
		t.Errorf("the text takes %d messages", got)
	}
}

func TestPixels(t *testing.T) {
	whole, size := image.Rect(0, 0, 1000, 500), style.Size{W: 100, H: 25}
	if got := pixel(style.Point{}, size, whole); got != image.Pt(5, 10) {
		t.Errorf("the first cell is %v", got)
	}
	if got := pixel(style.Point{X: 99, Y: 24}, size, whole); got != image.Pt(995, 490) {
		t.Errorf("the last cell is %v", got)
	}
	part := visible(whole, 2, image.Pt(1000, 0))
	if part != image.Rect(500, 0, 1000, 250) {
		t.Errorf("the part is %v", part)
	}
	if to, moved := panned(whole, part, style.Point{X: 0, Y: 10}, size); !moved || to != image.Pt(688, 125) {
		t.Errorf("the picture moved: %v, to %v", moved, to)
	}
	if _, moved := panned(whole, whole, style.Point{}, size); moved {
		t.Error("a whole picture moved")
	}
}

func TestDesktop(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "desktop", "")
	w.see("In control")
	w.see("The agent")
	w.print()
	w.Press("r")
	w.tab("Live view")
	w.see("The desktop is not running")
	w.print()
}

// attached returns the Env for a client that reaches a new server through the control channel in its settings folder, the same way the
// program reaches a server that is already running.
func attached(t *testing.T) *kit.Env {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	dir := t.TempDir()
	srv, err := icebath.Start(ctx, icebath.ServerOptions{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Stop() })
	client, err := icebath.Local(ctx, dir, icebath.ClientOptions{Label: icebath.Label{Name: "icebath", Kind: icebath.KindTUI}, Answers: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return kit.NewEnv(ctx, client, t.TempDir(), Views())
}

// TestLive starts a real desktop, watches it, takes control, types and clicks on it, and stops it. It needs a computer with everything that
// the desktop needs.
func TestLive(t *testing.T) {
	env := attached(t)
	client := botdesktopv1connect.NewDesktopServiceClient(env.Conn())
	ctx := context.Background()
	now, err := client.Status(ctx, &botdesktopv1.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !can(now, "start") || now.GetBlocker() != "" {
		t.Skip("The desktop cannot run on this computer: " + now.GetState())
	}
	t.Cleanup(func() { _, _ = client.Stop(ctx, &botdesktopv1.StopRequest{Force: true}) })
	w := open(t, env, "desktop", "")
	w.see("Start the desktop")
	w.Press("s")
	w.see("Running. The agent is in control.")
	w.Advance(20 * time.Second)
	w.Press("p")
	w.see("Screenshot")
	w.print()

	w.Press("o")
	w.see("Valid for")
	w.print()
	w.press("Close")
	w.gone("Valid for")

	w.Press("t")
	w.see("The agent waits until")
	w.Type("To try it")
	w.press("Take control")
	desktop := func() bool { return len(w.Find(utility.Query{ID: "agent-desktop", State: style.Focused})) > 0 }
	w.wait("the picture to have the focus", desktop)
	w.see("Ctrl+]")
	w.print()
	// The desktop is black until its wallpaper loads.
	w.wait("a picture in colors", func() bool {
		colors := map[style.Color]bool{}
		at := w.Get(utility.Query{ID: "agent-desktop"}).Layout().Bounds
		for y := at.Y; y < at.Y+at.H; y++ {
			for x := at.X; x < at.X+at.W; x++ {
				colors[w.Screen().At(style.Point{X: x, Y: y}).BG] = true
			}
		}
		return len(colors) > 20
	})
	w.print()
	w.Type("hello?")
	w.Press("esc")
	host := w.Get(utility.Query{ID: "agent-desktop"})
	w.Click(host)
	w.Wheel(host.Layout().Bounds.Point, style.Point{Y: 3})
	w.Paste("some text")
	w.see("Ctrl+]")

	w.Press("ctrl+]")
	w.see("Click the picture")
	w.Press("c")
	w.see("Close the window")
	w.Type("alt+f4")
	w.Press("enter")
	w.gone("Close the window")
	w.Advance(20 * time.Second)
	if desktop() {
		// The picture gets the focus again once the list closes.
		w.Press("ctrl+]")
		w.see("Click the picture")
	}
	w.Press("+")
	w.see("Zoom out")
	w.print()

	// Leaving the live view gives control back.
	w.tab("State")
	w.see("Running. The agent is in control.")
	w.Press("x")
	w.see("Stop the desktop?")
	w.Press("y")
	w.see("Stopped.")
}

// readerOf returns a reader over b with the type that the client uses.
func readerOf(b []byte) *bufio.Reader {
	return bufio.NewReader(bytes.NewReader(b))
}
