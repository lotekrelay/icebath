package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	projectsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The page sizes of a project's sessions: the first page the tree carries, and each page the user asks for after it.
const (
	projectsFirstPage = 5
	projectsMorePage  = 25
)

// projectsRow is one row in the projects tab: a project, one of its sessions, the way to its next sessions, or an archived project.
type projectsRow struct {
	// node is the project's place in the tree, nil when the project is archived
	node *projectsv1.TreeNode
	// project is the profile's explicit project, nil when the project was found in a folder or the row is for the sessions outside projects
	project *projectsv1.Project
	// session is one of the project's sessions
	session *sessionsv1.Session
	// more marks the row that loads the project's next sessions
	more bool
	// group heads the rows that belong together
	group string
}

// projectsPaged holds the pages of sessions loaded after the tree's first page.
type projectsPaged struct {
	// base is the tree the pages extend. A reloaded tree starts without extra pages
	base *projectsv1.TreeResponse
	// rows are the sessions loaded after the first page, by project ID
	rows map[string][]*sessionsv1.Session
	// cursors are the cursors for each project's next page, by project ID, empty after the last page
	cursors map[string]string
}

// projectsHere is what the server found in the chosen project's main folder.
type projectsHere struct {
	// folder is the folder looked at
	folder string
	// facts are the project markers found there, and located the project and the branch the folder belongs to
	facts   *projectsv1.FactsResponse
	located *projectsv1.LocateResponse
}

// projectsKey returns a row's key in the projects tab.
func projectsKey(row projectsRow) string {
	id := row.node.GetId()
	if id == "" {
		id = row.project.GetId()
	}
	switch {
	case row.more:
		return "more:" + id
	case row.session != nil:
		return "session:" + id + ":" + row.session.GetId()
	}
	return "project:" + id
}

