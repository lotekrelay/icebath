package thread

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// key returns a new request ID.
func key() string { return rand.Text() }

// useSending gives the chat its ways to send. Messages go one at a time and in order, so one written while the first is still starting the
// session goes to that session. arrive shows the session a new conversation got.
func useSending(c *state.Ctx, chat *Chat, at place, arrive func(place)) {
	l, nav := state.Use(c, link.Current), state.Use(c, shell.Current)
	out := state.UseMemo(c, func() *state.Store[[]Sending] { return state.NewStore[[]Sending](nil) }, state.OnMount)
	waiting := state.UseMemo(c, func() *state.Store[[]func(string)] { return state.NewStore[[]func(string)](nil) }, state.OnMount)
	replaced := state.UseMemo(c, func() *state.Store[map[string]string] { return state.NewStore(map[string]string{}) }, state.OnMount)
	draft := chat.Draft
	now := state.UseMemo(c, func() *state.Store[place] { return state.NewStore(at) }, state.OnMount)
	state.UseLayoutEffect(c, func() state.Cleanup { now.Set(at); return nil }, state.On(at))

	remove := func(key string) {
		out.Update(func(all []Sending) []Sending {
			return slices.DeleteFunc(slices.Clone(all), func(s Sending) bool { return s.Key == key })
		})
	}
	// started has everything written for the new conversation go to the session it got.
	started := func(from place, profile, id string) {
		out.Update(func(all []Sending) []Sending {
			all = slices.Clone(all)
			for i := range all {
				if all[i].ID == "" {
					all[i].Profile, all[i].ID = profile, id
				}
			}
			return all
		})
		if now.Get() == from {
			arrive(place{profile, id})
		}
	}

	// moved has everything written for a session go to the one that replaced it.
	moved := func(from, to string) {
		replaced.Update(func(all map[string]string) map[string]string {
			all = maps.Clone(all)
			all[from] = to
			return all
		})
		out.Update(func(all []Sending) []Sending {
			all = slices.Clone(all)
			for i := range all {
				if all[i].ID == from {
					all[i].ID = to
				}
			}
			return all
		})
	}

	deliver := link.Task(c, link.Job[Sending, struct{}]{Name: "Send the message", Inline: true,
		Run: func(ctx context.Context, w *icebath.Client, s Sending, _ func(struct{})) (link.Outcome, error) {
			// A stop phrase ends a voice conversation when it is typed, as it does when it is said.
			var talks *icebath.Conversation = l.Conversation() // Its type is written out for the coverage check, which reads calls through the SDK from it.
			if talks != nil && s.Way == Plain && !s.Quiet {
				if _, stopped, err := talks.StopPhrase(ctx, s.Text); err == nil && stopped {
					return link.Outcome{}, nil
				}
			}
			got, out, err := s.deliver(ctx, w)
			if err == nil && out.OK() {
				if to := got.GetSessionId(); s.ID != "" && to != "" && to != s.ID {
					moved(s.ID, to)
				}
				if s.ID == "" {
					started(place{profile: s.Profile}, got.GetProfile(), got.GetSessionId())
				}
				// A view of this conversation opens beside it, also when another place has a page of that name.
				if action := got.GetUiAction(); action != nil {
					view := action.GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW
					if !view || !chat.view(action.GetTarget(), action.GetArgument()) {
						nav.Act(action)
					}
				}
			}
			return out, err
		},
		Done: func(s Sending, out link.Outcome) {
			remove(s.Key)
			if out.Said != "" {
				l.Tell(link.Notice{ID: "rewound", Tone: link.Note, Title: "Files changed since then", Body: out.Said, Label: "Show the history", Run: func() { chat.Show(History, "") }})
			}
			// A message that came back and went out after all, such as after a sign-in, is no longer a draft.
			if was := draft.Get(); was.Why != "" && was.Text == s.Words() {
				draft.Set(Draft{})
			}
		}})
	all := state.Use(c, out)
	tried := state.UseRef(c, "")
	next := state.UseEffectEvent(c, func() {
		if deliver.Pending() || len(all) == 0 {
			return
		}
		head := all[0]
		if tried.Current != head.Key {
			tried.Current = head.Key
			deliver.Run(head)
			return
		}
		failed, over := deliver.Outcome()
		if !over || failed.OK() && failed.Err == nil {
			return
		}
		remove(head.Key)
		if head.Quiet {
			l.Tell(link.Notice{ID: "say", Tone: link.Broke, Title: head.Text + " failed", Body: failed.Text()})
			return
		}
		back := draft.Get()
		if back.Empty() {
			back = Draft{Text: head.Words(), Folds: head.folds(), Edits: head.Edits, Queued: head.Queued}
		} else {
			back.Text, back.Folds = head.Words()+"\n\n"+back.Text, append(head.folds(), back.Folds...)
		}
		back.Why = cmp.Or(failed.Text(), "The message was not sent.")
		draft.Set(back)
	})
	head := ""
	if len(all) > 0 {
		head = all[0].Key
	}
	state.UseEffect(c, func() state.Cleanup { next(); return nil }, state.On(deliver.Pending(), head))

	begin := link.Task(c, link.Job[Start, struct{}]{Name: "Start the conversation",
		Run: func(ctx context.Context, w *icebath.Client, start Start, _ func(struct{})) (link.Outcome, error) {
			request := &sessionsv1.CreateRequest{Directory: start.Directory, Profile: at.profile, Title: start.Title, RequestId: key(),
				Worktree: start.worktree(), WorktreeName: start.Name}
			own, err := w.Environment(ctx, link.In(ctx, at.profile))
			if err == nil && start.Directory == "" {
				// Create needs a folder, and a client on another computer cannot ask for the profile's. A command starts the session there, and
				// this one says which folder it is.
				first := &agentv1.SendRequest{Profile: at.profile, Text: "/status", Surface: icebath.KindTUI, RequestId: request.RequestId,
					Start: &agentv1.NewSession{Title: start.Title, Worktree: start.worktree(), WorktreeName: start.Name}}
				own.Send(first)
				var sent *agentv1.SendResponse
				if sent, err = agentv1connect.NewAgentServiceClient(link.ConnOf(ctx, w)).Send(ctx, first); err == nil {
					started(at, sent.GetProfile(), sent.GetSessionId())
					return link.Outcome{}, nil
				}
			}
			if err == nil {
				own.Create(request)
				var made *sessionsv1.CreateResponse
				if made, err = sessionsv1connect.NewSessionServiceClient(link.ConnOf(ctx, w)).Create(ctx, request); err == nil {
					started(at, made.GetSession().GetProfile(), made.GetSession().GetId())
					return link.Outcome{}, nil
				}
			}
			waiting.Set(nil) // What waited for the session is let go with it.
			return link.Outcome{}, err
		}})
	// What waits for the session runs once it shows, also when it was asked for while the session was on its way.
	owed := len(state.Use(c, waiting))
	settle := state.UseEffectEvent(c, func() {
		if at.id == "" {
			return
		}
		var then []func(string)
		waiting.Update(func(all []func(string)) []func(string) { then = all; return nil })
		for _, do := range then {
			do(at.id)
		}
	})
	state.UseEffect(c, func() state.Cleanup { settle(); return nil }, state.On(at.id, owed))

	chat.Out, chat.Beginning = all, begin.Pending()
	chat.send = func(s Sending) {
		// The answer to /new can be here before the stream says that the conversation goes on in another session.
		s.ID = cmp.Or(replaced.Get()[s.ID], s.ID)
		out.Update(func(all []Sending) []Sending { return append(slices.Clip(all), s) })
	}
	chat.drop = remove
	chat.begin = func(then func(string)) {
		if at.id != "" {
			then(at.id)
			return
		}
		waiting.Update(func(all []func(string)) []func(string) { return append(slices.Clip(all), then) })
		begin.Run(chat.Start.Get())
	}
}

