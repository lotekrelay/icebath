package speak

import (
	"context"
	"errors"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// standby is the wake listener of this window while no voice conversation runs.
type standby struct {
	begun  bool                  // The person agreed to it, where it had to be asked.
	run    *icebath.WakeListener // Nil until the server armed it.
	arming *speechv1.Arming      // The phrase, the engine and whose microphone listens.
	heard  int                   // Counts the times it heard the phrase.
}

// turnOn is what the person agrees to before the wake word of the profile goes on.
var turnOn = link.Question{Title: "Turn the wake word on?", Yes: "Turn on",
	Text: "The wake word is off in this profile. Turning it on keeps a microphone open that listens for the phrase, here and in the other icebath clients of the profile."}

// useStandby gives the desk the wake listener: it waits for the phrase, starts voice when it hears it, and makes room for whatever else
// needs the microphone.
func useStandby(c *state.Ctx, chat thread.Chat, d *desk) {
	d.standby = link.Task(c, link.Job[bool, standby]{Name: "Wait for the wake phrase",
		Ask: func(persist bool) *link.Question {
			if !persist {
				return nil
			}
			return new(turnOn)
		},
		Run: func(ctx context.Context, w *icebath.Client, persist bool, tell func(standby)) (link.Outcome, error) {
			now := standby{begun: true}
			tell(now)
			defer tell(standby{}) // The next run starts with a question, which the listener of this one has no part in.
			source, err := d.sound.hear(d.device.Get().Microphone)
			if err != nil {
				return link.Outcome{}, err
			}
			events := make(chan *speechv1.Armed, 16)
			run, err := w.ListenForWake(ctx, icebath.WakeOptions{Profile: link.In(ctx, chat.Profile), Session: chat.ID, Persist: persist, Source: source,
				Events: func(e *speechv1.Armed) {
					select {
					case events <- e:
					case <-ctx.Done():
					}
				}})
			if refused, ok := errors.AsType[*icebath.WakeRefusal](err); ok {
				return link.Outcome{Tone: link.Broke, Said: refused.Error()}, nil
			}
			if err != nil {
				return link.Outcome{}, err
			}
			now.run, now.arming = run, run.Arming()
			tell(now)
			for {
				select {
				case e := <-events:
					if started := e.GetStarted(); started != nil {
						now.arming = started
					}
					if e.GetDetected() != nil {
						now.heard++
					}
					tell(now)
				case <-run.Done():
					if ctx.Err() != nil {
						return link.Outcome{}, nil
					}
					if err := run.Err(); err != nil {
						return link.Outcome{}, err
					}
					return stopped(run.Stopped()), nil
				}
			}
		}})
	d.pausing = link.Do(c, link.Act[bool]{Name: "Pause the wake word", Call: func(ctx context.Context, _ link.Conn, on bool) (link.Outcome, error) {
		run := d.standby.State().run
		if run == nil {
			return link.Outcome{}, nil
		}
		if on {
			return link.Outcome{}, run.Pause(ctx)
		}
		return link.Outcome{}, run.Resume(ctx)
	}, Done: func(on bool, _ link.Outcome) { d.told.Update(func(t told) told { t.asleep = on; return t }) }})

	waits, now := d.standby.Pending() && d.standby.State().run != nil, state.Use(c, d.told)
	heard := d.standby.State().heard
	answered := state.UseRef(c, 0) // The phrase counts once, also when the person comes back to the page, which runs the effect again.
	wake := state.UseEffectEvent(c, func() {
		was := answered.Current
		if answered.Current = 0; waits {
			answered.Current = heard
		}
		if !waits || heard == 0 || heard == was {
			return
		}
		// The server pauses the listener at each detection.
		d.told.Update(func(t told) told { t.asleep, t.lent = true, true; return t })
		if !d.voice.On && !d.opening.Pending() {
			d.begin(woken)
		}
	})
	state.UseEffect(c, func() state.Cleanup { wake(); return nil }, state.On(waits, heard))

	// Voice and dictation need the microphone, so the listener pauses for them and goes on afterwards.
	busy := d.voice.On || d.writing.Pending() || d.opening.Pending()
	still := state.UseDebounce(c, busy, linger)
	lend := state.UseEffectEvent(c, func() {
		switch {
		case !waits || d.pausing.Pending():
		case busy && !now.asleep:
			d.told.Update(func(t told) told { t.lent = true; return t })
			d.pausing.Run(true)
		case !busy && !still && now.asleep && now.lent:
			d.told.Update(func(t told) told { t.lent = false; return t })
			d.pausing.Run(false)
		}
	})
	state.UseEffect(c, func() state.Cleanup { lend(); return nil }, state.On(waits, busy, still, now.asleep, now.lent, d.pausing.Pending()))
	state.UseEffect(c, func() state.Cleanup {
		if !waits {
			d.told.Update(func(t told) told { t.asleep, t.lent = false, false; return t })
		}
		return nil
	}, state.On(waits))
}

// stopped says why the server ended the listener.
func stopped(end *speechv1.Unarmed) link.Outcome {
	switch end.GetReason() {
	case "failed":
		return link.Outcome{Tone: link.Broke, Said: "The wake word stopped, because its microphone failed and did not come back.", Next: "Check the microphone, then start it again."}
	case "replaced":
		return link.Outcome{Tone: link.Note, Said: "Another window took the wake word over."}
	}
	return link.Outcome{}
}
