package profiles

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// pageProps are the props for profilePage.
type pageProps struct {
	name  string // Profile to show. Empty means the window's profile.
	tab   string // Tab to start on
	leave func() // Goes back to the profile list
	home  bool   // The page is the view itself, so it shows a button for the profile list
}

// profilePage shows one profile and all its actions.
var profilePage = component.New(func(c *state.Ctx, props pageProps) element.Node {
	env := kit.Use(c)
	name, setName := state.UseState(c, props.name)
	shown := kit.UseQuery(c, func(ctx context.Context) (*profilev1.ShowResponse, error) {
		return service(env).Show(ctx, &profilev1.ShowRequest{Name: name})
	}, name)
	p := shown.Value.GetProfile()
	actions := []kit.Action{{Label: kit.T("All profiles"), Key: "b", Hidden: !props.home, Do: props.leave}}
	if p != nil {
		actions = append(actions, profileActions(env, p, shown.Reload, func(next string) {
			if next == name {
				shown.Reload()
				return
			}
			setName(next)
		}, props.leave)...)
	}
	actions = append(actions, kit.Action{Label: kit.T("Reload"), Key: "r", Do: shown.Reload})
	return kit.Body(kit.BodyProps{Actions: actions}, kit.Load(shown, func(r *profilev1.ShowResponse) element.Node {
		p := r.GetProfile()
		part := partProps{profile: p, reload: shown.Reload}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			troubles(p),
			kit.Tabs(props.tab,
				kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: overview(p)},
				kit.Tab{ID: tabPersona, Label: kit.T("Persona"), Content: personaTab(p.GetName())},
				kit.Tab{ID: tabOptions, Label: kit.T("Options"), Content: optionsTab(part)},
				kit.Tab{ID: tabDistribution, Label: kit.T("Distribution"), Content: distributionTab(part)},
				kit.Tab{ID: tabExport, Label: kit.T("Export"), Content: exportTab(p.GetName())},
			))
	}))
})

// troubles shows a profile's problems, or nothing if there are no problems.
func troubles(p *profilev1.Profile) element.Node {
	var all []element.Node
	if p.GetUnusable() != "" {
		all = append(all, kit.Banner(style.Danger, p.GetUnusable()))
	}
	if p.GetElsewhere() != "" {
		all = append(all, kit.Banner(style.Warning, p.GetElsewhere()))
	}
	if shared := p.GetShared(); len(shared) > 0 {
		all = append(all, kit.Banner(style.Warning,
			kit.T("It connects to %s with the same credential as the default profile. A bot can belong to only one profile.",
				kit.Language().List(shared...))))
	}
	if n := len(p.GetUnsettled()); n > 0 {
		all = append(all, kit.Banner(style.Warning, kit.N(n, "%d step from an earlier cleanup is unfinished. You can finish it in the Options tab.",
			"%d steps from an earlier cleanup are unfinished. You can finish them in the Options tab.", n)))
	}
	return stack(all)
}

// overview shows the main facts about a profile.
func overview(p *profilev1.Profile) element.Node {
	said, tone := standing(p)
	if said == "-" {
		said = kit.T("Not in use")
	}
	description, generated := p.GetDescription(), ""
	if description == "" {
		description = kit.T("None")
	} else if p.GetDescriptionAuto() {
		generated = kit.T("The helper model wrote this description.")
	}
	windows := kit.T("None")
	if p.GetWindows() > 0 {
		windows = kit.Number(p.GetWindows())
	}
	return scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Profile"), Value: title(p)},
			kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Description"), Value: joined(description, generated)},
			kit.Fact{Label: kit.T("Model"), Value: kit.Or(p.GetModel(), kit.T("None"))},
			kit.Fact{Label: kit.T("Provider"), Value: p.GetProvider()},
			kit.Fact{Label: kit.T("Skills"), Value: kit.Number(p.GetSkills())},
			kit.Fact{Label: kit.T("Folder"), Value: p.GetPath()},
		),
		kit.Facts(
			kit.Fact{Label: kit.T("Start profile"), Value: yesNo(p.GetSticky())},
			kit.Fact{Label: kit.T("Other windows using it"), Value: windows},
			kit.Fact{Label: kit.T("Jobs and chat apps running"), Value: yesNo(p.GetServed())},
			kit.Fact{Label: kit.T("Key file"), Value: yesNo(p.GetHasEnv())},
			kit.Fact{Label: kit.T("Persona"), Value: yesNo(p.GetHasSoul())},
			kit.Fact{Label: kit.T("Launcher"), Value: p.GetAlias()},
			kit.Fact{Label: kit.T("Earlier names"), Value: kit.Language().List(p.GetPreviousNames()...)},
		),
	)
}

