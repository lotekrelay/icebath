package programs

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// events is a run's event stream.
type events interface {
	Receive() (*packagesv1.Event, error)
	Close() error
}

// run starts a run on the server as a task that logs its events.
func (d desk) run(title string, start func(ctx context.Context) (events, error)) {
	d.task(title, false, start)
}

// task is like run, but also supports lasting runs, which continue without their stream. The server finishes a run if its request has
// an ID, and sending the same request again waits for that run to finish.
func (d desk) task(title string, lasting bool, start func(ctx context.Context) (events, error)) {
	d.env.Task(kit.Task{Title: title, Done: func(error) { changed() }, Run: func(ctx context.Context, log *kit.Log) error {
		t := &teller{log: log, shown: map[string]bool{}}
		wait := time.Second
		for {
			stream, err := start(ctx)
			if err == nil {
				err = kit.Each(stream, t.event)
			}
			switch {
			case t.done != nil:
				return t.end()
			case ctx.Err() != nil:
				if lasting {
					log.Say(style.Warning, kit.T("The server will finish this install even though you closed its window. The history will show the result."))
				}
				return ctx.Err()
			case !lasting || wait > 16*time.Second || !broken(err):
				if err == nil {
					err = errors.New(kit.T("The connection ended before the run finished. The history shows the result."))
				}
				return err
			}
			log.Say(style.Warning, kit.T("The connection was lost. Reconnecting to the install."))
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			wait *= 2
		}
	}})
}

// broken reports whether an unfinished stream was cut off, rather than refused by the server.
func broken(err error) bool {
	return err == nil || connect.CodeOf(err) == connect.CodeUnavailable
}

// teller writes a run's events to the log as text.
type teller struct {
	log          *kit.Log
	said         []string        // Text already in the log, used to avoid repeating it
	shown        map[string]bool // Failed steps already in the log, by name and log path
	good, failed int             // Number of successful and failed steps
	done         *packagesv1.Done
}

// say cleans text and adds it to the log.
func (t *teller) say(tone style.Tone, text string) {
	text = clean(text)
	t.said = append(t.said, text)
	t.log.Say(tone, text)
}

// told reports whether the log already has a text.
func (t *teller) told(text string) bool {
	text = strings.TrimSuffix(clean(text), ".")
	for _, line := range t.said {
		if strings.Contains(line, text) {
			return true
		}
	}
	return false
}

// event writes an event to the log.
func (t *teller) event(e *packagesv1.Event) {
	switch kind := e.GetKind().(type) {
	case *packagesv1.Event_Line:
		t.say(toneOf(kind.Line.GetTone()), kind.Line.GetText())
	case *packagesv1.Event_Progress:
		p := kind.Progress
		done, total := 0.0, 0.0
		if p.GetStage() == packagesv1.Stage_STAGE_DOWNLOAD {
			done, total = float64(p.GetDone()), float64(p.GetTotal())
		}
		t.log.Progress(clean(p.GetText()), done, total)
	case *packagesv1.Event_Step:
		t.step(kind.Step)
	case *packagesv1.Event_Warning:
		// Most warnings repeat a line that is already in the log.
		if !t.told(kind.Warning) {
			t.say(style.Warning, kind.Warning)
		}
	case *packagesv1.Event_Refusal:
		if !t.told(kind.Refusal) {
			t.say(style.Danger, kind.Refusal)
		}
	case *packagesv1.Event_Done:
		t.done = kind.Done
	}
}

// step logs a step's result unless a line already did. For a failed step, it also shows the end of the step's log.
func (t *teller) step(s *packagesv1.Step) {
	words := s.GetName()
	if s.GetDetail() != "" {
		words = kit.T("%s: %s", s.GetName(), s.GetDetail())
	}
	if s.GetOk() {
		t.good++
		if s.GetDetail() == "" || !t.told(s.GetDetail()) {
			t.say(style.Success, words)
		}
		return
	}
	t.failed++
	t.shown[s.GetName()+"\x00"+s.GetLog()] = true
	if s.GetDetail() == "" || !t.told(s.GetDetail()) {
		t.say(style.Danger, words)
	}
	if tail := clean(s.GetLogTail()); tail != "" {
		t.log.Line(kit.T("The last lines of the %s log:", clean(s.GetName())))
		for _, line := range strings.Split(tail, "\n") {
			t.log.Quiet("  " + line)
		}
	}
	if s.GetLog() != "" {
		t.log.Quiet(kit.T("The complete log is in the history: %s", clean(s.GetLog())))
	}
}

// end logs the run's result, and returns an error if the run failed.
func (t *teller) end() error {
	t.log.Progress("", 0, 0)
	for _, s := range t.done.GetFailed() {
		if !t.shown[s.GetName()+"\x00"+s.GetLog()] {
			t.step(s)
		}
	}
	if t.good+t.failed > 1 {
		ended := kit.N(t.good, "%d step succeeded.", "%d steps succeeded.", t.good)
		if t.failed > 0 {
			ended += " " + kit.N(t.failed, "%d step failed.", "%d steps failed.", t.failed)
		}
		t.log.Line(ended)
	}
	if result := t.done.GetResult(); result != "" && !t.told(result) {
		t.say(style.Success, kit.T("The result is %s.", result))
	}
	if t.done.GetOk() {
		return nil
	}
	if why := clean(t.done.GetError()); why != "" {
		return errors.New(why)
	}
	return errors.New(kit.T("The run did not complete everything you requested. The lines above explain why."))
}

// toneOf returns the display tone for a line's tone.
func toneOf(tone packagesv1.Tone) style.Tone {
	switch tone {
	case packagesv1.Tone_TONE_STEP:
		return style.Primary
	case packagesv1.Tone_TONE_GOOD:
		return style.Success
	case packagesv1.Tone_TONE_WARN:
		return style.Warning
	case packagesv1.Tone_TONE_BAD:
		return style.Danger
	case packagesv1.Tone_TONE_DETAIL:
		return style.Neutral
	}
	return style.ToneAuto
}
