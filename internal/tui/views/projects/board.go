package projects

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// projectPlace is the user's place in the projects view: one of its tabs, or a project's page.
type projectPlace struct {
	tab     string                    // Tab to show
	ref     string                    // Project name, slug or ID. Its page shows instead of the tabs.
	folder  string                    // First folder on the folder tab
	create  *projectsv1.CreateRequest // Initial values for a new project's form. Nil does not open the form.
	archive bool                      // Also list archived projects
}

// Tabs in the projects view.
const (
	tabTree   = "tree"
	tabList   = "list"
	tabBoards = "boards"
	tabRepos  = "repos"
	tabFolder = "folder"
)

// parseProjects reads the /projects argument, which is either a verb with its own arguments or a project name.
func parseProjects(arg string) projectPlace {
	words, given := options(split(arg), "slug", "about", "board", "label")
	if len(words) == 0 {
		return projectPlace{tab: tabTree, archive: has(given, "all")}
	}
	rest := words[1:]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch strings.ToLower(words[0]) {
	case "list", "ls":
		return projectPlace{tab: tabList, archive: has(given, "all")}
	case "create":
		create := &projectsv1.CreateRequest{
			Name: first, Slug: given["slug"], Description: given["about"], Board: given["board"], Use: has(given, "use"),
		}
		if len(rest) > 1 {
			create.Folders = rest[1:]
		}
		return projectPlace{tab: tabTree, create: create}
	case "bind", "unbind":
		return projectPlace{tab: tabBoards}
	case "repos", "repositories":
		return projectPlace{tab: tabRepos}
	case "folder", "locate", "facts":
		return projectPlace{tab: tabFolder, folder: first}
	case "use":
		if first == "" || strings.EqualFold(first, "none") {
			return projectPlace{tab: tabList}
		}
		return projectPlace{tab: tabTree, ref: first}
	case "show", "switch", "rename", "describe", "add", "remove", "rm", "main", "label", "archive", "restore", "delete":
		return projectPlace{tab: tabTree, ref: first}
	}
	return projectPlace{tab: tabTree, ref: strings.Join(words, " ")}
}

// projectService returns a client for the server's projects.
func projectService(env *kit.Env) projectsv1connect.ProjectServiceClient {
	return projectsv1connect.NewProjectServiceClient(env.Conn())
}

// useProjects returns the projects and the task boards. It fetches them again whenever a project changes or the chat's session moves.
func useProjects(c *state.Ctx, archived bool) kit.Query[*projectsv1.ListResponse] {
	env, session := kit.Use(c), kit.UseSession(c)
	signal := useSignal(c, "projects")
	return kit.UseQuery(c, func(ctx context.Context) (*projectsv1.ListResponse, error) {
		return projectService(env).List(ctx, &projectsv1.ListRequest{Archived: archived, Session: session.ID})
	}, archived, session.ID, session.Folder, signal)
}

// projectNamed returns the project with the given ID, slug or name, or nil.
func projectNamed(all []*projectsv1.Project, ref string) *projectsv1.Project {
	for _, p := range all {
		if p.GetId() == ref || p.GetSlug() == ref {
			return p
		}
	}
	for _, p := range all {
		if strings.EqualFold(p.GetName(), ref) || strings.EqualFold(p.GetSlug(), ref) {
			return p
		}
	}
	return nil
}

// projectsView is the projects view. It shows its tabs, or a project's page when the argument is a project.
var projectsView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	place, setPlace := state.UseState(c, parseProjects(arg))
	tree := state.UseMemo(c, func() *treeKept {
		return &treeKept{open: state.NewStore([]string(nil)), selected: state.NewStore("")}
	}, state.OnMount)
	useStart(c, func() {
		if place.create != nil {
			createProject(env, place.create, func() {})
		}
	})
	if place.ref != "" {
		back := kit.Action{Label: kit.T("All projects"), Key: "b", Do: func() { setPlace(projectPlace{tab: tabTree}) }}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true},
			projectPage(projectPageProps{ref: place.ref, leave: func() { setPlace(projectPlace{tab: tabTree}) }}))
	}
	return kit.Body(kit.BodyProps{}, kit.Tabs(place.tab,
		kit.Tab{ID: tabTree, Label: kit.T("Tree"), Content: treeTab(tree)},
		kit.Tab{ID: tabList, Label: kit.T("All projects"), Content: listTab(place.archive)},
		kit.Tab{ID: tabBoards, Label: kit.T("Task boards"), Content: boardsTab()},
		kit.Tab{ID: tabRepos, Label: kit.T("Repositories"), Content: reposTab()},
		kit.Tab{ID: tabFolder, Label: kit.T("This folder"), Content: folderTab(place.folder)},
	))
})

