package views

import (
	"cmp"
	"context"
	"errors"
	"sync/atomic"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
)

// desktopScreenID is the live display's focus ID, which takes the keyboard while this window has control of the desktop.
const desktopScreenID = "desktop-live"

// desktopLeave is the key that gives the keyboard back to the view while the live display has it.
const desktopLeave = "ctrl+]"

// The X11 keysyms for the keys a terminal reports by name, and for the modifiers held with them.
const (
	desktopShift   = 0xffe1
	desktopControl = 0xffe3
	desktopAlt     = 0xffe9
	desktopSuper   = 0xffeb
	desktopReturn  = 0xff0d
	desktopTabKey  = 0xff09
	desktopBack    = 0xff08
	desktopEscape  = 0xff1b
	desktopF1      = 0xffbe
)

// desktopNamed maps each key a terminal reports by name to its X11 keysym.
var desktopNamed = map[m.Key]uint32{
	m.KeyEnter: desktopReturn, m.KeyTab: desktopTabKey, m.KeyBackTab: desktopTabKey, m.KeyBackspace: desktopBack,
	m.KeyEscape: desktopEscape, m.KeySpace: 0x20, m.KeyUp: 0xff52, m.KeyDown: 0xff54, m.KeyLeft: 0xff51, m.KeyRight: 0xff53,
	m.KeyHome: 0xff50, m.KeyEnd: 0xff57, m.KeyPageUp: 0xff55, m.KeyPageDown: 0xff56, m.KeyInsert: 0xff63, m.KeyDelete: 0xffff,
}

// desktopRune returns the X11 keysym for a character: its own code for Latin-1, and the Unicode keysym range for every other character.
func desktopRune(r rune) uint32 {
	if r >= 0x20 && r <= 0x7e || r >= 0xa0 && r <= 0xff {
		return uint32(r)
	}
	return 0x01000000 | uint32(r)
}

// desktopKeysyms turns a terminal key event into X11 keysyms: the modifiers held and the key pressed. It reports false when the
// desktop has no keysym for the key.
func desktopKeysyms(ev *m.KeyEvent) ([]uint32, uint32, bool) {
	var key uint32
	switch {
	case ev.Key == m.KeyRune:
		key = desktopRune(ev.Rune)
	case ev.Key >= m.KeyF1 && ev.Key <= m.KeyF24:
		key = desktopF1 + uint32(ev.Key-m.KeyF1)
	default:
		named, ok := desktopNamed[ev.Key]
		if !ok {
			return nil, 0, false
		}
		key = named
	}
	var mods []uint32
	if ev.Mod.Has(m.ModCtrl) {
		mods = append(mods, desktopControl)
	}
	if ev.Mod.Has(m.ModAlt) {
		mods = append(mods, desktopAlt)
	}
	if ev.Mod.Has(m.ModSuper) {
		mods = append(mods, desktopSuper)
	}
	if ev.Key == m.KeyBackTab || ev.Mod.Has(m.ModShift) && ev.Key != m.KeyRune {
		mods = append(mods, desktopShift)
	}
	return mods, key, true
}

// desktopLiveProps configures the live display for the agent desktop.
type desktopLiveProps struct {
	// profile is the profile the desktop belongs to, and the window's own profile when it is empty
	profile string
	// running says the desktop runs, and mine says this window has control of it
	running, mine bool
}

