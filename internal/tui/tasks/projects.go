package tasks

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// projectsTopic is what the server says changed when a project did.
const projectsTopic = "projects"

// projects are the folders the agent works in, and whether what is in them builds.
var projects = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here := state.Use(c, ui.Here)
	at, turn := state.UseState(c, "projects")
	wanted, want := state.UseState(c, "")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if turn("projects"); settingsform.Asked(v) {
			turn(settingsform.ID)
		} else {
			want(v.Argument)
		}
	})
	return ui.Parts("Projects", state.Bind(at, turn),
		ui.Part{ID: "projects", Label: "Projects", Content: within(here, "project", projectList(listProps{wanted, func() { want("") }}))},
		settingsform.Part("projects", v))
})

// site is a project, or a folder the server found through its conversations that is no project yet.
type site struct {
	key, name string
	project   *projectsv1.Project
	node      *projectsv1.TreeNode
}

// folders are the folders of the site that are there, the main one first.
func (s site) folders() []string {
	if s.project == nil {
		return some(s.node.GetPath())
	}
	var all []string
	for _, f := range s.project.GetFolders() {
		if !f.GetMissing() {
			all = append(all, f.GetPath())
		}
	}
	return all
}

type listProps struct {
	wanted string // What the page was opened for: a project, or a folder.
	found  func()
}

// projectForm is what a project is called, what it is for, and its first folder.
type projectForm struct {
	name, about, folder string
	use                 bool
}

// filing is a folder of a project with what is done to it.
type filing struct{ project, path string }

