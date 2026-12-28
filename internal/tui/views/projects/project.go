package projects

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// openProject opens a project's page.
func openProject(env *kit.Env, id, name string) {
	env.Push(name, projectPage(projectPageProps{ref: id, leave: func() { env.Back() }}))
}

// projectActions returns the actions for a project. After the project is deleted, they call leave if it is not nil.
func projectActions(env *kit.Env, r *projectsv1.ListResponse, p *projectsv1.Project, reload, leave func()) []kit.Action {
	client, id, session := projectService(env), p.GetId(), env.Session().ID
	archived := p.GetArchived()
	return []kit.Action{
		{Label: kit.T("Edit"), Key: "e", Do: func() {
			env.Ask(kit.T("Edit %s", p.GetName()), kit.FormProps{
				Message: &projectsv1.ChangeRequest{
					Project: id, Name: proto.String(p.GetName()), Description: proto.String(p.GetDescription()), Session: session, Archived: true,
				},
				Only: []string{"name", "description"}, Lines: []string{"description"}, Yes: kit.T("Save"),
				Labels: map[string]string{"name": kit.T("Name"), "description": kit.T("About")},
				OnSubmit: func(ctx context.Context, m proto.Message) error {
					request := m.(*projectsv1.ChangeRequest)
					// Set the description even when it is empty. The server keeps the old description when the field is not set.
					request.Description = proto.String(request.GetDescription())
					return changed(env, kit.T("Project saved"), reload)(client.Change(ctx, request))
				},
			})
		}},
		{Label: kit.T("Work here"), Key: "m", Hidden: archived || session == "" || r.GetHere() == id, Run: func(ctx context.Context) error {
			return changed(env, kit.T("The session works in %s", p.GetName()), reload)(client.Enter(ctx, &projectsv1.EnterRequest{
				Project: id, Session: session, Archived: true, RequestId: uuid.NewString(),
			}))
		}},
		{Label: kit.T("Make default"), Key: "u", Hidden: archived || r.GetActive() == id, Do: func() { askUse(env, p, reload) }},
		{Label: kit.T("Archive"), Key: "x", Hidden: archived,
			Confirm: kit.T("Archive %s? Until you restore it, its folders do not belong to the project and sessions cannot start in it.", p.GetName()),
			Run: func(ctx context.Context) error {
				return changed(env, kit.T("Project archived"), reload)(client.Archive(ctx, &projectsv1.ArchiveRequest{
					Project: id, Session: session, Archived: true, RequestId: uuid.NewString(),
				}))
			}},
		{Label: kit.T("Restore"), Key: "x", Hidden: !archived, Run: func(ctx context.Context) error {
			return changed(env, kit.T("Project restored"), reload)(client.Archive(ctx, &projectsv1.ArchiveRequest{
				Project: id, Restore: true, Session: session, Archived: true, RequestId: uuid.NewString(),
			}))
		}},
		{Label: kit.T("Delete"), Key: "w", Tone: style.Danger, Hidden: !archived,
			Confirm: kit.T("Delete %s permanently? Its name, description and folder list are lost. The folders and the sessions stay.",
				p.GetName()),
			Run: func(ctx context.Context) error {
				err := changed(env, kit.T("Project deleted"), reload)(client.Delete(ctx, &projectsv1.DeleteRequest{
					Project: id, Session: session, Archived: true, RequestId: uuid.NewString(),
				}))
				if err == nil && leave != nil {
					leave()
				}
				return err
			}},
	}
}

// askUse makes a project the default for new sessions. If the chat has a session, it also asks whether to move that session into the
// project.
func askUse(env *kit.Env, p *projectsv1.Project, reload func()) {
	session := env.Session().ID
	if session == "" {
		env.Go(kit.T("Make default"), func(ctx context.Context) error { return useProject(ctx, env, p.GetId(), "", reload) })
		return
	}
	env.Choose(kit.Choosing{
		Title: kit.T("Use %s for", p.GetName()),
		Options: []kit.Choice{
			{Value: "new", Label: kit.T("New sessions"), About: kit.T("The chat's session does not move.")},
			{Value: "both", Label: kit.T("New sessions and this session"), About: kit.T("The chat's session moves into the project.")},
		},
		Pick: func(ctx context.Context, value string) error {
			if value == "new" {
				session = ""
			}
			return useProject(ctx, env, p.GetId(), session, reload)
		},
	})
}

