package link

import (
	"context"
	"slices"
	"sync"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/state"
)

// Phase says how something read from the server stands.
type Phase uint8

const (
	Loading Phase = iota // Nothing arrived yet.
	Ready                // The value is current.
	Broken               // The last read failed or the stream broke. A value that arrived before is kept and may be out of date.
	Ended                // The stream ended for good. Err is nil when what it followed is complete.
)

// Data is something read from the server. A screen shows it with ui.Show, which draws every phase, so a failed read can never pass for
// an empty list.
type Data[T any] struct {
	value  T
	has    bool
	phase  Phase
	err    error
	busy   bool
	reload func()
}

// Value returns the latest value, and false while none arrived.
func (d Data[T]) Value() (T, bool) { return d.value, d.has }

// Phase says how the data stands.
func (d Data[T]) Phase() Phase { return d.phase }

// Err is why the read failed, the stream broke or the stream ended.
func (d Data[T]) Err() error { return d.err }

// Refreshing reports whether a newer value is on its way while an earlier one shows.
func (d Data[T]) Refreshing() bool { return d.busy && d.has }

// Reload reads again and keeps the value that shows until the new one arrives.
func (d Data[T]) Reload() {
	if d.reload != nil {
		d.reload()
	}
}

// On is a hook that reads again each time the server says one of topics changed. The topics are those of AgentService.Changes, such as
// "skills" or "cron", and [TopicSessions].
func (d Data[T]) On(c *state.Ctx, topics ...string) Data[T] {
	l := state.Use(c, Current)
	seen := state.Use(c, state.Select(l.topics, func(all map[string]uint64) uint64 {
		n := all[""]
		for _, topic := range topics {
			n += all[topic]
		}
		return n
	}))
	was := state.UseRef(c, seen)
	state.UseEffect(c, func() state.Cleanup {
		if was.Current != seen {
			was.Current = seen
			d.Reload()
		}
		return nil
	}, state.On(seen))
	return d
}

// known is the latest value of something, with what it is a value of: the server, the profile and the keys.
type known[T any] struct {
	value T
	has   bool
	of    []any
}

// useKnown keeps the value that shows for as long as the same thing is read: on the same server, in the same profile and with the same
// keys, whatever starts the reading again. A change of language does, and the server tells its language a moment after the window opens, so
// without this everything on screen would go and come back once, and take the focus with it. A reading that fails leaves the value too, in
// the phase [Broken], so it shows as one that may be out of date and never as the present one.
func useKnown[T any](c *state.Ctx, d Data[T], here Server, keys []any) Data[T] {
	last := state.UseRef(c, known[T]{})
	of := append([]any{here.Join, here.Profile}, keys...)
	if d.has {
		last.Current = known[T]{d.value, true, of}
		return d
	}
	if was := last.Current; was.has && slices.Equal(was.of, of) {
		d.value, d.has = was.value, true
		if d.phase == Loading {
			d.phase, d.busy = Ready, true
		}
	}
	return d
}

// Load reads something once. It reads again when a value in keys changes, when the window works on another server, in another profile
// or in another language, when the server answers again after a failed read, and when the page comes back into view. In another language
// the earlier value shows until the new one arrives. Keys are compared by value, so they are plain values rather than messages.
//
//	jobs := link.Load(c, func(ctx context.Context, conn link.Conn) (*cronv1.StatusResponse, error) {
//		return cronv1connect.NewCronServiceClient(conn).Status(ctx, &cronv1.StatusRequest{})
//	})
func Load[T any](c *state.Ctx, call func(ctx context.Context, conn Conn) (T, error), keys ...any) Data[T] {
	l := state.Use(c, Current)
	here := state.Use(c, l.Server())
	source := state.UseResource(c, func(ctx context.Context) (T, error) { return call(ctx, l.pin(here)) },
		state.On(append([]any{here.key()}, keys...)...))
	got := state.Use(c, source.Result())

	// has tells a value that arrived from the zero value, also while a reload after a failure runs.
	arrived := state.UseRef[*state.Resource[T]](c, nil)
	if !got.Pending && got.Err == nil {
		arrived.Current = source
	}
	d := Data[T]{value: got.Value, has: arrived.Current == source, err: got.Err, busy: got.Pending, reload: source.Reload}
	switch {
	case got.Err != nil:
		d.phase = Broken
	case d.has:
		d.phase = Ready
	}

	// An effect that runs again as the page comes back is the one of the drawing it was made in. What it reads again has to be what shows, which
	// another language or key can have replaced since.
	again := state.UseEffectEvent(c, func(failed bool) {
		if !failed || source.Peek().Err != nil {
			source.Reload()
		}
	})
	shown := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if shown.Current {
			again(false)
		}
		shown.Current = true
		return nil
	}, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		if here.Connected {
			again(true)
		}
		return nil
	}, state.On(here.Connected))
	return useKnown(c, d, here, keys)
}

