package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsBundlesTab lists the skill bundles, each a slash command that loads several skills at once, and makes, edits, renames and
// deletes them.
var skillsBundlesTab = m.Component(func(c *m.Ctx, f skillsFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	bundles := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*skillsv1.BundlesResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Bundles(ctx, &skillsv1.BundlesRequest{Scope: f.scope})
	}, []string{"skills"}, f.asked.profile)
	installed := map[string]bool{}
	for _, skill := range f.listed.Value.GetSkills() {
		installed[skill.GetName()] = true
	}
	edit := func(bundle *skillsv1.Bundle) { skillsBundleForm(app, nav, w, f, bundle, bundles.Reload) }

	page := f.page
	page.Busy = bundles.Loading && bundles.Ready
	if bundles.Ready {
		page.Note = w.N(len(bundles.Value.GetBundles()), "%d bundle", "%d bundles", len(bundles.Value.GetBundles()))
	}
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("new"), Run: func() { edit(nil) }},
		{Key: "R", Title: w.T("refresh"), Run: bundles.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("skills") }},
	}
	return kit.Browse(kit.BrowseProps[*skillsv1.Bundle]{
		Page: page, ID: "skills-bundles", Items: bundles.Value.GetBundles(), Choose: f.choose,
		Empty: kit.EmptyProps{Loading: !bundles.Ready && bundles.Problem == "", Problem: bundles.Problem, Title: w.T("No bundles yet"),
			About:  w.T("A bundle is one slash command that loads several skills together, with an instruction for the model."),
			Action: &kit.Action{Title: w.T("New bundle"), Run: func() { edit(nil) }}},
		Row: func(bundle *skillsv1.Bundle) kit.Row {
			row := kit.Row{Key: bundle.GetName(), Title: bundle.GetName(), Note: kit.OneLine(bundle.GetDescription()), Badge: "/" + bundle.GetSlug(),
				Tone: core.ToneGood, Find: strings.Join(bundle.GetSkills(), " ")}
			if bundle.GetCommandNote() != "" {
				row.Tone = core.ToneWarn
			}
			return row
		},
		Detail: func(bundle *skillsv1.Bundle) m.Node {
			var present, absent []string
			for _, name := range bundle.GetSkills() {
				if installed[name] {
					present = append(present, name)
				} else {
					absent = append(absent, w.T("%s, which is not installed", name))
				}
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, bundle.GetName(), bundle.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Command"), Value: "/" + bundle.GetSlug(), Code: true},
					{Name: w.T("Command off"), Value: bundle.GetCommandNote(), Tone: core.ToneWarn},
					{Name: w.T("File"), Value: kit.Tilde(bundle.GetPath()), Code: true},
				}),
				kit.Part(th, w.T("Skills it loads"), kit.Items(th, core.ToneGood, present...), kit.Items(th, core.ToneWarn, absent...)),
				kit.Part(th, w.T("Instruction"), kit.Prose(bundle.GetInstruction())),
			)
		},
		Actions: func(bundle *skillsv1.Bundle) []kit.Action {
			name, slug := bundle.GetName(), bundle.GetSlug()
			return []kit.Action{
				{Key: "enter", Title: w.T("use"), Main: true, Off: bundle.GetCommandNote(), Run: func() { nav.Compose("/" + slug + " ") }},
				{Key: "e", Title: w.T("edit"), Run: func() { edit(bundle) }},
				{Key: "r", Title: w.T("rename"), Run: func() { skillsBundleRename(app, nav, w, f, name, bundles.Reload) }},
				{Key: "c", Title: w.T("copy command"), Run: func() {
					clip.Copy("/" + slug)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Skills"), Text: w.T("Copied /%s.", slug), Key: "skills-copy"})
				}},
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the bundle %s?", name), Danger: true, Action: w.T("Delete"), Close: close,
							About: w.T("The command /%s goes away with it. The skills it loads stay installed.", slug),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.DeleteBundleResponse, error) {
									return skillsv1connect.NewSkillsServiceClient(conn).DeleteBundle(ctx, &skillsv1.DeleteBundleRequest{Scope: f.scope,
										Name: name, RequestId: uuid.NewString()})
								})
								if err != nil {
									return err
								}
								skillsTell(app, core.ToneGood, w.T("Deleted the bundle file %s.", kit.Tilde(answer.GetPath())))
								bundles.Reload()
								return nil
							}})
					})
				}},
			}
		},
	})
})

