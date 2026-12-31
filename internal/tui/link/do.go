package link

import (
	"cmp"
	"context"
	"errors"
	"io"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/state"
)

// Act is a change a screen makes with one call.
type Act[P any] struct {
	Name   string                                                     // What it does, in sentence case, such as "Apply repair".
	Call   func(ctx context.Context, conn Conn, p P) (Outcome, error) // Makes the call and returns the outcome its response tells.
	Ask    func(p P) *Question                                        // The question to confirm first. Nil, or a nil question, asks nothing.
	Done   func(p P, out Outcome)                                     // Runs once the action worked, usually to reload what the screen shows.
	Inline bool                                                       // The screen shows [Doing.Outcome] beside the control, so it is a notice only once the screen is gone or the window moved on.
}

// Job is long work a screen runs to its end, with progress of type S.
type Job[P, S any] struct {
	Name   string
	Run    func(ctx context.Context, w *icebath.Client, p P, tell func(S)) (Outcome, error) // Runs the work: [Drain] for a stream, or an SDK helper such as Client.SaveBackup.
	Ask    func(p P) *Question
	Done   func(p P, out Outcome)
	Inline bool

	pinned bool // Every call goes through [ConnOf].
}

// Doing is an [Act] or a [Job] a component owns: what runs it, and how the run under way or the last one stands. A second run while one
// is under way does nothing.
type Doing[P, S any] struct {
	run    func(P)
	submit func(context.Context, P) error
	cancel func()
	clear  func()
	now    run[P, S]
}

// run is the state of one run.
type run[P, S any] struct {
	number  int
	pending bool
	on      P
	began   time.Time
	state   S
	over    bool
	outcome Outcome
}

// Run starts the action for p.
func (d Doing[P, S]) Run(p P) { d.run(p) }

// Submit runs the action for p and returns once it is over: nil when it worked, and otherwise its [Outcome] as the error. It is the
// Action of a component.Form, which stays open with what the person typed when it fails. The outcome is never a notice.
func (d Doing[P, S]) Submit(ctx context.Context, p P) error { return d.submit(ctx, p) }

// Cancel stops the run under way.
func (d Doing[P, S]) Cancel() { d.cancel() }

// Pending reports whether a run is under way.
func (d Doing[P, S]) Pending() bool { return d.now.pending }

// On returns what the run under way works on, and false while none is.
func (d Doing[P, S]) On() (P, bool) { return d.now.on, d.now.pending }

// Began is when the run under way or the last one started.
func (d Doing[P, S]) Began() time.Time { return d.now.began }

// State returns the newest progress. A run keeps the state of the one before it until it has progress of its own.
func (d Doing[P, S]) State() S { return d.now.state }

// Outcome returns how the last run went, and false while none ended.
func (d Doing[P, S]) Outcome() (Outcome, bool) { return d.now.outcome, d.now.over }

// Clear forgets the last run, so its outcome and progress no longer show.
func (d Doing[P, S]) Clear() { d.clear() }

// Do is a hook that gives a component one change to make.
//
//	pause := link.Do(c, link.Act[string]{Name: "Pause", Call: func(ctx context.Context, conn link.Conn, why string) (link.Outcome, error) {
//		done, err := pausev1connect.NewPauseServiceClient(conn).Pause(ctx, &pausev1.PauseRequest{Reason: why})
//		return link.Did(done.GetSaid()), err
//	}})
func Do[P any](c *state.Ctx, act Act[P]) Doing[P, struct{}] {
	if act.Call == nil {
		panic("link: the action " + act.Name + " has no call")
	}
	return Task(c, Job[P, struct{}]{Name: act.Name, Ask: act.Ask, Done: act.Done, Inline: act.Inline, pinned: true,
		Run: func(ctx context.Context, w *icebath.Client, p P, _ func(struct{})) (Outcome, error) {
			return act.Call(ctx, ConnOf(ctx, w), p)
		}})
}

// engine runs the actions of one component.
type engine[P, S any] struct {
	link  *Link
	store *state.Store[run[P, S]]

	mu     sync.Mutex
	job    Job[P, S] // The newest job the component rendered.
	seen   bool      // The component is on screen.
	cancel context.CancelFunc
}

