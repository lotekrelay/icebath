package profiles

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// launchersProps are the props for launchersTab.
type launchersProps struct {
	listed   kit.Query[*profilev1.AliasesResponse]
	profiles []*profilev1.Profile
	name     string // Launcher to select at first, or its profile
	reload   func()
}

// launchersTab is the table of launchers, the scripts that start the server on a profile.
var launchersTab = component.New(func(c *state.Ctx, props launchersProps) element.Node {
	env := kit.Use(c)
	selected, setSelected := state.UseState(c, "")
	if selected == "" && props.name != "" {
		for _, a := range props.listed.Value.GetAliases() {
			if a.GetAlias() == props.name || a.GetProfile() == props.name {
				selected = a.GetPath()
			}
		}
	}
	if all := props.listed.Value.GetAliases(); selected == "" && len(all) > 0 {
		selected = all[0].GetPath()
	}
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("A launcher is a script on the server's computer. It starts the icebath server for this settings folder on a profile."),
		Actions: []kit.Action{
			{Label: kit.T("New launcher"), Key: "a", Primary: true, Do: func() { addLauncher(env, "", props.profiles, props.reload) }},
			{Label: kit.T("Reload"), Key: "r", Do: props.reload},
		}},
		kit.Load(props.listed, func(r *profilev1.AliasesResponse) element.Node {
			var off element.Node
			if !r.GetOnPath() && r.GetFolder() != "" {
				off = component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
					kit.Banner(style.Warning, kit.T("Shells cannot find the launchers by name because %s is not on their PATH.", r.GetFolder())),
					kit.Buttons(kit.Action{Label: kit.T("Set up PATH"), Do: func() { env.Open(viewPath, "setup") }}))
			}
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, off,
				kit.Table(kit.TableProps[*profilev1.ShellAlias]{
					Label: kit.T("Launchers"), Items: r.GetAliases(), Key: (*profilev1.ShellAlias).GetPath,
					Selected: state.Bind(selected, setSelected), Empty: kit.T("There are no launchers."),
					Columns: []kit.Column[*profilev1.ShellAlias]{
						{Title: kit.T("Launcher"), Width: style.Fr(1), Text: (*profilev1.ShellAlias).GetAlias},
						{Title: kit.T("Starts on"), Width: style.Fr(1), Text: (*profilev1.ShellAlias).GetProfile},
						{Title: kit.T("State"), Width: 18, Text: func(a *profilev1.ShellAlias) string {
							if a.GetOrphan() {
								return kit.T("Profile missing")
							}
							return kit.T("Works")
						}, Tone: func(a *profilev1.ShellAlias) style.Tone {
							if a.GetOrphan() {
								return style.Danger
							}
							return style.Success
						}},
						{Title: kit.T("Script"), Width: style.Fr(3), Quiet: true, Text: (*profilev1.ShellAlias).GetPath},
					},
					Actions: func(a *profilev1.ShellAlias) []kit.Action {
						return []kit.Action{removeLauncher(env, a.GetProfile(), a.GetAlias(), props.reload)}
					},
				}))
		}))
})

