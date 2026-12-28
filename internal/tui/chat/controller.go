// Package chat is the conversation with the agent: the open session, the message field, and the prompts that wait for the user.
package chat

import (
	"context"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Controller manages the chat's session. It follows the session's events, sends the user's messages, and answers the session's
// prompts. It lives outside the tree, so the session keeps running while another view is open. It is safe to use from any
// goroutine.
type Controller struct {
	env   *kit.Env
	agent agentv1connect.AgentServiceClient
	slash slashv1connect.SlashServiceClient

	mu      sync.Mutex
	watch   *icebath.SessionFollower
	stop    context.CancelFunc
	id      string
	profile string

	rev      *state.Store[int]      // Incremented on every session event, so that components render again
	notes    *state.Store[[]Note]   // The client's own notes between the messages
	draft    *state.Store[string]   // Text in the composer that is not sent yet
	sending  *state.Store[int]      // Number of messages being sent to the server
	history  *state.Store[[]string] // Messages sent from this window, the latest last
	commands atomic.Pointer[[]*slashv1.Command]
	quit     func()
	asks     *Asks
	codes    context.CancelFunc
	standing *state.Store[Standing]
	hosts    atomic.Pointer[[]string]                    // Hosts with link previews on the server
	linked   *state.Store[*referencesv1.PreviewResponse] // Preview for the last pasted link, or nil
	link     atomic.Pointer[string]                      // The link exactly as pasted
}

// Note is a message from the client itself in the transcript, such as the answer to a command that ran without a session, or the
// reason a message was not sent.
type Note struct {
	At      int          // Number of session entries before the note
	Tone    style.Tone   // The note's meaning, which sets its color
	Text    string       // The note's content in Markdown
	Actions []kit.Action // Buttons below the text
}

// NewController returns a controller for the program's chat. The quit function ends the program, and asks has the window's prompts.
func NewController(env *kit.Env, asks *Asks, quit func()) *Controller {
	c := &Controller{
		env: env, asks: asks, standing: state.NewStore(Standing{}),
		linked: state.NewStore[*referencesv1.PreviewResponse](nil),
		agent:  agentv1connect.NewAgentServiceClient(env.Conn()),
		slash:  slashv1connect.NewSlashServiceClient(env.Conn()),
		rev:    state.NewStore(0), notes: state.NewStore([]Note(nil)), draft: state.NewStore(""),
		sending: state.NewStore(0), history: state.NewStore([]string(nil)), quit: quit,
	}
	return c
}

// Session returns the open session's ID and profile. Both are empty when the chat does not have a session.
func (c *Controller) Session() (id, profile string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id, c.profile
}

// Transcript returns the session's current transcript. It is empty when the chat does not have a session.
func (c *Controller) Transcript() *icebath.Transcript {
	c.mu.Lock()
	watch := c.watch
	c.mu.Unlock()
	if watch == nil {
		return new(icebath.Transcript)
	}
	return watch.Transcript()
}

// Follower returns the open session's follower, or nil. Its position goes into the client's hello.
func (c *Controller) Follower() *icebath.SessionFollower {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.watch
}

// Open opens a session in the chat, replacing the previous session.
func (c *Controller) Open(id, profile string) {
	if id == "" {
		c.New()
		return
	}
	c.mu.Lock()
	if c.id == id && c.watch != nil {
		c.mu.Unlock()
		return
	}
	if c.stop != nil {
		c.stop()
	}
	ctx, stop := context.WithCancel(c.env.Life())
	c.id, c.profile, c.stop = id, profile, stop
	c.watch = c.env.Client.FollowSession(ctx, id, icebath.SessionOptions{Profile: profile, Events: c.heard})
	// This window answers the prompts for its open session.
	c.asks.FollowSession(ctx, c.env.Client, id, profile)
	c.mu.Unlock()
	c.notes.Set(nil)
	c.env.SetSession(kit.Session{ID: id, Profile: profile, Folder: c.env.Folder})
	c.touch()
}

// New closes the session, leaving the chat empty. The next message starts a new session.
func (c *Controller) New() {
	c.mu.Lock()
	if c.stop != nil {
		c.stop()
	}
	c.id, c.profile, c.stop, c.watch = "", "", nil, nil
	c.mu.Unlock()
	c.notes.Set(nil)
	c.env.SetSession(kit.Session{})
	c.touch()
}

// Reopen follows the open session again from its start, for example after the client reached another server.
func (c *Controller) Reopen() {
	id, profile := c.Session()
	if id == "" {
		return
	}
	c.mu.Lock()
	if c.stop != nil {
		c.stop()
	}
	c.watch = nil
	c.mu.Unlock()
	c.Open(id, profile)
}

// touch makes the components that show the session render again.
func (c *Controller) touch() {
	c.rev.Update(func(n int) int { return n + 1 })
}

// heard handles an event from the open session.
func (c *Controller) heard(e icebath.SessionEvent) {
	if e.Applied.Session != "" {
		// A compaction continued the session under a new ID, or /new replaced it. The follower has already moved to the new
		// session.
		c.mu.Lock()
		c.id = e.Applied.Session
		c.mu.Unlock()
		if e.Applied.Renewed {
			c.notes.Set(nil)
		}
	}
	c.touch()
	switch e.Event.GetEvent().(type) {
	case *agentv1.WatchResponse_State, *agentv1.WatchResponse_Busy, *agentv1.WatchResponse_Title, *agentv1.WatchResponse_SnapshotEnd,
		*agentv1.WatchResponse_Continued, *agentv1.WatchResponse_Renewed:
		c.tell()
	}
}

// tell passes the open session's current details to the views.
func (c *Controller) tell() {
	id, profile := c.Session()
	if id == "" {
		return
	}
	t := c.Transcript()
	now := kit.Session{
		ID: id, Profile: kit.Or(t.State().GetProfile(), profile), Folder: kit.Or(t.State().GetDirectory(), c.env.Folder),
		Title: t.Title(), Busy: t.Busy(),
	}
	if c.env.Session() != now {
		c.env.SetSession(now)
	}
}

// Say adds a note from the client to the transcript.
func (c *Controller) Say(tone style.Tone, text string, actions ...kit.Action) {
	at := len(c.Transcript().Entries())
	c.notes.Update(func(all []Note) []Note {
		return append(slices.Clone(all), Note{At: at, Tone: tone, Text: text, Actions: actions})
	})
}

// own lists the commands that the client runs itself. The server includes them in its suggestions for a mistyped command.
var own = []string{"quit", "exit"}

// Commands returns the slash commands from the last LoadCommands call.
func (c *Controller) Commands() []*slashv1.Command {
	if all := c.commands.Load(); all != nil {
		return *all
	}
	return nil
}

// LoadCommands fetches the slash commands that the server offers this window.
func (c *Controller) LoadCommands(ctx context.Context) error {
	listed, err := c.slash.List(ctx, &slashv1.ListRequest{Surface: kit.Surface, Folder: c.env.Folder})
	if err != nil {
		return err
	}
	all := listed.GetCommands()
	c.commands.Store(&all)
	// The chat keeps the hosts with link previews, so that it requests a preview only for a supported link.
	if previewers, err := referencesv1connect.NewReferencesServiceClient(c.env.Conn()).Previewers(ctx, &referencesv1.PreviewersRequest{}); err == nil {
		var hosts []string
		for _, p := range previewers.GetPreviewers() {
			if p.GetLacks() == "" {
				hosts = append(hosts, p.GetHosts()...)
			}
		}
		c.hosts.Store(&hosts)
	}
	return nil
}

// Write appends text to the composer's draft.
func (c *Controller) Write(text string) {
	c.draft.Update(func(draft string) string {
		if draft != "" && !strings.HasSuffix(draft, " ") && !strings.HasSuffix(draft, "\n") {
			draft += " "
		}
		return draft + text
	})
}

// command returns the slash command at the start of a line, or nil if the server did not list it.
func (c *Controller) command(line string) *slashv1.Command {
	if !strings.HasPrefix(line, "/") {
		return nil
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(line, "/"), " ")
	name = strings.ToLower(strings.ReplaceAll(name, "_", "-"))
	for _, k := range c.Commands() {
		if strings.EqualFold(k.GetName(), name) || slices.ContainsFunc(k.GetAliases(), func(a string) bool {
			return strings.EqualFold(a, name)
		}) {
			return k
		}
	}
	return nil
}

// Submit sends the user's input: a message, a slash command, or both.
func (c *Controller) Submit(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	c.history.Update(func(all []string) []string {
		all = slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s == text })
		return append(all, text)
	})
	switch strings.ToLower(text) {
	case "/quit", "/exit":
		c.Quit()
		return
	}
	c.sending.Update(func(n int) int { return n + 1 })
	go func() {
		defer c.sending.Update(func(n int) int { return n - 1 })
		c.send(c.env.Life(), text)
	}()
}