// useProject makes a project the default for new sessions and moves a session into it. An empty project clears the default, and an
// empty session means that only the default changes.
func useProject(ctx context.Context, env *kit.Env, project, session string, reload func()) error {
	return changed(env, kit.T("Default project saved"), reload)(projectService(env).Use(ctx, &projectsv1.UseRequest{
		Project: project, Session: session, Archived: true, RequestId: uuid.NewString(),
	}))
}

// addFolder asks for a folder to add to a project. The form starts with the given path, which can be empty.
func addFolder(env *kit.Env, project, path string, reload func()) {
	env.Ask(kit.T("Add a folder"), kit.FormProps{
		Message: &projectsv1.FolderRequest{Project: project, Path: path, Session: env.Session().ID, Archived: true},
		Only:    []string{"path", "label", "main"}, Yes: kit.T("Add"),
		Labels: map[string]string{"path": kit.T("Folder"), "label": kit.T("Label"), "main": kit.T("Make it the main folder")},
		Hints: map[string]string{
			"path":  kit.T("The folder's full path on the server's computer."),
			"label": kit.T("The folder's role in the project, such as web. You can leave it empty."),
			"main":  kit.T("Sessions that move into the project work in the main folder."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			return changed(env, kit.T("Folder added"), reload)(projectService(env).AddFolder(ctx, m.(*projectsv1.FolderRequest)))
		},
	})
}

// projectPageProps are projectPage's props.
type projectPageProps struct {
	ref   string // Project ID, slug or name
	leave func() // Goes back to the previous page after the project is deleted
}

// projectPage is a project's page: its details, folders, sessions and task boards.
func projectPage(props projectPageProps) element.Node {
	return element.New(renderProject, props)
}

func renderProject(c *state.Ctx, props projectPageProps) element.Node {
	env := kit.Use(c)
	listed := useProjects(c, true)
	return kit.Load(listed, func(r *projectsv1.ListResponse) element.Node {
		p := projectNamed(r.GetProjects(), props.ref)
		if p == nil {
			return kit.Empty(kit.T("There is no project called \"%s\".", props.ref),
				kit.Action{Label: kit.T("New project"), Key: "a", Do: func() {
					createProject(env, &projectsv1.CreateRequest{Name: props.ref}, listed.Reload)
				}})
		}
		used, tone := usedAs(r, p)
		var boards []*projectsv1.Board
		for _, b := range r.GetBoards() {
			if b.GetProject() == p.GetId() {
				boards = append(boards, b)
			}
		}
		return kit.Body(kit.BodyProps{Group: kit.T("Project"), Actions: projectActions(env, r, p, listed.Reload, props.leave)},
			kit.Facts(
				kit.Fact{Label: kit.T("Project"), Node: component.Row(component.Props{Gap: 1}, kit.Strong(p.GetName()), kit.Badge(used, tone))},
				kit.Fact{Label: kit.T("About"), Value: p.GetDescription()},
				kit.Fact{Label: kit.T("Short name"), Value: p.GetSlug(), Hint: p.GetId()},
				kit.Fact{Label: kit.T("Created"), Value: kit.When(at(p.GetCreated()))},
			),
			kit.Tabs("",
				kit.Tab{ID: "folders", Label: kit.T("Folders"), Badge: kit.Number(len(p.GetFolders())),
					Content: foldersTable(foldersProps{project: p, reload: listed.Reload})},
				kit.Tab{ID: "sessions", Label: kit.T("Sessions"), Content: projectSessions(p.GetId())},
				kit.Tab{ID: "boards", Label: kit.T("Task boards"), Badge: kit.Number(len(boards)),
					Content: projectBoards(projectBoardsProps{project: p, mine: boards, all: r.GetBoards(), reload: listed.Reload})},
			),
		)
	})
}

// foldersProps are foldersTable's props.
type foldersProps struct {
	project *projectsv1.Project
	reload  func()
}

// foldersTable lists a project's folders.
func foldersTable(props foldersProps) element.Node {
	return element.New(renderFolders, props)
}

func renderFolders(c *state.Ctx, props foldersProps) element.Node {
	env, p := kit.Use(c), props.project
	client := projectService(env)
	request := func(path string) *projectsv1.FolderRequest {
		return &projectsv1.FolderRequest{
			Project: p.GetId(), Path: path, Session: env.Session().ID, Archived: true, RequestId: uuid.NewString(),
		}
	}
	main := ""
	if len(p.GetFolders()) > 0 {
		main = p.GetFolders()[0].GetPath()
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Folders"), Actions: []kit.Action{
		{Label: kit.T("Add a folder"), Key: "a", Primary: true, Do: func() { addFolder(env, p.GetId(), "", props.reload) }},
		{Label: kit.T("Browse for a folder"), Key: "f", Hidden: !here(env), Do: func() {
			env.PickFile(kit.FilePick{Title: kit.T("Folder to add"), Folder: true, Start: main, Pick: func(_ context.Context, path string) error {
				addFolder(env, p.GetId(), path, props.reload)
				return nil
			}})
		}},
	}}, kit.Table(kit.TableProps[*projectsv1.Folder]{
		Label: kit.T("Folders"), Items: p.GetFolders(), Key: (*projectsv1.Folder).GetPath, NoSort: true,
		Empty:  kit.T("The project has no folders yet. Sessions belong to the project when they work in one of its folders."),
		OnOpen: func(f *projectsv1.Folder) { env.Open("files", f.GetPath()) },
		Columns: []kit.Column[*projectsv1.Folder]{
			{Title: kit.T("Folder"), Width: style.Fr(1), Text: (*projectsv1.Folder).GetPath},
			{Title: kit.T("Label"), Width: 18, Text: (*projectsv1.Folder).GetLabel},
			{Title: kit.T("State"), Width: 14, Text: func(f *projectsv1.Folder) string {
				switch {
				case f.GetMissing():
					return kit.T("Missing")
				case f.GetPath() == main:
					return kit.T("Main folder")
				}
				return ""
			}, Tone: func(f *projectsv1.Folder) style.Tone {
				if f.GetMissing() {
					return style.Danger
				}
				return style.Success
			}},
		},
		Actions: func(f *projectsv1.Folder) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Show the files"), Key: "o", Disabled: f.GetMissing(), Do: func() { env.Open("files", f.GetPath()) }},
				{Label: kit.T("Make it the main folder"), Key: "t", Hidden: f.GetPath() == main, Run: func(ctx context.Context) error {
					return changed(env, kit.T("Main folder saved"), props.reload)(client.MainFolder(ctx, request(f.GetPath())))
				}},
				{Label: kit.T("Label"), Key: "l", Do: func() {
					env.Prompt(kit.Prompt{
						Title: kit.T("Folder label"), Label: kit.T("Label"), Value: f.GetLabel(), Optional: true, Yes: kit.T("Save"),
						Hint: kit.T("The folder's role in the project, such as web. Leave it empty to remove the label."),
						Submit: func(ctx context.Context, label string) error {
							r := request(f.GetPath())
							r.Label = label
							return changed(env, kit.T("Label saved"), props.reload)(client.Label(ctx, r))
						},
					})
				}},
				{Label: kit.T("About"), Key: "i", Do: func() { env.Push(baseOf(f.GetPath()), folderPage(f.GetPath())) }},
				{Label: kit.T("Remove from project"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Remove %s from the project? The folder stays on the disk, but its sessions leave the project.",
						f.GetPath()),
					Run: func(ctx context.Context) error {
						return changed(env, kit.T("Folder removed"), props.reload)(client.RemoveFolder(ctx, request(f.GetPath())))
					}},
			}
		},
	}))
}

