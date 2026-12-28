package skills

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"google.golang.org/protobuf/proto"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// hubbedTab lists the skills that came from the hub with the results of the last update check.
var hubbedTab = component.New(func(c *state.Ctx, r *skillsv1.ListResponse) element.Node {
	env := kit.Use(c)
	checked, setChecked := state.UseState(c, map[string]*skillsv1.UpdateCheck(nil))
	checking, setChecking := state.UseState(c, false)
	var skills []*skillsv1.Skill
	var installed []string
	for _, s := range r.GetSkills() {
		if s.GetSource() == "hub" {
			skills, installed = append(skills, s), append(installed, s.GetName())
		}
	}
	status := func(s *skillsv1.Skill) (string, style.Tone) { return updateWords(checked[s.GetName()].GetStatus()) }
	var busy element.Node
	if checking {
		busy = kit.Loading(kit.T("Looking for updates"))
	}
	none := len(skills) == 0
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Skills installed from the hub. Export the list to install them in another profile or on another computer."),
		Actions: []kit.Action{
			{Label: kit.T("Check for updates"), Key: "c", Disabled: none || checking, Run: func(ctx context.Context) error {
				setChecking(true)
				defer setChecking(false)
				answer, err := service(env).Check(ctx, &skillsv1.CheckRequest{Scope: scopeOf(env)})
				if err != nil {
					return err
				}
				found, waiting := map[string]*skillsv1.UpdateCheck{}, 0
				for _, k := range answer.GetSkills() {
					found[k.GetName()] = k
					if k.GetStatus() == "update_available" {
						waiting++
					}
				}
				setChecked(found)
				env.Notify(style.Success, kit.T("Checked for updates"), kit.N(waiting, "%d skill has an update.", "%d skills have an update.", waiting))
				return nil
			}},
			{Label: kit.T("Update all"), Key: "a", Disabled: none, Do: func() { update(env, "") }},
			{Label: kit.T("Scan"), Key: "s", Disabled: none, Do: func() { audit(env, "", installed) }},
			{Label: kit.T("Export the list"), Key: "x", Run: func(ctx context.Context) error { return export(ctx, env) }},
			{Label: kit.T("Import a list"), Key: "i", Do: func() { importList(env) }},
		},
	},
		busy,
		component.Col(component.Props{Key: "hubbed", Style: kit.Fill}, kit.Table(kit.TableProps[*skillsv1.Skill]{
			Label: kit.T("Skills from the hub"), Items: skills, Key: (*skillsv1.Skill).GetName, Filter: len(skills) > 8,
			Empty:  kit.T("No skills are installed from the hub. Open \"Hub\" to find some."),
			OnOpen: func(s *skillsv1.Skill) { env.Push(s.GetName(), pushedSkill(s.GetName())) },
			Columns: []kit.Column[*skillsv1.Skill]{
				{Title: kit.T("Skill"), Width: style.Fr(2), Text: (*skillsv1.Skill).GetName},
				{Title: kit.T("Trust"), Width: 10, Text: func(s *skillsv1.Skill) string { return first(trustWords(s.GetTrust())) },
					Tone: func(s *skillsv1.Skill) style.Tone { return second(trustWords(s.GetTrust())) }},
				{Title: kit.T("Update"), Width: 14, Text: func(s *skillsv1.Skill) string { return first(status(s)) },
					Tone: func(s *skillsv1.Skill) style.Tone { return second(status(s)) }},
				{Title: kit.T("Installed from"), Width: style.Fr(2), Quiet: true,
					Text: func(s *skillsv1.Skill) string { return checked[s.GetName()].GetIdentifier() }},
			},
			Actions: func(s *skillsv1.Skill) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Update"), Key: "u", Do: func() { update(env, s.GetName()) }},
					{Label: kit.T("Uninstall"), Key: "d", Tone: style.Danger,
						Confirm: kit.T("Uninstall %s? This deletes its folder, including your changes.", s.GetName()),
						Run:     func(ctx context.Context) error { return uninstall(ctx, env, s.GetName()) }},
				}
			},
		})),
	)
})

// export opens a page with the list of installed hub skills, which the user can save or copy.
func export(ctx context.Context, env *kit.Env) error {
	r, err := service(env).Export(ctx, &skillsv1.ExportRequest{Scope: scopeOf(env)})
	if err != nil {
		return err
	}
	env.Push(kit.T("Export"), exportPage(r))
	return nil
}

