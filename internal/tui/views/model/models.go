package model

import (
	"context"
	"slices"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// modelsProps are the props for the tabs that use the model list.
type modelsProps struct {
	sight
	board *board
	list  kit.Query[*catalog]
}

// modelsTab lists the models from all providers, with a search field above them.
var modelsTab = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	s, b, list := props.sight, props.board, props.list.Value
	env := s.env
	words, provider := state.Use(c, b.words), state.Use(c, b.provider)
	field := state.UseRef(c, component.TextHandle{})
	rows := state.UseRef(c, element.FragmentHandle{})
	kit.UseActions(c, kit.T("This view"), kit.Action{Label: kit.T("Search models"), Key: "f", Do: func() { field.Current.Focus() }})

	actions := []kit.Action{
		{Label: kit.T("Filter by provider"), Key: "p", Hidden: provider != "", Do: func() {
			env.Choose(kit.Choosing{Title: kit.T("Choose a provider"), Options: list.providerChoices(),
				Pick: func(_ context.Context, name string) error {
					b.provider.Set(name)
					return nil
				}})
		}},
		{Label: kit.T("All providers"), Key: "p", Hidden: provider == "", Do: func() { b.provider.Set("") }},
		{Label: kit.T("Another model"), Key: "n", Do: func() { s.askModel(list, &agentv1.SetModelRequest{Provider: provider}, nil) }},
		{Label: kit.T("Reset to default"), Key: "x", Hidden: !s.own(), Run: func(ctx context.Context) error {
			answer, err := agent(env).SetModel(ctx, &agentv1.SetModelRequest{SessionId: s.session.ID, Profile: s.session.Profile, Clear: true})
			if err == nil {
				s.said(kit.T("Model"), answer.GetSaid())
			}
			return err
		}},
		{Label: kit.T("Refresh"), Key: "r", Do: func() { b.fetched.Update(func(n int) int { return n + 1 }) }},
		{Label: kit.T("Providers"), Key: "c", Do: func() { env.Open("providers", "") }},
	}

	search := strings.Fields(strings.ToLower(words))
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: "model-words", Style: style.Style{Height: 1, FlexShrink: style.Off}},
				Value: state.Bind(words, b.words.Set),
			},
			Ref: field, Placeholder: kit.T("Search by name, provider or ability"),
			OnSubmit: func(string) { rows.Current.Focus() },
		}}),
		kit.Load(props.list, func(l *catalog) element.Node {
			if l == nil {
				return nil
			}
			var shown []offer
			for _, o := range l.models {
				if (provider == "" || named(o.provider, provider)) && o.matches(search) {
					shown = append(shown, o)
				}
			}
			var notes, waiting element.Node
			if len(l.notes) > 0 {
				notes = kit.Banner(style.Warning, strings.Join(l.notes, " "))
			}
			if l.waiting > 0 {
				waiting = kit.Quiet(kit.N(l.waiting, "%d provider has not answered yet.", "%d providers have not answered yet.", l.waiting))
			}
			return column(notes, element.FragmentWithRef(rows, landed(len(shown) > 0, modelTable(modelTableProps{sight: s, list: l, shown: shown}))), waiting)
		}),
	)
})

// named reports whether name is the provider's name, type or display name.
func named(p *providerv1.Provider, name string) bool {
	return strings.EqualFold(p.GetName(), name) || strings.EqualFold(p.GetSpec(), name) || strings.EqualFold(p.GetDisplayName(), name)
}

// modelTableProps are the props of modelTable.
type modelTableProps struct {
	sight
	list  *catalog
	shown []offer
}