// Task is a hook that gives a component long work to run. The work goes on while the page is out of view, and its outcome is a notice
// when the component is gone by then.
func Task[P, S any](c *state.Ctx, job Job[P, S]) Doing[P, S] {
	if job.Run == nil {
		panic("link: the task " + job.Name + " runs nothing")
	}
	l := state.Use(c, Current)
	e := state.UseMemo(c, func() *engine[P, S] {
		return &engine[P, S]{link: l, store: state.NewStore(run[P, S]{})}
	}, state.On(l))
	state.UseLayoutEffect(c, func() state.Cleanup {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.job = job
		return nil
	}, state.OnCommit)
	state.UseLayoutEffect(c, func() state.Cleanup {
		e.show(true)
		return func() { e.show(false) }
	}, state.On(e))
	return Doing[P, S]{run: e.run, submit: e.submit, cancel: e.stop, clear: e.clear, now: state.Use(c, e.store)}
}

// Once runs an action that belongs to the window rather than to a component. Its outcome is a notice.
func Once[P any](l *Link, act Act[P], p P) { Single(l, act)(p) }

// Single returns what runs an action of the window, one run at a time: a second one while the first is under way does nothing. Its
// outcome is a notice.
func Single[P any](l *Link, act Act[P]) func(P) {
	e := &engine[P, struct{}]{link: l, store: state.NewStore(run[P, struct{}]{}), job: Job[P, struct{}]{Name: act.Name, Ask: act.Ask, Done: act.Done, pinned: true,
		Run: func(ctx context.Context, w *icebath.Client, p P, _ func(struct{})) (Outcome, error) {
			return act.Call(ctx, ConnOf(ctx, w), p)
		}}}
	return e.run
}

func (e *engine[P, S]) show(seen bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = seen
}

// shows reports whether the component is there for the person to read what an action started at a place came to. Once the window works at another
// place its pages are made anew, and the one that still stands for a moment takes what it is told along.
func (e *engine[P, S]) shows(at Server) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seen && e.link.Here().Place() == at.Place()
}

func (e *engine[P, S]) stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
}

func (e *engine[P, S]) clear() {
	e.store.Update(func(r run[P, S]) run[P, S] {
		if r.pending {
			return r
		}
		return run[P, S]{number: r.number}
	})
}

// begin claims the engine for a run on p. It returns false while one is under way. The job is the one of the newest drawing, unless asked
// holds the one the person started.
func (e *engine[P, S]) begin(ctx context.Context, p P, asked *Job[P, S]) (context.Context, Job[P, S], bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		return nil, Job[P, S]{}, false
	}
	ctx, e.cancel = context.WithCancel(ctx)
	e.store.Update(func(r run[P, S]) run[P, S] {
		return run[P, S]{number: r.number + 1, pending: true, on: p, began: time.Now(), state: r.state}
	})
	if asked != nil {
		return ctx, *asked, true
	}
	return ctx, e.job, true
}

func (e *engine[P, S]) run(p P) { e.runAt(e.link.onScreen(), p, nil) }

// runAt runs the action where the person started it. asked is the job as it was when they did, for the try after what it needed is there:
// the page can have drawn again since, and the try does what was asked, not what the page would ask now.
func (e *engine[P, S]) runAt(at Server, p P, asked *Job[P, S]) {
	began := time.Now()
	ctx, job, ok := e.begin(e.link.life, p, asked)
	if !ok {
		return
	}
	e.link.spawn(func(context.Context) {
		out := e.perform(ctx, job, at, p, began)
		if !job.Inline || !e.shows(at) {
			e.link.tell(job.Name, out)
		}
	})
}

func (e *engine[P, S]) submit(ctx context.Context, p P) error {
	began, at := time.Now(), e.link.onScreen()
	ctx, job, ok := e.begin(ctx, p, nil)
	if !ok {
		return errors.New("It is still running. Wait for it to finish.")
	}
	if out := e.perform(ctx, job, at, p, began); !out.OK() || errors.Is(out.Err, context.Canceled) {
		if !e.shows(at) {
			e.link.tell(job.Name, out)
		}
		return out
	}
	return nil
}

