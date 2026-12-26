package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	projectsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
)

// projectsRepos draws the repositories found on the server's disk and in the profile's sessions, newest activity first, with the
// server's findings for the chosen one. It scans the configured folders for more, starts sessions in a repository and makes projects
// from repositories.
var projectsRepos = m.Component(func(c *m.Ctx, p projectsTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	service := func(conn core.Conn) projectsv1connect.ProjectServiceClient {
		return projectsv1connect.NewProjectServiceClient(conn)
	}
	repos := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*projectsv1.ReposResponse, error) {
		return service(conn).Repos(ctx, &projectsv1.ReposRequest{})
	}, []string{"projects"})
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

	scan := func() {
		run.Do(w.T("Projects"), func(ctx context.Context, conn core.Conn) error {
			_, err := service(conn).Repos(ctx, &projectsv1.ReposRequest{Scan: true})
			return err
		}, repos.Reload)
	}
	startIn := func(path string) {
		var id string
		run.Do(w.T("Projects"), func(ctx context.Context, conn core.Conn) error {
			var err error
			id, err = projectsStart(ctx, app, conn, path, nil, "")
			return err
		}, func() { nav.Session(id) })
	}
	policy := repos.Value.GetPolicy()
	scanning := !repos.Ready || policy.GetEnabled()
	page := p.page
	// Refreshing the tab scans folders for repositories, or reloads the list when scanning is off.
	page.Actions = append([]kit.Action{{Key: "R", Title: w.T("refresh"), Run: func() {
		if scanning {
			scan()
			return
		}
		repos.Reload()
	}}}, p.page.Actions...)
	page.Busy = page.Busy || (repos.Loading && repos.Ready)
	switch {
	case !repos.Ready:
	case scanning && len(policy.GetRoots()) > 0:
		page.Note = w.T("Scans %s", strings.Join(policy.GetRoots(), ", "))
	case !scanning:
		page.Note = w.T("Scanning is off")
	}
	empty := kit.EmptyProps{Loading: !repos.Ready && repos.Problem == "", Problem: repos.Problem, Title: w.T("No repositories found yet"),
		About:  w.T("A repository shows here once a session works in it, or once a scan finds it in the folders the projects settings give."),
		Action: &kit.Action{Title: w.T("Scan now"), Run: scan}}
	if repos.Ready && !scanning {
		empty.Action = &kit.Action{Title: w.T("Open the projects settings"), Run: func() { nav.Setting("projects") }}
	}
	return kit.Browse(kit.BrowseProps[*projectsv1.Found]{
		Page: page, ID: "projects-repos", Items: repos.Value.GetRepos(), Empty: empty,
		Chosen: func(found *projectsv1.Found) { setChosen(found.GetRoot()) },
		Row: func(found *projectsv1.Found) kit.Row {
			row := kit.Row{Key: found.GetRoot(), Title: kit.OneLine(cmp.Or(found.GetLabel(), workspaceBase(found.GetRoot()))),
				Note: kit.Tilde(found.GetRoot()), Tone: core.ToneInfo}
			if n := found.GetSessions(); n > 0 {
				row.Badge, row.Tone = w.N(n, "%d session", "%d sessions", n), core.ToneGood
			}
			return row
		},
		Detail: func(found *projectsv1.Found) m.Node {
			root := found.GetRoot()
			last := ""
			if at := found.GetActive(); at != nil {
				last = kit.Since(w, kit.At(at))
			}
			facts := []kit.Fact{
				{Name: w.T("Folder"), Value: kit.Tilde(root), Code: true},
				{Name: w.T("Sessions"), Value: w.Number(found.GetSessions())},
				{Name: w.T("Last active"), Value: last},
			}
			scanned, roots := w.T("On"), strings.Join(policy.GetRoots(), ", ")
			switch {
			case !policy.GetEnabled():
				scanned = w.T("Off")
			case roots == "":
				roots = w.T("None yet. The projects settings give the folders to scan.")
			}
			scanFacts := []kit.Fact{
				{Name: w.T("Scanning"), Value: scanned},
				{Name: w.T("Folders scanned"), Value: roots, Code: len(policy.GetRoots()) > 0},
				{Name: w.T("Left out"), Value: strings.Join(policy.GetExcluded(), ", "), Code: true},
			}
			parts := []m.Node{kit.Heading(th, kit.OneLine(cmp.Or(found.GetLabel(), workspaceBase(root))), "")}
			switch {
			case here.Value.folder == root:
				located, markers := here.Value.located, here.Value.facts
				facts = append(facts,
					kit.Fact{Name: w.T("Project"), Value: located.GetProject().GetName()},
					kit.Fact{Name: w.T("Branch"), Value: located.GetBranch()},
					kit.Fact{Name: w.T("Build files"), Value: strings.Join(markers.GetManifests(), ", ")},
					kit.Fact{Name: w.T("Package managers"), Value: strings.Join(markers.GetManagers(), ", ")},
					kit.Fact{Name: w.T("Agent context"), Value: strings.Join(markers.GetContextFiles(), ", ")},
				)
				parts = append(parts, kit.FactsWide(facts, kit.FactsWidth(facts, scanFacts)))
				if commands := markers.GetVerify(); len(commands) > 0 {
					blocks := make([]m.Node, 0, len(commands))
					for n, command := range commands {
						blocks = append(blocks, m.Box(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, kit.Block(th, command)))
					}
					parts = append(parts, kit.Part(th, w.T("Checks it suggests"), blocks...))
				}
			case here.Problem != "" && settled == root:
				parts = append(parts, kit.FactsWide(facts, kit.FactsWidth(facts, scanFacts)),
					m.Text(here.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
			default:
				parts = append(parts, kit.FactsWide(facts, kit.FactsWidth(facts, scanFacts)),
					m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
			}
			// The scan's sheet shares the repository's name column, so their values line up.
			parts = append(parts, kit.Part(th, w.T("Repository scan"), kit.FactsWide(scanFacts, kit.FactsWidth(facts, scanFacts))))
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
		},
		Actions: func(found *projectsv1.Found) []kit.Action {
			root, label := found.GetRoot(), cmp.Or(found.GetLabel(), workspaceBase(found.GetRoot()))
			owner := ""
			if here.Value.folder == root {
				owner = here.Value.located.GetProject().GetName()
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("new session"), Main: true, Run: func() { startIn(root) }},
				{Key: "p", Title: w.T("make project"), Off: off(owner != "", w.T("This folder already belongs to project %s.", owner)),
					Run: func() { p.create(label, []string{root}) }},
				{Key: "o", Title: w.T("files"), Run: func() { nav.Open("workspace", root) }},
				{Key: "t", Title: w.T("verify"), Quiet: true, Run: func() { nav.Open("verify", verifyQuoted(root)) }},
				{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() {
					clip.Copy(root)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: root, Key: "copy"})
				}},
			}
		},
	})
})

