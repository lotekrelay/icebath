package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// providersDo is how the parts of the providers view change providers and their models: the hooks each part uses, bound to the
// profile the view works on.
type providersDo struct {
	// app is the window, w its language and nav the way around it
	app *core.App
	w   *lang.Language
	nav kit.Nav
	// run does a change in the background, and s is what the view shares between its parts
	run kit.Run
	s   providersShared
}

// providersModel is one of the models the view lists for a provider.
type providersModel struct {
	// id is the model's ID, and detail what the provider lists about it, or nil when the provider does not list the model
	id     string
	detail *providerv1.Model
	// listed says the provider lists the model, which a model only the settings name is not
	listed bool
}

// providersFetchModels reads the models the provider named name offers: the server's cached models, and the provider's own list when
// the server has no cached models yet. refresh asks the provider for its list in any case.
func providersFetchModels(ctx context.Context, conn core.Conn, profile, name string, refresh bool) (*providerv1.ModelsResponse, error) {
	service := providerv1connect.NewProviderServiceClient(conn)
	if refresh {
		return service.Models(ctx, &providerv1.ModelsRequest{Profile: profile, Provider: name, Refresh: true})
	}
	answer, err := service.Models(ctx, &providerv1.ModelsRequest{Profile: profile, Provider: name, Cached: true})
	if err == nil && (answer.GetFallback() || len(answer.GetModels()) == 0) {
		return service.Models(ctx, &providerv1.ModelsRequest{Profile: profile, Provider: name})
	}
	return answer, err
}

// providersDetails returns what answer lists about each model, by the model's ID.
func providersDetails(answer *providerv1.ModelsResponse) map[string]*providerv1.Model {
	details := make(map[string]*providerv1.Model, len(answer.GetDetails()))
	for _, detail := range answer.GetDetails() {
		details[detail.GetId()] = detail
	}
	return details
}

// providersModelTitle returns what a model is called: its title from the provider's listing, or its ID when the listing has no title.
func providersModelTitle(id string, detail *providerv1.Model) string {
	return kit.OneLine(cmp.Or(detail.GetTitle(), id))
}

// providersModelOption returns the choice of one model in a picker.
func providersModelOption(w *lang.Language, id string, detail *providerv1.Model, group string) kit.Option {
	badge := ""
	switch {
	case detail.GetDeprecated():
		badge = w.T("retiring")
	case detail.GetContext() > 0:
		badge = w.T("%s context", kit.Short(detail.GetContext()))
	}
	return kit.Option{Value: id, Title: providersModelTitle(id, detail), About: kit.OneLine(cmp.Or(detail.GetDescription(), detail.GetNote(),
		detail.GetAbilities())), Badge: badge, Group: group}
}

// providersOffers reports whether the provider offers the model id in the model picker.
func providersOffers(provider *providerv1.Provider, id string) bool {
	switch {
	case provider.GetHidden():
		return false
	case len(provider.GetModels()) == 0:
		return true
	}
	return slices.Contains(provider.GetModels(), id)
}

// providersNamed returns the provider named name of listed, nil when the profile has none of that name.
func providersNamed(listed *providerv1.ListResponse, name string) *providerv1.Provider {
	for _, provider := range listed.GetProviders() {
		if provider.GetName() == name {
			return provider
		}
	}
	return nil
}

// providersLabel returns what the user calls a provider.
func providersLabel(provider *providerv1.Provider) string {
	return kit.OneLine(cmp.Or(provider.GetDisplayName(), provider.GetName()))
}

// providersPickProps describe a picker for one of a provider's models.
type providersPickProps struct {
	// profile is the profile the provider belongs to, and provider its name
	profile, provider string
	// title says why the user picks a model, and current is the model picked so far
	title, current string
	// first are choices that come before the provider's models, such as the best replacements for a retired model
	first []kit.Option
	// submit takes the model picked, and close closes the picker
	submit func(ctx context.Context, model string) error
	close  func()
}

