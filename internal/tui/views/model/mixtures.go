package model

import (
	"context"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// mixture is a saved mixture of agents: an acting model and the models that advise it first.
type mixture struct {
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
	Advisers []string `json:"reference_models"`
	Enabled  *bool    `json:"enabled"`
}

// on reports whether the mixture is enabled, which is the default.
func (m mixture) on() bool {
	return m.Enabled == nil || *m.Enabled
}

// about describes the acting model and its advisers.
func (m mixture) about() string {
	acts := kit.T("No acting model is set.")
	if m.Model != "" {
		acts = kit.T("Acting model: %s.", strings.TrimPrefix(m.Provider+":"+m.Model, ":"))
	}
	if len(m.Advisers) > 0 {
		acts += " " + kit.T("Advised by %s.", strings.Join(m.Advisers, ", "))
	}
	return acts
}

// noMixture is the option ID for answering with the session's own model.
const noMixture = "none:"

// mixturesTab lists the profile's saved mixtures. A mixture can answer instead of the model.
var mixturesTab = component.New(func(c *state.Ctx, props partProps) element.Node {
	s := props.sight
	env, now := s.env, s.chat.Value
	saved := map[string]mixture{}
	s.set.into(keyMixtures, &saved)

	set := func(ctx context.Context, name string, clear bool) (string, error) {
		answer, err := agent(env).SetMixture(ctx, &agentv1.SetMixtureRequest{
			SessionId: s.session.ID, Profile: s.session.Profile, Mixture: name, Clear: clear,
		})
		return answer.GetSaid(), err
	}
	title := kit.T("Mixture")
	choosing := func(name string) []kit.Action {
		return shown(s.choosing(title,
			func(ctx context.Context) (string, error) { return set(ctx, name, false) },
			func(ctx context.Context) (string, error) {
				note, err := save(ctx, env, icebath.SettingValue{Key: keyMixture, Value: name})
				if err != nil || !s.own() {
					return note, err
				}
				return set(ctx, "", true)
			}))
	}
	fresh, asked := s.set.text(keyMixture), s.set.text(keyMixtureAsked)
	item := func(id, name, called, about string) option {
		o := option{id: id, title: called, about: about, used: now != nil && now.GetMixture() == name, actions: choosing(name)}
		if o.used {
			o.marks = append(o.marks, inUse(s, now.GetOwnMixture()))
		}
		if s.own() && fresh == name {
			o.marks = append(o.marks, mark{kit.T("New sessions"), style.Neutral})
		}
		return o
	}
	items := []option{item(noMixture, "", kit.T("No mixture"), kit.T("The session's model answers on its own."))}
	for _, name := range slices.Sorted(maps.Keys(saved)) {
		m := saved[name]
		o := item(name, name, name, m.about())
		if name == asked {
			o.marks = append(o.marks, mark{kit.T("For single messages"), style.Neutral})
		}
		if !m.on() {
			o.marks = append(o.marks, mark{kit.T("Turned off"), style.Warning})
		}
		items = append(items, o)
	}
	start := props.board.aim.start
	if start == "off" {
		start = noMixture
	}
	actions := []kit.Action{
		{Label: kit.T("Ask a mixture once"), Key: "m", Disabled: len(saved) == 0, Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Ask a mixture once"), Label: kit.T("Message"), Lines: true, Yes: kit.T("Send"),
				Hint: kit.T("The mixture for single messages answers this message. The rest of the chat stays the same."),
				Submit: func(_ context.Context, text string) error {
					env.Send("/moa " + text)
					env.Home()
					return nil
				},
			})
		}},
		{Label: kit.T("Reset to default"), Key: "x", Hidden: !s.own() || !now.GetOwnMixture(),
			Run: s.telling(title, func(ctx context.Context) (string, error) { return set(ctx, "", true) })},
		{Label: kit.T("Add and edit mixtures"), Key: "e", Do: func() { env.Open(kit.SettingsView, "agent.moa") }},
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Actions: actions, About: kit.T("In a mixture, other models advise the acting model before it replies."),
	}, failure(s.failed), optionList(optionsProps{label: kit.T("Mixtures"), items: items, start: start}))
})