// projectBoardsProps are the props of projectBoards.
type projectBoardsProps struct {
	project   *projectsv1.Project
	mine, all []*projectsv1.Board
	reload    func()
}

// projectBoards lists a project's task boards.
var projectBoards = component.New(func(c *state.Ctx, props projectBoardsProps) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Task boards"), Actions: []kit.Action{
		{Label: kit.T("Add a board"), Key: "a", Primary: true, Disabled: len(props.all) == len(props.mine), Do: func() {
			var free []kit.Choice
			for _, b := range props.all {
				if b.GetProject() != props.project.GetId() {
					about := ""
					if b.GetProject() != "" {
						about = kit.T("This board moves here from another project.")
					}
					free = append(free, kit.Choice{Value: b.GetSlug(), Label: kit.Or(b.GetName(), b.GetSlug()), About: about})
				}
			}
			env.Choose(kit.Choosing{Title: kit.T("Board to add"), Options: free, Pick: func(ctx context.Context, board string) error {
				return bind(ctx, env, board, props.project.GetId(), props.reload)
			}})
		}},
	}}, kit.Table(kit.TableProps[*projectsv1.Board]{
		Label: kit.T("Task boards"), Items: props.mine, Key: (*projectsv1.Board).GetSlug,
		Empty: kit.T("This project has no task boards. When you add a board, its new tasks start in the project's main folder."),
		Columns: []kit.Column[*projectsv1.Board]{
			{Title: kit.T("Board"), Width: style.Fr(1), Text: func(b *projectsv1.Board) string { return kit.Or(b.GetName(), b.GetSlug()) }},
			{Title: kit.T("Short name"), Width: style.Fr(1), Quiet: true, Text: (*projectsv1.Board).GetSlug},
		},
		Actions: func(b *projectsv1.Board) []kit.Action { return boardActions(env, b, props.reload) },
	}))
})

