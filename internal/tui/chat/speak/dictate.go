package speak

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// writing is a dictation as it runs.
type writing struct {
	run   *icebath.Dictation // Nil until the server opened it.
	words string             // What was heard so far.
	ended bool               // The person stopped talking, so the text is being written down.
	final string             // The text to put into the message field.
}

// useWriting gives the desk writing by voice. The text goes into the message field at the caret, and nothing is sent.
func useWriting(c *state.Ctx, l *link.Link, chat thread.Chat, d *desk) {
	d.writing = link.Task(c, link.Job[struct{}, writing]{Name: "Write by voice",
		Run: func(ctx context.Context, w *icebath.Client, _ struct{}, tell func(writing)) (link.Outcome, error) {
			now := writing{}
			tell(now)
			source, err := d.sound.hear(d.device.Get().Microphone)
			if err != nil {
				return link.Outcome{}, err
			}
			events := make(chan *speechv1.Heard, 64)
			run, err := w.Dictate(ctx, icebath.DictationOptions{Profile: link.In(ctx, chat.Profile), Session: chat.ID, Source: source, Endpoint: true,
				Events: func(e *speechv1.Heard) {
					select {
					case events <- e:
					case <-ctx.Done():
					}
				}})
			if err != nil {
				return link.Outcome{}, err
			}
			now.run = run
			tell(now)
			hear := func(e *speechv1.Heard) {
				if words := e.GetPartial(); words != "" {
					now.words = words
				}
				now.ended = now.ended || e.GetEnded()
				tell(now)
			}
			for going := true; going; {
				select {
				case e := <-events:
					hear(e)
				case <-run.Done():
					going = false
				}
			}
			if ctx.Err() != nil {
				return link.Outcome{}, nil
			}
			if err := run.Err(); err != nil {
				return link.Outcome{}, err
			}
			final := run.Transcript()
			now.final = strings.TrimSpace(final.GetText())
			tell(now)
			return written(final), nil
		}})
	place := state.UseEffectEvent(c, func() {
		text := d.writing.State().final
		if d.writing.Pending() || text == "" {
			return
		}
		d.writing.Clear()
		field := chat.Field.Current
		field.Insert(spaced(chat.Draft.Get().Text, field.Caret().Offset, text))
	})
	state.UseEffect(c, func() state.Cleanup { place(); return nil }, state.On(d.writing.Pending()))

	// A person who leaves the conversation no longer sees that it listens, so the dictation ends there and keeps its text.
	leave := state.UseEffectEvent(c, func() {
		if d.writing.Pending() {
			d.finish(l)
		}
	})
	state.UseEffect(c, func() state.Cleanup { return leave }, state.OnMount)
}

// finish ends the dictation with its text, or drops one that has not started to listen.
func (d desk) finish(l *link.Link) {
	if run := d.writing.State().run; run != nil && d.writing.Pending() {
		complain(l, run.End())
		return
	}
	d.writing.Cancel()
}

// written says how a dictation went, and nothing when its text is there or the person dropped it.
func written(t *speechv1.Transcript) link.Outcome {
	program := t.GetInstall().GetProgram()
	switch {
	case program != "" && t.GetText() != "":
		return link.Outcome{Tone: link.Note, Said: "This was written down without " + program + ", which was not installed.",
			Next: "Install it with /programs install " + program + "."}
	case program != "":
		return link.Outcome{Tone: link.Broke, Said: "Writing by voice needs " + needed(t.GetInstall()) + ", which was not installed.",
			Next: "Install it with /programs install " + program + "."}
	case t.GetText() != "", t.GetError() == "cancelled":
		return link.Outcome{}
	case t.GetEcho():
		return link.Outcome{Tone: link.Note, Said: "Only the speaker was heard, so nothing was written."}
	case t.GetFiltered():
		return link.Outcome{Tone: link.Note, Said: "What was heard sounded like noise, so nothing was written."}
	case t.GetNoSpeech(), t.GetSuccess():
		return link.Outcome{Tone: link.Note, Said: "No speech was heard, so nothing was written."}
	}
	return link.Judge(false, sentence(t.GetError()), "")
}

// spaced returns text with the spaces that keep it apart from the words around the caret.
func spaced(draft string, caret int, text string) string {
	caret = min(max(caret, 0), len(draft))
	if before, _ := utf8.DecodeLastRuneInString(draft[:caret]); caret > 0 && !unicode.IsSpace(before) {
		text = " " + text
	}
	if after, _ := utf8.DecodeRuneInString(draft[caret:]); caret < len(draft) && (unicode.IsLetter(after) || unicode.IsDigit(after)) {
		text += " "
	}
	return text
}

// complain tells the person that a control of voice did not work. One that came after the end asks for nothing.
func complain(l *link.Link, err error) {
	if err != nil && err != icebath.ErrVoiceEnded {
		l.Tell(link.Notice{ID: "voice", Tone: link.Broke, Title: "Voice did not take that", Body: link.Sentence(err)})
	}
}
