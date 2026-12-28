package providers

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// models shows a provider's models in a table. The search runs on the server, because a gateway can have thousands of models.
var models = component.New(func(c *state.Ctx, props oneProps) element.Node {
	d, p := props.desk, props.provider
	words, setWords := state.UseState(c, "")
	asked := state.UseDebounce(c, words, 250*time.Millisecond)
	fresh, setFresh := state.UseState(c, 0)
	listed := read(c, d, func(ctx context.Context) (*providerv1.ModelsResponse, error) {
		return d.api().Models(ctx, &providerv1.ModelsRequest{Provider: p.GetName(), Profile: d.profile, Query: asked})
	}, p.GetName(), asked)
	chosen := offeredModels(p)

	var notes []string
	r := listed.Value
	if r.GetFallback() {
		notes = append(notes, kit.T("The provider did not list any models, so icebath shows the models it knows."))
	}
	if r.GetUnlisted() != "" {
		notes = append(notes, r.GetUnlisted())
	}
	if r.GetAccountLimitedUntil() != nil {
		notes = append(notes, kit.T("Every account is at its limit until %s.", when(r.GetAccountLimitedUntil())))
	}
	var note element.Node
	if len(notes) > 0 {
		note = kit.Banner(style.Warning, strings.Join(notes, " "))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Refresh the list"), Key: "r", Run: func(ctx context.Context) error {
			answer, err := d.api().Models(ctx, &providerv1.ModelsRequest{Provider: p.GetName(), Profile: d.profile, Refresh: true})
			if err == nil {
				setFresh(fresh + 1)
				n := len(answer.GetModels())
				d.done(p.GetDisplayName(), kit.N(n, "The provider lists %d model.", "The provider lists %d models.", n))
			}
			return err
		}},
		{Label: kit.T("Choose the offered models"), Key: "e", Do: func() { d.editOffered(p) }},
		{Label: kit.T("Offer all models"), Key: "x", Hidden: len(chosen) == 0, Run: func(ctx context.Context) error {
			return d.setModels(ctx, &providerv1.SetModelsRequest{Provider: p.GetName()})
		}},
		{Label: kit.T("Let icebath choose the default"), Key: "z", Hidden: p.GetDefaultModel() == "", Run: func(ctx context.Context) error {
			return d.setDefault(ctx, p, "")
		}},
	}},
		component.Input(component.InputProps{TextField: component.TextField{
			Field:       component.Field[string]{Props: component.Props{Label: kit.T("Search"), Style: style.Style{FlexShrink: style.Off}}, Value: state.Bind(words, setWords)},
			Placeholder: kit.T("Search by name, vendor or description"),
		}}),
		note,
		kit.Load(listed, func(r *providerv1.ModelsResponse) element.Node {
			return component.Responsive(component.Props{Key: "models", Style: kit.Fill}, func(size style.Size) element.Node {
				columns := []kit.Column[*providerv1.Model]{
					{Title: kit.T("Model"), Width: style.Fr(3), Text: func(m *providerv1.Model) string { return m.GetId() }},
					{Title: kit.T("Note"), Width: style.Fr(3), Text: func(m *providerv1.Model) string { return strings.Join(modelMarks(props, m), ", ") }},
					{Title: kit.T("Context"), Width: 11, Align: style.End, Text: func(m *providerv1.Model) string { return tokens(m.GetContext()) }},
					{Title: kit.T("In / out"), Width: 18, Align: style.End, Text: price},
				}
				if size.W >= 95 {
					columns = append(columns, kit.Column[*providerv1.Model]{Title: kit.T("Abilities"), Width: style.Fr(2), Quiet: true,
						Text: (*providerv1.Model).GetAbilities})
				}
				return kit.Table(kit.TableProps[*providerv1.Model]{
					Label: kit.T("Models"), Items: details(r), Key: (*providerv1.Model).GetId, Columns: columns,
					Empty: kit.T("No models match."),
					OnOpen: func(m *providerv1.Model) {
						d.env.Push(kit.Or(m.GetTitle(), m.GetId()), modelPage(modelProps{desk: d, provider: p.GetName(), model: m}))
					},
					Actions: func(m *providerv1.Model) []kit.Action { return d.modelActions(props, m, false) },
				})
			})
		}),
	)
})