// personaTab loads a profile's persona and shows it in an editor.
var personaTab = component.New(func(c *state.Ctx, name string) element.Node {
	env := kit.Use(c)
	version, setVersion := state.UseState(c, 0)
	read := kit.UseQuery(c, func(ctx context.Context) (*profilev1.PersonaResponse, error) {
		return service(env).Persona(ctx, &profilev1.PersonaRequest{Name: name})
	}, name, version)
	return kit.Load(read, func(r *profilev1.PersonaResponse) element.Node {
		return personaEditor(personaProps{name: name, stored: r, again: func() { setVersion(version + 1) }}).
			Key(name + "\x00" + r.GetText())
	})
})

// personaProps are the props for personaEditor.
type personaProps struct {
	name   string
	stored *profilev1.PersonaResponse
	again  func() // Reads the persona from the server again
}

// personaEditor edits the text that describes who the agent is in a profile.
var personaEditor = component.New(func(c *state.Ctx, props personaProps) element.Node {
	env := kit.Use(c)
	text, setText := state.UseState(c, props.stored.GetText())
	job := useWork(c)
	changed := text != props.stored.GetText() || !props.stored.GetExists()
	save := func() {
		job.run(kit.T("Saving"), func(ctx context.Context, _ func(string)) error {
			if _, err := service(env).Persona(ctx, &profilev1.PersonaRequest{Name: props.name, Text: &text}); err != nil {
				return err
			}
			env.Done(kit.T("The persona is saved"))
			props.again()
			return nil
		})
	}
	ask := ""
	if text != props.stored.GetText() {
		ask = kit.T("Discard your changes?")
	}
	about := kit.T("The persona describes who the agent is in this profile. It is saved in %s, and new sessions "+
		"start with it. Press Ctrl+G to open it in your editor.",
		props.stored.GetPath())
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: !changed || job.busy != "", Do: save},
		{Label: kit.T("Reload persona"), Key: "alt+r", Global: true, Confirm: ask, Do: func() {
			setText(props.stored.GetText())
			props.again()
		}},
	}},
		job.status(),
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Persona"), Style: kit.Fill}, Value: state.Bind(text, setText),
				},
				Placeholder: kit.T("This profile has no persona yet. Write it here and save."),
			},
			ExternalEditor: true, OnEditorError: func(err error) { env.Fail(kit.T("Persona"), err) },
		}))
})

// partProps are the props for the tabs that change a profile.
type partProps struct {
	profile *profilev1.Profile
	reload  func()
}

