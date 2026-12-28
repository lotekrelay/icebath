package secrets

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

const (
	// tokenKey is the token's key among the setup fields. An empty token keeps the saved token.
	tokenKey = "token"
	// accountKey is the setting for the 1Password account, and accountPicker is the server picker that lists the accounts.
	accountKey    = "secrets.onepassword.account"
	accountPicker = "onepassword-account"
)

// setupProps are the props of setupPage.
type setupProps struct {
	desk
	store *secretsv1.Source
	leave func()
}

// setupPage asks the server which fields a store's setup needs and guides the user through them step by step.
var setupPage = component.New(func(c *state.Ctx, props setupProps) element.Node {
	d, s := props.desk, props.store
	form := kit.UseQuery(c, func(ctx context.Context) (*secretsv1.SetupFormResponse, error) {
		return d.stores().SetupForm(ctx, &secretsv1.SetupFormRequest{Profile: d.profile, Name: s.GetName()})
	}, s.GetName(), d.profile)
	return kit.Load(form, func(r *secretsv1.SetupFormResponse) element.Node {
		if len(r.GetFields()) > 0 {
			return setupSteps(stepsProps{setupProps: props, form: r})
		}
		return column(
			toolbar([]kit.Action{
				{Label: kit.T("Open settings"), Key: "g", Primary: true, Do: func() { d.settings(s.GetSection()) }},
				{Label: kit.T("Turn on"), Key: "t", Hidden: s.GetEnabled(), Do: func() { d.env.Run(d.turn(s)) }},
				{Label: kit.T("Close"), Do: props.leave},
			}),
			component.Text(kit.T("%s does not need a guided setup. Fill in its settings, then turn it on.", s.GetLabel())),
			kit.Quiet(r.GetNote()),
		)
	})
})

// stepsProps are the props of setupSteps.
type stepsProps struct {
	setupProps
	form *secretsv1.SetupFormResponse // Form with the saved values
}

// setupStep is one step in a setup. The last step is the only step without fields, and it shows everything the user entered.
type setupStep struct {
	title, intro string
	fields       []*secretsv1.Field
}

// setupPlan divides a form's fields into steps: a step for each regular field, a step for all rarely changed fields, and a final review.
func setupPlan(form *secretsv1.SetupFormResponse) []setupStep {
	var steps []setupStep
	more := setupStep{title: kit.T("Other settings"), intro: kit.T("You rarely need to change these.")}
	for _, f := range form.GetFields() {
		if f.GetAdvanced() {
			more.fields = append(more.fields, f)
			continue
		}
		steps = append(steps, setupStep{title: f.GetTitle(), fields: []*secretsv1.Field{f}})
	}
	if len(more.fields) > 0 {
		steps = append(steps, more)
	}
	return append(steps, setupStep{title: kit.T("Check and finish")})
}

// entered is the user's input in a setup form.
type entered struct {
	values map[string]string // Values by field key. A missing field keeps its saved value.
	own    map[string]bool   // Fields with a custom value instead of a listed choice
}

// with returns the input with a new value for a field. An empty value for a secret keeps the saved secret.
func (e entered) with(f *secretsv1.Field, value string, own bool) entered {
	next := entered{values: maps.Clone(e.values), own: maps.Clone(e.own)}
	next.values[f.GetKey()], next.own[f.GetKey()] = value, own
	if value == "" && f.GetSecret() {
		delete(next.values, f.GetKey())
	}
	return next
}

// value returns a field's value: the user's input, or the server's value if the user has not entered anything.
func (e entered) value(f *secretsv1.Field) string {
	if v, ok := e.values[f.GetKey()]; ok {
		return v
	}
	return f.GetValue()
}

// chosen returns the index of a field's selected choice, or -1 when nothing is selected. For a custom value it returns the index of the
// choice for typed values, or the number of choices if the field does not have such a choice.
func (e entered) chosen(f *secretsv1.Field) int {
	other := len(f.GetChoices())
	for i, o := range f.GetChoices() {
		if o.GetTyped() {
			other = i
		}
	}
	if e.own[f.GetKey()] {
		return other
	}
	value, given := e.values[f.GetKey()]
	for i, o := range f.GetChoices() {
		if given && !o.GetTyped() && o.GetValue() == value || !given && o.GetCurrent() {
			return i
		}
	}
	if e.value(f) != "" {
		return other
	}
	return -1
}

