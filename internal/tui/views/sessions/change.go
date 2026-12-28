package sessions

import (
	"context"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Reasons why the session store refuses a request, limited to those the user can resolve here.
const (
	refusedBusy    = "session_busy"                  // A session has running or waiting work
	refusedUnknown = "unknown_execution"             // A turn stopped without a known outcome
	refusedPinned  = "session_pinned"                // A session to delete is pinned
	refusedApart   = "runtime_coordination_required" // The store does not have a receipt for the session, for example because it was imported
)

// changes returns the actions for a stored session. Their keys do not clash with the surrounding view's keys. Each action calls done
// after its change.
func changes(env *kit.Env, s *sessionsv1.Session, done func()) []kit.Action {
	mark := func(said string, request *sessionsv1.MarkRequest) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			request.RequestId = newRequest()
			if _, err := env.Client.MarkSession(ctx, s, request); err != nil {
				return err
			}
			env.Done(said)
			done()
			return nil
		}
	}
	// flip returns the unset action when a mark is on, and the set action when it is off.
	flip := func(key string, on bool, set, unset kit.Action) kit.Action {
		a := set
		if on {
			a = unset
		}
		a.Key = key
		return a
	}
	yes, no := new(true), new(false)
	return []kit.Action{
		{Label: kit.T("Rename"), Key: "e", Do: func() { rename(env, s, done) }},
		flip("p", s.GetPinned(),
			kit.Action{Label: kit.T("Pin"), Run: mark(kit.T("The session is pinned"), &sessionsv1.MarkRequest{Pinned: yes})},
			kit.Action{Label: kit.T("Unpin"), Run: mark(kit.T("The session is unpinned"), &sessionsv1.MarkRequest{Pinned: no})}),
		flip("a", s.GetArchived(),
			kit.Action{Label: kit.T("Archive"), Run: mark(kit.T("The session is archived"), &sessionsv1.MarkRequest{Archived: yes})},
			kit.Action{Label: kit.T("Unarchive"), Run: mark(kit.T("The session is unarchived"), &sessionsv1.MarkRequest{Archived: no})}),
		flip("h", s.GetHidden(),
			kit.Action{Label: kit.T("Hide"), Run: mark(kit.T("The session is hidden"), &sessionsv1.MarkRequest{Hidden: yes})},
			kit.Action{Label: kit.T("Unhide"), Run: mark(kit.T("The session is visible again"), &sessionsv1.MarkRequest{Hidden: no})}),
		flip("u", !s.GetUnread(),
			kit.Action{Label: kit.T("Mark read"), Run: mark(kit.T("The session is read"), &sessionsv1.MarkRequest{Read: true})},
			kit.Action{Label: kit.T("Mark unread"), Run: mark(kit.T("The session is unread"), &sessionsv1.MarkRequest{Unread: true})}),
		{Label: kit.T("Branch"), Key: "b", Do: func() { branch(env, s, 0) }},
		{Label: kit.T("Delete"), Key: "d", Tone: style.Danger, Do: func() { remove(env, s, done) }},
	}
}

// rename asks for a session's new title.
func rename(env *kit.Env, s *sessionsv1.Session, done func()) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Rename the session"), Label: kit.T("Title"), Value: s.GetTitle(), Yes: kit.T("Rename"),
		Submit: func(ctx context.Context, title string) error {
			_, err := env.Client.RenameSession(ctx, s, &sessionsv1.RenameRequest{Title: title, RequestId: newRequest()})
			if err != nil {
				return err
			}
			env.Done(kit.T("The session is renamed"))
			done()
			return nil
		},
	})
}