// desktopLive draws the agent desktop live, from an RFB session over DesktopService.View, and sends the user's keys, pointer and pasted
// text to it while this window has control. It watches again when another viewer takes control, and leaving it gives control back to
// the agent.
var desktopLive = m.Component(func(c *m.Ctx, p desktopLiveProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	handle := m.UseApp(c)
	link := kit.UseLink(c)
	frame, setFrame := m.UseState(c, (*m.Framebuffer)(nil))
	said, setSaid := m.UseState(c, "")
	turn, setTurn := m.UseUpdater(c, 0)
	focused, setFocused := m.UseState(c, false)
	live := m.UseRef(c, (*atomic.Pointer[desktopRFB])(nil))
	if live.Current == nil {
		live.Current = new(atomic.Pointer[desktopRFB])
	}
	buttons := m.UseRef(c, byte(0))
	measure, box := m.UseMeasure(c)
	mineRef := m.UseMemo(c, func() *atomic.Bool { return &atomic.Bool{} }, m.OnMount)
	mineRef.Store(p.mine)
	pasteCtx := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		if !p.mine {
			pasteCtx.Current = nil
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		pasteCtx.Current = ctx
		return cancel
	}, p.mine, p.profile, p.running, link.Epoch, link.Phase, turn)

	m.UseEffect(c, func() m.Cleanup {
		if !p.running || link.Phase != core.Connected {
			setFrame(nil)
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		var held atomic.Pointer[desktopRFB]
		go func() {
			conn, err := app.Conn()
			if err != nil {
				setSaid(app.Say(err))
				return
			}
			session, err := desktopDial(ctx, conn, p.profile)
			if err != nil {
				if ctx.Err() == nil {
					setSaid(app.Say(err))
				}
				return
			}
			held.Store(session)
			live.Current.Store(session)
			setSaid("")
			err = session.Run(ctx, setFrame)
			if ctx.Err() != nil {
				return
			}
			live.Current.CompareAndSwap(session, nil)
			session.Close(false)
			if ended, ok := errors.AsType[*desktopEnded](err); ok && ended.reason == "control_taken" {
				// Another viewer took control, and this window keeps watching through a new session.
				setTurn(func(n int) int { return n + 1 })
				return
			}
			setSaid(cmp.Or(app.Say(err), w.T("The desktop image stopped.")))
		}()
		return func() {
			if session := held.Load(); session != nil {
				live.Current.CompareAndSwap(session, nil)
				go func() {
					session.Close(true)
					cancel()
				}()
				return
			}
			cancel()
		}
	}, p.profile, p.running, link.Epoch, link.Phase, turn)

	// point returns the desktop pixel under a mouse event on an image drawn cols by rows cells.
	point := func(ev *m.MouseEvent, cols, rows int) (int, int) {
		session := live.Current.Load()
		if session == nil || cols <= 0 || rows <= 0 {
			return 0, 0
		}
		width, height := session.Size()
		return (2*ev.LocalX + 1) * width / (2 * cols), (2*ev.LocalY + 1) * height / (2 * rows)
	}

	var picture m.Node
	switch {
	case frame != nil && box.W > 0 && box.H > 0:
		cols, rows := m.AspectFitCells(frame, box.W, box.H, handle.Capabilities())
		props := m.Props{ID: desktopScreenID, Style: m.NewStyle().W(cols).H(rows).Fixed()}
		if p.mine {
			props.Key = "mine"
			props.Focusable, props.AutoFocus = true, true
			props.OnFocus = func(*m.FocusEvent) { setFocused(true) }
			props.OnBlur = func(*m.FocusEvent) { setFocused(false) }
			props.OnKeyDown = func(ev *m.KeyEvent) {
				session := live.Current.Load()
				if ev.Matches(desktopLeave) {
					ev.StopPropagation()
					ev.PreventDefault()
					handle.Blur()
					return
				}
				mods, key, ok := desktopKeysyms(ev)
				if session == nil || !ok {
					return
				}
				ev.StopPropagation()
				ev.PreventDefault()
				for _, mod := range mods {
					session.Key(mod, true)
				}
				session.Key(key, true)
				session.Key(key, false)
				for n := len(mods) - 1; n >= 0; n-- {
					session.Key(mods[n], false)
				}
			}
			props.OnPaste = func(ev *m.PasteEvent) {
				session := live.Current.Load()
				ctx := pasteCtx.Current
				if session == nil || ctx == nil || !mineRef.Load() {
					return
				}
				ev.StopPropagation()
				ev.PreventDefault()
				// The text goes to the desktop key by key in the background, so a long paste keeps the window answering while it types.
				text := ev.Text
				go func() {
					typed := 0
					for _, r := range text {
						if typed >= 10000 || ctx.Err() != nil || !mineRef.Load() || live.Current.Load() != session {
							break
						}
						typed++
						key := desktopRune(r)
						switch r {
						case '\n':
							key = desktopReturn
						case '\r':
							continue
						case '\t':
							key = desktopTabKey
						}
						session.Key(key, true)
						session.Key(key, false)
					}
				}()
			}
			mouse := func(ev *m.MouseEvent) {
				session := live.Current.Load()
				if session == nil {
					return
				}
				ev.StopPropagation()
				ev.PreventDefault()
				x, y := point(ev, cols, rows)
				bit := byte(0)
				switch ev.Button {
				case m.MouseLeft:
					bit = 1
				case m.MouseMiddle:
					bit = 2
				case m.MouseRight:
					bit = 4
				}
				switch ev.Action {
				case m.MousePress:
					handle.SetFocus(desktopScreenID)
					buttons.Current |= bit
					session.Press(buttons.Current, x, y)
				case m.MouseRelease:
					if bit == 0 {
						buttons.Current = 0
					} else {
						buttons.Current &^= bit
					}
					session.Press(buttons.Current, x, y)
				case m.MouseMove, m.MouseDrag:
					session.Pointer(buttons.Current, x, y)
				case m.MouseWheelUp, m.MouseWheelDown, m.MouseWheelLeft, m.MouseWheelRight:
					var wheel byte
					switch ev.Action {
					case m.MouseWheelUp:
						wheel = 8
					case m.MouseWheelDown:
						wheel = 16
					case m.MouseWheelLeft:
						wheel = 32
					case m.MouseWheelRight:
						wheel = 64
					}
					session.Press(buttons.Current|wheel, x, y)
					session.Press(buttons.Current, x, y)
				}
			}
			props.OnMouseDown, props.OnMouseUp, props.OnMouseMove, props.OnWheel = mouse, mouse, mouse, mouse
		}
		picture = m.Image(frame, m.GraphicsAuto, props)
	case said != "":
		picture = m.Text(said, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord).AlignText(m.TextCenter))
	case p.running:
		picture = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Connecting to the desktop")})
	}
	hint, ink := w.T("You are watching. Take control to use the desktop."), th.FGSecondary
	switch {
	case p.mine && focused:
		hint, ink = w.T("Your keys and the mouse go to the desktop. Press %s to leave it.", desktopLeave), th.Primary
	case p.mine:
		hint = w.T("You have control. Click or focus the desktop to type on it.")
	}
	var again m.Node
	if said != "" && p.running {
		again = m.Button(m.ButtonProps{ID: "desktop-live-again", Label: w.T("Connect again"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() {
				setSaid("")
				setTurn(func(n int) int { return n + 1 })
			}})
	}
	return m.Col(m.Props{Style: kit.Fill().GapAll(1)},
		m.Box(m.Props{Ref: measure, Style: m.NewStyle().WPct(100).Flex(1).MinH(0).Justify(m.JustifyCenter).Align(m.AlignCenter)}, picture),
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
			m.Text(hint, kit.Line().FGColor(ink).Flex(1).MinW(0)),
			again,
		),
	)
})
