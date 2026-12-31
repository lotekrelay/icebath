package messaging

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// useSettings is a hook that reads every setting of the profile.
func useSettings(c *state.Ctx) link.Data[[]*configv1.Setting] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) ([]*configv1.Setting, error) {
		all, err := configv1connect.NewConfigServiceClient(conn).List(ctx, &configv1.ListRequest{})
		return all.GetSettings(), err
	})
}

// within reports whether a setting stands in a section or in one under it.
func within(x *configv1.Setting, section string) bool {
	return x.GetSection() == section || strings.HasPrefix(x.GetSection(), section+".")
}

// own returns the settings that make an app what it is: those of its section that the server lists first (not advanced) and that few other
// apps have. What nearly every app has, such as who may write or how a reply looks, stays in the settings of the app.
func own(all []*configv1.Setting, section string, sections []string) []*configv1.Setting {
	last := func(x *configv1.Setting) string { return strings.TrimPrefix(x.GetKey(), x.GetSection()) }
	many := map[string]int{}
	for _, x := range all {
		if slices.Contains(sections, x.GetSection()) {
			many[last(x)]++
		}
	}
	var kept []*configv1.Setting
	for _, x := range all {
		plain := x.GetSection() == section && !x.GetAdvanced() && !x.GetInternal() && !x.GetCustom() && x.GetEntryOf() == "" && x.GetPicker() == nil
		formed := x.GetKind() == configv1.Kind_KIND_TABLE || x.GetKind() == configv1.Kind_KIND_LIST && (len(x.GetOptions()) > 0 || len(x.GetEntry().GetFields()) > 0)
		if plain && !formed && many[last(x)] <= max(1, len(sections)/4) {
			kept = append(kept, x)
		}
	}
	return kept
}

// shown is what stands in the field of a setting before the person types. A secret never does.
func shown(x *configv1.Setting) string {
	switch {
	case x.GetSecret():
		return ""
	case x.GetKind() == configv1.Kind_KIND_NUMBER, x.GetKind() == configv1.Kind_KIND_DURATION:
		return cmp.Or(x.GetInput(), icebath.ValueText(x.GetValue()))
	case x.GetKind() == configv1.Kind_KIND_LIST:
		return strings.Join(icebath.ValueList(x.GetValue()), ", ")
	}
	return icebath.ValueText(x.GetValue())
}

