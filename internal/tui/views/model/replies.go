package model

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// policies keeps the server's last answer about file edit approval for each session ID. The server does not have a call for reading it
// back, so choices made in this program are kept while it runs.
var policies = state.NewStore(map[string]*agentv1.SetEditsResponse{})

// repliesTab shows the reply settings other than the model: the speed, what happens to a message sent during a reply, and when the agent
// asks before it changes files. Every value has its own line, so one key chooses it.
var repliesTab = component.New(func(c *state.Ctx, props partProps) element.Node {
	s := props.sight
	env, now := s.env, s.chat.Value
	edits := state.Use(c, policies)[s.session.ID]
	reset := func(label, key string, own bool, run func(ctx context.Context) (string, error)) kit.Action {
		return kit.Action{Label: label, Key: key, Hidden: !s.own() || !own, Run: s.telling(label, run)}
	}
	actions := []kit.Action{
		reset(kit.T("Default speed"), "x", now.GetOwnSpeed(), func(ctx context.Context) (string, error) {
			answer, err := agent(env).SetSpeed(ctx, &agentv1.SetSpeedRequest{SessionId: s.session.ID, Profile: s.session.Profile, Clear: true})
			return answer.GetSaid(), err
		}),
		reset(kit.T("Default while busy"), "b", now.GetOwnBusy(), func(ctx context.Context) (string, error) {
			answer, err := agent(env).SetBusy(ctx, &agentv1.SetBusyRequest{SessionId: s.session.ID, Profile: s.session.Profile, Clear: true})
			return answer.GetSaid(), err
		}),
		// The server does not report whether the session has its own policy, so the reset is available until the answer to a change shows
		// that it does not.
		reset(kit.T("Default for file edits"), "f", edits == nil || edits.GetOwn(), func(ctx context.Context) (string, error) {
			return s.setEdits(ctx, "")
		}),
		{Label: kit.T("Reasoning effort"), Key: "e", Do: func() { env.Open("reasoning", "") }},
		{Label: kit.T("All settings"), Key: "o", Do: func() { env.Open(kit.SettingsView, "agent") }},
	}

	var window time.Duration
	var fast element.Node
	if at := now.GetFastUntil(); at != nil {
		window = time.Until(at.AsTime()).Round(time.Second)
	}
	if window > 0 {
		fast = kit.Banner(style.Primary, kit.T("Requests are fast for another %s.", kit.Span(window)))
	}
	items := slices.Concat(s.speeds(), s.busyModes(), s.editPolicies(edits))
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions}, failure(s.failed), fast, optionList(optionsProps{
		label: kit.T("Replies"), items: items, start: props.board.aim.start, empty: kit.T("Loading the choices."),
	}))
})

// failure shows why the profile's settings could not be read. It returns nil when err is nil.
func failure(err error) element.Node {
	if err == nil {
		return nil
	}
	return kit.Banner(style.Warning, kit.Said(err))
}

// telling returns work that calls run and shows the server's answer in a toast.
func (s sight) telling(title string, run func(ctx context.Context) (string, error)) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		said, err := run(ctx)
		if err == nil {
			s.said(title, said)
		}
		return err
	}
}

// choosing returns a value's actions: use it in the session, and use it for new sessions. Without a session, only the second action is
// available.
func (s sight) choosing(title string, here, always func(ctx context.Context) (string, error)) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Use here"), Key: "u", Primary: true, Hidden: !s.own() || here == nil, Run: s.telling(title, here)},
		{Label: kit.T("Use for new sessions"), Key: "g", Primary: !s.own(), Run: s.telling(title, always)},
	}
}

// shown removes the hidden actions, so that Enter runs the first visible action.
func shown(actions []kit.Action) []kit.Action {
	return slices.DeleteFunc(actions, func(a kit.Action) bool { return a.Hidden })
}

// values returns a setting's choices as options. It marks the option in use and the default for new sessions.
func (s sight) values(group, prefix, key, used string, own bool, actions func(value string) []kit.Action) []option {
	fresh := s.set.text(key)
	var out []option
	for _, o := range s.set.options(key) {
		v := option{
			id: prefix + ":" + o.GetValue(), group: group, title: kit.Or(o.GetTitle(), o.GetValue()), about: o.GetDescription(),
			used: o.GetValue() == used, actions: shown(actions(o.GetValue())),
		}
		if v.used {
			v.marks = append(v.marks, inUse(s, own))
		}
		if s.own() && o.GetValue() == fresh {
			v.marks = append(v.marks, mark{kit.T("New sessions"), style.Neutral})
		}
		out = append(out, v)
	}
	return out
}