// perform asks the job's question, runs the job, asks what the server wants confirmed and runs it again, and records the outcome.
// began is when the person started it, which can be a while before a busy computer gets to it.
func (e *engine[P, S]) perform(ctx context.Context, job Job[P, S], at Server, p P, began time.Time) Outcome {
	ctx = context.WithValue(ctx, atKey{}, at)
	tell := func(s S) {
		e.store.Update(func(r run[P, S]) run[P, S] { r.state = s; return r })
	}
	attempt := func(ctx context.Context) Outcome {
		// What works with the whole client works in the window's profile, so it does not start in another one.
		if now := e.link.client.Reach(); now.Server != at.Reach.Server {
			return refused(errServer, nil)
		} else if now.Profile != at.Profile && !job.pinned {
			return refused(errProfile, nil)
		}
		noted, ask := &changes{}, (func(string) *Question)(nil)
		if !Consented(ctx) {
			ask = func(said string) *Question { return noted.question(ctx, ConnOf(ctx, e.link.client), said) }
		}
		out, err := job.Run(context.WithValue(ctx, changesKey{}, noted), e.link.client, p, tell)
		if err != nil {
			of := out.Of // The error does not say which profile the call was for.
			out = refused(err, ask)
			out.Of = cmp.Or(out.Of, of)
		}
		return out
	}
	// confirm runs the job once the person agreed to q, and otherwise returns an outcome that says nothing.
	confirm := func(q Question) Outcome {
		if !e.link.ask(ctx, q, began) {
			return Outcome{Tone: Note, Err: context.Canceled}
		}
		return attempt(context.WithValue(ctx, consentKey{}, true))
	}
	var question *Question
	if job.Ask != nil {
		question = job.Ask(p)
	}
	var out Outcome
	if question != nil {
		out = confirm(*question)
	} else if out = attempt(ctx); out.Ask != nil {
		out = confirm(*out.Ask)
	}
	if out.Need != NeedNone {
		if out.Of == "" && at.Profile != e.link.Here().Profile { // It is missing where the action ran, which the window left.
			out.Of = at.Profile
		}
		e.link.desk.need(Wanted{Need: out.Need, Profile: out.Of, Text: out.Said, Late: e.link.presence.since(began), Retry: func() { e.runAt(at, p, &job) }})
	}
	e.mu.Lock()
	e.cancel()
	e.cancel = nil
	e.store.Update(func(r run[P, S]) run[P, S] { r.pending, r.over, r.outcome = false, true, out; return r })
	done := e.job.Done // Of the newest drawing: what an earlier one reads again can be gone from the screen.
	e.mu.Unlock()
	if out.OK() && !errors.Is(out.Err, context.Canceled) && done != nil {
		done(p, out)
	}
	return out
}

// errEarly is the outcome of a stream that ended before the message that says how it went.
var errEarly = errors.New("The server stopped before it said how this ended. Part of it may be done, so check before you try again.")

// Drain returns the Run of a [Job] that reads a server stream to its end. open opens the stream. step folds each message into the
// progress and returns the outcome with the message that ends the work, and nil with every other. A stream that ends without an outcome
// fails.
//
//	Run: link.Drain(
//		func(ctx context.Context, conn link.Conn, _ struct{}) (icebath.Stream[backupv1.CreateEvent], error) {
//			return backupv1connect.NewBackupServiceClient(conn).Create(ctx, &backupv1.CreateRequest{})
//		},
//		func(_ struct{}, progress float64, event *backupv1.CreateEvent) (float64, *link.Outcome) { ... })
func Drain[P, E, S any](open func(ctx context.Context, conn Conn, p P) (icebath.Stream[E], error),
	step func(p P, progress S, message *E) (S, *Outcome)) func(context.Context, *icebath.Client, P, func(S)) (Outcome, error) {
	if open == nil || step == nil {
		panic("link: a stream needs what opens it and what reads it")
	}
	return func(ctx context.Context, w *icebath.Client, p P, tell func(S)) (Outcome, error) {
		stream, err := open(ctx, ConnOf(ctx, w), p)
		if err != nil {
			return Outcome{}, err
		}
		defer stream.Close()
		var progress S
		var last *Outcome
		for {
			message, err := stream.Receive()
			switch {
			case err != nil && last != nil:
				return *last, nil
			case errors.Is(err, io.EOF):
				return Outcome{}, errEarly
			case err != nil:
				return Outcome{}, err
			}
			var out *Outcome
			if progress, out = step(p, progress, message); out != nil {
				last = out
			}
			tell(progress)
		}
	}
}
