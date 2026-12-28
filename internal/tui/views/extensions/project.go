package extensions

import (
	"context"
	"path/filepath"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// projectFolder returns the user's project folder: the chat session's folder, or the program's starting folder if the server runs
// on this computer.
func projectFolder(env *kit.Env) string {
	if folder := env.Session().Folder; folder != "" {
		return folder
	}
	if icebath.SameComputer(env.Client.Reach().Server) {
		return env.Folder
	}
	return ""
}

// projectRow is an extension in the current project, or an extension in another project with a saved decision.
type projectRow struct {
	*extensionsv1.ProjectExtension
	elsewhere bool
}

// projectTab lists the extensions in a project's folder, and the decisions about extensions in other projects.
var projectTab = component.New(func(c *state.Ctx, d desk) element.Node {
	session := kit.UseSession(c)
	typed, setTyped := state.UseState(c, "")
	folder := kit.Or(typed, session.Folder, projectFolder(d.env))
	read := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.ProjectsResponse, error) {
		return d.api().Projects(ctx, &extensionsv1.ProjectsRequest{Profile: d.profile, Folder: folder})
	}, d.profile, folder)
	r := read.Value
	var off, refused element.Node
	if read.Loaded && !r.GetOn() {
		off = kit.Banner(style.Warning, kit.T("This profile does not load project extensions. You can turn them on under \"Settings\"."))
	}
	if n := len(r.GetRefused()); n > 0 {
		refused = kit.Section(kit.T("Left out"), kit.Table(kit.TableProps[*extensionsv1.ProjectRefused]{
			Label: kit.T("Left out"), Items: r.GetRefused(), Key: (*extensionsv1.ProjectRefused).GetDir, Rows: 4,
			Columns: []kit.Column[*extensionsv1.ProjectRefused]{
				{Title: kit.T("Folder"), Width: style.Fr(1), Text: (*extensionsv1.ProjectRefused).GetDir},
				{Title: kit.T("Why"), Width: style.Fr(2), Text: (*extensionsv1.ProjectRefused).GetWhy},
			},
			OnOpen: func(p *extensionsv1.ProjectRefused) { d.env.Show(p.GetDir(), component.Text(p.GetWhy())) },
		}))
	}
	rows := make([]projectRow, 0, len(r.GetExtensions())+len(r.GetAgreed()))
	for _, e := range r.GetExtensions() {
		rows = append(rows, projectRow{e, false})
	}
	for _, e := range r.GetAgreed() {
		rows = append(rows, projectRow{e, true})
	}
	about := kit.T("No folder is selected. These are the project extensions you have allowed or refused.")
	if folder != "" {
		about = kit.T("Extensions in the project at %s. They do not run until you allow them.", kit.Or(r.GetRoot(), folder))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Project extensions"), About: about, Actions: []kit.Action{
		{Label: kit.T("Change folder"), Key: "f", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Project folder"), Label: kit.T("Folder"), Value: folder, Optional: true, Yes: kit.T("Show"),
				Hint:   kit.T("The full path to a folder on the server's computer. Leave it empty to use your session's folder."),
				Submit: func(_ context.Context, path string) error { setTyped(strings.TrimSpace(path)); return nil },
			})
		}},
		{Label: kit.T("Settings"), Key: "s", Do: func() { d.open(kit.SettingsView, "extensions.projects") }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}}, off, kit.Load(read, func(*extensionsv1.ProjectsResponse) element.Node {
		return column(
			kit.Table(kit.TableProps[projectRow]{
				Label: kit.T("Project extensions"), Items: rows, Key: func(e projectRow) string { return e.GetDir() },
				Empty: kit.T("This project does not have any extensions, and you have not allowed or refused any in other projects."),
				Columns: []kit.Column[projectRow]{
					{Title: kit.T("State"), Width: 14, Text: func(e projectRow) string {
						words,
							_ := projectWords(e.GetState())
						return words
					},
						Tone: func(e projectRow) style.Tone { _, tone := projectWords(e.GetState()); return tone }},
					{Title: kit.T("Extension"), Width: style.Fr(2), Text: func(e projectRow) string { return e.GetTitle() }},
					{Title: kit.T("Project"), Width: style.Fr(2), Quiet: true, Text: func(e projectRow) string {
						if e.elsewhere {
							return e.GetRoot()
						}
						return kit.T("This project")
					}},
					{Title: kit.T("Why"), Width: style.Fr(3), Text: func(e projectRow) string { return e.GetWhy() }},
				},
				OnOpen: func(e projectRow) {
					d.env.Push(e.GetTitle(), projectPage(projectProps{desk: d, folder: folderOf(e, folder), ref: e.GetDir(),
						done: read.Reload}))
				},
				Actions: func(e projectRow) []kit.Action {
					return projectActions(d, e.ProjectExtension, folderOf(e, folder), read.Reload)
				},
			}),
			refused)
	}))
})

