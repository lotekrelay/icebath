package views

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	projectsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// projectsView shows the profile's projects with their folders and sessions, the repositories found on disk, and the task boards a
// project takes new tasks from.
func projectsView() View {
	return View{
		Target: "projects", Title: "Projects", About: "Projects and their folders, with the sessions that work in them",
		Group: GroupWorkspace, Words: "project folders repositories repos workspace boards default sessions",
		Render: func(open Open) m.Node { return projectsPage(open) },
	}
}

// projectsVerbs are the /projects verbs that open their dialog when the view's argument starts with one.
var projectsVerbs = []string{"list", "ls", "show", "create", "switch", "use", "rename", "describe", "add", "remove", "rm", "main", "label",
	"bind", "unbind", "archive", "restore", "delete"}

// projectsAsked is the argument the view opens with, split into a /projects verb and the words after it.
type projectsAsked struct {
	// verb is the /projects verb the argument starts with, empty when it starts with another word
	verb string
	// words are the words after the verb
	words []string
}

// projectsRead reads the argument the view opens with: a /projects verb if there is one, then the project and the verb's other words.
func projectsRead(argument string) projectsAsked {
	words := diskCleanupWords(argument)
	if len(words) > 0 {
		for _, verb := range projectsVerbs {
			if strings.EqualFold(words[0], verb) {
				return projectsAsked{verb: verb, words: words[1:]}
			}
		}
	}
	return projectsAsked{words: words}
}

// projectsFind returns the project that a name, a slug or an ID names, nil when no project matches.
func projectsFind(listed *projectsv1.ListResponse, text string) *projectsv1.Project {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	for _, project := range listed.GetProjects() {
		if project.GetId() == text || strings.EqualFold(project.GetSlug(), text) || strings.EqualFold(project.GetName(), text) {
			return project
		}
	}
	return nil
}

// projectsMain returns a project's main folder, the first of its folders.
func projectsMain(project *projectsv1.Project) *projectsv1.Folder {
	if folders := project.GetFolders(); len(folders) > 0 {
		return folders[0]
	}
	return nil
}

// projectsStart starts a session in directory and returns its ID. worktree set to true starts it in its own new git worktree named
// name, and nil leaves that to the profile's setting.
func projectsStart(ctx context.Context, app *core.App, conn core.Conn, directory string, worktree *bool, name string) (string, error) {
	request := &sessionsv1.CreateRequest{Directory: directory, Worktree: worktree, WorktreeName: name, RequestId: uuid.NewString()}
	if client := app.Client(); client != nil {
		if env, err := client.Environment(ctx, ""); err == nil {
			env.Create(request)
		}
	}
	answer, err := sessionsv1connect.NewSessionServiceClient(conn).Create(ctx, request)
	if err != nil {
		return "", err
	}
	return answer.GetSession().GetId(), nil
}

// projectsAbsolute returns a typed folder in the form the server takes: a relative path starts in the session's folder, and an absolute
// path or a path that starts with "~" stays unchanged.
func projectsAbsolute(typed, base string) string {
	typed = strings.TrimSpace(typed)
	if typed == "" || filepath.IsAbs(typed) || strings.HasPrefix(typed, "~") || workspaceWindows(typed) || base == "" {
		return typed
	}
	return filepath.Join(base, typed)
}

// projectsTold tells the user what a project change said beyond its own success: the server's message, and the session's folder when
// the change moved the session.
func projectsTold(app *core.App, w *lang.Language, answer *projectsv1.ChangeResponse) {
	text := strings.TrimSpace(answer.GetMessage())
	if folder := answer.GetFolder(); folder != "" {
		text = strings.TrimSpace(text + " " + w.T("This session works in %s.", folder))
	}
	if text != "" {
		app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Projects"), Text: text, Key: "projects"})
	}
}

// projectsTabProps configure each tab in the projects view.
type projectsTabProps struct {
	// page is the frame with the tabs and the actions every tab has
	page kit.PageProps
	// listed is the profile's projects and task boards, including archived projects
	listed kit.Load[*projectsv1.ListResponse]
	// asked is the argument the view opened with
	asked projectsAsked
	// create opens the form that makes a project, holding name and folders at first
	create func(name string, folders []string)
	// session is the shown session's ID, and folder its folder
	session, folder string
}