// details returns the details for each listed model. A model without details has only its ID.
func details(r *providerv1.ModelsResponse) []*providerv1.Model {
	if len(r.GetDetails()) == len(r.GetModels()) {
		return r.GetDetails()
	}
	out := make([]*providerv1.Model, len(r.GetModels()))
	for i, id := range r.GetModels() {
		out[i] = &providerv1.Model{Id: id}
		if at := slices.IndexFunc(r.GetDetails(), func(m *providerv1.Model) bool { return m.GetId() == id }); at >= 0 {
			out[i] = r.GetDetails()[at]
		}
	}
	return out
}

// modelMarks returns short labels for a model, such as "default" or "offered", followed by the provider's note about it.
func modelMarks(props oneProps, m *providerv1.Model) []string {
	var marks []string
	add := func(is bool, mark string) {
		if is {
			marks = append(marks, mark)
		}
	}
	add(props.primary == m.GetId(), kit.T("new sessions"))
	add(props.provider.GetDefaultModel() == m.GetId(), kit.T("default"))
	add(slices.Contains(props.provider.GetModels(), m.GetId()), kit.T("offered"))
	add(m.GetLimitedUntil() != nil, kit.T("at its limit"))
	add(m.GetDeprecated(), kit.T("deprecated"))
	if note := m.GetNote(); note != "" && !slices.Contains(marks, note) {
		marks = append(marks, note)
	}
	return marks
}

// tokens formats a number of tokens. An unknown number is a dash.
func tokens(n int64) string {
	if n == 0 {
		return "-"
	}
	return kit.Number(n)
}

// price formats the input and output prices per million tokens.
func price(m *providerv1.Model) string {
	if m.GetInputPrice() == "" && m.GetOutputPrice() == "" {
		return "-"
	}
	return dollars(m.GetInputPrice()) + " / " + dollars(m.GetOutputPrice())
}

// dollars formats a price. An unknown price is a question mark.
func dollars(amount string) string {
	if amount == "" {
		return "?"
	}
	return "$" + amount
}

// modelActions returns a model's actions. The table shows only the common actions, and the model's page shows all of them.
func (d desk) modelActions(props oneProps, m *providerv1.Model, all bool) []kit.Action {
	p, id := props.provider, m.GetId()
	chosen := offeredModels(p)
	offer, request := kit.T("Offer this model too"), &providerv1.SetModelsRequest{Provider: p.GetName(), Add: []string{id}}
	switch {
	case len(chosen) == 0:
		offer = kit.T("Offer only this model")
	case slices.Contains(chosen, id):
		offer, request = kit.T("Stop offering this model"), &providerv1.SetModelsRequest{Provider: p.GetName(), Remove: []string{id}}
		if len(chosen) == 1 {
			// An empty list offers all models.
			offer = kit.T("Offer all models again")
		}
	}
	return []kit.Action{
		{Label: kit.T("Use for new sessions"), Key: "u", Primary: all, Hidden: props.primary == id, Run: func(ctx context.Context) error {
			return d.setPrimary(ctx, p.GetName(), id)
		}},
		{Label: kit.T("Make default"), Key: "f", Hidden: p.GetDefaultModel() == id, Run: func(ctx context.Context) error {
			return d.setDefault(ctx, p, id)
		}},
		{Label: offer, Key: "o", Run: func(ctx context.Context) error { return d.setModels(ctx, request) }},
		{Label: kit.T("Load"), Key: "l", Hidden: !p.GetLoads(), Do: func() { d.load(p, id) }},
		{Label: kit.T("Unload"), Key: "k", Hidden: !p.GetLoads(), Run: func(ctx context.Context) error {
			answer, err := d.api().Unload(ctx, &providerv1.UnloadRequest{Provider: p.GetName(), Model: id, Profile: d.profile, RequestId: uuid.NewString()})
			if err == nil {
				d.done(id, answer.GetSaid())
			}
			return err
		}},
		{Label: kit.T("Check for warnings"), Key: "w", Hidden: !all, Run: func(ctx context.Context) error { return d.warnings(ctx, p.GetName(), id) }},
		{Label: kit.T("Edit limits"), Key: "m", Hidden: !all, Run: func(ctx context.Context) error { return d.limitOf(ctx, p, id) }},
		{Label: kit.T("Edit timeouts"), Key: "t", Hidden: !all, Do: func() { d.editTimeouts(p, id) }},
	}
}

