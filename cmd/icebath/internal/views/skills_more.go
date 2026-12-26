package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsEdited lists the built-in skills the user edited, and chooses the skill the user picks among the installed skills.
func skillsEdited(app *core.App, nav kit.Nav, run kit.Run, w *lang.Language, f skillsFrame) {
	run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
		answer, err := skillsv1connect.NewSkillsServiceClient(conn).Modified(ctx, &skillsv1.ModifiedRequest{Scope: f.scope})
		if err != nil {
			return err
		}
		if len(answer.GetNames()) == 0 {
			skillsTell(app, core.ToneInfo, w.T("You have not edited any built-in skill."))
			return nil
		}
		options := make([]kit.Option, 0, len(answer.GetNames()))
		for _, name := range answer.GetNames() {
			options = append(options, kit.Option{Value: name, Title: name, About: w.T("Its changes show beside it, with the reset to undo them.")})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Built-in skills you edited"), Options: options, Close: close,
				Submit: func(_ context.Context, name string) error {
					f.show(skillsTabInstalled, name)
					return nil
				}})
		})
		return nil
	})
}

// skillsSeeding stops or starts adding the built-in skills to the profile. Stopping can also remove the built-in skills the user never
// edited, after the user saw which skills go.
func skillsSeeding(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame) {
	client := func(conn core.Conn) skillsv1connect.SkillsServiceClient {
		return skillsv1connect.NewSkillsServiceClient(conn)
	}
	optOut := func(ctx context.Context, request *skillsv1.OptOutRequest) (*skillsv1.OptOutResponse, error) {
		return core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.OptOutResponse, error) {
			request.Scope = f.scope
			return client(conn).OptOut(ctx, request)
		})
	}
	report := func(answer *skillsv1.OptOutResponse) {
		lines := []string{answer.GetMessage()}
		if removed := answer.GetRemoved(); len(removed) > 0 {
			lines = append(lines, "", "**"+w.T("Removed")+"**", "", "- "+strings.Join(removed, "\n- "))
		}
		if kept := answer.GetKept(); len(kept) > 0 {
			lines = append(lines, "", "**"+w.T("Kept")+"**", "")
			for _, skill := range kept {
				lines = append(lines, "- "+skill.GetName()+": "+skill.GetReason())
			}
		}
		if synced := skillsSynced(w, answer.GetSynced()); len(synced) > 0 {
			lines = append(append(lines, "", "**"+w.T("Built-in skills")+"**", ""), synced...)
		}
		if marker := answer.GetMarker(); marker != "" && answer.GetChanged() {
			lines = append(lines, "", w.T("The setting is kept in %s.", "`"+kit.Tilde(marker)+"`"))
		}
		f.listed.Reload()
		skillsRead(nav, w.T("Built-in skills"), strings.Join(lines, "\n"))
	}
	if f.listed.Value.GetOptedOut() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Re-enable built-in skills"), Action: w.T("Start"), Close: close,
				About:  w.T("This profile gets new built-in skills again when icebath ships them."),
				Fields: []kit.Field{{Key: "sync", Kind: kit.FieldToggle, Value: "true", Label: w.T("Add the built-in skills now")}},
				Submit: func(ctx context.Context, values map[string]string) error {
					answer, err := optOut(ctx, &skillsv1.OptOutRequest{Out: false, Sync: values["sync"] == "true"})
					if err == nil {
						report(answer)
					}
					return err
				}})
		})
		return
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Stop adding built-in skills"), Action: w.T("Stop"), Close: close,
			About:  w.T("This profile stops getting new built-in skills. The built-in skills it has stay unless you remove them here."),
			Fields: []kit.Field{{Key: "remove", Kind: kit.FieldToggle, Value: "false", Label: w.T("Also remove the built-in skills you never edited")}},
			Submit: func(ctx context.Context, values map[string]string) error {
				if values["remove"] != "true" {
					answer, err := optOut(ctx, &skillsv1.OptOutRequest{Out: true})
					if err == nil {
						report(answer)
					}
					return err
				}
				preview, err := optOut(ctx, &skillsv1.OptOutRequest{Out: true, Remove: true, Dry: true})
				if err != nil {
					return err
				}
				detail := w.T("No built-in skill would be removed.")
				if removed := preview.GetRemoved(); len(removed) > 0 {
					detail = w.List(removed...)
				}
				var kept []string
				for _, skill := range preview.GetKept() {
					kept = append(kept, skill.GetName()+": "+strings.TrimSuffix(skill.GetReason(), "."))
				}
				about := w.N(len(preview.GetRemoved()), "This built-in skill is deleted.", "These %d built-in skills are deleted.", len(preview.GetRemoved()))
				if len(kept) > 0 {
					about += " " + w.T("These stay: %s.", strings.Join(kept, ", "))
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop adding built-in skills, and remove the skills you never edited?"), Detail: detail,
						About: about, Action: w.T("Remove"), Danger: true, Close: close,
						Run: func(ctx context.Context) error {
							answer, err := optOut(ctx, &skillsv1.OptOutRequest{Out: true, Remove: true})
							if err == nil {
								report(answer)
							}
							return err
						}})
				})
				return nil
			}})
	})
}

