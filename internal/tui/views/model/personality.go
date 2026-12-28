package model

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the personalities view.
const (
	tabPersonalities = "personalities"
	tabCommands      = "commands"
)

// personalityKeys are the settings shown in the personalities view.
var personalityKeys = []string{keyPersonality, keyPersonalities, keyQuick}

// personalityView shows the profile's personalities and quick commands. Its argument is the personality to select first, or
// "quick-commands".
var personalityView = component.New(func(c *state.Ctx, arg string) element.Node {
	set := useSettings(c, personalityKeys...)
	at := tabPersonalities
	if firstWord(arg) == "quick-commands" {
		at = tabCommands
	}
	page := state.UseMemo(c, func() *landing { return &landing{} }, state.OnMount)
	return kit.Body(kit.BodyProps{}, element.Provide(landings, page, kit.Tabs(at,
		kit.Tab{ID: tabPersonalities, Label: kit.T("Personalities"), Content: personalitiesTab(personalityProps{set: set, start: arg})},
		kit.Tab{ID: tabCommands, Label: kit.T("Quick commands"), Content: quickTab(set.Value)},
	)))
})

// persona is a personality from the profile or a built-in personality.
type persona struct {
	name  string
	about string
	own   *agentv1.Personality // The saved personality. Nil means a built-in personality.
}

// neutral is the name for talking without a personality.
const neutral = "none"

// personalityProps are the props of personalitiesTab.
type personalityProps struct {
	set   kit.Query[*settings]
	start string
}

// personalitiesTab lists the personalities.
var personalitiesTab = component.New(func(c *state.Ctx, props personalityProps) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	set := props.set.Value
	selected, choose := state.UseState(c, props.start)
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.PersonalitiesResponse, error) {
		return agent(env).Personalities(ctx, &agentv1.PersonalitiesRequest{})
	})
	useReload(c, listed.Reload, set)
	used := kit.Or(strings.ToLower(strings.TrimSpace(set.text(keyPersonality))), neutral)

	edit := func(p *agentv1.Personality, there bool) { editPersonality(env, p, there, listed.Reload) }
	show := func(p persona) { env.Show(p.name, personaDetail(p)) }
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A personality sets how the agent talks. The personality in use also applies to new sessions."),
		Actions: []kit.Action{{Label: kit.T("New personality"), Key: "a", Primary: true, Do: func() { edit(&agentv1.Personality{}, false) }}},
	}, failure(props.set.Err), kit.Load(listed, func(r *agentv1.PersonalitiesResponse) element.Node {
		return focused(kit.Table(kit.TableProps[persona]{
			Label: kit.T("Personalities"), Items: personas(set, r.GetPersonalities()), Key: func(p persona) string { return p.name },
			Selected: state.Bind(selected, choose),
			Columns: []kit.Column[persona]{
				{Title: kit.T("Personality"), Width: 20, Text: func(p persona) string {
					if p.name == used {
						return "● " + p.name
					}
					return "  " + p.name
				}, Tone: func(p persona) style.Tone {
					if p.name == used {
						return style.Primary
					}
					return style.Neutral
				}},
				{Title: kit.T("From"), Width: 10, Quiet: true, Text: func(p persona) string {
					if p.own != nil {
						return kit.T("You")
					}
					return kit.T("icebath")
				}},
				{Title: kit.T("About"), Width: style.Fr(1), Text: func(p persona) string { return p.about }},
			},
			OnOpen: show,
			Actions: func(p persona) []kit.Action {
				change := kit.Action{Label: kit.T("Edit"), Key: "e", Do: func() { edit(p.own, true) }}
				if p.own == nil {
					change = kit.Action{Label: kit.T("Write your own version"), Key: "e", Hidden: p.name == neutral, Do: func() {
						edit(&agentv1.Personality{Name: p.name}, true)
					}}
				}
				return []kit.Action{
					{Label: kit.T("Use"), Key: "u", Primary: true, Disabled: p.name == used,
						Run: func(ctx context.Context) error { return usePersona(ctx, env, session, p.name) }},
					{Label: kit.T("Details"), Key: "i", Do: func() { show(p) }},
					change,
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: p.own == nil,
						Confirm: kit.T("Remove the personality %s? Its instructions will be deleted. If it is in use, the agent continues without a personality.", p.name),
						Run: func(ctx context.Context) error {
							answer, err := agent(env).RemovePersonality(ctx, &agentv1.RemovePersonalityRequest{Name: p.name})
							if err != nil {
								return err
							}
							gone(env, answer.GetRemoved(), kit.T("Personality removed"))
							listed.Reload()
							return nil
						}},
				}
			},
		}))
	}))
})