// providersModelPick lets the user pick one of a provider's models: one it lists, one of the choices that come first, or one typed in
// by its ID.
var providersModelPick = m.Component(func(c *m.Ctx, p providersPickProps) m.Node {
	w := kit.UseWords(c)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.ModelsResponse, error) {
		return providersFetchModels(ctx, conn, p.profile, p.provider, false)
	}, nil, p.profile, p.provider)
	options := append([]kit.Option(nil), p.first...)
	details := providersDetails(read.Value)
	group := ""
	if len(p.first) > 0 {
		group = w.T("The provider's models")
	}
	for _, id := range read.Value.GetModels() {
		if slices.ContainsFunc(p.first, func(option kit.Option) bool { return option.Value == id }) {
			continue
		}
		options = append(options, providersModelOption(w, id, details[id], group))
	}
	return kit.Pick(kit.PickProps{Title: p.title, Options: options, Current: p.current, Loading: !read.Ready && read.Problem == "",
		Problem: read.Problem, Custom: true, Submit: p.submit, Close: p.close})
})

// providersGuarded asks the model guards about the pick request names and makes it with pick: at once when they warn of nothing, and
// once the user answered their warnings otherwise. A pick they never allow is refused with their words.
func providersGuarded(ctx context.Context, app *core.App, nav kit.Nav, w *lang.Language, request *providerv1.GuardRequest,
	pick func(ctx context.Context, token string) error) error {
	answer, err := providersCall(app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.GuardResponse, error) {
		return service.Guard(ctx, request)
	})
	switch {
	case err != nil:
		return err
	case answer.GetNever():
		return errors.New(cmp.Or(answer.GetText(), answer.GetTitle(), w.T("The model guards do not allow %s.", request.GetModel())))
	case len(answer.GetWarnings()) == 0:
		return pick(ctx, answer.GetToken())
	}
	nav.Ask(func(close func()) m.Node {
		return providersGuard(providersGuardProps{request: request, answer: answer, pick: pick, close: close})
	})
	return nil
}

// providersGuardProps describe the dialog that answers the model guards' warnings.
type providersGuardProps struct {
	// request is what the guards were asked, and answer what they said
	request *providerv1.GuardRequest
	answer  *providerv1.GuardResponse
	// pick makes the pick with the token the guards gave, and close closes the dialog
	pick  func(ctx context.Context, token string) error
	close func()
}

