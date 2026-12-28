package skills

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// builtinTab lists the edited built-in skills and controls whether the profile gets built-in skills at all.
var builtinTab = component.New(func(c *state.Ctx, r *skillsv1.ListResponse) element.Node {
	env := kit.Use(c)
	edited := useAsk(c, func(ctx context.Context) (*skillsv1.ModifiedResponse, error) {
		return service(env).Modified(ctx, &skillsv1.ModifiedRequest{Scope: scopeOf(env)})
	})
	open := func(name string) { env.Push(name, editsPage(name)) }
	standing := kit.Banner(style.Success, kit.T("This profile gets the skills that come with icebath, and their updates."))
	if r.GetOptedOut() {
		standing = kit.Banner(style.Warning, kit.T("This profile does not get the skills that come with icebath, except for the essential skills."))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Stop getting them"), Key: "o", Hidden: r.GetOptedOut(), Do: func() { optOut(env) }},
		{Label: kit.T("Get them again"), Key: "o", Primary: true, Hidden: !r.GetOptedOut(), Do: func() { optIn(env) }},
		{Label: kit.T("Repair official skills"), Key: "p", Do: func() { repair(env) }},
		{Label: kit.T("Publish a skill"), Key: "h", Do: func() { env.Push(kit.T("Publish a skill"), publishPage("")) }},
	}},
		standing,
		kit.Facts(
			kit.Fact{Label: kit.T("Skills folder"), Value: r.GetSkillsDir()},
			kit.Fact{Label: kit.T("Folder for new skills"), Value: r.GetCreateDir()},
			kit.Fact{Label: kit.T("Skills need"), Value: kit.T("%s and %s",
				kit.N(r.GetSecrets(), "%d secret", "%d secrets", r.GetSecrets()), kit.N(r.GetValues(), "%d setting", "%d settings", r.GetValues()))},
		),
		component.Col(component.Props{Key: "edited", Style: kit.Fill}, kit.Load(edited, func(m *skillsv1.ModifiedResponse) element.Node {
			return kit.Table(kit.TableProps[string]{
				Label: kit.T("Edited built-in skills"), Items: m.GetNames(), Key: func(name string) string { return name },
				Empty:   kit.T("You have not edited any built-in skills. An edited skill keeps your text and does not get updates."),
				Columns: []kit.Column[string]{{Title: kit.T("Edited, so updates skip them"), Text: func(name string) string { return name }}},
				OnOpen:  open,
				Actions: func(name string) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Show edits"), Key: "e", Do: func() { open(name) }},
						{Label: kit.T("Reset"), Key: "x", Do: func() { reset(env, name) }},
					}
				},
			})
		})),
	)
})

// optOut asks whether to keep or remove the installed built-in skills, and stops the profile from getting them. Before it removes
// any, it asks the server which skills would be removed and lists them on a page with the confirmation.
func optOut(env *kit.Env) {
	title := kit.T("Stop getting built-in skills")
	env.Choose(kit.Choosing{Title: title, Options: []kit.Choice{
		{Value: "keep", Label: kit.T("Keep the installed skills"), About: kit.T("New skills and updates stop.")},
		{Value: "remove", Label: kit.T("Remove them too"), About: kit.T("Skills you have edited stay.")},
	}, Pick: func(ctx context.Context, how string) error {
		if how == "keep" {
			return opt(ctx, env, title, &skillsv1.OptOutRequest{Out: true})
		}
		dry, err := service(env).OptOut(ctx, &skillsv1.OptOutRequest{Scope: scopeOf(env), Out: true, Remove: true, Dry: true})
		if err != nil {
			return err
		}
		fates := make([]fate, 0, len(dry.GetRemoved())+len(dry.GetKept()))
		for _, name := range dry.GetRemoved() {
			fates = append(fates, fate{name: name, what: kit.T("Deleted"), tone: style.Danger})
		}
		for _, k := range dry.GetKept() {
			fates = append(fates, fate{name: k.GetName(), what: kit.T("Stays"), why: k.GetReason(), tone: style.Success})
		}
		n := len(dry.GetRemoved())
		env.Push(title, fatesPage(fatesProps{
			about: kit.T("This is what happens to the built-in skills when this profile stops getting them. Nothing has changed yet."), fates: fates,
			action: kit.Action{Label: kit.T("Stop and delete"), Key: "d", Tone: style.Danger, Primary: true,
				Confirm: kit.N(n, "Stop getting built-in skills, and delete the %d skill you have not edited?",
					"Stop getting built-in skills, and delete the %d skills you have not edited?", n),
				Run: func(ctx context.Context) error {
					err := opt(ctx, env, title, &skillsv1.OptOutRequest{Out: true, Remove: true})
					if err == nil {
						env.Back()
					}
					return err
				}},
		}))
		return nil
	}})
}

