package core

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lotekrelay/icebath/v2"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	browserv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/browser/v1"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
)

// Shown is the session the window shows at one moment. A window that shows a conversation without a session yet has an empty ID.
type Shown struct {
	// ID is the session's ID, empty while the conversation has no session yet
	ID string
	// Seq changes with everything the window shows about the session
	Seq uint64
	// T is the session's transcript, nil until its first event arrived
	T *icebath.Transcript
	// Opening says the session's opening snapshot has not ended yet
	Opening bool
	// Broken says why the session's stream is down while the client opens it again, empty while it is up
	Broken string
	// Gone says why the session can no longer be followed, empty while it can
	Gone string
	// Unsent are the messages on their way to the server that the transcript does not hold yet, oldest first
	Unsent []Unsent
	// Running counts the slash commands on their way to the server
	Running int
	// Taken is the text a rewind dropped, which the window gives back to the user to edit, and TakenSeq changes with each one
	Taken    string
	TakenSeq uint64
	// Lines are the shell commands the user ran beside the conversation, oldest first
	Lines []Line
}

// Unsent is a message the user sent that the transcript does not hold yet.
type Unsent struct {
	// ID tells one message from another
	ID string
	// Text is what the user typed
	Text string
	// At is when the user sent it
	At      time.Time
	afterID int64
}

// Busy reports whether a reply runs or a message is on its way.
func (s Shown) Busy() bool {
	return len(s.Unsent) > 0 || (s.T != nil && s.T.Busy())
}

// frame is how often the window takes a new copy of a busy transcript at most.
const frame = 33 * time.Millisecond

// following is one session the window follows.
type following struct {
	cancel   context.CancelFunc
	follower *icebath.SessionFollower
	codes    *icebath.CodesFollower
	dirty    chan struct{}
}

// stop ends the session's streams without waiting for them.
func (f *following) stop() {
	f.cancel()
}

// current reports whether f is still the session the window shows.
func (a *App) current(f *following) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.shown == f
}

// Open shows the session id, and a new conversation when id is empty.
func (a *App) Open(id string) {
	a.open(id, nil, nil)
}

// New shows a new conversation, which gets its session with its first message.
func (a *App) New() {
	a.open("", nil, nil)
}

// open shows the session id while preserving pending unsent messages and shell lines.
func (a *App) open(id string, unsent []Unsent, lines []Line) {
	c := a.client.Load()
	var f *following
	var ctx context.Context
	if id != "" && c != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(a.ctx)
		f = &following{cancel: cancel, dirty: make(chan struct{}, 1)}
	}
	a.mu.Lock()
	old := a.shown
	a.shown = f
	a.mu.Unlock()
	if old != nil {
		old.stop()
	}
	if f != nil {
		follower := c.FollowSession(ctx, id, icebath.SessionOptions{
			Events: func(ev icebath.SessionEvent) { a.sessionEvent(f, ev) },
			Follow: icebath.FollowOptions{Events: func(ev icebath.FollowEvent) { a.followEvent(f, ev) }},
		})
		codes := c.FollowCodes(ctx, &browserv1.CodesRequest{Session: id}, func(*browserv1.CodeAsk) { a.publishAsks() }, icebath.FollowOptions{})
		a.mu.Lock()
		f.follower = follower
		f.codes = codes
		a.mu.Unlock()
		go a.publish(ctx, f)
	}
	a.Shown.Update(func(s Shown) Shown {
		return Shown{ID: id, Seq: s.Seq + 1, Opening: id != "", Unsent: unsent, TakenSeq: s.TakenSeq, Lines: lines}
	})
	a.remember(id)
	a.publishAsks()
	a.report(false)
	go a.readReady()
	go a.readLines(id)
}

