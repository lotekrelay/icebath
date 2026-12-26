package kit

import (
	"context"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
)

// Load is the data a view read from the server and the state of that read.
type Load[T any] struct {
	// Value is the data as last read, the zero value until the first read ended
	Value T
	// Ready says the data was read at least once
	Ready bool
	// Loading says a read runs right now
	Loading bool
	// Problem says why the last read failed, in the window's language, empty when it worked
	Problem string
	// Reload reads the data again
	Reload func()
}

// loaded is what UseLoad keeps between draws.
type loaded[T any] struct {
	value   T
	ready   bool
	loading bool
	problem string
}

// UseLoad reads data from the server and refreshes when the connection epoch, deps, or watched topics change, or when Reload runs.
// Reloads preserve the last value in place, while epoch or dependency changes clear stale data before loading.
func UseLoad[T any](c *m.Ctx, read func(ctx context.Context, conn core.Conn) (T, error), topics []string, deps ...any) Load[T] {
	app := UseApp(c)
	link := UseLink(c)
	state, setState := m.UseUpdater(c, loaded[T]{loading: true})
	tick, setTick := m.UseUpdater(c, uint64(0))
	reload := m.UseCallback(c, func() { setTick(func(n uint64) uint64 { return n + 1 }) })
	fetch := m.UseEffectEvent(c, read)
	gen := m.UseRef(c, uint64(0))
	query := m.UseMemo(c, func() uint64 {
		gen.Current++
		return gen.Current
	}, append([]any{link.Epoch, link.Phase}, deps...)...)
	lastQuery := m.UseRef(c, uint64(0))
	m.UseEffect(c, func() m.Cleanup {
		changed := lastQuery.Current != query
		lastQuery.Current = query
		if link.Phase != core.Connected {
			if changed {
				setState(func(loaded[T]) loaded[T] { return loaded[T]{loading: true} })
			}
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		setState(func(s loaded[T]) loaded[T] {
			if changed {
				return loaded[T]{loading: true}
			}
			s.loading = true
			return s
		})
		go func() {
			conn, err := app.Conn()
			var value T
			if err == nil {
				value, err = fetch(ctx, conn)
			}
			if ctx.Err() != nil {
				return
			}
			setState(func(s loaded[T]) loaded[T] {
				s.loading = false
				if err != nil {
					s.problem = app.Say(err)
					return s
				}
				s.value, s.ready, s.problem = value, true, ""
				return s
			})
		}()
		return cancel
	}, query, tick)
	m.UseEffect(c, func() m.Cleanup {
		if len(topics) == 0 {
			return nil
		}
		return app.Changed(reload, topics...)
	}, m.OnMount)
	return Load[T]{Value: state.value, Ready: state.ready, Loading: state.loading, Problem: state.problem, Reload: reload}
}

// UseFollow keeps the last value a server stream sent, restarting whenever the connection epoch or deps change.
func UseFollow[T any](c *m.Ctx, start func(ctx context.Context, app *core.App, each func(T)) (stop func()), deps ...any) (T, bool) {
	app := UseApp(c)
	link := UseLink(c)
	type held struct {
		value T
		ready bool
	}
	state, setState := m.UseState(c, held{})
	begin := m.UseEffectEvent(c, start)
	m.UseEffect(c, func() m.Cleanup {
		setState(held{})
		if link.Phase != core.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		stop := begin(ctx, app, func(value T) {
			if ctx.Err() == nil {
				setState(held{value: value, ready: true})
			}
		})
		return func() {
			cancel()
			if stop != nil {
				go stop()
			}
		}
	}, append([]any{link.Epoch, link.Phase}, deps...)...)
	return state.value, state.ready
}

// Run is how a view does something on the server for the user.
type Run struct {
	// Busy says something the view started still runs
	Busy bool
	// Do runs fn in the background. It tells the user under title when fn fails, and calls then when it worked
	Do func(title string, fn func(ctx context.Context, conn core.Conn) error, then ...func())
}

// UseRun returns the way a view does something on the server: in the background, with the user told when it fails.
func UseRun(c *m.Ctx) Run {
	app := UseApp(c)
	busy, setBusy := m.UseUpdater(c, 0)
	do := m.UseCallback(c, func(title string, fn func(ctx context.Context, conn core.Conn) error, then ...func()) {
		setBusy(func(n int) int { return n + 1 })
		go func() {
			defer setBusy(func(n int) int { return max(0, n-1) })
			conn, err := app.Conn()
			if err == nil {
				err = fn(app.Context(), conn)
			}
			if err != nil {
				app.Fail(title, err)
				return
			}
			for _, after := range then {
				after()
			}
		}()
	})
	return Run{Busy: busy > 0, Do: do}
}
