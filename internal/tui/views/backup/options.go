package backup

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// optionsProps are the props of optionsForm.
type optionsProps struct {
	planner *planner
	source  *migratev1.Source // Nil until it is loaded
	ask     *migratev1.Ask    // The current import request
	parts   []string          // Part names in the export, such as bot names
}

// optionsForm has the fields that affect the whole import. They are applied together.
var optionsForm = component.New(func(c *state.Ctx, props optionsProps) element.Node {
	env := kit.Use(c)
	draft := state.UseBinding(c, state.Default(cloned(props.ask)))
	profiles := useProfiles(c)
	now := draft.Get()
	change := func(fn func(*migratev1.Ask)) {
		draft.Update(func(was *migratev1.Ask) *migratev1.Ask {
			next := cloned(was)
			fn(next)
			return next
		})
	}
	text := func(label, hint, value string, set func(a *migratev1.Ask, next string)) element.Node {
		return input(label, hint, "", state.Bind(value, func(next string) { change(func(a *migratev1.Ask) { set(a, next) }) }))
	}

	fields := []element.Node{
		text(kit.T("Read from"), kit.T("The app's folder or file on the server's computer. Leave this empty to use the first location that the server finds."),
			now.GetPlace(), func(a *migratev1.Ask, next string) { a.Place = next }),
		toggle(kit.T("Import keys and passwords"), kit.T("They are saved in the profile. If this is off, secrets are not imported."),
			state.Bind(now.GetKeys(), func(on bool) { change(func(a *migratev1.Ask) { a.Keys = on }) })),
		pickOne(kit.T("When the profile has a different version"), kit.T("This applies to every conflict that you have not settled individually."),
			[]kit.Choice{
				{Value: "", Label: kit.T("Keep yours")},
				{Value: settleReplace, Label: settleWords(settleReplace)},
				{Value: settleRename, Label: settleWords(settleRename)},
			}, strings.TrimPrefix(now.GetSettle(), settleKeep), func(next string) { change(func(a *migratev1.Ask) { a.Settle = next }) }),
		withButton(text(kit.T("Into the profile"), kit.T("Leave this empty to use this window's profile. Enter a new name to create a profile."),
			now.GetInto(), func(a *migratev1.Ask, next string) { a.Into = next }), kit.T("Choose"), kit.T("Choose a profile"), func() {
			options := make([]kit.Choice, len(profiles))
			for i, name := range profiles {
				options[i] = kit.Choice{Value: name}
			}
			env.Choose(kit.Choosing{Title: kit.T("Into the profile"), Options: options, Custom: true, Pick: func(_ context.Context, name string) error {
				change(func(a *migratev1.Ask) { a.Into = name })
				return nil
			}})
		}),
	}
	if presets := props.source.GetPresets(); len(presets) > 0 {
		options := []kit.Choice{{Value: "", Label: kit.T("Default parts")}}
		for _, p := range presets {
			options = append(options, kit.Choice{Value: p.GetName(), Label: p.GetTitle()})
		}
		fields = append(fields, pickOne(kit.T("Part selection"), kit.T("Parts that you have turned on or off on the \"Parts\" tab do not change."), options,
			now.GetPreset(), func(next string) { change(func(a *migratev1.Ask) { a.Preset = next }) }))
	}
	if len(props.parts) > 1 {
		options := make([]component.Choice[string], len(props.parts))
		for i, name := range props.parts {
			options[i] = component.Choice[string]{Item: component.Item{Label: name}, Value: name}
		}
		fields = append(fields, component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: kit.T("Only these"), Style: style.Style{MaxHeight: 8}}, Hint: kit.T("Leave this empty to import all of them."),
				Value: state.Bind(now.GetParts(), func(next []string) { change(func(a *migratev1.Ask) { a.Parts = next }) }),
			},
			Choices: component.Choices[string]{Options: options},
		}))
	}
	for _, f := range props.source.GetFields() {
		fields = append(fields, text(f.GetTitle(), f.GetAbout(), now.GetValues()[f.GetName()], func(a *migratev1.Ask, next string) {
			if a.Values == nil {
				a.Values = map[string]string{}
			}
			a.Values[f.GetName()] = next
			if next == "" {
				delete(a.Values, f.GetName())
			}
		}))
	}
	if props.source.GetPasted() {
		fields = append(fields, component.TextArea(component.TextAreaProps{Rows: 3, MaxRows: 8, TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Pasted export")}, Hint: kit.T("Leave this empty to read the app's files instead."),
				Value: state.Bind(now.GetText(), func(next string) { change(func(a *migratev1.Ask) { a.Text = next }) }),
			},
		}}))
	}
	fields = append(fields, toggle(kit.T("Continue while the app is running"), kit.T("The app can change its files during the import."),
		state.Bind(now.GetAnyway(), func(on bool) { change(func(a *migratev1.Ask) { a.Anyway = on }) })))

	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Import options"), Actions: []kit.Action{
		{Label: kit.T("Plan with these options"), Key: "ctrl+s", Global: true, Primary: true, Disabled: proto.Equal(now, props.ask), Do: func() {
			props.planner.set(func(a *migratev1.Ask) {
				proto.Reset(a)
				proto.Merge(a, now)
			})
		}},
	}}, scroll(fields...))
})

// pickOne is a select field for a short list of options.
func pickOne(label, hint string, options []kit.Choice, value string, set func(string)) element.Node {
	all := make([]component.Choice[string], len(options))
	for i, o := range options {
		all[i] = component.Choice[string]{Item: component.Item{ID: "option-" + o.Value, Label: kit.Or(o.Label, o.Value)}, Value: o.Value}
	}
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: state.Bind(value, set)},
		Choices: component.Choices[string]{Options: all},
	})
}