// projectsPage draws the projects view's three tabs: the projects with their sessions, the repositories found on disk, and the task
// boards. Every tab makes a project and opens the projects settings.
var projectsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	asked := projectsRead(open.Argument)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	folder := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return diskCleanupFolder(app, s) })
	tab, setTab := m.UseState(c, "projects")
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*projectsv1.ListResponse, error) {
		return projectsv1connect.NewProjectServiceClient(conn).List(ctx, &projectsv1.ListRequest{Archived: true, Session: session})
	}, []string{"projects"}, session)

	create := func(name string, folders []string) {
		if len(folders) == 0 && folder != "" {
			folders = []string{folder}
		}
		boards := []kit.Option{{Value: "", Title: w.T("No task board")}}
		for _, board := range listed.Value.GetBoards() {
			if board.GetProject() == "" {
				boards = append(boards, kit.Option{Value: board.GetSlug(), Title: cmp.Or(board.GetName(), board.GetSlug()), About: board.GetSlug()})
			}
		}
		fields := []kit.Field{
			{Key: "name", Label: w.T("Name"), Hint: w.T("Payments"), Value: name, Needed: true},
			{Key: "folders", Label: w.T("Folders"), Kind: kit.FieldLong, Value: strings.Join(folders, "\n"), Needed: true,
				Help: w.T("One folder per line, with the main folder first. Relative paths start in the session's folder.")},
			{Key: "description", Label: w.T("Purpose"), Hint: w.T("Card payments and their web pages")},
			{Key: "slug", Label: w.T("Short name"), Hint: w.T("Derived from the name"),
				Help: w.T("The lowercase name commands, branches and boards use. It never changes later.")},
			{Key: "board", Label: w.T("Task board"), Kind: kit.FieldChoice, Options: boards},
			{Key: "use", Label: w.T("Start new sessions in it"), Kind: kit.FieldToggle, Value: "false"},
		}
		if session != "" {
			fields = append(fields, kit.Field{Key: "move", Label: w.T("Move this session into it"), Kind: kit.FieldToggle, Value: "false"})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("New project"), Action: w.T("Create"), Close: close,
				About:  w.T("A project groups folders under one name, so its sessions, repositories and task boards stay together."),
				Fields: fields,
				Submit: func(ctx context.Context, values map[string]string) error {
					var paths []string
					for _, line := range strings.Split(values["folders"], "\n") {
						if path := projectsAbsolute(line, folder); path != "" {
							paths = append(paths, path)
						}
					}
					if len(paths) == 0 {
						return errors.New(w.T("Give the project at least one folder."))
					}
					use, move := values["use"] == "true", values["move"] == "true"
					request := &projectsv1.CreateRequest{Name: strings.TrimSpace(values["name"]), Slug: strings.TrimSpace(values["slug"]),
						Description: strings.TrimSpace(values["description"]), Folders: paths, Board: values["board"], Use: use,
						Archived: true, RequestId: uuid.NewString()}
					if use && move {
						request.Session = session
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*projectsv1.ChangeResponse, error) {
						service := projectsv1connect.NewProjectServiceClient(conn)
						made, err := service.Create(ctx, request)
						if err != nil || !move || use {
							return made, err
						}
						return service.Enter(ctx, &projectsv1.EnterRequest{Project: made.GetProject(), Session: session, Archived: true,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					projectsTold(app, w, answer)
					listed.Reload()
					return nil
				}})
		})
	}

	// The create form opens on mount for /projects create.
	m.UseEffect(c, func() m.Cleanup {
		if asked.verb == "create" && len(asked.words) > 0 {
			var folders []string
			for _, word := range asked.words[1:] {
				if !strings.HasPrefix(word, "--") {
					folders = append(folders, projectsAbsolute(word, folder))
				}
			}
			create(asked.words[0], folders)
		}
		return nil
	}, m.OnMount)

	tabs := []kit.Tab{{ID: "projects", Title: w.T("Projects"), Count: len(listed.Value.GetProjects())}, {ID: "repositories", Title: w.T("Repositories")},
		{ID: "boards", Title: w.T("Task boards"), Count: len(listed.Value.GetBoards())}}
	page := kit.PageProps{Title: w.T("Projects"), Close: open.Close, Tabs: tabs, Tab: tab, OnTab: setTab,
		Busy: run.Busy || (listed.Loading && listed.Ready),
		Actions: []kit.Action{
			{Key: "n", Title: w.T("new project"), Run: func() { create("", nil) }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("projects") }},
		}}
	props := projectsTabProps{page: page, listed: listed, asked: asked, create: create, session: session, folder: folder}
	switch tab {
	case "repositories":
		return m.Box(m.Props{Key: "repositories", Style: kit.Fill()}, projectsRepos(props))
	case "boards":
		return m.Box(m.Props{Key: "boards", Style: kit.Fill()}, projectsBoards(props))
	}
	return m.Box(m.Props{Key: "projects", Style: kit.Fill()}, projectsTree(props))
})