// sessionEvent takes one event from the followed session on the follower's goroutine.
func (a *App) sessionEvent(f *following, ev icebath.SessionEvent) {
	if taken := ev.Applied.Taken; taken != "" && a.current(f) {
		a.Shown.Update(func(s Shown) Shown {
			s.Taken, s.TakenSeq = taken, s.TakenSeq+1
			return s
		})
	}
	if ev.Event.GetState() != nil || ev.Applied.Session != "" {
		go a.readReady()
	}
	select {
	case f.dirty <- struct{}{}:
	default:
	}
}

// followEvent takes what happens to the followed session's stream.
func (a *App) followEvent(f *following, ev icebath.FollowEvent) {
	if !a.current(f) {
		return
	}
	a.Shown.Update(func(s Shown) Shown {
		switch ev.Kind {
		case icebath.FollowBroke:
			s.Broken = Said(ev.Err)
		case icebath.FollowOpened, icebath.FollowResumed, icebath.FollowMoved:
			s.Broken = ""
		case icebath.FollowEnded:
			if ev.Err != nil && a.ctx.Err() == nil {
				s.Gone = Said(ev.Err)
			}
		}
		s.Seq++
		return s
	})
}

// publish gives the window a new copy of the transcript each time it changes, at most once a frame.
func (a *App) publish(ctx context.Context, f *following) {
	pace := time.NewTimer(0)
	defer pace.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.dirty:
		}
		select {
		case <-ctx.Done():
			return
		case <-pace.C:
		}
		transcript := f.follower.Transcript()
		id := f.follower.Session()
		if !a.current(f) {
			return
		}
		moved := false
		a.Shown.Update(func(s Shown) Shown {
			moved = s.ID != id
			s.ID, s.T, s.Seq, s.Opening = id, transcript, s.Seq+1, !transcript.Settled()
			s.Unsent = arrived(s.Unsent, transcript)
			return s
		})
		if moved {
			a.remember(id)
			a.report(false)
		}
		pace.Reset(frame)
	}
}

// arrived returns the messages in unsent that have not appeared in transcript yet.
func arrived(unsent []Unsent, transcript *icebath.Transcript) []Unsent {
	if len(unsent) == 0 {
		return unsent
	}
	entries := transcript.Entries()
	used := make(map[int]bool, len(unsent))
	var left []Unsent
	for _, message := range unsent {
		want := strings.TrimSpace(message.Text)
		held := false
		for i := len(entries) - 1; i >= 0; i-- {
			if used[i] {
				continue
			}
			sent := entries[i].Message
			if sent == nil || sent.GetRole() != sessionsv1.Role_ROLE_USER {
				continue
			}
			if message.afterID != 0 && sent.GetId() != 0 && sent.GetId() <= message.afterID {
				continue
			}
			if at := sent.GetTime(); at != nil && at.AsTime().Before(message.At.Add(-time.Minute)) {
				break
			}
			if strings.TrimSpace(sent.GetText()) == want || strings.TrimSpace(sent.GetSent()) == want {
				used[i] = true
				held = true
				break
			}
		}
		if !held {
			left = append(left, message)
		}
	}
	return left
}

// lastMessageID returns the highest recorded message ID in transcript, or zero if none exists.
func lastMessageID(transcript *icebath.Transcript) int64 {
	if transcript == nil {
		return 0
	}
	var highest int64
	for _, entry := range transcript.Entries() {
		if id := entry.Message.GetId(); id > highest {
			highest = id
		}
	}
	return highest
}

// agent returns the agent service on the window's connection.
func (a *App) agent() (agentv1connect.AgentServiceClient, error) {
	conn, err := a.Conn()
	if err != nil {
		return nil, err
	}
	return agentv1connect.NewAgentServiceClient(conn), nil
}

// Outgoing is one message the user sends.
type Outgoing struct {
	// Text is the message, a slash command, or both
	Text string
	// Media are the images that go with it
	Media []*sessionsv1.Media
	// Shown is the message text the user sees, with a label in place of each long paste Text holds in full. Empty shows Text
	Shown string
	// Known are the client's own slash commands, which the server offers when the message is a command it does not know
	Known []string
}

