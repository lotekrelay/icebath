package views

import (
	"bufio"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	botdesktopv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The RFB encodings this client asks the desktop for (RFC 6143 section 7.7), the best first, and the pseudo-encoding that tells it the
// desktop changed its size.
const (
	desktopRaw      = 0
	desktopCopyRect = 1
	desktopZRLE     = 16
	desktopResize   = -223
)

// desktopPace is the shortest time between two requests for a new picture, which bounds how often the view draws the desktop again.
const desktopPace = 150 * time.Millisecond

// desktopTile is the side of the square tiles that make up a ZRLE rectangle.
const desktopTile = 64

// desktopEnded is why the server ended a View stream: another viewer took control, the desktop went away, or the viewer sent bytes the
// server could not frame.
type desktopEnded struct {
	// reason is the server's word for why, such as "control_taken"
	reason string
	// detail is the server's sentence about it
	detail string
}

// Error returns the server's sentence.
func (e *desktopEnded) Error() string {
	return e.detail
}

// desktopWire reads the desktop's RFB bytes from a View stream as one stream of bytes, and returns the server's end as an error.
type desktopWire struct {
	// stream is the View stream
	stream botdesktopv1connect.DesktopServiceViewClientStream
	// held is what the last message brought that was not read yet
	held []byte
}

// Read reads the desktop's next RFB bytes.
func (d *desktopWire) Read(p []byte) (int, error) {
	for len(d.held) == 0 {
		out, err := d.stream.Receive()
		if err != nil {
			return 0, err
		}
		if end := out.GetEnd(); end != nil {
			return 0, &desktopEnded{reason: end.GetReason(), detail: end.GetDetail()}
		}
		d.held = out.GetData()
	}
	n := copy(p, d.held)
	d.held = d.held[n:]
	return n, nil
}

// desktopPacked keeps the compressed bytes of each ZRLE rectangle for the one zlib stream all of them continue. The server ends each
// rectangle with a flush, so the bytes of one rectangle always decompress to that rectangle whole.
type desktopPacked struct {
	// held are the compressed bytes not read yet
	held []byte
}

// Read copies the waiting compressed bytes into p, and fails when the zlib stream asks for more than the server sent, which would
// desynchronize the session.
func (d *desktopPacked) Read(p []byte) (int, error) {
	if len(d.held) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, d.held)
	d.held = d.held[n:]
	return n, nil
}

// ReadByte returns one compressed byte, which keeps the zlib reader from reading ahead of what the server sent.
func (d *desktopPacked) ReadByte() (byte, error) {
	if len(d.held) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	b := d.held[0]
	d.held = d.held[1:]
	return b, nil
}

// desktopRFB is one RFB session with the agent desktop over DesktopService.View: the picture the desktop drew last, and the queue that
// carries this window's requests and input to it.
type desktopRFB struct {
	// stream is the View stream and in reads the desktop's bytes from it
	stream botdesktopv1connect.DesktopServiceViewClientStream
	in     *bufio.Reader
	// out carries the RFB messages to send, in order, and a nil message ends the sending
	out chan []byte
	// away says the user closed the viewer on purpose, and sent is closed once the sender stopped
	away atomic.Bool
	sent chan struct{}
	// mu guards width, height and pix
	mu            sync.Mutex
	width, height int
	pix           []byte
	// packed and unpacked are the ZRLE zlib stream: the compressed bytes and what decompresses them, nil until the first ZRLE rectangle
	packed   desktopPacked
	unpacked *bufio.Reader
	// asked is when the last request for a picture went out
	asked time.Time
}

// desktopDial opens a View stream on the desktop of profile, the window's when empty, makes the RFB handshake and asks for the first
// picture. The session lives until ctx ends.
func desktopDial(ctx context.Context, conn core.Conn, profile string) (*desktopRFB, error) {
	stream, err := botdesktopv1connect.NewDesktopServiceClient(conn).View(ctx)
	if err != nil {
		return nil, err
	}
	if err := stream.Send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Open{Open: &botdesktopv1.ViewOpen{Profile: profile}}}); err != nil {
		_ = stream.Close()
		return nil, err
	}
	r := &desktopRFB{stream: stream, in: bufio.NewReaderSize(&desktopWire{stream: stream}, 1<<16), out: make(chan []byte, 512),
		sent: make(chan struct{})}
	if err := r.greet(); err != nil {
		_ = stream.Close()
		return nil, err
	}
	go r.send(ctx)
	r.put(ctx, desktopPixelFormat())
	r.put(ctx, desktopEncodings())
	r.request(ctx, false)
	return r, nil
}

