package profiles

import (
	"context"
	"os"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The kinds of sources for a distribution.
const (
	fromAddress = ""
	fromArchive = "archive"
	fromFolder  = "folder"
)

// archives lists the file extensions that the archive picker accepts.
var archives = []string{".gz", ".tgz"}

// source describes a distribution or an archive to install.
type source struct {
	kind    string // fromAddress, fromArchive or fromFolder
	address string // Git address, or folder on the server's computer
	path    string // Archive or folder on this computer
	upload  string // The upload's ID. Empty until the source is sent.
	name    string // Name for the installed profile. Empty means the distribution's name.
}

// installerProps are the props for installer.
type installerProps struct {
	start source
	done  func(name string) // Called with the installed profile's name
}

// installer is the page that installs a distribution as a profile. It shows a preview before it installs anything.
var installer = component.New(func(c *state.Ctx, props installerProps) element.Node {
	env := kit.Use(c)
	from, setFrom := state.UseState(c, props.start)
	plan, setPlan := state.UseState[*profilev1.Plan](c, nil)
	job := useWork(c)
	// A plan is valid only for its own source.
	change := func(next source) {
		if next.kind != from.kind || next.path != from.path {
			next.upload = ""
		}
		setPlan(nil)
		setFrom(next)
	}
	form := state.Bind(from, change)
	ready := from.path != ""
	if from.kind == fromAddress {
		ready = strings.TrimSpace(from.address) != ""
	}
	look := func() {
		if !ready {
			return
		}
		setPlan(nil)
		job.run(kit.T("Reading the distribution"), func(ctx context.Context, say func(string)) error {
			now := from
			request := &profilev1.PlanRequest{Name: strings.TrimSpace(now.name)}
			if now.kind == fromAddress {
				request.Source = strings.TrimSpace(now.address)
			} else {
				if now.upload == "" {
					sent, err := send(ctx, env, now, say)
					if err != nil {
						return err
					}
					now.upload = sent
					setFrom(now)
					say(kit.T("Reading the distribution"))
				}
				request.Upload = now.upload
			}
			r, err := service(env).Plan(ctx, request)
			if err != nil {
				return err
			}
			setPlan(r.GetPlan())
			return nil
		})
	}
	install := kit.Action{Label: kit.T("Install"), Key: "ctrl+s", Global: true, Primary: plan != nil, Disabled: plan == nil || job.busy != "",
		Do: func() {
			job.run(kit.T("Installing"), func(ctx context.Context, _ func(string)) error {
				request := &profilev1.InstallRequest{
					Name: strings.TrimSpace(from.name), Force: plan.GetExisting(), Upload: from.upload, RequestId: uuid.NewString(),
				}
				if from.kind == fromAddress {
					request.Source = strings.TrimSpace(from.address)
				}
				r, err := service(env).Install(ctx, request)
				if err != nil {
					return err
				}
				props.done(r.GetPlan().GetManifest().GetName())
				installed(env, r.GetPlan())
				return nil
			})
		}}
	if plan.GetExisting() {
		install.Tone = style.Danger
		install.Confirm = kit.T("Install over the profile %s? This replaces the distribution's files. Keys, sessions and memory stay.",
			plan.GetManifest().GetName())
	}
	var where element.Node
	switch from.kind {
	case fromAddress:
		where = component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Address"), AutoFocus: true},
				Hint:  kit.T("A git address, owner/repository on GitHub, or a folder on the server's computer."),
				Value: form.Field(func(s *source) *string { return &s.address }),
			},
			OnSubmit: func(string) { look() },
		}})
	default:
		where = withPick(kit.T("On this computer"), kit.T("It is sent to the server, which deletes it within an hour."), kit.T("Choose"),
			form.Field(func(s *source) *string { return &s.path }), func() {
				env.PickFile(kit.FilePick{
					Title: kit.T("Distribution"), Folder: from.kind == fromFolder, Extensions: archives,
					Pick: func(_ context.Context, path string) error {
						next := from
						next.path = path
						change(next)
						return nil
					},
				})
			})
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("A distribution is a shared profile with a persona, settings, skills and jobs."),
		Actions: []kit.Action{
			{Label: kit.T("Preview"), Key: "ctrl+o", Global: true, Primary: plan == nil, Disabled: !ready || job.busy != "", Do: look},
			install,
		},
	},
		job.status(),
		scroll(
			choose(kit.T("Install from"), "", form.Field(func(s *source) *string { return &s.kind }),
				option{fromAddress, kit.T("An address, or a folder on the server's computer")},
				option{fromArchive, kit.T("An archive on this computer")},
				option{fromFolder, kit.T("A folder on this computer")}),
			element.Fragment(where).Key("where:"+from.kind),
			input(kit.T("Profile name"), kit.T("If you leave it empty, the profile gets the distribution's name."), "",
				form.Field(func(s *source) *string { return &s.name })),
			planView(plan),
		))
})