// providersGuard shows what the model guards warn of for a model, and offers the answers they allow: use the model once, use it and
// stop asking, or pick another.
var providersGuard = m.Component(func(c *m.Ctx, p providersGuardProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	life := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return cancel
	}, m.OnMount)
	take := func(choice providerv1.GuardAnswer) {
		if busy {
			return
		}
		if choice == providerv1.GuardAnswer_GUARD_ANSWER_OTHER {
			p.close()
			return
		}
		setBusy(true)
		setProblem("")
		ctx := life.Current
		if ctx == nil {
			ctx = app.Context()
		}
		go func() {
			if choice == providerv1.GuardAnswer_GUARD_ANSWER_ALWAYS {
				conn, err := app.Conn()
				var allowed *providerv1.AllowResponse
				if err == nil {
					allowed, err = providerv1connect.NewProviderServiceClient(conn).Allow(ctx, &providerv1.AllowRequest{
						Profile: p.request.GetProfile(), Provider: p.request.GetProvider(), Model: p.request.GetModel()})
				}
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					setBusy(false)
					setProblem(app.Say(err))
					return
				}
				providersTell(app, allowed.GetSaid())
			}
			err := p.pick(ctx, p.answer.GetToken())
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.close()
		}()
	}
	answers := p.answer.GetAnswers()
	if len(answers) == 0 {
		answers = []providerv1.GuardAnswer{providerv1.GuardAnswer_GUARD_ANSWER_ONCE, providerv1.GuardAnswer_GUARD_ANSWER_OTHER}
	}
	setting := p.request.GetSetting() != ""
	buttons := make([]m.Node, 0, len(answers))
	for n, choice := range answers {
		label := ""
		switch choice {
		case providerv1.GuardAnswer_GUARD_ANSWER_ONCE:
			label = w.T("Use it this time")
		case providerv1.GuardAnswer_GUARD_ANSWER_ALWAYS:
			label = w.T("Use it and stop asking")
			if setting {
				label = w.T("Allow it")
			}
		case providerv1.GuardAnswer_GUARD_ANSWER_OTHER:
			label = w.T("Pick another")
		default:
			continue
		}
		variant, role := m.ButtonFlat, m.RoleDefault
		if choice != providerv1.GuardAnswer_GUARD_ANSWER_OTHER && n == 0 {
			variant, role = m.ButtonSolid, m.RoleWarning
		}
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "guard-" + strconv.Itoa(n), Label: label, Variant: variant, Role: role,
			Compact: true, AutoFocus: n == 0, Loading: busy && choice != providerv1.GuardAnswer_GUARD_ANSWER_OTHER,
			OnClick: func() { take(choice) }}).Key("guard-"+strconv.Itoa(n)))
	}
	rows := make([]m.Node, 0, len(p.answer.GetWarnings())+3)
	if text := p.answer.GetText(); text != "" {
		rows = append(rows, m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord)))
	}
	for n, warning := range p.answer.GetWarnings() {
		if warning.GetText() == p.answer.GetText() {
			continue
		}
		rows = append(rows, m.Col(m.Props{Key: "warning-" + strconv.Itoa(n), Style: m.NewStyle().WPct(100)},
			providersNodes(
				m.Text(kit.OneLine(warning.GetTitle()), kit.Line().Bold().FGColor(th.Warning)),
				kit.Quiet(th, warning.GetText()),
			)...))
	}
	if problem != "" {
		rows = append(rows, m.Text(kit.Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: cmp.Or(kit.OneLine(p.answer.GetTitle()), w.T("Check %s", p.request.GetModel())), Width: kit.DialogWidth(win.W, 68),
		Role: m.RoleWarning, OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// setPrimary makes every session start on model from the provider named name, after the model guards allow it.
func (d providersDo) setPrimary(ctx context.Context, name, model string) error {
	request := &providerv1.GuardRequest{Profile: d.s.profile, Provider: name, Model: model, Setting: providersPrimarySetting}
	return providersGuarded(ctx, d.app, d.nav, d.w, request, func(_ context.Context, token string) error {
		answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetPrimaryResponse, error) {
			return service.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Profile: d.s.profile, Provider: name, Model: model, Token: token})
		})
		if err == nil {
			providersTell(d.app, answer.GetSaid())
			d.s.reload()
		}
		return err
	})
}

// primary makes every session start on model from the provider named name, in the background.
func (d providersDo) primary(name, model string) {
	d.run.Do(d.w.T("Primary model"), func(ctx context.Context, _ core.Conn) error { return d.setPrimary(ctx, name, model) })
}

// pickPrimary lets the user pick the model of provider every session starts on.
func (d providersDo) pickPrimary(provider *providerv1.Provider) {
	name := provider.GetName()
	current := ""
	if d.s.listed.Value.GetPrimaryProvider() == name {
		current = d.s.listed.Value.GetPrimaryModel()
	}
	d.nav.Ask(func(close func()) m.Node {
		return providersModelPick(providersPickProps{profile: d.s.profile, provider: name, current: current, close: close,
			title:  d.w.T("Start new sessions on a model from %s", providersLabel(provider)),
			submit: func(ctx context.Context, model string) error { return d.setPrimary(ctx, name, model) }})
	})
}