// listTab lists the projects with their details. Archived projects show on request.
var listTab = component.New(func(c *state.Ctx, all bool) element.Node {
	env := kit.Use(c)
	archived, setArchived := state.UseState(c, all)
	listed := useProjects(c, archived)
	toggle := kit.Action{Label: kit.T("Show archived"), Key: "v", Do: func() { setArchived(!archived) }}
	if archived {
		toggle.Label = kit.T("Hide archived")
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("New project"), Key: "a", Primary: true, Do: func() { createProject(env, nil, listed.Reload) }},
		toggle,
		{Label: kit.T("Clear the default project"), Key: "n", Hidden: listed.Value.GetActive() == "",
			Confirm: kit.T("Let new sessions start without a project? The projects themselves do not change."),
			Run:     func(ctx context.Context) error { return useProject(ctx, env, "", "", listed.Reload) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, kit.Load(listed, func(r *projectsv1.ListResponse) element.Node {
		return kit.Table(kit.TableProps[*projectsv1.Project]{
			Label: kit.T("Projects"), Items: r.GetProjects(), Key: (*projectsv1.Project).GetId, Filter: len(r.GetProjects()) > 8,
			Empty:  kit.T("There are no projects yet. Use \"New project\" to group the sessions from related folders."),
			OnOpen: func(p *projectsv1.Project) { openProject(env, p.GetId(), p.GetName()) },
			Actions: func(p *projectsv1.Project) []kit.Action {
				return projectActions(env, r, p, listed.Reload, nil)
			},
			Columns: []kit.Column[*projectsv1.Project]{
				{Title: kit.T("Project"), Width: style.Fr(2), Text: (*projectsv1.Project).GetName},
				{Title: kit.T("Used by"), Width: 18, Text: func(p *projectsv1.Project) string { said, _ := usedAs(r, p); return said },
					Tone: func(p *projectsv1.Project) style.Tone { _, tone := usedAs(r, p); return tone }},
				{Title: kit.T("Main folder"), Width: style.Fr(3), Text: mainFolder},
				{Title: kit.T("Folders"), Width: 10, Align: style.End,
					Text: func(p *projectsv1.Project) string { return kit.Number(len(p.GetFolders())) }},
				{Title: kit.T("About"), Width: style.Fr(2), Quiet: true, Text: (*projectsv1.Project).GetDescription},
			},
		})
	}))
})

// usedAs returns a project's current use and its color.
func usedAs(r *projectsv1.ListResponse, p *projectsv1.Project) (string, style.Tone) {
	switch {
	case p.GetArchived():
		return kit.T("Archived"), style.Warning
	case p.GetId() == r.GetHere() && p.GetId() == r.GetActive():
		return kit.T("This one, default"), style.Primary
	case p.GetId() == r.GetHere():
		return kit.T("This session"), style.Primary
	case p.GetId() == r.GetActive():
		return kit.T("Default"), style.Success
	}
	return "", style.Neutral
}

// mainFolder returns a project's main folder, with a note when the folder is missing.
func mainFolder(p *projectsv1.Project) string {
	if len(p.GetFolders()) == 0 {
		return "-"
	}
	f := p.GetFolders()[0]
	if f.GetMissing() {
		return kit.T("%s (missing)", f.GetPath())
	}
	return f.GetPath()
}

// boardsTab lists the task boards with their projects. A board's new tasks start in its project.
var boardsTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	listed := useProjects(c, true)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("When a board belongs to a project, its new tasks start in the project's main folder."),
		Actions: []kit.Action{
			{Label: kit.T("Open the boards"), Key: "o", Do: func() { env.Open("kanban", "") }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	}, kit.Load(listed, func(r *projectsv1.ListResponse) element.Node {
		return kit.Table(kit.TableProps[*projectsv1.Board]{
			Label: kit.T("Task boards"), Items: r.GetBoards(), Key: (*projectsv1.Board).GetSlug, Empty: kit.T("There are no task boards."),
			OnOpen:  func(b *projectsv1.Board) { bindBoard(env, b, listed.Reload) },
			Actions: func(b *projectsv1.Board) []kit.Action { return boardActions(env, b, listed.Reload) },
			Columns: []kit.Column[*projectsv1.Board]{
				{Title: kit.T("Board"), Width: style.Fr(1), Text: func(b *projectsv1.Board) string { return kit.Or(b.GetName(), b.GetSlug()) }},
				{Title: kit.T("Short name"), Width: 24, Quiet: true, Text: (*projectsv1.Board).GetSlug},
				{Title: kit.T("Project"), Width: style.Fr(1), Text: func(b *projectsv1.Board) string {
					if p := projectNamed(r.GetProjects(), b.GetProject()); p != nil && b.GetProject() != "" {
						return p.GetName()
					}
					return kit.Or(b.GetProject(), "-")
				}},
			},
		})
	}))
})