// send sends text to the open session, or starts a new session with it.
func (c *Controller) send(ctx context.Context, text string) {
	id, profile := c.Session()
	if k := c.command(text); id == "" && k != nil && !k.GetNeedsSession() {
		// This command runs without a session, and its answer appears as a note in the transcript.
		answer, err := c.env.Command(ctx, text)
		if err != nil {
			c.refused(text, err)
			return
		}
		c.answered(answer)
		return
	}
	request := &agentv1.SendRequest{
		SessionId: id, Profile: profile, Text: text, Surface: kit.Surface, Known: own, RequestId: uuid.NewString(),
	}
	if id == "" {
		request.Start = &agentv1.NewSession{Directory: c.env.Folder}
		if about, err := c.env.Client.Environment(ctx, ""); err == nil {
			about.Send(request)
		}
	}
	answer, err := c.agent.Send(ctx, request)
	if err != nil {
		c.refused(text, err)
		return
	}
	if id == "" {
		c.Open(answer.GetSessionId(), answer.GetProfile())
	}
	c.env.Act(answer.GetUiAction())
}

// answered shows the answer to a command that ran without a session.
func (c *Controller) answered(answer *agentv1.CommandResponse) {
	tone := style.Neutral
	switch answer.GetOutcome() {
	case "failed", "blocked":
		tone = style.Danger
	case "misused", "unknown":
		tone = style.Warning
	}
	if said := strings.TrimSpace(answer.GetOutput()); said != "" {
		c.Say(tone, said)
	}
	if next := answer.GetRenewed(); next != "" {
		c.Open(next, "")
	}
}