// branch copies a session into a new session and shows the copy in the chat. If before is not zero, the copy ends right before the
// message with that ID.
func branch(env *kit.Env, s *sessionsv1.Session, before int64) {
	hint := kit.T("The branch gets every message in this session and continues separately. Without a title, it gets this session's title and a number.")
	if before > 0 {
		hint = kit.T("The branch gets every message before the one you chose. Without a title, it gets this session's title and a number.")
	}
	env.Prompt(kit.Prompt{
		Title: kit.T("Branch the session"), Label: kit.T("Branch title"), Hint: hint, Optional: true, Yes: kit.T("Branch"),
		Submit: func(ctx context.Context, title string) error {
			request := &sessionsv1.BranchRequest{Title: title, Before: before, RequestId: newRequest()}
			made, err := env.Client.BranchSession(ctx, s, request)
			if refusal, ok := icebath.RefusalOf(err); ok && refusal.Session.GetReason() == refusedApart {
				// The server keeps a receipt for the branch only if the original session has a receipt too. Without a receipt, the
				// request must not have an ID.
				request.RequestId = ""
				made, err = env.Client.BranchSession(ctx, s, request)
			}
			if err != nil {
				return err
			}
			env.Done(kit.T("The branch is ready"))
			env.OpenSession(made.GetSession().GetId(), made.GetSession().GetProfile())
			return nil
		},
	})
}

// remove deletes a session after a confirmation. If something blocks the deletion, a second question explains the problem and offers to
// resolve it.
func remove(env *kit.Env, s *sessionsv1.Session, done func()) {
	title := kit.T("Delete the session")
	// Pinned sessions below this session are kept until the user agrees to delete them. If the chosen session itself is pinned, the
	// first question already mentions it.
	first := &sessionsv1.DeleteRequest{KeepPinned: !s.GetPinned()}
	question := kit.T("Delete \"%s\" with its messages, continuations and subagents? This cannot be undone.", titleOf(s))
	if s.GetPinned() {
		question = kit.T("\"%s\" is pinned. Delete it anyway, with its messages, continuations and subagents? This cannot be undone.",
			titleOf(s))
	}
	var try func(ctx context.Context, request *sessionsv1.DeleteRequest) error
	try = func(ctx context.Context, request *sessionsv1.DeleteRequest) error {
		request.RequestId = newRequest()
		gone, err := env.Client.DeleteSession(ctx, s, request)
		if err == nil {
			env.Notify(style.Success, title, kit.N(len(gone.GetIds()), "%d session was deleted.", "%d sessions were deleted.", len(gone.GetIds())))
			done()
			for _, id := range gone.GetIds() {
				if id == env.Session().ID {
					// The chat's session is gone, so the chat starts over.
					env.NewSession()
					break
				}
			}
			return nil
		}
		refusal, ok := icebath.RefusalOf(err)
		if !ok || refusal.Session == nil {
			return err
		}
		next := &sessionsv1.DeleteRequest{KeepPinned: request.GetKeepPinned(), ClearBlockers: request.GetClearBlockers()}
		var ask, yes string
		switch reason := refusal.Session.GetReason(); {
		case reason == refusedPinned && request.GetKeepPinned():
			next.KeepPinned = false
			ask = kit.T("A pinned session continues this session or was started by it. Delete all of them anyway?")
			yes = kit.T("Delete pinned sessions too")
		case (reason == refusedBusy || reason == refusedUnknown) && !request.GetClearBlockers():
			next.ClearBlockers = true
			ask = kit.T("%s Remove the waiting messages, give up the lost replies, and then delete the session?", refusal.Message)
			if id := refusal.Session.GetSessionId(); id != "" && id != s.GetId() {
				ask += "\n\n" + kit.T("The blocking session is %s.", id)
			}
			yes = kit.T("Clear and delete")
		default:
			return err
		}
		env.Confirm(kit.Confirmation{
			Title: title, Body: ask, Yes: yes, Tone: style.Danger,
			Run: func(ctx context.Context) error { return try(ctx, next) },
		})
		return nil
	}
	env.Confirm(kit.Confirmation{
		Title: title, Body: question, Tone: style.Danger,
		Run: func(ctx context.Context) error { return try(ctx, first) },
	})
}

// newRequest returns a new request ID. The server carries out a request only once per ID, even if it is sent several times.
func newRequest() string {
	return uuid.NewString()
}
