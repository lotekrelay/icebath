package localmodels

import (
	"context"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// enginesProps are the props of enginesTab.
type enginesProps struct {
	overview *llamacppv1.OverviewResponse
	again    kit.Action
	pick     pick
}

// enginesTab lists the engines that can run models on the server's computer, best first.
var enginesTab = component.New(func(c *state.Ctx, props enginesProps) element.Node {
	env := kit.Use(c)
	d, r := desk{env}, props.overview
	selected := useRow(c, props.pick, r.GetLadder(), (*llamacppv1.Rung).GetBackend, (*llamacppv1.Rung).GetBackend)
	automatic := r.GetChoice() == "" || r.GetChoice() == anyEngine
	chosen := kit.T("The server starts on the best engine that works.")
	if !automatic {
		chosen = kit.T("The server starts on %s, the engine chosen in the settings.", engineTitle(r, r.GetChoice()))
	}
	return kit.Body(kit.BodyProps{Plain: true, About: chosen, Actions: []kit.Action{
		{Label: kit.T("Install the engine"), Key: "i", Primary: r.GetEngine() == "", Confirm: installQuestion(), Run: d.install},
		{Label: kit.T("Choose automatically"), Key: "c", Hidden: automatic,
			Run: func(ctx context.Context) error { return d.choose(ctx, nil) }},
		props.again,
	}}, kit.Table(kit.TableProps[*llamacppv1.Rung]{
		Label: kit.T("Engines"), Items: r.GetLadder(), Key: (*llamacppv1.Rung).GetBackend, Selected: selected, NoSort: true,
		Empty: kit.T("No engine can run on the server's computer."),
		Columns: []kit.Column[*llamacppv1.Rung]{
			{Title: kit.T("Engine"), Width: 16, Text: (*llamacppv1.Rung).GetTitle},
			{Title: kit.T("State"), Width: 14, Text: func(e *llamacppv1.Rung) string { return first(rungState(r, e)) },
				Tone: func(e *llamacppv1.Rung) style.Tone { return second(rungState(r, e)) }},
			{Title: kit.T("Build"), Width: 10, Text: (*llamacppv1.Rung).GetInstalled},
			{Title: kit.T("Why"), Width: style.Fr(1), Quiet: true, Text: func(e *llamacppv1.Rung) string {
				return kit.Or(e.GetFailed(), e.GetWhy(), e.GetAbout())
			}},
		},
		OnOpen: func(e *llamacppv1.Rung) { env.Show(e.GetTitle(), kit.Facts(rungFacts(r, e)...)) },
		Actions: func(e *llamacppv1.Rung) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Choose this engine"), Key: "e", Disabled: e.GetOut() && e.GetFailed() == "" || r.GetChoice() == e.GetBackend(),
					Run: func(ctx context.Context) error { return d.choose(ctx, e) }},
				{Label: kit.T("Try again"), Key: "y", Hidden: e.GetFailed() == "", Run: func(ctx context.Context) error {
					answer, err := d.models().Retry(ctx, &llamacppv1.RetryRequest{Backend: e.GetBackend()})
					return d.said(e.GetTitle(), answer, err)
				}},
				{Label: kit.T("Open the program"), Key: "o", Hidden: e.GetPackage() == "", Do: func() { env.Open("programs", e.GetPackage()) }},
			}
		},
	}))
})

// rungFacts lists an engine's details.
func rungFacts(r *llamacppv1.OverviewResponse, e *llamacppv1.Rung) []kit.Fact {
	words, tone := rungState(r, e)
	return []kit.Fact{
		{Label: kit.T("State"), Value: words, Tone: tone},
		{Label: kit.T("Runs models on"), Value: e.GetAbout()},
		{Label: kit.T("Ranking"), Value: e.GetWhy()},
		{Label: kit.T("Why it failed"), Value: e.GetFailed(), Tone: style.Danger},
		{Label: kit.T("Installed build"), Value: e.GetInstalled()},
		{Label: kit.T("Name in the settings"), Value: e.GetBackend()},
		{Label: kit.T("Program"), Value: e.GetPackage()},
	}
}

// installQuestion returns the confirmation question for installing an engine.
func installQuestion() string {
	return kit.T("Download and install the best engine for the server's computer, or the engine you chose? If the server runs on a different engine, it restarts " +
		"and its models are unloaded.")
}

// install installs the chosen engine, or the best engine for the server's computer if the user has not chosen.
func (d desk) install(ctx context.Context) error {
	return d.started(d.models().Install(ctx, &llamacppv1.InstallRequest{RequestId: requestID()}))
}

// choose sets the server's engine for every profile. Nil means the best engine that works.
func (d desk) choose(ctx context.Context, e *llamacppv1.Rung) error {
	value, said := anyEngine, kit.T("The server starts on the best engine that works.")
	if e != nil {
		value, said = e.GetBackend(), kit.T("The server starts on %s.", e.GetTitle())
		if e.GetInstalled() == "" {
			said = sentences(said, kit.T("It is not installed yet, so install it next."))
		}
	}
	answer, err := d.config().Set(ctx, &configv1.SetRequest{Key: engineKey, Value: value})
	if err == nil {
		d.env.Notify(good, kit.T("Engine chosen"), sentences(said, answer.GetNote()))
	}
	return err
}
