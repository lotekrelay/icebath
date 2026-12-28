package browser

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"io"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// RFB protocol constants (RFC 6143).
const (
	rfbVersion = "RFB 003.008\n"

	rfbNoSecurity = 1 // Security type without authentication, which the agent desktop uses

	// Viewer messages.
	rfbSetPixelFormat = 0
	rfbSetEncodings   = 2
	rfbAskUpdate      = 3
	rfbKey            = 4
	rfbPointer        = 5

	// Desktop messages.
	rfbUpdate     = 0
	rfbColorMap   = 1
	rfbBell       = 2
	rfbCutText    = 3
	rfbMostText   = 1 << 20
	rfbMostPixels = 1 << 26

	// Rectangle encodings.
	rfbRaw         = 0
	rfbCopyRect    = 1
	rfbZRLE        = 16
	rfbDesktopSize = -223

	// Side length of a ZRLE tile.
	rfbTile = 64
)

// rfbClient is the viewer's side of an RFB session. It does the handshake and keeps the desktop picture up to date. Only one goroutine may
// use it at a time.
type rfbClient struct {
	in     *bufio.Reader
	out    io.Writer
	screen *image.NRGBA
	name   string // The desktop's own name
	// The ZRLE rectangles in a session share one compressed stream. packed has the bytes that arrived but are not read yet. They can
	// be the end of a rectangle without any more pixels.
	packed   bytes.Buffer
	unpacked *bufio.Reader
}

// openRFB does the handshake over a connection and requests the whole picture.
func openRFB(conn io.ReadWriter) (*rfbClient, error) {
	r := &rfbClient{in: bufio.NewReaderSize(conn, 1<<16), out: conn}
	version := make([]byte, len(rfbVersion))
	if _, err := io.ReadFull(r.in, version); err != nil {
		return nil, err
	}
	if string(version[:4]) != rfbVersion[:4] {
		return nil, errors.New(kit.T("The desktop's server does not speak RFB."))
	}
	if _, err := io.WriteString(r.out, rfbVersion); err != nil {
		return nil, err
	}
	if err := r.agree(); err != nil {
		return nil, err
	}
	// The desktop is shared with its other viewers.
	if _, err := r.out.Write([]byte{1}); err != nil {
		return nil, err
	}
	var hello struct {
		W, H   uint16
		Format [16]byte
		Name   uint32
	}
	if err := binary.Read(r.in, binary.BigEndian, &hello); err != nil {
		return nil, err
	}
	name, err := r.text(hello.Name)
	if err != nil {
		return nil, err
	}
	r.name = name
	if err := r.resize(int(hello.W), int(hello.H)); err != nil {
		return nil, err
	}
	// Each pixel takes four bytes, in the same order as in an image.NRGBA.
	format := []byte{rfbSetPixelFormat, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 0, 8, 16, 0, 0, 0}
	encodings := []int32{rfbZRLE, rfbCopyRect, rfbRaw, rfbDesktopSize}
	list := []byte{rfbSetEncodings, 0, 0, byte(len(encodings))}
	for _, e := range encodings {
		list = binary.BigEndian.AppendUint32(list, uint32(e))
	}
	if _, err := r.out.Write(append(format, list...)); err != nil {
		return nil, err
	}
	return r, r.ask(false)
}

// agree chooses the security type without authentication, and reads whether the desktop accepts the viewer.
func (r *rfbClient) agree() error {
	count, err := r.in.ReadByte()
	if err != nil {
		return err
	}
	if count == 0 {
		return r.refused()
	}
	types := make([]byte, count)
	if _, err := io.ReadFull(r.in, types); err != nil {
		return err
	}
	open := false
	for _, t := range types {
		open = open || t == rfbNoSecurity
	}
	if !open {
		return errors.New(kit.T("The desktop asks for a password, which the agent desktop never does."))
	}
	if _, err := r.out.Write([]byte{rfbNoSecurity}); err != nil {
		return err
	}
	var result uint32
	if err := binary.Read(r.in, binary.BigEndian, &result); err != nil {
		return err
	}
	if result != 0 {
		return r.refused()
	}
	return nil
}

// refused reads the desktop's reason for refusing the viewer.
func (r *rfbClient) refused() error {
	var size uint32
	if err := binary.Read(r.in, binary.BigEndian, &size); err != nil {
		return err
	}
	why, err := r.text(size)
	if err != nil {
		return err
	}
	return errors.New(kit.T("The desktop refuses the viewer: %s.", why))
}

