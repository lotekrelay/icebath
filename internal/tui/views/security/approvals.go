package security

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// modeSetting is the setting key for a profile's approval mode, and modeOff is the mode that never asks.
const (
	modeSetting = "approvals.mode"
	modeOff     = "off"
)

// approvals makes the server calls for the approvals view.
type approvals struct {
	env     *kit.Env
	profile string            // Profile from the view's argument. Empty means the window's profile.
	session string            // Session open in the chat. Empty if the chat has no session in this profile.
	pulse   *state.Store[int] // Incremented after every change
}

func (a approvals) client() approvalsv1connect.ApprovalsServiceClient {
	return approvalsv1connect.NewApprovalsServiceClient(a.env.Conn())
}

// allow lets entries run without asking.
func (a approvals) allow(ctx context.Context, entries ...string) error {
	answer, err := a.client().Allow(ctx, &approvalsv1.AllowRequest{Profile: a.profile, Patterns: entries, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	beat(a.pulse)
	if len(answer.GetAdded()) == 0 {
		a.env.Notify(style.Neutral, kit.T("Nothing was added"), kit.T("This is already on the allowlist."))
		return nil
	}
	a.env.Notify(style.Success, kit.T("Runs without asking"), strings.Join(answer.GetAdded(), "\n"))
	return nil
}

// disallow removes entries from the allowlist, so the mode decides about them again.
func (a approvals) disallow(ctx context.Context, entries ...string) error {
	_, err := a.client().Disallow(ctx, &approvalsv1.DisallowRequest{Profile: a.profile, Patterns: entries, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	beat(a.pulse)
	a.env.Notify(style.Success, kit.T("Removed from the allowlist"), strings.Join(entries, "\n"))
	return nil
}

// setMode sets the profile's approval mode.
func (a approvals) setMode(ctx context.Context, mode string) error {
	answer, err := a.client().Mode(ctx, &approvalsv1.ModeRequest{Profile: a.profile, Mode: mode})
	if err != nil {
		return err
	}
	beat(a.pulse)
	a.env.Notify(style.Success, kit.T("Profile mode"), answer.GetNote())
	return nil
}

// skip sets the session's approval mode. If mode is empty, on decides whether the session stops asking or follows the profile.
func (a approvals) skip(ctx context.Context, mode string, on bool) error {
	answer, err := a.client().Skip(ctx, &approvalsv1.SkipRequest{Profile: a.profile, Session: a.session, Mode: mode, On: on})
	if err != nil {
		return err
	}
	beat(a.pulse)
	a.env.Notify(style.Success, kit.T("Session mode"), answer.GetNote())
	return nil
}

// approvalsState is the data shown in the view: the rules, and the mode setting with its options.
type approvalsState struct {
	rules *approvalsv1.ListResponse
	mode  *configv1.Setting
}

// title returns a mode's display name.
func (s approvalsState) title(mode string) string {
	for _, o := range s.mode.GetOptions() {
		if o.GetValue() == mode {
			return o.GetTitle()
		}
	}
	return mode
}

// approvalsView shows the approval rules. Its argument is [@profile] [list | kinds | suggest [--days N] [--min N] [--limit N] |
// test [--backend name] <command>].
var approvalsView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, rest := splitProfile(arg)
	verb, ref := splitVerb(rest)
	window, session := kit.UseProfile(c), kit.UseSession(c)
	pulse := usePulse(c)
	a := approvals{env: env, profile: profile, pulse: pulse}
	if session.Profile == "" || session.Profile == kit.Or(profile, window) {
		a.session = session.ID
	}
	listed := kit.UseQuery(c, func(ctx context.Context) (*approvalsState, error) {
		rules, err := a.client().List(ctx, &approvalsv1.ListRequest{Profile: profile, Session: a.session})
		if err != nil {
			return nil, err
		}
		mode, err := configv1connect.NewConfigServiceClient(env.Conn()).Get(ctx, &configv1.GetRequest{Key: modeSetting, Profile: profile})
		if err != nil {
			return nil, err
		}
		return &approvalsState{rules: rules, mode: mode.GetSetting()}, nil
	}, profile, a.session)
	useAgain(c, listed.Reload, state.Use(c, pulse))
	now := listed.Value

	skip := kit.Action{Label: kit.T("Stop asking in this session"), Key: "k", Tone: style.Danger, Disabled: now == nil || a.session == "",
		Confirm: kit.T("Let the agent run risky commands in this session without asking you? Only blocked commands are still refused."),
		Run:     func(ctx context.Context) error { return a.skip(ctx, "", true) }}
	if now != nil && now.rules.GetSkipped() {
		skip = kit.Action{Label: kit.T("Ask in this session again"), Key: "k", Tone: style.Success, Disabled: a.session == "",
			Run: func(ctx context.Context) error { return a.skip(ctx, "", false) }}
	}
	start := "allowed"
	switch verb {
	case "kinds", "suggest", "test":
		start = verb
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("The agent asks you before a risky command, unless the mode or the allowlist lets it run."),
		Actions: []kit.Action{
			{Label: kit.T("Change profile mode"), Key: "m", Disabled: now == nil, Do: func() { a.askMode(*now) }},
			{Label: kit.T("Change session mode"), Key: "n", Disabled: now == nil || a.session == "", Do: func() { a.askSessionMode(now.rules) }},
			skip,
			{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "approvals") }},
		},
	},
		aboutProfile(profile),
		kit.Load(listed, func(s *approvalsState) element.Node {
			return column(
				modes(*s, a.session),
				kit.Tabs(start,
					kit.Tab{ID: "allowed", Label: kit.T("Runs without asking"), Badge: count(len(s.rules.GetEntries())),
						Content: allowedTab(allowedProps{approvals: a, rules: s.rules})},
					kit.Tab{ID: "kinds", Label: kit.T("Kinds of actions"), Content: kindsTab(allowedProps{approvals: a, rules: s.rules})},
					kit.Tab{ID: "suggest", Label: kit.T("Suggestions"), Content: suggestTab(suggestProps{approvals: a, arg: ref})},
					kit.Tab{ID: "test", Label: kit.T("Try a command"), Content: tryTab(tryProps{approvals: a, arg: ref, mine: verb == "test"})},
				),
			)
		}),
	)
})

