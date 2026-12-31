package setup

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// ModelProps configures a [Model].
type ModelProps struct {
	Setting string // The setting the choice is saved to, which the server's model guards ask about. Empty for a page that knows none.
	Step    string // The setup step whose check proves that the model answers. Empty finds it.
	Fresh   bool   // Starts with connecting something, also when a provider is ready.
	Done    func() // Runs once the chosen model answered.
}

// Model takes a person from whatever is there to a model that answers: it connects a provider or runs a model on the server's computer,
// has them choose the model new sessions start on, and has the server prove that it replies.
func Model(p ModelProps) element.Node { return model(p) }

// Needed is what the window shows when an action needs a model. A place hands it to the window in shell.Place.Sheets.
func Needed(wanted link.Wanted, done func(settled bool)) element.Node {
	return signin.Holding(signin.In(wanted.Profile, component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		ui.Status(ui.Attention, cmp.Or(wanted.Text, "No model can answer yet.")), Model(ModelProps{Done: func() { done(true) }}))))
}

// part is where a person is in [Model].
type part uint8

const (
	looking    part = iota // Not decided: the providers are being read.
	connecting             // Choosing and connecting a provider.
	picking                // Choosing a model.
	local                  // Running a model on the server's computer.
	proving                // The chosen model is asked for a reply.
)

var model = component.New(func(c *state.Ctx, p ModelProps) element.Node {
	profile := signin.Within(c)
	at, to := state.UseState(c, looking)
	provider, use := state.UseState(c, "")
	chosen, choose := state.UseState(c, "")
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*providerv1.ListResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{Profile: profile})
	}, profile)
	prove := useProve(c, p.Done)
	check := link.Do(c, link.Act[struct{}]{Name: "Check", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		step := p.Step
		if step == "" {
			plan, err := setupv1connect.NewSetupServiceClient(conn).Plan(ctx, &setupv1.PlanRequest{Profile: profile})
			if err != nil {
				return link.Outcome{}, err
			}
			for _, s := range plan.GetSteps() {
				if s.GetProves() && s.GetNeeded() {
					step = s.GetId()
				}
			}
		}
		prove.Run(step)
		return link.Outcome{}, nil
	}})
	picked := func(name string) {
		choose(name)
		to(proving)
		check.Run(struct{}{})
	}
	return signin.Steady("providers", listed, func(all *providerv1.ListResponse) element.Node {
		ready := slices.ContainsFunc(all.GetProviders(), (*providerv1.Provider).GetReady)
		now := at
		if now == looking {
			now = connecting
			if ready && !p.Fresh {
				now = picking
			}
		}
		connect := ui.Can("Connect something else", "", func() { use(""); to(connecting) })
		switch now {
		case picking:
			return Models(ModelsProps{Provider: provider, Setting: p.Setting, Now: all, Picked: picked, More: []ui.Command{connect},
				Own: slices.ContainsFunc(all.GetProviders(), func(o *providerv1.Provider) bool { return o.GetName() == provider && o.GetOwn() })})
		case local:
			return localModel(localProps{done: picked, back: func() { to(connecting) }})
		case proving:
			return proof(proofProps{prove: prove, check: check, model: chosen, again: func() { check.Run(struct{}{}) }, other: func() { to(picking) }, connect: connect})
		}
		here := ui.Can("Local model", "", func() { to(local) })
		here.Description = "Runs on the icebath computer. Needs no account"
		props := signin.ConnectProps{First: []ui.Command{here}, Done: func(name string) { use(name); to(picking); listed.Reload() }}
		if ready && !p.Fresh {
			props.Back = func() { to(picking) }
		}
		return signin.Connect(props)
	})
})

type proofProps struct {
	prove   link.Doing[string, struct{}]
	check   link.Doing[struct{}, struct{}]
	model   string
	again   func()
	other   func()
	connect ui.Command
}

// proof shows whether the chosen model answers, and what to do when it does not.
var proof = component.New(func(c *state.Ctx, p proofProps) element.Node {
	out, over := p.prove.Outcome()
	if p.check.Pending() || p.prove.Pending() || !over && !failed(p.check) {
		return ui.Status(ui.Working, "Asking "+p.model+" for a short reply")
	}
	if over && out.OK() {
		return ui.Outcome(p.prove)
	}
	return component.Col(component.Props{Gap: 1}, ui.Outcome(p.check), ui.Outcome(p.prove),
		signin.Buttons(false, ui.Can("Try again", "", p.again), ui.Can("Choose another model", "", p.other), p.connect))
})

func failed[P, S any](d link.Doing[P, S]) bool {
	out, over := d.Outcome()
	return over && !out.OK()
}