// send writes each queued message to the stream until ctx ends, the stream fails or Close ends it. It is the one goroutine that sends
// on the stream once the handshake is over.
func (r *desktopRFB) send(ctx context.Context) {
	defer close(r.sent)
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-r.out:
			if msg == nil {
				if r.away.Load() {
					_ = r.stream.Send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Close{Close: true}})
				}
				_ = r.stream.CloseSend()
				return
			}
			if err := r.stream.Send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Data{Data: msg}}); err != nil {
				return
			}
		}
	}
}

// put queues msg and waits for room while ctx lasts.
func (r *desktopRFB) put(ctx context.Context, msg []byte) {
	select {
	case r.out <- msg:
	case <-ctx.Done():
	}
}

// offer queues msg when there is room, and drops it when the queue is full because the connection stalls.
func (r *desktopRFB) offer(msg []byte) {
	select {
	case r.out <- msg:
	default:
	}
}

// deliver queues msg and waits for room until the sender stops, for a key or a button that changes its state, which the desktop must
// not miss: a lost release leaves the key or the button held down.
func (r *desktopRFB) deliver(msg []byte) {
	select {
	case r.out <- msg:
	case <-r.sent:
	}
}

// Close ends the session and waits a moment for the sender to stop. away says the user closed the viewer on purpose, which gives
// control back to the agent when this window holds it. A session that just ends keeps the user's control.
func (r *desktopRFB) Close(away bool) {
	r.away.Store(away)
	select {
	case r.out <- nil:
	case <-r.sent:
	}
	select {
	case <-r.sent:
	case <-time.After(2 * time.Second):
	}
	_ = r.stream.Close()
}

// greet makes the RFB handshake: the protocol version, the security type None the desktop's server runs with, and the shared session.
func (r *desktopRFB) greet() error {
	version := make([]byte, 12)
	if _, err := io.ReadFull(r.in, version); err != nil {
		return err
	}
	if string(version[:4]) != "RFB " {
		return lang.Errorf("The agent desktop did not answer like a remote desktop.")
	}
	minor, _ := strconv.Atoi(string(version[8:11]))
	if minor < 7 {
		return lang.Errorf("The agent desktop speaks an RFB version this client does not.")
	}
	speak := "RFB 003.008\n"
	if minor == 7 {
		speak = "RFB 003.007\n"
	}
	if err := r.write([]byte(speak)); err != nil {
		return err
	}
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
	none := false
	for _, kind := range types {
		none = none || kind == 1
	}
	if !none {
		return lang.Errorf("The agent desktop asks for a sign-in this client does not speak.")
	}
	if err := r.write([]byte{1}); err != nil {
		return err
	}
	if minor >= 8 {
		result, err := r.u32()
		if err != nil {
			return err
		}
		if result != 0 {
			return r.refused()
		}
	}
	if err := r.write([]byte{1}); err != nil {
		return err
	}
	head := make([]byte, 24)
	if _, err := io.ReadFull(r.in, head); err != nil {
		return err
	}
	r.resize(int(binary.BigEndian.Uint16(head[0:2])), int(binary.BigEndian.Uint16(head[2:4])))
	if _, err := r.in.Discard(int(binary.BigEndian.Uint32(head[20:24]))); err != nil {
		return err
	}
	return nil
}

// refused reads the reason a server gives for refusing the handshake and returns it as the error.
func (r *desktopRFB) refused() error {
	size, err := r.u32()
	if err != nil {
		return err
	}
	reason := make([]byte, min(size, 4096))
	if _, err := io.ReadFull(r.in, reason); err != nil {
		return err
	}
	return errors.New(string(reason))
}

// write sends msg at once, for the handshake, before the queue runs.
func (r *desktopRFB) write(msg []byte) error {
	return r.stream.Send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Data{Data: msg}})
}