// text reads a text with the given size from the desktop.
func (r *rfbClient) text(size uint32) (string, error) {
	if size > rfbMostText {
		return "", malformed()
	}
	text := make([]byte, size)
	_, err := io.ReadFull(r.in, text)
	return string(text), err
}

// resize changes the picture's size and clears it.
func (r *rfbClient) resize(w, h int) error {
	if w <= 0 || h <= 0 || w*h > rfbMostPixels {
		return malformed()
	}
	r.screen = image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 3; i < len(r.screen.Pix); i += 4 {
		r.screen.Pix[i] = 255
	}
	return nil
}

// ask requests the changes in the picture, or the whole picture.
func (r *rfbClient) ask(changes bool) error {
	size := r.screen.Rect.Size()
	m := []byte{rfbAskUpdate, 0, 0, 0, 0, 0}
	if changes {
		m[1] = 1
	}
	m = binary.BigEndian.AppendUint16(m, uint16(size.X))
	m = binary.BigEndian.AppendUint16(m, uint16(size.Y))
	_, err := r.out.Write(m)
	return err
}

// next reads desktop messages until one changes the picture.
func (r *rfbClient) next() error {
	for {
		kind, err := r.in.ReadByte()
		if err != nil {
			return err
		}
		switch kind {
		case rfbUpdate:
			return r.update()
		case rfbColorMap:
			var head struct {
				_            uint8
				First, Count uint16
			}
			if err := binary.Read(r.in, binary.BigEndian, &head); err != nil {
				return err
			}
			if _, err := r.in.Discard(6 * int(head.Count)); err != nil {
				return err
			}
		case rfbBell:
		case rfbCutText:
			var head struct {
				_    [3]uint8
				Size uint32
			}
			if err := binary.Read(r.in, binary.BigEndian, &head); err != nil {
				return err
			}
			if _, err := r.text(head.Size); err != nil {
				return err
			}
		default:
			return malformed()
		}
	}
}

