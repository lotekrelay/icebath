package projects

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// reposTab lists the repositories found on the disk and in session folders.
var reposTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	found := kit.UseQuery(c, func(ctx context.Context) (*projectsv1.ReposResponse, error) {
		return projectService(env).Repos(ctx, &projectsv1.ReposRequest{})
	})
	policy := found.Value.GetPolicy()
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Search the server's disk"), Key: "s", Disabled: !policy.GetEnabled() || len(policy.GetRoots()) == 0,
			Do: func() { scanServer(env, found.Reload) }},
		{Label: kit.T("Search from this window"), Key: "c", Hidden: !here(env), Disabled: !policy.GetEnabled(),
			Do: func() { scanHere(env, policy, found.Reload) }},
		{Label: kit.T("Search settings"), Key: "w", Do: func() { env.Open(kit.SettingsView, "projects") }},
		{Label: kit.T("Reload"), Key: "r", Do: found.Reload},
	}}, kit.Load(found, func(r *projectsv1.ReposResponse) element.Node {
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			kit.Quiet(policySaid(r.GetPolicy())),
			kit.Table(kit.TableProps[*projectsv1.Found]{
				Label: kit.T("Repositories"), Items: r.GetRepos(), Key: (*projectsv1.Found).GetRoot, Filter: len(r.GetRepos()) > 8,
				Empty:  kit.T("No repositories were found yet. Repositories from sessions show here, and repositories on the disk show after a search."),
				OnOpen: func(f *projectsv1.Found) { env.Push(f.GetLabel(), folderPage(f.GetRoot())) },
				Columns: []kit.Column[*projectsv1.Found]{
					{Title: kit.T("Repository"), Width: style.Fr(1), Text: (*projectsv1.Found).GetLabel},
					{Title: kit.T("Sessions"), Width: 11, Align: style.End, Text: func(f *projectsv1.Found) string { return kit.Number(f.GetSessions()) }},
					{Title: kit.T("Active"), Width: 17, Text: func(f *projectsv1.Found) string { return kit.Short(at(f.GetActive())) }},
					{Title: kit.T("Folder"), Width: style.Fr(3), Quiet: true, Text: (*projectsv1.Found).GetRoot},
				},
				Actions: func(f *projectsv1.Found) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Make it a project"), Key: "p", Do: func() {
							createProject(env, &projectsv1.CreateRequest{Name: f.GetLabel(), Folders: []string{f.GetRoot()}}, found.Reload)
						}},
						{Label: kit.T("Show the files"), Key: "o", Do: func() { env.Open("files", f.GetRoot()) }},
						{Label: kit.T("Worktrees"), Key: "t", Do: func() { env.Push(kit.T("Worktrees"), worktreesIn(f.GetRoot())) }},
						{Label: kit.T("About the folder"), Key: "i", Do: func() { env.Push(f.GetLabel(), folderPage(f.GetRoot())) }},
					}
				},
			}),
		)
	}))
})

// policySaid describes the profile's settings for finding repositories.
func policySaid(d *projectsv1.Discovery) string {
	switch {
	case !d.GetEnabled():
		return kit.T("Searching the disk for repositories is turned off, so only repositories from sessions show here. You can turn it on in the settings.")
	case len(d.GetRoots()) == 0:
		return kit.T("No search folders are set, so only repositories from sessions and from searches in this window show here.")
	case len(d.GetExcluded()) > 0:
		return kit.T("Searched folders: %s. Excluded: %s.", strings.Join(d.GetRoots(), ", "), strings.Join(d.GetExcluded(), ", "))
	}
	return kit.T("Searched folders: %s.", strings.Join(d.GetRoots(), ", "))
}

// scanServer asks the server to search the folders from its settings for repositories.
func scanServer(env *kit.Env, reload func()) {
	env.Task(kit.Task{Title: kit.T("Search for repositories"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The server is searching its disk"), 0, 0)
		r, err := projectService(env).Repos(ctx, &projectsv1.ReposRequest{Scan: true})
		if err != nil {
			return err
		}
		sayFound(log, r.GetRepos())
		reload()
		return nil
	}})
}