var projectList = component.New(func(c *state.Ctx, p listProps) element.Node {
	here, words := state.Use(c, ui.Here), link.Words(c)
	archived, shelve := state.UseState(c, false)
	naming, name := state.UseState[*projectsv1.Project](c, nil) // The project that is changed, one without an ID for a new one.
	adding, addTo := state.UseState(c, "")                      // The project that gets a folder.
	from, start := state.UseState(c, "")                        // The folder a new project starts with.
	choosing, choose := state.UseState(c, choosingProps{})
	listing, listTalks := state.UseState[*site](c, nil)
	arranging, arrange := state.UseState[*projectsv1.Project](c, nil)
	checks := useChecks(c)

	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*projectsv1.ListResponse, error) {
		return projectsv1connect.NewProjectServiceClient(conn).List(ctx, &projectsv1.ListRequest{Archived: archived})
	}, archived).On(c, projectsTopic)
	tree := link.Load(c, func(ctx context.Context, conn link.Conn) (*projectsv1.TreeResponse, error) {
		return projectsv1connect.NewProjectServiceClient(conn).Tree(ctx, &projectsv1.TreeRequest{})
	}).On(c, projectsTopic, link.TopicSessions)
	again := func() { list.Reload(); tree.Reload() }

	use := link.Do(c, link.Act[string]{Name: "Change the default project", Done: func(string, link.Outcome) { again() }, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		done, err := projectsv1connect.NewProjectServiceClient(conn).Use(ctx, &projectsv1.UseRequest{Project: id, RequestId: request()})
		return warned(done.GetMessage()), err
	}})
	archive := link.Do(c, link.Act[siteAct]{Name: "Archive the project", Done: func(siteAct, link.Outcome) { again() },
		Ask: func(a siteAct) *link.Question {
			if a.back {
				return nil
			}
			return &link.Question{Title: "Archive " + a.name + "?", Yes: "Archive", Text: "Its folders no longer count as this project, and no conversation starts in it. The folders and the conversations stay as they are."}
		},
		Call: func(ctx context.Context, conn link.Conn, a siteAct) (link.Outcome, error) {
			done, err := projectsv1connect.NewProjectServiceClient(conn).Archive(ctx, &projectsv1.ArchiveRequest{Project: a.id, Restore: a.back, RequestId: request()})
			return warned(done.GetMessage()), err
		}})
	remove := link.Do(c, link.Act[siteAct]{Name: "Delete the project", Done: func(siteAct, link.Outcome) { again() },
		Ask: func(a siteAct) *link.Question {
			return &link.Question{Title: "Delete " + a.name + " for good?", Yes: "Delete", Danger: true, Text: "Its name, its description and its list of folders are gone. The folders on disk and the conversations stay."}
		},
		Call: func(ctx context.Context, conn link.Conn, a siteAct) (link.Outcome, error) {
			done, err := projectsv1connect.NewProjectServiceClient(conn).Delete(ctx, &projectsv1.DeleteRequest{Project: a.id, RequestId: request()})
			return warned(done.GetMessage()), err
		}})
	first := link.Do(c, link.Act[filing]{Name: "Change the main folder", Done: func(filing, link.Outcome) { again() }, Call: func(ctx context.Context, conn link.Conn, f filing) (link.Outcome, error) {
		done, err := projectsv1connect.NewProjectServiceClient(conn).MainFolder(ctx, &projectsv1.FolderRequest{Project: f.project, Path: f.path, RequestId: request()})
		return warned(done.GetMessage()), err
	}})
	drop := link.Do(c, link.Act[filing]{Name: "Take the folder out", Done: func(filing, link.Outcome) { again() },
		Ask: func(f filing) *link.Question {
			return &link.Question{Title: "Take this folder out of the project?", Yes: "Take it out", Text: f.path + " no longer belongs to the project. The folder itself stays on disk."}
		},
		Call: func(ctx context.Context, conn link.Conn, f filing) (link.Outcome, error) {
			done, err := projectsv1connect.NewProjectServiceClient(conn).RemoveFolder(ctx, &projectsv1.FolderRequest{Project: f.project, Path: f.path, RequestId: request()})
			return warned(done.GetMessage()), err
		}})

	add := ui.Can("New project", "n", func() { start(""); name(&projectsv1.Project{}) })
	shelf := ui.Can("Show archived ones", "h", func() { shelve(!archived) })
	if archived {
		shelf.Label = "Hide archived ones"
	}
	browser := ui.UseInBrowser(c, "Find repositories, roles and boards", "w", "projects", here.Item)
	now, _ := list.Value()
	nodes, _ := tree.Value()
	var all []site
	for _, project := range now.GetProjects() {
		s := site{key: project.GetId(), name: flat(project.GetName()), project: project}
		if i := slices.IndexFunc(nodes.GetProjects(), func(n *projectsv1.TreeNode) bool { return n.GetId() == project.GetId() }); i >= 0 {
			s.node = nodes.GetProjects()[i]
		}
		all = append(all, s)
	}
	for _, node := range nodes.GetProjects() {
		if node.GetAuto() {
			all = append(all, site{key: node.GetId(), name: flat(node.GetLabel()), node: node})
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		if p.wanted == "" || now == nil || nodes == nil {
			return nil
		}
		for _, s := range all {
			if p.wanted == s.key || p.wanted == s.project.GetSlug() || strings.EqualFold(p.wanted, s.name) || slices.Contains(s.folders(), filepath.Clean(p.wanted)) {
				here.Open(s.key, s.name)
				break
			}
		}
		p.found()
		return nil
	}, state.On(p.wanted, now, nodes))

	commands := func(s site) []ui.Command {
		var own []ui.Command
		folders := s.folders()
		if len(folders) > 0 && !s.project.GetArchived() {
			on, going := checks.run.On()
			chosen := ui.Can("Choose what runs", "", func() {
				choose(choosingProps{folder: folders[0], run: checks.run.Run, shut: func() { choose(choosingProps{}) }})
			})
			run := ui.Do("Build and test", "t", checks.run, checking{folder: folders[0], phases: usual})
			chosen.Waits, run.Waits = going, going
			own = append(own, chosen, run)
			if going && slices.Contains(folders, on.folder) {
				own = append(own, ui.Can("Stop the run", "s", checks.run.Cancel))
			}
		}
		if s.node.GetCount() > 0 {
			own = append(own, ui.Can("Its conversations", "c", func() { listTalks(&s) }))
		}
		if s.project == nil {
			return append(own, ui.Can("Make it a project", "p", func() { start(s.node.GetPath()); name(&projectsv1.Project{Name: s.node.GetLabel()}) }))
		}
		act := siteAct{s.project.GetId(), s.name, s.project.GetArchived()}
		if act.back {
			return append(own, ui.Do("Restore", "r", archive, act), ui.Do("Delete for good", "delete", remove, act))
		}
		if now.GetActive() == s.project.GetId() {
			own = append(own, ui.Do("No default project", "u", use, ""))
		} else {
			own = append(own, ui.Do("Work in it by default", "u", use, s.project.GetId()))
		}
		return append(own, ui.Can("Add a folder", "a", func() { addTo(s.project.GetId()) }), ui.Can("Folders", "f", func() { arrange(s.project) }), ui.Can("Edit", "e", func() { name(s.project) }), ui.Do("Archive", "delete", archive, act))
	}
	var over element.Node
	switch {
	case naming != nil:
		over = nameProject(projectProps{naming, from, func() { name(nil) }, again})
	case adding != "":
		over = addFolder(folderProps{adding, func() { addTo("") }, again})
	case choosing.folder != "":
		over = preparing(choosing)
	case listing != nil:
		over = frame("Conversations in "+listing.name, func() { listTalks(nil) }, projectTalks(talksProps{listing.key, func() { listTalks(nil) }}))
	case arranging != nil:
		var rows []offer
		for i, f := range arranging.GetFolders() {
			file := filing{arranging.GetId(), f.GetPath()}
			if i > 0 {
				rows = append(rows, offer{"Make " + flat(f.GetPath()) + " the main one", "", func() { first.Run(file) }})
			}
			rows = append(rows, offer{"Take out " + flat(f.GetPath()), "", func() { drop.Run(file) }})
		}
		over = menu("The folders of "+arranging.GetName(), func() { arrange(nil) }, rows)
	}
	return element.Fragment(ui.Show(list, func(*projectsv1.ListResponse) element.Node {
		page := []ui.Command{add, shelf, browser}
		list := ui.Browse(ui.Browser[site]{Label: "Projects", Items: all, Key: func(s site) string { return s.key }, Text: func(s site) string { return strings.Join(s.folders(), " ") },
			Group: func(s site) string {
				if s.project == nil {
					return "Folders with conversations"
				}
				return "Projects"
			},
			Row: func(s site) ui.Row {
				row := ui.Row{Name: s.name, About: flat(strings.Join(s.folders()[:min(1, len(s.folders()))], ""))}
				on, going := checks.run.On()
				last, ran := checks.last[row.About]
				switch {
				case s.project.GetArchived():
					row.State, row.Status = ui.Off, "archived"
				case going && slices.Contains(s.folders(), on.folder):
					row.State, row.Status = ui.Working, "builds and tests"
				case ran && last.over && last.outcome.Tone == link.Broke:
					row.State, row.Status = ui.Failed, "did not pass"
				case ran && last.over && last.outcome.Tone == link.Good:
					row.State, row.Status = ui.Good, "passed"
				case s.project != nil && now.GetActive() == s.project.GetId():
					row.State, row.Status = ui.Good, "default"
				case s.node.GetCount() > 0:
					row.Status = counted(words, int(s.node.GetCount()), "conversation", "conversations")
				}
				return row
			},
			Page: page, Commands: commands,
			Detail: func(s site) element.Node { return siteView(siteProps{s, checks}).Key(s.key) },
			Empty:  ui.Empty("No projects", "A project names the folders that belong together, so conversations, cards and checks find them.", add)})
		if len(all) == 0 {
			page = page[1:]
		}
		return footed(here, list, page...)
	}), over)
})