// u32 reads one big-endian 32-bit number.
func (r *desktopRFB) u32() (uint32, error) {
	var b [4]byte
	if _, err := io.ReadFull(r.in, b[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

// u16 reads one big-endian 16-bit number.
func (r *desktopRFB) u16() (int, error) {
	var b [2]byte
	if _, err := io.ReadFull(r.in, b[:]); err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint16(b[:])), nil
}

// desktopPixelFormat returns SetPixelFormat for 32-bit true color with its bytes in memory in the order a framebuffer keeps: red,
// green, blue and one unused byte.
func desktopPixelFormat() []byte {
	msg := make([]byte, 20)
	msg[4], msg[5], msg[6], msg[7] = 32, 24, 0, 1
	binary.BigEndian.PutUint16(msg[8:], 255)
	binary.BigEndian.PutUint16(msg[10:], 255)
	binary.BigEndian.PutUint16(msg[12:], 255)
	msg[14], msg[15], msg[16] = 0, 8, 16
	return msg
}

// desktopEncodings returns SetEncodings with the encodings this client decodes.
func desktopEncodings() []byte {
	encodings := []int32{desktopZRLE, desktopCopyRect, desktopRaw, desktopResize}
	msg := make([]byte, 4+4*len(encodings))
	msg[0] = 2
	binary.BigEndian.PutUint16(msg[2:], uint16(len(encodings)))
	for n, encoding := range encodings {
		binary.BigEndian.PutUint32(msg[4+4*n:], uint32(encoding))
	}
	return msg
}

// request asks for the next picture: only what changed when incremental is set, the whole desktop otherwise.
func (r *desktopRFB) request(ctx context.Context, incremental bool) {
	r.mu.Lock()
	width, height := r.width, r.height
	r.mu.Unlock()
	msg := make([]byte, 10)
	msg[0] = 3
	if incremental {
		msg[1] = 1
	}
	binary.BigEndian.PutUint16(msg[6:], uint16(width))
	binary.BigEndian.PutUint16(msg[8:], uint16(height))
	r.asked = time.Now()
	r.put(ctx, msg)
}

// Key presses or releases the key keysym names (X11 keysyms, RFC 6143 section 7.5.4) on the desktop.
func (r *desktopRFB) Key(keysym uint32, down bool) {
	msg := make([]byte, 8)
	msg[0] = 4
	if down {
		msg[1] = 1
	}
	binary.BigEndian.PutUint32(msg[4:], keysym)
	r.deliver(msg)
}

// Pointer moves the pointer to x, y in desktop pixels with the buttons buttons holds pressed (bit 0 left, 1 middle, 2 right, 3 to 6 the
// wheel up, down, left and right). A move may be dropped while the connection stalls, since the next one says where the pointer is.
func (r *desktopRFB) Pointer(buttons byte, x, y int) {
	r.offer(r.pointer(buttons, x, y))
}

// Press tells the desktop that the buttons held changed, to buttons, with the pointer at x, y in desktop pixels, and is never dropped.
func (r *desktopRFB) Press(buttons byte, x, y int) {
	r.deliver(r.pointer(buttons, x, y))
}

// pointer returns PointerEvent for the buttons held and the pointer at x, y in desktop pixels, kept inside the desktop.
func (r *desktopRFB) pointer(buttons byte, x, y int) []byte {
	r.mu.Lock()
	x, y = max(0, min(x, r.width-1)), max(0, min(y, r.height-1))
	r.mu.Unlock()
	msg := make([]byte, 6)
	msg[0], msg[1] = 5, buttons
	binary.BigEndian.PutUint16(msg[2:], uint16(x))
	binary.BigEndian.PutUint16(msg[4:], uint16(y))
	return msg
}

// Size returns the desktop's size in pixels.
func (r *desktopRFB) Size() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.width, r.height
}

// resize makes the picture width by height pixels, all black.
func (r *desktopRFB) resize(width, height int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.width, r.height = width, height
	r.pix = make([]byte, width*height*4)
	for n := 3; n < len(r.pix); n += 4 {
		r.pix[n] = 255
	}
}

// picture returns a copy of the picture as a framebuffer.
func (r *desktopRFB) picture() *m.Framebuffer {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.width <= 0 || r.height <= 0 {
		return nil
	}
	return &m.Framebuffer{Width: r.width, Height: r.height, Pix: append([]byte(nil), r.pix...)}
}

// Run reads what the desktop sends until ctx ends or the stream ends, passes each new picture to shown, and asks for the next picture at
// most once every desktopPace.
func (r *desktopRFB) Run(ctx context.Context, shown func(*m.Framebuffer)) error {
	for {
		kind, err := r.in.ReadByte()
		if err != nil {
			return err
		}
		switch kind {
		case 0:
			resized, err := r.update()
			if err != nil {
				return err
			}
			shown(r.picture())
			if wait := desktopPace - time.Since(r.asked); wait > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
				}
			}
			r.request(ctx, !resized)
		case 1:
			head := make([]byte, 5)
			if _, err := io.ReadFull(r.in, head); err != nil {
				return err
			}
			if _, err := r.in.Discard(6 * int(binary.BigEndian.Uint16(head[3:5]))); err != nil {
				return err
			}
		case 2:
		case 3:
			head := make([]byte, 7)
			if _, err := io.ReadFull(r.in, head); err != nil {
				return err
			}
			size := int64(int32(binary.BigEndian.Uint32(head[3:7])))
			if size < 0 {
				size = -size
			}
			if _, err := r.in.Discard(int(size)); err != nil {
				return err
			}
		default:
			return lang.Errorf("The agent desktop sent a message this client does not know (%d).", kind)
		}
	}
}

