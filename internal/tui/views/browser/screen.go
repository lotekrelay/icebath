package browser

import (
	"context"
	"errors"
	"image"
	"io"
	"slices"
	"sync"
	"time"

	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

const (
	// frameTime is the minimum time between two desktop pictures. A terminal cannot show more pictures well.
	frameTime = 80 * time.Millisecond
	// viewGoodbye is how long a leaving viewer waits for the server to acknowledge it.
	viewGoodbye = 2 * time.Second
	// viewPause is the wait before a broken view opens again.
	viewPause = time.Second
	// viewPart is the maximum number of bytes in one message to the server.
	viewPart = 32 << 10
	// leaveKey stops sending keys to the desktop.
	leaveKey = "ctrl+]"
	// mostZoom is the maximum zoom factor.
	mostZoom = 8
)

// frame is a desktop picture, or the reason why the view ended.
type frame struct {
	picture *image.NRGBA
	name    string
	end     *botdesktopv1.ViewEnd
}

// line carries messages from the picture's handlers to the desktop. It never blocks the handlers.
type line struct {
	mu  sync.Mutex
	out chan []byte // Nil while there is no session
}

// send queues messages for the desktop. It drops them while there is no session, or when the desktop does not keep up.
func (l *line) send(messages []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.out == nil || len(messages) == 0 {
		return
	}
	select {
	case l.out <- messages:
	default:
	}
}

// connect makes the line send to out. Nil disconnects it.
func (l *line) connect(out chan []byte) {
	l.mu.Lock()
	l.out = out
	l.mu.Unlock()
}

// pipe makes a View stream readable and writable as bytes. The picture's handlers and the RFB client share the stream.
type pipe struct {
	stream botdesktopv1connect.DesktopServiceViewClientStream
	mu     sync.Mutex // Locked while a message is sent
	rest   []byte
	end    *botdesktopv1.ViewEnd // Why the server ended the view
}

func (p *pipe) Read(b []byte) (int, error) {
	for len(p.rest) == 0 {
		m, err := p.stream.Receive()
		if err != nil {
			return 0, err
		}
		if m.GetEnd() != nil {
			p.end = m.GetEnd()
			return 0, io.EOF
		}
		p.rest = m.GetData()
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

func (p *pipe) Write(b []byte) (int, error) {
	sent := 0
	for part := range slices.Chunk(b, viewPart) {
		if err := p.send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Data{Data: part}}); err != nil {
			return sent, err
		}
		sent += len(part)
	}
	return sent, nil
}

func (p *pipe) send(m *botdesktopv1.ViewInput) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stream.Send(m)
}

// attend watches the desktop until ctx ends or the server ends the view. If a view breaks after it has shown a picture, attend opens a new
// view with a new handshake. The user keeps control in the meantime.
func attend(ctx context.Context, client botdesktopv1connect.DesktopServiceClient, profile string, l *line, emit func(*frame)) error {
	for {
		seen := false
		err := watch(ctx, client, profile, l, func(f *frame) {
			seen = true
			emit(f)
		})
		if err == nil || !seen || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(viewPause):
		}
	}
}

// watch views a profile's desktop until ctx ends or the server ends the view, and passes every picture to emit. Messages sent on l go to
// the desktop. When the viewer leaves, watch informs the server, which gives control back to the agent if the viewer had it.
func watch(ctx context.Context, client botdesktopv1connect.DesktopServiceClient, profile string, l *line, emit func(*frame)) error {
	// The stream outlasts ctx long enough to say goodbye.
	life, cut := context.WithCancel(context.WithoutCancel(ctx))
	defer cut()
	stream, err := client.View(life)
	if err != nil {
		return err
	}
	defer stream.Close()
	p := &pipe{stream: stream}
	if err := p.send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Open{Open: &botdesktopv1.ViewOpen{Profile: profile}}}); err != nil {
		// The server's answer explains why it refused the stream.
		if _, why := stream.Receive(); why != nil && !errors.Is(why, io.EOF) {
			return why
		}
		return err
	}
	out := make(chan []byte, 256)
	l.connect(out)
	defer l.connect(nil)
	var work sync.WaitGroup
	over := make(chan struct{})
	defer func() {
		close(over)
		cut()
		work.Wait()
	}()
	work.Go(func() {
		for {
			select {
			case <-over:
				return
			case <-ctx.Done():
				if p.send(&botdesktopv1.ViewInput{Kind: &botdesktopv1.ViewInput_Close{Close: true}}) == nil {
					select {
					case <-over:
					case <-time.After(viewGoodbye):
					}
				}
				cut()
				return
			case m := <-out:
				if _, err := p.Write(m); err != nil {
					cut()
					return
				}
			}
		}
	})

	err = pictures(ctx, p, emit)
	switch {
	case ctx.Err() != nil:
		return nil
	case p.end != nil:
		emit(&frame{end: p.end})
		return nil
	case errors.Is(err, io.EOF):
		return errors.New(kit.T("The desktop view ended. Watch it again."))
	}
	return err
}

