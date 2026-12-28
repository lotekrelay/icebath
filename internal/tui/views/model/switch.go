package model

import (
	"context"
	"errors"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Where a model choice applies.
const (
	reachSession = "session"
	reachGlobal  = "global"
	reachOnce    = "once"
)

// take switches to a model for the session, for its next reply only, or for new sessions too. Without a session it sets the model for new
// sessions. When the server warns about the model, the user decides first.
func (s sight) take(ctx context.Context, request *agentv1.SetModelRequest) error {
	request = proto.CloneOf(request)
	request.SessionId, request.Profile = s.session.ID, s.session.Profile
	if request.GetProvider() == "" {
		if !s.own() {
			return errors.New(kit.T("Choose a provider for the model too."))
		}
		// The server resolves the shortcut. If it has a warning about the model, it asks in the chat.
		return s.apply(ctx, request)
	}
	if request.GetModel() == "" {
		// The provider's default model is not known here, so there is nothing to warn about yet.
		if s.own() {
			return s.apply(ctx, request)
		}
		return errors.New(kit.T("Choose a model too."))
	}
	guard := &providerv1.GuardRequest{Provider: request.GetProvider(), Model: request.GetModel(), Profile: request.GetProfile()}
	if s.own() {
		// The answer's token is only valid for a switch from the session's current model. The view may show an old model, so ask the
		// server.
		now, err := agent(s.env).Chat(ctx, &agentv1.ChatRequest{SessionId: request.GetSessionId(), Profile: request.GetProfile()})
		if err != nil {
			return err
		}
		guard.Held, guard.From = now.GetHeld(), now.GetModel()
	} else {
		guard.Setting = keyModel
	}
	warned, err := providers(s.env).Guard(ctx, guard)
	if err != nil {
		return err
	}
	request.Confirm = warned.GetToken()
	switch {
	case warned.GetNever():
		return errors.New(warned.GetText())
	case len(warned.GetAnswers()) == 0:
		return s.apply(ctx, request)
	}
	s.warn(request, warned)
	return nil
}

// warn shows the server's warning with the answers it accepts.
func (s sight) warn(request *agentv1.SetModelRequest, warned *providerv1.GuardResponse) {
	title := kit.Or(warned.GetTitle(), kit.T("Use %s?", request.GetModel()))
	s.env.Dialog(kit.Dialog{Title: title, Tone: style.Warning, Width: 76, Body: func(shut func()) element.Node {
		var answers []kit.Action
		for _, a := range warned.GetAnswers() {
			switch a {
			case providerv1.GuardAnswer_GUARD_ANSWER_ONCE:
				answers = append(answers, kit.Action{Label: kit.T("Use it"), Primary: true, Do: func() {
					shut()
					s.env.Go(title, func(ctx context.Context) error { return s.apply(ctx, request) })
				}})
			case providerv1.GuardAnswer_GUARD_ANSWER_ALWAYS:
				answers = append(answers, kit.Action{Label: kit.T("Use it and stop asking"), Do: func() {
					shut()
					s.env.Go(title, func(ctx context.Context) error {
						if _, err := providers(s.env).Allow(ctx, &providerv1.AllowRequest{
							Provider: request.GetProvider(), Model: request.GetModel(), Profile: request.GetProfile(),
						}); err != nil {
							return err
						}
						return s.apply(ctx, request)
					})
				}})
			}
		}
		answers = append(answers, kit.Action{Label: kit.T("Choose another model"), Do: shut})
		return component.Col(component.Props{Gap: 1}, component.Text(warned.GetText()), kit.Buttons(answers...))
	}})
}

// apply makes the change after the user has agreed.
func (s sight) apply(ctx context.Context, request *agentv1.SetModelRequest) error {
	if s.own() {
		answer, err := agent(s.env).SetModel(ctx, request)
		if err == nil {
			s.said(kit.T("Model"), answer.GetSaid())
		}
		return err
	}
	answer, err := providers(s.env).SetPrimary(ctx, &providerv1.SetPrimaryRequest{
		Provider: request.GetProvider(), Model: request.GetModel(), Token: request.GetConfirm(),
	})
	if err != nil {
		return err
	}
	if request.GetEffort() != "" {
		if _, err := save(ctx, s.env, icebath.SettingValue{Key: keyEffort, Value: request.GetEffort()}); err != nil {
			return err
		}
	}
	s.said(kit.T("Model for new sessions"), answer.GetSaid())
	return nil
}

// askModel asks for a model by ID, its effort and where the choice applies.
func (s sight) askModel(list *catalog, start *agentv1.SetModelRequest, efforts []string) {
	only, title := []string{"provider", "model", "effort", "reach"}, kit.T("Use a model")
	if !s.own() {
		only, title = only[:3], kit.T("Model for new sessions")
	} else if start.GetReach() == "" {
		start.Reach = reachSession
	}
	if len(efforts) == 0 {
		efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	}
	levels := make([]kit.Choice, len(efforts))
	for i, e := range efforts {
		levels[i] = kit.Choice{Value: e, Label: effortTitle(s.set, e)}
	}
	s.env.Ask(title, kit.FormProps{
		Message: start, Only: only, Yes: kit.T("Use it"),
		Labels: map[string]string{
			"provider": kit.T("Provider"), "model": kit.T("Model"), "effort": kit.T("Reasoning effort"), "reach": kit.T("Use it for"),
		},
		Hints: map[string]string{
			"provider": kit.T("If you leave it empty, you can enter a shortcut or a model from the current provider."),
			"model":    kit.T("The model's ID. If you leave it empty, the provider's default model answers."),
			"effort":   kit.T("If you leave it empty, the effort does not change."),
			"reach":    kit.T("After \"Next reply only\", the session returns to its own model automatically."),
		},
		Choices: map[string][]kit.Choice{
			"provider": list.providerChoices(), "model": list.modelChoices(), "effort": levels,
			"reach": {
				{Value: reachSession, Label: kit.T("This session")},
				{Value: reachGlobal, Label: kit.T("This session and new ones")},
				{Value: reachOnce, Label: kit.T("Next reply only")},
			},
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error { return s.take(ctx, m.(*agentv1.SetModelRequest)) },
	})
}
