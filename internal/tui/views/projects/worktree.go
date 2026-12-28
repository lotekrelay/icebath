package projects

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the worktrees view.
const (
	tabManaged  = "managed"
	tabMine     = "mine"
	tabArchives = "archives"
	tabBranches = "branches"
	tabOutside  = "outside"
	tabGit      = "git"
)

// worktreePlace is the view's starting point, taken from the /worktree argument.
type worktreePlace struct {
	tab    string
	verb   string                    // Action to offer right away: "new", "prune", "restore", "finish" or "recreate"
	name   string                    // Name for a new worktree, or the name of an archive
	path   string                    // Folder to restore to, or the worktree to settle
	choice string                    // Choice for settling
	prune  *worktreesv1.PruneRequest // Cleanup options
}

// parseWorktree reads the /worktree argument.
func parseWorktree(arg string) worktreePlace {
	words, given := options(split(arg), "path", "older-than")
	if len(words) == 0 {
		return worktreePlace{tab: tabManaged}
	}
	nth := func(n int) string {
		if n < len(words) {
			return words[n]
		}
		return ""
	}
	switch strings.ToLower(words[0]) {
	case "list", "ls":
		return worktreePlace{tab: tabGit}
	case "mine":
		return worktreePlace{tab: tabMine}
	case "new", "add", "create":
		return worktreePlace{tab: tabMine, verb: "new", name: nth(1)}
	case "prune", "gc", "clean":
		request := &worktreesv1.PruneRequest{TreesOnly: has(given, "trees-only"), BranchesOnly: has(given, "branches-only"), Sweep: true}
		if days, err := strconv.ParseFloat(given["older-than"], 64); err == nil && days >= 0 {
			request.OlderThan = &days
		}
		return worktreePlace{tab: tabManaged, verb: "prune", prune: request}
	case "restore":
		return worktreePlace{tab: tabArchives, verb: "restore", name: nth(1), path: given["path"]}
	case "finish":
		return worktreePlace{tab: tabMine, verb: "finish", choice: strings.ToLower(nth(1)), path: nth(2)}
	case "recreate":
		return worktreePlace{tab: tabMine, verb: "recreate"}
	}
	return worktreePlace{tab: tabManaged}
}

// worktreeService returns a client for the server's worktrees.
func worktreeService(env *kit.Env) worktreesv1connect.WorktreeServiceClient {
	return worktreesv1connect.NewWorktreeServiceClient(env.Conn())
}

// worktreesView shows the worktrees in the session's repository.
func worktreesView(arg string) element.Node {
	return worktreesPage(worktreesProps{place: parseWorktree(arg)})
}

// worktreesIn is the page for the worktrees in a folder's repository.
func worktreesIn(folder string) element.Node {
	return worktreesPage(worktreesProps{place: worktreePlace{tab: tabManaged}, folder: folder})
}

// worktreesProps are worktreesPage's props.
type worktreesProps struct {
	place  worktreePlace
	folder string // A folder in the repository to show. Empty means the session's folder.
}

// repository is the repository shown in a worktrees view. Its methods are the actions available there.
type repository struct {
	env     *kit.Env
	session kit.Session
	folder  string // Folder to look up
	root    string // Repository root, or empty if the folder is not in a repository
	reload  func()
}