// projectsBoards draws the task boards and the project each one files its new tasks under, and links and unlinks them.
var projectsBoards = m.Component(func(c *m.Ctx, p projectsTabProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	app := kit.UseApp(c)
	run := kit.UseRun(c)
	listed := p.listed.Value
	names := map[string]string{}
	for _, project := range listed.GetProjects() {
		names[project.GetId()] = project.GetName()
	}
	link := func(board *projectsv1.Board, project string) func(ctx context.Context, conn core.Conn) error {
		slug := board.GetSlug()
		return func(ctx context.Context, conn core.Conn) error {
			answer, err := projectsv1connect.NewProjectServiceClient(conn).Bind(ctx, &projectsv1.BindRequest{Project: project, Board: slug,
				Archived: true})
			if err == nil {
				projectsTold(app, w, answer)
			}
			return err
		}
	}
	choose := func(board *projectsv1.Board) {
		options := []kit.Option{{Value: "", Title: w.T("No project"), About: w.T("New tasks will not belong to any project")}}
		for _, project := range listed.GetProjects() {
			if !project.GetArchived() {
				options = append(options, kit.Option{Value: project.GetId(), Title: project.GetName(), About: kit.Tilde(projectsMain(project).GetPath())})
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Project for %s", cmp.Or(board.GetName(), board.GetSlug())), Options: options,
				Current: board.GetProject(), Close: close,
				Submit: func(ctx context.Context, project string) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (bool, error) {
						return true, link(board, project)(ctx, conn)
					})
					if err == nil {
						p.listed.Reload()
					}
					return err
				}})
		})
	}
	empty := kit.EmptyProps{Loading: !p.listed.Ready && p.listed.Problem == "", Problem: p.listed.Problem, Title: w.T("No task boards"),
		About:  w.T("A task board linked to a project files its new tasks under that project."),
		Action: &kit.Action{Title: w.T("Open the task board"), Run: func() { nav.Open("kanban", "") }}}
	page := p.page
	page.Actions = append(append([]kit.Action(nil), p.page.Actions...), kit.Action{Key: "R", Title: w.T("refresh"), Run: p.listed.Reload})
	return kit.Browse(kit.BrowseProps[*projectsv1.Board]{
		Page: page, ID: "projects-boards", Items: listed.GetBoards(), Empty: empty,
		Row: func(board *projectsv1.Board) kit.Row {
			row := kit.Row{Key: board.GetSlug(), Title: kit.OneLine(cmp.Or(board.GetName(), board.GetSlug())), Badge: w.T("unlinked"),
				Tone: core.ToneInfo}
			if !strings.EqualFold(board.GetName(), board.GetSlug()) {
				row.Note = board.GetSlug()
			}
			if id := board.GetProject(); id != "" {
				row.Badge, row.Tone = kit.OneLine(cmp.Or(names[id], id)), core.ToneGood
			}
			return row
		},
		Detail: func(board *projectsv1.Board) m.Node {
			project, said := w.T("None"), w.T("New tasks on this board do not belong to any project. Link it to a project to file them there.")
			if id := board.GetProject(); id != "" {
				project, said = cmp.Or(names[id], id), w.T("New tasks on this board belong to its project.")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(board.GetName(), board.GetSlug())), ""),
				kit.Facts([]kit.Fact{
					{Name: w.T("Short name"), Value: board.GetSlug(), Code: true},
					{Name: w.T("Project"), Value: project},
				}),
				kit.Quiet(th, said),
			)
		},
		Actions: func(board *projectsv1.Board) []kit.Action {
			slug := board.GetSlug()
			return []kit.Action{
				{Key: "enter", Title: w.T("link to a project"), Main: true, Run: func() { choose(board) }},
				{Key: "d", Title: w.T("unlink"), Off: off(board.GetProject() == "", w.T("The board is not linked to any project.")),
					Run: func() { run.Do(w.T("Projects"), link(board, ""), p.listed.Reload) }},
				{Key: "o", Title: w.T("open board"), Run: func() { nav.Open("kanban", slug) }},
			}
		},
	})
})
