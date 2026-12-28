package localmodels

import (
	"context"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// modelsProps are the props of modelsTab.
type modelsProps struct {
	overview *llamacppv1.OverviewResponse
	again    kit.Action
	show     func(tab string) // Opens another tab
	pick     pick
}

// modelsTab is a table with the models on the server computer's disk.
var modelsTab = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	env := kit.Use(c)
	d, r := desk{env}, props.overview
	models := r.GetModels()
	selected := useRow(c, props.pick, models, (*llamacppv1.Model).GetId, (*llamacppv1.Model).GetId)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Get a model"), Key: "a", Primary: len(models) == 0, Do: func() { props.show(tabCatalog) }},
		{Label: kit.T("Search Hugging Face"), Key: "s", Do: func() { props.show(tabSearch) }},
		props.again,
	}}, component.Responsive(component.Props{Style: kit.Fill}, func(room style.Size) element.Node {
		columns := []kit.Column[*llamacppv1.Model]{
			{Title: kit.T("Model"), Width: style.Fr(3), Text: (*llamacppv1.Model).GetId},
			{Title: kit.T("State"), Width: 18, Text: func(m *llamacppv1.Model) string { return first(modelState(r, m)) },
				Tone: func(m *llamacppv1.Model) style.Tone { return second(modelState(r, m)) }},
			{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(m *llamacppv1.Model) string { return size(m.GetSize()) }},
			{Title: kit.T("Context"), Width: 9, Align: style.End, Text: func(m *llamacppv1.Model) string {
				if m.GetProblem() == "" && m.GetReach() == 0 {
					return kit.T("too big")
				}
				return tokens(int64(m.GetReach()))
			}},
		}
		if room.W >= 90 {
			columns = append(columns, kit.Column[*llamacppv1.Model]{Title: kit.T("Weights"), Width: 11, Text: (*llamacppv1.Model).GetQuant},
				kit.Column[*llamacppv1.Model]{Title: kit.T("Abilities"), Width: style.Fr(2), Quiet: true, Text: func(m *llamacppv1.Model) string {
					return abilities(m.GetTools(), m.GetThinks(), m.GetSees())
				}})
		}
		return kit.Table(kit.TableProps[*llamacppv1.Model]{
			Label: kit.T("Models on disk"), Items: models, Key: (*llamacppv1.Model).GetId, Selected: selected, Filter: len(models) > 8,
			Empty:   kit.T("There are no models on the server's computer. Get a model from the catalog, or search Hugging Face."),
			Columns: columns, OnOpen: func(m *llamacppv1.Model) { env.Push(m.GetId(), modelPage(m.GetId())) },
			Actions: func(m *llamacppv1.Model) []kit.Action { return d.modelActions(r, m, nil) },
		})
	}))
})

// modelActions returns the actions for a model on disk. The delete action calls leave after it succeeds, unless leave is nil.
func (d desk) modelActions(r *llamacppv1.OverviewResponse, m *llamacppv1.Model, leave func()) []kit.Action {
	id, broken := m.GetId(), m.GetProblem() != ""
	loaded := loadedOf(r, id) != nil
	lost := kit.T("Delete %s? Its files are deleted from the server's computer, which frees %s.", id, kit.Size(float64(m.GetSize())))
	if r.GetPrimary() == id {
		lost += " " + kit.T("It is this profile's default model, so new sessions need a different model.")
	}
	return []kit.Action{
		{Label: kit.T("Use it"), Key: "u", Primary: true, Disabled: broken,
			Confirm: kit.T("Make %s the default for new sessions, start the server and load the model?", id),
			Run:     func(ctx context.Context) error { return d.use(ctx, id) }},
		{Label: kit.T("Make default"), Key: "c", Disabled: broken || r.GetPrimary() == id,
			Run: func(ctx context.Context) error {
				answer, err := d.models().Choose(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: requestID()})
				return d.said(kit.T("Default model"), answer, err)
			}},
		{Label: kit.T("Load"), Key: "l", Hidden: loaded, Disabled: broken, Run: func(ctx context.Context) error { return d.load(ctx, id) }},
		{Label: kit.T("Unload"), Key: "l", Hidden: !loaded, Run: func(ctx context.Context) error { return d.unload(ctx, id) }},
		{Label: kit.T("Check files"), Key: "v", Run: func(ctx context.Context) error {
			return d.started(d.models().Check(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: requestID()}))
		}},
		{Label: kit.T("Delete"), Key: "d", Tone: style.Danger, Confirm: lost, Run: func(ctx context.Context) error {
			answer, err := d.models().Delete(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: requestID()})
			if err == nil && leave != nil {
				leave()
			}
			return d.said(kit.T("Model deleted"), answer, err)
		}},
	}
}

// modelPage is a downloaded model's page. It updates while the model is loaded and used.
func modelPage(id string) *element.Element {
	return element.New(renderModelPage, id)
}