// modelTable shows the models that match the search.
var modelTable = component.New(func(c *state.Ctx, props modelTableProps) element.Node {
	s, now := props.sight, props.chat.Value
	used := func(o offer) bool {
		return o.provider.GetName() == now.GetProvider() && o.model.GetId() == now.GetModel()
	}
	start := ""
	if o := props.list.find(now); o != nil {
		start = o.key()
	}
	chosen, choose := state.UseState(c, "")
	selected := chosen
	if !slices.ContainsFunc(props.shown, func(o offer) bool { return o.key() == chosen }) {
		selected = start
	}
	empty := kit.T("No models match. To use a model that is not listed, choose \"Another model\".")
	if len(props.list.models) == 0 && props.list.waiting == 0 {
		empty = kit.T("No provider with models is connected. You can connect a provider under \"Providers\".")
	}
	small := state.Use(c, state.Select(app.Viewport, func(size style.Size) bool { return size.W < 95 }))
	columns := []kit.Column[offer]{
		{Title: kit.T("Model"), Width: style.Fr(3), Text: func(o offer) string {
			if used(o) {
				return "● " + o.model.GetId()
			}
			return "  " + o.model.GetId()
		}, Tone: func(o offer) style.Tone {
			if used(o) {
				return style.Primary
			}
			return style.Neutral
		}},
		{Title: kit.T("Provider"), Width: 18, Text: func(o offer) string { return o.provider.GetDisplayName() }},
		{Title: kit.T("Context"), Width: 8, Align: style.End, Text: func(o offer) string { return tokens(o.model.GetContext()) }},
		{Title: kit.T("In / out"), Width: 15, Align: style.End, Text: func(o offer) string { return price(o.model) }},
	}
	if !small {
		columns = append(columns, kit.Column[offer]{Title: kit.T("Notes"), Width: style.Fr(2), Quiet: true, Text: notesOf})
	}
	return kit.Table(kit.TableProps[offer]{
		Label: kit.T("Models"), Items: props.shown, Key: offer.key, Columns: columns, NoSort: true, Empty: empty,
		Selected: state.Bind(selected, choose),
		OnOpen:   func(o offer) { s.env.Run(s.useAction(o)) },
		Actions:  func(o offer) []kit.Action { return s.modelActions(props.list, o) },
	})
})

// useAction returns the action for using a model in the session, or in new sessions when the chat does not have a session.
func (s sight) useAction(o offer) kit.Action {
	label, reach := kit.T("Use here"), reachSession
	if !s.own() {
		label = kit.T("Use for new sessions")
	}
	return kit.Action{Label: label, Key: "u", Primary: true, Run: s.taking(o, reach)}
}

// taking returns the work for using a model with the given reach.
func (s sight) taking(o offer, reach string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return s.take(ctx, &agentv1.SetModelRequest{Provider: o.provider.GetName(), Model: o.model.GetId(), Reach: reach})
	}
}

// modelActions returns a model's actions.
func (s sight) modelActions(list *catalog, o offer) []kit.Action {
	return []kit.Action{
		s.useAction(o),
		{Label: kit.T("Next reply only"), Key: "o", Hidden: !s.own(), Run: s.taking(o, reachOnce)},
		{Label: kit.T("New sessions too"), Key: "g", Hidden: !s.own(), Run: s.taking(o, reachGlobal)},
		{Label: kit.T("Choose an effort"), Key: "w", Do: func() {
			efforts := slices.Clone(o.model.GetEfforts())
			if len(efforts) > 0 && !o.model.GetMandatoryReasoning() && !slices.Contains(efforts, "none") {
				efforts = append([]string{"none"}, efforts...)
			}
			s.askModel(list, &agentv1.SetModelRequest{Provider: o.provider.GetName(), Model: o.model.GetId()}, efforts)
		}},
		{Label: kit.T("Save as shortcut"), Key: "s", Do: func() {
			editShortcut(s, list, &agentv1.ModelAlias{Provider: o.provider.GetName(), Model: o.model.GetId()}, false, func() {})
		}},
		{Label: kit.T("Details"), Key: "i", Do: func() { s.env.Show(o.model.GetId(), modelDetail(s, o)) }},
	}
}

