package core

import (
	"context"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// Sessions is the window's list of the profile's stored sessions.
type Sessions struct {
	// Rows are the sessions as trees: a branch follows the session it came from. Pinned sessions come first, then sessions a live
	// process keeps open, then the rest by newest activity
	Rows []*sessionsv1.Session
	// Live are the sessions the server runs right now, by session ID
	Live map[string]*agentv1.LiveSession
	// Loaded says the list was read at least once
	Loaded bool
	// Archived says archived sessions exist that the list leaves out
	Archived bool
	// More says the profile has more sessions than the list shows
	More bool
	// Problem says why the list could not be read, empty when it could
	Problem string
}

// State returns how the session id is doing right now: whether a reply runs in it, and whether it waits for the user.
func (s Sessions) State(id string) (busy, waiting, failed bool) {
	if live := s.Live[id]; live != nil {
		return live.GetBusy(), live.GetWaiting(), live.GetFailed()
	}
	return false, false, false
}

// listed is how many sessions the window lists.
const listed = 300

// listing reads the session list again whenever the server says it changed.
type listing struct {
	woke chan struct{}
}

// wake asks for the list to be read again.
func (l *listing) wake() {
	if l.woke == nil {
		return
	}
	select {
	case l.woke <- struct{}{}:
	default:
	}
}

// run reads the list again whenever it is woken, waiting a moment between reads, until the window closes.
func (l *listing) run(a *App) {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-l.woke:
		}
		a.readSessions()
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// readSessions reads the session list of the window's profile.
func (a *App) readSessions() {
	epoch := a.Link.Get().Epoch
	answer, err := Call(a, func(ctx context.Context, conn Conn) (*sessionsv1.ListResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{
			Tree: true, Picker: true, Limit: listed, IncludeArchived: a.Prefs.Get().Archived, KeepPins: true}})
	})
	if a.Link.Get().Epoch != epoch {
		a.list.wake()
		return
	}
	a.Sessions.Update(func(s Sessions) Sessions {
		if err != nil {
			if a.ctx.Err() == nil {
				s.Problem = Said(err)
			}
			return s
		}
		s.Rows, s.Loaded, s.Problem = answer.GetSessions(), true, ""
		s.Archived, s.More = answer.GetArchived(), answer.GetMore()
		return s
	})
}

// setLive records the sessions the server runs right now.
func (a *App) setLive(live []*agentv1.LiveSession) {
	byID := make(map[string]*agentv1.LiveSession, len(live))
	for _, session := range live {
		byID[session.GetSessionId()] = session
	}
	a.Sessions.Update(func(s Sessions) Sessions {
		s.Live = byID
		return s
	})
}

// ShowArchived lists the archived sessions too, or leaves them out again.
func (a *App) ShowArchived(on bool) {
	a.SetPrefs(func(p *Prefs) { p.Archived = on })
	a.list.wake()
}

// sessions returns the session service on the window's connection.
func (a *App) sessions() (sessionsv1connect.SessionServiceClient, error) {
	conn, err := a.Conn()
	if err != nil {
		return nil, err
	}
	return sessionsv1connect.NewSessionServiceClient(conn), nil
}

// Rename gives session a new title.
func (a *App) Rename(ctx context.Context, session *sessionsv1.Session, title string) error {
	c := a.client.Load()
	if c == nil {
		return ErrOffline
	}
	if _, err := c.RenameSession(ctx, session, &sessionsv1.RenameRequest{Title: title, RequestId: uuid.NewString()}); err != nil {
		return err
	}
	a.list.wake()
	return nil
}

// Mark pins or archives session, leaving each unchanged when nil.
func (a *App) Mark(ctx context.Context, session *sessionsv1.Session, pinned, archived *bool) error {
	c := a.client.Load()
	if c == nil {
		return ErrOffline
	}
	if _, err := c.MarkSession(ctx, session, &sessionsv1.MarkRequest{Pinned: pinned, Archived: archived, RequestId: uuid.NewString()}); err != nil {
		return err
	}
	a.list.wake()
	return nil
}

// Delete deletes session with its continuations and subagents, first clearing what blocks the delete when clear is set. A window that
// shows the session goes to a new conversation.
func (a *App) Delete(ctx context.Context, session *sessionsv1.Session, clear bool) error {
	c := a.client.Load()
	if c == nil {
		return ErrOffline
	}
	answer, err := c.DeleteSession(ctx, session, &sessionsv1.DeleteRequest{RequestId: uuid.NewString(), ClearBlockers: clear})
	if err != nil {
		return err
	}
	shown := a.Shown.Get().ID
	for _, id := range append(answer.GetIds(), session.GetId()) {
		if id == shown && shown != "" {
			a.New()
			break
		}
	}
	a.list.wake()
	return nil
}

// Branch copies session into a new session and shows it. before, when not zero, is the message the copy stops before.
func (a *App) Branch(ctx context.Context, session *sessionsv1.Session, before int64) error {
	c := a.client.Load()
	if c == nil {
		return ErrOffline
	}
	answer, err := c.BranchSession(ctx, session, &sessionsv1.BranchRequest{Before: before, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	a.list.wake()
	if id := answer.GetSession().GetId(); id != "" {
		a.Open(id)
	}
	return nil
}

// Stored returns the store's record for session id, which the fenced changes take.
func (a *App) Stored(ctx context.Context, id string) (*sessionsv1.Session, error) {
	for _, session := range a.Sessions.Get().Rows {
		if session.GetId() == id {
			return session, nil
		}
	}
	service, err := a.sessions()
	if err != nil {
		return nil, err
	}
	answer, err := service.Resolve(ctx, &sessionsv1.ResolveRequest{Ref: id})
	if err != nil {
		return nil, err
	}
	return answer.GetSession(), nil
}

// resume shows the session the window showed last in its folder when that session still runs or waits for the user. Any other start
// shows a new conversation.
func (a *App) resume() {
	last := a.last()
	if last == "" {
		return
	}
	service, err := a.sessions()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	answer, err := service.List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Ids: []string{last}, Tree: true, IncludeArchived: true}})
	if err != nil || len(answer.GetSessions()) == 0 {
		return
	}
	live := answer.GetSessions()[0].GetLive()
	if (live.GetBusy() || live.GetWaiting()) && a.Shown.Get().ID == "" && len(a.Shown.Get().Unsent) == 0 {
		a.Open(last)
	}
}

// Switch moves the window to profile and shows a new conversation there. It refuses a switch that would cut off work that runs on a
// server inside this window.
func (a *App) Switch(ctx context.Context, profile string) error {
	c := a.client.Load()
	if c == nil {
		return ErrOffline
	}
	if err := c.Switch(ctx, profile); err != nil {
		return err
	}
	a.reached(c.Reach(), nil, false)
	a.New()
	a.Sessions.Set(Sessions{})
	a.refresh()
	return nil
}