// folderOf returns the folder to send in a call about a project extension.
func folderOf(e projectRow, folder string) string {
	if e.elsewhere {
		return e.GetRoot()
	}
	return folder
}

// projectActions returns the actions for a project extension.
func projectActions(d desk, e *extensionsv1.ProjectExtension, folder string, done func()) []kit.Action {
	title := e.GetTitle()
	// said shows a toast after a successful change and refreshes the view.
	said := func(err error, words string) error {
		if err == nil {
			d.env.Done(words)
			done()
		}
		return err
	}
	allow := func(on bool) func(ctx context.Context) error {
		words := kit.T("%s is allowed", title)
		if !on {
			words = kit.T("%s is not allowed", title)
		}
		return func(ctx context.Context) error {
			_, err := d.api().AllowProject(ctx, &extensionsv1.ProjectExtensionRequest{Profile: d.profile, Folder: folder, Dir: e.GetDir(),
				On: on})
			return said(err, words)
		}
	}
	turn := func(on bool) func(ctx context.Context) error {
		words := kit.T("%s is on", title)
		if !on {
			words = kit.T("%s is off", title)
		}
		return func(ctx context.Context) error {
			_, err := d.api().TurnProject(ctx, &extensionsv1.TurnProjectRequest{Profile: d.profile, Dir: e.GetDir(), On: on})
			return said(err, words)
		}
	}
	waits := e.GetState() == "waiting" || e.GetState() == "changed"
	question := kit.T("Let %s run in this project's sessions? Your answer applies to its current files, and icebath asks again "+
		"if they change.", title)
	if len(e.GetReview()) > 0 {
		question += "\n\n" + strings.Join(e.GetReview(), "\n")
	}
	return []kit.Action{
		{Label: kit.T("Allow"), Key: "a", Primary: true, Hidden: !waits, Confirm: question, Tone: style.Warning, Run: allow(true)},
		{Label: kit.T("Do not allow"), Key: "n", Hidden: !waits, Run: allow(false)},
		{Label: kit.T("Turn on"), Key: "t", Hidden: e.GetState() != "off", Run: turn(true)},
		{Label: kit.T("Turn off"), Key: "t", Hidden: e.GetState() != "on", Run: turn(false)},
		{Label: kit.T("Forget the decision"), Key: "d", Tone: style.Danger, Hidden: e.GetState() == "waiting",
			Confirm: kit.T("Forget your decision about %s? It does not run until you allow it again.", title),
			Run: func(ctx context.Context) error {
				_, err := d.api().ForgetProject(ctx, &extensionsv1.ProjectExtensionRequest{Profile: d.profile, Folder: folder,
					Dir: e.GetDir()})
				return said(err, kit.T("Decision forgotten"))
			}},
	}
}

type projectProps struct {
	desk
	folder string
	ref    string // The extension's folder or name
	done   func() // Called after the extension changes
}