// pictures runs an RFB session over a connection and passes a copy of every picture to emit. After ctx ends, it keeps reading so that the
// other side can finish, but it does not make any more pictures.
func pictures(ctx context.Context, conn io.ReadWriter, emit func(*frame)) error {
	session, err := openRFB(conn)
	if err != nil {
		return err
	}
	for {
		if err := session.next(); err != nil {
			return err
		}
		if ctx.Err() != nil {
			continue
		}
		picture := *session.screen
		picture.Pix = append([]byte(nil), session.screen.Pix...)
		emit(&frame{picture: &picture, name: session.name})
		select {
		case <-ctx.Done():
		case <-time.After(frameTime):
			if err := session.ask(true); err != nil {
				return err
			}
		}
	}
}

// screenProps are the props for liveScreen.
type screenProps struct {
	desk
	client  botdesktopv1connect.DesktopServiceClient
	control bool         // The user has control, so keys and mouse events go to the desktop
	actions []kit.Action // Actions for the desktop, such as taking control
}

// liveScreen shows the desktop picture while it changes, and sends keys and mouse events to the desktop while the user has control.
var liveScreen = component.New(func(c *state.Ctx, props screenProps) element.Node {
	env := props.env
	l := state.UseMemo(c, func() *line { return &line{} }, state.OnMount)
	shown := kit.UseStream(c, func(ctx context.Context, emit func(*frame)) error {
		return attend(ctx, props.client, props.profile, l, emit)
	}, props.profile)
	zoom, setZoom := state.UseState(c, 1)
	center, setCenter := state.UseState(c, image.Point{})
	typing, setTyping := state.UseState(c, false)
	host := state.UseRef[*element.Host](c, nil)
	latest := shown.Value
	live := shown.Err == nil && latest != nil && latest.end == nil
	// The picture gets the focus as soon as the user takes control. The dialog that asks for the reason keeps the focus until it closes, so
	// this retries until the picture has the focus.
	settled, settle := state.UseState(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if typing || !props.control {
			settle(typing)
		}
		return nil
	}, state.On(typing, props.control))
	var every time.Duration
	if props.control && live && !settled {
		every = 50 * time.Millisecond
	}
	state.UseInterval(c, every, func() {
		if host.Current != nil {
			host.Current.Focus()
		}
	})

	enlarge := func(to int) {
		to = min(max(to, 1), mostZoom)
		if zoom == 1 && live {
			setCenter(latest.picture.Rect.Size().Div(2))
		}
		setZoom(to)
	}
	actions := append(append([]kit.Action(nil), props.actions...),
		kit.Action{Label: kit.T("Watch again"), Key: "w", Primary: !live, Hidden: live || shown.Pending && shown.Err == nil, Do: shown.Reload},
		kit.Action{Label: kit.T("Send a key combination"), Key: "c", Hidden: !props.control || !live, Do: func() {
			env.Choose(kit.Choosing{Title: kit.T("Send a key combination"), Options: combinations(), Custom: true,
				Pick: func(_ context.Context, name string) error {
					k, ok := chordNamed(name)
					if !ok {
						return errors.New(kit.T("%s is not a key combination. For example, enter ctrl+shift+t, alt+f4 or super.", name))
					}
					l.send(k.messages())
					return nil
				}})
		}},
		kit.Action{Label: kit.T("Zoom in"), Key: "+", Hidden: !live, Disabled: zoom >= mostZoom, Do: func() { enlarge(zoom * 2) }},
		kit.Action{Label: kit.T("Zoom out"), Key: "-", Hidden: !live || zoom == 1, Do: func() { enlarge(zoom / 2) }},
	)
	var says string
	switch {
	case !live:
	case props.control && typing:
		says = kit.T("Your keyboard and mouse control the desktop. Press %s to use the keyboard in this program again. "+
			"Leaving this page gives control back to the agent.", "Ctrl+]")
	case props.control:
		says = kit.T("You have control. Click the picture to type on the desktop. Leaving this page gives control back to the agent.")
	case zoom > 1:
		says = kit.T("You are watching. The arrow keys move the picture. Take control to use the mouse and the keyboard.")
	default:
		says = kit.T("You are watching. Take control to use the mouse and the keyboard.")
	}
	var content element.Node
	switch {
	case shown.Err != nil:
		content = kit.Banner(style.Danger, kit.Said(shown.Err))
	case latest == nil:
		content = kit.Loading(kit.T("Connecting to the desktop"))
	case latest.end != nil:
		content = kit.Banner(style.Warning, latest.end.GetDetail())
	default:
		content = canvas(canvasProps{frame: latest, line: l, control: props.control, zoom: zoom, center: center, move: setCenter,
			focused: setTyping, host: host})
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Live view"), Actions: actions}, kit.Quiet(says), content)
})