// send uploads a source's archive or folder to the server and returns the upload's ID.
func send(ctx context.Context, env *kit.Env, from source, say func(string)) (string, error) {
	path := env.ExpandPath(from.path)
	progress := func(t icebath.Transfer) { say(kit.T("%s sent", kit.Size(float64(t.Bytes)))) }
	if from.kind == fromFolder {
		sent, err := env.Client.UploadDistribution(ctx, path, progress)
		return sent.ID, err
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sent, err := env.Client.UploadProfile(ctx, file, progress)
	return sent.ID, err
}

// planView shows a preview of the install, or nothing if plan is nil.
func planView(plan *profilev1.Plan) element.Node {
	if plan == nil {
		return nil
	}
	m := plan.GetManifest()
	var all []element.Node
	if plan.GetExisting() {
		said := kit.T("The profile %s already exists. Installing replaces the distribution's files in it.", m.GetName())
		if !plan.GetDistribution() {
			said = kit.T("The profile %s already exists and was not installed from a distribution. Installing replaces files in it.", m.GetName())
		}
		all = append(all, kit.Banner(style.Warning, said))
	}
	if plan.GetHasCron() {
		all = append(all, kit.Banner(style.Warning, kit.T("It includes scheduled jobs, which run automatically once you turn them on.")))
	}
	settings := kit.T("Replaced by the distribution's settings")
	if plan.GetPreservesConfig() {
		settings = kit.T("The profile's settings stay")
	}
	return kit.Section(kit.T("Install preview"), stack(all),
		kit.Facts(
			kit.Fact{Label: kit.T("Source"), Value: plan.GetProvenance()},
			kit.Fact{Label: kit.T("Installs to"), Value: plan.GetTarget()},
			kit.Fact{Label: kit.T("Settings"), Value: settings},
		),
		manifestFacts(m), needs(m, true), owned(m))
}

// manifestFacts lists the details in a distribution's manifest.
func manifestFacts(m *profilev1.Manifest) element.Node {
	return kit.Facts(
		kit.Fact{Label: kit.T("Name"), Value: m.GetName()},
		kit.Fact{Label: kit.T("Version"), Value: m.GetVersion()},
		kit.Fact{Label: kit.T("Description"), Value: m.GetDescription()},
		kit.Fact{Label: kit.T("Author"), Value: m.GetAuthor()},
		kit.Fact{Label: kit.T("License"), Value: m.GetLicense()},
		kit.Fact{Label: kit.T("Required icebath version"), Value: m.GetRequires()},
		kit.Fact{Label: kit.T("Installed from"), Value: m.GetSource()},
		kit.Fact{Label: kit.T("Installed"), Value: stamp(m.GetInstalledAt())},
	)
}

// needs lists the variables that a distribution needs. If known is true, it also shows whether they are set, which only a plan reports.
func needs(m *profilev1.Manifest, known bool) element.Node {
	if len(m.GetEnv()) == 0 {
		return nil
	}
	columns := []kit.Column[*profilev1.Requirement]{
		{Title: kit.T("Variable"), Width: style.Fr(2), Text: (*profilev1.Requirement).GetName},
		{Title: kit.T("Needed"), Width: 9, Text: func(r *profilev1.Requirement) string { return yesNo(r.GetRequired()) }},
	}
	if known {
		columns = append(columns, kit.Column[*profilev1.Requirement]{Title: kit.T("Set"), Width: 6,
			Text: func(r *profilev1.Requirement) string { return yesNo(r.GetSet()) },
			Tone: func(r *profilev1.Requirement) style.Tone {
				switch {
				case r.GetSet():
					return style.Success
				case r.GetRequired():
					return style.Danger
				}
				return style.Neutral
			}})
	}
	columns = append(columns,
		kit.Column[*profilev1.Requirement]{Title: kit.T("Default"), Width: style.Fr(1), Text: (*profilev1.Requirement).GetDefault},
		kit.Column[*profilev1.Requirement]{Title: kit.T("Purpose"), Width: style.Fr(3), Quiet: true,
			Text: (*profilev1.Requirement).GetDescription})
	return kit.Section(kit.T("Environment variables"), kit.Table(kit.TableProps[*profilev1.Requirement]{
		Label: kit.T("Environment variables"), Items: m.GetEnv(), Key: (*profilev1.Requirement).GetName, Columns: columns, Rows: 8,
	}))
}

// owned lists the files that a distribution update replaces.
func owned(m *profilev1.Manifest) element.Node {
	if len(m.GetOwned()) == 0 {
		return nil
	}
	return kit.Section(kit.T("Files replaced by updates"), component.Text(kit.Language().List(m.GetOwned()...)))
}

// unset returns the required variables that are not set.
func unset(m *profilev1.Manifest) []string {
	var all []string
	for _, r := range m.GetEnv() {
		if r.GetRequired() && !r.GetSet() {
			all = append(all, r.GetName())
		}
	}
	return all
}

// installed confirms an install and shows which variables the user still has to set.
func installed(env *kit.Env, plan *profilev1.Plan) {
	m := plan.GetManifest()
	missing := unset(m)
	if len(missing) == 0 {
		env.Notify(style.Success, kit.T("%s is installed", m.GetName()), plan.GetTarget())
		return
	}
	env.Show(kit.T("%s is installed", m.GetName()), component.Col(component.Props{Gap: 1},
		lines(plan.GetTarget()),
		kit.Banner(style.Warning, kit.N(len(missing),
			"It needs the variable %[2]s, which is not set. Switch to the profile, then add it to the profile's keys.",
			"It needs the variables %[2]s, which are not set. Switch to the profile, then add them to the profile's keys.",
			len(missing), kit.Language().List(missing...)))))
}

// planned writes the result of an update to a log.
func planned(log *kit.Log, what string, plan *profilev1.Plan) {
	m := plan.GetManifest()
	log.Say(style.Success, joined(what, m.GetName(), m.GetVersion()))
	log.Line(kit.T("Source: %s", plan.GetProvenance()))
	log.Line(kit.T("Folder: %s", plan.GetTarget()))
	if plan.GetPreservesConfig() {
		log.Line(kit.T("The profile's settings were kept."))
	}
	if missing := unset(m); len(missing) > 0 {
		log.Say(style.Warning, kit.T("Required but not set: %s", kit.Language().List(missing...)))
	}
}

// importerProps are the props for importer.
type importerProps struct {
	done func(name string) // Called with the imported profile's name
}

// importer is the page that creates a profile from an exported archive.
var importer = component.New(func(c *state.Ctx, props importerProps) element.Node {
	env := kit.Use(c)
	from, setFrom := state.UseState(c, source{kind: fromArchive})
	job := useWork(c)
	change := func(next source) {
		if next.path != from.path {
			next.upload = ""
		}
		setFrom(next)
	}
	form := state.Bind(from, change)
	take := func() {
		job.run(kit.T("Sending the archive"), func(ctx context.Context, say func(string)) error {
			now := from
			if now.upload == "" {
				sent, err := send(ctx, env, now, say)
				if err != nil {
					return err
				}
				// The server refuses a name that already exists. Keeping the upload means a retry does not send the archive again.
				now.upload = sent
				setFrom(now)
			}
			say(kit.T("Creating the profile"))
			r, err := service(env).Import(ctx, &profilev1.ImportRequest{
				Upload: now.upload, Name: strings.TrimSpace(now.name), RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			props.done(r.GetName())
			env.Notify(style.Success, kit.T("%s is imported", r.GetName()), r.GetPath())
			return nil
		})
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Create a profile from an exported archive. Archives do not include credentials, so set its keys and sign in afterwards."),
		Actions: []kit.Action{{Label: kit.T("Import"), Key: "ctrl+s", Global: true, Primary: true,
			Disabled: from.path == "" || job.busy != "", Do: take}},
	},
		job.status(),
		scroll(
			withPick(kit.T("Archive on this computer"), kit.T("A file that ends in .tar.gz."), kit.T("Choose"),
				form.Field(func(s *source) *string { return &s.path }), func() {
					env.PickFile(kit.FilePick{Title: kit.T("Profile archive"), Extensions: archives, Pick: func(_ context.Context, path string) error {
						next := from
						next.path = path
						change(next)
						return nil
					}})
				}),
			input(kit.T("Profile name"), kit.T("If you leave it empty, the profile gets the name in the archive."), "",
				form.Field(func(s *source) *string { return &s.name })),
		))
})