var worktreesPage = component.New(func(c *state.Ctx, props worktreesProps) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	other, setOther := state.UseState(c, props.folder)
	older, setOlder := state.UseState(c, -1.0)
	folder := repositoryOf(kit.Or(other, workFolder(env, session)))
	client := worktreeService(env)
	status := kit.UseQuery(c, func(ctx context.Context) (*worktreesv1.StatusResponse, error) {
		return client.Status(ctx, &worktreesv1.StatusRequest{Directory: folder})
	}, folder)
	root := status.Value.GetRepo()
	audit := kit.UseQuery(c, func(ctx context.Context) (*worktreesv1.AuditResponse, error) {
		if root == "" {
			return nil, nil
		}
		request := &worktreesv1.AuditRequest{Directory: folder}
		if older >= 0 {
			request.OlderThan = &older
		}
		return client.Audit(ctx, request)
	}, folder, root, older)
	owned := kit.UseQuery(c, func(ctx context.Context) (*worktreesv1.OwnedResponse, error) {
		if session.ID == "" {
			return nil, nil
		}
		return client.Owned(ctx, &worktreesv1.OwnedRequest{SessionId: session.ID})
	}, session.ID, session.Folder)
	reload := func() {
		status.Reload()
		audit.Reload()
		owned.Reload()
	}
	repo := repository{env: env, session: session, folder: folder, root: root, reload: reload}
	keep := ""
	for _, t := range audit.Value.GetTrees() {
		if session.Folder != "" && within(session.Folder, t.GetPath()) {
			keep = t.GetPath()
		}
	}
	// The command's action has to wait until it is known whether the folder is in a repository.
	begun, known := state.UseRef(c, false), status.Loaded || status.Err != nil
	state.UseEffect(c, func() state.Cleanup {
		if known && !begun.Current {
			begun.Current = true
			repo.begin(props.place)
		}
		return nil
	}, state.On(known))

	filter := kit.Action{Label: kit.T("Filter by age"), Key: "t", Hidden: root == "", Do: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Filter by age"), Label: kit.T("Days"), Placeholder: "7", Optional: true, Yes: kit.T("Show"),
			Hint: kit.T("Suggest removing only worktrees that were unused for at least this many days. Leave it empty to ignore the age."),
			Submit: func(_ context.Context, text string) error {
				if text == "" {
					setOlder(-1)
					return nil
				}
				days, err := strconv.ParseFloat(text, 64)
				if err != nil || days < 0 {
					return errorSaid(kit.T("Enter a number of days, such as 7."))
				}
				setOlder(days)
				return nil
			},
		})
	}}
	inRepo := func(content func(*worktreesv1.AuditResponse) element.Node) element.Node {
		if root == "" {
			return kit.Empty(kit.T("This folder is not in a git repository, so it does not have worktrees. Use \"Another folder\" to open a different repository."))
		}
		return kit.Load(audit, content)
	}
	count := func(n int) string {
		if n == 0 {
			return ""
		}
		return kit.Number(n)
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("New worktree"), Key: "a", Primary: true, Disabled: root == "" && session.ID == "", Do: func() { repo.create("") }},
		{Label: kit.T("Clean up"), Key: "p", Disabled: root == "", Do: func() { repo.prune(&worktreesv1.PruneRequest{Sweep: true, Keep: keep}) }},
		{Label: kit.T("Another folder"), Key: "f", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Another folder"), Label: kit.T("Folder"), Value: folder, Optional: true, Yes: kit.T("Show"),
				Hint: kit.T("The full path to a folder in the repository, on the server's computer. Leave it empty to use the session's folder."),
				Submit: func(_ context.Context, path string) error {
					setOther(strings.TrimSpace(path))
					return nil
				},
			})
		}},
		filter,
		{Label: kit.T("Reload"), Key: "r", Do: reload},
	}}, kit.Load(status, func(*worktreesv1.StatusResponse) element.Node {
		about := kit.T("Repository: %s", root)
		if root == "" {
			about = kit.T("Folder: %s", kit.Or(folder, "-"))
		}
		if older >= 0 {
			about = joined(about, kit.T("unused for %s days or more", kit.Number(older)))
		}
		a := audit.Value
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			kit.Quiet(about),
			kit.Tabs(props.place.tab,
				kit.Tab{ID: tabManaged, Label: kit.T("Worktrees"), Badge: count(len(a.GetTrees())),
					Content: inRepo(func(r *worktreesv1.AuditResponse) element.Node { return managedTable(repo, r) })},
				kit.Tab{ID: tabMine, Label: kit.T("This session"), Badge: count(len(owned.Value.GetTrees())),
					Content: ownedTab(ownedProps{repo: repo, owned: owned})},
				kit.Tab{ID: tabArchives, Label: kit.T("Archives"), Badge: count(len(a.GetArchives())),
					Content: inRepo(func(r *worktreesv1.AuditResponse) element.Node { return archivesTable(repo, r) })},
				kit.Tab{ID: tabBranches, Label: kit.T("Branches"), Badge: count(len(a.GetBranches())),
					Content: inRepo(func(r *worktreesv1.AuditResponse) element.Node { return branchesTable(r) })},
				kit.Tab{ID: tabOutside, Label: kit.T("Elsewhere"), Badge: count(len(a.GetExternal())),
					Content: inRepo(func(r *worktreesv1.AuditResponse) element.Node { return outsideTable(repo, r) })},
				kit.Tab{ID: tabGit, Label: kit.T("Git list"), Content: gitList(gitListProps{folder: folder, mark: a})},
			),
		)
	}))
})