// canvasProps are the props for canvas.
type canvasProps struct {
	frame   *frame
	line    *line
	control bool
	zoom    int
	center  image.Point       // Pixel in the middle of the visible part when the picture is enlarged
	move    func(image.Point) // Called with a new center
	focused func(bool)
	host    *state.RefObject[*element.Host]
}

// canvas draws a desktop picture as large as possible, and sends its keys and mouse events to the desktop.
var canvas = component.New(func(c *state.Ctx, props canvasProps) element.Node {
	cell := state.Use(c, app.Current).Capabilities().Cell
	if cell.X <= 0 || cell.Y <= 0 {
		cell = image.Pt(10, 20)
	}
	pressed := state.UseRef(c, uint8(0))        // Pressed buttons, in the protocol's format
	modifiers := state.UseRef(c, []uint32(nil)) // Modifier keys that were sent with the pressed buttons
	view := visible(props.frame.picture.Rect, props.zoom, props.center)
	picture := props.frame.picture.SubImage(view)

	return component.Responsive(component.Props{Style: kit.Fill}, func(room style.Size) element.Node {
		size := graphics.CellSize(view.Size(), cell, room)
		at := func(local style.Point) image.Point { return pixel(local, size, view) }
		point := func(local style.Point) { props.line.send(pointerMessage(at(local), pressed.Current)) }
		follow := func(local style.Point) {
			if to, moved := panned(props.frame.picture.Rect, view, local, size); moved {
				props.move(to)
			}
		}
		listeners := event.Listeners{Handlers: event.Handlers{
			OnFocus: func(*event.FocusEvent) { props.focused(true) },
			OnBlur:  func(*event.FocusEvent) { props.focused(false) },
			OnKeyDown: func(ev *event.KeyEvent) {
				if !props.control {
					if props.zoom > 1 {
						arrows(ev, props, view)
					}
					return
				}
				taken(ev)
				if ev.Matches(leaveKey) {
					props.host.Current.Blur()
					return
				}
				if k, ok := chordOf(ev); ok {
					props.line.send(k.messages())
				}
			},
			OnPaste: func(ev *event.ClipboardEvent) {
				if props.control {
					taken(ev)
					props.line.send(typed(ev.Text))
				}
			},
			OnMouseDown: func(ev *event.MouseEvent) {
				if !props.control {
					return
				}
				if len(modifiers.Current) == 0 {
					modifiers.Current = heldOf(ev.Mod, ev.Mod.Has(event.ModShift))
					for _, m := range modifiers.Current {
						props.line.send(keyMessage(m, true))
					}
				}
				point(ev.Local)
				pressed.Current |= button(ev.Button)
				point(ev.Local)
			},
			OnMouseUp: func(ev *event.MouseEvent) {
				if !props.control {
					return
				}
				pressed.Current &^= button(ev.Button)
				point(ev.Local)
				if pressed.Current == 0 {
					for _, m := range modifiers.Current {
						props.line.send(keyMessage(m, false))
					}
					modifiers.Current = nil
				}
			},
			OnContextMenu: func(ev *event.MouseEvent) {
				if props.control {
					taken(ev)
				}
			},
			OnMouseMove: func(ev *event.MouseEvent) {
				follow(ev.Local)
				if props.control {
					point(ev.Local)
				}
			},
			OnWheel: func(ev *event.WheelEvent) {
				if !props.control {
					return
				}
				taken(ev)
				for _, turn := range turns(ev.Delta) {
					props.line.send(pointerMessage(at(ev.Local), pressed.Current|turn))
					point(ev.Local)
				}
			},
		}}
		return component.Image(component.ImageProps{
			Props: component.Props{
				ID: "agent-desktop", Label: kit.T("Agent desktop"), Focusable: true, Ref: props.host, Listeners: listeners,
				Style: style.Style{Width: style.Cells(size.W), Height: style.Cells(size.H), FlexShrink: style.Off},
			},
			Source: picture, Fit: graphics.FitFill,
		})
	})
})