// update reads an update's rectangles into the picture.
func (r *rfbClient) update() error {
	var head struct {
		_     uint8
		Count uint16
	}
	if err := binary.Read(r.in, binary.BigEndian, &head); err != nil {
		return err
	}
	for range head.Count {
		var part struct {
			X, Y, W, H uint16
			Encoding   int32
		}
		if err := binary.Read(r.in, binary.BigEndian, &part); err != nil {
			return err
		}
		if part.Encoding == rfbDesktopSize {
			if err := r.resize(int(part.W), int(part.H)); err != nil {
				return err
			}
			continue
		}
		at := image.Rect(int(part.X), int(part.Y), int(part.X)+int(part.W), int(part.Y)+int(part.H))
		if !at.In(r.screen.Rect) {
			return malformed()
		}
		var err error
		switch part.Encoding {
		case rfbRaw:
			err = r.raw(at)
		case rfbCopyRect:
			err = r.copied(at)
		case rfbZRLE:
			err = r.zrle(at)
		default:
			err = malformed()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// raw reads a rectangle of uncompressed pixels.
func (r *rfbClient) raw(at image.Rectangle) error {
	for y := at.Min.Y; y < at.Max.Y; y++ {
		row := r.row(at.Min.X, at.Max.X, y)
		if _, err := io.ReadFull(r.in, row); err != nil {
			return err
		}
		for i := 3; i < len(row); i += 4 {
			row[i] = 255
		}
	}
	return nil
}

// row returns the picture's pixels in row y, from x to end.
func (r *rfbClient) row(x, end, y int) []byte {
	from := r.screen.PixOffset(x, y)
	return r.screen.Pix[from : from+4*(end-x)]
}

// copied moves a part of the picture to another place. The two places can overlap.
func (r *rfbClient) copied(at image.Rectangle) error {
	var from struct{ X, Y uint16 }
	if err := binary.Read(r.in, binary.BigEndian, &from); err != nil {
		return err
	}
	source := at.Add(image.Pt(int(from.X), int(from.Y)).Sub(at.Min))
	if !source.In(r.screen.Rect) {
		return malformed()
	}
	for i := range at.Dy() {
		if source.Min.Y < at.Min.Y {
			i = at.Dy() - 1 - i // When rows move down, start at the last row so that no row is overwritten before it moves
		}
		copy(r.row(at.Min.X, at.Max.X, at.Min.Y+i), r.row(source.Min.X, source.Max.X, source.Min.Y+i))
	}
	return nil
}

// zrle reads a rectangle of compressed tiles.
func (r *rfbClient) zrle(at image.Rectangle) error {
	var size uint32
	if err := binary.Read(r.in, binary.BigEndian, &size); err != nil {
		return err
	}
	if size > rfbMostPixels {
		return malformed()
	}
	if _, err := io.CopyN(&r.packed, r.in, int64(size)); err != nil {
		return err
	}
	if r.unpacked == nil {
		stream, err := zlib.NewReader(&r.packed)
		if err != nil {
			return err
		}
		r.unpacked = bufio.NewReaderSize(stream, 1<<14)
	}
	for y := at.Min.Y; y < at.Max.Y; y += rfbTile {
		for x := at.Min.X; x < at.Max.X; x += rfbTile {
			tile := image.Rect(x, y, min(x+rfbTile, at.Max.X), min(y+rfbTile, at.Max.Y))
			if err := r.tile(tile); err != nil {
				return err
			}
		}
	}
	return nil
}

// hue is a pixel in a tile.
type hue [3]byte

// color reads a tile pixel.
func (r *rfbClient) color() (c hue, err error) {
	_, err = io.ReadFull(r.unpacked, c[:])
	return c, err
}

// tile reads a tile. It has uncompressed pixels, a single color, a palette with each pixel's color number in as few bits as possible, or
// single-color runs with or without a palette.
func (r *rfbClient) tile(at image.Rectangle) error {
	kind, err := r.unpacked.ReadByte()
	if err != nil {
		return err
	}
	palette := make([]hue, kind&127)
	for i := range palette {
		if palette[i], err = r.color(); err != nil {
			return err
		}
	}
	w, area := at.Dx(), at.Dx()*at.Dy()
	put := func(i int, c hue) {
		p := r.screen.PixOffset(at.Min.X+i%w, at.Min.Y+i/w)
		copy(r.screen.Pix[p:p+3], c[:])
	}
	switch {
	case kind == 0:
		for i := range area {
			c, err := r.color()
			if err != nil {
				return err
			}
			put(i, c)
		}
	case kind == 1:
		for i := range area {
			put(i, palette[0])
		}
	case kind <= 16:
		bits := 4
		switch {
		case kind == 2:
			bits = 1
		case kind <= 4:
			bits = 2
		}
		line := make([]byte, (w*bits+7)/8)
		for y := range at.Dy() {
			if _, err := io.ReadFull(r.unpacked, line); err != nil {
				return err
			}
			for x := range w {
				index := int(line[x*bits/8]>>(8-bits-x*bits%8)) & (1<<bits - 1)
				if index >= len(palette) {
					return malformed()
				}
				put(y*w+x, palette[index])
			}
		}
	case kind == 128 || kind >= 130:
		for i := 0; i < area; {
			var c hue
			run := 1
			if kind == 128 {
				if c, err = r.color(); err != nil {
					return err
				}
				run, err = r.run()
			} else {
				var index byte
				if index, err = r.unpacked.ReadByte(); err != nil {
					return err
				}
				if int(index&127) >= len(palette) {
					return malformed()
				}
				c = palette[index&127]
				if index&128 != 0 {
					run, err = r.run()
				}
			}
			if err != nil {
				return err
			}
			if run > area-i {
				return malformed()
			}
			for range run {
				put(i, c)
				i++
			}
		}
	default:
		return malformed()
	}
	return nil
}

// run reads a run's length, which is one more than the sum of its bytes. Every byte except the last is 255.
func (r *rfbClient) run() (int, error) {
	length := 1
	for {
		b, err := r.unpacked.ReadByte()
		if err != nil {
			return 0, err
		}
		length += int(b)
		if b != 255 {
			return length, nil
		}
		if length > rfbTile*rfbTile {
			return 0, malformed()
		}
	}
}

// malformed is the error for data that breaks the protocol.
func malformed() error {
	return errors.New(kit.T("The desktop sent a picture that this program cannot read. Watch it again."))
}

// keyMessage returns the message that presses or releases a key, given its X Window System symbol.
func keyMessage(symbol uint32, down bool) []byte {
	m := []byte{rfbKey, 0, 0, 0}
	if down {
		m[1] = 1
	}
	return binary.BigEndian.AppendUint32(m, symbol)
}

// pointerMessage returns the message for the mouse at a pixel with the given buttons pressed.
func pointerMessage(at image.Point, buttons uint8) []byte {
	m := binary.BigEndian.AppendUint16([]byte{rfbPointer, buttons}, uint16(at.X))
	return binary.BigEndian.AppendUint16(m, uint16(at.Y))
}
