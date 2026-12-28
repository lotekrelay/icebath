package skills

import (
	"context"
	"maps"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// publishPage publishes a skill from the server's computer to a registry. It starts with the given folder.
var publishPage = component.New(func(c *state.Ctx, start string) element.Node {
	env := kit.Use(c)
	path, setPath := state.UseState(c, start)
	to, setTo := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	listed := useSkills(c)
	asked := useAsk(c, func(ctx context.Context) (*skillsv1.PublishTargetsResponse, error) {
		return service(env).PublishTargets(ctx, &skillsv1.PublishTargetsRequest{Scope: scopeOf(env)})
	})
	targets := asked.Value.GetTargets()
	var target *skillsv1.PublishTarget
	for _, t := range targets {
		if t.GetName() == to || target == nil && to == "" {
			target = t
		}
	}
	missing := path == "" || target == nil
	for _, a := range target.GetAsks() {
		missing = missing || a.GetNeed() && values[a.GetName()] == ""
	}
	var own []component.Choice[string]
	known := path == ""
	for _, s := range listed.Value.GetSkills() {
		if folder := folderOf(s.GetPath()); s.GetSource() != "builtin" && s.GetSource() != "hub" && s.GetSource() != "plugin" {
			known = known || folder == path
			own = append(own, component.Choice[string]{Item: component.Item{ID: folder, Label: s.GetName(), Description: folder}, Value: folder})
		}
	}
	if !known {
		own = append(own, component.Choice[string]{Item: component.Item{ID: path, Label: path}, Value: path})
	}
	publish := func() {
		// Send only the values this registry asks for, not values typed for another registry.
		send := map[string]string{}
		for _, a := range target.GetAsks() {
			if v := values[a.GetName()]; v != "" {
				send[a.GetName()] = v
			}
		}
		env.Task(kit.Task{Title: kit.T("Publish to %s", target.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Scanning and publishing"), 0, 0)
			stream, err := service(env).Publish(ctx, &skillsv1.PublishRequest{Scope: scopeOf(env), Path: path, To: target.GetName(), Values: send})
			if err != nil {
				return err
			}
			var end *skillsv1.PublishResponse
			err = kit.Each(stream, func(r *skillsv1.PublishResponse) {
				say(log, r.GetLine())
				if r.GetDone() {
					end = r
				}
			})
			return finished(err, end.GetDone(), end.GetOk(), kit.T("The skill was not published. See the log for the reason."))
		}})
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Share a skill that was made here. It is scanned first, and a dangerous skill is not published."),
		Actions: []kit.Action{{Label: kit.T("Publish"), Key: "ctrl+s", Global: true, Primary: true, Disabled: missing,
			Confirm: kit.T("Publish this skill to %s? Everyone will be able to read it.", target.GetTitle()),
			Run: func(context.Context) error {
				publish()
				return nil
			}}},
	}, kit.Load(asked, func(*skillsv1.PublishTargetsResponse) element.Node {
		if target == nil {
			return kit.Empty(kit.T("No registry accepts skills."))
		}
		places := make([]component.Choice[string], len(targets))
		for i, t := range targets {
			places[i] = component.Choice[string]{Item: component.Item{ID: t.GetName(), Label: t.GetTitle(), Description: t.GetAbout()}, Value: t.GetName()}
		}
		fields := []element.Node{
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{Props: component.Props{Label: kit.T("Skill")}, Value: state.Bind(path, setPath),
					Hint: kit.T("Choose a skill that was made here, or type a skill's folder on the server's computer.")},
				Choices:     component.Choices[string]{Options: own, Filter: component.Filter{Show: true}, OnCustom: setPath},
				Placeholder: kit.T("Choose a skill"),
			}),
			component.Select(component.SelectProps[string]{
				Field:   component.Field[string]{Props: component.Props{Label: kit.T("Publish to")}, Hint: target.GetAbout(), Value: state.Bind(target.GetName(), setTo)},
				Choices: component.Choices[string]{Options: places},
			}),
		}
		for _, a := range target.GetAsks() {
			fields = append(fields, component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Key: target.GetName() + "/" + a.GetName(), Label: a.GetTitle()}, Hint: a.GetAbout(), Required: a.GetNeed(),
				Value: state.Bind(values[a.GetName()], func(next string) {
					all := maps.Clone(values)
					all[a.GetName()] = next
					setValues(all)
				}),
			}}}))
		}
		if target.GetLacks() != "" {
			fields = append(fields, kit.Banner(style.Warning, target.GetLacks()))
		}
		return scroll(fields...)
	}))
})