// update reads one FramebufferUpdate into the picture, and reports whether the desktop changed its size in it.
func (r *desktopRFB) update() (bool, error) {
	if _, err := r.in.Discard(1); err != nil {
		return false, err
	}
	count, err := r.u16()
	if err != nil {
		return false, err
	}
	resized := false
	head := make([]byte, 12)
	for range count {
		if _, err := io.ReadFull(r.in, head); err != nil {
			return resized, err
		}
		x, y := int(binary.BigEndian.Uint16(head[0:2])), int(binary.BigEndian.Uint16(head[2:4]))
		w, h := int(binary.BigEndian.Uint16(head[4:6])), int(binary.BigEndian.Uint16(head[6:8]))
		switch encoding := int32(binary.BigEndian.Uint32(head[8:12])); encoding {
		case desktopRaw:
			err = r.raw(x, y, w, h)
		case desktopCopyRect:
			err = r.copied(x, y, w, h)
		case desktopZRLE:
			err = r.zrle(x, y, w, h)
		case desktopResize:
			r.resize(w, h)
			resized = true
		default:
			err = lang.Errorf("The agent desktop sent an image in an encoding this client did not ask for (%d).", encoding)
		}
		if err != nil {
			return resized, err
		}
	}
	return resized, nil
}

// raw reads a rectangle of plain pixels.
func (r *desktopRFB) raw(x, y, w, h int) error {
	row := make([]byte, w*4)
	for line := range h {
		if _, err := io.ReadFull(r.in, row); err != nil {
			return err
		}
		r.mu.Lock()
		for col := range w {
			r.dot(x+col, y+line, row[col*4], row[col*4+1], row[col*4+2])
		}
		r.mu.Unlock()
	}
	return nil
}

// copied reads a rectangle the desktop copies from another part of the image.
func (r *desktopRFB) copied(x, y, w, h int) error {
	fromX, err := r.u16()
	if err != nil {
		return err
	}
	fromY, err := r.u16()
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	block := make([]byte, 0, w*h*4)
	for line := range h {
		for col := range w {
			sx, sy := fromX+col, fromY+line
			if sx < 0 || sy < 0 || sx >= r.width || sy >= r.height {
				block = append(block, 0, 0, 0, 255)
				continue
			}
			at := (sy*r.width + sx) * 4
			block = append(block, r.pix[at:at+4]...)
		}
	}
	for line := range h {
		for col := range w {
			at := (line*w + col) * 4
			r.dot(x+col, y+line, block[at], block[at+1], block[at+2])
		}
	}
	return nil
}