// optIn asks when to copy the built-in skills, and lets the profile get them again.
func optIn(env *kit.Env) {
	title := kit.T("Get built-in skills again")
	env.Choose(kit.Choosing{Title: title, Options: []kit.Choice{
		{Value: "sync", Label: kit.T("Copy them right away")},
		{Value: "later", Label: kit.T("With the next update")},
	}, Pick: func(ctx context.Context, how string) error {
		return opt(ctx, env, title, &skillsv1.OptOutRequest{Sync: how == "sync"})
	}})
}

// opt changes whether the profile gets the built-in skills, and shows the result.
func opt(ctx context.Context, env *kit.Env, title string, request *skillsv1.OptOutRequest) error {
	request.Scope = scopeOf(env)
	r, err := service(env).OptOut(ctx, request)
	if err != nil {
		return err
	}
	touch()
	told(env, title, r.GetMessage(), append([]kit.Fact{
		{Label: kit.T("Removed"), Value: names(r.GetRemoved())},
		{Label: kit.T("Kept"), Value: keptWords(r.GetKept())},
	}, syncFacts(r.GetSynced())...))
	return nil
}

// keptWords lists each kept skill with its reason, one per line.
func keptWords(kept []*skillsv1.KeptSkill) string {
	lines := make([]string, len(kept))
	for i, k := range kept {
		lines[i] = k.GetName() + ": " + k.GetReason()
	}
	return strings.Join(lines, "\n")
}

// everyOfficial is the name that selects all optional official skills in a repair.
const everyOfficial = "all"

// repair asks which optional official skills to repair, and shows what was done.
func repair(env *kit.Env) {
	title := kit.T("Repair official skills")
	env.Ask(title, kit.FormProps{
		Message: &skillsv1.RepairRequest{Scope: scopeOf(env)}, Only: []string{"name", "restore"}, Yes: kit.T("Repair"),
		Labels: map[string]string{"name": kit.T("Skill"), "restore": kit.T("Restore the official text")},
		Hints: map[string]string{
			"name":    kit.T("An optional icebath skill. Leave it empty to repair every optional skill in this profile."),
			"restore": kit.T("Copies that differ are moved to a backup folder first. If this is off, the skills are only added to the hub's list so that they get updates."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*skillsv1.RepairRequest)
			if request.GetName() == "" {
				request.Name = everyOfficial
			}
			r, err := service(env).Repair(ctx, request)
			if err != nil {
				return err
			}
			touch()
			said := kit.T("The official skills were repaired.")
			if len(r.GetRestored())+len(r.GetBackfilled())+len(r.GetBackedUp()) == 0 {
				said = kit.T("There was nothing to repair.")
			}
			told(env, title, said, []kit.Fact{
				{Label: kit.T("Restored"), Value: names(r.GetRestored())},
				{Label: kit.T("Added to the hub's list"), Value: names(r.GetBackfilled())},
				{Label: kit.T("Backed up"), Value: names(r.GetBackedUp())},
				{Label: kit.T("Backup folder"), Value: r.GetBackupDir()},
			})
			return nil
		},
	})
}