// refused puts the text back into the composer, and explains why it was not sent and how to fix the problem.
func (c *Controller) refused(text string, err error) {
	if c.env.Life().Err() != nil {
		return
	}
	c.draft.Update(func(now string) string {
		if now == "" {
			return text
		}
		return now
	})
	var actions []kit.Action
	if refusal, ok := icebath.RefusalOf(err); ok {
		switch {
		case refusal.Marked(icebath.DetailAgentNeedsModel):
			actions = append(actions, kit.Action{Label: kit.T("Choose a model"), Do: func() { c.env.Open("model", "") }})
		case refusal.Marked(icebath.DetailAgentProviderNotConfigured), refusal.Marked(icebath.DetailAgentProviderSignIn),
			refusal.Marked(icebath.DetailAgentProviderCredentialsExhausted), refusal.Marked(icebath.DetailAgentProviderRateLimited):
			actions = append(actions, kit.Action{Label: kit.T("Open the providers"), Do: func() { c.env.Open("providers", "") }})
		}
	}
	c.Say(style.Danger, kit.Said(err), actions...)
}

// Stop stops the running reply.
func (c *Controller) Stop() {
	id, profile := c.Session()
	if id == "" {
		return
	}
	c.env.Go(kit.T("Stop the reply"), func(ctx context.Context) error {
		_, err := c.agent.Stop(ctx, &agentv1.StopRequest{SessionId: id, Profile: profile, RequestId: uuid.NewString()})
		return err
	})
}

// Approve accepts an approval prompt once, for the session, or permanently.
func (c *Controller) Approve(id string, scope agentv1.ApprovalScope) {
	session, profile := c.Session()
	c.env.Go(kit.T("Approve"), func(ctx context.Context) error {
		_, err := c.agent.Approve(ctx, &agentv1.ApproveRequest{
			SessionId: session, Profile: profile, Id: id, Scope: scope, RequestId: uuid.NewString(),
		})
		return err
	})
}

