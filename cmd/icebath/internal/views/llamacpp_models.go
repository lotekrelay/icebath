package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	llamacppv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// llamacppModels lists the models in the local models folder and what each can do on this computer, and uses, loads, unloads, checks
// and deletes them.
var llamacppModels = m.Component(func(c *m.Ctx, p llamacppProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	o := p.overview
	loaded := map[string]*llamacppv1.Loaded{}
	for _, held := range o.GetLoaded() {
		loaded[held.GetId()] = held
	}
	catalog := func() { p.onTab(llamacppCatalogTab) }
	problem := ""
	if o == nil {
		problem = p.problem
	}
	about := w.T("A local model runs on the host with no provider and no key. Download one from the catalog.")
	if folder := o.GetFolder(); folder != "" {
		about = w.T("A local model runs on the host with no provider and no key. Download one from the catalog, or put a GGUF file in %s.",
			kit.Tilde(folder))
	}

	return kit.Browse(kit.BrowseProps[*llamacppv1.Model]{
		Page:   p.frame(w, nav, run.Busy, kit.Action{Key: "n", Title: w.T("download"), Run: catalog}),
		ID:     "llamacpp-models",
		Items:  o.GetModels(),
		Choose: p.opening.choose,
		Empty: kit.EmptyProps{Loading: o == nil && problem == "", Problem: problem, Title: w.T("No models downloaded yet"), About: about,
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: catalog}},
		Row: func(model *llamacppv1.Model) kit.Row {
			row := kit.Row{Key: model.GetId(), Title: kit.OneLine(cmp.Or(model.GetName(), model.GetId())),
				Note: strings.TrimSpace(model.GetQuant() + "  " + llamacppSize(w, model.GetSize())),
				Find: model.GetId() + " " + model.GetArchitecture() + " " + model.GetEntry()}
			held := loaded[model.GetId()]
			switch {
			case model.GetProblem() != "":
				row.Tone, row.Badge = core.ToneError, w.T("broken")
			case held.GetStatus() == "loading":
				row.Busy, row.Badge = true, w.T("loading")
			case held != nil:
				row.Tone, row.Badge = core.ToneGood, w.T("in memory")
			default:
				row.Plain = true
			}
			if model.GetId() == o.GetPrimary() && model.GetProblem() == "" && held.GetStatus() != "loading" {
				row.Badge = w.T("default")
			}
			return row
		},
		Detail: func(model *llamacppv1.Model) m.Node {
			nodes := []m.Node{
				kit.Heading(th, kit.OneLine(cmp.Or(model.GetName(), model.GetId())), strings.TrimSpace(model.GetArchitecture()+" "+model.GetQuant())),
				kit.Facts(llamacppModelFacts(w, model, o.GetPrimary())),
			}
			if held := loaded[model.GetId()]; held != nil {
				nodes = append(nodes, kit.Part(th, w.T("In memory"), llamacppLoadedPart(held)))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(model *llamacppv1.Model) []kit.Action {
			id := model.GetId()
			title := kit.OneLine(cmp.Or(model.GetName(), id))
			broken := off(model.GetProblem() != "", model.GetProblem())
			use := func() {
				llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
					return service.Use(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: uuid.NewString()})
				})
			}
			acts := []kit.Action{{Key: "enter", Title: w.T("use"), Main: true, Off: broken, Run: func() {
				// Using a model with no engine installed first downloads and installs an engine, so the user agrees to it first.
				if o.GetEngine() != "" {
					use()
					return
				}
				llamacppAsk(nav, w.T("Use %s?", title), llamacppBest(o),
					w.T("No llama.cpp engine is installed yet, so icebath first downloads and installs the one that runs best on this computer. "+
						"Then it starts the server, loads the model, and new sessions start on it."),
					w.T("Install and use"), use)
			}}}
			if loaded[id] != nil {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("unload"), Run: func() {
					run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
						answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Unload(ctx, &llamacppv1.ModelRequest{Model: id,
							RequestId: uuid.NewString()})
						llamacppSaid(app, answer.GetSaid())
						return err
					})
				}})
			} else {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("load"), Off: broken, Run: func() {
					llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
						return service.Load(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: uuid.NewString()})
					})
				}})
			}
			acts = append(acts,
				kit.Action{Title: w.T("make default"), Off: cmp.Or(broken, off(id == o.GetPrimary(), w.T("New sessions already start on this model."))),
					Run: func() {
						run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
							answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Choose(ctx, &llamacppv1.ModelRequest{Model: id,
								RequestId: uuid.NewString()})
							llamacppSaid(app, answer.GetSaid())
							return err
						})
					}},
				kit.Action{Key: "t", Title: w.T("check files"), Run: func() {
					llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
						return service.Check(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: uuid.NewString()})
					})
				}},
				kit.Action{Key: "o", Title: w.T("Hugging Face"), Run: func() { nav.Link(llamacppHub(model.GetEntry())) }, Quiet: model.GetEntry() == "",
					Off: off(model.GetEntry() == "", w.T("icebath did not download this model, so no Hugging Face repository is known."))},
				kit.Action{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() {
					clip.Copy(model.GetPath())
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied path for %s.", title)})
				}},
				kit.Action{Key: "d", Title: w.T("delete"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete %s?", title), Detail: model.GetPath(), Danger: true, Action: w.T("Delete"),
							Close: close, About: w.T("The model leaves memory and its files are deleted from the models folder. You can download it again."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*llamacppv1.ActionResponse, error) {
									return llamacppv1connect.NewLocalModelsServiceClient(conn).Delete(ctx, &llamacppv1.ModelRequest{Model: id,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									llamacppSaid(app, answer.GetSaid())
								}
								return err
							}})
					})
				}},
			)
			return acts
		},
	})
})

// llamacppModelFacts lists what a downloaded model is and what it can do on this computer. primary is the model new sessions start on.
func llamacppModelFacts(w *lang.Language, model *llamacppv1.Model, primary string) []kit.Fact {
	reach, tone := w.T("Does not fit in this computer's memory"), core.ToneWarn
	if r := model.GetReach(); r > 0 {
		reach, tone = w.T("%s tokens", w.Number(r)), core.ToneInfo
	}
	if model.GetProblem() != "" {
		reach = ""
	}
	var can []string
	if model.GetTools() {
		can = append(can, w.T("calls tools"))
	}
	if model.GetThinks() {
		can = append(can, w.T("reasons before it answers"))
	}
	if model.GetSees() {
		can = append(can, w.T("reads images"))
	}
	trained := ""
	if t := model.GetTrained(); t > 0 {
		trained = w.T("%s tokens", w.Number(t))
	}
	starts := ""
	if model.GetId() == primary {
		starts = w.T("New sessions start on it.")
	}
	return []kit.Fact{
		{Name: w.T("Problem"), Value: model.GetProblem(), Tone: core.ToneError},
		{Name: w.T("ID"), Value: model.GetId(), Code: true},
		{Name: w.T("Default"), Value: starts, Tone: core.ToneGood},
		{Name: w.T("Context here"), Value: reach, Tone: tone},
		{Name: w.T("Trained for"), Value: trained},
		{Name: w.T("Can"), Value: w.List(can...)},
		{Name: w.T("Architecture"), Value: model.GetArchitecture()},
		{Name: w.T("Quantization"), Value: model.GetQuant()},
		{Name: w.T("Size"), Value: llamacppSize(w, model.GetSize())},
		{Name: w.T("From"), Value: model.GetEntry(), Code: true},
		{Name: w.T("File"), Value: kit.Tilde(model.GetPath()), Code: true},
	}
}
