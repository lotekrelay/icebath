package settings

import (
	"context"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type checkProps struct{ desk }

// standings is the server's report on the settings as a whole.
type standings struct {
	found *configv1.CheckResponse
	shown *configv1.ShowResponse
}

// check shows problems with the settings and missing variables, and summarizes the keys, the chat apps and the skill values.
var check = component.New(func(c *state.Ctx, props checkProps) element.Node {
	asked := kit.UseQuery(c, func(ctx context.Context) (*standings, error) {
		found, err := props.api().Check(ctx, &configv1.CheckRequest{Profile: props.profile})
		if err != nil {
			return nil, err
		}
		shown, err := props.api().Show(ctx, &configv1.ShowRequest{Profile: props.profile})
		return &standings{found: found, shown: shown}, err
	}, props.profile)
	reload := kit.Action{Label: kit.T("Check again"), Key: "r", Do: asked.Reload}
	kit.UseActions(c, kit.T("Check"), reload)
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		kit.Buttons(reload),
		kit.Load(asked, func(r *standings) element.Node {
			return component.ScrollView(component.ScrollViewProps{Props: component.Props{Focusable: true, AutoFocus: true, Style: kit.Fill}},
				component.Col(component.Props{Gap: 1}, props.findings(r.found, asked.Reload), summary(r.shown)),
			)
		}),
	)
})

// findings shows the problems that a check found, with actions to fix them.
func (d desk) findings(r *configv1.CheckResponse, reload func()) element.Node {
	var parts []element.Node
	missing := 0
	for _, v := range r.GetRequired() {
		if !v.GetSet() {
			missing++
		}
	}
	if missing == 0 && len(r.GetDiagnostics()) == 0 && len(r.GetStrays()) == 0 {
		return kit.Banner(style.Success, kit.T("No problems found, and no variables are missing."))
	}
	for i, line := range r.GetDiagnostics() {
		parts = append(parts, element.Fragment(kit.Banner(style.Warning, line)).Key("line:"+kit.Number(i)))
	}
	if missing > 0 {
		var facts []kit.Fact
		for _, v := range r.GetRequired() {
			if !v.GetSet() {
				facts = append(facts, kit.Fact{
					Label: v.GetName(), Value: kit.T("Missing. Used by %s.", kit.Language().List(v.GetSettings()...)), Tone: style.Danger,
				})
			}
		}
		parts = append(parts, kit.Section(kit.T("Missing variables"), kit.Facts(facts...)))
	}
	if strays := r.GetStrays(); len(strays) > 0 {
		var rows []element.Node
		for _, key := range strays {
			rows = append(rows, component.Row(component.Props{Key: key, Gap: 1}, component.Text(key), kit.Buttons(kit.Action{
				Label: kit.T("Remove"), Tone: style.Danger, Confirm: kit.T("Remove %s? It is not used.", key),
				Run: func(ctx context.Context) error { return d.unset(ctx, key, key, reload) },
			})))
		}
		parts = append(parts, kit.Section(kit.T("Unused settings"), rows...))
	}
	return component.Col(component.Props{Gap: 1}, parts...)
}

// summary shows the status of each key, chat app and skill value.
func summary(r *configv1.ShowResponse) element.Node {
	section := func(title string, rows []*configv1.Shown) element.Node {
		if len(rows) == 0 {
			return nil
		}
		facts := make([]kit.Fact, len(rows))
		for i, s := range rows {
			facts[i] = kit.Fact{Label: s.GetLabel(), Value: kit.Or(s.GetValue(), either(s.GetSet(), kit.T("Set"), kit.T("Not set")))}
			if s.GetSet() {
				facts[i].Tone = style.Success
			}
			if s.GetOwner() != "" {
				facts[i].Value += " (" + s.GetOwner() + ")"
			}
		}
		return kit.Section(title, kit.Facts(facts...))
	}
	return component.Col(component.Props{Gap: 1},
		section(kit.T("Keys"), r.GetKeys()),
		section(kit.T("Chat apps"), r.GetPlatforms()),
		section(kit.T("Skill values"), r.GetSkills()),
		kit.Facts(kit.Fact{Label: kit.T("Installed in"), Value: r.GetInstall()}),
	)
}
