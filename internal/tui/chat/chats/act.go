package chats

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// naming is a new name for a conversation.
type naming struct {
	session *sessionsv1.Session
	title   string
}

// flag is a mark to set on a conversation or to take off it.
type flag struct {
	session *sessionsv1.Session
	what    string // "pinned", "archived" or "unread".
	on      bool
}

// removal is a conversation to delete, and why the server refused to when what blocks it has to be cleared first.
type removal struct {
	session *sessionsv1.Session
	blocked string
}

// deeds are the changes the list makes to a conversation.
type deeds struct {
	open   link.Doing[target, struct{}]
	rename link.Doing[naming, struct{}]
	mark   link.Doing[flag, struct{}]
	branch link.Doing[*sessionsv1.Session, struct{}]
	remove link.Doing[removal, struct{}]
	force  link.Doing[removal, struct{}]
	copy   link.Doing[spot, struct{}]
	id     func(*sessionsv1.Session)
}

// target is a conversation to open, at a message of it when a search found one.
type target struct {
	profile, id string
	message     int64
}

// blocks are the reasons of a refused delete that DeleteRequest.clear_blockers clears.
var blocks = []string{"session_busy", "unknown_execution"}

// conflicts are the reasons of a change that was refused because the conversation changed since it was read.
var conflicts = []string{"revision_conflict", "stale_generation"}

// settled makes a change to a conversation. One that works changes all the time, so the change goes again when another came in between,
// a few times more than the SDK repeats it.
func settled[T any](change func() (T, error)) (T, error) {
	const more = 4
	done, err := change()
	for range more {
		if refusal, ok := icebath.RefusalOf(err); !ok || !slices.Contains(conflicts, refusal.Session.GetReason()) {
			break
		}
		done, err = change()
	}
	return done, err
}

// useDeeds is a hook that gives the list its changes. changed runs after each.
func useDeeds(c *state.Ctx, changed func()) deeds {
	chat, l, program := state.Use(c, thread.Current), state.Use(c, link.Current), state.Use(c, app.Current)
	var d deeds
	gone := func(ids []string) {
		if chat.ID != "" && slices.Contains(ids, chat.ID) {
			chat.Open("", "")
		}
	}
	erase := func(ctx context.Context, w *icebath.Client, s *sessionsv1.Session, clear bool) error {
		done, err := settled(func() (*sessionsv1.DeleteResponse, error) {
			return w.DeleteSession(ctx, s, &sessionsv1.DeleteRequest{Profile: s.GetProfile(), RequestId: rand.Text(), KeepPinned: true, ClearBlockers: clear})
		})
		gone(done.GetIds())
		if refusal, ok := icebath.RefusalOf(err); ok && slices.Contains(blocks, refusal.Session.GetReason()) {
			return link.Outcome{Tone: link.Broke, Said: plainly(refusal, s), Err: err}
		}
		return err
	}

	// A search finds messages in earlier parts of a conversation too, so what opens is always its newest part.
	d.open = link.Do(c, link.Act[target]{Name: "Open the conversation", Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
		at, err := sessionsv1connect.NewSessionServiceClient(conn).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: t.id, Profile: t.profile, Tip: true})
		if err == nil {
			chat.OpenAt(at.GetSession().GetProfile(), at.GetSession().GetId(), t.message)
		}
		return link.Outcome{}, err
	}})
	d.rename = link.Task(c, link.Job[naming, struct{}]{Name: "Rename the conversation", Inline: true, Done: func(naming, link.Outcome) { changed() },
		Run: func(ctx context.Context, w *icebath.Client, n naming, _ func(struct{})) (link.Outcome, error) {
			_, err := settled(func() (*sessionsv1.RenameResponse, error) {
				return w.RenameSession(ctx, n.session, &sessionsv1.RenameRequest{Title: n.title, Profile: n.session.GetProfile(), RequestId: rand.Text()})
			})
			return link.Outcome{}, err
		}})
	d.mark = link.Task(c, link.Job[flag, struct{}]{Name: "Change the conversation", Done: func(flag, link.Outcome) { changed() },
		Run: func(ctx context.Context, w *icebath.Client, f flag, _ func(struct{})) (link.Outcome, error) {
			request := &sessionsv1.MarkRequest{Profile: f.session.GetProfile()}
			switch f.what {
			case "pinned":
				request.Pinned = &f.on
			case "archived":
				request.Archived = &f.on
			case "unread":
				request.Unread, request.Read = f.on, !f.on
			}
			_, err := settled(func() (*sessionsv1.MarkResponse, error) {
				request.RequestId = rand.Text()
				return w.MarkSession(ctx, f.session, request)
			})
			return link.Outcome{}, err
		}})
	d.branch = link.Task(c, link.Job[*sessionsv1.Session, struct{}]{Name: "Branch the conversation", Done: func(*sessionsv1.Session, link.Outcome) { changed() },
		Run: func(ctx context.Context, w *icebath.Client, s *sessionsv1.Session, _ func(struct{})) (link.Outcome, error) {
			made, err := thread.Branch(ctx, w, s, 0)
			if err != nil {
				return link.Outcome{}, err
			}
			chat.Open(made.GetProfile(), made.GetId())
			return link.Did("This is the branch " + named(made) + ". The conversation it came from stays as it is."), nil
		}})
	d.force = link.Task(c, link.Job[removal, struct{}]{Name: "Delete the conversation", Done: func(removal, link.Outcome) { changed() },
		Ask: func(r removal) *link.Question {
			return &link.Question{Title: "Clear what blocks it, then delete it?", Yes: "Clear and delete", Danger: true,
				Text: r.blocked + "\n\nIts queued messages are taken out and its lost replies are discarded first."}
		},
		Run: func(ctx context.Context, w *icebath.Client, r removal, _ func(struct{})) (link.Outcome, error) {
			return link.Outcome{}, erase(ctx, w, r.session, true)
		}})
	d.remove = link.Task(c, link.Job[removal, struct{}]{Name: "Delete the conversation", Done: func(removal, link.Outcome) { changed() },
		Ask: func(r removal) *link.Question {
			return &link.Question{Title: "Delete " + named(r.session) + "?", Yes: "Delete", Danger: true,
				Text: "The conversation goes for good, with everything it continued in and its subagents. Export it first to keep a copy."}
		},
		Run: func(ctx context.Context, w *icebath.Client, r removal, _ func(struct{})) (link.Outcome, error) {
			err := erase(ctx, w, r.session, false)
			if refusal, ok := icebath.RefusalOf(err); ok && slices.Contains(blocks, refusal.Session.GetReason()) {
				d.force.Run(removal{r.session, plainly(refusal, r.session)})
				return link.Outcome{}, nil
			}
			return link.Outcome{}, err
		}})
	d.copy = useCopy(c)
	d.id = func(s *sessionsv1.Session) {
		notice := link.Notice{ID: "copied", Tone: link.Good, Title: "Copied the ID", Body: s.GetId()}
		if err := program.Clipboard().Write(s.GetId()); err != nil {
			notice = link.Notice{ID: "copied", Tone: link.Broke, Title: "The ID could not be copied", Body: s.GetId() + "\n" + err.Error()}
		}
		l.Tell(notice)
	}
	return d
}

