package sessions

import (
	"context"
	"errors"
	"maps"
	"strings"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// narrow asks for conditions to filter the listed sessions.
func narrow(env *kit.Env, b *browsing) {
	env.Dialog(kit.Dialog{Title: kit.T("Filter the sessions"), Width: 96, Body: func(shut func()) element.Node {
		return conditions(conditionsProps{b: b, shut: shut})
	}})
}

// conditionsProps are the props for conditions.
type conditionsProps struct {
	b    *browsing
	shut func()
}

// conditions is a form with a field for each condition that the server accepts as text. The server checks the text while the user types,
// so each field shows its own error, and the line at the end describes the resulting filter.
var conditions = component.New(func(c *state.Ctx, props conditionsProps) element.Node {
	env := kit.Use(c)
	typed := state.UseMemo(c, func() *state.Store[map[string]string] {
		values := map[string]string{}
		if n := props.b.filter.Get(); n != nil {
			values = n.values
		}
		return state.NewStore(values)
	}, state.OnMount)
	values := state.Use(c, typed)
	set := func(key, value string) {
		typed.Update(func(all map[string]string) map[string]string {
			next := maps.Clone(all)
			next[key] = value
			return next
		})
	}
	read := func(ctx context.Context) (*sessionsv1.ParseFilterResponse, error) {
		given := map[string]string{}
		for key, value := range typed.Get() {
			if value = strings.TrimSpace(value); value != "" {
				given[key] = value
			}
		}
		return stored(env).ParseFilter(ctx, &sessionsv1.ParseFilterRequest{Values: given, Base: serverFolder(env), Zone: zone()})
	}
	known := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ConditionsResponse, error) {
		return stored(env).Conditions(ctx, &sessionsv1.ConditionsRequest{})
	})
	parsed := kit.UseQuery(c, read)
	useReload(c, parsed.Reload, state.UseDebounce(c, values, typing))

	wrong := map[string]string{}
	for _, p := range parsed.Value.GetProblems() {
		wrong[p.GetKey()] = strings.TrimSpace(wrong[p.GetKey()] + " " + p.GetError())
	}
	apply := func(ctx context.Context) error {
		answer, err := read(ctx)
		if err != nil {
			return err
		}
		if len(answer.GetProblems()) > 0 {
			// The form checks the same text again, so that the fields show the errors.
			parsed.Reload()
			return nil
		}
		if f := answer.GetFilter(); answer.GetNarrowed() || f.ActiveBefore != nil || f.GetIncludeArchived() || f.GetIncludePinned() {
			props.b.filter.Set(&narrowed{values: typed.Get(), filter: f, summary: answer.GetSummary()})
		} else {
			props.b.filter.Set(nil)
		}
		props.shut()
		return nil
	}
	var said element.Node
	switch {
	case parsed.Err != nil:
		said = kit.Banner(style.Danger, kit.Said(parsed.Err))
	case wrong[""] != "":
		said = kit.Banner(style.Danger, wrong[""])
	case len(wrong) > 0:
		said = kit.Banner(style.Danger, kit.N(len(wrong), "%d condition is not valid.", "%d conditions are not valid.", len(wrong)))
	case parsed.Value.GetSummary() != "":
		said = kit.Banner(style.Primary, kit.T("Filter: %s.", parsed.Value.GetSummary()))
	}
	return component.Col(component.Props{Gap: 1},
		kit.Load(known, func(r *sessionsv1.ConditionsResponse) element.Node {
			return component.ScrollView(component.ScrollViewProps{Height: 14}, component.Col(component.Props{Gap: 1},
				element.Each(r.GetConditions(), (*sessionsv1.Condition).GetKey, func(_ int, k *sessionsv1.Condition) element.Node {
					value, ok := values[k.GetKey()]
					if !ok {
						value = k.GetValue()
					}
					return condition(k, value, wrong[k.GetKey()], func(next string) { set(k.GetKey(), next) })
				}),
			))
		}),
		said,
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Label: kit.T("Clear all"), Height: 1, OnClick: kit.Clicked(func() {
				typed.Set(map[string]string{})
			})}),
			component.Button(component.ButtonProps{Label: kit.T("Cancel"), Height: 1, OnClick: kit.Clicked(props.shut)}),
			component.Button(component.ButtonProps{
				Props: component.Props{
					Label: kit.T("Apply the filter"), Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
				},
				Action: env.Action(kit.T("Filter the sessions"), apply),
			}),
		),
	)
})

// condition is the input for a single condition: a switch, a list of choices, or a text field.
func condition(k *sessionsv1.Condition, value, wrong string, set func(string)) element.Node {
	var err error
	if wrong != "" {
		err = errors.New(wrong)
	}
	props := component.Props{Label: k.GetTitle()}
	switch k.GetKind() {
	case sessionsv1.ConditionKind_CONDITION_KIND_SWITCH:
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: props, Hint: k.GetHelp(), Err: err,
			Value: state.Bind(value == "true", func(on bool) {
				if on {
					set("true")
				} else {
					set("false")
				}
			}),
		}})
	case sessionsv1.ConditionKind_CONDITION_KIND_CHOICE:
		options := []component.Choice[string]{{Label: kit.T("Any")}}
		for _, o := range k.GetChoices() {
			options = append(options, component.Choice[string]{
				Item: component.Item{Label: o.GetTitle(), Description: o.GetHelp()}, Value: o.GetValue(),
			})
		}
		return component.Select(component.SelectProps[string]{
			Field:   component.Field[string]{Props: props, Hint: k.GetHelp(), Err: err, Value: state.Bind(value, set)},
			Choices: component.Choices[string]{Options: options},
		})
	}
	example := ""
	switch k.GetKind() {
	case sessionsv1.ConditionKind_CONDITION_KIND_TIME:
		example = kit.T("30, 5h, 2d, 3w or 2026-05-01")
	case sessionsv1.ConditionKind_CONDITION_KIND_RANGE:
		example = kit.T("10, 10-200, 10+ or -200")
	case sessionsv1.ConditionKind_CONDITION_KIND_AMOUNT:
		example = kit.T("0.50-2, 1+ or -2")
	case sessionsv1.ConditionKind_CONDITION_KIND_FOLDER:
		example = kit.T("~/project")
	}
	return component.Input(component.InputProps{
		TextField: component.TextField{
			Field:       component.Field[string]{Props: props, Hint: k.GetHelp(), Err: err, Value: state.Bind(value, set)},
			Placeholder: example,
		},
		Suffix: k.GetUnit(),
	})
}