// setHere moves the session the window shows to model from the provider named name, after the model guards allow it. When the window
// has no session open, it moves the sessions the profile starts instead.
func (d providersDo) setHere(ctx context.Context, name, model string) error {
	request := &providerv1.GuardRequest{Profile: d.s.profile, Provider: name, Model: model}
	if shown := d.app.Shown.Get(); shown.T != nil {
		state := shown.T.State()
		request.Held, request.From = state.GetContextUsed(), state.GetModel()
	}
	return providersGuarded(ctx, d.app, d.nav, d.w, request, func(ctx context.Context, token string) error {
		said, err := d.app.SetModel(ctx, name, model, token)
		if err == nil && said != "" {
			d.app.Notify(core.Note{Tone: core.ToneGood, Title: d.w.T("Model"), Text: said, Key: "model"})
		}
		return err
	})
}

// here moves the session the window shows to model from the provider named name, in the background.
func (d providersDo) here(name, model string) {
	d.run.Do(d.w.T("Model"), func(ctx context.Context, _ core.Conn) error { return d.setHere(ctx, name, model) })
}

// setDefault makes model the default model of provider, and clears its default for providersNoModel.
func (d providersDo) setDefault(provider *providerv1.Provider, model string) error {
	if model == providersNoModel {
		model = ""
	}
	_, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetDefaultModelResponse, error) {
		return service.SetDefaultModel(ctx, &providerv1.SetDefaultModelRequest{Profile: d.s.profile, Provider: provider.GetName(), Model: model})
	})
	if err != nil {
		return err
	}
	if model == "" {
		providersTell(d.app, d.w.T("%s now starts on the model its kind names.", providersLabel(provider)))
	} else {
		providersTell(d.app, d.w.T("The default model for %s is %s.", providersLabel(provider), model))
	}
	d.s.reload()
	return nil
}

// pickDefault lets the user pick the default model of provider, or clear it.
func (d providersDo) pickDefault(provider *providerv1.Provider) {
	d.nav.Ask(func(close func()) m.Node {
		return providersModelPick(providersPickProps{profile: d.s.profile, provider: provider.GetName(), current: provider.GetDefaultModel(),
			title: d.w.T("Default model for %s", providersLabel(provider)), close: close,
			first: []kit.Option{{Value: providersNoModel, Title: d.w.T("No default model"),
				About: d.w.T("The provider starts on the model its kind names")}},
			submit: func(_ context.Context, model string) error { return d.setDefault(provider, model) }})
	})
}

// offer shows the model id of provider in the model picker, or leaves it out, without changing whether the other models are offered.
func (d providersDo) offer(provider *providerv1.Provider, id string, on bool, all []string) {
	request := &providerv1.SetModelsRequest{Profile: d.s.profile, Provider: provider.GetName()}
	switch {
	case on && provider.GetHidden():
		request.Models = []string{id}
	case on:
		request.Add = []string{id}
	case provider.GetHidden():
		return
	case len(provider.GetModels()) == 0:
		request.Models = slices.DeleteFunc(slices.Clone(all), func(model string) bool { return model == id })
		if len(request.Models) == 0 {
			d.run.Do(d.w.T("Models"), func(ctx context.Context, conn core.Conn) error {
				answer, err := providerv1connect.NewProviderServiceClient(conn).SetOffered(ctx,
					&providerv1.SetOfferedRequest{Profile: d.s.profile, Provider: provider.GetName()})
				if err == nil {
					providersTell(d.app, answer.GetSaid())
				}
				return err
			}, d.s.reload)
			return
		}
	default:
		request.Remove = []string{id}
	}
	d.run.Do(d.w.T("Models"), func(ctx context.Context, conn core.Conn) error {
		_, err := providerv1connect.NewProviderServiceClient(conn).SetModels(ctx, request)
		return err
	}, d.s.reload)
}