// optionsTab shows a profile's options, its launcher and where it runs.
var optionsTab = component.New(func(c *state.Ctx, props partProps) element.Node {
	env := kit.Use(c)
	p, name := props.profile, props.profile.GetName()
	bundled := kit.Action{Label: kit.T("Install all bundled skills"), Key: "k",
		Confirm: kit.T("Install every skill that comes with icebath into %s?", name)}
	if p.GetBundled() {
		bundled.Label = kit.T("Essential skills only")
		bundled.Confirm = kit.T("Remove all bundled skills from %s except the essential ones? Your own skills stay.", name)
	}
	bundled.Run = func(ctx context.Context) error {
		r, err := service(env).Bundled(ctx, &profilev1.BundledRequest{Name: name, On: !p.GetBundled()})
		if err == nil {
			env.Notify(style.Success, kit.T("Bundled skills"), r.GetNote())
			props.reload()
		}
		return err
	}
	sync := kit.Action{Label: kit.T("Keep imports in sync"), Key: "y",
		Confirm: kit.T("Give %s the same imports from other agents, such as Claude Code and Codex, as %s, and keep them in sync?",
			name, env.Profile())}
	if p.GetSyncImports() {
		sync.Label, sync.Confirm = kit.T("Stop syncing imports"), ""
	}
	sync.Run = func(ctx context.Context) error {
		r, err := service(env).SyncImports(ctx, &profilev1.SyncImportsRequest{Name: name, On: !p.GetSyncImports()})
		if err == nil {
			env.Notify(style.Success, kit.T("Imports from other agents"), r.GetNote())
			props.reload()
		}
		return err
	}
	launcher := kit.Action{Label: kit.T("Create a launcher"), Key: "l", Do: func() { addLauncher(env, name, nil, props.reload) }}
	if p.GetAlias() != "" {
		launcher = removeLauncher(env, name, p.GetAlias(), props.reload)
	}
	settling := settleAction(env, name, props.reload)
	settling.Hidden = len(p.GetUnsettled()) == 0
	skills, imports := kit.T("Essential skills only"), kit.T("Not synced")
	if p.GetBundled() {
		skills = kit.T("All")
	}
	if p.GetSyncImports() {
		imports = kit.T("Kept in sync with their sources")
	}
	where := kit.T("On this server")
	if p.GetElsewhere() != "" {
		where = kit.T("Elsewhere")
	}
	var left element.Node
	if len(p.GetUnsettled()) > 0 {
		left = kit.Section(kit.T("Unfinished cleanup"), lines(p.GetUnsettled()...))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{bundled, sync, launcher, elsewhere(env, p, props.reload), settling}},
		scroll(
			kit.Facts(
				kit.Fact{Label: kit.T("Bundled skills"), Value: skills},
				kit.Fact{Label: kit.T("Imports from other agents"), Value: imports},
				kit.Fact{Label: kit.T("Launcher"), Value: kit.Or(p.GetAlias(), kit.T("None"))},
				kit.Fact{Label: kit.T("Launcher script"), Value: p.GetAliasPath()},
				kit.Fact{Label: kit.T("Runs"), Value: where},
			),
			left,
		))
})

// elsewhere returns the action that marks a profile as run somewhere else by a plugin, or removes that mark.
func elsewhere(env *kit.Env, p *profilev1.Profile, done func()) kit.Action {
	label, yes, tone := kit.T("Runs elsewhere"), kit.T("Stop running it here"), style.Warning
	hint := kit.T("The plugin or extension that runs the profile somewhere else. This server then stops running it.")
	clear := p.GetElsewhere() != ""
	if clear {
		label, yes, tone = kit.T("Run it here again"), kit.T("Run it here"), style.Primary
		hint = kit.T("The plugin or extension that ran the profile. Do this only after it has stopped running the profile.")
	}
	return kit.Action{Label: label, Key: "h", Do: func() {
		env.Ask(label, kit.FormProps{
			Message: &profilev1.ElsewhereRequest{Name: p.GetName(), Clear: clear}, Only: []string{"plugin"}, Yes: yes, Tone: tone,
			Labels: map[string]string{"plugin": kit.T("Plugin")}, Hints: map[string]string{"plugin": hint},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				r, err := service(env).Elsewhere(ctx, m.(*profilev1.ElsewhereRequest))
				if err != nil {
					return err
				}
				said := kit.T("This server runs %s.", p.GetName())
				if r.GetMarked() {
					said = kit.T("%s runs %s, so this server does not run it. The marker file is %s.", r.GetPlugin(), p.GetName(), r.GetPath())
				}
				env.Notify(style.Success, label, said)
				done()
				return nil
			},
		})
	}}
}