// Send sends what the user typed to the shown session, which the first message creates. done hears whether it went out, on another
// goroutine, so the window gives the text back to the user when it did not.
func (a *App) Send(out Outgoing, done func(error)) {
	text := strings.TrimSpace(out.Text)
	if text == "" && len(out.Media) == 0 {
		return
	}
	a.mu.Lock()
	f := a.shown
	a.mu.Unlock()
	shown := a.Shown.Get()
	command := strings.HasPrefix(text, "/")
	unsent := Unsent{
		ID:      uuid.NewString(),
		Text:    cmp.Or(strings.TrimSpace(out.Shown), text),
		At:      time.Now(),
		afterID: lastMessageID(shown.T),
	}
	a.Shown.Update(func(s Shown) Shown {
		if s.ID != shown.ID {
			return s
		}
		if command {
			s.Running++
		} else {
			s.Unsent = append(append([]Unsent(nil), s.Unsent...), unsent)
		}
		s.Seq++
		return s
	})
	settle := func(err error) {
		a.Shown.Update(func(s Shown) Shown {
			if s.ID != shown.ID {
				return s
			}
			if command {
				s.Running = max(0, s.Running-1)
			} else if err != nil {
				s.Unsent = without(s.Unsent, unsent.ID)
			}
			s.Seq++
			return s
		})
		if done != nil {
			done(err)
		}
	}
	go func() {
		c := a.client.Load()
		if c == nil {
			settle(ErrOffline)
			return
		}
		request := &agentv1.SendRequest{SessionId: shown.ID, Text: text, Shown: strings.TrimSpace(out.Shown), Media: out.Media,
			Surface: icebath.KindTUI, RequestId: unsent.ID, Known: out.Known}
		if shown.ID == "" {
			request.Start = &agentv1.NewSession{Directory: a.Folder}
			if env, err := c.Environment(a.ctx, ""); err == nil {
				env.Send(request)
			}
		}
		answer, err := agentv1connect.NewAgentServiceClient(c.Conn()).Send(a.ctx, request)
		if err != nil {
			settle(err)
			return
		}
		a.mu.Lock()
		same := a.shown == f
		a.mu.Unlock()
		if id := answer.GetSessionId(); id != "" && id != shown.ID && same && a.Shown.Get().ID == shown.ID {
			a.open(id, a.Shown.Get().Unsent, a.Shown.Get().Lines)
		}
		settle(nil)
		a.Act(answer.GetUiAction())
		if !command {
			a.expire(unsent.ID)
		}
	}()
}

// unsentWait is how long a message that went out stays among the unsent ones when the transcript never shows it as typed.
const unsentWait = 10 * time.Second

// expire drops the unsent message id once the server has had time to show it.
func (a *App) expire(id string) {
	select {
	case <-a.ctx.Done():
		return
	case <-time.After(unsentWait):
	}
	a.Shown.Update(func(s Shown) Shown {
		left := without(s.Unsent, id)
		if len(left) == len(s.Unsent) {
			return s
		}
		s.Unsent = left
		s.Seq++
		return s
	})
}

// without returns unsent without the message id.
func without(unsent []Unsent, id string) []Unsent {
	var left []Unsent
	for _, message := range unsent {
		if message.ID != id {
			left = append(left, message)
		}
	}
	return left
}

// Run runs one slash command line outside the transcript and returns what it said. It runs in the shown session when there is one.
func (a *App) Run(ctx context.Context, line string) (*agentv1.CommandResponse, error) {
	agent, err := a.agent()
	if err != nil {
		return nil, err
	}
	answer, err := agent.Command(ctx, &agentv1.CommandRequest{SessionId: a.Shown.Get().ID, Line: line, Surface: icebath.KindTUI, Folder: a.Folder,
		RequestId: uuid.NewString()})
	if err != nil {
		return nil, err
	}
	if id := answer.GetRenewed(); id != "" {
		a.Open(id)
	}
	return answer, nil
}