// projectPage is a project extension's page, with its requested permissions and its settings.
var projectPage = component.New(func(c *state.Ctx, props projectProps) element.Node {
	d := props.desk
	read := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.ProjectsResponse, error) {
		return d.api().Projects(ctx, &extensionsv1.ProjectsRequest{Profile: d.profile, Folder: props.folder})
	}, d.profile, props.folder, props.ref)
	changed := func() {
		read.Reload()
		if props.done != nil {
			props.done()
		}
	}
	return kit.Load(read, func(r *extensionsv1.ProjectsResponse) element.Node {
		var e *extensionsv1.ProjectExtension
		for _, one := range append(r.GetAgreed(), r.GetExtensions()...) {
			if one.GetDir() == props.ref || strings.EqualFold(one.GetName(), props.ref) {
				e = one
			}
		}
		if e == nil {
			return kit.Empty(kit.T("This project does not have an extension named \"%s\".", filepath.Base(props.ref)))
		}
		return projectBody(projectBodyProps{desk: d, extension: e, folder: props.folder, done: changed})
	})
})

type projectBodyProps struct {
	desk
	extension *extensionsv1.ProjectExtension
	folder    string
	done      func()
}

var projectBody = component.New(func(c *state.Ctx, props projectBodyProps) element.Node {
	d, e := props.desk, props.extension
	words, tone := projectWords(e.GetState())
	save := func(ctx context.Context, s *extensionsv1.ProjectSetting, value string) error {
		_, err := d.api().SetProjectSetting(ctx, &extensionsv1.SetProjectSettingRequest{Profile: d.profile, Folder: props.folder,
			Dir: e.GetDir(),
			Key: s.GetKey(), Value: value})
		if err == nil {
			props.done()
		}
		return err
	}
	edit := func(s *extensionsv1.ProjectSetting) {
		d.env.Prompt(kit.Prompt{
			Title: kit.Or(s.GetTitle(), s.GetKey()), Label: kit.T("Value"), Value: s.GetTyped(), Optional: true, Yes: kit.T("Save"),
			Hint:   strings.TrimSpace(s.GetAbout() + " " + kit.T("Leave it empty to restore the default.")),
			Submit: func(ctx context.Context, value string) error { return save(ctx, s, value) },
		})
	}
	var about, replaces, settings element.Node
	if e.GetDescription() != "" {
		about = component.Text(e.GetDescription())
	}
	if e.GetReplaces() {
		replaces = kit.Banner(style.Warning,
			kit.T("In this project's sessions, it replaces the extension with the same name in your profile."))
	}
	if len(e.GetSettings()) > 0 {
		settings = kit.Section(kit.T("Settings"), kit.Table(kit.TableProps[*extensionsv1.ProjectSetting]{
			Label: kit.T("Extension settings"), Items: e.GetSettings(), Key: (*extensionsv1.ProjectSetting).GetKey, Rows: 8,
			OnOpen: edit,
			Columns: []kit.Column[*extensionsv1.ProjectSetting]{
				{Title: kit.T("Setting"), Width: style.Fr(2),
					Text: func(s *extensionsv1.ProjectSetting) string { return kit.Or(s.GetTitle(), s.GetKey()) }},
				{Title: kit.T("Value"), Width: style.Fr(2), Text: (*extensionsv1.ProjectSetting).GetValue},
				{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true, Text: (*extensionsv1.ProjectSetting).GetAbout},
			},
			Actions: func(s *extensionsv1.ProjectSetting) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Edit"), Key: "e", Do: func() { edit(s) }},
					{Label: kit.T("Reset to default"), Key: "x", Hidden: !s.GetKept(),
						Run: func(ctx context.Context) error { return save(ctx, s, "") }},
				}
			},
		}))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("This extension"), Actions: projectActions(d, e, props.folder, props.done)},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(e.GetTitle()), kit.Badge(words, tone),
			kit.Quiet(e.GetVersion())),
		scroll(kit.Quiet(e.GetWhy()), replaces, about,
			sectionOf(kit.T("Requested permissions"), bullets(e.GetReview())),
			settings,
			kit.Section(kit.T("Details"), kit.Facts(
				kit.Fact{Label: kit.T("Running"), Value: yes(e.GetRunning())},
				kit.Fact{Label: kit.T("Folder"), Value: e.GetDir()},
				kit.Fact{Label: kit.T("Project"), Value: e.GetRoot()},
				kit.Fact{Label: kit.T("Name"), Value: e.GetName()},
			))))
})
