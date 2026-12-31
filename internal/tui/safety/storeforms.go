package safety

import (
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strings"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type storeProps struct {
	store *secretsv1.Source
	held  held
	close func()
	done  func()
}

// saved ends a dialog whose change worked, and says how it went.
func (p storeProps) saved(l *link.Link, out link.Outcome) {
	if out.Text() != "" {
		l.Tell(link.Notice{ID: "store " + p.store.GetName(), Tone: out.Tone, Title: p.store.GetLabel(), Body: out.Text()})
	}
	p.done()
	p.close()
}

// own is the choice that lets the person type a value the store does not list. No value holds a NUL.
const own = "\x00"

// filled is what the person entered in the form of a store: only what they changed, by the key of the field.
type filled struct {
	values map[string]string
	free   map[string]bool // The fields with choices whose value they type.
	more   bool            // The fields that are changed rarely show too.
}

func (f filled) with(key, value string) filled {
	f.values = maps.Clone(f.values)
	if f.values == nil {
		f.values = map[string]string{}
	}
	f.values[key] = value
	return f
}

// typing has the person type the value of a field that has choices.
func (f filled) typing(key string) filled {
	f.free = maps.Clone(f.free)
	if f.free == nil {
		f.free = map[string]bool{}
	}
	f.free[key] = true
	return f.with(key, "")
}

// setStore sets a store up with the fields the server names. What is typed is in memory alone and goes with the dialog.
var setStore = component.New(func(c *state.Ctx, p storeProps) element.Node {
	l := state.Use(c, link.Current)
	newer, renew := state.UseState[*secretsv1.SetupFormResponse](c, nil)
	form := link.Load(c, func(ctx context.Context, conn link.Conn) (*secretsv1.SetupFormResponse, error) {
		return secretsv1connect.NewSecretServiceClient(conn).SetupForm(ctx, &secretsv1.SetupFormRequest{Name: p.store.GetName()})
	}, p.store.GetName())
	// The choices follow what is typed, such as the projects a token sees.
	look := link.Do(c, link.Act[*filled]{Name: "List the choices", Inline: true, Call: func(ctx context.Context, conn link.Conn, f *filled) (link.Outcome, error) {
		got, err := secretsv1connect.NewSecretServiceClient(conn).SetupForm(ctx, &secretsv1.SetupFormRequest{Name: p.store.GetName(), Values: f.values})
		if err == nil {
			renew(got)
		}
		return link.Outcome{}, err
	}})
	setup := link.Do(c, link.Act[*filled]{Name: "Set up " + p.store.GetLabel(), Inline: true, Done: func(_ *filled, out link.Outcome) { p.saved(l, out) },
		Ask: func(*filled) *link.Question {
			return &link.Question{Title: "Load keys from " + p.store.GetLabel() + " with this?", Text: "icebath tries it, saves it, and loads what the store holds into the environment of this profile. The agent's tools can use it then.", Yes: "Set it up", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, f *filled) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).Setup(ctx, &secretsv1.SetupRequest{Name: p.store.GetName(), Values: f.values, RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			if !done.GetDone() {
				return refusal(done.GetRefusal(), ""), nil
			}
			return setUp(p.store.GetLabel(), done), nil
		}})
	return window("Set up "+p.store.GetLabel(), 88, p.close, ui.Show(form, func(first *secretsv1.SetupFormResponse) element.Node {
		now := first
		if newer != nil {
			now = newer
		}
		if len(now.GetFields()) == 0 {
			return component.Text(now.GetNote(), ui.Prose)
		}
		return component.Form(component.FormProps[filled]{Action: func(ctx context.Context, f filled) error { return setup.Submit(ctx, &f) }, Field: component.Field[filled]{Value: state.Default(filled{})},
			Render: func(f state.Binding[filled]) element.Node {
				var fields []element.Node
				lists, rare, ready := false, false, true
				for i, x := range now.GetFields() {
					lists = lists || len(x.GetChoices()) > 0 || x.GetNote() != "" || x.GetRefusal() != nil
					rare = rare || x.GetAdvanced()
					value, changed := f.Get().values[x.GetKey()]
					if x.GetRequired() && (changed && value == "" || !changed && !x.GetSet()) {
						ready = false
					}
					if !x.GetAdvanced() || f.Get().more {
						fields = append(fields, storeField(x, f, i == 0).Key(x.GetKey()))
					}
				}
				var commands []ui.Command
				if lists {
					commands = append(commands, ui.Do("List the choices for this", "", look, new(f.Get())))
				}
				if rare {
					label := "More"
					if f.Get().more {
						label = "Less"
					}
					commands = append(commands, ui.Can(label, "", func() { f.Update(func(f filled) filled { f.more = !f.more; return f }) }))
				}
				send := component.Button(component.ButtonProps{Label: "Set it up", Submit: true, Disabled: !ready, Tone: style.Primary, Material: style.Solid})
				return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
					component.ScrollView(component.ScrollViewProps{Label: "Fields", MinHeight: 4, FlexShrink: style.On}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, fields...)),
					ui.Outcome(look), component.Row(component.Props{ColumnGap: 1, FlexWrap: style.On, FlexShrink: style.Off}, send, ui.Buttons(false, commands...)))
			}})
	}))
})