// session runs fn for the shown session on its own goroutine and tells the user when it fails under title.
func (a *App) session(title string, fn func(ctx context.Context, agent agentv1connect.AgentServiceClient, id string) error) {
	id := a.Shown.Get().ID
	if id == "" {
		return
	}
	go func() {
		agent, err := a.agent()
		if err == nil {
			err = fn(a.ctx, agent, id)
		}
		a.Fail(title, err)
	}()
}

// Stop stops the reply that runs in the shown session.
func (a *App) Stop() {
	a.session(a.Words.Get().T("Stop"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, id string) error {
		_, err := agent.Stop(ctx, &agentv1.StopRequest{SessionId: id, RequestId: uuid.NewString()})
		return err
	})
}

// Approve allows the approval prompt id for scope, and every pending prompt when id is empty and all is set.
func (a *App) Approve(id string, scope agentv1.ApprovalScope, all bool) {
	a.session(a.Words.Get().T("Approve"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.Approve(ctx, &agentv1.ApproveRequest{SessionId: session, Id: id, Scope: scope, All: all, RequestId: uuid.NewString()})
		return err
	})
}

// Deny refuses the approval prompt id and tells the agent reason.
func (a *App) Deny(id, reason string, all bool) {
	a.session(a.Words.Get().T("Deny"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.Deny(ctx, &agentv1.DenyRequest{SessionId: session, Id: id, Reason: reason, All: all, RequestId: uuid.NewString()})
		return err
	})
}

// Answer answers one question in the batch that waits.
func (a *App) Answer(batch, question string, values []string) {
	a.session(a.Words.Get().T("Answer"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.Answer(ctx, &agentv1.AnswerRequest{SessionId: session, Id: batch, QuestionId: question,
			Answer: &agentv1.Answer{Values: values}, RequestId: uuid.NewString()})
		return err
	})
}

// Dismiss ends the question batch that waits and keeps the answers given so far.
func (a *App) Dismiss(batch string) {
	a.session(a.Words.Get().T("Dismiss"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.Dismiss(ctx, &agentv1.DismissRequest{SessionId: session, Id: batch, RequestId: uuid.NewString()})
		return err
	})
}

// Unqueue removes the queued message id, and every queued message when id is empty.
func (a *App) Unqueue(id string) {
	a.session(a.Words.Get().T("Queue"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		if id == "" {
			_, err := agent.ClearQueue(ctx, &agentv1.ClearQueueRequest{SessionId: session})
			return err
		}
		_, err := agent.RemoveQueued(ctx, &agentv1.RemoveQueuedRequest{SessionId: session, Id: id, RequestId: uuid.NewString()})
		return err
	})
}

// Steer passes the queued message id to the running reply at its next step.
func (a *App) Steer(id string) {
	a.session(a.Words.Get().T("Queue"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.SteerQueued(ctx, &agentv1.SteerQueuedRequest{SessionId: session, Id: id, RequestId: uuid.NewString()})
		return err
	})
}

// Unhold sends the queued messages the session holds back.
func (a *App) Unhold() {
	a.session(a.Words.Get().T("Queue"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.ReleaseQueue(ctx, &agentv1.ReleaseQueueRequest{SessionId: session, RequestId: uuid.NewString()})
		return err
	})
}

// Detach drops the staged attachment id, and every staged attachment when id is empty.
func (a *App) Detach(id string) {
	a.session(a.Words.Get().T("Attachment"), func(ctx context.Context, agent agentv1connect.AgentServiceClient, session string) error {
		_, err := agent.Detach(ctx, &agentv1.DetachRequest{SessionId: session, Id: id, All: id == ""})
		return err
	})
}

// resizer coalesces rapid window resize events into a single debounced RPC.
type resizer struct {
	mu          sync.Mutex
	timer       *time.Timer
	session     string
	cols, rows  int
	sentSession string
	sentCols    int
	sentRows    int
}

func (r *resizer) stop() {
	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.mu.Unlock()
}

// resizeDebounce delays resize RPCs briefly so dragging the window border sends one update.
const resizeDebounce = 80 * time.Millisecond