// ModelsProps configures [Models].
type ModelsProps struct {
	Provider string                   // Lists this provider's models. Empty lists those of every provider that is ready.
	Setting  string                   // The setting the choice is saved to.
	Now      *providerv1.ListResponse // The providers, with the model new sessions start on.
	Own      bool                     // The person gave the provider's address, so a list that cannot be read offers to change it.
	Picked   func(model string)       // Runs once the server saved the model.
	More     []ui.Command             // More that can be done from here.
}

// Models lists models with what the server knows about each, and makes the chosen one the model new sessions start on.
func Models(p ModelsProps) element.Node { return modelList(p) }

// Listed is a model of a provider.
type Listed struct {
	*providerv1.Model
	Provider, ProviderTitle string
}

// Key names the model across providers, as the server's settings write it.
func (m Listed) Key() string { return m.Provider + ":" + m.GetId() }

// Offered is what providers list, with why a provider's list could not be read.
type Offered struct {
	Models []Listed
	Notes  []string
}

// LoadModels is a hook that reads the models of one provider, or of every provider that is ready when name is empty.
func LoadModels(c *state.Ctx, name string, providers []*providerv1.Provider) link.Data[Offered] {
	profile := signin.Within(c)
	var lines []string
	for _, p := range providers {
		if name == p.GetName() || name == "" && p.GetReady() && !p.GetHidden() {
			lines = append(lines, p.GetName()+"\t"+p.GetDisplayName())
		}
	}
	if name != "" && len(lines) == 0 {
		lines = []string{name + "\t" + name}
	}
	asked := strings.Join(lines, "\n") // Each provider with its title, as one key.
	return link.Load(c, func(ctx context.Context, conn link.Conn) (Offered, error) {
		var all Offered
		for line := range strings.FieldsFuncSeq(asked, func(r rune) bool { return r == '\n' }) {
			provider, title, _ := strings.Cut(line, "\t")
			// A provider without a kept list is asked, and the others answer from what they keep.
			got, err := providerv1connect.NewProviderServiceClient(conn).Models(ctx, &providerv1.ModelsRequest{Profile: profile, Provider: provider, Cached: name == ""})
			if err == nil && got.GetFallback() && name == "" {
				got, err = providerv1connect.NewProviderServiceClient(conn).Models(ctx, &providerv1.ModelsRequest{Profile: profile, Provider: provider})
			}
			if err != nil {
				if name != "" {
					return all, err
				}
				all.Notes = append(all.Notes, title+": "+link.Sentence(err))
				continue
			}
			if got.GetUnlisted() != "" {
				all.Notes = append(all.Notes, got.GetUnlisted())
			}
			for _, m := range got.GetDetails() {
				all.Models = append(all.Models, Listed{m, provider, title})
			}
		}
		return all, nil
	}, profile, name, asked)
}

// choice is a model to save.
type choice struct{ provider, model string }

// UsePrimary is a hook that makes a model the one new sessions start on. The server's guards ask first where they have a reason to.
func UsePrimary(c *state.Ctx, setting string, saved func(model string)) link.Doing[choice, struct{}] {
	profile := signin.Within(c)
	return link.Do(c, link.Act[choice]{Name: "Choose the model", Inline: true, Done: func(m choice, _ link.Outcome) { saved(m.model) },
		Call: func(ctx context.Context, conn link.Conn, m choice) (link.Outcome, error) {
			token, asks, err := Guarded(ctx, conn, profile, m.provider, m.model, setting)
			if err != nil || asks != nil {
				return link.Outcome{Ask: asks}, err
			}
			done, err := providerv1connect.NewProviderServiceClient(conn).SetPrimary(ctx, &providerv1.SetPrimaryRequest{Profile: profile, Provider: m.provider, Model: m.model, Token: token})
			return link.Did(done.GetSaid()), err
		}})
}

// Choice names a model for the action [UsePrimary] returns.
func Choice(provider, model string) choice { return choice{provider, model} }

// Guarded asks the server's model guards about a model that is saved to setting of a profile. It returns the token the save needs, or what the person
// has to confirm first. Once they confirmed, a guard that can only be answered for good is told not to ask about the model again.
func Guarded(ctx context.Context, conn link.Conn, profile, provider, model, setting string) (token string, asks *link.Question, err error) {
	service := providerv1connect.NewProviderServiceClient(conn)
	guard, err := service.Guard(ctx, &providerv1.GuardRequest{Profile: profile, Provider: provider, Model: model, Setting: setting})
	switch {
	case err != nil:
		return "", nil, err
	case guard.GetNever():
		return "", nil, link.Outcome{Tone: link.Broke, Said: guard.GetText(), Next: "Choose another model."}
	case len(guard.GetAnswers()) == 0:
		return guard.GetToken(), nil, nil
	case !link.Consented(ctx):
		return "", &link.Question{Title: guard.GetTitle(), Text: guard.GetText(), Yes: "Use it", Danger: true}, nil
	}
	if !slices.Contains(guard.GetAnswers(), providerv1.GuardAnswer_GUARD_ANSWER_ONCE) {
		if _, err := service.Allow(ctx, &providerv1.AllowRequest{Profile: profile, Provider: provider, Model: model}); err != nil {
			return "", nil, err
		}
	}
	return guard.GetToken(), nil, nil
}