// personas returns every available personality: none, the built-in ones, and the profile's personalities, which replace built-in ones with
// the same name.
func personas(set *settings, own []*agentv1.Personality) []persona {
	all := []persona{{name: neutral, about: kit.T("The agent talks in its own way.")}}
	for _, o := range set.options(keyPersonality) {
		if o.GetValue() != "" && o.GetValue() != neutral {
			all = append(all, persona{name: o.GetValue(), about: o.GetDescription()})
		}
	}
	for _, p := range own {
		mine := persona{name: p.GetName(), about: kit.Or(p.GetDescription(), p.GetSystemPrompt(), joined(p.GetTone(), p.GetStyle())), own: p}
		if at := slices.IndexFunc(all, func(o persona) bool { return o.name == p.GetName() }); at >= 0 {
			all[at] = mine
			continue
		}
		all = append(all, mine)
	}
	return all
}

// personaDetail shows a personality's description, tone, style and instructions.
func personaDetail(p persona) element.Node {
	if p.own == nil {
		return component.Text(p.about)
	}
	var prompt element.Node
	if p.own.GetSystemPrompt() != "" {
		prompt = kit.Section(kit.T("Instructions"), component.Text(p.own.GetSystemPrompt()))
	}
	return component.Col(component.Props{Gap: 1}, kit.Facts(
		kit.Fact{Label: kit.T("Description"), Value: p.own.GetDescription()},
		kit.Fact{Label: kit.T("Tone"), Value: p.own.GetTone()},
		kit.Fact{Label: kit.T("Style"), Value: p.own.GetStyle()},
	), prompt)
}

// usePersona switches the agent to a personality. In a session it runs the slash command, which changes the session and the profile
// together. Without a session it changes the setting for new sessions.
func usePersona(ctx context.Context, env *kit.Env, session kit.Session, name string) error {
	if session.ID != "" {
		answer, err := agent(env).Command(ctx, &agentv1.CommandRequest{
			SessionId: session.ID, Line: "/personality " + name, Surface: kit.Surface, Folder: session.Folder, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		if answer.GetOutcome() != "ran" {
			return errors.New(answer.GetOutput())
		}
		env.Notify(style.Success, kit.T("Personality"), answer.GetOutput())
		return nil
	}
	value := name
	if name == neutral {
		value = ""
	}
	note, err := save(ctx, env, icebath.SettingValue{Key: keyPersonality, Value: value})
	if err == nil {
		env.Notify(style.Success, kit.T("Personality"), note)
	}
	return err
}

// editPersonality asks for a personality's details and saves them. An existing personality keeps its name.
func editPersonality(env *kit.Env, p *agentv1.Personality, there bool, done func()) {
	title := kit.T("New personality")
	var hide []string
	if there {
		title, hide = kit.T("Edit %s", p.GetName()), []string{"name"}
	}
	env.Ask(title, kit.FormProps{
		Message: p, Hide: hide, Yes: kit.T("Save"), Lines: []string{"system_prompt"},
		Labels: map[string]string{
			"name": kit.T("Name"), "description": kit.T("Description"), "system_prompt": kit.T("Instructions"),
			"tone": kit.T("Tone"), "style": kit.T("Style"),
		},
		Hints: map[string]string{
			"name":          kit.T("Lowercase letters, digits, hyphens and underscores, for example calm."),
			"description":   kit.T("A short description for the list."),
			"system_prompt": kit.T("Who the agent is and how it acts. A personality needs instructions, a tone or a style."),
			"tone":          kit.T("How it sounds, for example warm and patient."),
			"style":         kit.T("How it writes, for example in short sentences without jargon."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := agent(env).SavePersonality(ctx, &agentv1.SavePersonalityRequest{Personality: m.(*agentv1.Personality)})
			if err == nil {
				env.Notify(style.Success, kit.T("Personality saved"), answer.GetPersonality().GetName())
				done()
			}
			return err
		},
	})
}