// projectsTime returns a timestamp's time, and the zero time when at is nil.
func projectsTime(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// projectsTree draws the profile's projects as a tree: each project with its newest sessions, its pinned and running sessions and the
// way to load its next page of sessions, then the archived projects. It starts sessions in a project's folders, moves sessions between
// projects, pins, renames, archives and deletes sessions, and makes, changes, archives, restores and deletes projects, with their
// folders, labels, main folders, task boards and the default project for new sessions.
var projectsTree = m.Component(func(c *m.Ctx, p projectsTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	sessions := m.UseStore(c, app.Sessions)
	service := func(conn core.Conn) projectsv1connect.ProjectServiceClient {
		return projectsv1connect.NewProjectServiceClient(conn)
	}
	var pinned, known []string
	for _, row := range sessions.Rows {
		known = append(known, row.GetId())
		if row.GetPinned() {
			pinned = append(pinned, row.GetId())
		}
	}
	slices.Sort(pinned)
	slices.Sort(known)
	tree := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*projectsv1.TreeResponse, error) {
		page := int32(projectsFirstPage)
		return service(conn).Tree(ctx, &projectsv1.TreeRequest{Page: &page, Pinned: pinned})
	}, []string{"projects"}, strings.Join(pinned, ","), strings.Join(known, ","))
	paged, setPaged := m.UseUpdater(c, projectsPaged{})
	if paged.base != tree.Value {
		paged = projectsPaged{}
	}
	listed := p.listed.Value
	active := cmp.Or(tree.Value.GetActive(), listed.GetActive())
	reread := func() {
		p.listed.Reload()
		tree.Reload()
	}

	chosen, setChosen := m.UseState(c, "")
	settled := m.UseDebounce(c, chosen, 200*time.Millisecond)
	here := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (projectsHere, error) {
		if settled == "" {
			return projectsHere{}, nil
		}
		client := service(conn)
		facts, err := client.Facts(ctx, &projectsv1.FactsRequest{Folder: settled})
		if err != nil {
			return projectsHere{}, err
		}
		located, err := client.Locate(ctx, &projectsv1.LocateRequest{Folder: settled})
		return projectsHere{folder: settled, facts: facts, located: located}, err
	}, nil, settled)

	cursorOf := func(node *projectsv1.TreeNode) string {
		if cursor, ok := paged.cursors[node.GetId()]; ok {
			return cursor
		}
		return node.GetCursor()
	}
	more := func(node *projectsv1.TreeNode) {
		id, cursor, base := node.GetId(), cursorOf(node), tree.Value
		size := int32(projectsMorePage)
		run.Do(w.T("Projects"), func(ctx context.Context, conn core.Conn) error {
			answer, err := service(conn).Sessions(ctx, &projectsv1.SessionsRequest{Project: id, Page: &size, Cursor: cursor, Pinned: pinned})
			if core.Code(err) == connect.CodeInvalidArgument {
				tree.Reload()
			}
			if err != nil {
				return err
			}
			got := answer.GetProject()
			setPaged(func(was projectsPaged) projectsPaged {
				next := projectsPaged{base: base, rows: map[string][]*sessionsv1.Session{}, cursors: map[string]string{}}
				if was.base == base {
					for key, rows := range was.rows {
						next.rows[key] = rows
					}
					for key, cursor := range was.cursors {
						next.cursors[key] = cursor
					}
				}
				next.rows[id] = append(append([]*sessionsv1.Session(nil), next.rows[id]...), got.GetPreviews()...)
				next.cursors[id] = got.GetCursor()
				return next
			})
			return nil
		})
	}

	byID := map[string]*projectsv1.Project{}
	for _, project := range listed.GetProjects() {
		byID[project.GetId()] = project
	}
	var home, explicit, found, archived []projectsRow
	shown := map[string]int{}
	placed := map[string]bool{}
	for _, node := range tree.Value.GetProjects() {
		project := byID[node.GetId()]
		group, bucket := w.T("Projects"), &explicit
		switch {
		case node.GetHome():
			group, bucket = w.T("Outside projects"), &home
		case node.GetAuto() || project == nil:
			group, bucket, project = w.T("Found in folders"), &found, nil
		case project.GetArchived():
			group, bucket = w.T("Archived"), &archived
		}
		placed[node.GetId()] = true
		*bucket = append(*bucket, projectsRow{node: node, project: project, group: group})
		seen := map[string]bool{}
		for _, list := range [][]*sessionsv1.Session{node.GetShelf(), node.GetPreviews(), paged.rows[node.GetId()]} {
			for _, session := range list {
				if session == nil || seen[session.GetId()] {
					continue
				}
				seen[session.GetId()] = true
				*bucket = append(*bucket, projectsRow{node: node, project: project, session: session, group: group})
			}
		}
		shown[node.GetId()] = len(seen)
		if cursorOf(node) != "" {
			*bucket = append(*bucket, projectsRow{node: node, project: project, more: true, group: group})
		}
	}
	for _, project := range listed.GetProjects() {
		switch {
		case placed[project.GetId()]:
		case project.GetArchived():
			archived = append(archived, projectsRow{project: project, group: w.T("Archived")})
		default:
			explicit = append(explicit, projectsRow{project: project, group: w.T("Projects")})
		}
	}
	rows := slices.Concat(home, explicit, found, archived)

	startIn := func(path string) {
		var id string
		run.Do(w.T("Projects"), func(ctx context.Context, conn core.Conn) error {
			var err error
			id, err = projectsStart(ctx, app, conn, path, nil, "")
			return err
		}, func() { nav.Session(id) })
	}
	copyText := func(text string) {
		clip.Copy(text)
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: text, Key: "copy"})
	}
	// changeIn makes one project change from inside a dialog, which shows what went wrong.
	changeIn := func(fn func(service projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error)) error {
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*projectsv1.ChangeResponse, error) { return fn(service(conn)) })
		if err == nil {
			projectsTold(app, w, answer)
			reread()
		}
		return err
	}
	// changeNow makes one project change in the background, and tells the user when it fails.
	changeNow := func(fn func(ctx context.Context, service projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error)) {
		run.Do(w.T("Projects"), func(ctx context.Context, conn core.Conn) error {
			answer, err := fn(ctx, service(conn))
			if err == nil {
				projectsTold(app, w, answer)
			}
			return err
		}, reread)
	}

	rename := func(project *projectsv1.Project, name string) {
		id := project.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", project.GetName()), Value: cmp.Or(name, project.GetName()), Action: w.T("Rename"),
				About: w.T("The short name %s stays the same.", project.GetSlug()), Close: close,
				Submit: func(ctx context.Context, value string) error {
					named := strings.TrimSpace(value)
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.Change(ctx, &projectsv1.ChangeRequest{Project: id, Name: &named, Archived: true})
					})
				}})
		})
	}
	edit := func(project *projectsv1.Project, description string, set bool) {
		id := project.GetId()
		if !set {
			description = project.GetDescription()
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Edit %s", project.GetName()), Action: w.T("Save"), Close: close,
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Value: project.GetName(), Needed: true},
					{Key: "description", Label: w.T("Purpose"), Value: description, Hint: w.T("Card payments and their web pages")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					named, about := strings.TrimSpace(values["name"]), strings.TrimSpace(values["description"])
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.Change(ctx, &projectsv1.ChangeRequest{Project: id, Name: &named, Description: &about, Archived: true})
					})
				}})
		})
	}
	addFolder := func(project *projectsv1.Project, path string) {
		id := project.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Add a folder to %s", project.GetName()), Action: w.T("Add"), Close: close,
				Fields: []kit.Field{
					{Key: "path", Label: w.T("Folder"), Value: path, Hint: "~/code/site-web", Needed: true,
						Help: w.T("A relative path starts in the session's folder.")},
					{Key: "label", Label: w.T("Label"), Hint: w.T("web"), Help: w.T("The folder's role in the project")},
					{Key: "main", Label: w.T("Make it the main folder"), Kind: kit.FieldToggle, Value: "false"},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.AddFolder(ctx, &projectsv1.FolderRequest{Project: id, Path: projectsAbsolute(values["path"], p.folder),
							Label: strings.TrimSpace(values["label"]), Main: values["main"] == "true", Archived: true, RequestId: uuid.NewString()})
					})
				}})
		})
	}
	label := func(project *projectsv1.Project, folder *projectsv1.Folder, value string) {
		id, path := project.GetId(), folder.GetPath()
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Label %s", kit.Tilde(path)), Value: cmp.Or(value, folder.GetLabel()), Hint: w.T("web"),
				About: w.T("The folder's role in the project. Save it blank to clear the label."), Action: w.T("Save"), Close: close,
				Submit: func(ctx context.Context, text string) error {
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.Label(ctx, &projectsv1.FolderRequest{Project: id, Path: path, Label: strings.TrimSpace(text), Archived: true,
							RequestId: uuid.NewString()})
					})
				}})
		})
	}
	removeFolder := func(project *projectsv1.Project, folder *projectsv1.Folder) {
		id, path := project.GetId(), folder.GetPath()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the folder from %s?", project.GetName()), Detail: kit.Tilde(path), Action: w.T("Remove"),
				Danger: true, Close: close, About: w.T("The folder is removed from the project. The folder and its files stay on disk."),
				Run: func(ctx context.Context) error {
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.RemoveFolder(ctx, &projectsv1.FolderRequest{Project: id, Path: path, Archived: true, RequestId: uuid.NewString()})
					})
				}})
		})
	}
	makeMain := func(project *projectsv1.Project, path string) {
		id := project.GetId()
		changeNow(func(ctx context.Context, s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
			return s.MainFolder(ctx, &projectsv1.FolderRequest{Project: id, Path: path, Archived: true, RequestId: uuid.NewString()})
		})
	}
	folders := func(project *projectsv1.Project) {
		options := []kit.Option{{Value: "\x00add", Title: w.T("Add a folder"), About: w.T("Another folder that belongs to the project")}}
		for n, folder := range project.GetFolders() {
			badge := ""
			switch {
			case folder.GetMissing():
				badge = w.T("missing")
			case n == 0:
				badge = w.T("main")
			}
			options = append(options, kit.Option{Value: folder.GetPath(), Title: kit.Tilde(folder.GetPath()), About: folder.GetLabel(), Badge: badge})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Folders in %s", project.GetName()), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					if value == "\x00add" {
						addFolder(project, "")
						return nil
					}
					for n, folder := range project.GetFolders() {
						if folder.GetPath() != value {
							continue
						}
						path := folder.GetPath()
						nav.Ask(func(close func()) m.Node {
							return kit.Pick(kit.PickProps{Title: kit.Tilde(path), Close: close,
								Options: []kit.Option{
									{Value: "session", Title: w.T("Start a session in it")},
									{Value: "files", Title: w.T("Browse its files")},
									{Value: "main", Title: w.T("Make it the main folder"), Off: n == 0},
									{Value: "label", Title: w.T("Label it"), About: folder.GetLabel()},
									{Value: "remove", Title: w.T("Remove it from the project"), About: w.T("The folder itself stays on disk")},
									{Value: "copy", Title: w.T("Copy its path")},
								},
								Submit: func(_ context.Context, choice string) error {
									switch choice {
									case "session":
										startIn(path)
									case "files":
										nav.Open("workspace", path)
									case "main":
										makeMain(project, path)
									case "label":
										label(project, folder, "")
									case "remove":
										removeFolder(project, folder)
									case "copy":
										copyText(path)
									}
									return nil
								}})
						})
					}
					return nil
				}})
		})
	}
	boards := func(project *projectsv1.Project) {
		id := project.GetId()
		options := make([]kit.Option, 0, len(listed.GetBoards()))
		for _, board := range listed.GetBoards() {
			about := board.GetSlug()
			if owner := board.GetProject(); owner != "" && owner != id {
				about = w.T("Linked to %s", cmp.Or(byID[owner].GetName(), owner))
			}
			options = append(options, kit.Option{Value: board.GetSlug(), Title: cmp.Or(board.GetName(), board.GetSlug()), About: about})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Many(kit.ManyProps{Title: w.T("Task boards for %s", project.GetName()), Options: options, Chosen: project.GetBoards(),
				About: w.T("New tasks on a marked board belong to this project. A board belongs to one project at a time."), Action: w.T("Save"),
				Close: close,
				Submit: func(ctx context.Context, values []string) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (bool, error) {
						client := service(conn)
						for _, slug := range values {
							if !slices.Contains(project.GetBoards(), slug) {
								if _, err := client.Bind(ctx, &projectsv1.BindRequest{Project: id, Board: slug, Archived: true}); err != nil {
									return false, err
								}
							}
						}
						for _, slug := range project.GetBoards() {
							if !slices.Contains(values, slug) {
								if _, err := client.Bind(ctx, &projectsv1.BindRequest{Board: slug, Archived: true}); err != nil {
									return false, err
								}
							}
						}
						return true, nil
					})
					if err == nil {
						reread()
					}
					return err
				}})
		})
	}
	makeDefault := func(project *projectsv1.Project, move bool) {
		id := project.GetId()
		if id == active && !move {
			id = ""
		}
		session := ""
		if move {
			session = p.session
		}
		changeNow(func(ctx context.Context, s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
			return s.Use(ctx, &projectsv1.UseRequest{Project: id, Session: session, Archived: true, RequestId: uuid.NewString()})
		})
	}
	enter := func(project *projectsv1.Project) {
		id := project.GetId()
		changeNow(func(ctx context.Context, s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
			return s.Enter(ctx, &projectsv1.EnterRequest{Project: id, Session: p.session, Archived: true, RequestId: uuid.NewString()})
		})
	}
	archive := func(project *projectsv1.Project) {
		id := project.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Archive %s?", project.GetName()), Action: w.T("Archive"), Close: close,
				About: w.T("Its folders stop matching sessions, new sessions cannot start in it, and its task boards are unlinked. Restore it any time."),
				Run: func(ctx context.Context) error {
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.Archive(ctx, &projectsv1.ArchiveRequest{Project: id, Archived: true, RequestId: uuid.NewString()})
					})
				}})
		})
	}
	restore := func(project *projectsv1.Project) {
		id := project.GetId()
		changeNow(func(ctx context.Context, s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
			return s.Archive(ctx, &projectsv1.ArchiveRequest{Project: id, Restore: true, Archived: true, RequestId: uuid.NewString()})
		})
	}
	drop := func(project *projectsv1.Project) {
		id := project.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete %s?", project.GetName()), Action: w.T("Delete"), Danger: true, Close: close,
				About: w.T("The project is gone for good. Its folders, sessions and tasks stay."),
				Run: func(ctx context.Context) error {
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.Delete(ctx, &projectsv1.DeleteRequest{Project: id, Archived: true, RequestId: uuid.NewString()})
					})
				}})
		})
	}
	moveSession := func(session *sessionsv1.Session) {
		var options []kit.Option
		for _, project := range listed.GetProjects() {
			if !project.GetArchived() {
				options = append(options, kit.Option{Value: project.GetId(), Title: project.GetName(),
					About: kit.Tilde(projectsMain(project).GetPath())})
			}
		}
		problem := ""
		if len(options) == 0 {
			problem = w.T("There are no projects yet. Create a project first.")
		}
		id := session.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Move the session into a project's main folder"), Options: options,
				Current: session.GetProjectId(), Problem: problem, Close: close,
				Submit: func(ctx context.Context, project string) error {
					return changeIn(func(s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
						return s.Enter(ctx, &projectsv1.EnterRequest{Project: project, Session: id, Archived: true, RequestId: uuid.NewString()})
					})
				}})
		})
	}
	pin := func(session *sessionsv1.Session) {
		next := !session.GetPinned()
		run.Do(w.T("Projects"), func(ctx context.Context, _ core.Conn) error { return app.Mark(ctx, session, &next, nil) }, tree.Reload)
	}
	shelve := func(session *sessionsv1.Session) {
		gone := true
		run.Do(w.T("Projects"), func(ctx context.Context, _ core.Conn) error { return app.Mark(ctx, session, nil, &gone) }, tree.Reload)
	}
	retitle := func(session *sessionsv1.Session) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Rename the session"), Value: session.GetTitle(), Action: w.T("Rename"), Close: close,
				Submit: func(ctx context.Context, value string) error {
					err := app.Rename(ctx, session, strings.TrimSpace(value))
					if err == nil {
						tree.Reload()
					}
					return err
				}})
		})
	}
	forget := func(session *sessionsv1.Session) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the session?"), Detail: kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview())),
				Action: w.T("Delete"), Danger: true, Close: close,
				About: w.T("The session is deleted with its messages, its continuations and its subagents."),
				Run: func(ctx context.Context) error {
					err := app.Delete(ctx, session, false)
					if err == nil {
						tree.Reload()
					}
					return err
				}})
		})
	}

	// The argument's verb runs its dialog once, as soon as the projects and the tree arrived.
	ready := tree.Ready && p.listed.Ready
	target := projectsFind(listed, strings.Join(p.asked.words, " "))
	if target == nil && len(p.asked.words) > 0 {
		target = projectsFind(listed, p.asked.words[0])
	}
	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		words := p.asked.words
		rest := func(from int) string {
			if len(words) <= from {
				return ""
			}
			return strings.Join(words[from:], " ")
		}
		folderOf := func(project *projectsv1.Project, typed string) *projectsv1.Folder {
			path := projectsAbsolute(typed, p.folder)
			for _, folder := range project.GetFolders() {
				if folder.GetPath() == path || kit.Tilde(folder.GetPath()) == typed || workspaceBase(folder.GetPath()) == typed {
					return folder
				}
			}
			return nil
		}
		if p.asked.verb == "unbind" && len(words) > 0 {
			slug := words[0]
			changeNow(func(ctx context.Context, s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
				return s.Bind(ctx, &projectsv1.BindRequest{Board: slug, Archived: true})
			})
			return nil
		}
		if target == nil {
			return nil
		}
		switch p.asked.verb {
		case "switch":
			if p.session != "" {
				enter(target)
			}
		case "use":
			makeDefault(target, p.session != "")
		case "rename":
			rename(target, rest(1))
		case "describe":
			edit(target, rest(1), len(words) > 1)
		case "add":
			addFolder(target, rest(1))
		case "remove", "rm":
			if folder := folderOf(target, rest(1)); folder != nil {
				removeFolder(target, folder)
			}
		case "main":
			if folder := folderOf(target, rest(1)); folder != nil {
				makeMain(target, folder.GetPath())
			}
		case "label":
			if len(words) > 1 {
				if folder := folderOf(target, words[1]); folder != nil {
					label(target, folder, rest(2))
				}
			}
		case "bind":
			if len(words) > 1 {
				id, slug := target.GetId(), words[1]
				changeNow(func(ctx context.Context, s projectsv1connect.ProjectServiceClient) (*projectsv1.ChangeResponse, error) {
					return s.Bind(ctx, &projectsv1.BindRequest{Project: id, Board: slug, Archived: true})
				})
			}
		case "archive":
			archive(target)
		case "restore":
			restore(target)
		case "delete":
			drop(target)
		}
		return nil
	}, ready)
	choose := ""
	if target != nil {
		choose = "project:" + target.GetId()
	}

	empty := kit.EmptyProps{Loading: !ready && tree.Problem == "" && p.listed.Problem == "", Problem: cmp.Or(tree.Problem, p.listed.Problem),
		Title: w.T("No projects yet"), About: w.T("A project groups folders under one name, so their sessions stay together."),
		Action: &kit.Action{Title: w.T("New project"), Run: func() { p.create("", nil) }}}
	page := p.page
	page.Note = ""
	page.Actions = append(append([]kit.Action(nil), p.page.Actions...), kit.Action{Key: "R", Title: w.T("refresh"), Run: reread})
	if project := byID[active]; project != nil {
		page.Note = w.T("New sessions start in %s", project.GetName())
	}
	return m.Box(m.Props{Key: "tree:" + strconv.FormatBool(ready), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[projectsRow]{
		Page: page, ID: "projects", Items: rows, Empty: empty, Choose: choose,
		Chosen: func(row projectsRow) {
			folder := ""
			if row.session == nil && !row.more {
				folder = cmp.Or(projectsMain(row.project).GetPath(), row.node.GetPath())
			}
			setChosen(folder)
		},
		Row: func(row projectsRow) kit.Row {
			key := projectsKey(row)
			switch {
			case row.more:
				left := int(row.node.GetCount()) - shown[row.node.GetId()]
				note := ""
				if left > 0 {
					note = w.T("%d more", left)
				}
				return kit.Row{Key: key, Title: w.T("More sessions"), Note: note, Plain: true, Depth: 1, Group: row.group}
			case row.session != nil:
				session := row.session
				busy, waiting, failed := sessions.State(session.GetId())
				tone := core.ToneInfo
				switch {
				case failed:
					tone = core.ToneError
				case waiting:
					tone = core.ToneWarn
				}
				badge := ""
				if session.GetPinned() {
					badge = w.T("pinned")
				}
				return kit.Row{Key: key, Title: kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), w.T("Untitled"))),
					Note: kit.Since(w, projectsTime(session.GetUpdated())), Badge: badge, Tone: tone,
					Busy: busy || session.GetTurnRunning(), Depth: 1, Group: row.group, Find: session.GetDirectory() + " " + session.GetGitBranch()}
			}
			project := row.project
			name := cmp.Or(project.GetName(), row.node.GetLabel())
			path := cmp.Or(projectsMain(project).GetPath(), row.node.GetPath())
			item := kit.Row{Key: key, Title: kit.OneLine(name), Note: kit.Tilde(path), Group: row.group, Tone: core.ToneGood,
				Find: project.GetSlug() + " " + project.GetDescription()}
			if count := row.node.GetCount(); count > 0 {
				item.Badge = w.N(count, "%d session", "%d sessions", count)
			}
			switch {
			case project.GetArchived():
				item.Dim, item.Tone, item.Badge = true, core.ToneInfo, w.T("archived")
			case project != nil && project.GetId() == active:
				item.Badge = w.T("default")
			case row.node.GetHome():
				item.Plain = true
			}
			if projectsMain(project).GetMissing() {
				item.Tone = core.ToneWarn
			}
			return item
		},
		Detail: func(row projectsRow) m.Node {
			switch {
			case row.more:
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, w.T("More sessions"), cmp.Or(row.project.GetName(), row.node.GetLabel())),
					kit.Quiet(th, w.T("Loads %d more sessions, newest first.", projectsMorePage)))
			case row.session != nil:
				return projectsSession(th, w, row.session)
			}
			return projectsDetail(projectsDetailProps{row: row, active: active, here: listed.GetHere(), found: here.Value})
		},
		Actions: func(row projectsRow) []kit.Action {
			switch {
			case row.more:
				node := row.node
				return []kit.Action{{Key: "enter", Title: w.T("show more"), Main: true, Run: func() { more(node) }}}
			case row.session != nil:
				session := row.session
				pinTitle := w.T("pin")
				if session.GetPinned() {
					pinTitle = w.T("unpin")
				}
				return []kit.Action{
					{Key: "enter", Title: w.T("open"), Main: true, Run: func() { nav.Session(session.GetId()) }},
					{Key: "space", Title: pinTitle, Run: func() { pin(session) }},
					{Key: "m", Title: w.T("move"), Run: func() { moveSession(session) }},
					{Key: "r", Title: w.T("rename"), Run: func() { retitle(session) }},
					{Key: "x", Title: w.T("archive"), Run: func() { shelve(session) }},
					{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { forget(session) }},
					{Key: "c", Title: w.T("copy folder"), Quiet: true, Run: func() { copyText(session.GetDirectory()) }},
				}
			}
			project := row.project
			if row.node.GetHome() {
				return []kit.Action{{Key: "enter", Title: w.T("new conversation"), Main: true, Run: func() { nav.Home(); app.New() }}}
			}
			if project == nil {
				node := row.node
				path := node.GetPath()
				return []kit.Action{
					{Key: "enter", Title: w.T("new session"), Main: true, Off: off(path == "", w.T("This group has no folder.")),
						Run: func() { startIn(path) }},
					{Key: "p", Title: w.T("make project"), Run: func() { p.create(node.GetLabel(), []string{path}) }},
					{Key: "o", Title: w.T("files"), Run: func() { nav.Open("workspace", path) }},
					{Key: "t", Title: w.T("verify"), Quiet: true, Run: func() { nav.Open("verify", verifyQuoted(path)) }},
					{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyText(path) }},
				}
			}
			main := projectsMain(project)
			path := main.GetPath()
			if project.GetArchived() {
				return []kit.Action{
					{Key: "enter", Title: w.T("restore"), Main: true, Run: func() { restore(project) }},
					{Key: "e", Title: w.T("edit"), Run: func() { edit(project, "", false) }},
					{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { drop(project) }},
					{Key: "r", Title: w.T("rename"), Quiet: true, Run: func() { rename(project, "") }},
				}
			}
			missing := off(path == "" || main.GetMissing(), w.T("The main folder is missing from the server host."))
			defaultTitle := w.T("make default")
			if project.GetId() == active {
				defaultTitle = w.T("stop default")
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("new session"), Main: true, Off: missing, Run: func() { startIn(path) }},
				{Key: "m", Title: w.T("move here"), Off: cmp.Or(off(p.session == "", w.T("Open a session first.")),
					off(listed.GetHere() == project.GetId(), w.T("This session is already in this project."))), Run: func() { enter(project) }},
				{Key: "space", Title: defaultTitle, Run: func() { makeDefault(project, false) }},
				{Key: "f", Title: w.T("folders"), Run: func() { folders(project) }},
				{Key: "e", Title: w.T("edit"), Run: func() { edit(project, "", false) }},
				{Key: "o", Title: w.T("files"), Off: missing, Run: func() { nav.Open("workspace", path) }},
				{Key: "x", Title: w.T("archive"), Run: func() { archive(project) }},
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { drop(project) }},
				{Key: "b", Title: w.T("task boards"), Quiet: true, Run: func() { boards(project) }},
				{Key: "r", Title: w.T("rename"), Quiet: true, Run: func() { rename(project, "") }},
				{Key: "t", Title: w.T("verify"), Quiet: true, Off: missing, Run: func() { nav.Open("verify", verifyQuoted(path)) }},
				{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyText(path) }},
			}
		},
	}))
})