// addLauncher asks for a launcher name and creates the launcher. If profile is empty, it asks for the profile as well.
func addLauncher(env *kit.Env, profile string, profiles []*profilev1.Profile, done func()) {
	only := []string{"alias"}
	var choices []kit.Choice
	if profile == "" {
		only = []string{"name", "alias"}
		for _, p := range profiles {
			choices = append(choices, kit.Choice{Value: p.GetName(), Label: title(p)})
		}
	}
	env.Ask(kit.T("New launcher"), kit.FormProps{
		Message: &profilev1.AliasRequest{Name: profile}, Only: only, Yes: kit.T("Create"),
		Labels:  map[string]string{"name": kit.T("Profile"), "alias": kit.T("Launcher name")},
		Choices: map[string][]kit.Choice{"name": choices},
		Hints: map[string]string{
			"name":  kit.T("The launcher starts the server on this profile. If you leave it empty, it uses this window's profile."),
			"alias": kit.T("The command to type in a shell. If you leave it empty, it is the profile's name."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			r, err := service(env).Alias(ctx, m.(*profilev1.AliasRequest))
			if err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Launcher %s", r.GetAlias()), r.GetNote())
			done()
			return nil
		},
	})
}

// removeLauncher returns the action that removes a launcher.
func removeLauncher(env *kit.Env, profile, alias string, done func()) kit.Action {
	return kit.Action{Label: kit.T("Remove launcher"), Key: "l", Tone: style.Danger,
		Confirm: kit.T("Remove the launcher %s? Its script is deleted from the server's computer. The profile stays.", alias),
		Run: func(ctx context.Context) error {
			r, err := service(env).Alias(ctx, &profilev1.AliasRequest{Name: profile, Alias: alias, Remove: true, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Launcher %s", r.GetAlias()), r.GetNote())
			done()
			return nil
		}}
}

// leftovers returns the names with unfinished cleanup, for both deleted and existing profiles.
func leftovers(r *profilev1.ListResponse) []*profilev1.Unfinished {
	all := append([]*profilev1.Unfinished(nil), r.GetUnfinished()...)
	for _, p := range r.GetProfiles() {
		if len(p.GetUnsettled()) > 0 {
			all = append(all, &profilev1.Unfinished{Name: p.GetName(), Unsettled: p.GetUnsettled()})
		}
	}
	return all
}

// cleanupProps are the props for cleanupTab.
type cleanupProps struct {
	listed kit.Query[*profilev1.ListResponse]
	left   []*profilev1.Unfinished
	reload func()
}

// cleanupTab is the table of deletions and renames with unfinished steps.
var cleanupTab = component.New(func(c *state.Ctx, props cleanupProps) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("Deleting or renaming a profile can leave steps unfinished, for example when a program is using a file. You can try them again here."),
		Actions: []kit.Action{
			{Label: kit.T("Clean up a name"), Key: "c", Do: func() {
				env.Prompt(kit.Prompt{Title: kit.T("Clean up a name"), Label: kit.T("Name"), Yes: kit.T("Clean up"),
					Hint:   kit.T("A deleted profile's name, or a renamed profile's old name."),
					Submit: func(ctx context.Context, name string) error { return settle(ctx, env, name, props.reload) }})
			}},
			{Label: kit.T("Reload"), Key: "r", Do: props.reload},
		}},
		kit.Load(props.listed, func(*profilev1.ListResponse) element.Node {
			return kit.Table(kit.TableProps[*profilev1.Unfinished]{
				Label: kit.T("Unfinished cleanup"), Items: props.left, Key: (*profilev1.Unfinished).GetName,
				Empty: kit.T("There is no unfinished cleanup."),
				Columns: []kit.Column[*profilev1.Unfinished]{
					{Title: kit.T("Name"), Width: style.Fr(1), Text: (*profilev1.Unfinished).GetName},
					{Title: kit.T("Remaining steps"), Width: style.Fr(4), Text: func(u *profilev1.Unfinished) string { return joined(u.GetUnsettled()...) }},
				},
				OnOpen: func(u *profilev1.Unfinished) { env.Show(u.GetName(), lines(u.GetUnsettled()...)) },
				Actions: func(u *profilev1.Unfinished) []kit.Action {
					return []kit.Action{settleAction(env, u.GetName(), props.reload)}
				},
			})
		}))
})

// settleAction returns the action that retries the unfinished cleanup for a name.
func settleAction(env *kit.Env, name string, done func()) kit.Action {
	return kit.Action{Label: kit.T("Finish the cleanup"), Key: "u", Primary: true,
		Run: func(ctx context.Context) error { return settle(ctx, env, name, done) }}
}

// settle retries the unfinished cleanup for a name and shows the result.
func settle(ctx context.Context, env *kit.Env, name string, done func()) error {
	r, err := service(env).Settle(ctx, &profilev1.SettleRequest{Name: name, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	switch {
	case r.GetNothing():
		env.Done(kit.T("There is nothing to clean up for %s", name))
	case len(r.GetFailed()) > 0:
		told(env, kit.T("Some of the cleanup failed again"), r.GetDone(), r.GetFailed())
	default:
		told(env, kit.T("The cleanup is finished"), r.GetDone(), nil)
	}
	done()
	return nil
}