// projectSessions lists a project's sessions, newest first, one page at a time.
var projectSessions = component.New(func(c *state.Ctx, project string) element.Node {
	env := kit.Use(c)
	pages := usePages(c)
	useStart(c, func() { pages.load(project, false) })
	signal := useSessionSignal(c)
	useChange(c, func() { pages.load(project, false) }, signal)
	b := pages.of[project]
	if b.node == nil {
		switch {
		case b.err != nil:
			return kit.Failed(b.err, func() { pages.load(project, false) })
		case b.gone:
			return kit.Empty(kit.T("The project has no sessions yet."))
		}
		return kit.Loading("")
	}
	var above element.Node
	if b.err != nil {
		above = kit.Banner(style.Warning, kit.Said(b.err))
	}
	all := sessionsOf(b.node)
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Sessions"), Actions: []kit.Action{
		{Label: kit.T("Show older sessions"), Key: "n", Hidden: b.node.GetCursor() == "", Disabled: b.busy, Do: func() { pages.load(project, true) }},
	}}, above, kit.Table(kit.TableProps[*sessionsv1.Session]{
		Label: kit.T("Sessions"), Items: all, Key: (*sessionsv1.Session).GetId, Filter: len(all) > 8,
		Empty:  kit.T("The project has no sessions yet."),
		OnOpen: func(s *sessionsv1.Session) { env.OpenSession(s.GetId(), s.GetProfile()) },
		Columns: []kit.Column[*sessionsv1.Session]{
			{Title: kit.T("Session"), Width: style.Fr(3), Text: titleOf},
			{Title: kit.T("Active"), Width: 17, Text: func(s *sessionsv1.Session) string { return kit.Short(at(s.GetUpdated())) }},
			{Title: kit.T("State"), Width: 12, Text: func(s *sessionsv1.Session) string { said, _ := sessionState(s); return said },
				Tone: func(s *sessionsv1.Session) style.Tone { _, tone := sessionState(s); return tone }},
			{Title: kit.T("Branch"), Width: style.Fr(1), Quiet: true, Text: (*sessionsv1.Session).GetGitBranch},
		},
	}))
})

// sessionState returns a one-word state and its color, or an empty string for an ordinary session.
func sessionState(s *sessionsv1.Session) (string, style.Tone) {
	switch {
	case s.GetTurnRunning():
		return kit.T("Working"), style.Success
	case s.GetPinned():
		return kit.T("Pinned"), style.Primary
	case s.GetUnread():
		return kit.T("Unread"), style.Warning
	}
	return "", style.Neutral
}

// sessionsOf returns a project's loaded sessions without duplicates, newest first.
func sessionsOf(n *projectsv1.TreeNode) []*sessionsv1.Session {
	seen := map[string]bool{}
	var all []*sessionsv1.Session
	add := func(sessions []*sessionsv1.Session) {
		for _, s := range sessions {
			if !seen[s.GetId()] {
				seen[s.GetId()] = true
				all = append(all, s)
			}
		}
	}
	add(n.GetShelf())
	add(n.GetPreviews())
	for _, repo := range n.GetRepos() {
		for _, lane := range repo.GetLanes() {
			add(lane.GetSessions())
		}
	}
	slices.SortStableFunc(all, func(a, b *sessionsv1.Session) int { return at(b.GetUpdated()).Compare(at(a.GetUpdated())) })
	return all
}
