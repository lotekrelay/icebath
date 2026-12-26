package views

import (
	"cmp"
	"context"
	"sync"
	"time"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// chatappsHeld is what a followed stream sent last, and why the stream is down while it is.
type chatappsHeld[T any] struct {
	// value is the last answer, nil until the first one arrived
	value *T
	// problem says why the stream broke or ended, empty while it runs
	problem string
}

// chatappsFollow opens a stream with open and passes each its answers, and why the stream is down each time it breaks or ends, for
// kit.UseFollow. It returns what stops the stream.
func chatappsFollow[T any](ctx context.Context, each func(chatappsHeld[T]),
	open func(got func(*T), opts icebath.FollowOptions) (stop func())) (stop func()) {
	var mu sync.Mutex
	var last *T
	down := false
	opts := icebath.FollowOptions{Events: func(event icebath.FollowEvent) {
		if ctx.Err() != nil {
			return
		}
		mu.Lock()
		held, was := last, down
		switch event.Kind {
		case icebath.FollowBroke, icebath.FollowEnded:
			if event.Err == nil {
				mu.Unlock()
				return
			}
			down = true
		case icebath.FollowOpened, icebath.FollowResumed:
			down = false
		}
		now := down
		mu.Unlock()
		switch {
		case now:
			each(chatappsHeld[T]{value: held, problem: core.Said(event.Err)})
		case was:
			each(chatappsHeld[T]{value: held})
		}
	}}
	return open(func(got *T) {
		mu.Lock()
		last, down = got, false
		mu.Unlock()
		each(chatappsHeld[T]{value: got})
	}, opts)
}

// chatappsWhen returns text when cond is true, and nothing otherwise, for a fact a detail pane shows only when it applies.
func chatappsWhen(cond bool, text string) string {
	if cond {
		return text
	}
	return ""
}

// chatappsShown returns node when cond is true, and nothing otherwise, for a part a detail pane shows only when it applies.
func chatappsShown(cond bool, node m.Node) m.Node {
	if cond {
		return node
	}
	return nil
}

// chatappsTime returns the time ts gives in this computer's time zone, and the zero time when ts is nil, invalid or zero.
func chatappsTime(ts *timestamppb.Timestamp) time.Time {
	if ts == nil || !ts.IsValid() || ts.GetSeconds() == 0 && ts.GetNanos() == 0 {
		return time.Time{}
	}
	return kit.At(ts)
}

// chatappsIn returns how long until at in the window's language, such as "in 3 minutes", and nothing when at is the zero time.
func chatappsIn(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	left := time.Until(at)
	if left < time.Minute {
		return w.T("in a moment")
	}
	for _, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute} {
		if left >= unit {
			return w.As("time", "in %s", w.Span(left.Truncate(unit)))
		}
	}
	return w.T("in a moment")
}

// chatappsRevealProps are what a dialog that shows something to use once is drawn from: a key, a code or a link. Its texts are in
// the window's language already.
type chatappsRevealProps struct {
	// title says what the dialog shows, and about says what to do with it
	title, about string
	// value is the key or the code, drawn on the carved surface for the user to copy
	value string
	// facts are named values shown under the value
	facts []kit.Fact
	// link is an address the user opens in a browser, and opened opens it at once when the dialog shows
	link   string
	opened bool
	// check runs when the user presses the main button, and when it fails the dialog stays open and shows its error. Nil only closes
	check func(ctx context.Context) error
	// checking labels the main button, empty for Done
	checking string
	// close closes the dialog
	close func()
}

// chatappsReveal shows a key, a code or a link the user needs once, with buttons that copy it and open it, and checks what the
// user did with it before it closes.
var chatappsReveal = m.Component(func(c *m.Ctx, p chatappsRevealProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	copied, setCopied := m.UseState(c, false)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	m.UseEffect(c, func() m.Cleanup {
		if p.opened && p.link != "" {
			nav.Link(p.link)
		}
		return nil
	}, m.OnMount)
	done := func() {
		if p.check == nil {
			p.close()
			return
		}
		if busy {
			return
		}
		setBusy(true)
		setProblem("")
		go func() {
			if err := p.check(app.Context()); err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.close()
		}()
	}
	rows := make([]m.Node, 0, 4)
	if p.about != "" {
		rows = append(rows, m.Text(p.about, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	if p.value != "" {
		rows = append(rows, kit.Block(th, p.value))
	}
	facts := p.facts
	if p.link != "" {
		facts = append(append([]kit.Fact(nil), facts...), kit.Fact{Name: w.T("Link"), Value: p.link, Code: true})
	}
	if len(facts) > 0 {
		rows = append(rows, kit.Facts(facts))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	buttons := make([]m.Node, 0, 3)
	if p.value != "" {
		label := w.T("Copy")
		if copied {
			label = w.T("Copied")
		}
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "reveal-copy", Label: label, Variant: m.ButtonFlat, Compact: true,
			OnClick: func() {
				clip.Copy(p.value)
				setCopied(true)
			}}))
	}
	if p.link != "" {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "reveal-open", Label: w.T("Open link"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() { nav.Link(p.link) }}))
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "reveal-done", Label: cmp.Or(p.checking, w.As("button", "Done")), Variant: m.ButtonSolid,
		Compact: true, AutoFocus: true, Loading: busy, OnClick: done}))
	return m.Dialog(m.DialogProps{
		Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 84), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})
