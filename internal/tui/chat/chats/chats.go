// Package chats lists the conversations and does things with them.
//
// [Chats] answers which conversation needs the person. [Recap] says what happened in this one. [Begin] is what an empty conversation
// shows, and [Lost] is the line about replies the server lost. Lost is on screen as long as the conversation is, so it also keeps what
// goes with that: Alt+L, the read mark and the conversation this window showed last.
package chats

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Chats is the panel of every conversation.
func Chats() element.Node { return panel() }

// Recap is the panel that sums up this conversation.
func Recap() element.Node { return recap() }

// Begin is what an empty conversation shows: what needs the person, the last conversation and the recent ones.
func Begin() element.Node { return begin() }

// Lost says that a reply was lost when the server stopped, and offers to continue or discard it.
func Lost() element.Node { return element.Fragment(keeper(), lost()) }

// spot names a conversation this client remembers.
type spot struct {
	Profile string `json:"profile,omitempty"`
	ID      string `json:"id,omitempty"`
}

// useLast is a hook that binds the conversation the window showed last, which the client keeps on this computer for each server.
func useLast(c *state.Ctx) state.Binding[spot] {
	server := state.Use(c, state.Use(c, link.Current).Server())
	all := link.Keep(c, "chat.last", map[string]spot{})
	key := server.Name() + "/" + server.Profile
	return state.Bind(all.Get()[key], func(at spot) {
		next := map[string]spot{key: at}
		for name, was := range all.Get() {
			if name != key {
				next[name] = was
			}
		}
		all.Set(next)
	})
}

// useSeen is a hook that binds until when the person has read each conversation, for what happened since. The newest ones are kept.
func useSeen(c *state.Ctx) state.Binding[map[string]time.Time] {
	return link.Keep(c, "chat.seen", map[string]time.Time{})
}

// seenMost is how many conversations the client remembers the last visit of.
const seenMost = 200

// saw returns seen with the visit of a conversation, without the oldest ones beyond [seenMost].
func saw(seen map[string]time.Time, id string, at time.Time) map[string]time.Time {
	next := map[string]time.Time{id: at}
	for name, when := range seen {
		if name != id {
			next[name] = when
		}
	}
	for len(next) > seenMost {
		oldest := ""
		for name, when := range next {
			if oldest == "" || when.Before(next[oldest]) {
				oldest = name
			}
		}
		delete(next, oldest)
	}
	return next
}

