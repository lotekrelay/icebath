package kit

import (
	"context"
	"reflect"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Query is the state of a request to the server: the latest answer, and whether a call is running or has failed.
type Query[T any] struct {
	Value   T     // Latest answer. It stays while the next answer loads, and when that call fails.
	Err     error // Error from the latest call
	Pending bool  // A call is running
	Loaded  bool  // There is an answer
	reload  func()
}

// Reload makes the call again. The current answer stays until the new answer arrives.
func (q Query[T]) Reload() {
	if q.reload != nil {
		q.reload()
	}
}

// UseQuery calls fetch and returns its answer as state. It calls fetch again when a value in deps changes, when the window switches
// to another profile or connects to another server, when the server signals that something in a list has changed, and when Reload
// is called. The current answer stays until the next answer arrives, so a view keeps its content while it reloads.
func UseQuery[T any](c *state.Ctx, fetch func(ctx context.Context) (T, error), deps ...any) Query[T] {
	env := Use(c)
	epoch, profile := state.Use(c, env.epoch), state.Use(c, env.profile)
	all := append([]any{epoch, state.Use(c, env.news), profile}, deps...)
	// A reload calls the function from the latest render, which sees the current state.
	latest := state.UseRef(c, fetch)
	latest.Current = fetch
	r := state.UseResource(c, func(ctx context.Context) (T, error) { return latest.Current(ctx) }, state.On(all...))
	got := state.Use(c, r.Result())
	return keep(c, got.Value, got.Err, got.Pending, r.Reload, epoch, profile)
}

// UseStream runs a server stream while the component is mounted and returns the last value it emitted. It restarts when a value in
// deps changes, when the window switches to another profile or connects to another server, and when Reload is called.
func UseStream[T any](c *state.Ctx, run func(ctx context.Context, emit func(T)) error, deps ...any) Query[T] {
	env := Use(c)
	epoch, profile := state.Use(c, env.epoch), state.Use(c, env.profile)
	all := append([]any{epoch, profile}, deps...)
	latest := state.UseRef(c, run)
	latest.Current = run
	r := state.UseStream(c, func(ctx context.Context, emit func(T)) error { return latest.Current(ctx, emit) }, state.On(all...))
	got := state.Use(c, r.Result())
	return keep(c, got.Value, got.Err, got.Pending, r.Reload, epoch, profile)
}

// held is a query's last answer, with its server and profile.
type held[T any] struct {
	value   T
	ok      bool
	epoch   int
	profile string
}

// keep builds a query's state from its resource's current state. A resource starts without an answer each time its dependencies
// change. Until the new answer arrives, the query keeps the previous answer, unless that came from another server or profile. The
// query's Reload always reloads the resource from the latest render, even if the query itself came from an earlier render.
func keep[T any](c *state.Ctx, value T, err error, pending bool, reload func(), epoch int, profile string) Query[T] {
	last := state.UseRef(c, held[T]{})
	again := state.UseRef(c, reload)
	again.Current = reload
	loaded := has(value)
	switch {
	case loaded, !pending && err == nil:
		// The resource has its answer, which can be empty.
		last.Current = held[T]{value: value, ok: loaded, epoch: epoch, profile: profile}
	case last.Current.ok && last.Current.epoch == epoch && last.Current.profile == profile:
		// The call is running or has failed, so the previous answer still shows.
		value, loaded = last.Current.value, true
	}
	return Query[T]{Value: value, Err: err, Pending: pending, Loaded: loaded, reload: func() { again.Current() }}
}

// UseFollow runs one of the client's followers while the component is mounted, and returns the latest answer it delivered. The
// follower reopens its stream automatically after an interruption.
//
//	listed := kit.UseFollow(c, func(ctx context.Context, each func(*cronv1.ListResponse)) *icebath.Follower {
//		return env.Client.FollowCron(ctx, &cronv1.ListRequest{}, each, icebath.FollowOptions{}).Follower
//	})
func UseFollow[T any](c *state.Ctx, follow func(ctx context.Context, each func(*T)) *icebath.Follower, deps ...any) Query[*T] {
	return UseStream(c, func(ctx context.Context, emit func(*T)) error {
		f := follow(ctx, emit)
		if f == nil {
			<-ctx.Done()
			return nil
		}
		err := f.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, deps...)
}

// has reports whether a query has an answer, which is any value except its type's zero value.
func has(v any) bool {
	if v == nil {
		return false
	}
	return !reflect.ValueOf(v).IsZero()
}

// Load shows a query. It renders the answer with render, and until there is an answer it shows a loading line, or the error with a
// retry button. If a later call fails, the error shows above the current answer. The rendered content keeps its position and its
// state through all of these changes.
func Load[R any](q Query[R], render func(value R) element.Node) element.Node {
	var above, content element.Node
	switch {
	case q.Loaded && q.Err != nil:
		above, content = Banner(style.Warning, Said(q.Err)), render(q.Value)
	case q.Loaded:
		content = render(q.Value)
	case q.Err != nil:
		above = Failed(q.Err, q.Reload)
	case q.Pending:
		above = Loading("")
	default:
		content = render(q.Value)
	}
	// There is no box around the two, because the parent of the query lays out the rendered content.
	return element.Fragment(above, content)
}

// Loading shows a spinner with a label. An empty label means "Loading".
func Loading(label string) element.Node {
	if label == "" {
		label = T("Loading")
	}
	return component.Row(component.Props{Padding: style.XY(1, 1)}, component.Spinner(component.SpinnerProps{Label: label}))
}

// Failed shows why something could not be loaded, with a retry button if retry is not nil.
func Failed(err error, retry func()) element.Node {
	var again element.Node
	if retry != nil {
		again = component.Button(component.ButtonProps{
			Label: T("Try again"), Height: 1, OnClick: clicked(retry),
		})
	}
	return component.Card(component.CardProps{
		Title: T("This could not be loaded"), Tone: style.Danger, Elevation: style.Flat, Actions: again,
		Margin: style.XY(1, 1),
	}, component.Text(Said(err)))
}

// Banner is a colored line with a message about the content below it.
func Banner(tone style.Tone, said string) element.Node {
	return component.Box(component.Props{
		Material: style.Tint, Tone: tone, Padding: style.XY(1, 0), FlexShrink: style.Off,
	}, component.Text(said))
}

// Empty shows that there is no content, with the actions that can change that.
func Empty(said string, actions ...Action) element.Node {
	return component.Col(component.Props{Padding: style.XY(2, 1), Gap: 1},
		Quiet(said), Buttons(actions...))
}
