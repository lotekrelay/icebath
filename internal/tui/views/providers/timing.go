package providers

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// timed is a model with its own timeouts.
type timed struct {
	model   string
	timeout *providerv1.ModelTimeout
}

// timeouts shows a provider's models with their own timeouts in a table.
var timeouts = component.New(func(c *state.Ctx, props oneProps) element.Node {
	d, p := props.desk, props.provider
	var rows []timed
	for _, model := range slices.Sorted(maps.Keys(p.GetModelTimeouts())) {
		rows = append(rows, timed{model: model, timeout: p.GetModelTimeouts()[model]})
	}
	title := kit.T("Set timeouts for a model")
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("How long a request may take, and how long its answer may pause. Other models use the provider's timeouts."),
		Actions: []kit.Action{
			{Label: kit.T("Set timeouts for a model"), Key: "a", Primary: len(rows) == 0, Do: func() {
				d.pickModel(title, p.GetName(), nil, func(_ context.Context, model string) error {
					d.editTimeouts(p, model)
					return nil
				})
			}},
			{Label: kit.T("Provider timeouts"), Key: "s", Do: func() { d.env.Open(kit.SettingsView, d.within(p.GetSection())) }},
		}},
		kit.Table(kit.TableProps[timed]{
			Label: kit.T("Timeouts"), Items: rows, Key: func(t timed) string { return t.model },
			Empty: kit.T("No model has its own timeouts."),
			Columns: []kit.Column[timed]{
				{Title: kit.T("Model"), Width: style.Fr(2), Text: func(t timed) string { return t.model }},
				{Title: kit.T("Longest request"), Width: style.Fr(1), Text: func(t timed) string { return span(t.timeout.GetTimeoutSeconds()) }},
				{Title: kit.T("Longest pause"), Width: style.Fr(1), Text: func(t timed) string { return span(t.timeout.GetStaleTimeoutSeconds()) }},
			},
			OnOpen: func(t timed) { d.editTimeouts(p, t.model) },
			Actions: func(t timed) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Edit"), Key: "e", Do: func() { d.editTimeouts(p, t.model) }},
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Confirm: kit.T("Remove the timeouts for %s? The model then uses the provider's timeouts.", t.model),
						Run: func(ctx context.Context) error {
							_, err := d.api().RemoveModelTimeouts(ctx, &providerv1.RemoveModelTimeoutsRequest{Provider: p.GetName(), Model: t.model, Profile: d.profile})
							if err == nil {
								d.done(t.model, kit.T("The model uses the provider's timeouts again."))
							}
							return err
						}},
				}
			},
		}),
	)
})

// span formats a number of seconds in words. Zero means the provider's timeout.
func span(seconds float64) string {
	if seconds <= 0 {
		return kit.T("provider default")
	}
	return kit.Span(time.Duration(seconds * float64(time.Second)))
}

// editTimeouts edits a model's timeouts.
func (d desk) editTimeouts(p *providerv1.Provider, model string) {
	before := p.GetModelTimeouts()[model]
	number := func(seconds float64) string {
		if seconds <= 0 {
			return ""
		}
		return strconv.FormatFloat(seconds, 'f', -1, 64)
	}
	d.ask(sheet{
		Title: kit.T("Timeouts for %s", model), Yes: kit.T("Save"), About: kit.T("If you leave a field empty, the provider's value applies."),
		Fields: []field{
			{ID: "request", Label: kit.T("Longest request"), Value: number(before.GetTimeoutSeconds()), Place: "600", Hint: kit.T("How many seconds a request may take.")},
			{ID: "stale", Label: kit.T("Longest pause"), Value: number(before.GetStaleTimeoutSeconds()), Place: "120", Hint: kit.T("How many seconds an answer may pause.")},
		},
		Submit: func(ctx context.Context, values map[string]string) error {
			request, err := seconds(values["request"])
			if err != nil {
				return err
			}
			stale, err := seconds(values["stale"])
			if err != nil {
				return err
			}
			_, err = d.api().SetModelTimeouts(ctx, &providerv1.SetModelTimeoutsRequest{Provider: p.GetName(), Model: model, Profile: d.profile,
				Timeout: &providerv1.ModelTimeout{TimeoutSeconds: request, StaleTimeoutSeconds: stale}})
			if err == nil {
				d.done(model, kit.T("Its timeouts are saved."))
			}
			return err
		},
	})
}

// seconds parses a number of seconds. Empty text means zero.
func seconds(typed string) (float64, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return 0, nil
	}
	n, err := strconv.ParseFloat(typed, 64)
	if err != nil {
		return 0, errors.New(kit.T("Enter a number of seconds, such as 90."))
	}
	return n, nil
}

// errorOf returns an error with a message that is already in the window's language.
func errorOf(said string) error {
	return errors.New(said)
}
