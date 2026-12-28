package skills

import (
	"context"
	"errors"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// sourcesTab lists the skill sources besides the registries: GitHub repositories and project folders.
var sourcesTab = component.New(func(c *state.Ctx, r *skillsv1.ListResponse) element.Node {
	env := kit.Use(c)
	listed := useAsk(c, func(ctx context.Context) (*skillsv1.TapsResponse, error) {
		return service(env).Taps(ctx, &skillsv1.TapsRequest{Scope: scopeOf(env)})
	})
	var project element.Node
	if r.GetProject() != "" {
		said, tone := kit.T("The project %s is trusted. Sessions there load %s.", r.GetProject(),
			kit.N(r.GetProjectSkills(), "%d skill", "%d skills", r.GetProjectSkills())), style.Success
		if !r.GetProjectTrusted() {
			said, tone = kit.T("The project %s is not trusted. It has %s.", r.GetProject(),
				kit.N(r.GetProjectSkills(), "%d skill", "%d skills", r.GetProjectSkills())), style.Neutral
		}
		project = kit.Banner(tone, said)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Add a repository"), Key: "a", Primary: true, Do: func() { addTap(env) }},
		{Label: kit.T("Trust this project"), Key: "t", Hidden: r.GetProject() == "" || r.GetProjectTrusted(),
			Confirm: kit.T("Load the skills from %s? The agent follows their instructions, so trust only projects you know.", r.GetProject()),
			Run:     func(ctx context.Context) error { return trust(ctx, env, "", false) }},
		{Label: kit.T("Trust a folder"), Key: "f", Do: func() { trustFolder(env) }},
	}},
		project,
		component.Col(component.Props{Key: "taps", Style: kit.Fill}, kit.Load(listed, func(r *skillsv1.TapsResponse) element.Node {
			return kit.Table(kit.TableProps[*skillsv1.SkillTap]{
				Label: kit.T("Repositories"), Items: r.GetTaps(), Key: (*skillsv1.SkillTap).GetRepo,
				Empty: kit.T("You have not added any repositories. The hub also searches the repositories you add."),
				Columns: []kit.Column[*skillsv1.SkillTap]{
					{Title: kit.T("GitHub repository"), Width: style.Fr(2), Text: (*skillsv1.SkillTap).GetRepo},
					{Title: kit.T("Skills folder"), Width: style.Fr(1), Quiet: true, Text: (*skillsv1.SkillTap).GetPath},
				},
				Actions: func(t *skillsv1.SkillTap) []kit.Action {
					return []kit.Action{{Label: kit.T("Remove the repository"), Key: "d", Tone: style.Danger,
						Confirm: kit.T("Remove %s? The hub will no longer find its skills. Installed skills stay.", t.GetRepo()),
						Run: func(ctx context.Context) error {
							return tap(ctx, env, &skillsv1.TapRequest{Scope: scopeOf(env), Repo: t.GetRepo(), Remove: true})
						}}}
				},
			})
		})),
		component.Col(component.Props{Key: "folders", Style: kit.Fill}, kit.Table(kit.TableProps[string]{
			Label: kit.T("Trusted folders"), Items: r.GetTrusted(), Key: func(folder string) string { return folder },
			Empty:   kit.T("No folders are trusted, so project skills do not load."),
			Columns: []kit.Column[string]{{Title: kit.T("Trusted project folders"), Text: func(folder string) string { return folder }}},
			Actions: func(folder string) []kit.Action {
				return []kit.Action{{Label: kit.T("Stop trusting the folder"), Key: "u", Tone: style.Danger,
					Confirm: kit.T("Stop trusting %s? Its skills will no longer load.", folder),
					Run:     func(ctx context.Context) error { return trust(ctx, env, folder, true) }}}
			},
		})),
	)
})

// addTap asks for a repository to add to the hub's search.
func addTap(env *kit.Env) {
	env.Ask(kit.T("Add a repository"), kit.FormProps{
		Message: &skillsv1.TapRequest{Scope: scopeOf(env)}, Only: []string{"repo", "path"}, Yes: kit.T("Add"),
		Labels: map[string]string{"repo": kit.T("Repository"), "path": kit.T("Folder")},
		Hints: map[string]string{
			"repo": kit.T("A GitHub repository, as owner/name. Anyone with write access to it can offer you skills."),
			"path": kit.T("The folder in the repository that contains the skills. The default is skills/."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error { return tap(ctx, env, m.(*skillsv1.TapRequest)) },
	})
}

// tap adds or removes a repository.
func tap(ctx context.Context, env *kit.Env, request *skillsv1.TapRequest) error {
	r, err := service(env).Tap(ctx, request)
	if err != nil {
		return err
	}
	touch()
	said := kit.T("Added")
	switch {
	case !r.GetChanged() && request.GetRemove():
		said = kit.T("It was not on the list.")
	case !r.GetChanged():
		said = kit.T("It was already on the list.")
	case request.GetRemove():
		said = kit.T("Removed")
	}
	env.Notify(style.Success, request.GetRepo(), said)
	return nil
}

// trustFolder asks for a project folder on the server's computer and trusts it, so that its skills load.
func trustFolder(env *kit.Env) {
	pick := func(ctx context.Context, path string) error { return trust(ctx, env, path, false) }
	if icebath.SameComputer(env.Client.Reach().Server) {
		env.PickFile(kit.FilePick{Title: kit.T("Trust a folder"), Folder: true, Pick: pick})
		return
	}
	env.Prompt(kit.Prompt{
		Title: kit.T("Trust a folder"), Label: kit.T("Folder"), Yes: kit.T("Trust"), Submit: pick,
		Hint: kit.T("The full path to a project folder on the server's computer. The agent follows the instructions in its skills."),
	})
}

// trust trusts a project so that its skills load, or stops trusting it. An empty path means the chat's current project.
func trust(ctx context.Context, env *kit.Env, path string, untrust bool) error {
	r, err := service(env).Trust(ctx, &skillsv1.TrustRequest{Scope: scopeOf(env), Path: path, Untrust: untrust})
	if err != nil {
		return err
	}
	said := r.GetSaid()
	for _, line := range r.GetLines() {
		said = kit.Or(said, line.GetText())
	}
	if !r.GetOk() {
		return errors.New(said)
	}
	touch()
	env.Notify(style.Success, kit.T("Trusted folders"), said)
	return nil
}