// skillsRepair records the official skills found in the profile as hub installs, or puts their official copies back.
func skillsRepair(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Repair official skills"), Action: w.T("Repair"), Close: close,
			About: w.T("Official skills copied into the profile by hand are recorded as hub installs, so updates reach them."),
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Skill"), Hint: w.T("Every official skill")},
				{Key: "restore", Kind: kit.FieldToggle, Value: "false",
					Label: w.T("Put the official copies back, after moving your copies to a backup folder")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.RepairResponse, error) {
					return skillsv1connect.NewSkillsServiceClient(conn).Repair(ctx, &skillsv1.RepairRequest{Scope: f.scope,
						Name: strings.TrimSpace(values["name"]), Restore: values["restore"] == "true"})
				})
				if err != nil {
					return err
				}
				var lines []string
				if restored := answer.GetRestored(); len(restored) > 0 {
					lines = append(lines, "- "+w.T("Official copies put back: %s", w.List(restored...)))
				}
				if recorded := answer.GetBackfilled(); len(recorded) > 0 {
					lines = append(lines, "- "+w.T("Recorded as hub installs: %s", w.List(recorded...)))
				}
				if moved := answer.GetBackedUp(); len(moved) > 0 {
					lines = append(lines, "- "+w.T("Moved to %s: %s", "`"+kit.Tilde(answer.GetBackupDir())+"`", w.List(moved...)))
				}
				f.listed.Reload()
				if len(lines) == 0 {
					skillsTell(app, core.ToneGood, w.T("Every official skill in this profile is recorded already."))
					return nil
				}
				skillsRead(nav, w.T("Repair official skills"), strings.Join(lines, "\n"))
				return nil
			}})
	})
}

// skillsBulk turns the skills the user marks on, and the skills the user unmarks off, everywhere.
func skillsBulk(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame) {
	var options []kit.Option
	var lit []string
	for _, skill := range f.listed.Value.GetSkills() {
		if skill.GetEssential() {
			continue
		}
		options = append(options, kit.Option{Value: skill.GetName(), Title: skill.GetName(), About: kit.OneLine(skill.GetDescription()),
			Group: cmp.Or(skill.GetCategoryTitle(), w.T("Other"))})
		if skill.GetEnabled() {
			lit = append(lit, skill.GetName())
		}
	}
	slices.SortStableFunc(options, func(a, b kit.Option) int { return strings.Compare(a.Group, b.Group) })
	nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{Title: w.T("Turn skills on or off"), Options: options, Chosen: lit, Action: w.T("Save"), Close: close,
			About: w.T("Marked skills are on everywhere, and the rest are off everywhere. Skills the system prompt needs stay on."),
			Submit: func(ctx context.Context, values []string) error {
				var on, off []string
				for _, option := range options {
					was, wants := slices.Contains(lit, option.Value), slices.Contains(values, option.Value)
					switch {
					case wants && !was:
						on = append(on, option.Value)
					case was && !wants:
						off = append(off, option.Value)
					}
				}
				for _, change := range []struct {
					names   []string
					enabled bool
				}{{on, true}, {off, false}} {
					if len(change.names) == 0 {
						continue
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.ToggleResponse, error) {
						return skillsv1connect.NewSkillsServiceClient(conn).Toggle(ctx, &skillsv1.ToggleRequest{Scope: f.scope, Names: change.names,
							Enabled: change.enabled})
					})
					if err != nil {
						return err
					}
					skillsTell(app, core.ToneGood, answer.GetSaid())
				}
				f.listed.Reload()
				return nil
			}})
	})
}

// skillsRescan reads the profile's skill folders again, and shows which skill and bundle commands came and went.
func skillsRescan(nav kit.Nav, run kit.Run, w *lang.Language, f skillsFrame) {
	run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
		answer, err := skillsv1connect.NewSkillsServiceClient(conn).Reload(ctx, &skillsv1.ReloadRequest{Scope: f.scope})
		if err != nil {
			return err
		}
		var lines []string
		for _, part := range []struct {
			title    string
			commands []*skillsv1.Command
		}{{w.T("New commands"), answer.GetAdded()}, {w.T("Removed commands"), answer.GetRemoved()}} {
			if len(part.commands) == 0 {
				continue
			}
			lines = append(lines, "**"+part.title+"**", "")
			for _, command := range part.commands {
				line := "- `/" + command.GetName() + "`"
				if about := kit.OneLine(command.GetDescription()); about != "" {
					line += " " + about
				}
				lines = append(lines, line)
			}
			lines = append(lines, "")
		}
		if len(lines) == 0 {
			lines = append(lines, w.T("No skill or bundle command came or went."), "")
		}
		lines = append(lines, w.N(answer.GetTotal(), "%d skill or bundle command is available.", "%d skill and bundle commands are available.",
			answer.GetTotal()))
		f.listed.Reload()
		skillsRead(nav, w.T("Skill folders"), strings.Join(lines, "\n"))
		return nil
	})
}
