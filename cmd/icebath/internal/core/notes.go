package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"

	"github.com/lotekrelay/icebath/v2"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Tone says how a notice, a row or a badge is meant.
type Tone uint8

const (
	// ToneInfo is neutral news
	ToneInfo Tone = iota
	// ToneGood says something worked
	ToneGood
	// ToneWarn asks for attention
	ToneWarn
	// ToneError says something failed
	ToneError
)

// Note is one notice the client tells the user.
type Note struct {
	// Seq orders the notices, and is set by Notify
	Seq uint64
	// Tone says how the notice is meant
	Tone Tone
	// Title is a short heading, in the window's language
	Title string
	// Text is the sentence to show, already in the window's language when a server wrote it
	Text string
	// Key replaces an earlier notice with the same key while it shows, empty to never replace one
	Key string
}

// notesKept is how many notices the store keeps for a window that reads them late.
const notesKept = 32

// Notify tells the user note.
func (a *App) Notify(note Note) {
	note.Text = strings.TrimSpace(note.Text)
	if note.Text == "" && note.Title == "" {
		return
	}
	a.mu.Lock()
	a.notes++
	note.Seq = a.notes
	a.mu.Unlock()
	a.Notes.Update(func(notes []Note) []Note {
		next := append(append(make([]Note, 0, len(notes)+1), notes...), note)
		if len(next) > notesKept {
			next = next[len(next)-notesKept:]
		}
		return next
	})
}

// Fail tells the user that the action named by title failed with err, and stays quiet when the window itself ended the call.
func (a *App) Fail(title string, err error) {
	if err == nil || a.ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, icebath.ErrMoved) {
		return
	}
	a.Notify(Note{Tone: ToneError, Title: title, Text: a.Say(err)})
}

// Said returns the sentence an error says: the server's own words for a refusal, and the error's text otherwise.
func Said(err error) string {
	if err == nil {
		return ""
	}
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Message != "" {
		return refusal.Message
	}
	var failed *connect.Error
	if errors.As(err, &failed) && failed.Message() != "" {
		return failed.Message()
	}
	return err.Error()
}

// Say returns the sentence an error says, in the window's language: the server's own words for a refusal, and the translation of
// an error the client made itself.
func (a *App) Say(err error) string {
	if err == nil {
		return ""
	}
	if _, refused := errors.AsType[*connect.Error](err); !refused {
		if _, own := errors.AsType[*lang.Error](err); own {
			return a.Words.Get().Error(err)
		}
	}
	return Said(err)
}

// Code returns the status code a server refused a call with, and CodeUnknown for any other error.
func Code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

// Act is one thing a slash command that ran on the server asks the window to show.
type Act struct {
	// Seq orders the actions, and is set as the action arrives
	Seq uint64
	// Kind says what to show: a view, a settings section, a setting or a widget
	Kind slashv1.UiActionKind
	// Target is the view, the section key, the setting key or the widget key
	Target string
	// Argument narrows the view, or is the argument passed to the widget when it opens
	Argument string
	// Extension is the extension that serves the widget
	Extension string
}

// actsKept is how many actions the store keeps for a window that reads them late.
const actsKept = 8

// Act does what action asks: it opens a link itself and passes every other action to the window.
func (a *App) Act(action *slashv1.UiAction) {
	if action == nil || action.GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_UNSPECIFIED {
		return
	}
	if action.GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION {
		go func() {
			if _, err := icebath.OpenAction(a.ctx, action, nil); err != nil {
				a.Fail(a.Words.Get().T("Open link"), err)
			}
		}()
		return
	}
	a.mu.Lock()
	a.acts++
	act := Act{Seq: a.acts, Kind: action.GetKind(), Target: action.GetTarget(), Argument: action.GetArgument(), Extension: action.GetExtension()}
	a.mu.Unlock()
	a.Acts.Update(func(acts []Act) []Act {
		next := append(append(make([]Act, 0, len(acts)+1), acts...), act)
		if len(next) > actsKept {
			next = next[len(next)-actsKept:]
		}
		return next
	})
}

// topics fans the server's change signals out to the views that list what changed.
type topics struct {
	mu   sync.Mutex
	next int
	subs map[int]topicSub
}

// topicSub is one view that listens for changes.
type topicSub struct {
	topics []string
	fn     func()
}

// Changed calls fn each time something listed under one of topics changed on the server, and each time the stream of changes opened
// again, which covers whatever changed meanwhile. The returned function stops it.
func (a *App) Changed(fn func(), names ...string) func() {
	t := &a.topics
	t.mu.Lock()
	if t.subs == nil {
		t.subs = map[int]topicSub{}
	}
	t.next++
	id := t.next
	t.subs[id] = topicSub{topics: names, fn: fn}
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		delete(t.subs, id)
		t.mu.Unlock()
	}
}

// signal tells every view that listens for topic, and every view at all when topic is empty.
func (a *App) signal(topic string) {
	t := &a.topics
	t.mu.Lock()
	var due []func()
	for _, sub := range t.subs {
		if topic == "" || len(sub.topics) == 0 || slices.Contains(sub.topics, topic) {
			due = append(due, sub.fn)
		}
	}
	t.mu.Unlock()
	for _, fn := range due {
		fn()
	}
}

// Call runs fn with the window's connection and a context that ends when the window closes. The client bounds each call by the kind
// of call it is, so fn sets no time limit.
func Call[T any](a *App, fn func(ctx context.Context, conn Conn) (T, error)) (T, error) {
	conn, err := a.Conn()
	if err != nil {
		var zero T
		return zero, err
	}
	return fn(a.ctx, conn)
}