// exportPage shows an exported list, which the user can save to a file on this computer.
var exportPage = component.New(func(c *state.Ctx, r *skillsv1.ExportResponse) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{
		About: kit.T("The list has %s and %s. Use \"Import a list\" to install them somewhere else.",
			kit.N(r.GetSkills(), "%d skill", "%d skills", r.GetSkills()), kit.N(r.GetTaps(), "%d repository", "%d repositories", r.GetTaps())),
		Actions: []kit.Action{
			{Label: kit.T("Save to a file"), Key: "s", Primary: true, Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Save the list"), Label: kit.T("File"), Value: filepath.Join(env.Folder, "icebath-skills.json"), Yes: kit.T("Save"),
					Hint: kit.T("A path on this computer."),
					Submit: func(_ context.Context, path string) error {
						return save(env, env.ExpandPath(path), r.GetSnapshot())
					},
				})
			}},
			{Label: kit.T("Copy"), Key: "y", Do: func() { env.Copy(r.GetSnapshot()) }},
		},
	}, scroll(component.CodeBlock(component.CodeBlockProps{Code: r.GetSnapshot(), Language: "json"})))
})

// save writes text to a new file on this computer, and asks before it replaces an existing file.
func save(env *kit.Env, path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		env.Confirm(kit.Confirmation{
			Title: kit.T("Replace the file"), Tone: style.Danger, Body: kit.T("The file %s already exists. Replace it? Its contents are lost.", path),
			Run: func(context.Context) error {
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					return unsaved(path, err)
				}
				env.Notify(style.Success, kit.T("Saved"), path)
				return nil
			},
		})
		return nil
	}
	if err != nil {
		return unsaved(path, err)
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		return unsaved(path, err)
	}
	env.Notify(style.Success, kit.T("Saved"), path)
	return nil
}

// unsaved returns the error for a file on this computer that could not be written.
func unsaved(path string, err error) error {
	return errors.New(kit.T("The file %s could not be written: %s.", path, reason(err)))
}

// reason returns the operating system's message for a file error, without the call and the path.
func reason(err error) string {
	var at *fs.PathError
	if errors.As(err, &at) {
		return at.Err.Error()
	}
	return err.Error()
}

// importList asks for an exported list on this computer and installs its skills as a task.
func importList(env *kit.Env) {
	env.PickFile(kit.FilePick{Title: kit.T("Import a list"), Extensions: []string{".json"}, Pick: func(_ context.Context, path string) error {
		text, err := os.ReadFile(path)
		if err != nil {
			return errors.New(kit.T("The file %s could not be read: %s.", path, reason(err)))
		}
		importText(env, string(text))
		return nil
	}})
}

// importText asks how to install the skills in a list, and installs them.
func importText(env *kit.Env, text string) {
	env.Ask(kit.T("Import a list"), kit.FormProps{
		Message: &skillsv1.ImportRequest{Snapshot: text}, Only: []string{"yes", "force"}, Yes: kit.T("Import"),
		Labels: map[string]string{"yes": kit.T("Install without asking"), "force": kit.T("Install despite warnings")},
		Hints: map[string]string{
			"yes":   kit.T("Otherwise you decide about each skill after it is scanned."),
			"force": kit.T("Skills rated dangerous by the scan are still refused."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*skillsv1.ImportRequest)
			request.Scope = scopeOf(env)
			var end *skillsv1.ImportResponse
			var log *kit.Log
			env.Task(kit.Task{Title: kit.T("Import a list"), Run: func(ctx context.Context, l *kit.Log) error {
				log = l
				log.Progress(kit.T("Installing the skills in the list"), 0, 0)
				stream, err := service(env).Import(ctx, request)
				if err != nil {
					return err
				}
				err = kit.Each(stream, func(r *skillsv1.ImportResponse) {
					say(log, r.GetLine())
					if r.GetDone() {
						end = r
					}
				})
				touch()
				if end != nil {
					log.Line(kit.T("Skills installed: %s. Repositories added: %s.", kit.Number(end.GetInstalled()), kit.Number(end.GetTaps())))
				}
				return finished(err, end.GetDone(), end.GetOk(), kit.T("Some skills could not be installed: %s.", names(end.GetFailed())))
			}, Done: func(error) {
				if len(end.GetPending()) > 0 {
					review(env, log, end.GetPending())
				}
			}})
			return nil
		},
	})
}