// taken marks an event as handled, so that nothing else in the program responds to it.
func taken(ev event.Event) {
	ev.StopPropagation()
	ev.PreventDefault()
}

// button returns a mouse button's bit.
func button(b event.MouseButton) uint8 {
	switch b {
	case event.MouseLeft:
		return 1
	case event.MouseMiddle:
		return 2
	case event.MouseRight:
		return 4
	}
	return 0
}

// turns returns the buttons that represent a wheel turn, one for each step.
func turns(delta style.Point) []uint8 {
	var out []uint8
	step := func(n int, back, forth uint8) {
		bit := forth
		if n < 0 {
			n, bit = -n, back
		}
		// A terminal scrolls several lines for each wheel step.
		for range min((n+2)/3, 5) {
			out = append(out, bit)
		}
	}
	step(delta.Y, 8, 16)
	step(delta.X, 32, 64)
	return out
}

// visible returns the part of a picture that shows when it is enlarged around a pixel.
func visible(whole image.Rectangle, zoom int, center image.Point) image.Rectangle {
	if zoom <= 1 {
		return whole
	}
	size := image.Pt(max(whole.Dx()/zoom, 1), max(whole.Dy()/zoom, 1))
	from := center.Sub(size.Div(2))
	from.X = min(max(from.X, whole.Min.X), whole.Max.X-size.X)
	from.Y = min(max(from.Y, whole.Min.Y), whole.Max.Y-size.Y)
	return image.Rectangle{Min: from, Max: from.Add(size)}
}

// pixel returns the desktop pixel in the middle of a cell. The picture shows view in size cells.
func pixel(local style.Point, size style.Size, view image.Rectangle) image.Point {
	x := view.Min.X + (2*local.X+1)*view.Dx()/(2*max(size.W, 1))
	y := view.Min.Y + (2*local.Y+1)*view.Dy()/(2*max(size.H, 1))
	return image.Pt(min(max(x, view.Min.X), view.Max.X-1), min(max(y, view.Min.Y), view.Max.Y-1))
}

// panned returns the new middle of an enlarged picture when the mouse is at its edge, and whether the middle moves.
func panned(whole, view image.Rectangle, local style.Point, size style.Size) (image.Point, bool) {
	middle := view.Min.Add(view.Size().Div(2))
	to := middle
	switch {
	case local.X <= 1:
		to.X -= view.Dx() / 8
	case local.X >= size.W-2:
		to.X += view.Dx() / 8
	}
	switch {
	case local.Y <= 0:
		to.Y -= view.Dy() / 8
	case local.Y >= size.H-1:
		to.Y += view.Dy() / 8
	}
	return within(whole, view, to), within(whole, view, to) != middle
}

// within returns the middle of a picture part, moved so that the part stays inside the picture.
func within(whole, view image.Rectangle, middle image.Point) image.Point {
	half := view.Size().Div(2)
	return image.Pt(
		min(max(middle.X, whole.Min.X+half.X), whole.Max.X-view.Dx()+half.X),
		min(max(middle.Y, whole.Min.Y+half.Y), whole.Max.Y-view.Dy()+half.Y),
	)
}

// arrows moves an enlarged picture with the arrow keys.
func arrows(ev *event.KeyEvent, props canvasProps, view image.Rectangle) {
	step := map[event.Key]image.Point{
		event.KeyUp: {Y: -view.Dy() / 4}, event.KeyDown: {Y: view.Dy() / 4}, event.KeyLeft: {X: -view.Dx() / 4}, event.KeyRight: {X: view.Dx() / 4},
	}[ev.Key]
	if step == (image.Point{}) {
		return
	}
	taken(ev)
	props.move(within(props.frame.picture.Rect, view, view.Min.Add(view.Size().Div(2)).Add(step)))
}