// Deny rejects an approval prompt and gives the agent the reason.
func (c *Controller) Deny(id, reason string) {
	session, profile := c.Session()
	c.env.Go(kit.T("Deny"), func(ctx context.Context) error {
		_, err := c.agent.Deny(ctx, &agentv1.DenyRequest{
			SessionId: session, Profile: profile, Id: id, Reason: reason, RequestId: uuid.NewString(),
		})
		return err
	})
}

// Answer answers a single question in a batch.
func (c *Controller) Answer(batch, question string, values ...string) {
	session, profile := c.Session()
	c.env.Go(kit.T("Answer"), func(ctx context.Context) error {
		_, err := c.agent.Answer(ctx, &agentv1.AnswerRequest{
			SessionId: session, Profile: profile, Id: batch, QuestionId: question,
			Answer: &agentv1.Answer{Values: values}, RequestId: uuid.NewString(),
		})
		return err
	})
}

// Dismiss ends a batch of questions with the answers given so far.
func (c *Controller) Dismiss(batch string) {
	session, profile := c.Session()
	c.env.Go(kit.T("Dismiss the questions"), func(ctx context.Context) error {
		_, err := c.agent.Dismiss(ctx, &agentv1.DismissRequest{
			SessionId: session, Profile: profile, Id: batch, RequestId: uuid.NewString(),
		})
		return err
	})
}

// Quit ends the program. If one of the window's sessions has work that continues without the window, Quit asks for confirmation
// first.
func (c *Controller) Quit() {
	c.env.Go(kit.T("Quit"), func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		answer, err := c.agent.Parting(ctx, &agentv1.PartingRequest{})
		var goes []string
		if err == nil {
			for _, s := range answer.GetSessions() {
				// The server's sentence already mentions the session.
				if words := s.GetWords(); words != "" {
					goes = append(goes, words)
				}
			}
		}
		if len(goes) == 0 {
			c.quit()
			return nil
		}
		c.env.Confirm(kit.Confirmation{
			Title: kit.T("Quit icebath?"),
			Body:  strings.Join(goes, "\n") + "\n\n" + kit.T("The server keeps working on it, and you can open the session again from the session list."),
			Yes:   kit.T("Quit"), No: kit.T("Stay"),
			Run: func(context.Context) error {
				c.quit()
				return nil
			},
		})
		return nil
	})
}

// Depart tells the server that the window is closing for good, and returns a report about the sessions it leaves. For each session,
// the report covers the activity since the window first wrote to it, the work that continues, the way to open it again, and the
// output from its end hooks.
func (c *Controller) Depart(ctx context.Context) []string {
	var said []string
	if parting, err := c.agent.Parting(ctx, &agentv1.PartingRequest{}); err == nil {
		for _, s := range parting.GetSessions() {
			visit := s.GetVisit()
			if visit.GetLine() == "" && s.GetWords() == "" {
				continue
			}
			said = append(said, kit.Or(s.GetTitle(), s.GetSessionId()))
			for _, line := range []string{visit.GetLine(), s.GetWords(), visit.GetResume()} {
				if line != "" {
					said = append(said, "  "+line)
				}
			}
		}
	}
	answer, err := c.agent.Depart(ctx, &agentv1.DepartRequest{Reason: "quit"})
	if err != nil {
		return said
	}
	for _, s := range answer.GetSessions() {
		said = append(said, s.GetMessages()...)
	}
	return said
}

// Resize tells the server how much space the window has for command output. The session's commands receive it as COLUMNS and LINES.
// The server only accepts the size from the window that holds the session.
func (c *Controller) Resize(columns, rows int) {
	id, profile := c.Session()
	if id == "" || columns < 1 || rows < 1 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(c.env.Life(), 10*time.Second)
		defer cancel()
		_, _ = c.agent.Resize(ctx, &agentv1.ResizeRequest{SessionId: id, Profile: profile, Columns: int32(columns), Rows: int32(rows)})
	}()
}

// Draft returns the composer's unsent text.
func (c *Controller) Draft() string {
	return c.draft.Get()
}

// SetDraft replaces the composer's text.
func (c *Controller) SetDraft(text string) {
	c.draft.Set(text)
}
