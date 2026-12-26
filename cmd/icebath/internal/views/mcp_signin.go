package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// mcpSigninProps are the parts of the dialog that adds a server or signs in to a server.
type mcpSigninProps struct {
	// Title says what the dialog does
	Title string
	// Profile is the profile the server belongs to, the window's profile when blank
	Profile string
	// Add is the add to run, and Server the server to sign in to when Add is nil
	Add    *mcpv1.AddRequest
	Server string
	// Settings are JSON settings used instead of saved settings, or empty to use saved settings
	Settings string
	// Again asks the user again for what a failed add lacked. Nil offers nothing
	Again func(done *mcpv1.AddDone)
	// Done hears that the add or the sign-in ended well, and Close closes the dialog
	Done, Close func()
}

// mcpStep is how far an add or a sign-in has come, which its dialog shows.
type mcpStep struct {
	// login is the last sign-in step that carried a link
	login *mcpv1.LoginEvent
	// relayed says this client hears the browser come back at its own loopback address, and heard says the browser came back
	relayed, heard bool
	// ended says the stream ended, failed says it ended badly, and said is how
	ended, failed bool
	said          string
	// lines are more of what the end said: the checks that refused, a notice, what the server offers
	lines []string
	// done is how an add ended
	done *mcpv1.AddDone
}

// mcpHeld is what a running sign-in shares between its stream, the listener that hears the browser, and its dialog.
type mcpHeld struct {
	mu sync.Mutex
	// id is the sign-in's ID, blank until the server gives it
	id string
	// catch hears the browser come back, nil when this client does not listen
	catch *icebath.LoopbackCatch
	// opened is the last link opened in the browser
	opened string
	// ended says the sign-in ended, so closing the dialog cancels nothing
	ended bool
}

// signin returns the sign-in's ID.
func (h *mcpHeld) signin() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.id
}

// name keeps the sign-in's ID.
func (h *mcpHeld) name(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.id = id
}

// hold keeps catch as the listener that hears the browser, and stops the previous one.
func (h *mcpHeld) hold(catch *icebath.LoopbackCatch) {
	h.mu.Lock()
	before := h.catch
	h.catch = catch
	h.mu.Unlock()
	if before != nil {
		_ = before.Close()
	}
}

// address returns the address the listener hears the browser at, blank when no listener runs.
func (h *mcpHeld) address() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.catch.Address()
}

// open reports whether link differs from the link opened last, and keeps it as that link.
func (h *mcpHeld) open(link string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.opened == link {
		return false
	}
	h.opened = link
	return true
}

// end marks the sign-in ended and stops the listener.
func (h *mcpHeld) end() {
	h.mu.Lock()
	h.ended = true
	h.mu.Unlock()
	h.hold(nil)
}

// stop stops the listener and, when the sign-in has not ended, returns its ID for the server to cancel.
func (h *mcpHeld) stop() string {
	h.hold(nil)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ended {
		return ""
	}
	return h.id
}