// sayFound writes the known repositories to a log.
func sayFound(log *kit.Log, repos []*projectsv1.Found) {
	for _, f := range repos {
		log.Line(f.GetRoot())
	}
	log.Say(style.Success, kit.N(len(repos), "The server knows %d repository.", "The server knows %d repositories.", len(repos)))
}

// scanHere searches folders on this computer for repositories and saves the results on the server. If the settings do not list any
// folders, it asks for a folder first.
func scanHere(env *kit.Env, policy *projectsv1.Discovery, reload func()) {
	run := func(roots []string) {
		env.Task(kit.Task{Title: kit.T("Search for repositories"), Run: func(ctx context.Context, log *kit.Log) error {
			found, err := search(ctx, roots, policy.GetExcluded(), func(folder string, n int) {
				log.Progress(kit.N(n, "%d repository so far, searching %s", "%d repositories so far, searching %s", n, folder), 0, 0)
			})
			if err != nil {
				return err
			}
			r, err := projectService(env).Record(ctx, &projectsv1.RecordRequest{Repos: found, Policy: policy})
			if err != nil {
				return err
			}
			log.Line(kit.N(len(found), "The search found %d repository.", "The search found %d repositories.", len(found)))
			if !r.GetAccepted() {
				log.Say(style.Warning, kit.T("The server did not save the results, because the search settings changed in the meantime. Search again."))
				reload()
				return nil
			}
			sayFound(log, r.GetRepos())
			reload()
			return nil
		}})
	}
	if len(policy.GetRoots()) > 0 {
		run(policy.GetRoots())
		return
	}
	env.PickFile(kit.FilePick{Title: kit.T("Folder to search"), Folder: true, Pick: func(_ context.Context, path string) error {
		run([]string{path})
		return nil
	}})
}

// Limits for a search, so that it finishes on any disk.
const (
	searchRepos   = 500
	searchFolders = 200_000
)