var modelList = component.New(func(c *state.Ctx, p ModelsProps) element.Node {
	words := link.Words(c)
	list := state.UseRef(c, component.ListHandle{})
	moving, move := state.UseState(c, false)
	save := UsePrimary(c, p.Setting, p.Picked)
	models := LoadModels(c, p.Provider, p.Now.GetProviders())
	if moving {
		return signin.Address(signin.AddressProps{Provider: p.Provider, Done: func() { move(false); models.Reload() }, Back: func() { move(false) }})
	}
	return signin.Steady(p.Provider, models, func(all Offered) element.Node {
		more := slices.Clone(p.More)
		if p.Own && len(all.Models) == 0 {
			more = append([]ui.Command{ui.Can("Try again", "", models.Reload), ui.Can("Change the address", "", func() { move(true) })}, more...)
		}
		notes := make([]element.Node, len(all.Notes))
		for i, note := range all.Notes {
			notes[i] = ui.Status(ui.Attention, note)
		}
		if len(all.Models) == 0 {
			if len(notes) == 0 {
				notes = append(notes, ui.Status(ui.Attention, "The provider lists no models."))
			}
			return component.Col(component.Props{Gap: 1}, component.Col(component.Props{}, notes...), signin.Buttons(false, more...))
		}
		head := "Choose the model new chats start on"
		current := p.Now.GetPrimaryProvider() + ":" + p.Now.GetPrimaryModel()
		if !slices.ContainsFunc(all.Models, func(m Listed) bool { return m.Key() == current }) {
			current = ""
			for _, o := range p.Now.GetProviders() {
				if o.GetName() == p.Provider && o.GetDefaultModel() != "" {
					current = p.Provider + ":" + o.GetDefaultModel()
				}
			}
		}
		if current == "" {
			current = all.Models[0].Key()
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{ui.Heading(head)}, notes...)...), ui.Outcome(save),
			signin.ArrivingList(list, component.ListProps[Listed]{Collection: component.Collection[Listed]{
				Props: component.Props{Label: "Models", FlexGrow: 1, MinHeight: 4}, Ref: list, Items: all.Models, Selected: state.Default(current),
				Filter:  component.Filter{Show: len(all.Models) > 8, Placeholder: "Press / to search"},
				ItemKey: Listed.Key, ItemText: func(m Listed) string { return m.GetId() + " " + m.GetTitle() + " " + m.ProviderTitle },
				OnActivate: func(e component.Entry[Listed]) { save.Run(choice{e.Item.Provider, e.Item.GetId()}) }},
				Group: func(m Listed) string {
					if p.Provider != "" {
						return ""
					}
					return m.ProviderTitle
				},
				Render: func(e component.Entry[Listed]) element.Node {
					mark := ui.Plain
					if on, going := save.On(); going && on == (choice{e.Item.Provider, e.Item.GetId()}) {
						mark = ui.Working
					} else if e.Item.Key() == p.Now.GetPrimaryProvider()+":"+p.Now.GetPrimaryModel() {
						mark = ui.Good
					}
					return ModelRow(words, mark, e.Item)
				}}), ui.Buttons(false, more...))
	})
})

// ModelRow draws a model on one line: its name, then what decides between it and another.
func ModelRow(words *lang.Language, mark ui.State, m Listed) element.Node {
	return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(mark),
		component.Text(cmp.Or(m.GetTitle(), m.GetId()), ui.Line, style.Style{Width: style.Clamp(20, style.Pct(40), 40), FlexShrink: style.Off}),
		ui.Quiet(strings.Join(About(words, m.Model), ", "), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
}

// About says what decides between a model and another: whether it can be used now, its context, its price and what it can do.
func About(words *lang.Language, m *providerv1.Model) []string {
	var all []string
	if m.GetLimitedUntil() != nil && m.GetLimitedUntil().AsTime().After(time.Now()) {
		all = append(all, "at its limit until "+words.When(m.GetLimitedUntil().AsTime().Local()))
	}
	if m.GetNote() != "" {
		all = append(all, m.GetNote())
	}
	if m.GetDeprecated() {
		all = append(all, "retired soon")
	}
	if m.GetContext() > 0 {
		all = append(all, Count(m.GetContext())+" context")
	}
	if m.GetInputPrice() != "" && m.GetOutputPrice() != "" {
		all = append(all, "$"+m.GetInputPrice()+" in, $"+m.GetOutputPrice()+" out")
	}
	if m.GetAbilities() != "" {
		all = append(all, m.GetAbilities())
	}
	if m.GetTrains() {
		all = append(all, "may train on what you send")
	}
	return all
}

// Count writes a number of tokens in at most four characters and a letter.
func Count(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "M"
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}
