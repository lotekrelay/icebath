package model

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The profile's settings for new sessions.
const (
	keyModel         = "agent.model"
	keyEffort        = "agent.reasoning_effort"
	keyEfforts       = "agent.reasoning_overrides"
	keySpeed         = "agent.service_tier"
	keyWindow        = "agent.fast_auto_seconds"
	keyBusy          = "agent.busy_input_mode"
	keyEdits         = "tools.edit_approval"
	keyFallbacks     = "agent.fallback_providers"
	keyMixture       = "agent.moa.active_preset"
	keyMixtureAsked  = "agent.moa.default_preset"
	keyMixtures      = "agent.moa.presets"
	keyPersonality   = "agent.prompt.personality"
	keyPersonalities = "agent.prompt.personalities"
	keyQuick         = "agent.quick_commands"
	keyAliases       = "agent.aliases"
)

// modelKeys are the settings shown in the model view.
var modelKeys = []string{
	keyModel, keyEffort, keySpeed, keyWindow, keyBusy, keyEdits, keyFallbacks, keyMixture, keyMixtureAsked, keyMixtures, keyAliases,
}

// agent returns a client for the server's agent service.
func agent(env *kit.Env) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(env.Conn())
}

// providers returns a client for the server's provider service.
func providers(env *kit.Env) providerv1connect.ProviderServiceClient {
	return providerv1connect.NewProviderServiceClient(env.Conn())
}

// config returns a client for the server's settings service.
func config(env *kit.Env) configv1connect.ConfigServiceClient {
	return configv1connect.NewConfigServiceClient(env.Conn())
}

// sight is what the views know about the session in the chat, or about new sessions while the chat does not have a session.
type sight struct {
	env     *kit.Env
	session kit.Session
	chat    kit.Query[*agentv1.ChatResponse]
	set     *settings
	failed  error // Why the settings could not be read
}

// own reports whether the chat has a session. Choices then apply to the session, otherwise to new sessions.
func (s sight) own() bool {
	return s.session.ID != ""
}

// useSight keeps the session's state and the settings in keys. It asks the server again when a reply ends, when a setting changes, and when
// the server signals that its readiness to answer messages has changed.
func useSight(c *state.Ctx, keys ...string) sight {
	env, session := kit.Use(c), kit.UseSession(c)
	set := useSettings(c, keys...)
	signal := kit.UseFollow(c, func(ctx context.Context, each func(*agentv1.Change)) *icebath.Follower {
		return env.Client.FollowChanges(ctx, &agentv1.ChangesRequest{Topics: []string{"readiness"}}, each, icebath.FollowOptions{})
	})
	chat := kit.UseQuery(c, func(ctx context.Context) (*agentv1.ChatResponse, error) {
		return agent(env).Chat(ctx, &agentv1.ChatRequest{SessionId: session.ID, Profile: session.Profile})
	}, session.ID, session.Profile)
	useReload(c, chat.Reload, session.Busy, set.Value, signal.Value)
	return sight{env: env, session: session, chat: chat, set: set.Value, failed: set.Err}
}

// said shows the server's answer to a change in a toast and reloads the session's state.
func (s sight) said(title, said string) {
	s.env.Notify(style.Success, title, said)
	s.chat.Reload()
}

// save changes settings in the profile and returns the server's note about the change.
func save(ctx context.Context, env *kit.Env, values ...icebath.SettingValue) (string, error) {
	saved, err := env.Client.SaveSettings(ctx, icebath.SettingsSave{Values: values})
	if err != nil {
		return "", err
	}
	return kit.Or(saved.Note, kit.T("New sessions start with this setting.")), nil
}

// settings are the profile's settings from the server's latest answer.
type settings struct {
	found  map[string]*configv1.Setting // The settings by key, with their values exactly as written
	values map[string]string            // The effective values by key, in JSON
}

// useSettings keeps the settings in keys and loads them again when any of them changes.
func useSettings(c *state.Ctx, keys ...string) kit.Query[*settings] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*settings)) error {
		ctx, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		values := map[string]string{}
		err := env.Client.FollowSettings(ctx, "", keys, func(changes []icebath.Change) {
			for _, change := range changes {
				delete(values, change.Key)
				if change.Found {
					values[change.Key] = change.JSON
				}
			}
			next := &settings{found: map[string]*configv1.Setting{}, values: maps.Clone(values)}
			for _, key := range keys {
				answer, err := config(env).Get(ctx, &configv1.GetRequest{Key: key})
				if err != nil {
					stop(err)
					return
				}
				next.found[key] = answer.GetSetting()
			}
			emit(next)
		})
		if ctx.Err() == nil {
			return err
		}
		if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
			return cause
		}
		return nil
	})
}

// into decodes a setting's effective value into target and reports whether that worked.
func (s *settings) into(key string, target any) bool {
	if s == nil || s.values[key] == "" {
		return false
	}
	return json.Unmarshal([]byte(s.values[key]), target) == nil
}

// text returns a text setting's effective value.
func (s *settings) text(key string) string {
	var out string
	s.into(key, &out)
	return out
}

// options returns a setting's choices.
func (s *settings) options(key string) []*configv1.Option {
	if s == nil {
		return nil
	}
	return s.found[key].GetOptions()
}

// title returns the display name for a setting's value.
func (s *settings) title(key, value string) string {
	for _, o := range s.options(key) {
		if o.GetValue() == value {
			return kit.Or(o.GetTitle(), value)
		}
	}
	return kit.Humanize(value)
}

// effortTitle returns a reasoning effort's display name.
func effortTitle(s *settings, effort string) string {
	for _, o := range s.options(keyEffort) {
		if o.GetValue() == effort && o.GetTitle() != "" {
			return o.GetTitle()
		}
	}
	switch effort {
	case "none":
		return kit.T("Off")
	case "xhigh":
		return kit.T("Extra high")
	case "max":
		return kit.T("Maximum")
	}
	return kit.Humanize(effort)
}

// useReload calls reload whenever one of deps changes after the component has mounted.
func useReload(c *state.Ctx, reload func(), deps ...any) {
	mounted := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if mounted.Current {
			reload()
		}
		mounted.Current = true
		return nil
	}, state.On(deps...))
}

// joined joins the non-empty parts into one line, separated by dots.
func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

// column stacks its children in a box that fills the available room, with an empty line between them.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// landing records whether the focus has moved to the content since a view with tabs opened.
type landing struct {
	done bool
}

// landings provides the surrounding view's landing, or nil in a view without tabs.
var landings = state.NewContext[*landing](nil)

// landed moves the focus to a list or a table when it appears with content. An empty list cannot take the focus, so it is mounted again
// when it fills.
func landed(filled bool, node element.Node) element.Node {
	if !filled {
		return element.Fragment(node).Key("empty")
	}
	return focused(node).Key("filled")
}

// focused moves the focus to the first focusable element in its child when it appears. A user who is moving through the tabs with the keys
// or typing in a field keeps the focus there.
var focused = component.View(func(c *state.Ctx) element.Node {
	inside := state.UseRef(c, element.FragmentHandle{})
	env, page := kit.Use(c), state.Use(c, landings)
	state.UseEffect(c, func() state.Cleanup {
		role := ""
		if p := env.Program(); p != nil {
			role = p.Read(app.ActiveElement).Role()
		}
		if role == "textbox" || role == "tab" && page != nil && page.done {
			return nil
		}
		if page != nil {
			page.done = true
		}
		inside.Current.Focus()
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, element.Children(c)...)
})