// distributionTab shows a profile's distribution and updates it.
var distributionTab = component.New(func(c *state.Ctx, props partProps) element.Node {
	env := kit.Use(c)
	name := props.profile.GetName()
	info := kit.UseQuery(c, func(ctx context.Context) (*profilev1.InfoResponse, error) {
		return service(env).Info(ctx, &profilev1.InfoRequest{Name: name})
	}, name)
	update := kit.Action{Label: kit.T("Update"), Key: "u", Primary: true, Disabled: !info.Value.GetFound(), Do: func() {
		env.Ask(kit.T("Update %s", name), kit.FormProps{
			Message: &profilev1.UpdateRequest{Name: name, RequestId: uuid.NewString()}, Only: []string{"force_config"}, Yes: kit.T("Update"),
			Labels: map[string]string{"force_config": kit.T("Replace the settings as well")},
			Hints: map[string]string{"force_config": kit.T("Replaces the profile's config.yaml with the distribution's version. " +
				"If this is off, your settings stay. Your keys, sessions and memory always stay.")},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				env.Task(kit.Task{Title: kit.T("Update %s", name), Run: func(ctx context.Context, log *kit.Log) error {
					log.Progress(kit.T("Fetching the distribution"), 0, 0)
					r, err := service(env).Update(ctx, m.(*profilev1.UpdateRequest))
					if err != nil {
						return err
					}
					planned(log, kit.T("Updated"), r.GetPlan())
					return nil
				}, Done: func(error) {
					info.Reload()
					props.reload()
				}})
				return nil
			},
		})
	}}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{update}},
		kit.Load(info, func(r *profilev1.InfoResponse) element.Node {
			if !r.GetFound() {
				return kit.Quiet(kit.T("This profile was created here, not installed from a distribution."))
			}
			return scroll(manifestFacts(r.GetManifest()), needs(r.GetManifest(), false), owned(r.GetManifest()))
		}))
})

// exportTab saves a profile's archive on this computer.
var exportTab = component.New(func(c *state.Ctx, name string) element.Node {
	env := kit.Use(c)
	path, setPath := state.UseState(c, "")
	replace, setReplace := state.UseState(c, false)
	hint := kit.T("A folder or a file on this computer.")
	if folders, err := icebath.Folders(icebath.DownloadProfile, ""); err == nil && len(folders) > 0 {
		hint = kit.T("A folder or a file on this computer. If you leave it empty, the archive is saved in %s.", folders[0])
	}
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("The archive has the profile's folder without its credentials, installs, tools and cache. Secrets in its files are masked."),
		Actions: []kit.Action{
			{Label: kit.T("Save the archive"), Key: "x", Primary: true, Do: func() { export(env, name, env.ExpandPath(path), replace) }},
			{Label: kit.T("Choose a folder"), Key: "f", Do: func() {
				env.PickFile(kit.FilePick{Title: kit.T("Folder for the archive"), Folder: true, Pick: func(_ context.Context, picked string) error {
					setPath(picked)
					return nil
				}})
			}},
		}},
		scroll(
			input(kit.T("Save to"), hint, "", state.Bind(path, setPath)),
			toggle(kit.T("Replace an existing file"), "", state.Bind(replace, setReplace)),
		))
})

// export downloads a profile's archive to this computer.
func export(env *kit.Env, name, path string, replace bool) {
	env.Task(kit.Task{Title: kit.T("Export %s", name), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The server is packing the profile"), 0, 0)
		saved, err := env.Client.SaveExport(ctx, name, icebath.SaveOptions{Path: path, Overwrite: replace, Progress: func(t icebath.Transfer) {
			log.Progress(kit.T("%s received", kit.Size(float64(t.Bytes))), 0, 0)
		}})
		if err != nil {
			return err
		}
		log.Say(style.Success, kit.T("The %s archive is saved on this computer.", name))
		log.Line(saved.Path)
		log.Quiet(kit.T("%s, SHA-256 %s", kit.Size(float64(saved.Size)), saved.SHA256))
		return nil
	}})
}