// boardActions returns the actions for a task board's link to its project.
func boardActions(env *kit.Env, b *projectsv1.Board, reload func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Choose a project"), Key: "e", Do: func() { bindBoard(env, b, reload) }},
		{Label: kit.T("Remove from project"), Key: "d", Hidden: b.GetProject() == "", Run: func(ctx context.Context) error {
			return bind(ctx, env, b.GetSlug(), "", reload)
		}},
	}
}

// bindBoard asks which project a task board belongs to.
func bindBoard(env *kit.Env, b *projectsv1.Board, reload func()) {
	pickProject(env, kit.T("Project for the board %s", kit.Or(b.GetName(), b.GetSlug())), func(ctx context.Context, project string) error {
		return bind(ctx, env, b.GetSlug(), project, reload)
	})
}

// bind links a task board to a project. An empty project removes the link.
func bind(ctx context.Context, env *kit.Env, board, project string, reload func()) error {
	return changed(env, kit.T("Board saved"), reload)(projectService(env).Bind(ctx, &projectsv1.BindRequest{
		Board: board, Project: project, Session: env.Session().ID, Archived: true,
	}))
}

// pickProject lets the user choose a project that is not archived.
func pickProject(env *kit.Env, title string, pick func(ctx context.Context, project string) error) {
	env.PickOption(kit.OptionPick{Title: title, Picks: "project", Pick: func(ctx context.Context, o *configv1.Option) error {
		return pick(ctx, o.GetValue())
	}})
}

// changed returns a function that handles the answer to a project change. It confirms the change in a toast and reloads the view's
// projects.
func changed(env *kit.Env, title string, reload func()) func(*projectsv1.ChangeResponse, error) error {
	return func(r *projectsv1.ChangeResponse, err error) error {
		if err != nil {
			return err
		}
		said := r.GetMessage()
		if said == "" && r.GetFolder() != "" {
			said = kit.T("This session works in %s.", r.GetFolder())
		}
		env.Notify(style.Success, title, said)
		if reload != nil {
			reload()
		}
		return nil
	}
}

// createProject asks for a new project. The form starts with the values in start, if any.
func createProject(env *kit.Env, start *projectsv1.CreateRequest, reload func()) {
	request := &projectsv1.CreateRequest{}
	if start != nil {
		request = proto.CloneOf(start)
	}
	if len(request.GetFolders()) == 0 {
		if folder := workFolder(env, env.Session()); folder != "" {
			request.Folders = []string{folder}
		}
	}
	request.Session, request.Archived = env.Session().ID, true
	env.Go(kit.T("New project"), func(ctx context.Context) error {
		// The boards are fetched first, so that the form can offer them.
		listed, err := projectService(env).List(ctx, &projectsv1.ListRequest{})
		if err != nil {
			return err
		}
		only := []string{"name", "folders", "description", "slug", "use"}
		var boards []kit.Choice
		for _, b := range listed.GetBoards() {
			boards = append(boards, kit.Choice{Value: b.GetSlug(), Label: kit.Or(b.GetName(), b.GetSlug())})
		}
		if len(boards) > 0 {
			only = append(only, "board")
		}
		env.Ask(kit.T("New project"), kit.FormProps{
			Message: request, Only: only, Yes: kit.T("Create"), Choices: map[string][]kit.Choice{"board": boards},
			Labels: map[string]string{
				"name": kit.T("Name"), "slug": kit.T("Short name"), "description": kit.T("About"), "folders": kit.T("Folders"),
				"board": kit.T("Task board"), "use": kit.T("Use it right away"),
			},
			Hints: map[string]string{
				"name":        kit.T("The project's name."),
				"description": kit.T("A short description. The agent sees it when it works in the project."),
				"board":       kit.T("New tasks on this board start in the project's main folder."),
				"slug":        kit.T("Identifies the project in commands and branches, and never changes. If you leave it empty, it is made from the name."),
				"folders":     kit.T("Full paths on the server's computer, one per line. The first is the main folder."),
				"use":         kit.T("New sessions start in the project, and the chat's session moves into it."),
			},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				return changed(env, kit.T("Project created"), reload)(projectService(env).Create(ctx, m.(*projectsv1.CreateRequest)))
			},
		})
		return nil
	})
}