// chooseOffered lets the user mark the models of provider the model picker offers, out of all, and saves them: every model offers
// them all, and none hides the provider from the picker.
func (d providersDo) chooseOffered(provider *providerv1.Provider, all []providersModel) {
	options := make([]kit.Option, 0, len(all))
	ids := make([]string, 0, len(all))
	var chosen []string
	for _, model := range all {
		option := providersModelOption(d.w, model.id, model.detail, "")
		if !model.listed {
			option.Badge = d.w.T("not listed")
		}
		options = append(options, option)
		ids = append(ids, model.id)
		if providersOffers(provider, model.id) {
			chosen = append(chosen, model.id)
		}
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{
			Title: d.w.T("Models from %s in the model picker", providersLabel(provider)), Options: options, Chosen: chosen,
			About:  d.w.T("Mark the models the model picker offers. Mark them all to offer every model the provider lists."),
			Action: d.w.T("Save"), Close: close,
			Submit: func(_ context.Context, values []string) error {
				picked := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(values, id) })
				if len(picked) == 0 {
					answer, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetOfferedResponse, error) {
						return service.SetOffered(ctx, &providerv1.SetOfferedRequest{Profile: d.s.profile, Provider: provider.GetName()})
					})
					if err == nil {
						providersTell(d.app, answer.GetSaid())
						d.s.reload()
					}
					return err
				}
				request := &providerv1.SetModelsRequest{Profile: d.s.profile, Provider: provider.GetName()}
				if len(picked) < len(ids) {
					request.Models = picked
				}
				_, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetModelsResponse, error) {
					return service.SetModels(ctx, request)
				})
				if err == nil {
					d.s.reload()
				}
				return err
			},
		})
	})
}

// timeouts asks how long a request to model of provider may take and how long its reply may stay silent, and saves both. Clearing
// both gives the model the provider's timeouts again.
func (d providersDo) timeouts(provider *providerv1.Provider, model string) {
	held := provider.GetModelTimeouts()[model]
	d.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: d.w.T("Timeouts for %s", model), Action: d.w.T("Save"), Close: close,
			About: d.w.T("How long a request to the model may take, and how long its reply may stay silent, in seconds. Clear both to use the timeouts set for %s.",
				providersLabel(provider)),
			Fields: []kit.Field{
				{Key: "request", Label: d.w.T("Request seconds"), Hint: d.w.T("The provider's timeout"), Value: providersNumber(held.GetTimeoutSeconds())},
				{Key: "silence", Label: d.w.T("Silence seconds"), Hint: d.w.T("The provider's timeout"),
					Value: providersNumber(held.GetStaleTimeoutSeconds())},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				request, err := providersSecondsOf(d.w, values["request"])
				if err != nil {
					return err
				}
				silence, err := providersSecondsOf(d.w, values["silence"])
				if err != nil {
					return err
				}
				if request == 0 && silence == 0 {
					if held == nil {
						return nil
					}
					_, err = providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RemoveModelTimeoutsResponse, error) {
						return service.RemoveModelTimeouts(ctx, &providerv1.RemoveModelTimeoutsRequest{Profile: d.s.profile,
							Provider: provider.GetName(), Model: model})
					})
				} else {
					_, err = providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetModelTimeoutsResponse, error) {
						return service.SetModelTimeouts(ctx, &providerv1.SetModelTimeoutsRequest{Profile: d.s.profile, Provider: provider.GetName(),
							Model: model, Timeout: &providerv1.ModelTimeout{TimeoutSeconds: request, StaleTimeoutSeconds: silence}})
					})
				}
				if err == nil {
					d.s.reload()
				}
				return err
			},
		})
	})
}

// providersSecondsOf reads a number of seconds the user typed, zero when the text is empty, or says why it is not one.
func providersSecondsOf(w *lang.Language, text string) (float64, error) {
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "s"))
	if text == "" {
		return 0, nil
	}
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return 0, errors.New(w.T("%s is not a number of seconds above zero.", text))
	}
	return seconds, nil
}

