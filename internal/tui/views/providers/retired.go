package providers

import (
	"context"
	"strings"

	"github.com/google/uuid"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// retired is the table of settings with a retired model. Each setting can be moved to another model.
var retired = component.New(func(c *state.Ctx, d desk) element.Node {
	fresh, ask := state.UseState(c, false)
	listed := read(c, d, func(ctx context.Context) (*providerv1.RetiredResponse, error) {
		return d.api().Retired(ctx, &providerv1.RetiredRequest{Profile: d.profile, Refresh: fresh})
	}, fresh)
	var asking element.Node
	if fresh && listed.Pending {
		asking = component.Spinner(component.SpinnerProps{Label: kit.T("Checking all providers for their models")})
	}
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("Settings with a model that its provider no longer offers or will retire soon."),
		Actions: []kit.Action{{Label: kit.T("Check all providers"), Key: "r", Disabled: listed.Pending, Do: func() {
			if fresh {
				listed.Reload()
				return
			}
			ask(true)
		}}}},
		asking,
		kit.Load(listed, func(r *providerv1.RetiredResponse) element.Node {
			return kit.Table(kit.TableProps[*providerv1.RetiredModel]{
				Label: kit.T("Retired models"), Items: r.GetModels(), Empty: kit.T("No setting uses a retired model."),
				Key: func(m *providerv1.RetiredModel) string { return m.GetKey() + "\x00" + m.GetModel() },
				Columns: []kit.Column[*providerv1.RetiredModel]{
					{Title: kit.T("Setting"), Width: style.Fr(3), Text: (*providerv1.RetiredModel).GetWhere},
					{Title: kit.T("Model"), Width: style.Fr(2), Text: (*providerv1.RetiredModel).GetModel},
					{Title: kit.T("Provider"), Width: style.Fr(2), Text: (*providerv1.RetiredModel).GetProviderTitle},
					{Title: kit.T("State"), Width: 12, Text: goneText, Tone: func(m *providerv1.RetiredModel) style.Tone {
						if m.GetGone() {
							return style.Danger
						}
						return style.Warning
					}},
				},
				OnOpen: func(m *providerv1.RetiredModel) { d.env.Show(m.GetModel(), retiredDetail(m)) },
				Actions: func(m *providerv1.RetiredModel) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Move to another model"), Key: "m", Primary: true, Do: func() { d.moveRetired(m) }},
						{Label: kit.T("Open the setting"), Key: "s", Do: func() { d.env.Open(kit.SettingsView, d.within(m.GetKey())) }},
					}
				},
			})
		}))
})

// goneText returns "Gone" for a model that is unavailable, and "Deprecated" for a model that still works.
func goneText(m *providerv1.RetiredModel) string {
	if m.GetGone() {
		return kit.T("Gone")
	}
	return kit.T("Deprecated")
}

// retiredDetail explains why a model is listed and suggests replacements.
func retiredDetail(m *providerv1.RetiredModel) element.Node {
	suggested := kit.T("Possible replacements")
	if m.GetNamed() {
		suggested = kit.T("Suggested by the provider")
	}
	return component.Col(component.Props{Gap: 1}, component.Text(m.GetText()), kit.Facts(
		kit.Fact{Label: kit.T("Setting"), Value: m.GetWhere()},
		kit.Fact{Label: kit.T("Key"), Value: m.GetKey()},
		kit.Fact{Label: kit.T("Provider"), Value: m.GetProviderTitle()},
		kit.Fact{Label: suggested, Value: strings.Join(m.GetSuggestions(), "\n")},
	))
}

// moveRetired asks for a replacement for a retired model and saves it in the setting.
func (d desk) moveRetired(m *providerv1.RetiredModel) {
	d.pickModel(kit.T("Replacement for %s", m.GetModel()), m.GetProvider(), m.GetSuggestions(), func(ctx context.Context, to string) error {
		answer, err := d.api().MoveRetired(ctx, &providerv1.MoveRetiredRequest{
			Key: m.GetKey(), Model: m.GetModel(), To: to, Profile: d.profile, RequestId: uuid.NewString(),
		})
		if err == nil {
			d.done(m.GetWhere(), answer.GetSaid())
		}
		return err
	})
}
