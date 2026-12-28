package skills

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// bundlesTab lists the bundles next to the selected bundle's details. The bundle that matches ref is selected first.
var bundlesTab = component.New(func(c *state.Ctx, ref string) element.Node {
	env := kit.Use(c)
	listed := useAsk(c, func(ctx context.Context) (*skillsv1.BundlesResponse, error) {
		return service(env).Bundles(ctx, &skillsv1.BundlesRequest{Scope: scopeOf(env)})
	})
	bundles := listed.Value.GetBundles()
	start := ref
	for _, b := range bundles {
		if strings.EqualFold(b.GetName(), ref) {
			start = b.GetSlug()
		}
	}
	selected, current := useRow(c, bundles, (*skillsv1.Bundle).GetSlug, start)
	edit := func(b *skillsv1.Bundle) {
		title := kit.T("New bundle")
		if b != nil {
			title = kit.T("Edit %s", b.GetName())
		}
		env.Push(title, bundleEditor(b))
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A bundle loads several skills at once with one slash command."),
		Actions: []kit.Action{
			{Label: kit.T("New bundle"), Key: "a", Primary: true, Do: func() { edit(nil) }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	}, kit.Load(listed, func(r *skillsv1.BundlesResponse) element.Node {
		table := kit.Table(kit.TableProps[*skillsv1.Bundle]{
			Label: kit.T("Bundles"), Items: bundles, Key: (*skillsv1.Bundle).GetSlug, Selected: selected, OnOpen: edit,
			Empty: kit.T("There are no bundles. Choose \"New bundle\" to create a bundle in %s.", r.GetDir()),
			Columns: []kit.Column[*skillsv1.Bundle]{
				{Title: kit.T("Bundle"), Width: style.Fr(1), Text: (*skillsv1.Bundle).GetName},
				{Title: kit.T("Command"), Width: style.Fr(1), Text: func(b *skillsv1.Bundle) string { return "/" + b.GetSlug() },
					Tone: func(b *skillsv1.Bundle) style.Tone {
						if b.GetCommandNote() != "" {
							return style.Warning
						}
						return style.Neutral
					}},
				{Title: kit.T("Skills"), Width: 9, Align: style.End, Text: func(b *skillsv1.Bundle) string { return kit.Number(len(b.GetSkills())) }},
			},
			Actions: func(b *skillsv1.Bundle) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Use in the chat"), Key: "g", Hidden: b.GetCommandNote() != "", Do: func() {
						env.Home()
						env.Send("/" + b.GetSlug())
					}},
					{Label: kit.T("Edit"), Key: "e", Do: func() { edit(b) }},
					{Label: kit.T("Delete"), Key: "d", Tone: style.Danger,
						Confirm: kit.T("Delete the bundle %s and its command? Its skills stay installed.", b.GetName()),
						Run: func(ctx context.Context) error {
							_, err := service(env).DeleteBundle(ctx, &skillsv1.DeleteBundleRequest{
								Scope: scopeOf(env), Name: b.GetName(), RequestId: uuid.NewString(),
							})
							if err == nil {
								touch()
								env.Done(kit.T("Deleted %s", b.GetName()))
							}
							return err
						}},
				}
			},
		})
		if current == nil {
			return table
		}
		return kit.Split("skill-bundles", 0.5, table, bundleDetail(current))
	}))
})

// bundleDetail shows the skills a bundle loads and its instruction for the agent.
func bundleDetail(b *skillsv1.Bundle) element.Node {
	return scroll(kit.Strong(b.GetName()), kit.Facts(
		kit.Fact{Label: kit.T("Command"), Value: b.GetCommandNote(), Tone: style.Warning},
		kit.Fact{Label: kit.T("Description"), Value: b.GetDescription()},
		kit.Fact{Label: kit.T("Skills"), Value: strings.Join(b.GetSkills(), "\n")},
		kit.Fact{Label: kit.T("Instruction"), Value: b.GetInstruction()},
		kit.Fact{Label: kit.T("File"), Value: b.GetPath()},
	))
}

// bundleDraft is a bundle while the editor changes it.
type bundleDraft struct {
	Name, Description, Instruction string
	Skills                         []string
}

