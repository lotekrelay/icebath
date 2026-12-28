package settings

import (
	"context"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// lookUp asks for a key and shows its value in use.
func (d desk) lookUp() {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Look up a value"), Label: kit.T("Key"),
		Hint: kit.T("A setting key, a section key, or a variable name such as OPENAI_API_KEY."),
		Yes:  kit.T("Look up"),
		Submit: func(_ context.Context, key string) error {
			d.showValue(strings.TrimSpace(key))
			return nil
		},
	})
}

// showValue shows a key's value in a session, with the variables in it filled in.
func (d desk) showValue(key string) {
	d.env.Dialog(kit.Dialog{Title: key, Width: 84, Body: func(shut func()) element.Node {
		return fenced(nil, resolved(resolvedProps{desk: d, key: key, shut: shut}))
	}})
}

type resolvedProps struct {
	desk
	key  string
	shut func()
}

var resolved = component.New(func(c *state.Ctx, props resolvedProps) element.Node {
	raw, setRaw := state.UseState(c, false)
	answer := kit.UseQuery(c, func(ctx context.Context) (*configv1.ValueResponse, error) {
		return props.api().Value(ctx, &configv1.ValueRequest{Profile: props.profile, Key: props.key, Raw: raw})
	}, props.key, props.profile, raw)
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		kit.Load(answer, func(r *configv1.ValueResponse) element.Node {
			if r == nil || !r.GetFound() {
				return kit.Quiet(joined(kit.T("%s has no value.", props.key), r.GetNote()))
			}
			return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
				component.CodeBlock(component.CodeBlockProps{
					Props: component.Props{Style: style.Style{MaxHeight: 14, TextWrap: style.WrapChar}}, Code: r.GetYaml(), Language: "yaml",
				}),
				kit.Quiet(r.GetNote()),
			)
		}),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off}, kit.Buttons(
			kit.Action{Label: either(raw, kit.T("Hide secrets"), kit.T("Show secrets")), Do: func() { setRaw(!raw) }},
			kit.Action{Label: kit.T("Copy"), Hidden: !answer.Value.GetFound(), Do: func() { props.env.Copy(answer.Value.GetYaml()) }},
			kit.Action{Label: kit.T("Close"), Primary: true, Do: props.shut},
		)),
	)
})
