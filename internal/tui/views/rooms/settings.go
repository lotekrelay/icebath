package rooms

import (
	"context"

	"github.com/google/uuid"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// settingsTab shows a room's purpose, its notes and who answers in it, with actions to edit the settings and to rename or disband the
// room.
var settingsTab = component.New(func(c *state.Ctx, props *followed) element.Node {
	env := kit.Use(c)
	r, s := props.room, props.settings
	known := castOf(r.GetMembers(), props.events)
	about := []kit.Fact{
		{Label: kit.T("Name"), Value: r.GetName()},
		{Label: kit.T("Created"), Value: when(r.GetCreated())},
		{Label: kit.T("Changed"), Value: when(r.GetUpdated())},
		{Label: kit.T("Disbanded"), Value: when(r.GetDisbanded())},
		{Label: kit.T("Events in the log"), Value: kit.Number(r.GetLatest())},
		{Label: kit.T("ID"), Value: r.GetId()},
	}
	var answers, purpose, notes element.Node
	if s != nil {
		lead := ""
		if s.GetLead() != "" {
			lead = known.name(s.GetLead())
		}
		answers = kit.Section(kit.T("When a message does not mention anyone"), kit.Facts(
			kit.Fact{Label: kit.T("Who answers"), Value: routingWords(s.GetRouting())},
			kit.Fact{Label: kit.T("Lead"), Value: lead}))
		purpose = kit.Section(kit.T("Purpose"), written(s.GetPurpose(), kit.T("No purpose is set.")))
		notes = kit.Section(kit.T("Notes for every member"), written(s.GetNotes(), kit.T("There are no notes.")))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Edit the settings"), Key: "e", Primary: true, Disabled: !live(r), Do: func() {
			env.Push(kit.T("%s settings", r.GetName()), editSettings(r))
		}},
		renameAction(env, r),
		disbandAction(env, r),
	}}, scroll(purpose, notes, answers, kit.Section(kit.T("The room"), kit.Facts(about...))))
})

// written shows a text from the settings, or the none text if it is empty.
func written(text, none string) element.Node {
	if text == "" {
		return kit.Quiet(none)
	}
	return component.Markdown(component.MarkdownProps{Content: text})
}

// editSettings is the page for changing a room's settings. It starts with the settings the room has when the page opens.
var editSettings = component.New(func(c *state.Ctx, r *roomsv1.Room) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.SettingsResponse, error) {
		return service(env).Settings(ctx, &roomsv1.SettingsRequest{Room: r.GetId()})
	}, r.GetId())
	return kit.Load(read, func(s *roomsv1.SettingsResponse) element.Node {
		return settingsForm(settingsFormProps{room: r, start: s.GetSettings()})
	})
})

// settingsFormProps are the props of settingsForm.
type settingsFormProps struct {
	room  *roomsv1.Room
	start *roomsv1.ContextSet
}

// rules is the edited version of a room's settings.
type rules struct {
	Purpose, Notes, Routing, Lead string
}

// settingsForm shows the controls for a room's settings.
var settingsForm = component.New(func(c *state.Ctx, props settingsFormProps) element.Node {
	env := kit.Use(c)
	r, was := props.room, props.start
	edited := state.UseBinding(c, state.Default(rules{was.GetPurpose(), was.GetNotes(), kit.Or(was.GetRouting(), "everyone"), was.GetLead()}))
	limits := useLimits(c)
	save := useSaving(c)
	now := edited.Get()
	apply := func() {
		save.run(func(ctx context.Context) error {
			request := &roomsv1.ConfigureRequest{
				Room: r.GetId(), Id: uuid.NewString(), Purpose: now.Purpose, Notes: now.Notes, Routing: &now.Routing,
			}
			if now.Routing == "lead" {
				request.Lead = &now.Lead
			}
			_, err := service(env).Configure(ctx, request)
			return err
		}, func() {
			told(env, r, kit.T("The settings are saved"))
			env.Back()
		})
	}
	modes := limits.Value.GetRouting()
	if len(modes) == 0 {
		modes = []string{now.Routing}
	}
	routing := make([]component.Choice[string], len(modes))
	for i, mode := range modes {
		routing[i] = component.Choice[string]{Item: component.Item{ID: mode, Label: routingWords(mode)}, Value: mode}
	}
	var lead element.Node
	if now.Routing == "lead" {
		members := make([]component.Choice[string], len(r.GetMembers()))
		for i, m := range r.GetMembers() {
			members[i] = component.Choice[string]{Item: component.Item{ID: m.GetId(), Label: memberName(m)}, Value: m.GetId()}
		}
		lead = component.Select(component.SelectProps[string]{
			Field: component.Field[string]{Props: component.Props{Label: kit.T("Lead")}, Hint: kit.T("The member who picks who answers."),
				Value: edited.Field(func(s *rules) *string { return &s.Lead })},
			Choices: component.Choices[string]{Options: members}, Placeholder: kit.T("Pick a member"),
		})
	}
	area := func(label, hint string, focus bool, at func(*rules) *string) element.Node {
		return component.TextArea(component.TextAreaProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: label, AutoFocus: focus}, Hint: hint, Value: edited.Field(at),
		}}, Rows: 3, MaxRows: 10, ExternalEditor: true, OnEditorError: func(err error) { env.Fail(kit.T("Open the editor"), err) }})
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Changes take effect with the next message."), Group: kit.T("Room settings"),
		Actions: []kit.Action{
			{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: save.busy, Do: apply},
			{Label: kit.T("Cancel"), Do: func() { env.Back() }},
		},
	}, save.status(), scroll(
		area(kit.T("Purpose"), kit.T("The room's purpose. Every member reads it."), true, func(s *rules) *string { return &s.Purpose }),
		area(kit.T("Notes"), kit.T("Information for every member."), false, func(s *rules) *string { return &s.Notes }),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{Props: component.Props{Label: kit.T("Who answers")},
				Hint: kit.T("Who answers a message that does not mention anyone."), Value: edited.Field(func(s *rules) *string { return &s.Routing })},
			Choices: component.Choices[string]{Options: routing},
		}),
		lead,
	))
})
