package views

import (
	"cmp"
	"context"
	"strings"
	"sync"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
)

// modelView is the picker for the model that answers in the shown session.
func modelView() View {
	return View{
		Target: "model", Title: "Switch model", About: "Pick the model that answers in this session", Group: GroupSession,
		Words: "provider llm engine", Dialog: true,
		Render: func(open Open) m.Node { return modelPicker(open) },
	}
}

// offered is one model a provider offers.
type offered struct {
	provider *providerv1.Provider
	model    *providerv1.Model
	id       string
}

// modelListing holds the models fetched across ready providers along with any per-provider fetch failures.
type modelListing struct {
	offers []offered
	failed []string
}

// modelPicker lists every ready provider's models, each under its provider, and moves the session to the model the user picks.
var modelPicker = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	shown := m.UseStore(c, app.Shown)
	ready := m.UseStore(c, app.Ready)
	models := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (modelListing, error) {
		service := providerv1connect.NewProviderServiceClient(conn)
		listed, err := service.List(ctx, &providerv1.ListRequest{})
		if err != nil {
			return modelListing{}, err
		}
		var providers []*providerv1.Provider
		for _, provider := range listed.GetProviders() {
			if provider.GetDisabled() || provider.GetHidden() || !provider.GetReady() {
				continue
			}
			providers = append(providers, provider)
		}
		answers := make([]*providerv1.ModelsResponse, len(providers))
		problems := make([]string, len(providers))
		var wait sync.WaitGroup
		for n, provider := range providers {
			wait.Add(1)
			go func() {
				defer wait.Done()
				answer, err := service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName(), Cached: true})
				if err == nil && (answer.GetFallback() || len(answer.GetModels()) == 0) {
					answer, err = service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName()})
				}
				if err != nil {
					problems[n] = app.Say(err)
					return
				}
				answers[n] = answer
			}()
		}
		wait.Wait()
		var out modelListing
		for n, provider := range providers {
			if problems[n] != "" {
				out.failed = append(out.failed, w.T("%s: %s", cmp.Or(provider.GetDisplayName(), provider.GetName()), problems[n]))
				continue
			}
			details := map[string]*providerv1.Model{}
			for _, detail := range answers[n].GetDetails() {
				details[detail.GetId()] = detail
			}
			for _, id := range answers[n].GetModels() {
				out.offers = append(out.offers, offered{provider: provider, model: details[id], id: id})
			}
		}
		return out, nil
	}, nil)

	current := ready.GetProvider() + "\x00" + ready.GetModel()
	if shown.T != nil && shown.T.State().GetModel() != "" {
		current = shown.T.State().GetProvider() + "\x00" + shown.T.State().GetModel()
	}
	options := make([]kit.Option, 0, len(models.Value.offers))
	for _, offer := range models.Value.offers {
		about := kit.OneLine(offer.model.GetDescription())
		badge := ""
		if size := offer.model.GetContext(); size > 0 {
			badge = w.T("%s context", kit.Short(size))
		}
		if offer.model.GetDeprecated() {
			badge = w.T("retiring")
		}
		title := offer.model.GetTitle()
		if title == "" {
			title = offer.id
		}
		options = append(options, kit.Option{
			Value: offer.provider.GetName() + "\x00" + offer.id, Title: title, About: about, Badge: badge,
			Group: strings.TrimSpace(offer.provider.GetDisplayName() + "  " + offer.provider.GetName()),
		})
	}
	problem := models.Problem
	if problem == "" && len(models.Value.failed) > 0 {
		problem = strings.Join(models.Value.failed, "\n")
	}
	if models.Ready && len(options) == 0 && problem == "" {
		problem = w.T("No provider is ready yet. Connect one under Providers.")
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Switch model"), Options: options, Current: current, Loading: models.Loading && !models.Ready, Problem: problem, Close: open.Close,
		Submit: func(ctx context.Context, value string) error {
			provider, model, _ := strings.Cut(value, "\x00")
			said, err := app.SetModel(ctx, provider, model, "")
			if err != nil {
				return err
			}
			if said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Model"), Text: said, Key: "model"})
			}
			return nil
		},
	})
})

// effortView is the picker for how hard the model reasons in the shown session.
func effortView() View {
	return View{
		Target: "reasoning", Also: []string{"effort"}, Title: "Reasoning effort", About: "Pick how hard the model reasons in this session",
		Group: GroupSession, Words: "thinking effort", Dialog: true,
		Render: func(open Open) m.Node { return effortPicker(open) },
	}
}

// effortPicker lists the reasoning efforts the session's model offers, weakest first.
var effortPicker = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	shown := m.UseStore(c, app.Shown)
	ready := m.UseStore(c, app.Ready)
	current := ready.GetEffort()
	if shown.T != nil && shown.T.State().GetReasoningEffort() != "" {
		current = shown.T.State().GetReasoningEffort()
	}
	options := make([]kit.Option, 0, len(ready.GetEfforts())+1)
	for _, effort := range ready.GetEfforts() {
		options = append(options, kit.Option{Value: effort, Title: effort})
	}
	problem := ""
	if len(options) == 0 {
		problem = w.T("This model does not offer a choice of reasoning effort.")
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Reasoning effort"), Options: options, Current: current, Problem: problem, Close: open.Close,
		Submit: func(ctx context.Context, value string) error {
			said, err := app.SetEffort(ctx, value)
			if err == nil && said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Reasoning"), Text: said, Key: "effort"})
			}
			return err
		},
	})
})