// projectsWhen returns a timestamp in words: its date and how long ago it was, and nothing when at is nil.
func projectsWhen(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at)) + "  " + kit.Since(w, kit.At(at))
}

// projectsSession draws one session in a project: its title and last words, its folder, branch and model, its size and its times.
func projectsSession(th m.Theme, w *lang.Language, session *sessionsv1.Session) m.Node {
	messages, calls := "", ""
	if n := session.GetMessages(); n > 0 {
		messages = w.Number(n)
	}
	if n := session.GetToolCalls(); n > 0 {
		calls = w.Number(n)
	}
	cost := session.GetUsage().GetActualCost()
	if cost <= 0 {
		cost = session.GetUsage().GetEstimatedCost()
	}
	pinned, grouping := "", ""
	if session.GetPinned() {
		pinned = w.T("Yes")
	}
	if session.GetProjectDetached() {
		grouping = w.T("Kept out of the automatic grouping by folder")
	}
	// The line under the title is the last reply, or the first words when they are not the title already.
	title, about := kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), w.T("Untitled"))), kit.OneLine(session.GetLastReply())
	if preview := kit.OneLine(session.GetPreview()); about == "" && preview != title {
		about = preview
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, title, about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Folder"), Value: kit.Tilde(session.GetDirectory()), Code: true},
			{Name: w.T("Branch"), Value: session.GetGitBranch()},
			{Name: w.T("Worktree"), Value: kit.Tilde(session.GetWorktree().GetPath()), Code: true},
			{Name: w.T("Model"), Value: session.GetModel(), Code: true},
			{Name: w.T("Provider"), Value: session.GetProvider()},
			{Name: w.T("Messages"), Value: messages},
			{Name: w.T("Tool calls"), Value: calls},
			{Name: w.T("Cost"), Value: kit.Cost(cost)},
			{Name: w.T("Updated"), Value: projectsWhen(w, session.GetUpdated())},
			{Name: w.T("Started"), Value: projectsWhen(w, session.GetCreated())},
			{Name: w.T("Pinned"), Value: pinned},
			{Name: w.T("Grouping"), Value: grouping},
		}),
	)
}

