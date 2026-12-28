package programs

import (
	"context"
	"sync/atomic"

	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// answer is the state of a question that the user asks the server on demand.
type answer[R any] struct {
	profile string // The window's profile when the question was asked
	busy    bool
	value   *R
	err     error
}

// ask is a question that takes the server a while to answer, so it is only asked when the user requests it.
type ask[R any] struct {
	now     answer[R]
	profile string
	env     *kit.Env
	set     func(answer[R])
	stop    *atomic.Pointer[context.CancelFunc]
}

// useAsk keeps a question and its answer. The question is canceled when the component unmounts, and its answer is discarded when the
// window switches to another profile.
func useAsk[R any](c *state.Ctx) ask[R] {
	env, profile := kit.Use(c), kit.UseProfile(c)
	now, set := state.UseState(c, answer[R]{})
	stop := state.UseMemo(c, func() *atomic.Pointer[context.CancelFunc] { return &atomic.Pointer[context.CancelFunc]{} }, state.OnMount)
	a := ask[R]{now: now, profile: profile, env: env, set: set, stop: stop}
	state.UseEffect(c, func() state.Cleanup { return a.end }, state.OnMount)
	if now.profile != profile {
		a.now = answer[R]{}
	}
	return a
}

// end cancels the pending question.
func (a ask[R]) end() {
	if stop := a.stop.Swap(nil); stop != nil {
		(*stop)()
	}
}

// put asks the question in the background. It does nothing while an earlier question is pending.
func (a ask[R]) put(work func(ctx context.Context) (*R, error)) {
	if a.now.busy {
		return
	}
	ctx, cancel := context.WithCancel(a.env.Life())
	a.stop.Store(&cancel)
	a.set(answer[R]{profile: a.profile, busy: true})
	go func() {
		value, err := work(ctx)
		if ctx.Err() != nil {
			a.set(answer[R]{})
			return
		}
		cancel()
		a.set(answer[R]{profile: a.profile, value: value, err: err})
	}()
}

// show renders the answer. It shows the idle text before the question is asked, and the busy text while the question is pending.
func (a ask[R]) show(idle, busy string, render func(value *R) element.Node) element.Node {
	var above, content element.Node
	switch {
	case a.now.busy:
		above = kit.Loading(busy)
		content = kit.Buttons(kit.Action{Label: kit.T("Stop"), Do: a.end})
	case a.now.err != nil:
		above = kit.Failed(a.now.err, nil)
	case a.now.value == nil:
		above = kit.Empty(idle)
	default:
		content = render(a.now.value)
	}
	return fill(above, content)
}