// dot sets one pixel of the image, and leaves a pixel outside it alone. The caller holds mu.
func (r *desktopRFB) dot(x, y int, red, green, blue byte) {
	if x < 0 || y < 0 || x >= r.width || y >= r.height {
		return
	}
	at := (y*r.width + x) * 4
	r.pix[at], r.pix[at+1], r.pix[at+2], r.pix[at+3] = red, green, blue, 255
}

// zrle reads a ZRLE rectangle (RFC 6143 section 7.7.6): zlib-compressed tiles of 64 by 64 pixels, each raw, one color, a packed
// palette, or runs of pixels or palette entries. Pixels come as three bytes, red, green and blue, in the pixel format this client asked
// for.
func (r *desktopRFB) zrle(x, y, w, h int) error {
	size, err := r.u32()
	if err != nil {
		return err
	}
	chunk := make([]byte, size)
	if _, err := io.ReadFull(r.in, chunk); err != nil {
		return err
	}
	r.packed.held = append(r.packed.held, chunk...)
	if r.unpacked == nil {
		inflate, err := zlib.NewReader(&r.packed)
		if err != nil {
			return err
		}
		r.unpacked = bufio.NewReaderSize(inflate, 1<<16)
	}
	z := r.unpacked
	pixel := func() ([3]byte, error) {
		var p [3]byte
		_, err := io.ReadFull(z, p[:])
		return p, err
	}
	run := func() (int, error) {
		length := 1
		for {
			b, err := z.ReadByte()
			if err != nil {
				return 0, err
			}
			length += int(b)
			if b != 255 {
				return length, nil
			}
		}
	}
	for ty := 0; ty < h; ty += desktopTile {
		th := min(desktopTile, h-ty)
		for tx := 0; tx < w; tx += desktopTile {
			tw := min(desktopTile, w-tx)
			tile := make([][3]byte, tw*th)
			sub, err := z.ReadByte()
			if err != nil {
				return err
			}
			switch {
			case sub == 0:
				raw := make([]byte, 3*len(tile))
				if _, err := io.ReadFull(z, raw); err != nil {
					return err
				}
				for n := range tile {
					tile[n] = [3]byte{raw[3*n], raw[3*n+1], raw[3*n+2]}
				}
			case sub == 1:
				p, err := pixel()
				if err != nil {
					return err
				}
				for n := range tile {
					tile[n] = p
				}
			case sub >= 2 && sub <= 16:
				palette := make([][3]byte, sub)
				for n := range palette {
					if palette[n], err = pixel(); err != nil {
						return err
					}
				}
				bits := 4
				switch {
				case sub == 2:
					bits = 1
				case sub <= 4:
					bits = 2
				}
				row := make([]byte, (tw*bits+7)/8)
				for line := range th {
					if _, err := io.ReadFull(z, row); err != nil {
						return err
					}
					for col := range tw {
						at := col * bits
						index := int(row[at/8]>>(8-bits-at%8)) & (1<<bits - 1)
						if index < len(palette) {
							tile[line*tw+col] = palette[index]
						}
					}
				}
			case sub == 128:
				for at := 0; at < len(tile); {
					p, err := pixel()
					if err != nil {
						return err
					}
					length, err := run()
					if err != nil {
						return err
					}
					for ; length > 0 && at < len(tile); length-- {
						tile[at] = p
						at++
					}
				}
			case sub >= 130:
				palette := make([][3]byte, int(sub)-128)
				for n := range palette {
					if palette[n], err = pixel(); err != nil {
						return err
					}
				}
				for at := 0; at < len(tile); {
					b, err := z.ReadByte()
					if err != nil {
						return err
					}
					length := 1
					if b&128 != 0 {
						if length, err = run(); err != nil {
							return err
						}
					}
					index := int(b & 127)
					if index >= len(palette) {
						return lang.Errorf("The agent desktop sent an image this client cannot read.")
					}
					for ; length > 0 && at < len(tile); length-- {
						tile[at] = palette[index]
						at++
					}
				}
			default:
				return lang.Errorf("The agent desktop sent an image this client cannot read.")
			}
			r.mu.Lock()
			for line := range th {
				for col := range tw {
					p := tile[line*tw+col]
					r.dot(x+tx+col, y+ty+line, p[0], p[1], p[2])
				}
			}
			r.mu.Unlock()
		}
	}
	return nil
}