type modelProps struct {
	desk
	provider string
	model    *providerv1.Model
}

// modelPage is a model's page.
var modelPage = component.New(func(c *state.Ctx, props modelProps) element.Node {
	d, m := props.desk, props.model
	return kit.Load(useProviders(c, d), func(r *providerv1.ListResponse) element.Node {
		p := named(r.GetProviders(), props.provider)
		if p == nil {
			return kit.Empty(kit.T("The provider %s no longer exists.", props.provider))
		}
		one := oneProps{desk: d, provider: p}
		if r.GetPrimaryProvider() == p.GetName() {
			one.primary = r.GetPrimaryModel()
		}
		var trains element.Node
		if m.GetTrains() {
			trains = kit.Banner(style.Warning, kit.T("The vendor may train on your messages and on the model's answers."))
		}
		return kit.Body(kit.BodyProps{Actions: d.modelActions(one, m, true), Group: kit.T("This model")},
			scroll(trains, kit.Facts(modelFacts(one, m)...)))
	})
})

// modelFacts returns the details on a model's page.
func modelFacts(props oneProps, m *providerv1.Model) []kit.Fact {
	reasons := ""
	switch {
	case m.GetMandatoryReasoning():
		reasons = kit.T("Always")
	case m.Reasoning != nil && m.GetReasoning():
		reasons = kit.T("Yes")
	case m.Reasoning != nil:
		reasons = kit.T("No")
	}
	limit := ""
	if t := props.provider.GetModelTimeouts()[m.GetId()]; t != nil {
		limit = kit.T("Request %s, idle %s", span(t.GetTimeoutSeconds()), span(t.GetStaleTimeoutSeconds()))
	}
	return []kit.Fact{
		{Label: kit.T("Model"), Value: m.GetId()},
		{Label: kit.T("Provider"), Value: props.provider.GetDisplayName()},
		{Label: kit.T("Status"), Value: strings.Join(modelMarks(props, m), ", ")},
		{Label: kit.T("Description"), Value: m.GetDescription()},
		{Label: kit.T("Canonical name"), Value: m.GetCanonical()},
		{Label: kit.T("Context"), Value: tokens(m.GetContext())},
		{Label: kit.T("Maximum output"), Value: tokens(m.GetMaxOutput())},
		{Label: kit.T("Price per million tokens"), Value: price(m), Hint: kit.T("Input and output.")},
		{Label: kit.T("Cached input price"), Value: cached(m)},
		{Label: kit.T("Abilities"), Value: m.GetAbilities()},
		{Label: kit.T("Reasoning"), Value: reasons},
		{Label: kit.T("Effort levels"), Value: strings.Join(m.GetEfforts(), ", ")},
		{Label: kit.T("Speeds"), Value: strings.Join(m.GetSpeeds(), ", ")},
		{Label: kit.T("At its limit until"), Value: when(m.GetLimitedUntil()), Tone: style.Warning},
		{Label: kit.T("Timeouts"), Value: limit},
	}
}

// cached formats the price per million tokens read from the prompt cache. It is empty if the price is unknown.
func cached(m *providerv1.Model) string {
	if m.GetCacheReadPrice() == "" {
		return ""
	}
	return dollars(m.GetCacheReadPrice())
}

// setDefault sets a provider's default model. An empty model clears the default.
func (d desk) setDefault(ctx context.Context, p *providerv1.Provider, model string) error {
	answer, err := d.api().SetDefaultModel(ctx, &providerv1.SetDefaultModelRequest{Provider: p.GetName(), Model: model, Profile: d.profile})
	if err != nil {
		return err
	}
	now := answer.GetProvider().GetDefaultModel()
	said := kit.T("The default model is %s.", now)
	switch {
	case now == "":
		said = kit.T("The provider has no default model.")
	case model == "":
		said = kit.T("No default model is set. icebath uses %s until you choose a default.", now)
	}
	d.done(p.GetDisplayName(), said)
	return nil
}