// siteAct names a project to put away or bring back.
type siteAct struct {
	id, name string
	back     bool
}

type siteProps struct {
	s      site
	checks checks
}

// siteView is what there is to know about a project: its folders, whether they build, and what the agent is told there.
var siteView = component.New(func(c *state.Ctx, p siteProps) element.Node {
	words, s := link.Words(c), p.s
	folders := s.folders()
	folder := ""
	if len(folders) > 0 {
		folder = folders[0]
	}
	found := link.Load(c, func(ctx context.Context, conn link.Conn) (*projectsv1.FactsResponse, error) {
		if folder == "" {
			return nil, nil
		}
		return projectsv1connect.NewProjectServiceClient(conn).Facts(ctx, &projectsv1.FactsRequest{Folder: folder})
	}, folder)
	where := link.Load(c, func(ctx context.Context, conn link.Conn) (*projectsv1.LocateResponse, error) {
		if folder == "" {
			return nil, nil
		}
		return projectsv1connect.NewProjectServiceClient(conn).Locate(ctx, &projectsv1.LocateRequest{Folder: folder})
	}, folder)
	var facts []ui.Fact
	add := func(label, value string, at ui.State, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, State: at, Notes: some(notes...)})
		}
	}
	for i, f := range s.project.GetFolders() {
		at, label, note := ui.Plain, "Folder", ""
		if i == 0 {
			label = "Main folder"
		}
		if f.GetMissing() {
			at, note = ui.Failed, "It is not on the disk any more."
		}
		add(label, flat(f.GetPath()), at, flat(f.GetLabel()), note)
	}
	if s.project == nil {
		add("Folder", flat(folder), ui.Plain)
	}
	got, _ := where.Value()
	add("Branch", flat(got.GetBranch()), ui.Plain)
	known, _ := found.Value()
	add("Tells the agent", flat(strings.Join(known.GetContextFiles(), ", ")), ui.Plain)
	add("Boards", flat(strings.Join(s.project.GetBoards(), ", ")), ui.Plain)
	if n := int(s.node.GetCount()); n > 0 {
		add("Conversations", counted(words, n, "conversation", "conversations"), ui.Plain, "Last active "+cmp.Or(ago(words, s.node.GetActive()), "never"))
	}
	var about, broken, checked element.Node
	if text := s.project.GetDescription(); text != "" {
		about = component.Text(safe(text), ui.Prose)
	}
	if err := cmp.Or(found.Err(), where.Err()); err != nil {
		broken = ui.Status(ui.Failed, "The folder could not be read. "+link.Sentence(err))
	}
	switch {
	case folder != "" && !s.project.GetArchived():
		checked = checkView(checkProps{folder: folder, checks: p.checks, words: words})
	case folder == "":
		checked = ui.Status(ui.Attention, "It has no folder that is there, so nothing can work in it.")
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, about, checked, ui.Sheet(facts...), broken)
})

