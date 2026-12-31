package speak

import (
	"context"
	"errors"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// useReading gives the desk one voice that reads aloud.
func useReading(c *state.Ctx, l *link.Link, chat thread.Chat, d *desk) {
	d.reading = link.Task(c, link.Job[string, struct{}]{Name: "Read aloud",
		Run: func(ctx context.Context, w *icebath.Client, text string, _ func(struct{})) (link.Outcome, error) {
			words := spoken(text)
			if words == "" {
				return link.Outcome{Tone: link.Note, Said: "There are no words to read in it, only code."}, nil
			}
			sink, err := d.sound.play()
			if err != nil {
				return link.Outcome{}, err
			}
			if talks := l.Conversation(); talks != nil {
				// The conversation hears the speaker, so it is told that this is not the person.
				if talks.Playing(true) == nil {
					defer func() { _ = talks.Playing(false) }()
				}
			}
			run, err := w.ReadAloud(ctx, words, icebath.SpeechOptions{Profile: link.In(ctx, chat.Profile), Session: chat.ID, Sink: sink, Speaker: d.device.Get().Speaker})
			if err == nil {
				<-run.Done()
				err = run.Err()
			}
			if ctx.Err() != nil {
				return link.Outcome{}, nil
			}
			if declined, ok := errors.AsType[*icebath.DeclinedError](err); ok {
				return link.Outcome{Tone: link.Broke, Said: declined.Error(), Detail: declined.About}, nil
			}
			return link.Outcome{}, err
		}})

	// A text asked for while another is read waits until that one is quiet.
	next, setNext := state.UseState(c, "")
	d.read = func(text string) {
		if d.reading.Pending() {
			setNext(text)
			d.reading.Cancel()
			return
		}
		d.reading.Run(text)
	}
	d.quiet = func() {
		setNext("")
		d.reading.Cancel()
	}
	state.UseEffect(c, func() state.Cleanup {
		if next != "" && !d.reading.Pending() {
			setNext("")
			d.reading.Run(next)
		}
		return nil
	}, state.On(next, d.reading.Pending()))
}