func (s Start) worktree() *bool {
	if s.Worktree == "" {
		return nil
	}
	return new(s.Worktree == "yes")
}

// folds returns the pastes behind the labels of a message that comes back.
func (s Sending) folds() []Fold {
	if s.Shown == "" || s.Shown == s.Text {
		return nil
	}
	return unfolded(s.Shown, s.Text)
}

// deliver gives the message to the server the way it asks for.
func (s Sending) deliver(ctx context.Context, w *icebath.Client) (*agentv1.SendResponse, link.Outcome, error) {
	agent := agentv1connect.NewAgentServiceClient(link.ConnOf(ctx, w))
	switch s.Way {
	case Redirect:
		done, err := agent.Redirect(ctx, &agentv1.RedirectRequest{SessionId: s.ID, Profile: s.Profile, Text: s.Text, RequestId: s.Key})
		if err != nil || done.GetStatus() != "rejected" {
			return nil, link.Outcome{}, err
		}
		// No reply runs any more, so the correction is a message like any other.
	case Steer:
		done, err := agent.Steer(ctx, &agentv1.SteerRequest{SessionId: s.ID, Profile: s.Profile, Text: s.Text, RequestId: s.Key})
		return nil, link.Judge(done.GetQueued(), done.GetReason(), ""), err
	case Side:
		_, err := agent.Btw(ctx, &agentv1.BtwRequest{SessionId: s.ID, Profile: s.Profile, Text: s.Text, RequestId: s.Key})
		return nil, link.Outcome{}, err
	case Background:
		_, err := agent.Background(ctx, &agentv1.BackgroundRequest{SessionId: s.ID, Profile: s.Profile, Text: s.Text, RequestId: s.Key})
		return nil, link.Outcome{}, err
	case Rewrite:
		done, err := agent.Edit(ctx, &agentv1.EditRequest{SessionId: s.ID, Profile: s.Profile, MessageId: s.Edits, Text: s.Text, RequestId: s.Key})
		return nil, link.Did(done.GetUndoHint().GetText()), err
	case Requeue:
		_, err := agent.EditQueued(ctx, &agentv1.EditQueuedRequest{SessionId: s.ID, Profile: s.Profile, Id: s.Queued, Text: s.Text})
		return nil, link.Outcome{}, err
	}
	if s.ID != "" && s.Staged == "" && strings.HasPrefix(s.Text, "/") {
		// Command names the session /new started, which Send leaves to the session's stream, so what is written next goes there.
		done, err := agent.Command(ctx, &agentv1.CommandRequest{SessionId: s.ID, Profile: s.Profile, Line: s.Text, Surface: icebath.KindTUI, Notify: true, RequestId: s.Key})
		return &agentv1.SendResponse{UiAction: done.GetUiAction(), Profile: s.Profile, SessionId: cmp.Or(done.GetRenewed(), s.ID)}, link.Outcome{}, err
	}
	request := &agentv1.SendRequest{SessionId: s.ID, Profile: s.Profile, Text: s.Text, Shown: s.Shown, Surface: icebath.KindTUI, RequestId: s.Key}
	if s.Staged == "none" {
		request.KeepStaged = true
	} else {
		request.Staged = strings.Fields(s.Staged)
	}
	if s.ID == "" {
		request.Start = &agentv1.NewSession{Directory: s.Start.Directory, Title: s.Start.Title, Worktree: s.Start.worktree(), WorktreeName: s.Start.Name}
		own, err := w.Environment(ctx, link.In(ctx, s.Profile))
		if err != nil {
			return nil, link.Outcome{}, err
		}
		own.Send(request)
	}
	done, err := agent.Send(ctx, request)
	return done, link.Outcome{}, err
}
