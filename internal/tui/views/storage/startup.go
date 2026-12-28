package storage

import (
	"context"
	"errors"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Settings for the server's automatic cleanup.
const (
	settingPrune   = "sessions.auto_prune"
	settingArchive = "sessions.auto_archive"
)

// cleanupSettings lists all automatic cleanup settings in the order the view shows them.
var cleanupSettings = []string{
	settingPrune, "sessions.retention_days", settingArchive, "sessions.auto_archive_days", "sessions.min_interval_hours",
	"sessions.vacuum_after_prune", "sessions.min_vacuum_interval_days",
}

// cleanup has the automatic cleanup settings and the sessions they would delete.
type cleanup struct {
	settings []*configv1.Setting
	guess    *sessionsv1.PruneEstimate
}

// setting returns the setting with a key.
func (s *cleanup) setting(key string) *configv1.Setting {
	if s != nil {
		for _, one := range s.settings {
			if one.GetKey() == key {
				return one
			}
		}
	}
	return nil
}

// isOn reports whether an on/off setting is on.
func isOn(s *configv1.Setting) bool {
	return s.GetValue() == "true" || s.GetValue() == "" && s.GetDefaultValue() == "true"
}

// ran runs a server slash command and returns its output. It ignores the client actions in the answer because the command would only
// open the view that is already running it.
func ran(ctx context.Context, env *kit.Env, line string) (string, error) {
	answer, err := agentv1connect.NewAgentServiceClient(env.Conn()).Command(ctx, &agentv1.CommandRequest{
		SessionId: env.Session().ID, Line: line, Surface: kit.Surface, Folder: kit.Or(env.Session().Folder, env.Folder), RequestId: uuid.NewString(),
	})
	if err != nil {
		return "", err
	}
	if answer.GetOutcome() != "ran" {
		return "", errors.New(kit.Or(answer.GetOutput(), kit.T("The command failed.")))
	}
	return answer.GetOutput(), nil
}

// askAutoPrune turns automatic cleanup on or off or postpones the reminder about it, like /autoprune.
func askAutoPrune(env *kit.Env, verb string, done func()) {
	title, body, tone := kit.T("Turn automatic cleanup on"),
		kit.T("Delete sessions that were not used during the retention time each time the server starts? Pinned sessions are kept."), style.Danger
	switch verb {
	case "off":
		title, tone = kit.T("Turn automatic cleanup off"), style.ToneAuto
		body = kit.T("Keep old sessions? The server will also stop warning you when the disk is nearly full.")
	case "later":
		title, tone = kit.T("Remind me in a week"), style.ToneAuto
		body = kit.T("Wait one week before asking again whether to delete old sessions when the disk is nearly full?")
	}
	env.Confirm(kit.Confirmation{Title: title, Body: body, Tone: tone, Run: func(ctx context.Context) error {
		text, err := ran(ctx, env, "/autoprune "+verb)
		if err != nil {
			return err
		}
		if done != nil {
			done()
		}
		env.Notify(style.Success, title, text)
		return nil
	}})
}

// startup shows the automatic cleanup settings and lets the user change them.
var startup = component.New(func(c *state.Ctx, s *cleaning) element.Node {
	env := kit.Use(c)
	config := configv1connect.NewConfigServiceClient(env.Conn())
	read := kit.UseQuery(c, func(ctx context.Context) (*cleanup, error) {
		out := &cleanup{}
		for _, key := range cleanupSettings {
			answer, err := config.Get(ctx, &configv1.GetRequest{Key: key, Profile: s.profile})
			if err != nil {
				return nil, err
			}
			out.settings = append(out.settings, answer.GetSetting())
		}
		guess, err := stored(env).Prune(ctx, &sessionsv1.PruneRequest{
			Filter: &sessionsv1.Filter{Profile: s.profile}, Estimate: true,
		})
		if err != nil {
			return nil, err
		}
		out.guess = guess.GetEstimate()
		return out, nil
	})
	var rows []*configv1.Setting
	if read.Value != nil {
		rows = read.Value.settings
	}
	selected := rowsOf(c, s.setting, rows, (*configv1.Setting).GetKey)
	save := func(ctx context.Context, one *configv1.Setting, value, tag string, consented bool) error {
		answer, err := config.Set(ctx, &configv1.SetRequest{Key: one.GetKey(), Value: value, Tag: tag, Profile: s.profile, Consented: consented})
		if err != nil {
			return err
		}
		read.Reload()
		env.Notify(style.Success, kit.T("%s was changed", one.GetTitle()), answer.GetNote())
		return nil
	}
	change := func(one *configv1.Setting) {
		switch {
		case one.GetLocked() != "":
			env.Notify(style.Warning, one.GetTitle(), one.GetLocked())
		case one.GetKey() == settingPrune && s.profile == "":
			verb := "on"
			if isOn(one) {
				verb = "off"
			}
			askAutoPrune(env, verb, read.Reload)
		case one.GetKind() == configv1.Kind_KIND_TOGGLE:
			next := "true"
			if isOn(one) {
				next = "false"
			}
			body := kit.T("Turn \"%s\" on?", one.GetTitle())
			if next == "false" {
				body = kit.T("Turn \"%s\" off?", one.GetTitle())
			} else if one.GetConsent() != "" {
				body = one.GetConsent()
			}
			env.Confirm(kit.Confirmation{Title: one.GetTitle(), Body: line(one.GetDescription()) + " " + body, Run: func(ctx context.Context) error {
				return save(ctx, one, next, "", next == "true")
			}})
		default:
			env.Prompt(kit.Prompt{
				Title: one.GetTitle(), Label: kit.Or(one.GetInputTag(), one.GetTitle()), Value: one.GetInput(),
				Hint: line(one.GetDescription() + " " + one.GetHelp()), Yes: kit.T("Save"),
				Submit: func(ctx context.Context, value string) error { return save(ctx, one, value, one.GetInputTag(), false) },
			})
		}
	}
	prune := read.Value.setting(settingPrune)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Turn automatic cleanup on"), Key: "c", Tone: style.Danger, Hidden: !read.Loaded || isOn(prune), Do: func() { change(prune) }},
		{Label: kit.T("Turn automatic cleanup off"), Key: "c", Hidden: !read.Loaded || !isOn(prune), Do: func() { change(prune) }},
		{Label: kit.T("Remind me in a week"), Key: "w", Hidden: s.profile != "" || !read.Loaded || isOn(prune),
			Do: func() { askAutoPrune(env, "later", read.Reload) }},
		{Label: kit.T("All settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "sessions") }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(r *cleanup) element.Node {
			return column(
				standing(r),
				focused(kit.Table(kit.TableProps[*configv1.Setting]{
					Label: kit.T("Cleanup"), Items: r.settings, Key: (*configv1.Setting).GetKey, Selected: selected, NoSort: true,
					Columns: []kit.Column[*configv1.Setting]{
						{Title: kit.T("Setting"), Width: 24, Text: (*configv1.Setting).GetTitle},
						{Title: kit.T("Value"), Width: 14, Text: (*configv1.Setting).GetShown, Tone: func(one *configv1.Setting) style.Tone {
							if one.GetChanged() {
								return style.Primary
							}
							return style.ToneAuto
						}},
						{Title: kit.T("Description"), Width: style.Fr(1), Quiet: true, Text: func(one *configv1.Setting) string { return line(one.GetDescription()) }},
					},
					OnOpen: change,
					Actions: func(one *configv1.Setting) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Change"), Key: "e", Primary: true, Disabled: one.GetLocked() != "", Do: func() { change(one) }},
							{Label: kit.T("Reset to default"), Key: "u", Hidden: !one.GetChanged() || one.GetLocked() != "",
								Run: func(ctx context.Context) error {
									_, err := config.Unset(ctx, &configv1.UnsetRequest{Key: one.GetKey(), Profile: s.profile, RequestId: uuid.NewString()})
									if err == nil {
										read.Reload()
										env.Done(kit.T("%s was reset to its default", one.GetTitle()))
									}
									return err
								}},
						}
					},
				})),
			)
		}),
	)
})

// standing describes the automatic cleanup and the number of sessions ready to delete.
func standing(r *cleanup) element.Node {
	retention, archive := r.setting("sessions.retention_days").GetShown(), r.setting("sessions.auto_archive_days").GetShown()
	tone, first := style.Neutral, kit.T("The server keeps old sessions. When cleanup is on, it deletes sessions that were not used for %s.", retention)
	if isOn(r.setting(settingPrune)) {
		tone, first = style.Primary, kit.T("The server deletes sessions that were not used for %s, each time it starts and while it runs.", retention)
	}
	second := kit.T("No session is old enough.")
	if n := r.guess.GetPrunable(); n > 0 {
		second = kit.N(n, "%d session is old enough, with %s of messages.", "%d sessions are old enough, with %s of messages.",
			n, kit.Size(float64(r.guess.GetPrunableBytes())))
	}
	third := ""
	if isOn(r.setting(settingArchive)) {
		third = kit.T("It archives sessions that were not used for %s.", archive)
	}
	return component.Col(component.Props{FlexShrink: style.Off}, kit.Banner(tone, first), kit.Quiet(line(second+" "+third)))
}