// providersModelList shows one provider's models with everything known about each, and lets the user use a model, make it the model
// every session starts on or the provider's default, offer it in the model picker or leave it out, and set its timeouts and overrides.
var providersModelList = m.Component(func(c *m.Ctx, s providersShared) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	fresh, setFresh := m.UseState(c, 0)
	name := s.modeled
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.ModelsResponse, error) {
		return providersFetchModels(ctx, conn, s.profile, name, fresh > 0)
	}, nil, s.profile, name, fresh)
	d := providersDo{app: app, w: w, nav: nav, run: run, s: s}
	provider := providersNamed(s.listed.Value, name)
	if provider == nil {
		provider = &providerv1.Provider{Name: name, DisplayName: name}
	}
	label := providersLabel(provider)
	primary := s.listed.Value.GetPrimaryProvider() == name

	details := providersDetails(read.Value)
	items := make([]providersModel, 0, len(read.Value.GetModels())+4)
	seen := map[string]bool{}
	for _, id := range read.Value.GetModels() {
		if !seen[id] {
			seen[id] = true
			items = append(items, providersModel{id: id, detail: details[id], listed: true})
		}
	}
	// Models only the settings name are listed too, so their overrides, timeouts and choices can be changed.
	named := []string{provider.GetDefaultModel()}
	named = append(named, provider.GetModels()...)
	for _, limit := range s.limits.Value.GetLimits() {
		if limit.GetProvider() == name {
			named = append(named, limit.GetModel())
		}
	}
	named = append(named, slices.Sorted(maps.Keys(provider.GetModelTimeouts()))...)
	if primary {
		named = append(named, s.listed.Value.GetPrimaryModel())
	}
	if read.Ready {
		for _, id := range named {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				items = append(items, providersModel{id: id})
			}
		}
	}
	ids := make([]string, 0, len(items))
	picked := 0
	for _, item := range items {
		ids = append(ids, item.id)
		if providersOffers(provider, item.id) {
			picked++
		}
	}
	limitOf := func(id string) *providerv1.Limit {
		for _, limit := range s.limits.Value.GetLimits() {
			if limit.GetProvider() == name && limit.GetModel() == id {
				return limit
			}
		}
		return nil
	}

	note := w.N(len(items), "%d model", "%d models", len(items))
	switch {
	case provider.GetHidden():
		note = w.T("%s, none in the model picker", note)
	case len(provider.GetModels()) > 0:
		note = w.T("%s, %d in the model picker", note, picked)
	}
	if s.page.Note != "" {
		note = s.page.Note + "  " + note
	}
	page := kit.PageProps{
		Title: w.T("%s models", label), Note: note, Busy: run.Busy || (read.Loading && read.Ready), Close: func() { s.models("") },
		Actions: []kit.Action{
			{Key: "e", Title: w.T("choose for the picker"), Run: func() { d.chooseOffered(provider, items) },
				Off: off(len(items) == 0, w.T("The provider does not list any models."))},
			{Key: "R", Title: w.T("refresh"), Run: func() { setFresh(fresh + 1) }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(provider.GetSection()) }, Off: off(provider.GetSection() == "",
				w.T("The provider has no settings."))},
		},
	}
	unlisted := read.Value.GetUnlisted()
	about := cmp.Or(unlisted, w.T("This provider does not list any models yet. Refresh once it is connected."))
	return kit.Browse(kit.BrowseProps[providersModel]{
		Page: page, ID: "models", Items: items, Wide: true,
		Choose: cmp.Or(s.choice.models, provider.GetDefaultModel()),
		Chosen: func(item providersModel) { s.chosen("", item.id) },
		Empty:  kit.EmptyProps{Loading: !read.Ready && read.Problem == "", Problem: read.Problem, Title: w.T("No models"), About: about},
		Row: func(item providersModel) kit.Row {
			offers := providersOffers(provider, item.id)
			row := kit.Row{Key: item.id, Title: providersModelTitle(item.id, item.detail), Tone: core.ToneGood, Dim: !offers,
				Note: kit.OneLine(cmp.Or(item.detail.GetNote(), item.detail.GetAbilities())),
				Find: item.id + " " + item.detail.GetCanonical() + " " + item.detail.GetDescription()}
			limited := providersTime(item.detail.GetLimitedUntil()).After(time.Now())
			switch {
			case !item.listed || limited || item.detail.GetDeprecated():
				row.Tone = core.ToneWarn
			case !offers:
				row.Tone = core.ToneInfo
			}
			switch {
			case primary && item.id == s.listed.Value.GetPrimaryModel():
				row.Badge = w.T("primary")
			case item.id == provider.GetDefaultModel():
				row.Badge = w.T("default")
			case !item.listed:
				row.Badge = w.T("not listed")
			case !offers:
				row.Badge = w.T("left out")
			case item.detail.GetDeprecated():
				row.Badge = w.T("retiring")
			}
			return row
		},
		Detail: func(item providersModel) m.Node {
			return providersModelDetail(th, w, provider, item, limitOf(item.id), s.limits.Value.GetFields(),
				primary && item.id == s.listed.Value.GetPrimaryModel())
		},
		Actions: func(item providersModel) []kit.Action {
			id := item.id
			offers := providersOffers(provider, id)
			isDefault := id == provider.GetDefaultModel()
			isPrimary := primary && id == s.listed.Value.GetPrimaryModel()
			limit := limitOf(id)
			_, timed := provider.GetModelTimeouts()[id]
			acts := []kit.Action{
				{Key: "enter", Title: w.T("use here"), Main: true, Run: func() { d.here(name, id) },
					Off: off(!s.own, w.T("This window works in another profile, so its session cannot use the model."))},
				{Key: "p", Title: w.T("make primary"), Run: func() { d.primary(name, id) },
					Off: off(isPrimary, w.T("New sessions start on this model already."))},
			}
			if isDefault {
				acts = append(acts, kit.Action{Key: "m", Title: w.T("clear default"), Run: func() {
					run.Do(w.T("Models"), func(context.Context, core.Conn) error { return d.setDefault(provider, providersNoModel) })
				}})
			} else {
				acts = append(acts, kit.Action{Key: "m", Title: w.T("make default"), Run: func() {
					run.Do(w.T("Models"), func(context.Context, core.Conn) error { return d.setDefault(provider, id) })
				}})
			}
			if offers {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("leave out"), Run: func() { d.offer(provider, id, false, ids) }})
			} else {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("offer"), Run: func() { d.offer(provider, id, true, ids) }})
			}
			acts = append(acts,
				kit.Action{Key: "l", Title: w.T("limits"), Quiet: true, Run: func() { d.limits(provider, id) }, Off: d.limitsOff()},
				kit.Action{Title: w.T("timeouts"), Quiet: true, Run: func() { d.timeouts(provider, id) }},
			)
			if limit != nil || timed {
				acts = append(acts, kit.Action{Key: "d", Title: w.T("clear overrides"), Danger: true, Quiet: true,
					Run: func() { d.clearOverrides(provider, id, limit != nil, timed) }})
			}
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy ID"), Quiet: true, Run: func() { providersCopied(app, clip, w, id, id) }})
			return acts
		},
	})
})