// repositoryOf returns the repository's folder for a folder inside a worktree that icebath made, and any other folder unchanged. The
// server lists worktrees only for the repository itself.
func repositoryOf(folder string) string {
	if root, _, ok := strings.Cut(slashed(folder)+"/", "/.worktrees/"); ok {
		return root
	}
	return folder
}

// begin offers the action from the slash command's argument.
func (r repository) begin(p worktreePlace) {
	switch p.verb {
	case "new":
		r.create(p.name)
	case "prune":
		if p.prune != nil {
			r.prune(p.prune)
		}
	case "restore":
		if p.name != "" {
			r.restore(p.name, p.path)
		}
	case "finish", "recreate":
		if r.session.ID == "" {
			return
		}
		if p.verb == "recreate" {
			r.env.Go(kit.T("Recreate the worktree"), r.recreate)
			return
		}
		r.env.Go(kit.T("Settle the worktrees"), func(ctx context.Context) error {
			owned, err := worktreeService(r.env).Owned(ctx, &worktreesv1.OwnedRequest{SessionId: r.session.ID})
			if err != nil {
				return err
			}
			for _, t := range owned.GetTrees() {
				if p.path != "" && (t.GetTree().GetPath() == p.path || baseOf(t.GetTree().GetPath()) == p.path) {
					r.settle(t.GetTree(), r.session.ID)
					return nil
				}
			}
			r.finish(owned.GetTrees(), p.choice, "")
			return nil
		})
	}
}

// errorSaid is an error from the client itself, in the window's language.
type errorSaid string

func (e errorSaid) Error() string { return string(e) }

// managedTable lists the worktrees that icebath made, with a cleanup verdict for each.
func managedTable(repo repository, r *worktreesv1.AuditResponse) element.Node {
	tree := func(t *worktreesv1.TreeRecord) *worktreesv1.Tree {
		return &worktreesv1.Tree{Path: t.GetPath(), Branch: t.GetBranch(), Repo: r.GetRepo()}
	}
	return kit.Table(kit.TableProps[*worktreesv1.TreeRecord]{
		Label: kit.T("Worktrees"), Items: r.GetTrees(), Key: (*worktreesv1.TreeRecord).GetPath, Filter: len(r.GetTrees()) > 8,
		Empty:  kit.T("The repository has no worktrees in its .worktrees folder. Use \"New worktree\" to create a worktree on its own branch."),
		OnOpen: func(t *worktreesv1.TreeRecord) { repo.open(tree(t), recordFacts(t)...) },
		Columns: []kit.Column[*worktreesv1.TreeRecord]{
			{Title: kit.T("Worktree"), Width: style.Fr(2), Text: (*worktreesv1.TreeRecord).GetName},
			{Title: kit.T("Branch"), Width: style.Fr(2), Text: func(t *worktreesv1.TreeRecord) string { return kit.Or(t.GetBranch(), kit.T("detached")) }},
			{Title: kit.T("Unused for"), Width: 14, Text: func(t *worktreesv1.TreeRecord) string { return days(t.GetAgeDays()) }},
			{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(t *worktreesv1.TreeRecord) string { return megabytes(t.SizeMb) }},
			{Title: kit.T("Cleanup"), Width: 22, Text: func(t *worktreesv1.TreeRecord) string { said, _ := verdict(t.GetVerdict()); return said },
				Tone: func(t *worktreesv1.TreeRecord) style.Tone { _, tone := verdict(t.GetVerdict()); return tone }},
			{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*worktreesv1.TreeRecord).GetReason},
		},
		Actions: func(t *worktreesv1.TreeRecord) []kit.Action { return repo.treeActions(tree(t), "") },
	})
}