// search returns the git repositories in roots and below them. It skips hidden folders, installed packages and excluded folders, and
// does not look for more repositories inside a repository. It calls progress while it runs.
func search(ctx context.Context, roots, excluded []string, progress func(folder string, found int)) ([]*projectsv1.Found, error) {
	absolute := func(p string) string {
		home, err := os.UserHomeDir()
		switch {
		case err != nil:
		case p == "~":
			p = home
		case strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`):
			p = filepath.Join(home, p[2:])
		case !filepath.IsAbs(p):
			p = filepath.Join(home, p)
		}
		return filepath.Clean(p)
	}
	skip := make([]string, len(excluded))
	for i, p := range excluded {
		skip[i] = absolute(p)
	}
	var found []*projectsv1.Found
	seen, visited := map[string]bool{}, 0
	for _, root := range roots {
		top := absolute(root)
		err := filepath.WalkDir(top, func(p string, entry fs.DirEntry, err error) error {
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case err != nil && p == top:
				return errors.New(kit.T("The folder %s could not be read.", top))
			case err != nil && entry != nil && entry.IsDir():
				return filepath.SkipDir
			case err != nil || !entry.IsDir():
				return nil
			}
			if visited++; visited >= searchFolders || len(found) >= searchRepos {
				return filepath.SkipAll
			}
			if visited%500 == 1 {
				progress(p, len(found))
			}
			if p != top && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") ||
				slices.ContainsFunc(skip, func(s string) bool { return within(p, s) }) {
				return filepath.SkipDir
			}
			if info, err := os.Stat(filepath.Join(p, ".git")); err != nil || !info.IsDir() {
				return nil
			}
			if !seen[p] {
				seen[p] = true
				found = append(found, &projectsv1.Found{Root: p, Label: filepath.Base(p)})
			}
			return filepath.SkipDir
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

// folderTab shows a folder's project and details, and lets the user look at another folder. It starts with the given folder, or with
// the session's folder if start is empty.
var folderTab = component.New(func(c *state.Ctx, start string) element.Node {
	env := kit.Use(c)
	folder, setFolder := state.UseState(c, start)
	return folderFacts(folderProps{folder: folder, another: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Another folder"), Label: kit.T("Folder"), Value: folder, Optional: true, Yes: kit.T("Show"),
			Hint: kit.T("The folder's full path on the server's computer. Leave it empty to show the session's folder."),
			Submit: func(_ context.Context, path string) error {
				setFolder(strings.TrimSpace(path))
				return nil
			},
		})
	}})
})

// folderPage is a folder's page.
func folderPage(folder string) element.Node {
	return kit.Body(kit.BodyProps{Plain: true}, folderFacts(folderProps{folder: folder}))
}

// folderProps are the props of folderFacts.
type folderProps struct {
	folder  string // Empty means the session's folder, or the server's starting folder
	another func() // Asks for another folder. Nil hides the action.
}

// folderAnswer is the server's information about a folder.
type folderAnswer struct {
	located *projectsv1.LocateResponse
	facts   *projectsv1.FactsResponse
}

// folderFacts shows a folder's project, its branch, and the build and test information that the agent receives.
func folderFacts(props folderProps) element.Node {
	return element.New(renderFacts, props)
}

func renderFacts(c *state.Ctx, props folderProps) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	signal := useSignal(c, "projects")
	asked := kit.UseQuery(c, func(ctx context.Context) (*folderAnswer, error) {
		client := projectService(env)
		located, err := client.Locate(ctx, &projectsv1.LocateRequest{Folder: props.folder, Session: session.ID})
		if err != nil {
			return nil, err
		}
		facts, err := client.Facts(ctx, &projectsv1.FactsRequest{Folder: props.folder, Session: session.ID})
		if err != nil {
			return nil, err
		}
		return &folderAnswer{located: located, facts: facts}, nil
	}, props.folder, session.ID, session.Folder, signal)
	var folder string
	var project *projectsv1.Project
	if a := asked.Value; a != nil {
		folder, project = a.located.GetFolder(), a.located.GetProject()
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Folder"), Actions: []kit.Action{
		{Label: kit.T("Open project"), Key: "g", Primary: true, Hidden: project == nil,
			Do: func() { openProject(env, project.GetId(), project.GetName()) }},
		{Label: kit.T("Make it a project"), Key: "p", Primary: true, Hidden: project != nil || folder == "", Do: func() {
			createProject(env, &projectsv1.CreateRequest{Name: baseOf(folder), Folders: []string{folder}}, asked.Reload)
		}},
		{Label: kit.T("Add it to a project"), Key: "a", Hidden: project != nil || folder == "", Do: func() {
			pickProject(env, kit.T("Project to add the folder to"), func(_ context.Context, id string) error {
				addFolder(env, id, folder, asked.Reload)
				return nil
			})
		}},
		{Label: kit.T("Show the files"), Key: "o", Hidden: folder == "", Do: func() { env.Open("files", folder) }},
		{Label: kit.T("Another folder"), Key: "f", Hidden: props.another == nil, Do: props.another},
	}}, kit.Load(asked, func(a *folderAnswer) element.Node {
		belongs := kit.T("None")
		if project != nil {
			belongs = project.GetName()
		}
		about := []kit.Fact{
			{Label: kit.T("Folder"), Value: kit.Or(folder, "-")},
			{Label: kit.T("Project"), Value: belongs},
			{Label: kit.T("Branch"), Value: kit.Or(a.located.GetBranch(), kit.T("Not in a git checkout"))},
		}
		if !a.facts.GetFound() {
			return scrolled(kit.Facts(about...),
				kit.Quiet(kit.T("This folder does not describe how to build or test it, so the agent does not receive that information.")))
		}
		about = append(about,
			kit.Fact{Label: kit.T("Top folder"), Value: a.facts.GetRoot()},
			kit.Fact{Label: kit.T("Built from"), Value: strings.Join(a.facts.GetManifests(), ", ")},
			kit.Fact{Label: kit.T("Package managers"), Value: strings.Join(a.facts.GetManagers(), ", ")},
			kit.Fact{Label: kit.T("Test commands"), Value: strings.Join(a.facts.GetVerify(), "\n")},
			kit.Fact{Label: kit.T("Instructions"), Value: strings.Join(a.facts.GetContextFiles(), ", "),
				Hint: kit.T("Files that tell the agent how to work here.")},
		)
		return scrolled(kit.Facts(about...))
	}))
}