// Resize tells the shown session the size of the view that shows its command output.
func (a *App) Resize(columns, rows int) {
	if columns <= 0 || rows <= 0 {
		return
	}
	shown := a.Shown.Get()
	if shown.T == nil || !shown.T.State().GetMine() {
		return
	}
	if state := shown.T.State(); int(state.GetColumns()) == columns && int(state.GetRows()) == rows {
		return
	}
	a.resize.mu.Lock()
	if a.resize.sentSession == shown.ID && a.resize.sentCols == columns && a.resize.sentRows == rows && a.resize.timer == nil {
		a.resize.mu.Unlock()
		return
	}
	a.resize.session, a.resize.cols, a.resize.rows = shown.ID, columns, rows
	if a.resize.timer != nil {
		a.resize.timer.Reset(resizeDebounce)
	} else {
		a.resize.timer = time.AfterFunc(resizeDebounce, a.flushResize)
	}
	a.resize.mu.Unlock()
}

func (a *App) flushResize() {
	if a.ctx.Err() != nil {
		return
	}
	a.resize.mu.Lock()
	id, cols, rows := a.resize.session, a.resize.cols, a.resize.rows
	a.resize.timer = nil
	a.resize.mu.Unlock()
	if id == "" || a.Shown.Get().ID != id {
		return
	}
	agent, err := a.agent()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	if _, err := agent.Resize(ctx, &agentv1.ResizeRequest{SessionId: id, Columns: int32(cols), Rows: int32(rows)}); err == nil {
		a.resize.mu.Lock()
		a.resize.sentSession, a.resize.sentCols, a.resize.sentRows = id, cols, rows
		a.resize.mu.Unlock()
	}
}

// SetModel moves the shown session to model at provider. When the window's conversation has no session yet, it moves the sessions the
// profile starts instead. confirm carries the token a first refusal asked the user to confirm with.
func (a *App) SetModel(ctx context.Context, provider, model, confirm string) (string, error) {
	agent, err := a.agent()
	if err != nil {
		return "", err
	}
	answer, err := agent.SetModel(ctx, &agentv1.SetModelRequest{SessionId: a.Shown.Get().ID, Provider: provider, Model: model, Confirm: confirm})
	if err != nil {
		return "", err
	}
	go a.readReady()
	return answer.GetSaid(), nil
}

// SetEffort sets the shown session's reasoning effort. When the window's conversation has no session yet, it sets the effort for the
// sessions the profile starts instead.
func (a *App) SetEffort(ctx context.Context, effort string) (string, error) {
	agent, err := a.agent()
	if err != nil {
		return "", err
	}
	answer, err := agent.SetEffort(ctx, &agentv1.SetEffortRequest{SessionId: a.Shown.Get().ID, Effort: effort, Clear: effort == ""})
	if err != nil {
		return "", err
	}
	go a.readReady()
	return answer.GetSaid(), nil
}

// Edit replaces the shown session's message with text, drops everything after it and starts the reply to it.
func (a *App) Edit(ctx context.Context, message int64, text string) error {
	agent, err := a.agent()
	if err != nil {
		return err
	}
	_, err = agent.Edit(ctx, &agentv1.EditRequest{SessionId: a.Shown.Get().ID, MessageId: message, Text: text, RequestId: uuid.NewString()})
	return err
}

// Parting asks what keeps running in the sessions the window has open, before the window closes.
func (a *App) Parting(ctx context.Context) []*agentv1.PartingSession {
	agent, err := a.agent()
	if err != nil {
		return nil
	}
	answer, err := agent.Parting(ctx, &agentv1.PartingRequest{})
	if err != nil {
		return nil
	}
	return answer.GetSessions()
}

// depart leaves every session the window has open, which ends the ones nothing else needs.
func (a *App) depart() {
	conn, err := a.Conn()
	if err != nil {
		return
	}
	a.report(true)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), 3*time.Second)
	defer cancel()
	_, _ = agentv1connect.NewAgentServiceClient(conn).Depart(ctx, &agentv1.DepartRequest{Reason: "closed"})
}
