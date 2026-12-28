package install

import (
	"context"

	"github.com/google/uuid"

	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// blankPage lists the optional features that a blank slate turns off and has the button to turn them off.
var blankPage = component.New(func(c *state.Ctx, s *setup) element.Node {
	blanks := kit.UseQuery(c, func(ctx context.Context) (*setupv1.BlankResponse, error) {
		return s.client.PreviewBlank(ctx, &setupv1.PreviewBlankRequest{})
	})
	left := 0
	for _, b := range blanks.Value.GetBlanks() {
		if !b.GetAlready() {
			left++
		}
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("A blank slate turns off every optional feature, so you can turn on only what you want. The settings file is copied first."),
	},
		toolbar([]kit.Action{
			{Label: kit.T("Turn off all"), Key: "t", Primary: true, Tone: style.Danger, Disabled: !blanks.Loaded,
				Confirm: kit.N(left, "Turn off %d feature in this profile? You can turn it back on in its settings.",
					"Turn off %d features in this profile? You can turn each one back on in its settings.", left),
				Run: func(ctx context.Context) error {
					answer, err := s.client.ApplyBlank(ctx, &setupv1.ApplyBlankRequest{RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					blanks.Reload()
					tell(s.env, kit.T("Blank slate"), answer.GetSaid(), copyAt(answer.GetBackupPath(), answer.GetSaid()))
					return nil
				}},
			{Label: kit.T("Reload"), Key: "r", Do: blanks.Reload},
		}),
		kit.Load(blanks, func(r *setupv1.BlankResponse) element.Node {
			return lead(kit.Table(kit.TableProps[*setupv1.Blanked]{
				Label: kit.T("Features"), Items: r.GetBlanks(), Empty: kit.T("No optional feature can be turned off here."),
				Key: func(b *setupv1.Blanked) string { return b.GetId() },
				Columns: []kit.Column[*setupv1.Blanked]{
					{Title: kit.T("Feature"), Width: style.Fr(2), Text: func(b *setupv1.Blanked) string { return b.GetTitle() }},
					{Title: kit.T("Becomes"), Width: style.Fr(2), Text: func(b *setupv1.Blanked) string { return kit.Language().Capital(b.GetSaid()) }},
					{Title: kit.T("Status"), Width: 13, Text: func(b *setupv1.Blanked) string {
						if b.GetAlready() {
							return kit.T("No change")
						}
						return kit.T("Will change")
					}, Tone: func(b *setupv1.Blanked) style.Tone {
						if b.GetAlready() {
							return style.Neutral
						}
						return style.Warning
					}},
					{Title: kit.T("Setting"), Width: style.Fr(2), Quiet: true, Text: func(b *setupv1.Blanked) string { return b.GetKey() }},
				},
				OnOpen: func(b *setupv1.Blanked) {
					if b.GetKey() != "" {
						s.env.Open(kit.SettingsView, b.GetKey())
					}
				},
			}))
		}),
	)
})