// mcpSignin runs an add or a sign-in and shows it: the link to open with its code, a field for pasting the address where the browser
// ended up, and how it ended. Closing it while it runs cancels the sign-in, and an add the server then undoes.
var mcpSignin = m.Component(func(c *m.Ctx, p mcpSigninProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	win := m.UseWindowSize(c)
	flow, setFlow := m.UseState(c, p.Add.GetFlow())
	step, setStep := m.UseUpdater(c, mcpStep{})
	pasted, setPasted := m.UseState(c, "")
	pasteSaid, setPasteSaid := m.UseState(c, "")
	pasteFailed, setPasteFailed := m.UseState(c, false)
	sending, setSending := m.UseState(c, false)
	held := m.UseRef[*mcpHeld](c, nil)
	life := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		h := &mcpHeld{}
		held.Current = h
		setStep(func(mcpStep) mcpStep { return mcpStep{} })
		go mcpFollow(ctx, app, w, p, flow, h, nav.Link, setStep)
		return func() {
			cancel()
			if signin := h.stop(); signin != "" {
				go func() {
					cancelCtx, done := context.WithTimeout(app.Context(), 5*time.Second)
					defer done()
					conn, err := app.Conn()
					if err == nil {
						_, _ = mcpService(conn).CancelLogin(cancelCtx, &mcpv1.CancelLoginRequest{Id: signin, Profile: p.Profile})
					}
				}()
			}
		}
	}, flow)

	send := func() {
		text := strings.TrimSpace(pasted)
		if text == "" || sending || held.Current == nil {
			return
		}
		signin := held.Current.signin()
		ctx := life.Current
		if ctx == nil {
			ctx = app.Context()
		}
		setSending(true)
		go func() {
			conn, err := app.Conn()
			if err == nil {
				_, err = mcpService(conn).Callback(ctx, &mcpv1.CallbackRequest{Id: signin, Pasted: text, Profile: p.Profile, RequestId: uuid.NewString()})
			}
			if ctx.Err() != nil {
				return
			}
			setSending(false)
			if err != nil {
				setPasteFailed(true)
				setPasteSaid(app.Say(err))
				return
			}
			setPasteFailed(false)
			setPasteSaid(w.T("Sent. The server is finishing sign-in."))
			setPasted("")
		}()
	}

	rows := make([]m.Node, 0, 12)
	login := step.login
	switch {
	case step.ended:
		ink := th.Success
		if step.failed {
			ink = th.Error
		}
		rows = append(rows, m.Text(step.said, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)))
		for _, line := range step.lines {
			rows = append(rows, kit.Quiet(th, line))
		}
	case login != nil:
		link, code := login.GetLink(), login.GetCode()
		rows = append(rows,
			m.Text(w.T("Open this address to sign in:"), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
			kit.Block(th, link),
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				m.Button(m.ButtonProps{ID: "mcp-signin-open", Label: w.T("Open in the browser"), Variant: m.ButtonSolid, Compact: true,
					OnClick: func() { nav.Link(link) }}),
				m.Button(m.ButtonProps{ID: "mcp-signin-copy", Label: w.T("Copy the address"), Variant: m.ButtonFlat, Compact: true,
					OnClick: func() { mcpCopy(app, clip, link, w.T("Copied sign-in URL to clipboard.")) }}),
			))
		if code != "" {
			rows = append(rows,
				m.Text(w.T("Then enter this code there:"), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
				m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
					m.Text(code, kit.Line().Bold().FGColor(th.Primary)),
					m.Button(m.ButtonProps{ID: "mcp-signin-code", Label: w.T("Copy the code"), Variant: m.ButtonFlat, Compact: true,
						OnClick: func() { mcpCopy(app, clip, code, w.T("Copied code to clipboard.")) }})))
		}
		rows = append(rows, kit.Quiet(th, login.GetNote()))
		if code == "" {
			switch {
			case step.heard:
				rows = append(rows, m.Text(w.T("Browser callback received. The server is finishing sign-in."),
					m.NewStyle().FGColor(th.Success).WrapMode(m.WrapWord)))
			case step.relayed:
				rows = append(rows, kit.Quiet(th, w.T("When you approve, your browser returns to your icebath client on this host.")))
			}
			ink := th.FGSecondary
			switch {
			case pasteFailed:
				ink = th.Error
			case pasteSaid != "":
				ink = th.Success
			}
			rows = append(rows,
				m.Text(w.T("If the browser ends on an address it cannot open, copy that address and paste it here:"),
					m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
				m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					m.Input(m.InputProps{ID: "mcp-signin-paste", Value: &pasted, Placeholder: "http://127.0.0.1/...",
						OnChange: func(next string) { setPasted(next); setPasteSaid("") }, OnSubmit: func(string) { send() },
						Style: m.NewStyle().Flex(1).MinW(0)}),
					m.Button(m.ButtonProps{ID: "mcp-signin-send", Label: w.T("Send"), Variant: m.ButtonFlat, Compact: true, Loading: sending,
						Disabled: strings.TrimSpace(pasted) == "", OnClick: send})))
			if pasteSaid != "" {
				rows = append(rows, m.Text(pasteSaid, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)))
			}
		}
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Waiting for you to approve")}))
	default:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Working")}))
	}

	var foot m.Node
	if step.ended {
		// After a failed add, changing what was given is the likely next step, so that button is the main one.
		buttons := []m.Node{m.Spacer()}
		again := step.failed && p.Again != nil && step.done != nil
		if again {
			done := step.done
			buttons = append(buttons, m.Button(m.ButtonProps{ID: "mcp-signin-again", Label: w.T("Change and try again"), Variant: m.ButtonSolid,
				Compact: true, AutoFocus: true, OnClick: func() { p.Close(); p.Again(done) }}))
		}
		look := m.ButtonSolid
		if again {
			look = m.ButtonFlat
		}
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "mcp-signin-close", Label: w.T("Close"), Variant: look, Compact: true,
			AutoFocus: !again, OnClick: p.Close}))
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, buttons...)
	} else {
		buttons := []m.Node{}
		if login != nil {
			other, label := "device", w.T("Use a code instead")
			if login.GetCode() != "" {
				other, label = "browser", w.T("Use the browser instead")
			}
			buttons = append(buttons, m.Button(m.ButtonProps{ID: "mcp-signin-flow", Label: label, Variant: m.ButtonText, Compact: true,
				OnClick: func() { setFlow(other) }}))
		}
		buttons = append(buttons, m.Spacer(), m.Button(m.ButtonProps{ID: "mcp-signin-stop", Label: w.T("Stop"), Variant: m.ButtonFlat,
			Role: m.RoleDanger, Compact: true, OnClick: p.Close}))
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, buttons...)
	}
	return m.Dialog(m.DialogProps{Open: true, Title: p.Title, Width: kit.DialogWidth(win.W, 84), OnClose: p.Close, HideClose: true, Footer: foot},
		m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// mcpFollow runs the add or the sign-in of p with flow, and passes each step to update until it ends or ctx ends. It hears the
// browser come back at a local loopback address when the browser runs here and the server elsewhere, and opens each link
// in a local browser when available.
func mcpFollow(ctx context.Context, app *core.App, w *lang.Language, p mcpSigninProps, flow string, h *mcpHeld, open func(string),
	update func(func(mcpStep) mcpStep)) {
	finish := func(failed bool, said string, lines []string, done *mcpv1.AddDone) {
		if ctx.Err() != nil {
			return
		}
		h.end()
		update(func(s mcpStep) mcpStep {
			s.ended, s.failed, s.said, s.lines, s.done = true, failed, said, lines, done
			return s
		})
		if !failed && p.Done != nil {
			p.Done()
		}
	}
	broke := func(err error) {
		switch {
		case ctx.Err() != nil:
		case errors.Is(err, io.EOF):
			finish(true, w.T("The server stopped before it said how it went."), nil, nil)
		default:
			finish(true, app.Say(err), nil, nil)
		}
	}
	conn, err := app.Conn()
	if err != nil {
		broke(err)
		return
	}
	service := mcpService(conn)
	hear := func(returned string) error {
		signin := h.signin()
		if signin == "" {
			return errors.New(w.T("The sign-in has not started yet."))
		}
		_, err := service.Callback(ctx, &mcpv1.CallbackRequest{Id: signin, Pasted: returned, Profile: p.Profile,
			RequestId: uuid.NewString()})
		if err == nil {
			update(func(s mcpStep) mcpStep {
				s.heard = true
				return s
			})
		}
		return err
	}
	page := func(err error) string {
		if err != nil {
			return w.T("icebath could not take the sign-in: %s", app.Say(err))
		}
		return w.T("icebath has your sign-in. You can close this tab.")
	}
	redirect := ""
	if client := app.Client(); client != nil && !icebath.RemoteShell() && client.BrowserElsewhere(ctx) {
		if catch, err := icebath.ListenLoopback("http://127.0.0.1:0/callback", hear, page); err == nil {
			h.hold(catch)
			redirect = catch.Address()
		}
	}
	take := func(ev *mcpv1.LoginEvent) {
		if id := ev.GetId(); id != "" {
			h.name(id)
		}
		// A sign-in that pins its own return address sends the browser there, so this client listens there instead.
		if back := ev.GetRedirect(); redirect != "" && back != "" && back != h.address() {
			if moved, err := icebath.ListenLoopback(back, hear, page); err == nil {
				h.hold(moved)
			}
		}
		link := ev.GetLink()
		if link == "" {
			return
		}
		relayed := h.address() != ""
		update(func(s mcpStep) mcpStep {
			s.login, s.relayed = ev, relayed
			return s
		})
		if !icebath.RemoteShell() && h.open(link) {
			open(link)
		}
	}
	if p.Add != nil {
		req, _ := proto.Clone(p.Add).(*mcpv1.AddRequest)
		req.Flow, req.ClientRedirect = flow, redirect
		stream, err := service.Add(ctx, req)
		if err != nil {
			broke(err)
			return
		}
		defer stream.Close()
		for {
			ev, err := stream.Receive()
			if err != nil {
				broke(err)
				return
			}
			if login := ev.GetLogin(); login != nil {
				take(login)
			}
			if done := ev.GetDone(); done != nil {
				said, lines := mcpAdded(w, done)
				finish(!done.GetAdded(), said, lines, done)
				return
			}
		}
	}
	stream, err := service.Login(ctx, &mcpv1.LoginRequest{Profile: p.Profile, Name: p.Server, Flow: flow, Settings: p.Settings,
		ClientRedirect: redirect})
	if err != nil {
		broke(err)
		return
	}
	defer stream.Close()
	for {
		ev, err := stream.Receive()
		if err != nil {
			broke(err)
			return
		}
		take(ev)
		if !ev.GetDone() {
			continue
		}
		if failure := ev.GetError(); failure != "" {
			finish(true, failure, nil, nil)
			return
		}
		tools := ev.GetTools()
		said := w.T("Signed in to %s.", p.Server) + " " + w.N(tools, "It offers %d tool.", "It offers %d tools.", tools)
		var lines []string
		if ev.GetNoToken() {
			lines = append(lines, w.T("The sign-in finished without a token, so the server may ask again."))
		}
		if found := ev.GetDiscoveryError(); found != "" {
			lines = append(lines, w.T("The sign-in is kept, but listing its tools failed: %s", found))
		}
		finish(false, said, lines, nil)
		return
	}
}

// mcpAdded says how an add ended: what was saved and what to know about it, or why nothing was saved.
func mcpAdded(w *lang.Language, done *mcpv1.AddDone) (string, []string) {
	name := done.GetName()
	if !done.GetAdded() {
		lines := slices.Clone(done.GetIssues())
		if missing := done.GetMissing(); len(missing) > 0 {
			names := make([]string, 0, len(missing))
			for _, spec := range missing {
				names = append(names, spec.GetName())
			}
			lines = append(lines, w.T("It still needs %s.", w.List(names...)))
		}
		if done.GetClass() == "auth_required" {
			lines = append(lines, w.T("The address asks for a key. Give it when you try again."))
		}
		return cmp.Or(done.GetError(), w.T("%s was not added.", name)), lines
	}
	tools := done.GetTools()
	said := w.T("Added %s.", name)
	switch {
	case !done.GetEnabled():
		said = w.T("Saved %s, turned off.", name)
	case tools > 0:
		said = w.T("Added %s.", name) + " " + w.N(tools, "It offers %d tool.", "It offers %d tools.", tools)
	}
	lines := []string{}
	if notice := done.GetNotice(); notice != "" {
		lines = append(lines, notice)
	}
	lines = append(lines, w.T("New sessions get its tools, and open sessions get them on their next reconnect."))
	return said, lines
}
