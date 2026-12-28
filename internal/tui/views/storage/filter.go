package storage

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// typing is the pause after the last keystroke before the server parses the typed text.
const typing = 250 * time.Millisecond

// narrowing is a session filter. It keeps each condition as text, which the server parses.
type narrowing struct {
	profile string
	use     sessionsv1.FilterUse
	values  *state.Store[map[string]string] // Text for each condition. Nil means the server's defaults for the use.
}

// newNarrowing returns a filter for a use. It starts with the given conditions, or with the server's defaults when values is nil.
func newNarrowing(profile string, use sessionsv1.FilterUse, values map[string]string) *narrowing {
	return &narrowing{profile: profile, use: use, values: state.NewStore(values)}
}

// known fetches the conditions that the filter supports.
func (n *narrowing) known(ctx context.Context, env *kit.Env) ([]*sessionsv1.Condition, error) {
	answer, err := stored(env).Conditions(ctx, &sessionsv1.ConditionsRequest{Profile: n.profile, Use: n.use})
	return answer.GetConditions(), err
}

// started returns the condition texts. Until the user sets a condition, these are the server's defaults.
func (n *narrowing) started(ctx context.Context, env *kit.Env) (map[string]string, error) {
	if values := n.values.Get(); values != nil {
		return values, nil
	}
	known, err := n.known(ctx, env)
	if err != nil {
		return nil, err
	}
	return startOf(known), nil
}

// startOf returns the default condition texts.
func startOf(known []*sessionsv1.Condition) map[string]string {
	values := map[string]string{}
	for _, k := range known {
		if k.GetValue() != "" {
			values[k.GetKey()] = k.GetValue()
		}
	}
	return values
}

// read asks the server to parse the conditions.
func (n *narrowing) read(ctx context.Context, env *kit.Env, use sessionsv1.FilterUse, values map[string]string) (*sessionsv1.ParseFilterResponse, error) {
	given := map[string]string{}
	for key, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			given[key] = value
		}
	}
	return stored(env).ParseFilter(ctx, &sessionsv1.ParseFilterRequest{
		Profile: n.profile, Values: given, Use: use, Base: serverFolder(env), Zone: zone(),
	})
}

// ask opens a form for editing the conditions. The filter changes only after the server parses them successfully.
func (n *narrowing) ask(env *kit.Env, title string) {
	env.Dialog(kit.Dialog{Title: title, Width: 96, Body: func(shut func()) element.Node {
		return conditions(conditionsProps{of: n, title: title, shut: shut})
	}})
}

// conditionsProps are the props of conditions.
type conditionsProps struct {
	of    *narrowing
	title string
	shut  func()
}

// conditions is a form with a field for each condition. The server parses the text while the user types, so each field shows its own
// error, and the line at the end describes the resulting filter.
var conditions = component.New(func(c *state.Ctx, props conditionsProps) element.Node {
	env := kit.Use(c)
	typed := state.UseMemo(c, func() *state.Store[map[string]string] { return state.NewStore(props.of.values.Get()) }, state.OnMount)
	known := kit.UseQuery(c, func(ctx context.Context) ([]*sessionsv1.Condition, error) { return props.of.known(ctx, env) })
	values := state.Use(c, typed)
	if values == nil {
		values = startOf(known.Value)
	}
	set := func(key, value string) {
		next := maps.Clone(values)
		next[key] = value
		typed.Set(next)
	}
	read := func(ctx context.Context) (*sessionsv1.ParseFilterResponse, error) {
		now := typed.Get()
		if now == nil {
			var err error
			if now, err = props.of.started(ctx, env); err != nil {
				return nil, err
			}
		}
		return props.of.read(ctx, env, props.of.use, now)
	}
	parsed := kit.UseQuery(c, read)
	useReload(c, parsed.Reload, state.UseDebounce(c, state.Use(c, typed), typing))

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
			// Parsing the same text again shows the errors in the fields.
			parsed.Reload()
			return nil
		}
		if now := typed.Get(); now != nil {
			props.of.values.Set(now)
		}
		props.shut()
		return nil
	}
	var note element.Node
	switch {
	case parsed.Err != nil:
		note = kit.Banner(style.Danger, kit.Said(parsed.Err))
	case wrong[""] != "":
		note = kit.Banner(style.Danger, wrong[""])
	case len(wrong) > 0:
		note = kit.Banner(style.Danger, kit.N(len(wrong), "%d condition cannot be read.", "%d conditions cannot be read.", len(wrong)))
	case parsed.Value.GetSummary() != "":
		note = kit.Banner(style.Primary, kit.T("The filter: %s.", parsed.Value.GetSummary()))
	}
	return component.Col(component.Props{Gap: 1},
		kit.Load(known, func(all []*sessionsv1.Condition) element.Node {
			return focused(component.ScrollView(component.ScrollViewProps{Height: 14}, component.Col(component.Props{Gap: 1},
				element.Each(all, (*sessionsv1.Condition).GetKey, func(_ int, k *sessionsv1.Condition) element.Node {
					return condition(k, values[k.GetKey()], wrong[k.GetKey()], func(next string) { set(k.GetKey(), next) })
				}),
			)))
		}),
		note,
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Label: kit.T("Clear all"), Height: 1, OnClick: kit.Clicked(func() {
				typed.Set(map[string]string{})
			})}),
			component.Button(component.ButtonProps{Label: kit.T("Cancel"), Height: 1, OnClick: kit.Clicked(props.shut)}),
			component.Button(component.ButtonProps{
				Props: component.Props{
					Label: kit.T("Use the filter"), Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
				},
				Action: env.Action(props.title, apply),
			}),
		),
	)
})

// condition returns the field for a single condition: a switch, a list of choices or a text field.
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