// modelDetail shows a model's details.
func modelDetail(s sight, o offer) element.Node {
	m := o.model
	efforts := make([]string, len(m.GetEfforts()))
	for i, e := range m.GetEfforts() {
		efforts[i] = effortTitle(s.set, e)
	}
	speeds := make([]string, len(m.GetSpeeds()))
	for i, v := range m.GetSpeeds() {
		speeds[i] = s.set.title(keySpeed, v)
	}
	reasoning := strings.Join(efforts, ", ")
	if m.GetMandatoryReasoning() {
		reasoning = joined(reasoning, kit.T("cannot be turned off"))
	}
	limited, trains, old := "", "", ""
	if m.GetLimitedUntil() != nil {
		limited = kit.T("Every account has reached this model's limit until %s.", kit.When(m.GetLimitedUntil().AsTime().Local()))
	}
	if m.GetTrains() {
		trains = kit.T("The vendor may train on your data.")
	}
	if m.GetDeprecated() {
		old = kit.T("This model is about to be retired.")
	}
	cost := func(usd string) string {
		if usd == "" {
			return ""
		}
		return kit.T("$%s per million tokens", usd)
	}
	var about element.Node
	if m.GetDescription() != "" {
		about = component.Text(m.GetDescription())
	}
	return component.Col(component.Props{Gap: 1}, about, kit.Facts(
		kit.Fact{Label: kit.T("Name"), Value: m.GetTitle()},
		kit.Fact{Label: kit.T("Provider"), Value: o.provider.GetDisplayName()},
		kit.Fact{Label: kit.T("Creator's ID"), Value: m.GetCanonical()},
		kit.Fact{Label: kit.T("Note"), Value: m.GetNote()},
		kit.Fact{Label: kit.T("Context"), Value: tokens(m.GetContext())},
		kit.Fact{Label: kit.T("Maximum output"), Value: tokens(m.GetMaxOutput())},
		kit.Fact{Label: kit.T("Input"), Value: cost(m.GetInputPrice())},
		kit.Fact{Label: kit.T("Cached input"), Value: cost(m.GetCacheReadPrice())},
		kit.Fact{Label: kit.T("Output"), Value: cost(m.GetOutputPrice())},
		kit.Fact{Label: kit.T("Abilities"), Value: m.GetAbilities()},
		kit.Fact{Label: kit.T("Reasoning efforts"), Value: reasoning},
		kit.Fact{Label: kit.T("Other speeds"), Value: strings.Join(speeds, ", ")},
		kit.Fact{Label: kit.T("Limit"), Value: limited, Tone: style.Warning},
		kit.Fact{Label: kit.T("Privacy"), Value: trains, Tone: style.Warning},
		kit.Fact{Label: kit.T("Retirement"), Value: old, Tone: style.Warning},
	))
}

// notesOf returns a short summary of a model's limits and abilities.
func notesOf(o offer) string {
	m := o.model
	limited, old, trains := "", "", ""
	if m.GetLimitedUntil() != nil {
		limited = kit.T("limited until %s", kit.Short(m.GetLimitedUntil().AsTime()))
	}
	if m.GetDeprecated() {
		old = kit.T("about to be retired")
	}
	if m.GetTrains() {
		trains = kit.T("may train on your data")
	}
	return joined(limited, old, m.GetNote(), trains, m.GetAbilities())
}

// tokens returns a short token count, such as 200k, or an empty string when the count is unknown.
func tokens(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n >= 1_000_000:
		return kit.Number(float64(n/100_000)/10) + "M"
	case n >= 1000:
		return kit.Number(n/1000) + "k"
	}
	return kit.Number(n)
}

// price returns the input and output prices per million tokens, or an empty string when both are unknown.
func price(m *providerv1.Model) string {
	if m.GetInputPrice() == "" && m.GetOutputPrice() == "" {
		return ""
	}
	return "$" + kit.Or(m.GetInputPrice(), "?") + " / $" + kit.Or(m.GetOutputPrice(), "?")
}