// bundleEditor creates a bundle, or edits the given bundle when it is not nil.
var bundleEditor = component.New(func(c *state.Ctx, was *skillsv1.Bundle) element.Node {
	env := kit.Use(c)
	draft := state.Bind(state.UseState(c, bundleDraft{
		Name: was.GetName(), Description: was.GetDescription(), Instruction: was.GetInstruction(), Skills: was.GetSkills(),
	}))
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	listed := useSkills(c)
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)

	var send func(ctx context.Context, replace bool) error
	send = func(ctx context.Context, replace bool) error {
		d := draft.Get()
		r, err := service(env).SaveBundle(ctx, &skillsv1.SaveBundleRequest{
			Scope: scopeOf(env), Name: d.Name, Skills: d.Skills, Description: d.Description, Instruction: d.Instruction,
			RenameFrom: was.GetSlug(), Overwrite: replace, RequestId: uuid.NewString(),
		})
		if refusal, ok := icebath.RefusalOf(err); ok && refusal.Code == connect.CodeAlreadyExists && !replace {
			env.Confirm(kit.Confirmation{
				Title: kit.T("Replace the other bundle"), Tone: style.Danger,
				Body: refusal.Message + "\n\n" + kit.T("Replace it with this bundle? The other bundle is lost."),
				Run:  func(ctx context.Context) error { return send(ctx, true) },
			})
			return nil
		}
		if err != nil {
			return err
		}
		touch()
		env.Notify(style.Success, kit.T("Saved %s", r.GetBundle().GetName()), kit.Or(r.GetBundle().GetCommandNote(),
			kit.T("Its command is /%s.", r.GetBundle().GetSlug())))
		if shows.Load() {
			env.Back()
		}
		return nil
	}
	saving := kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy, Do: func() {
		if len(draft.Get().Skills) == 0 {
			setFailed(kit.T("A bundle needs at least one skill."))
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := send(env.Life(), false)
			setBusy(false)
			setFailed(kit.Said(err))
		}()
	}}
	var problem element.Node
	switch {
	case busy:
		problem = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
	case failed != "":
		problem = kit.Banner(style.Danger, failed)
	}
	var options []component.Choice[string]
	for _, s := range listed.Value.GetSkills() {
		options = append(options, component.Choice[string]{
			Item: component.Item{ID: s.GetName(), Label: s.GetName(), Description: s.GetDescription()}, Value: s.GetName(),
		})
	}
	// A skill in the bundle that is not installed stays among the options, so that the user can remove it.
	for _, name := range draft.Get().Skills {
		if !slices.ContainsFunc(options, func(o component.Choice[string]) bool { return o.Value == name }) {
			options = append(options, component.Choice[string]{
				Item: component.Item{ID: name, Label: name, Description: kit.T("Not installed")}, Value: name,
			})
		}
	}
	text := func(label, hint string, at func(*bundleDraft) *string) component.TextField {
		return component.TextField{Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: draft.Field(at)}}
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Bundle editor"), Actions: []kit.Action{
		saving, {Label: kit.T("Cancel"), Do: func() { env.Back() }},
	}},
		problem,
		component.Col(component.Props{Key: "fields", Style: kit.Fill}, scroll(
			component.Input(component.InputProps{TextField: text(kit.T("Name"),
				kit.T("The slash command is this name in lowercase with hyphens."), func(d *bundleDraft) *string { return &d.Name })}),
			component.MultiSelect(component.MultiSelectProps[string]{
				Field: component.Field[[]string]{
					Props: component.Props{Label: kit.T("Skills"), Style: style.Style{MaxHeight: 12}},
					Hint:  kit.N(len(draft.Get().Skills), "%d skill selected.", "%d skills selected.", len(draft.Get().Skills)),
					Value: draft.Field(func(d *bundleDraft) *[]string { return &d.Skills }),
				},
				Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: true}},
			}),
			component.Input(component.InputProps{TextField: text(kit.T("Description"),
				kit.T("Shown next to the slash command."), func(d *bundleDraft) *string { return &d.Description })}),
			component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 8, TextField: text(kit.T("Instruction"),
				kit.T("Extra instructions for the agent when these skills load. Optional."),
				func(d *bundleDraft) *string { return &d.Instruction })}),
		)),
	)
})
