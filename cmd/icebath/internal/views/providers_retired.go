package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
)

// providersRetiredKey returns a retired model's row key: the setting key that names it, joined with the model.
func providersRetiredKey(retired *providerv1.RetiredModel) string {
	return retired.GetKey() + "\x00" + retired.GetModel()
}

// providersRetired lists the models named in the profile's settings that their providers no longer offer or mark as retiring, with the
// best replacement for each, and moves a setting to another model from the same provider.
var providersRetired = m.Component(func(c *m.Ctx, s providersShared) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	models := s.retired.Value.GetModels()

	check := func() {
		run.Do(w.T("Retired models"), func(ctx context.Context, conn core.Conn) error {
			_, err := providerv1connect.NewProviderServiceClient(conn).Retired(ctx, &providerv1.RetiredRequest{Profile: s.profile, Refresh: true})
			return err
		}, s.retired.Reload)
	}
	replace := func(retired *providerv1.RetiredModel) {
		suggested := w.T("Suggested")
		if retired.GetNamed() {
			suggested = w.T("Named by the provider")
		}
		first := make([]kit.Option, 0, len(retired.GetSuggestions()))
		for _, model := range retired.GetSuggestions() {
			first = append(first, kit.Option{Value: model, Title: model, Group: suggested})
		}
		nav.Ask(func(close func()) m.Node {
			return providersModelPick(providersPickProps{profile: s.profile, provider: retired.GetProvider(), first: first, close: close,
				title: w.T("Replace %s in %s", retired.GetModel(), kit.OneLine(retired.GetWhere())),
				submit: func(_ context.Context, model string) error {
					answer, err := providersCall(app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.MoveRetiredResponse, error) {
						return service.MoveRetired(ctx, &providerv1.MoveRetiredRequest{Profile: s.profile, Key: retired.GetKey(), Model: retired.GetModel(),
							To: strings.TrimSpace(model), RequestId: uuid.NewString()})
					})
					if err == nil {
						providersTell(app, answer.GetSaid())
						s.retired.Reload()
					}
					return err
				}})
		})
	}

	page := s.page
	page.Busy = run.Busy || (s.retired.Loading && s.retired.Ready)
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: check}}
	return kit.Browse(kit.BrowseProps[*providerv1.RetiredModel]{
		Page: page, ID: "retired", Items: models, Choose: s.choice.retired,
		Chosen: func(retired *providerv1.RetiredModel) { s.chosen(providersTabRetired, providersRetiredKey(retired)) },
		Empty: kit.EmptyProps{Loading: !s.retired.Ready && s.retired.Problem == "", Problem: s.retired.Problem, Title: w.T("No retired models"),
			About:  w.T("A setting that uses a model its provider no longer offers, or marks as retiring, shows here with suggested replacements."),
			Action: &kit.Action{Title: w.T("Check providers"), Run: check}},
		Row: func(retired *providerv1.RetiredModel) kit.Row {
			row := kit.Row{Key: providersRetiredKey(retired), Title: kit.OneLine(retired.GetModel()), Note: kit.OneLine(retired.GetWhere()),
				Group: kit.OneLine(cmp.Or(retired.GetProviderTitle(), retired.GetProvider())), Tone: core.ToneWarn, Badge: w.T("retiring"),
				Find: retired.GetKey() + " " + retired.GetProvider()}
			if retired.GetGone() {
				row.Tone, row.Badge = core.ToneError, w.T("gone")
			}
			return row
		},
		Detail: func(retired *providerv1.RetiredModel) m.Node {
			state, tone := w.T("The provider marks it as retiring."), core.ToneWarn
			if retired.GetGone() {
				state, tone = w.T("The provider no longer offers it, so requests to it fail."), core.ToneError
			}
			best := strings.Join(retired.GetSuggestions(), ", ")
			if retired.GetNamed() && len(retired.GetSuggestions()) == 1 {
				best = w.T("%s, named by the provider", best)
			}
			return providersColumn(
				kit.Heading(th, kit.OneLine(retired.GetModel()), retired.GetText()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: state, Tone: tone},
					{Name: w.T("Provider"), Value: cmp.Or(retired.GetProviderTitle(), retired.GetProvider())},
					{Name: w.T("Setting"), Value: retired.GetWhere()},
					{Name: w.As("identifier", "Key"), Value: retired.GetKey(), Code: true},
					{Name: w.T("Use instead"), Value: best},
				}),
			)
		},
		Actions: func(retired *providerv1.RetiredModel) []kit.Action {
			return []kit.Action{
				{Key: "enter", Title: w.T("replace"), Main: true, Run: func() { replace(retired) }},
				{Key: "s", Title: w.T("open the setting"), Run: func() { nav.Setting(retired.GetKey()) }},
				{Key: "m", Title: w.T("show the provider's models"), Run: func() { s.models(retired.GetProvider()) },
					Off: off(providersNamed(s.listed.Value, retired.GetProvider()) == nil, w.T("The profile has no such provider any more."))},
				{Key: "c", Title: w.T("copy model"), Quiet: true, Run: func() { providersCopied(app, clip, w, retired.GetModel(), retired.GetModel()) }},
			}
		},
	})
})