// providersModelDetail draws what is known about one model of provider: its limits, prices and abilities, its timeouts and the
// overrides the profile keeps for it.
func providersModelDetail(th m.Theme, w *lang.Language, provider *providerv1.Provider, item providersModel, limit *providerv1.Limit,
	fields []*providerv1.LimitField, primary bool) m.Node {
	detail := item.detail
	reasoning := ""
	switch {
	case detail.GetMandatoryReasoning():
		reasoning = w.T("Always on")
	case providersHas(detail, "reasoning") && detail.GetReasoning():
		reasoning = w.T("On or off")
	case providersHas(detail, "reasoning"):
		reasoning = w.T("None")
	}
	price := func(text string) string {
		if strings.TrimSpace(text) == "" {
			return ""
		}
		return w.T("$%s per million tokens", text)
	}
	tokens := func(count int64) string {
		if count <= 0 {
			return ""
		}
		return w.T("%s tokens", w.Number(count))
	}
	facts := []kit.Fact{
		{Name: w.T("ID"), Value: item.id, Code: true},
		{Name: w.T("Canonical ID"), Value: detail.GetCanonical(), Code: true},
		{Name: w.As("remark", "Note"), Value: detail.GetNote()},
		{Name: w.T("Context"), Value: tokens(detail.GetContext())},
		{Name: w.T("Longest reply"), Value: tokens(detail.GetMaxOutput())},
		{Name: w.T("Input"), Value: price(detail.GetInputPrice())},
		{Name: w.T("Output"), Value: price(detail.GetOutputPrice())},
		{Name: w.T("Cached input"), Value: price(detail.GetCacheReadPrice())},
		{Name: w.T("Abilities"), Value: detail.GetAbilities()},
		{Name: w.T("Reasoning"), Value: reasoning},
		{Name: w.T("Efforts"), Value: strings.Join(detail.GetEfforts(), ", ")},
		{Name: w.T("Speeds"), Value: strings.Join(detail.GetSpeeds(), ", ")},
	}
	if primary {
		facts = append(facts, kit.Fact{Name: w.T("New sessions"), Value: w.T("Start on this model"), Tone: core.ToneGood})
	}
	if item.id == provider.GetDefaultModel() {
		facts = append(facts, kit.Fact{Name: w.T("Default"), Value: w.T("The model %s starts on", providersLabel(provider))})
	}
	if !providersOffers(provider, item.id) {
		facts = append(facts, kit.Fact{Name: w.T("Model picker"), Value: w.T("Left out")})
	}
	if limited := providersTime(detail.GetLimitedUntil()); limited.After(time.Now()) {
		facts = append(facts, kit.Fact{Name: w.T("Limited until"), Value: providersAt(w, limited), Tone: core.ToneWarn})
	}
	if detail.GetTrains() {
		facts = append(facts, kit.Fact{Name: w.T("Training"), Value: w.T("The provider says the vendor may train on what you send."),
			Tone: core.ToneWarn})
	}
	if detail.GetDeprecated() {
		facts = append(facts, kit.Fact{Name: w.T("Retiring"), Value: w.T("The provider marks the model as retiring."), Tone: core.ToneWarn})
	}
	if !item.listed {
		facts = append(facts, kit.Fact{Name: w.T("Listed"), Value: w.T("The provider does not list this model, but a setting uses it."),
			Tone: core.ToneWarn})
	}
	// The detail's sheets share one name column, so their values start in one column.
	var timed, overridden []kit.Fact
	if held, ok := provider.GetModelTimeouts()[item.id]; ok {
		timed = []kit.Fact{
			{Name: w.T("Request"), Value: providersSeconds(held.GetTimeoutSeconds())},
			{Name: w.As("timeout", "Silence"), Value: providersSeconds(held.GetStaleTimeoutSeconds())},
		}
	}
	if limit != nil {
		overridden = providersLimitFacts(w, fields, limit)
	}
	width := kit.FactsWidth(facts, timed, overridden)
	var timeouts, overrides m.Node
	if len(timed) > 0 {
		timeouts = kit.Part(th, w.T("Timeouts"), kit.FactsWide(timed, width))
	}
	if len(overridden) > 0 {
		overrides = kit.Part(th, w.T("Overrides"), kit.FactsWide(overridden, width))
	}
	return providersColumn(
		kit.Heading(th, providersModelTitle(item.id, detail), detail.GetDescription()),
		kit.FactsWide(facts, width),
		timeouts,
		overrides,
	)
}