// keeper draws nothing. While a conversation is on screen it marks it as read once for each new activity, and remembers it.
var keeper = component.View(func(c *state.Ctx) element.Node {
	chat, l := state.Use(c, thread.Current), state.Use(c, link.Current)
	open := ui.Can("Conversations", "alt+l", func() {
		if chat.Panel == thread.Chats {
			chat.Hide()
		} else {
			chat.Show(thread.Chats, "")
		}
	})
	open.Global = true
	ui.UseCommands(c, open)

	useNotices(c)
	last := useLast(c)
	keep := state.UseEffectEvent(c, func() {
		if at := (spot{chat.Profile, chat.ID}); chat.ID != "" && last.Get() != at {
			last.Set(at)
		}
	})
	state.UseEffect(c, func() state.Cleanup { keep(); return nil }, state.On(chat.Profile, chat.ID))

	// The person reads what is on screen, so the visit ends when the conversation leaves it.
	seen := useSeen(c)
	leave := state.UseEffectEvent(c, func(id string) {
		if id != "" {
			seen.Set(saw(seen.Get(), id, time.Now()))
		}
	})
	state.UseEffect(c, func() state.Cleanup { return func() { leave(chat.ID) } }, state.On(chat.ID))

	entries := 0
	if now, has := chat.Now(); has {
		entries = len(now.Entries())
	}
	read := link.Task(c, link.Job[spot, struct{}]{Name: "Mark the conversation as read", Run: func(ctx context.Context, w *icebath.Client, at spot, _ func(struct{})) (link.Outcome, error) {
		session, err := w.Reread(at.ID, link.In(ctx, at.Profile))(ctx)
		if err != nil || !session.GetUnread() {
			// A conversation that is gone, such as one just deleted, has no mark to set, and the page says what became of it.
			return link.Outcome{}, nil
		}
		_, err = w.MarkSession(ctx, session, &sessionsv1.MarkRequest{Read: true, Profile: link.In(ctx, at.Profile), RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	busy := chat.Busy()
	mark := state.UseEffectEvent(c, func() {
		if chat.ID != "" && entries > 0 && !busy && l.Here().Connected {
			read.Run(spot{chat.Profile, chat.ID})
		}
	})
	state.UseEffect(c, func() state.Cleanup { mark(); return nil }, state.On(chat.ID, chat.Profile, entries, busy))
	return nil
})

// useNotices is a hook that tells the person what the store has to say, such as that it set a damaged file aside. The server gives each
// sentence to a window once.
func useNotices(c *state.Ctx) {
	l := state.Use(c, link.Current)
	server := state.Use(c, l.Server())
	read := link.Do(c, link.Act[int]{Name: "Read the notices of the session store", Call: func(ctx context.Context, conn link.Conn, _ int) (link.Outcome, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Notices(ctx, &sessionsv1.NoticesRequest{RequestId: rand.Text()})
		if all := got.GetNotices(); len(all) > 0 {
			l.Tell(link.Notice{ID: "store", Tone: link.Broke, Title: "Notice from the server", Body: strings.Join(all, "\n")})
		}
		return link.Outcome{}, err
	}})
	state.UseEffect(c, func() state.Cleanup {
		if server.Connected {
			read.Run(server.Join)
		}
		return nil
	}, state.On(server.Join, server.Profile, server.Connected))
}

// useLatest is a hook that returns what was read last from this server for this profile. A reading with other keys, such as with the
// archived ones, starts from nothing, and a list that went away for that moment would lose the place and the focus of the person in it.
func useLatest[T any](c *state.Ctx, d link.Data[T]) (T, bool) {
	join := state.Use(c, state.Use(c, link.Current).Server()).Join
	last := state.UseRef(c, struct {
		value T
		has   bool
		join  int
	}{})
	if value, has := d.Value(); has || last.Current.join != join {
		last.Current.value, last.Current.has, last.Current.join = value, has, join
	}
	return last.Current.value, last.Current.has
}

// named returns the name of a conversation.
func named(s *sessionsv1.Session) string {
	for _, name := range []string{s.GetTitle(), s.GetFirstBranchMessage(), s.GetPreview()} {
		if name = oneLine(name); name != "" {
			return name
		}
	}
	return "Untitled conversation"
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// moment returns when something was in as few cells as say it: the time of day for today, or for a row under the heading of its day, and
// the date otherwise.
func moment(words *lang.Language, at *timestamppb.Timestamp, now time.Time, dated bool) string {
	if at == nil {
		return ""
	}
	when := at.AsTime().Local()
	switch {
	case dated || sameDay(when, now):
		return words.Clock(when)
	case when.Year() == now.Year():
		return words.DayMonth(when)
	}
	return words.MonthYear(when)
}

func sameDay(a, b time.Time) bool { return a.Format(time.DateOnly) == b.Format(time.DateOnly) }

// day returns the heading of the day something happened on.
func day(words *lang.Language, at, now time.Time) string {
	at = at.Local()
	switch {
	case sameDay(at, now):
		return "Today"
	case sameDay(at, now.AddDate(0, 0, -1)):
		return "Yesterday"
	case at.After(now.AddDate(0, 0, -6)):
		return words.Day(at)
	case at.Year() == now.Year():
		return words.DayMonth(at)
	}
	return words.Date(at)
}

// folderOf returns the short name of the folder a conversation works in.
func folderOf(s *sessionsv1.Session) string {
	folder := strings.TrimRight(s.GetWorkspace(), `/\`)
	if folder == "" {
		folder = strings.TrimRight(s.GetDirectory(), `/\`)
	}
	if folder == "" {
		return ""
	}
	return filepath.Base(filepath.FromSlash(folder))
}

// tilde writes a path of this computer with ~ for the home folder.
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rest, inside := strings.CutPrefix(path, home); inside && (rest == "" || os.IsPathSeparator(rest[0])) {
		return "~" + rest
	}
	return path
}

// count writes a number with its noun.
func count(words *lang.Language, n int, one, many string) string {
	if n == 1 {
		return words.Number(n) + " " + one
	}
	return words.Number(n) + " " + many
}