// speeds returns the available reply speeds.
func (s sight) speeds() []option {
	now := s.chat.Value
	title := kit.T("Speed")
	return s.values(title, "speed", keySpeed, now.GetSpeed(), now.GetOwnSpeed(), func(speed string) []kit.Action {
		return s.choosing(title, func(ctx context.Context) (string, error) {
			answer, err := agent(s.env).SetSpeed(ctx, &agentv1.SetSpeedRequest{
				SessionId: s.session.ID, Profile: s.session.Profile, Speed: speed,
			})
			return answer.GetSaid(), err
		}, func(ctx context.Context) (string, error) {
			if !s.own() {
				return save(ctx, s.env, icebath.SettingValue{Key: keySpeed, Value: speed})
			}
			answer, err := agent(s.env).SetSpeed(ctx, &agentv1.SetSpeedRequest{
				SessionId: s.session.ID, Profile: s.session.Profile, Speed: speed, Global: true,
			})
			return answer.GetSaid(), err
		})
	})
}

// busyModes returns the ways to handle a message that is sent during a reply.
func (s sight) busyModes() []option {
	now := s.chat.Value
	title := kit.T("Messages while busy")
	return s.values(title, "busy", keyBusy, now.GetBusy(), now.GetOwnBusy(), func(mode string) []kit.Action {
		return s.choosing(title, func(ctx context.Context) (string, error) {
			answer, err := agent(s.env).SetBusy(ctx, &agentv1.SetBusyRequest{
				SessionId: s.session.ID, Profile: s.session.Profile, Mode: mode,
			})
			return answer.GetSaid(), err
		}, func(ctx context.Context) (string, error) {
			note, err := save(ctx, s.env, icebath.SettingValue{Key: keyBusy, Value: mode})
			if err != nil || !s.own() {
				return note, err
			}
			answer, err := agent(s.env).SetBusy(ctx, &agentv1.SetBusyRequest{SessionId: s.session.ID, Profile: s.session.Profile, Clear: true})
			return answer.GetSaid(), err
		})
	})
}

// sessionPolicies are the file edit policies that can be set for a single session.
var sessionPolicies = []string{"ask", "workspace_session", "session"}

// editPolicies returns the options for when the agent asks before it changes files.
func (s sight) editPolicies(chosen *agentv1.SetEditsResponse) []option {
	title := kit.T("Ask before file edits")
	used := chosen.GetPolicy()
	if !s.own() {
		used = s.set.text(keyEdits)
	}
	return s.values(title, "edits", keyEdits, used, chosen.GetOwn(), func(policy string) []kit.Action {
		var here func(ctx context.Context) (string, error)
		if slices.Contains(sessionPolicies, policy) {
			here = func(ctx context.Context) (string, error) { return s.setEdits(ctx, policy) }
		}
		return s.choosing(title, here, func(ctx context.Context) (string, error) {
			return save(ctx, s.env, icebath.SettingValue{Key: keyEdits, Value: policy})
		})
	})
}

// setEdits sets when the agent asks before it changes files in the session. An empty policy makes the session follow the profile.
func (s sight) setEdits(ctx context.Context, policy string) (string, error) {
	found, err := sessionsv1connect.NewSessionServiceClient(s.env.Conn()).Get(ctx, &sessionsv1.GetRequest{
		Id: s.session.ID, Profile: s.session.Profile,
	})
	if err != nil {
		return "", err
	}
	answer, err := s.env.Client.SetEdits(ctx, found.GetSession(), &agentv1.SetEditsRequest{
		SessionId: s.session.ID, Profile: s.session.Profile, Policy: policy, Clear: policy == "", RequestId: uuid.NewString(),
	})
	if err != nil {
		return "", err
	}
	policies.Update(func(all map[string]*agentv1.SetEditsResponse) map[string]*agentv1.SetEditsResponse {
		all = maps.Clone(all)
		all[s.session.ID] = answer
		return all
	})
	return answer.GetSaid(), nil
}