func renderModelPage(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	overview := useOverview(c)
	return kit.Load(overview.Query, func(r *llamacppv1.OverviewResponse) element.Node {
		for _, m := range r.GetModels() {
			if m.GetId() != id {
				continue
			}
			words, tone := modelState(r, m)
			var problem element.Node
			if m.GetProblem() != "" {
				problem = kit.Banner(style.Danger, m.GetProblem())
			}
			actions := desk{env}.modelActions(r, m, func() { env.Back() })
			if m.GetEntry() != "" {
				actions = append(actions, kit.Action{Label: kit.T("Other builds"), Key: "b", Do: func() {
					env.Push(m.GetEntry(), repoPage(m.GetEntry()))
				}})
			}
			return page(m.GetId(), words, tone, m.GetName(), append(actions, overview.again), problem,
				scroll(kit.Facts(modelFacts(m)...), memorySection(loadedOf(r, id))))
		}
		return kit.Empty(kit.T("%s is not on the server's computer.", id))
	})
}

// modelFacts lists a downloaded model's details.
func modelFacts(m *llamacppv1.Model) []kit.Fact {
	reach := kit.Fact{Label: kit.T("Largest context here"), Value: tokens(int64(m.GetReach()))}
	if m.GetReach() == 0 && m.GetProblem() == "" {
		reach.Value, reach.Tone = kit.T("The model does not fit in this computer's memory."), style.Warning
	}
	return []kit.Fact{
		{Label: kit.T("Size"), Value: size(m.GetSize())},
		reach,
		{Label: kit.T("Trained for"), Value: tokens(m.GetTrained())},
		{Label: kit.T("Weights"), Value: m.GetQuant()},
		{Label: kit.T("Architecture"), Value: m.GetArchitecture()},
		{Label: kit.T("Calls tools"), Value: yesNo(m.GetTools())},
		{Label: kit.T("Reasons first"), Value: yesNo(m.GetThinks())},
		{Label: kit.T("Reads images"), Value: yesNo(m.GetSees())},
		{Label: kit.T("Downloaded from"), Value: m.GetEntry()},
		{Label: kit.T("File"), Value: m.GetPath()},
	}
}

// memorySection shows how a loaded model runs in the server's memory. It returns nil when the model is not loaded.
func memorySection(l *llamacppv1.Loaded) element.Node {
	if l == nil {
		return nil
	}
	words, tone := loadWords(l)
	layers := ""
	if l.GetOf() > 0 {
		layers = kit.T("%d of %d on the GPU", l.GetLayers(), l.GetOf())
	}
	spilled := ""
	if l.GetSpilled() {
		spilled = kit.T("Part of the weights is in system memory, which is slower.")
	}
	return kit.Section(kit.T("In memory"), kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: list(words, l.GetStage()), Tone: tone},
		kit.Fact{Label: kit.T("Context"), Value: tokens(int64(max(l.GetGranted(), l.GetWindow())))},
		kit.Fact{Label: kit.T("Why this context"), Value: l.GetReason()},
		kit.Fact{Label: kit.T("Memory"), Value: size(l.GetMemory())},
		kit.Fact{Label: kit.T("Layers"), Value: layers},
		kit.Fact{Label: kit.T("Speed"), Value: spilled, Tone: style.Warning},
		kit.Fact{Label: kit.T("Last used"), Value: moment(kit.Epoch(l.GetUsedUnix()))},
	))
}

// use makes a model the default for new sessions and loads it. If model is a repository, the server downloads it first.
func (d desk) use(ctx context.Context, model string) error {
	return d.started(d.models().Use(ctx, &llamacppv1.ModelRequest{Model: model, RequestId: requestID()}))
}

// load loads a model into the server's memory.
func (d desk) load(ctx context.Context, model string) error {
	return d.reached(ctx, kit.T("Load the model"), func(ctx context.Context, provider string) error {
		answer, err := d.providers().Load(ctx, &providerv1.LoadRequest{Provider: provider, Model: model, RequestId: requestID()})
		if err == nil {
			d.watch(answer.GetJob())
		}
		return err
	})
}

// unload removes a model from the server's memory.
func (d desk) unload(ctx context.Context, model string) error {
	return d.reached(ctx, kit.T("Unload the model"), func(ctx context.Context, provider string) error {
		answer, err := d.providers().Unload(ctx, &providerv1.UnloadRequest{Provider: provider, Model: model, RequestId: requestID()})
		if err == nil {
			d.env.Notify(good, kit.T("Model unloaded"), answer.GetSaid())
		}
		return err
	})
}

// reached calls run with the name of the profile's provider for local models. If the profile does not have that provider, it asks the
// user to add it first.
func (d desk) reached(ctx context.Context, title string, run func(ctx context.Context, provider string) error) error {
	listed, err := d.providers().List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return err
	}
	for _, p := range listed.GetProviders() {
		if p.GetLoads() && p.GetSpec() == providerKind {
			return run(ctx, p.GetName())
		}
	}
	d.env.Confirm(kit.Confirmation{
		Title: title, Yes: kit.T("Add provider"),
		Body: kit.T("This profile has no provider for local models, and it needs that provider to load and unload them. Add the provider? " +
			"The default model does not change."),
		Run: func(ctx context.Context) error {
			added, err := d.providers().Add(ctx, &providerv1.AddRequest{Spec: providerKind, RequestId: requestID()})
			if err != nil {
				return err
			}
			return run(ctx, added.GetProvider().GetName())
		},
	})
	return nil
}