// recordFacts returns the cleanup details for a worktree.
func recordFacts(t *worktreesv1.TreeRecord) []kit.Fact {
	said, tone := verdict(t.GetVerdict())
	owner := t.GetOwner()
	if t.GetManaged() {
		owner = joined(owner, kit.T("cleans up its own worktrees"))
	}
	return []kit.Fact{
		{Label: kit.T("Created for"), Value: madeFor(t.GetKind())},
		{Label: kit.T("Belongs to"), Value: owner},
		{Label: kit.T("Unused for"), Value: days(t.GetAgeDays())},
		{Label: kit.T("Size"), Value: megabytes(t.SizeMb)},
		{Label: kit.T("Cleanup"), Value: said, Tone: tone},
		{Label: kit.T("Why"), Value: t.GetReason()},
		{Label: kit.T("Untracked files"), Value: strings.Join(t.GetUntracked(), "\n")},
	}
}

// madeFor describes a worktree's purpose.
func madeFor(kind string) string {
	switch kind {
	case "session":
		return kit.T("A session")
	case "subagent":
		return kit.T("A subagent")
	case "task":
		return kit.T("A task")
	case "":
		return ""
	}
	return kit.Humanize(kind)
}

// outsideTable lists the worktrees outside the .worktrees folder. A cleanup never touches them.
func outsideTable(repo repository, r *worktreesv1.AuditResponse) element.Node {
	stand := func(t *worktreesv1.ExternalTree) (string, style.Tone) {
		switch {
		case t.GetMissing():
			return kit.T("Folder missing"), style.Danger
		case t.GetLocked():
			return kit.T("Locked"), style.Warning
		}
		return kit.T("Present"), style.Success
	}
	tree := func(t *worktreesv1.ExternalTree) *worktreesv1.Tree {
		return &worktreesv1.Tree{Path: t.GetPath(), Branch: t.GetBranch(), Repo: r.GetRepo()}
	}
	return kit.Table(kit.TableProps[*worktreesv1.ExternalTree]{
		Label: kit.T("Worktrees elsewhere"), Items: r.GetExternal(), Key: (*worktreesv1.ExternalTree).GetPath,
		Empty: kit.T("The repository has no worktrees outside its .worktrees folder. A cleanup never touches worktrees there."),
		OnOpen: func(t *worktreesv1.ExternalTree) {
			said, tone := stand(t)
			repo.open(tree(t), kit.Fact{Label: kit.T("Folder"), Value: said, Tone: tone})
		},
		Columns: []kit.Column[*worktreesv1.ExternalTree]{
			{Title: kit.T("Folder"), Width: style.Fr(2), Text: (*worktreesv1.ExternalTree).GetPath},
			{Title: kit.T("Branch"), Width: style.Fr(1), Text: func(t *worktreesv1.ExternalTree) string { return kit.Or(t.GetBranch(), kit.T("detached")) }},
			{Title: kit.T("State"), Width: 16, Text: func(t *worktreesv1.ExternalTree) string { said, _ := stand(t); return said },
				Tone: func(t *worktreesv1.ExternalTree) style.Tone { _, tone := stand(t); return tone }},
		},
		Actions: func(t *worktreesv1.ExternalTree) []kit.Action {
			if t.GetMissing() {
				return nil
			}
			return repo.treeActions(tree(t), "")
		},
	})
}

// branchesTable lists the local branches, with a cleanup verdict for each.
func branchesTable(r *worktreesv1.AuditResponse) element.Node {
	return kit.Table(kit.TableProps[*worktreesv1.Branch]{
		Label: kit.T("Branches"), Items: r.GetBranches(), Key: (*worktreesv1.Branch).GetName, Filter: len(r.GetBranches()) > 8,
		Empty: kit.T("There are no local branches to show."),
		Columns: []kit.Column[*worktreesv1.Branch]{
			{Title: kit.T("Branch"), Width: style.Fr(2), Text: (*worktreesv1.Branch).GetName},
			{Title: kit.T("Cleanup"), Width: 12, Text: func(b *worktreesv1.Branch) string { said, _ := verdict(b.GetVerdict()); return said },
				Tone: func(b *worktreesv1.Branch) style.Tone { _, tone := verdict(b.GetVerdict()); return tone }},
			{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*worktreesv1.Branch).GetReason},
		},
	})
}