// projectsDetailProps configure a project's detail.
type projectsDetailProps struct {
	// row is the project's row
	row projectsRow
	// active is the default project's ID, and here the shown session's project ID
	active, here string
	// found is what the server found in the chosen project's main folder
	found projectsHere
}

// projectsDetail draws a project: its name and purpose, its folders, sessions, use and cost, its repositories with their branches and
// worktrees, and what the server found in its main folder.
var projectsDetail = m.Component(func(c *m.Ctx, p projectsDetailProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	project, node := p.row.project, p.row.node
	name := cmp.Or(project.GetName(), node.GetLabel())
	path := cmp.Or(projectsMain(project).GetPath(), node.GetPath())
	about := project.GetDescription()
	switch {
	case node.GetHome():
		about = w.T("Sessions that do not belong to any project.")
	case project == nil:
		about = w.T("Found in the folders where sessions work. Make it a project to give it a name and more folders.")
	}
	created, last, tokens, sessions := "", "", "", ""
	if at := project.GetCreated(); at != nil {
		created = w.Date(kit.At(at))
	}
	if at := node.GetActive(); at != nil {
		last = kit.Since(w, kit.At(at))
	}
	if n := node.GetTokens(); n > 0 {
		tokens = kit.Short(n)
	}
	if node != nil {
		sessions = w.Number(node.GetCount())
	}
	facts := []kit.Fact{
		{Name: w.T("Main folder"), Value: kit.Tilde(path), Code: true},
		{Name: w.T("Short name"), Value: project.GetSlug(), Code: true},
		{Name: w.T("Created"), Value: created},
		{Name: w.T("Sessions"), Value: sessions},
		{Name: w.T("Last active"), Value: last},
		{Name: w.T("Tokens"), Value: tokens},
		{Name: w.T("Cost"), Value: kit.Cost(node.GetCost())},
		{Name: w.T("Task boards"), Value: strings.Join(project.GetBoards(), ", ")},
	}
	if project != nil && project.GetId() == p.active {
		facts = append(facts, kit.Fact{Name: w.T("New sessions"), Value: w.T("Start here"), Tone: core.ToneGood})
	}
	if project != nil && project.GetId() == p.here {
		facts = append(facts, kit.Fact{Name: w.T("This session"), Value: w.T("Works here")})
	}
	if project.GetArchived() {
		facts = append(facts, kit.Fact{Name: w.T("Archived"), Value: w.T("Sessions in its folders stay outside it, and new sessions cannot start in it."),
			Tone: core.ToneWarn})
	}
	if path != "" && p.found.folder == path {
		facts = append(facts, kit.Fact{Name: w.T("Branch"), Value: p.found.located.GetBranch()})
	}
	// The facts about the main folder are a second sheet, and it shares the first sheet's name column.
	var inside []kit.Fact
	markers := p.found.facts
	shown := path != "" && p.found.folder == path && markers.GetFound()
	if shown {
		// The project root is worth a line only where it is not the main folder itself.
		root := ""
		if markers.GetRoot() != path {
			root = kit.Tilde(markers.GetRoot())
		}
		inside = []kit.Fact{
			{Name: w.T("Project root"), Value: root, Code: true},
			{Name: w.T("Build files"), Value: strings.Join(markers.GetManifests(), ", ")},
			{Name: w.T("Package managers"), Value: strings.Join(markers.GetManagers(), ", ")},
			{Name: w.T("Agent context"), Value: strings.Join(markers.GetContextFiles(), ", ")},
		}
	}
	width := kit.FactsWidth(facts, inside)
	parts := []m.Node{kit.Heading(th, kit.OneLine(name), about), kit.FactsWide(facts, width)}

	var present, missing []string
	for n, folder := range project.GetFolders() {
		line := kit.Tilde(folder.GetPath())
		if folder.GetLabel() != "" {
			line += "  " + folder.GetLabel()
		}
		if n == 0 {
			line += "  " + w.T("main")
		}
		if folder.GetMissing() {
			missing = append(missing, line+"  "+w.T("missing from the server host"))
		} else {
			present = append(present, line)
		}
	}
	parts = append(parts, kit.Part(th, w.T("Folders"), kit.Items(th, core.ToneGood, present...), kit.Items(th, core.ToneWarn, missing...)))

	repos := make([]m.Node, 0, len(node.GetRepos()))
	for _, repo := range node.GetRepos() {
		lines := make([]string, 0, len(repo.GetLanes()))
		for _, lane := range repo.GetLanes() {
			line := lane.GetLabel() + "  " + w.N(lane.GetCount(), "%d session", "%d sessions", lane.GetCount())
			switch {
			case lane.GetMain():
				line += "  " + w.T("main checkout")
			case lane.GetKanban():
				line += "  " + w.T("task board worktrees")
			case !lane.GetGit():
				line += "  " + w.T("not a git checkout")
			}
			lines = append(lines, line)
		}
		repos = append(repos, m.Col(m.Props{Key: repo.GetId(), Style: m.NewStyle().WPct(100)},
			m.Text(kit.OneLine(strings.TrimSpace(repo.GetLabel()+"  "+kit.Tilde(repo.GetPath()))), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
			kit.Items(th, core.ToneInfo, lines...)))
	}
	if len(repos) > 0 {
		parts = append(parts, kit.Part(th, w.T("Repositories"), repos...))
	}

	if shown {
		parts = append(parts, kit.Part(th, w.T("In the main folder"), trajectoryFacts(inside, width)))
		if commands := markers.GetVerify(); len(commands) > 0 {
			blocks := make([]m.Node, 0, len(commands))
			for n, command := range commands {
				blocks = append(blocks, m.Box(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, kit.Block(th, command)))
			}
			parts = append(parts, kit.Part(th, w.T("Checks it suggests"), blocks...))
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
})