// preparing reads what a folder can run, and then asks what of it runs.
var preparing = component.New(func(c *state.Ctx, p choosingProps) element.Node {
	look := useRecipe(c, p.folder)
	recipe := look.State()
	if recipe == nil {
		if out, over := look.Outcome(); over && !out.OK() {
			return frame("Build and test", p.shut, ui.Status(ui.Attention, out.Text()))
		}
		return frame("Build and test", p.shut, ui.Status(ui.Working, "Looks for what to run."))
	}
	p.recipe = recipe
	return chooseCheck(p)
})

type projectProps struct {
	of    *projectsv1.Project
	from  string
	shut  func()
	again func()
}

// nameProject makes a project, or changes what one is called.
var nameProject = component.New(func(c *state.Ctx, p projectProps) element.Node {
	fresh := p.of.GetId() == ""
	save := link.Do(c, link.Act[projectForm]{Name: "Save the project", Call: func(ctx context.Context, conn link.Conn, f projectForm) (link.Outcome, error) {
		service, title, about := projectsv1connect.NewProjectServiceClient(conn), strings.TrimSpace(f.name), strings.TrimSpace(f.about)
		var err error
		if fresh {
			_, err = service.Create(ctx, &projectsv1.CreateRequest{Name: title, Description: about, Folders: linesOf(f.folder), Use: f.use, RequestId: request()})
		} else {
			_, err = service.Change(ctx, &projectsv1.ChangeRequest{Project: p.of.GetId(), Name: &title, Description: &about})
		}
		if err == nil {
			p.again()
			p.shut()
		}
		return link.Outcome{}, err
	}})
	title, yes := "Edit "+p.of.GetName(), "Save"
	if fresh {
		title, yes = "New project", "Make it"
	}
	return dialog(dialogProps[projectForm]{title: title, yes: yes, start: projectForm{name: p.of.GetName(), about: p.of.GetDescription(), folder: p.from}, shut: p.shut, submit: save.Submit, fields: func(f state.Binding[projectForm]) element.Node {
		var folder, use element.Node
		if fresh {
			folder = entry{label: "Folder on the server's computer", example: "/home/me/project", hint: "A full path. More can be added later.", needed: true}.draw(f.Field(func(f *projectForm) *string { return &f.folder }))
			use = flag("New conversations start in it", "", f.Field(func(f *projectForm) *bool { return &f.use }))
		}
		return component.Col(component.Props{Gap: 1}, entry{label: "Name", first: true, needed: true}.draw(f.Field(func(f *projectForm) *string { return &f.name })), folder,
			entry{label: "What it is"}.draw(f.Field(func(f *projectForm) *string { return &f.about })), use)
	}})
})

