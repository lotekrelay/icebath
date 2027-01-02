package engines

import (
	"context"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type sessionModelDialogProps struct {
	Runtime   *rt.Runtime
	Chat      *agentv1.ChatResponse
	Providers []*providerv1.Provider
	OnClose   func()
	OnApply   func(*agentv1.SetModelRequest)
}

type sessionModelList struct {
	Provider string
	Models   []*providerv1.Model
	Note     string
}

// sessionModelDialog picks a provider and model for the session and confirms the server's model warnings.
var sessionModelDialog = component.New(func(c *state.Ctx, p sessionModelDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	provider, setProvider := state.UseState(c, p.Chat.GetProvider())
	model, setModel := state.UseState(c, p.Chat.GetModel())
	effort, setEffort := state.UseState(c, "")
	reach, setReach := state.UseState(c, "session")
	list, setList := state.UseState(c, sessionModelList{})
	guard, setGuard := state.UseState[*providerv1.GuardResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	checking, setChecking := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if provider == "" || svcs == nil || svcs.Providers == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Providers.Models(bg, &providerv1.ModelsRequest{Provider: provider})
			if bg.Err() == context.Canceled {
				return
			}
			next := sessionModelList{Provider: provider, Models: resp.GetDetails(), Note: resp.GetUnlisted()}
			if err != nil {
				next.Note = rt.DescribeError(err).Message
			}
			setList(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, provider))

	defaultModelFor := func(provName string) string {
		for _, pr := range p.Providers {
			if pr.GetName() == provName {
				return strings.TrimSpace(pr.GetDefaultModel())
			}
		}
		return ""
	}
	effectiveModel := strings.TrimSpace(model)
	if effectiveModel == "" {
		effectiveModel = defaultModelFor(provider)
	}

	apply := func(token string, always bool) {
		svcs := p.Runtime.Services()
		if always && svcs != nil && svcs.Providers != nil {
			allowModel := effectiveModel
			if allowModel == "" {
				allowModel = model
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.Providers.Allow(bg, &providerv1.AllowRequest{Provider: provider, Model: allowModel}); err != nil {
					setErrText(rt.DescribeError(err).Message)
					return
				}
				p.OnApply(&agentv1.SetModelRequest{Provider: provider, Model: model, Effort: effort, Reach: reach, Confirm: token})
			}()
			return
		}
		p.OnApply(&agentv1.SetModelRequest{Provider: provider, Model: model, Effort: effort, Reach: reach, Confirm: token})
	}
	submit := func() {
		svcs := p.Runtime.Services()
		if provider == "" || checking || svcs == nil || svcs.Providers == nil {
			return
		}
		guardModel := effectiveModel
		if guardModel == "" {
			apply("", false)
			return
		}
		setErrText("")
		setChecking(true)
		go func() {
			defer setChecking(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Providers.Guard(bg, &providerv1.GuardRequest{Provider: provider, Model: guardModel, Held: p.Chat.GetHeld(), From: p.Chat.GetModel()})
			switch {
			case err != nil:
				setErrText(rt.DescribeError(err).Message)
			case resp.GetNever():
				setErrText(resp.GetText())
			case len(resp.GetWarnings()) > 0:
				setGuard(resp)
			default:
				apply(resp.GetToken(), false)
			}
		}()
	}

	var provOpts []component.Choice[string]
	for _, pr := range p.Providers {
		if pr.GetDisabled() || !pr.GetReady() && pr.GetName() != provider {
			continue
		}
		provOpts = append(provOpts, component.Choice[string]{Item: component.Item{Label: pr.GetDisplayName()}, Value: pr.GetName()})
	}
	loading := provider != "" && list.Provider != provider
	var modelOpts []component.Choice[string]
	if !loading {
		for _, m := range list.Models {
			label := m.GetTitle()
			if label == "" {
				label = m.GetId()
			}
			modelOpts = append(modelOpts, component.Choice[string]{
				Item:  component.Item{Label: label, Badge: m.GetNote(), Keywords: []string{m.GetId()}},
				Value: m.GetId(),
			})
		}
	}
	modelShown := model
	if modelShown == "" {
		modelShown = "Provider default"
	}

	labeled := func(label string, field element.Node) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0}, component.Text(label, style.Style{FG: t.FGSecondary}), field)
	}
	var body []element.Node
	if len(provOpts) == 0 {
		body = append(body, kit.EmptyState(t, "No provider connected", "Connect one in Models.", nil))
	} else {
		effortOpts := []component.Choice[string]{
			{Item: component.Item{Label: "Keep current"}, Value: ""},
			{Item: component.Item{Label: "None"}, Value: "none"},
			{Item: component.Item{Label: "Minimal"}, Value: "minimal"},
			{Item: component.Item{Label: "Low"}, Value: "low"},
			{Item: component.Item{Label: "Medium"}, Value: "medium"},
			{Item: component.Item{Label: "High"}, Value: "high"},
			{Item: component.Item{Label: "Extra high"}, Value: "xhigh"},
			{Item: component.Item{Label: "Max"}, Value: "max"},
		}
		body = append(body,
			labeled("Provider", component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "sessmodel-provider", Width: style.Full},
					Value: state.Bind(provider, func(next string) {
						if next != "" && next != provider {
							setProvider(next)
							setModel("")
							setGuard(nil)
							setErrText("")
						}
					}),
				},
				Choices:     component.Choices[string]{Options: provOpts},
				Placeholder: "Select a provider",
			})),
			labeled("Model", component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "sessmodel-model", Width: style.Full},
					Value: state.Bind(model, func(next string) {
						setModel(next)
						setGuard(nil)
						setErrText("")
					}),
				},
				Choices: component.Choices[string]{
					Options: modelOpts,
					Filter:  component.Filter{Show: true, Placeholder: "Filter or enter a model ID...", Loading: loading},
					OnCustom: func(q string) {
						setModel(strings.TrimSpace(q))
						setGuard(nil)
						setErrText("")
					},
				},
				Placeholder: modelShown,
			})),
			labeled("Reasoning effort (optional)", component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "sessmodel-effort", Width: style.Full},
					Value: state.Bind(effort, setEffort),
				},
				Choices:     component.Choices[string]{Options: effortOpts},
				Placeholder: "Keep current",
			})),
			labeled("Apply to", kit.SegmentedBar("sessmodel-reach", []kit.SegmentOption{
				{Label: "This session", Value: "session"},
				{Label: "Next reply", Value: "once"},
				{Label: "New sessions too", Value: "global"},
			}, reach, func(next string) {
				setReach(next)
				setGuard(nil)
			})),
		)
	}
	if !loading && list.Note != "" {
		body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, list.Note))
	}
	if guard != nil {
		var warns []element.Node
		for _, w := range guard.GetWarnings() {
			warns = append(warns, component.Text(strings.TrimPrefix(w.GetTitle()+": "+w.GetText(), ": "), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
		}
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0, warns...))
	}
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	actions := []element.Node{kit.SecondaryBtn("sessmodel-cancel", "Cancel", style.ToneAuto, p.OnClose)}
	switch {
	case len(provOpts) == 0:
	case guard != nil:
		if guard.GetLasting() {
			actions = append(actions, kit.SecondaryBtn("sessmodel-always", "Always allow", style.ToneAuto, func() { apply(guard.GetToken(), true) }))
		}
		actions = append(actions, kit.PrimaryBtn("sessmodel-confirm", "Use anyway", style.Warning, func() { apply(guard.GetToken(), false) }))
	default:
		actions = append(actions, kit.PrimaryBtn("sessmodel-apply", "Use model", style.Primary, submit))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "session-model-dialog",
		Title:    "Session model",
		MaxWidth: 66,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