// skillsBundleSave saves a bundle. When another bundle has the same command already, it asks the user whether to replace that bundle.
func skillsBundleSave(ctx context.Context, app *core.App, nav kit.Nav, w *lang.Language, request *skillsv1.SaveBundleRequest, done func()) error {
	save := func(ctx context.Context) error {
		request.RequestId = uuid.NewString()
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.SaveBundleResponse, error) {
			return skillsv1connect.NewSkillsServiceClient(conn).SaveBundle(ctx, request)
		})
		if err != nil {
			return err
		}
		skillsTell(app, core.ToneGood, w.T("Saved the bundle %s. Use it with /%s.", answer.GetBundle().GetName(), answer.GetBundle().GetSlug()))
		done()
		return nil
	}
	err := save(ctx)
	if core.Code(err) != connect.CodeAlreadyExists || request.GetOverwrite() {
		return err
	}
	said := app.Say(err)
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Replace the other bundle?"), Detail: said, Danger: true, Action: w.T("Replace"), Close: close,
			About: w.T("The bundle that has the same command is deleted, and this bundle takes its command."),
			Run: func(ctx context.Context) error {
				request.Overwrite = true
				return save(ctx)
			}})
	})
	return nil
}

// skillsBundleForm asks what a bundle is for and what it tells the model, then which skills it loads, and saves it. bundle is the
// bundle to edit, or nil when the bundle is new.
func skillsBundleForm(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, bundle *skillsv1.Bundle, done func()) {
	title := w.T("New bundle")
	if bundle != nil {
		title = w.T("Edit %s", bundle.GetName())
	}
	var options []kit.Option
	for _, skill := range f.listed.Value.GetSkills() {
		options = append(options, kit.Option{Value: skill.GetName(), Title: skill.GetName(), About: kit.OneLine(skill.GetDescription()),
			Group: cmp.Or(skill.GetCategoryTitle(), w.T("Other"))})
	}
	slices.SortStableFunc(options, func(a, b kit.Option) int { return strings.Compare(a.Group, b.Group) })
	for _, name := range bundle.GetSkills() {
		if !slices.ContainsFunc(options, func(option kit.Option) bool { return option.Value == name }) {
			options = append(options, kit.Option{Value: name, Title: name, Badge: w.T("not installed"), Group: w.T("Not installed")})
		}
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, Action: w.T("Choose skills"), Close: close,
			About: w.T("A bundle loads several skills with one slash command. The command is the name in lower case, with hyphens between the words."),
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Name"), Value: bundle.GetName(), Hint: w.T("Release prep"), Needed: true},
				{Key: "description", Label: w.T("Purpose"), Value: bundle.GetDescription(), Hint: w.T("Get a release ready to ship")},
				{Key: "instruction", Label: w.T("Instruction"), Kind: kit.FieldLong, Value: bundle.GetInstruction(),
					Help: w.T("Sent to the model together with the skills the bundle loads.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				name := strings.TrimSpace(values["name"])
				request := &skillsv1.SaveBundleRequest{Scope: f.scope, Name: name, Description: strings.TrimSpace(values["description"]),
					Instruction: strings.TrimSpace(values["instruction"])}
				if bundle != nil {
					if name == bundle.GetName() {
						request.Overwrite = true
					} else {
						request.RenameFrom = bundle.GetName()
					}
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Many(kit.ManyProps{Title: w.T("Skills for %s", name), Options: options, Chosen: bundle.GetSkills(), Action: w.T("Save"),
						About: w.T("Choose which skills this bundle loads."), Close: close,
						Submit: func(ctx context.Context, chosen []string) error {
							request.Skills = chosen
							return skillsBundleSave(ctx, app, nav, w, request, done)
						}})
				})
				return nil
			}})
	})
}

// skillsBundleRename asks for a bundle's new name and renames it, keeping its skills, its description and its instruction.
func skillsBundleRename(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, name string, done func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", name), Value: name, Action: w.T("Rename"), Close: close,
			About: w.T("The command changes with the name."),
			Submit: func(ctx context.Context, to string) error {
				return skillsBundleSave(ctx, app, nav, w, &skillsv1.SaveBundleRequest{Scope: f.scope, Name: strings.TrimSpace(to), RenameFrom: name}, done)
			}})
	})
}
