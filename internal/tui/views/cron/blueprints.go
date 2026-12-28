package cron

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/google/uuid"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// blueprintsTab lists the job templates beside the selected template's details. If ref is a blueprint's key or title, that blueprint
// is selected first.
var blueprintsTab = component.New(func(c *state.Ctx, ref string) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*cronv1.BlueprintsResponse, error) {
		return service(env).Blueprints(ctx, &cronv1.BlueprintsRequest{})
	})
	items := listed.Value.GetBlueprints()
	selected, current := useRow(c, items, (*cronv1.Blueprint).GetKey)
	state.UseEffect(c, func() state.Cleanup {
		words := strings.Fields(ref)
		for _, b := range items {
			if len(words) > 0 && (strings.EqualFold(b.GetKey(), words[0]) || strings.EqualFold(b.GetTitle(), ref)) {
				selected.Set(b.GetKey())
			}
		}
		return nil
	}, state.On(len(items)))
	setUp := func(b *cronv1.Blueprint) {
		env.Dialog(kit.Dialog{Title: b.GetTitle(), Width: 84, Body: func(shut func()) element.Node {
			return fillForm(fillProps{blueprint: b, shut: shut})
		}})
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Ready-made jobs. Choose a blueprint and fill in its details."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: listed.Reload}},
	},
		kit.Load(listed, func(*cronv1.BlueprintsResponse) element.Node {
			table := kit.Table(kit.TableProps[*cronv1.Blueprint]{
				Label: kit.T("Blueprints"), Items: items, Key: (*cronv1.Blueprint).GetKey, Selected: selected, Filter: true,
				Empty: kit.T("There are no blueprints."),
				Columns: []kit.Column[*cronv1.Blueprint]{
					{Title: kit.T("Blueprint"), Width: style.Fr(1), Text: (*cronv1.Blueprint).GetTitle},
					{Title: kit.T("Kind"), Width: 12, Quiet: true, Text: (*cronv1.Blueprint).GetCategoryTitle},
				},
				OnOpen: setUp,
				Actions: func(b *cronv1.Blueprint) []kit.Action {
					return []kit.Action{{Label: kit.T("Set up"), Key: "a", Primary: true, Do: func() { setUp(b) }}}
				},
			})
			if current == nil {
				return table
			}
			return kit.Split("cron-blueprints", 0.5, table, blueprintDetail(*current))
		}))
})

// blueprintDetail shows a blueprint's description, its inputs and its setup.
func blueprintDetail(b *cronv1.Blueprint) element.Node {
	asks := make([]kit.Fact, len(b.GetSlots()))
	for i, s := range b.GetSlots() {
		asks[i] = kit.Fact{Label: kit.Or(s.GetLabel(), s.GetName()), Value: kit.Or(s.GetHelp(), s.GetDefault(), "-")}
	}
	var slots element.Node
	if len(asks) > 0 {
		slots = kit.Section(kit.T("Details to fill in"), kit.Facts(asks...))
	}
	return scroll(kit.Strong(b.GetTitle()), component.Text(b.GetDescription()), slots, kit.Facts(
		kit.Fact{Label: kit.T("Skills"), Value: strings.Join(b.GetSkills(), ", ")},
		kit.Fact{Label: kit.T("Delivers to"), Value: b.GetDeliver()},
		kit.Fact{Label: kit.T("Extension"), Value: b.GetPlugin()},
	))
}

// filled is the user's input for a blueprint.
type filled struct {
	Name, Deliver string
	Values        map[string]string // Values by slot name
}

// fillProps are the props of fillForm.
type fillProps struct {
	blueprint *cronv1.Blueprint
	shut      func()
}

// fillForm asks for a blueprint's values and creates the job.
var fillForm = component.New(func(c *state.Ctx, props fillProps) element.Node {
	env, b := kit.Use(c), props.blueprint
	start := filled{Deliver: b.GetDeliver(), Values: map[string]string{}}
	for _, s := range b.GetSlots() {
		start.Values[s.GetName()] = s.GetDefault()
	}
	return component.Form(component.FormProps[filled]{
		Field: component.Field[filled]{Props: component.Props{Style: style.Style{MaxHeight: style.Full}}, Value: state.Default(start)},
		Action: func(ctx context.Context, f filled) error {
			answer, err := service(env).Fill(ctx, &cronv1.FillRequest{
				Key: b.GetKey(), Name: f.Name, Deliver: f.Deliver, Values: f.Values, RequestId: uuid.NewString(),
			})
			if err != nil {
				return errors.New(kit.Said(err))
			}
			props.shut()
			told(env, kit.T("%s is scheduled", answer.GetJob().GetTitle()), answer.GetNotices())
			env.Push(answer.GetJob().GetTitle(), jobPage(answer.GetJob().GetId()))
			return nil
		},
		Render: func(form state.Binding[filled]) element.Node {
			fields := []element.Node{kit.Quiet(b.GetDescription())}
			for _, s := range b.GetSlots() {
				fields = append(fields, slotField(s, form))
			}
			deliver := form.Field(func(f *filled) *string { return &f.Deliver })
			fields = append(fields,
				component.Input(component.InputProps{TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{Label: kit.T("Name")}, Value: form.Field(func(f *filled) *string { return &f.Name }),
					},
					Placeholder: b.GetTitle(),
				}}),
				deliverField(env, kit.T("Deliver to"), kit.T("Where the results go. Leave empty to get them as an icebath notice."), deliver),
				component.Row(component.Props{Gap: 1, JustifyContent: style.End},
					component.Button(component.ButtonProps{Props: component.Props{
						Label: kit.T("Cancel"), Style: style.Style{Height: 1}, Listeners: kit.OnClick(props.shut),
					}}),
					component.Button(component.ButtonProps{Submit: true, Props: component.Props{
						Label: kit.T("Create job"),
						Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
					}}),
				))
			return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: style.Full, MinHeight: 6}}},
				component.Col(component.Props{Gap: 1}, fields...))
		},
	})
})

// slotField returns the input for a blueprint slot: a list if the slot has options, and a text field otherwise.
func slotField(s *cronv1.Slot, form state.Binding[filled]) element.Node {
	name := s.GetName()
	value := form.Map(
		func(f filled) string { return f.Values[name] },
		func(next string) filled {
			f := form.Get()
			f.Values = maps.Clone(f.Values)
			f.Values[name] = next
			return f
		})
	field := component.Field[string]{
		Props: component.Props{Key: name, Label: kit.Or(s.GetLabel(), kit.Humanize(name))},
		Hint:  s.GetHelp(), Value: value, Required: !s.GetOptional() && s.GetDefault() == "",
	}
	if len(s.GetOptions()) == 0 {
		return component.Input(component.InputProps{TextField: component.TextField{Field: field, Placeholder: s.GetDefault()}})
	}
	options := make([]component.Choice[string], 0, len(s.GetOptions())+2)
	if s.GetOptional() {
		options = append(options, component.Choice[string]{Item: component.Item{ID: "none", Label: kit.T("None")}})
	}
	listed := value.Get() == ""
	for _, o := range s.GetOptions() {
		listed = listed || o == value.Get()
		options = append(options, component.Choice[string]{Item: component.Item{Label: kit.Humanize(o)}, Value: o})
	}
	if !listed {
		options = append(options, component.Choice[string]{Item: component.Item{Label: value.Get()}, Value: value.Get()})
	}
	choices := component.Choices[string]{Options: options, Filter: component.Filter{Show: !s.GetStrict()}}
	if !s.GetStrict() {
		choices.OnCustom = value.Set
	}
	return component.Select(component.SelectProps[string]{Field: field, Choices: choices})
}
