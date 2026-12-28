package localmodels

import (
	"context"

	icebath "github.com/lotekrelay/icebath-server/v2"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// useCatalog follows the catalog, which says how well each model fits the server's computer.
func useCatalog(c *state.Ctx) live[llamacppv1.CatalogResponse] {
	env := kit.Use(c)
	return useLive(c, kit.T("Reload"),
		func(ctx context.Context, each func(*llamacppv1.CatalogResponse)) *icebath.Follower {
			return env.Client.FollowModelCatalog(ctx, &llamacppv1.CatalogRequest{}, each, icebath.FollowOptions{}).Follower
		},
		func(ctx context.Context) (*llamacppv1.CatalogResponse, error) {
			return desk{env}.models().Catalog(ctx, &llamacppv1.CatalogRequest{})
		})
}

// fitted renders the catalog, or a loading line until it arrives. The first load takes a long time.
func fitted(catalog live[llamacppv1.CatalogResponse], render func(r *llamacppv1.CatalogResponse) element.Node) element.Node {
	if !catalog.Loaded && catalog.Err == nil {
		return component.Col(component.Props{Style: kit.Fill},
			kit.Loading(kit.T("Loading the catalog. The first time, it comes from Hugging Face, which can take several minutes.")))
	}
	return kit.Load(catalog.Query, render)
}

// catalogTab is a table with the most popular models and how well each one fits.
var catalogTab = component.New(func(c *state.Ctx, at pick) element.Node {
	env := kit.Use(c)
	d := desk{env}
	catalog := useCatalog(c)
	fits := catalog.Value.GetFits()
	selected := useRow(c, at, fits, (*llamacppv1.Fit).GetId, (*llamacppv1.Fit).GetId)
	refresh := kit.Action{Label: kit.T("Refresh from Hugging Face"), Key: "f", Run: func(ctx context.Context) error {
		env.Notify(style.Primary, kit.T("Refreshing the catalog"), kit.T("This can take several minutes. The catalog updates here when it is done."))
		answer, err := d.models().Refresh(ctx, &llamacppv1.RefreshRequest{})
		return d.said(kit.T("Catalog refreshed"), answer, err)
	}}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{refresh, catalog.again}},
		fitted(catalog, func(r *llamacppv1.CatalogResponse) element.Node {
			return component.Responsive(component.Props{Style: kit.Fill}, func(room style.Size) element.Node {
				columns := []kit.Column[*llamacppv1.Fit]{
					{Title: kit.T("Model"), Width: style.Fr(3), Text: fitName},
					{Title: kit.T("Fits"), Width: 13, Text: func(f *llamacppv1.Fit) string { return first(fitState(f)) },
						Tone: func(f *llamacppv1.Fit) style.Tone { return second(fitState(f)) }},
					{Title: kit.T("Download"), Width: 10, Align: style.End, Text: func(f *llamacppv1.Fit) string { return size(f.GetSize()) }},
					{Title: kit.T("Context"), Width: 9, Align: style.End, Text: func(f *llamacppv1.Fit) string { return tokens(int64(f.GetWindow())) }},
				}
				if room.W >= 90 {
					columns = append(columns,
						kit.Column[*llamacppv1.Fit]{Title: kit.T("Tokens"), Width: 13, Align: style.End,
							Text: func(f *llamacppv1.Fit) string { return speed(f.GetSpeed()) }},
						kit.Column[*llamacppv1.Fit]{Title: kit.T("Weights"), Width: 11, Text: (*llamacppv1.Fit).GetQuant},
						kit.Column[*llamacppv1.Fit]{Title: kit.T("Repository"), Width: style.Fr(2), Quiet: true, Text: (*llamacppv1.Fit).GetRepo})
				}
				return kit.Table(kit.TableProps[*llamacppv1.Fit]{
					Label: kit.T("Catalog"), Items: r.GetFits(), Key: (*llamacppv1.Fit).GetId, Selected: selected, Filter: len(r.GetFits()) > 8,
					Empty: kit.T("The catalog is empty because Hugging Face could not be read. " +
						"Check the internet connection on the server's computer, then refresh the catalog."),
					Columns: columns, OnOpen: func(f *llamacppv1.Fit) { env.Push(f.GetName(), fitPage(f.GetId())) },
					Actions: func(f *llamacppv1.Fit) []kit.Action { return d.fitActions(f) },
				})
			})
		}))
})