// setModels changes which of a provider's models are offered.
func (d desk) setModels(ctx context.Context, request *providerv1.SetModelsRequest) error {
	request.Profile = d.profile
	answer, err := d.api().SetModels(ctx, request)
	if err != nil {
		return err
	}
	said := kit.T("All listed models are offered.")
	if n := len(offeredModels(answer.GetProvider())); n > 0 {
		said = kit.N(n, "%d model is offered.", "%d models are offered.", n)
	}
	d.done(answer.GetProvider().GetDisplayName(), said)
	return nil
}

// editOffered edits the complete list of models that a provider offers.
func (d desk) editOffered(p *providerv1.Provider) {
	d.ask(sheet{
		Title: kit.T("Models offered by %s", p.GetDisplayName()), Yes: kit.T("Save"),
		About: kit.T("The model picker shows these models. If the list is empty, it shows every model the provider lists."),
		Fields: []field{{ID: "models", Label: kit.T("Models"), Lines: true, Value: strings.Join(offeredModels(p), "\n"),
			Place: kit.T("One per line"), Hint: kit.T("Enter one model ID per line, exactly as listed by the provider.")}},
		Submit: func(ctx context.Context, values map[string]string) error {
			return d.setModels(ctx, &providerv1.SetModelsRequest{Provider: p.GetName(), Models: linesOf(values["models"])})
		},
	})
}

// pickModel asks for one of a provider's models. The user can also type an unlisted model's ID.
func (d desk) pickModel(title string, provider string, first []string, pick func(ctx context.Context, model string) error) {
	d.env.Go(title, func(ctx context.Context) error {
		r, err := d.api().Models(ctx, &providerv1.ModelsRequest{Provider: provider, Profile: d.profile})
		if err != nil {
			return err
		}
		var options []kit.Choice
		for _, id := range first {
			options = append(options, kit.Choice{Value: id, Badge: kit.T("Suggested")})
		}
		for _, m := range details(r) {
			if !slices.Contains(first, m.GetId()) {
				options = append(options, kit.Choice{Value: m.GetId(), About: kit.Or(m.GetNote(), m.GetTitle())})
			}
		}
		d.env.Choose(kit.Choosing{Title: title, Options: options, Custom: true, Pick: pick})
		return nil
	})
}

// pickPrimary asks for the provider and the model for new sessions.
func (d desk) pickPrimary(listed []*providerv1.Provider) {
	options := make([]kit.Choice, len(listed))
	for i, p := range listed {
		options[i] = kit.Choice{Value: p.GetName(), Label: p.GetDisplayName(), About: p.GetState(), Disabled: p.GetDisabled()}
	}
	title := kit.T("Model for new sessions")
	d.env.Choose(kit.Choosing{Title: title, Options: options, Pick: func(_ context.Context, provider string) error {
		d.pickModel(title, provider, nil, func(ctx context.Context, model string) error { return d.setPrimary(ctx, provider, model) })
		return nil
	}})
}

// setPrimary makes a model the default for new sessions. The server's guards check the model first, and the user has to accept their
// warnings.
func (d desk) setPrimary(ctx context.Context, provider, model string) error {
	guard, err := d.api().Guard(ctx, &providerv1.GuardRequest{Provider: provider, Model: model, Profile: d.profile, Setting: settingModel})
	if err != nil {
		return err
	}
	save := func(ctx context.Context) error {
		answer, err := d.api().SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: provider, Model: model, Token: guard.GetToken(), Profile: d.profile})
		if err == nil {
			d.done(kit.T("New sessions"), answer.GetSaid())
		}
		return err
	}
	if len(guard.GetWarnings()) == 0 {
		return save(ctx)
	}
	d.warn(guard, provider, model, save)
	return nil
}

// warnings shows the server's warnings about a model and lets the user accept them permanently.
func (d desk) warnings(ctx context.Context, provider, model string) error {
	guard, err := d.api().Guard(ctx, &providerv1.GuardRequest{Provider: provider, Model: model, Profile: d.profile})
	if err != nil {
		return err
	}
	if len(guard.GetWarnings()) == 0 {
		d.env.Notify(style.Success, model, kit.T("This model has no warnings, or you already accepted them."))
		return nil
	}
	d.warn(guard, provider, model, nil)
	return nil
}