// missing returns an error for the first field that still needs a value, or nil.
func (e entered) missing(fields []*secretsv1.Field) error {
	for _, f := range fields {
		blank := strings.TrimSpace(e.value(f)) == ""
		at := e.chosen(f)
		listed := at >= 0 && at < len(f.GetChoices()) && !f.GetChoices()[at].GetTyped()
		if blank && (e.own[f.GetKey()] || f.GetRequired() && !f.GetSet() && !listed) {
			return errors.New(kit.T("Enter a value for \"%s\".", f.GetTitle()))
		}
	}
	return nil
}

// setupSteps is a store's setup form. The server uses the input from earlier steps to list the choices for the next step.
var setupSteps = component.New(func(c *state.Ctx, props stepsProps) element.Node {
	d, s := props.desk, props.store
	form, setForm := state.UseState(c, props.form)
	at, setAt := state.UseState(c, 0)
	now, setNow := state.UseState(c, entered{values: map[string]string{}, own: map[string]bool{}})
	asked, setAsked := state.UseState(c, map[string]string{})
	done, setDone := state.UseState[*secretsv1.SetupResponse](c, nil)
	if done != nil {
		return setupDone(setupDoneProps{setupProps: props.setupProps, answer: done})
	}

	steps := setupPlan(form)
	at = min(at, len(steps)-1)
	step := steps[at]
	last := at == len(steps)-1
	next := func(ctx context.Context) error {
		if err := now.missing(step.fields); err != nil {
			return err
		}
		if last {
			answer, err := d.stores().Setup(ctx, &secretsv1.SetupRequest{
				Profile: d.profile, Name: s.GetName(), Values: now.values, RequestId: uuid.NewString(),
			})
			if err == nil && !answer.GetDone() {
				err = refused(answer.GetRefusal())
			}
			if err != nil {
				return err
			}
			// The typed values are cleared once they are saved.
			setNow(entered{values: map[string]string{}, own: map[string]bool{}})
			setAsked(map[string]string{})
			setDone(answer)
			d.changed()
			return nil
		}
		if !maps.Equal(now.values, asked) {
			answer, err := d.stores().SetupForm(ctx, &secretsv1.SetupFormRequest{Profile: d.profile, Name: s.GetName(), Values: now.values})
			if err != nil {
				return err
			}
			setForm(answer)
			setAsked(maps.Clone(now.values))
		}
		setAt(at + 1)
		return nil
	}

	var content []element.Node
	intro, yes := step.intro, ""
	if last {
		yes = kit.T("Set up")
		intro = kit.T("icebath tests these values with %s before saving them. If the store refuses them, nothing is saved.", s.GetLabel())
		content = []element.Node{kit.Facts(reviewed(form, now)...)}
	}
	for i, f := range step.fields {
		content = append(content, setupField(fieldProps{
			field: f, now: now, first: i == 0, saved: savedSecret(props.form, f.GetKey()), env: d.env,
			set: func(value string, own bool) { setNow(now.with(f, value, own)) },
		}).Key(f.GetKey()))
	}
	return stepper(stepProps{
		at: at, of: len(steps), title: step.title, intro: intro, content: content, yes: yes,
		next: next, back: func() { setAt(at - 1) }, leave: props.leave,
	})
})

// savedSecret reports whether the server already had a value for a secret field before the setup.
func savedSecret(form *secretsv1.SetupFormResponse, key string) bool {
	for _, f := range form.GetFields() {
		if f.GetKey() == key {
			return f.GetSecret() && f.GetSet()
		}
	}
	return false
}

// reviewed returns the value the setup is about to use for each field. For a secret it only says whether the value is new,
// saved or not set.
func reviewed(form *secretsv1.SetupFormResponse, now entered) []kit.Fact {
	var out []kit.Fact
	for _, f := range form.GetFields() {
		said := now.value(f)
		_, given := now.values[f.GetKey()]
		at := now.chosen(f)
		switch {
		case f.GetSecret() && given:
			said = kit.T("The new value you entered")
		case f.GetSecret() && f.GetSet():
			said = kit.T("The saved value")
		case at >= 0 && at < len(f.GetChoices()) && !f.GetChoices()[at].GetTyped():
			said = f.GetChoices()[at].GetTitle()
		}
		out = append(out, kit.Fact{Label: f.GetTitle(), Value: kit.Or(said, kit.T("Not set"))})
	}
	return out
}

// fieldProps are the props of setupField.
type fieldProps struct {
	field *secretsv1.Field
	now   entered
	first bool // Focused when it first shows
	saved bool // The field is a secret with a saved value
	env   *kit.Env
	set   func(value string, own bool)
}