// plainly returns why a delete was refused, with the name of the conversation in the place of its ID.
func plainly(refusal *icebath.Refusal, s *sessionsv1.Session) string {
	id := refusal.Session.GetSessionId()
	if id == "" {
		return refusal.Message
	}
	name := "\"" + named(s) + "\""
	if id != s.GetId() {
		name = "A conversation under " + name
	}
	return strings.ReplaceAll(refusal.Message, "Session "+id, name)
}

// commands are what can be done with a conversation. The first one runs for Enter.
func (d deeds) commands(r row, rename, export func(row), unfold func(string)) []ui.Command {
	pin, archive, read := "Pin", "Archive", "Mark as unread"
	if r.GetPinned() {
		pin = "Unpin"
	}
	if r.GetArchived() {
		archive = "Take out of the archive"
	}
	if r.GetUnread() {
		read = "Mark as read"
	}
	open := ui.Can("Open", "", func() { d.open.Run(target{r.GetProfile(), r.GetId(), r.hit.GetId()}) })
	_, open.Busy = d.open.On()
	all := []ui.Command{open}
	if r.below > 0 {
		label := "Show its finished subagents"
		if r.open {
			label = "Hide its finished subagents"
		}
		all = append(all, ui.Can(label, "s", func() { unfold(r.key) }))
	}
	return append(all,
		ui.Can("Rename", "r", func() { rename(r) }),
		ui.Do(pin, "p", d.mark, flag{r.Session, "pinned", !r.GetPinned()}),
		ui.Do(archive, "a", d.mark, flag{r.Session, "archived", !r.GetArchived()}),
		ui.Do(read, "u", d.mark, flag{r.Session, "unread", !r.GetUnread()}),
		ui.Do("Branch", "b", d.branch, r.Session),
		ui.Can("Export", "e", func() { export(r) }),
		ui.Do("Copy the conversation", "c", d.copy, spot{r.GetProfile(), r.GetId()}),
		ui.Can("Copy its ID", "y", func() { d.id(r.Session) }),
		ui.Do("Delete", "d", d.remove, removal{session: r.Session}))
}

// toned returns the tone of a line the server says about a task.
func toned(t sessionsv1.Tone) link.Tone {
	return map[sessionsv1.Tone]link.Tone{sessionsv1.Tone_TONE_GOOD: link.Good, sessionsv1.Tone_TONE_WARN: link.Warned, sessionsv1.Tone_TONE_BAD: link.Broke}[cmp.Or(t, sessionsv1.Tone_TONE_GOOD)]
}