// storeField is one thing a store is set up with: a choice where the store lists some, and a text otherwise. A secret is masked and what is
// saved of one is never shown.
func storeField(x *secretsv1.Field, f state.Binding[filled], first bool) *element.Element {
	value, changed := f.Get().values[x.GetKey()]
	if !changed && !x.GetSecret() {
		value = x.GetValue()
	}
	write := func(v string) { f.Update(func(f filled) filled { return f.with(x.GetKey(), v) }) }
	listed := func(v string) bool {
		return slices.ContainsFunc(x.GetChoices(), func(o *secretsv1.Choice) bool { return !o.GetTyped() && o.GetValue() == v })
	}
	var input element.Node
	if len(x.GetChoices()) > 0 && !f.Get().free[x.GetKey()] && (value == "" || listed(value)) {
		options, other := []component.Choice[string]{}, "Another value"
		for i, o := range x.GetChoices() {
			if o.GetTyped() {
				other = o.GetTitle()
				continue
			}
			if o.GetCurrent() && !changed {
				value = o.GetValue()
			}
			options = append(options, option("choice "+string(rune('a'+i%26))+o.GetValue(), o.GetTitle(), o.GetAbout(), o.GetValue()))
		}
		options = append(options, option("other", other, "", own))
		input = ui.Select(component.SelectProps[string]{Field: component.Field[string]{Label: x.GetTitle(), Hint: x.GetAbout(), AutoFocus: first, Value: state.Bind(value, func(v string) {
			if v == own {
				f.Update(func(f filled) filled { return f.typing(x.GetKey()) })
			} else {
				write(v)
			}
		})}, Choices: component.Choices[string]{Options: options}, Placeholder: "Choose one"})
	} else {
		sample := ""
		if x.GetSecret() && x.GetSet() {
			sample = "Set. Type to replace it"
		}
		input = typed(field{label: x.GetTitle(), hint: x.GetAbout(), sample: sample, first: first, secret: x.GetSecret()}, state.Bind(value, write))
	}
	var note, refused element.Node
	if x.GetNote() != "" {
		note = ui.Quiet(x.GetNote(), ui.Prose)
	}
	if x.GetRefusal() != nil {
		refused = ui.Status(ui.Failed, joined(x.GetRefusal().GetText(), x.GetRefusal().GetRemedy()))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, input, note, refused)
}

// setUp says how a store stands once it is set up: who it signed in as, where its token is, and what became of each variable.
func setUp(label string, done *secretsv1.SetupResponse) link.Outcome {
	lines := []string{}
	if done.GetIdentity() != "" {
		lines = append(lines, "Signed in as "+done.GetIdentity()+".")
	}
	switch {
	case done.GetSavedToken():
		lines = append(lines, "The token is in "+done.GetEnvPath()+".")
	case done.GetEnvToken():
		lines = append(lines, "It uses the token in "+done.GetTokenEnv()+".")
	}
	for _, o := range done.GetPreview().GetOutcomes() {
		lines = append(lines, o.GetName()+": "+o.GetSaid())
	}
	out := link.Outcome{Said: done.GetNote(), Detail: strings.Join(append(lines, done.GetPreview().GetWarnings()...), "\n")}
	if out.Said == "" {
		out.Said = label + " is on."
	}
	if len(done.GetPreview().GetWarnings()) > 0 {
		out.Tone = link.Warned
	}
	return out
}