// feed is what a followed stream handed over so far.
type feed[T any] struct {
	value T
	has   bool
	phase Phase
	err   error
}

// Live follows something the server streams, for as long as the component is mounted. follow runs one of the SDK's followers with opts,
// which it must pass on, hands each value to emit, and returns once the follower ended. The follow starts over when a value in keys
// changes and when the window works on another server, in another profile or in another language.
//
//	stops := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*pausev1.GetResponse), opts icebath.FollowOptions) error {
//		return w.FollowPause(ctx, nil, emit, opts).Wait()
//	})
func Live[T any](c *state.Ctx,
	follow func(ctx context.Context, w *icebath.Client, emit func(T), opts icebath.FollowOptions) error, keys ...any) Data[T] {
	l := state.Use(c, Current)
	here := state.Use(c, l.Server())
	source := state.UseStream(c, func(ctx context.Context, emit func(feed[T])) error {
		var mu sync.Mutex
		var now feed[T]
		tell := func(change func(*feed[T])) {
			mu.Lock()
			defer mu.Unlock()
			change(&now)
			emit(now)
		}
		err := follow(ctx, l.client, func(value T) {
			// A follower opens again in the window's new profile by itself, which can be before the drawing that replaces it.
			if l.client.Reach().Profile != here.Profile {
				return
			}
			tell(func(f *feed[T]) { f.value, f.has, f.phase, f.err = value, true, Ready, nil })
		}, icebath.FollowOptions{Events: func(e icebath.FollowEvent) {
			switch e.Kind {
			case icebath.FollowBroke:
				tell(func(f *feed[T]) { f.phase, f.err = Broken, broke(e.Err) })
			case icebath.FollowOpened, icebath.FollowResumed:
				tell(func(f *feed[T]) {
					if f.has {
						f.phase, f.err = Ready, nil
					}
				})
			}
		}})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tell(func(f *feed[T]) { f.phase, f.err = Ended, err })
		return nil
	}, state.On(append([]any{here.key()}, keys...)...))
	got := state.Use(c, source.Result())
	d := Data[T]{value: got.Value.value, has: got.Value.has, phase: got.Value.phase, err: got.Value.err, reload: source.Reload}
	if got.Err != nil {
		d.phase, d.err = Broken, got.Err
	}
	return useKnown(c, d, here, keys)
}

// follower is what the SDK's typed followers share.
type follower interface {
	Done() <-chan struct{}
	Err() error
}

// LiveOf follows something whose state the SDK's follower holds, such as Client.FollowProcesses. start starts the follower and has it
// call changed for each change. read takes the state from the follower and runs once for changes that arrive together.
//
//	processes := link.LiveOf(c,
//		func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.ProcessesFollower {
//			return w.FollowProcesses(ctx, nil, func(*terminalv1.WatchResponse) { changed() }, opts)
//		}, (*icebath.ProcessesFollower).Processes)
func LiveOf[F follower, T any](c *state.Ctx,
	start func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) F, read func(F) T, keys ...any) Data[T] {
	return Live(c, func(ctx context.Context, w *icebath.Client, emit func(T), opts icebath.FollowOptions) error {
		return watch(func(changed func()) F { return start(ctx, w, changed, opts) }, func(f F) { emit(read(f)) })
	}, keys...)
}

// watch runs a follower that holds its own state and calls each with it after every change, never before the follower exists. It
// returns why the follower ended.
func watch[F follower](start func(changed func()) F, each func(F)) error {
	wake := make(chan struct{}, 1)
	f := start(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	for {
		select {
		case <-wake:
			each(f)
		case <-f.Done():
			select {
			case <-wake:
				each(f)
			default:
			}
			return f.Err()
		}
	}
}