// archivesTable lists the archived worktrees.
func archivesTable(repo repository, r *worktreesv1.AuditResponse) element.Node {
	return kit.Table(kit.TableProps[*worktreesv1.Archive]{
		Label: kit.T("Archives"), Items: r.GetArchives(), Key: (*worktreesv1.Archive).GetRef, Filter: len(r.GetArchives()) > 8,
		Empty: kit.T("There are no archives. When you archive a worktree, its work is kept here and you can restore it later."),
		OnOpen: func(a *worktreesv1.Archive) {
			repo.env.Show(a.GetName(), kit.Facts(
				kit.Fact{Label: kit.T("Original folder"), Value: a.GetPath()},
				kit.Fact{Label: kit.T("Branch"), Value: a.GetBranch()},
				kit.Fact{Label: kit.T("Archived"), Value: kit.When(at(a.GetCreated()))},
				kit.Fact{Label: kit.T("Why"), Value: a.GetReason()},
				kit.Fact{Label: kit.T("Commit"), Value: a.GetSha()},
				kit.Fact{Label: kit.T("Stored as"), Value: a.GetRef()},
				kit.Fact{Label: kit.T("Not saved"), Value: strings.Join(skipped(a.GetSkipped()), "\n"), Tone: style.Warning},
			))
		},
		Columns: []kit.Column[*worktreesv1.Archive]{
			{Title: kit.T("Archive"), Width: style.Fr(2), Text: (*worktreesv1.Archive).GetName},
			{Title: kit.T("Branch"), Width: style.Fr(2), Text: (*worktreesv1.Archive).GetBranch},
			{Title: kit.T("Archived"), Width: 17, Text: func(a *worktreesv1.Archive) string { return kit.Short(at(a.GetCreated())) }},
			{Title: kit.T("Why"), Width: style.Fr(1), Quiet: true, Text: (*worktreesv1.Archive).GetReason},
		},
		Actions: func(a *worktreesv1.Archive) []kit.Action {
			return []kit.Action{{Label: kit.T("Restore"), Key: "b", Primary: true, Do: func() { repo.restore(a.GetName(), "") }}}
		},
	})
}

// gitListProps are gitList's props.
type gitListProps struct {
	folder string
	mark   *worktreesv1.AuditResponse // A new value reloads the list
}

// gitList shows git's own list of a repository's worktrees.
var gitList = component.New(func(c *state.Ctx, props gitListProps) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*worktreesv1.ListResponse, error) {
		return worktreeService(env).List(ctx, &worktreesv1.ListRequest{Directory: props.folder})
	}, props.folder, props.mark)
	return kit.Load(listed, func(r *worktreesv1.ListResponse) element.Node {
		if r.GetRepo() == "" {
			return kit.Empty(kit.T("This folder is not in a git repository, so git does not list any worktrees for it."))
		}
		return component.Stream(component.StreamProps{
			Props: component.Props{Label: kit.T("Worktrees"), Style: kit.Fill}, Content: r.GetLines(),
		})
	})
})

// treeActions returns the actions for a worktree. The given session settles the worktree. If session is empty, the owner does.
func (r repository) treeActions(t *worktreesv1.Tree, session string) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Work here"), Key: "m", Hidden: r.session.ID == "" || within(r.session.Folder, t.GetPath()),
			Confirm: kit.T("Move the chat's session to %s? Its next commands and file changes happen there.", t.GetPath()),
			Run: func(ctx context.Context) error {
				answer, err := worktreeService(r.env).Enter(ctx, &worktreesv1.EnterRequest{
					SessionId: r.session.ID, Tree: t, RequestId: uuid.NewString(),
				})
				if err == nil {
					r.env.Notify(style.Success, kit.T("Session moved"), strings.Join(answer.GetLines(), "\n"))
					r.reload()
				}
				return err
			}},
		{Label: kit.T("Settle"), Key: "s", Do: func() { r.settle(t, session) }},
		{Label: kit.T("Show the files"), Key: "o", Do: func() { r.env.Open("files", t.GetPath()) }},
	}
}