type folderProps struct {
	project string
	shut    func()
	again   func()
}

// folderForm is a folder for a project.
type folderForm struct {
	path, role string
	main       bool
}

var addFolder = component.New(func(c *state.Ctx, p folderProps) element.Node {
	add := link.Do(c, link.Act[folderForm]{Name: "Add the folder", Call: func(ctx context.Context, conn link.Conn, f folderForm) (link.Outcome, error) {
		_, err := projectsv1connect.NewProjectServiceClient(conn).AddFolder(ctx, &projectsv1.FolderRequest{Project: p.project, Path: strings.TrimSpace(f.path), Label: strings.TrimSpace(f.role), Main: f.main, RequestId: request()})
		if err == nil {
			p.again()
			p.shut()
		}
		return link.Outcome{}, err
	}})
	return dialog(dialogProps[folderForm]{title: "Add a folder", yes: "Add it", shut: p.shut, submit: add.Submit, fields: func(f state.Binding[folderForm]) element.Node {
		return component.Col(component.Props{Gap: 1}, entry{label: "Folder on the server's computer", example: "/home/me/project", hint: "A full path.", first: true, needed: true}.draw(f.Field(func(f *folderForm) *string { return &f.path })),
			entry{label: "Its role", example: "web"}.draw(f.Field(func(f *folderForm) *string { return &f.role })), flag("It is the main folder", "Conversations of the project start there.", f.Field(func(f *folderForm) *bool { return &f.main })))
	}})
})

type talksProps struct {
	project string
	shut    func()
}

// projectTalks lists the conversations of a project. Enter opens one.
var projectTalks = component.New(func(c *state.Ctx, p talksProps) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	got := link.Load(c, func(ctx context.Context, conn link.Conn) (*projectsv1.TreeNode, error) {
		most := int32(50)
		all, err := projectsv1connect.NewProjectServiceClient(conn).Sessions(ctx, &projectsv1.SessionsRequest{Project: p.project, Page: &most})
		return all.GetProject(), err
	}, p.project)
	return ui.Show(got, func(node *projectsv1.TreeNode) element.Node {
		var all []offer
		for _, s := range slices.Concat(node.GetShelf(), node.GetPreviews()) {
			all = append(all, offer{titled(words, s), "", func() { nav.Chat(s.GetProfile(), s.GetId()) }})
		}
		if len(all) == 0 {
			return ui.Quiet("It has no conversation.")
		}
		return offers(menuProps{"Conversations", all, p.shut})
	})
})