// tokenGiven is a token to save.
type tokenGiven struct {
	token  string
	untold bool // It is saved although the store was not asked about it.
}

// saveToken saves the token of a store. The store is asked about it first unless the person says otherwise.
var saveToken = component.New(func(c *state.Ctx, p storeProps) element.Node {
	l := state.Use(c, link.Current)
	save := link.Do(c, link.Act[tokenGiven]{Name: "Save the token", Inline: true, Done: func(_ tokenGiven, out link.Outcome) { p.saved(l, out) },
		Ask: func(tokenGiven) *link.Question {
			text := "icebath can read what the token opens from then on."
			if p.store.GetTokenSet() {
				text += " It takes the place of the one that is saved, which cannot be brought back."
			}
			return &link.Question{Title: "Save this token for " + p.store.GetLabel() + "?", Text: text, Yes: "Save it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, t tokenGiven) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).SaveToken(ctx, &secretsv1.SaveTokenRequest{Name: p.store.GetName(), Token: t.token, Verify: !t.untold, RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			if !done.GetSaved() {
				return refusal(done.GetRefusal(), done.GetRemedy()), nil
			}
			out := link.Outcome{Said: joined("The token is in "+done.GetEnvPath()+".", done.GetNote()), Detail: strings.Join(done.GetWarnings(), "\n"), Next: done.GetRemedy()}
			if done.GetIdentity() != "" {
				out.Said += " Signed in as " + done.GetIdentity() + "."
			}
			if done.GetDisabled() {
				out.Said += " The store is off, so the token is used once it is on."
			}
			if len(done.GetWarnings()) > 0 {
				out.Tone = link.Warned
			}
			return out, nil
		}})
	return sheet("The token of "+p.store.GetLabel(), "Save it", false, tokenGiven{}, save.Submit, p.close, func(t state.Binding[tokenGiven]) []element.Node {
		return []element.Node{typed(field{label: "Token", hint: p.store.GetTokenHelp(), need: true, first: true, secret: true}, t.Field(func(t *tokenGiven) *string { return &t.token })),
			component.Checkbox(component.ToggleProps{Label: "Save it without asking the store about it", Value: t.Field(func(t *tokenGiven) *bool { return &t.untold })})}
	})
})

// binding is a variable with where a mapped store reads it.
type binding struct{ variable, reference string }