// setupField asks for one setup value, either as a choice from the store's list or as text.
var setupField = component.New(func(_ *state.Ctx, props fieldProps) element.Node {
	f, now := props.field, props.now
	text := func(label, hint string, own, first bool) element.Node {
		place := ""
		if props.saved {
			place = kit.T("A value is saved. Leave this empty to keep it.")
		}
		return entry(entryProps{
			label: label, hint: hint, place: place, secret: f.GetSecret(), required: f.GetRequired() && !f.GetSet(), first: first,
			value: state.Bind(now.value(f), func(next string) { props.set(next, own) }),
		})
	}
	var refusal, pick element.Node
	if err := refused(f.GetRefusal()); err != nil {
		refusal = kit.Banner(style.Warning, err.Error())
	}
	if f.GetKey() == accountKey {
		pick = kit.Buttons(kit.Action{Label: kit.T("Choose an account that op knows"), Do: func() {
			props.env.PickOption(kit.OptionPick{
				Title: f.GetTitle(), Picks: accountPicker, Key: accountKey,
				Pick: func(_ context.Context, o *configv1.Option) error {
					props.set(o.GetValue(), len(f.GetChoices()) == 0)
					return nil
				},
			})
		}})
	}
	if len(f.GetChoices()) == 0 || f.GetSecret() {
		return component.Col(component.Props{Gap: 1},
			text(f.GetTitle(), f.GetAbout(), false, props.first), refusal, kit.Quiet(f.GetNote()), pick)
	}

	other, typed := len(f.GetChoices()), false
	options := make([]component.Choice[int], 0, other+1)
	for i, o := range f.GetChoices() {
		typed = typed || o.GetTyped()
		options = append(options, component.Choice[int]{
			Item: component.Item{Label: kit.Or(o.GetTitle(), o.GetValue()), Description: o.GetAbout()}, Value: i,
		})
	}
	if !typed {
		options = append(options, component.Choice[int]{
			Item: component.Item{Label: kit.T("Another value"), Description: kit.T("Enter your own value")}, Value: other,
		})
	}
	at := now.chosen(f)
	field := component.Field[int]{
		Props: component.Props{Label: f.GetTitle(), AutoFocus: props.first}, Hint: f.GetAbout(), Required: f.GetRequired(),
		Value: state.Bind(at, func(i int) {
			if i == other || f.GetChoices()[i].GetTyped() {
				props.set("", true)
				return
			}
			props.set(f.GetChoices()[i].GetValue(), false)
		}),
	}
	choose := component.RadioGroup(component.RadioGroupProps[int]{Field: field, Choices: component.Choices[int]{Options: options}})
	if len(options) > 8 {
		choose = component.Select(component.SelectProps[int]{
			Field: field, Choices: component.Choices[int]{Options: options, Filter: component.Filter{Show: true}},
		})
	}
	var own element.Node
	if at == other || at >= 0 && at < other && f.GetChoices()[at].GetTyped() {
		own = text(kit.T("Your own value"), "", true, false)
	}
	return component.Col(component.Props{Gap: 1}, choose, own, refusal, kit.Quiet(f.GetNote()), pick)
})

// setupDoneProps are the props of setupDone.
type setupDoneProps struct {
	setupProps
	answer *secretsv1.SetupResponse
}

// setupDone shows a setup's result and what the store loads.
var setupDone = component.New(func(_ *state.Ctx, props setupDoneProps) element.Node {
	r := props.answer
	token := ""
	switch {
	case r.GetSavedToken():
		token = kit.T("The new token is saved.")
	case r.GetEnvToken():
		token = kit.T("The existing token is used.")
	}
	return column(
		kit.Banner(style.Success, kit.Or(r.GetNote(), kit.T("%s is set up and turned on.", props.store.GetLabel()))),
		kit.Facts(
			kit.Fact{Label: kit.T("Signed in as"), Value: r.GetIdentity()},
			kit.Fact{Label: kit.T("Token"), Value: token},
			kit.Fact{Label: kit.T("Token variable"), Value: r.GetTokenEnv()},
			kit.Fact{Label: kit.T("Keys file"), Value: r.GetEnvPath()},
		),
		banners(style.Warning, r.GetPreview().GetWarnings()...),
		outcomes(r.GetPreview(), 0),
		toolbar([]kit.Action{{Label: kit.T("Close"), Key: "x", Primary: true, Do: props.leave}}),
	)
})