// warn shows a model's warnings with the answers that the server allows. If the user accepts the model and use is not nil, use runs
// next.
func (d desk) warn(guard *providerv1.GuardResponse, provider, model string, use func(ctx context.Context) error) {
	d.env.Dialog(kit.Dialog{Title: kit.Or(guard.GetTitle(), model), Tone: style.Warning, Width: 76, Body: func(shut func()) element.Node {
		var actions []kit.Action
		for _, answer := range guard.GetAnswers() {
			switch answer {
			case providerv1.GuardAnswer_GUARD_ANSWER_ONCE:
				actions = append(actions, kit.Action{Label: kit.T("Use it once"), Hidden: use == nil, Do: func() {
					shut()
					d.env.Go(model, use)
				}})
			case providerv1.GuardAnswer_GUARD_ANSWER_ALWAYS:
				label := kit.T("Use it and do not ask again")
				if use == nil {
					label = kit.T("Do not warn about it again")
				}
				actions = append(actions, kit.Action{Label: label, Tone: style.Warning, Primary: true, Do: func() {
					shut()
					d.env.Go(model, func(ctx context.Context) error {
						answer, err := d.api().Allow(ctx, &providerv1.AllowRequest{Provider: provider, Model: model, Profile: d.profile})
						if err != nil {
							return err
						}
						d.done(model, answer.GetSaid())
						if use != nil {
							return use(ctx)
						}
						return nil
					})
				}})
			case providerv1.GuardAnswer_GUARD_ANSWER_OTHER:
				actions = append(actions, kit.Action{Label: kit.T("Pick another model"), Hidden: use == nil, Do: func() {
					shut()
					d.pickModel(kit.T("Model for new sessions"), provider, nil, func(ctx context.Context, model string) error {
						return d.setPrimary(ctx, provider, model)
					})
				}})
			}
		}
		actions = append(actions, kit.Action{Label: kit.T("Close"), Do: shut})
		return fenced(component.Col(component.Props{Gap: 1}, component.Text(guard.GetText()), kit.Buttons(actions...)))
	}})
}

// load loads a model into memory on the provider's server and shows the progress. Stopping the task stops the load.
func (d desk) load(p *providerv1.Provider, model string) {
	d.env.Task(kit.Task{Title: kit.T("Load %s", model), Done: func(error) { d.touch() }, Run: func(ctx context.Context, log *kit.Log) error {
		answer, err := d.api().Load(ctx, &providerv1.LoadRequest{Provider: p.GetName(), Model: model, Profile: d.profile, RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		last, said := answer.GetJob(), ""
		show := func(job *runnerv1.Job) {
			last = job
			line := job.GetPhase()
			if job.GetDetail() != "" {
				line = strings.TrimPrefix(line+": "+job.GetDetail(), ": ")
			}
			if line != "" && line != said {
				said = line
				log.Line(line)
			}
			log.Progress(job.GetPhase(), float64(job.GetDone()), float64(job.GetTotal()))
		}
		show(last)
		err = d.env.Client.FollowJob(ctx, &runnerv1.JobRequest{Profile: d.profile, Owner: last.GetOwner(), Id: last.GetId()}, show,
			icebath.FollowOptions{}).Wait()
		if ctx.Err() != nil {
			// The user stopped the task, so its context is already cancelled.
			_, err := runnerv1connect.NewRunnerServiceClient(d.env.Conn()).StopJob(d.env.Life(), &runnerv1.StopJobRequest{
				Profile: d.profile, Owner: last.GetOwner(), Id: last.GetId(), RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		return jobFailure(last)
	}})
}

// jobFailure returns the reason why a job did not finish, or nil.
func jobFailure(job *runnerv1.Job) error {
	switch job.GetState() {
	case "failed":
		return errorOf(kit.Or(job.GetError(), kit.T("The job failed.")))
	case "stopped", "paused", "cut":
		return errorOf(kit.Or(job.GetError(), kit.T("The job was stopped before it finished.")))
	}
	return nil
}