// open opens a worktree's page with additional details.
func (r repository) open(t *worktreesv1.Tree, facts ...kit.Fact) {
	r.env.Push(baseOf(t.GetPath()), treePage(treePageProps{repo: r, tree: t, facts: facts}))
}

// treePageProps are treePage's props.
type treePageProps struct {
	repo  repository
	tree  *worktreesv1.Tree
	facts []kit.Fact
}

// treePage is a worktree's page: its unsaved work, whether it is in use, and other details.
var treePage = component.New(func(c *state.Ctx, props treePageProps) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	t, repo := props.tree, props.repo
	repo.session = session
	holds := kit.UseQuery(c, func(ctx context.Context) (*worktreesv1.StateResponse, error) {
		return worktreeService(env).State(ctx, &worktreesv1.StateRequest{Tree: t, SessionId: session.ID})
	}, t.GetPath(), session.ID)
	reload := repo.reload
	repo.reload = func() {
		reload()
		holds.Reload()
	}
	actions := append(repo.treeActions(t, ""), kit.Action{Label: kit.T("Refresh"), Key: "r", Do: holds.Reload})
	return kit.Body(kit.BodyProps{Actions: actions}, kit.Load(holds, func(r *worktreesv1.StateResponse) element.Node {
		work, tone := treeState(r.GetState())
		use, busy := kit.T("Nobody else is using it."), style.Neutral
		if r.GetInUse() {
			use, busy = kit.T("A process or another session is using it."), style.Warning
		}
		facts := []kit.Fact{
			{Label: kit.T("Folder"), Value: t.GetPath()},
			{Label: kit.T("Branch"), Value: kit.Or(t.GetBranch(), kit.T("detached"))},
			{Label: kit.T("Repository"), Value: t.GetRepo()},
			{Label: kit.T("Unsaved work"), Value: work, Tone: tone},
			{Label: kit.T("In use"), Value: use, Tone: busy},
		}
		return scrolled(kit.Facts(append(facts, props.facts...)...))
	}))
})

// treeState describes a worktree's unsaved work, which exists nowhere else.
func treeState(state string) (string, style.Tone) {
	switch state {
	case "dirty":
		return kit.T("Uncommitted changes"), style.Warning
	case "unpushed":
		return kit.T("Unpushed commits"), style.Warning
	case "":
		return kit.T("Nothing unsaved"), style.Success
	}
	return kit.Humanize(state), style.Neutral
}

// verdict describes a cleanup verdict for a worktree or a branch.
func verdict(code string) (string, style.Tone) {
	switch code {
	case "keep":
		return kit.T("Keep"), style.Success
	case "reap", "remove":
		return kit.T("Remove"), style.Warning
	case "reap-keep-branch", "remove-keep-branch":
		return kit.T("Remove, keep branch"), style.Warning
	case "reap-archive", "archive-remove":
		return kit.T("Archive and remove"), style.Warning
	case "delete":
		return kit.T("Delete"), style.Warning
	case "skip-young":
		return kit.T("Too new, stays"), style.Success
	case "skip-live-lock":
		return kit.T("Locked, stays"), style.Success
	case "skip-live-process":
		return kit.T("In use, stays"), style.Success
	case "skip-managed":
		return kit.T("Left to its owner"), style.Success
	}
	return kit.Humanize(code), style.Neutral
}

// days formats a number of days.
func days(n float64) string {
	if n < 0 {
		return "-"
	}
	d := time.Duration(math.Round(n*24)) * time.Hour
	if d < time.Hour {
		return kit.T("under an hour")
	}
	return kit.Span(d)
}

// megabytes formats a worktree's size, or returns a dash if it was not measured.
func megabytes(mb *int32) string {
	if mb == nil {
		return "-"
	}
	return kit.Size(float64(*mb) * 1024 * 1024)
}

// skipped returns a line for each file that is missing from an archive.
func skipped(files []*worktreesv1.Skipped) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = kit.T("%s, too large at %s", f.GetPath(), kit.Size(float64(f.GetBytes())))
	}
	return out
}
