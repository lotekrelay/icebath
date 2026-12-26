package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	profilev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// profilesView lists the profiles in the settings folder.
func profilesView() View {
	return View{
		Target: "profiles", Also: []string{"profile"}, Title: "Profiles", About: "Switch between profiles, and create, rename or delete a profile",
		Group: GroupSystem, Words: "switch persona account workspace",
		Render: func(open Open) m.Node { return profilesPage(open) },
	}
}

// profilesPage draws every profile in the settings folder with its contents, and switches, makes, renames and deletes profiles.
var profilesPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*profilev1.ListResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
	}, nil)

	create := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("New profile"), Action: w.T("Create"), Close: close,
				About: w.T("A profile has its own settings, providers, keys, sessions and skills."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Hint: w.T("work"), Needed: true},
					{Key: "description", Label: w.T("Purpose"), Hint: w.T("Client projects")},
					{Key: "clone", Label: w.T("Copy settings and skills from %s", link.Reach.Profile), Kind: kit.FieldToggle, Value: "true"},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*profilev1.CreateResponse, error) {
						return profilev1connect.NewProfileServiceClient(conn).Create(ctx, &profilev1.CreateRequest{
							Name: strings.TrimSpace(values["name"]), Description: strings.TrimSpace(values["description"]),
							Clone: values["clone"] == "true", From: link.Reach.Profile, RequestId: uuid.NewString()})
					})
					if err == nil {
						listed.Reload()
					}
					return err
				},
			})
		})
	}

	return kit.Browse(kit.BrowseProps[*profilev1.Profile]{
		Page: kit.PageProps{
			Title: w.T("Profiles"), Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready),
			Note:    w.N(len(listed.Value.GetProfiles()), "%d profile", "%d profiles", len(listed.Value.GetProfiles())),
			Actions: []kit.Action{{Key: "n", Title: w.T("new profile"), Run: create}},
		},
		ID:     "profiles",
		Items:  listed.Value.GetProfiles(),
		Choose: cmp.Or(open.Argument, link.Reach.Profile),
		Empty:  kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No profiles")},
		Row: func(profile *profilev1.Profile) kit.Row {
			row := kit.Row{Key: profile.GetName(), Title: cmp.Or(profile.GetDisplayName(), profile.GetName()), Note: kit.OneLine(profile.GetDescription()),
				Plain: profile.GetName() != link.Reach.Profile, Tone: core.ToneGood}
			switch {
			case profile.GetName() == link.Reach.Profile:
				row.Badge = w.T("in use")
			case profile.GetUnusable() != "":
				row.Dim, row.Badge = true, w.T("unusable")
			case profile.GetDefault():
				row.Badge = w.T("default")
			}
			return row
		},
		Detail: func(profile *profilev1.Profile) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(profile.GetDisplayName(), profile.GetName()), profile.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: profile.GetName(), Code: true},
					{Name: w.T("Model"), Value: strings.TrimSpace(profile.GetProvider() + " " + profile.GetModel())},
					{Name: w.T("Skills"), Value: w.Number(profile.GetSkills())},
					{Name: w.T("Windows"), Value: windows(w, profile.GetWindows())},
					{Name: w.T("Folder"), Value: kit.Tilde(profile.GetPath()), Code: true},
					{Name: w.T("Made from"), Value: strings.TrimSpace(profile.GetDistribution() + " " + profile.GetDistributionVersion())},
					{Name: w.T("Cannot be used"), Value: profile.GetUnusable(), Tone: core.ToneError},
					{Name: w.T("Runs elsewhere"), Value: profile.GetElsewhere(), Tone: core.ToneWarn},
				}),
			)
		},
		Actions: func(profile *profilev1.Profile) []kit.Action {
			name := profile.GetName()
			current := name == link.Reach.Profile
			acts := []kit.Action{{Key: "enter", Title: w.T("switch"), Main: true, Off: off(current, w.T("This window already uses the profile.")),
				Run: func() {
					run.Do(w.T("Profiles"), func(ctx context.Context, _ core.Conn) error { return app.Switch(ctx, name) }, nav.Home)
				}}}
			acts = append(acts, kit.Action{Key: "r", Title: w.T("rename"), Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", name), Value: name, Action: w.T("Rename"), Close: close,
						Submit: func(ctx context.Context, to string) error {
							_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*profilev1.RenameResponse, error) {
								return profilev1connect.NewProfileServiceClient(conn).Rename(ctx, &profilev1.RenameRequest{Old: name,
									New: strings.TrimSpace(to), RequestId: uuid.NewString()})
							})
							if err == nil {
								listed.Reload()
							}
							return err
						}})
				})
			}})
			acts = append(acts, kit.Action{Key: "d", Title: w.T("delete"), Danger: true,
				Off: off(current || profile.GetDefault(), w.T("The profile in use and the default profile cannot be deleted.")),
				Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the profile %s?", name), Danger: true, Action: w.T("Delete"), Close: close,
							About: w.T("Its settings, keys, sessions and skills are deleted with it."),
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*profilev1.DeleteResponse, error) {
									return profilev1connect.NewProfileServiceClient(conn).Delete(ctx, &profilev1.DeleteRequest{Name: name,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									listed.Reload()
								}
								return err
							}})
					})
				}})
			return acts
		},
	})
})

// windows formats how many other windows use a profile, or returns empty when none do.
func windows(w *lang.Language, count int32) string {
	if count <= 0 {
		return ""
	}
	return w.Number(count)
}

// off returns why when cond is true, and nothing otherwise, for an action that cannot run while cond is true.
func off(cond bool, why string) string {
	if cond {
		return why
	}
	return ""
}