// typedValue reads what was typed for a setting as the value the server takes.
func typedValue(x *configv1.Setting, text string) (*configv1.KeyValue, error) {
	var value any = strings.TrimSpace(text)
	tag := ""
	switch x.GetKind() {
	case configv1.Kind_KIND_TOGGLE:
		value = text == "true"
	case configv1.Kind_KIND_LIST:
		items := []string{}
		for _, item := range strings.Split(text, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		value = items
	case configv1.Kind_KIND_NUMBER, configv1.Kind_KIND_DURATION:
		tag = x.GetInputTag()
	}
	written, err := icebath.EncodeValue(value)
	return &configv1.KeyValue{Key: x.GetKey(), Value: written, Tag: tag}, err
}

type valuesProps struct {
	settings []*configv1.Setting
	need     []string // The keys of the settings that are still needed.
	drafts   *state.Store[map[string]string]
	saved    func(said string)
}

// useDrafts is a hook that keeps what the person typed for settings and did not save, by key. It is left behind when the window works
// elsewhere, so nothing typed for one profile is ever saved in another.
func useDrafts(c *state.Ctx) *state.Store[map[string]string] {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	return state.UseMemo(c, func() *state.Store[map[string]string] { return state.NewStore(map[string]string{}) }, state.On(l, here.Join, here.Profile))
}

// put returns a copy of all with value under key, or without the key when keep is unset.
func put(all map[string]string, key, value string, keep bool) map[string]string {
	next := maps.Clone(all)
	if next == nil {
		next = map[string]string{}
	}
	if next[key] = value; !keep {
		delete(next, key)
	}
	return next
}

// attempt is one save of the form.
type attempt struct{ values []*configv1.KeyValue }

// values edits several settings in one form. The server checks every value before any is saved, so each refusal stands at its field and
// nothing is saved in part. What is saved of a secret never shows.
var values = component.New(func(c *state.Ctx, p valuesProps) element.Node {
	program, name := state.Use(c, app.Current), state.UseID(c)
	typed := state.Use(c, p.drafts)
	problems, tell := state.UseState(c, map[string]string{})
	save := link.Do(c, link.Act[*attempt]{Name: "Save the values", Inline: true,
		Done: func(a *attempt, out link.Outcome) {
			for _, v := range a.values {
				p.drafts.Update(func(all map[string]string) map[string]string { return put(all, v.GetKey(), "", false) })
			}
			p.saved(out.Said)
		},
		Call: func(ctx context.Context, conn link.Conn, a *attempt) (link.Outcome, error) {
			service := configv1connect.NewConfigServiceClient(conn)
			found := map[string]string{}
			for _, v := range a.values {
				said, err := service.Validate(ctx, &configv1.ValidateRequest{Key: v.GetKey(), Tag: v.GetTag(), Input: &configv1.ValidateRequest_Value{Value: v.GetValue()}})
				if err != nil {
					return link.Outcome{}, err
				}
				if said.GetProblem() != "" && said.GetRefusal() != icebath.DetailConfigConsent {
					found[v.GetKey()] = said.GetProblem()
				}
			}
			if tell(found); len(found) > 0 {
				return link.Outcome{Tone: link.Broke, Said: unsaved(len(found))}, nil
			}
			done, err := service.SetAll(ctx, &configv1.SetAllRequest{Values: a.values, Consented: link.Consented(ctx)})
			if err != nil {
				// The sentence of a refusal names its setting by title or by key.
				for _, x := range p.settings {
					if said := link.Sentence(err); strings.Contains(said, x.GetKey()) {
						tell(map[string]string{x.GetKey(): said})
					}
				}
				return link.Outcome{}, err
			}
			return link.Did(cmp.Or(done.GetNote(), "Saved.")), nil
		}})
	state.UseEffect(c, func() state.Cleanup {
		for _, x := range p.settings {
			if problems[x.GetKey()] != "" {
				program.Find(name + x.GetKey()).Focus()
				break
			}
		}
		return nil
	}, state.On(len(problems), save.Began()))

	changed := &attempt{}
	var unread error
	for _, x := range p.settings {
		if text, was := typed[x.GetKey()]; was && text != shown(x) {
			v, err := typedValue(x, text)
			unread = errors.Join(unread, err)
			changed.values = append(changed.values, v)
		}
	}
	fields := make([]element.Node, len(p.settings))
	for i, x := range p.settings {
		key := x.GetKey()
		now, was := typed[key]
		if !was {
			now = shown(x)
		}
		value := state.Bind(now, func(next string) {
			save.Clear()
			p.drafts.Update(func(all map[string]string) map[string]string { return put(all, key, next, true) })
			if problems[key] != "" {
				tell(put(problems, key, "", false))
			}
		})
		fields[i] = setting(settingProps{x: x, id: name + key, value: value, problem: problems[key], need: slices.Contains(p.need, key), first: i == 0}).Key(key)
	}
	return component.Form(component.FormProps[struct{}]{Action: func(ctx context.Context, _ struct{}) error {
		if unread != nil {
			return unread
		}
		if len(changed.values) == 0 {
			return nil
		}
		return save.Submit(ctx, changed)
	}, Render: func(state.Binding[struct{}]) element.Node {
		return column(append(fields, sends(sendsProps{yes: "Save", busy: save.Pending(), unable: len(changed.values) == 0}))...)
	}})
})

type settingProps struct {
	x       *configv1.Setting
	id      string
	value   state.Binding[string]
	problem string
	need    bool
	first   bool // It takes the keyboard as the person comes.
}

// setting is the field for one setting, by the kind of its value.
var setting = component.New(func(c *state.Ctx, p settingProps) element.Node {
	x := p.x
	about := strings.Join(some(x.GetDescription(), x.GetHelp()), " ")
	props := component.Props{ID: p.id, Label: x.GetTitle(), MaxWidth: 88}
	var wrong error
	if p.problem != "" {
		wrong = errors.New(p.problem)
	}
	switch {
	case x.GetLocked() != "":
		return component.Col(component.Props{}, component.Text(x.GetTitle()+": "+x.GetShown()), ui.Status(ui.Attention, x.GetLocked()))
	case x.GetKind() == configv1.Kind_KIND_TOGGLE:
		return component.Col(component.Props{}, component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: props, Err: wrong,
			Value: state.Bind(p.value.Get() == "true", func(on bool) {
				p.value.Set(map[bool]string{true: "true", false: "false"}[on])
			})}}), ui.Quiet(about, ui.Prose))
	case x.GetKind() == configv1.Kind_KIND_CHOICE:
		options := make([]component.Choice[string], len(x.GetOptions()))
		for i, o := range x.GetOptions() {
			options[i] = component.Choice[string]{Item: component.Item{ID: "value:" + o.GetValue(), Label: cmp.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription(), Disabled: o.GetUnavailable()}, Value: o.GetValue()}
		}
		return ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: options}, Field: component.Field[string]{Props: props, Hint: about, Err: wrong, Value: p.value}})
	}
	input := component.InputProps{TextField: component.TextField{Placeholder: x.GetZero(), Field: component.Field[string]{Props: props, Hint: about, Err: wrong, Value: p.value, Required: p.need}}}
	switch {
	case x.GetSecret():
		input.Mask = '•'
		if icebath.ValueText(x.GetValue()) != "" {
			input.Placeholder = "Set. Type to replace it"
		}
	case x.GetKind() == configv1.Kind_KIND_LIST:
		input.Hint = strings.TrimSpace(about + " Put commas between them.")
	case x.GetKind() == configv1.Kind_KIND_NUMBER, x.GetKind() == configv1.Kind_KIND_DURATION:
		input.Suffix = x.GetInputTag()
	}
	if p.first {
		return arriving(input)
	}
	return component.Input(input)
})
