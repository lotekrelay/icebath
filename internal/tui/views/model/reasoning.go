package model

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// effortKeys are the settings shown in the reasoning effort view.
var effortKeys = []string{keyModel, keyEffort, keyEfforts}

// reasoningView lists the model's reasoning efforts. The user can choose an effort for the session, for the model in every session, or for
// new sessions. The argument is the effort to select first.
var reasoningView = component.New(func(c *state.Ctx, start string) element.Node {
	s := useSight(c, effortKeys...)
	env, now := s.env, s.chat.Value
	title := kit.T("Reasoning effort")
	fresh := s.set.text(keyEffort)

	set := func(ctx context.Context, request *agentv1.SetEffortRequest) (string, error) {
		request.SessionId, request.Profile = s.session.ID, s.session.Profile
		answer, err := agent(env).SetEffort(ctx, request)
		return answer.GetSaid(), err
	}
	always := func(ctx context.Context, effort any) (string, error) {
		note, err := save(ctx, env, icebath.SettingValue{Key: keyEffort, Value: effort})
		if err != nil || !s.own() {
			return note, err
		}
		// The session follows the profile again, so it gets the effort that was just chosen.
		return set(ctx, &agentv1.SetEffortRequest{Clear: true})
	}
	forModel := func(ctx context.Context, effort string) (string, error) {
		if s.own() {
			return set(ctx, &agentv1.SetEffortRequest{Effort: effort, ForModel: true, Clear: effort == ""})
		}
		key := icebath.EntryKey(keyEfforts, now.GetModel())
		if effort != "" {
			_, err := save(ctx, env, icebath.SettingValue{Key: key, Value: effort})
			return kit.T("%s uses this effort in all of the profile's sessions.", now.GetModel()), err
		}
		answer, err := config(env).Unset(ctx, &configv1.UnsetRequest{Key: key, RequestId: uuid.NewString()})
		if err == nil && !answer.GetFound() {
			return kit.T("This effort is set under another name for the model. You can find it in the settings."), nil
		}
		return kit.T("%s uses the default effort for new sessions again.", now.GetModel()), err
	}

	efforts := slices.Clone(now.GetEfforts())
	if len(efforts) > 0 && now.GetNoneAllowed() && !slices.Contains(efforts, "none") {
		efforts = append([]string{"none"}, efforts...)
	}
	items := make([]option, len(efforts))
	for i, e := range efforts {
		o := option{id: e, title: effortTitle(s.set, e), about: effortAbout(e), used: now.GetEffort() == e, actions: shown([]kit.Action{
			{Label: kit.T("Use here"), Key: "u", Primary: true, Hidden: !s.own(), Run: s.telling(title,
				func(ctx context.Context) (string, error) { return set(ctx, &agentv1.SetEffortRequest{Effort: e}) })},
			{Label: kit.T("Use for new sessions"), Key: "g", Primary: !s.own(), Run: s.telling(title,
				func(ctx context.Context) (string, error) { return always(ctx, e) })},
			{Label: kit.T("Use for this model"), Key: "m", Run: s.telling(title,
				func(ctx context.Context) (string, error) { return forModel(ctx, e) })},
		})}
		if o.used {
			o.marks = append(o.marks, inUse(s, now.GetOwnEffort()))
		}
		if now.GetModelEffort() == e {
			o.marks = append(o.marks, mark{kit.T("This model"), style.Success})
		}
		if fresh == e && s.own() {
			o.marks = append(o.marks, mark{kit.T("New sessions"), style.Neutral})
		}
		items[i] = o
	}

	actions := []kit.Action{
		{Label: kit.T("Reset to default"), Key: "x", Hidden: !s.own(), Disabled: !now.GetOwnEffort(), Run: s.telling(title,
			func(ctx context.Context) (string, error) { return set(ctx, &agentv1.SetEffortRequest{Clear: true}) })},
		{Label: kit.T("Clear for this model"), Key: "f", Disabled: now.GetModelEffort() == "", Run: s.telling(title,
			func(ctx context.Context) (string, error) { return forModel(ctx, "") })},
		{Label: kit.T("Clear for new sessions"), Key: "z", Disabled: fresh == "",
			Confirm: kit.T("Let the model choose the effort in new sessions?"),
			Run:     s.telling(title, func(ctx context.Context) (string, error) { return always(ctx, nil) })},
		{Label: kit.T("Default model's efforts"), Key: "p", Do: func() {
			env.PickOption(kit.OptionPick{
				Title: kit.T("Reasoning effort for new sessions"), Picks: "effort", Key: keyEffort,
				Pick: func(ctx context.Context, o *configv1.Option) error {
					said, err := always(ctx, o.GetValue())
					if err == nil {
						s.said(title, said)
					}
					return err
				},
			})
		}},
		{Label: kit.T("Model"), Key: "o", Do: func() { env.Open("model", "") }},
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("How much the model thinks before it answers. More effort takes longer and costs more."), Actions: actions,
	}, failure(s.failed), kit.Load(s.chat, func(r *agentv1.ChatResponse) element.Node {
		empty := kit.T("%s does not support reasoning efforts.", r.GetModel())
		if r.GetModel() == "" {
			empty = kit.T("There is no model yet. You can choose a model under \"Model\".")
		}
		return column(
			kit.Facts(
				kit.Fact{Label: kit.T("Model"), Value: joined(r.GetModel(), r.GetProviderTitle())},
				kit.Fact{Label: kit.T("Effort"), Value: effortStanding(s, r)},
			),
			optionList(optionsProps{label: title, items: items, start: strings.ToLower(start), empty: empty}),
		)
	}))
})

// effortStanding returns the current effort and its source.
func effortStanding(s sight, r *agentv1.ChatResponse) string {
	from := ""
	switch r.GetEffortFrom() {
	case "subagent":
		from = kit.T("set by the subagent's task")
	case "run":
		from = kit.T("set by the message that is running")
	case "chat":
		from = kit.T("chosen for this session")
	case "model":
		from = kit.T("chosen for this model in every session")
	case "profile":
		from = kit.T("the default for new sessions")
	}
	return joined(kit.Or(effortTitle(s.set, r.GetEffort()), kit.T("The model's default")), from)
}

// effortAbout describes a reasoning effort and its best use.
func effortAbout(effort string) string {
	switch effort {
	case "none":
		return kit.T("Answers without thinking first.")
	case "minimal":
		return kit.T("Thinks very little, for the fastest answers.")
	case "low":
		return kit.T("Thinks briefly, for simple work.")
	case "medium":
		return kit.T("Balances care and speed.")
	case "high":
		return kit.T("Thinks at length, for hard work.")
	case "xhigh":
		return kit.T("Thinks even longer.")
	case "max", "ultra":
		return kit.T("Thinks as long as possible.")
	}
	return ""
}