// fitName returns a catalog model's name, and marks the recommended model.
func fitName(f *llamacppv1.Fit) string {
	if f.GetRecommended() {
		return kit.T("%s (recommended)", f.GetName())
	}
	return f.GetName()
}

// fitState returns a label for whether a model runs on the server's computer, and the label's tone.
func fitState(f *llamacppv1.Fit) (string, style.Tone) {
	switch {
	case f.GetDownloaded() != "":
		return kit.T("Downloaded"), style.Primary
	case !f.GetFits():
		return kit.T("Too big"), style.Danger
	case f.GetNeeds() != "":
		return kit.T("Newer engine"), style.Warning
	case f.GetSpilled():
		return kit.T("Slower"), style.Warning
	}
	return kit.T("Yes"), style.Success
}

// fitActions returns the actions for a catalog model.
func (d desk) fitActions(f *llamacppv1.Fit) []kit.Action {
	question := kit.T("Download %s (%s), make it the default for new sessions and load it?", f.GetName(), kit.Size(float64(f.GetSize())))
	model := f.GetId()
	if f.GetDownloaded() != "" {
		model = f.GetDownloaded()
		question = kit.T("Make %s the default for new sessions, start the server and load the model?", f.GetName())
	}
	return []kit.Action{
		{Label: kit.T("Use it"), Key: "u", Primary: true, Confirm: question, Run: func(ctx context.Context) error { return d.use(ctx, model) }},
		{Label: kit.T("Download"), Key: "w", Hidden: f.GetDownloaded() != "", Run: func(ctx context.Context) error {
			return d.started(d.models().Download(ctx, &llamacppv1.DownloadRequest{Entry: f.GetId(), RequestId: requestID()}))
		}},
		{Label: kit.T("All builds"), Key: "b", Do: func() { d.env.Push(f.GetRepo(), repoPage(f.GetRepo())) }},
		{Label: kit.T("License"), Key: "i", Run: func(ctx context.Context) error { return d.license(ctx, f.GetRepo()) }},
	}
}

// fitPage is a catalog model's page.
var fitPage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	return fitted(useCatalog(c), func(r *llamacppv1.CatalogResponse) element.Node {
		for _, f := range r.GetFits() {
			if f.GetId() != id {
				continue
			}
			words, tone := fitState(f)
			if words == kit.T("Yes") {
				words = kit.T("Fits")
			}
			actions := desk{env}.fitActions(f)
			needs := ""
			if f.GetNeeds() != "" {
				needs = kit.T("Build %s or newer. The installed build is older.", f.GetNeeds())
				actions = append(actions, kit.Action{Label: kit.T("Update the engine"), Key: "e", Do: func() { env.Open("programs", "") }})
			}
			return page(f.GetName(), words, tone, "", append(actions, hubLink(env, f.GetRepo())), scroll(kit.Facts(
				kit.Fact{Label: kit.T("On this computer"), Value: f.GetWhy()},
				kit.Fact{Label: kit.T("Recommended"), Value: f.GetReason(), Tone: style.Success},
				kit.Fact{Label: kit.T("Engine needed"), Value: needs, Tone: style.Warning},
				kit.Fact{Label: kit.T("On Hugging Face"), Value: f.GetDescription()},
				kit.Fact{Label: kit.T("Repository"), Value: f.GetRepo()},
				kit.Fact{Label: kit.T("Best build"), Value: list(f.GetQuant(), size(f.GetSize()))},
				kit.Fact{Label: kit.T("Starting context"), Value: tokens(int64(f.GetWindow()))},
				kit.Fact{Label: kit.T("Tokens"), Value: speed(f.GetSpeed())},
				kit.Fact{Label: kit.T("Reads images"), Value: yesNo(f.GetSees())},
				kit.Fact{Label: kit.T("On disk as"), Value: f.GetDownloaded()},
			)))
		}
		return kit.Empty(kit.T("%s is no longer in the catalog.", id))
	})
})