// modes shows the profile's mode, the session's mode and anything that overrides them.
func modes(s approvalsState, session string) element.Node {
	r := s.rules
	tone := func(mode string) style.Tone {
		if mode == modeOff {
			return style.Danger
		}
		return style.Success
	}
	own := kit.T("The chat has no session yet")
	if session != "" {
		own = kit.T("Follows the profile")
		if r.GetSessionMode() != "" {
			own = s.title(r.GetSessionMode())
		}
	}
	var launched, pinned, winning, skipped string
	if r.GetLaunched() {
		launched = kit.T("The server was started with ICEBATH_YOLO_MODE, so the agent never asks in any session.")
	}
	if r.GetPinnedMode() != "" {
		pinned = kit.T("Your administrator set the mode to \"%s\". A session cannot use a less strict mode.", s.title(r.GetPinnedMode()))
	}
	if r.GetWinning() != "" {
		winning = kit.T("%s overrides the profile's mode.", r.GetWinning())
	}
	if r.GetSkipped() {
		skipped = kit.T("The agent does not ask before risky commands in this session.")
	}
	configured := s.mode.GetValue()
	if value, err := icebath.DecodeValue(configured); err == nil {
		if word, ok := value.(string); ok {
			configured = word
		}
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		kit.Facts(
			kit.Fact{Label: kit.T("Profile mode"), Value: s.title(configured), Tone: tone(configured)},
			kit.Fact{Label: kit.T("Session mode"), Value: own},
			kit.Fact{Label: kit.T("Active mode"), Value: s.title(r.GetEffectiveMode()), Tone: tone(r.GetEffectiveMode())},
		),
		banners(style.Warning, launched, pinned, winning, skipped),
	)
}

// off asks for confirmation before turning approvals off.
func (a approvals) off(title string, run func(ctx context.Context) error) {
	a.env.Confirm(kit.Confirmation{
		Title: title, Tone: style.Danger, Yes: kit.T("Stop asking"), No: kit.T("Cancel"), Run: run,
		Body: kit.T("Let the agent run every risky command without asking you? Only blocked commands are still refused."),
	})
}

// askMode lets the user choose the profile's mode.
func (a approvals) askMode(s approvalsState) {
	options := make([]kit.Choice, 0, len(s.mode.GetOptions())+1)
	for _, o := range s.mode.GetOptions() {
		choice := kit.Choice{Value: o.GetValue(), Label: o.GetTitle(), About: o.GetDescription(), Disabled: o.GetUnavailable()}
		if o.GetCurrent() {
			choice.Badge = kit.T("Current")
		}
		options = append(options, choice)
	}
	options = append(options, kit.Choice{Value: "default", Label: kit.T("Default"), About: kit.T("The built-in icebath mode")})
	title := kit.T("Profile mode")
	a.env.Choose(kit.Choosing{Title: title, Options: options, Pick: func(ctx context.Context, mode string) error {
		if mode == modeOff {
			a.off(title, func(ctx context.Context) error { return a.setMode(ctx, mode) })
			return nil
		}
		return a.setMode(ctx, mode)
	}})
}

// askSessionMode lets the user choose the session's mode from the modes the server allows.
func (a approvals) askSessionMode(r *approvalsv1.ListResponse) {
	title := kit.T("Session mode")
	if len(r.GetSessionChoices()) == 0 {
		a.env.Notify(style.Warning, title, kit.T("The mode was set for every session when the server started, so you cannot change it for this session."))
		return
	}
	// Following the profile is an empty mode, but a choice needs a value.
	const follow = "follow"
	options := make([]kit.Choice, 0, len(r.GetSessionChoices()))
	for _, m := range r.GetSessionChoices() {
		choice := kit.Choice{Value: kit.Or(m.GetValue(), follow), Label: m.GetTitle(), About: m.GetAbout()}
		if m.GetValue() == r.GetSessionMode() {
			choice.Badge = kit.T("Current")
		}
		options = append(options, choice)
	}
	a.env.Choose(kit.Choosing{Title: title, Options: options, Pick: func(ctx context.Context, mode string) error {
		switch mode {
		case follow:
			return a.skip(ctx, "", false)
		case modeOff:
			a.off(title, func(ctx context.Context) error { return a.skip(ctx, mode, false) })
			return nil
		}
		return a.skip(ctx, mode, false)
	}})
}