// mapKey maps a variable to an item of a store, or changes the mapping.
var mapKey = component.New(func(c *state.Ctx, p storeProps) element.Node {
	l := state.Use(c, link.Current)
	was := binding{p.held.name, p.held.reference}
	save := link.Do(c, link.Act[binding]{Name: "Map a key", Inline: true, Done: func(_ binding, out link.Outcome) { p.saved(l, out) },
		Ask: func(b binding) *link.Question {
			return &link.Question{Title: "Load " + strings.TrimSpace(b.variable) + " from " + p.store.GetLabel() + "?", Text: strings.TrimSpace(b.reference) + "\nThe agent's tools can use it from then on.", Yes: "Load it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, b binding) (link.Outcome, error) {
			b.variable, b.reference = strings.TrimSpace(b.variable), strings.TrimSpace(b.reference)
			secrets := secretsv1connect.NewSecretServiceClient(conn)
			var notes []string
			if was.variable != "" && b.variable != was.variable {
				done, err := secrets.Rename(ctx, &secretsv1.RenameRequest{Name: p.store.GetName(), Variable: was.variable, To: b.variable, RequestId: rand.Text()})
				if err != nil {
					return link.Outcome{}, err
				}
				notes = append(notes, done.GetNote())
			}
			if b.reference != was.reference {
				done, err := secrets.Bind(ctx, &secretsv1.BindRequest{Name: p.store.GetName(), Variable: b.variable, Reference: b.reference, Add: was.variable == "", RequestId: rand.Text()})
				if err != nil && len(notes) > 0 {
					// The new name is kept, so the page shows it, and what failed is said with it.
					p.done()
					return link.Outcome{Tone: link.Warned, Said: strings.Join(notes, " "), Detail: "The place in the store was not changed. " + link.Sentence(err)}, nil
				}
				if err != nil {
					return link.Outcome{}, err
				}
				notes = append(notes, done.GetNote())
			}
			return link.Did(strings.Join(notes, " ")), nil
		}})
	title, yes := "Add a key", "Add it"
	if was.variable != "" {
		title, yes = "Change "+was.variable, "Change it"
	}
	return sheet(title, yes, false, was, save.Submit, p.close, func(b state.Binding[binding]) []element.Node {
		return []element.Node{typed(field{label: "Name of the key", hint: "The environment variable it is loaded into.", sample: "OPENAI_API_KEY", need: true, first: true}, b.Field(func(b *binding) *string { return &b.variable })),
			typed(field{label: "Where it is in the store", hint: p.store.GetFind(), sample: p.store.GetExample(), need: true}, b.Field(func(b *binding) *string { return &b.reference }))}
	})
})

// nextLoad shows what the next load of a store does with each variable, and does it now when the person says so.
var nextLoad = component.New(func(c *state.Ctx, p storeProps) element.Node {
	l := state.Use(c, link.Current)
	preview := link.Load(c, func(ctx context.Context, conn link.Conn) (*secretsv1.PreviewResponse, error) {
		return secretsv1connect.NewSecretServiceClient(conn).Preview(ctx, &secretsv1.PreviewRequest{Name: p.store.GetName()})
	}, p.store.GetName())
	apply := link.Do(c, link.Act[struct{}]{Name: "Load it now", Inline: true, Done: func(_ struct{}, out link.Outcome) { p.saved(l, out) },
		Ask: func(struct{}) *link.Question {
			return &link.Question{Title: "Load " + p.store.GetLabel() + " now?", Text: "The keys go into the environment of this profile at once, and the agent's tools can use them.", Yes: "Load it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).Preview(ctx, &secretsv1.PreviewRequest{Name: p.store.GetName(), Apply: true})
			var lines []string
			for _, o := range done.GetOutcomes() {
				lines = append(lines, o.GetName()+": "+o.GetSaid())
			}
			out := link.Outcome{Said: p.store.GetLabel() + " was loaded.", Detail: strings.Join(append(lines, done.GetWarnings()...), "\n")}
			if len(done.GetWarnings()) > 0 {
				out.Tone = link.Warned
			}
			return out, err
		}})
	states := map[secretsv1.Action]ui.State{secretsv1.Action_ACTION_EXPORT: ui.Good, secretsv1.Action_ACTION_OVERRIDE: ui.Attention, secretsv1.Action_ACTION_EXPORTED: ui.Good,
		secretsv1.Action_ACTION_OVERRODE: ui.Attention, secretsv1.Action_ACTION_UNRESOLVED: ui.Failed, secretsv1.Action_ACTION_SKIP_INVALID: ui.Failed}
	found, has := preview.Value()
	leave := component.Button(component.ButtonProps{Label: "Close", AutoFocus: true, OnClick: func(*event.MouseEvent) { p.close() }})
	var load element.Node
	if has && len(found.GetOutcomes()) > 0 {
		load = ui.Button(ui.Do("Load it now", "", apply, struct{}{}), false)
	}
	return window("The next load of "+p.store.GetLabel(), 80, p.close, component.ScrollView(component.ScrollViewProps{Label: "What the next load does", MinHeight: 3, FlexShrink: style.On}, ui.Show(preview, func(now *secretsv1.PreviewResponse) element.Node {
		var facts []ui.Fact
		for _, o := range now.GetOutcomes() {
			facts = append(facts, ui.Fact{Label: o.GetName(), Value: o.GetSaid(), State: states[o.GetAction()]})
		}
		parts := []element.Node{}
		for _, warning := range now.GetWarnings() {
			parts = append(parts, ui.Status(ui.Attention, warning))
		}
		if len(facts) == 0 {
			parts = append(parts, component.Text("The store holds nothing it could load."))
		}
		return detail(append(parts, ui.Sheet(facts...))...)
	})), ui.Outcome(apply), component.Row(component.Props{ColumnGap: 1, FlexShrink: style.Off}, leave, load))
})
