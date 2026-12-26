package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	worktreesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// worktreesView lists the git worktrees in the session's repository and the worktrees the session owns, and makes, enters, settles,
// prunes and restores them.
func worktreesView() View {
	return View{
		Target: "worktrees", Also: []string{"worktree"}, Title: "Worktrees",
		About: "Git worktrees where sessions work, their cleanup and their archives", Group: GroupWorkspace,
		Words:  "git worktree branch checkout isolate prune archive restore settle",
		Render: func(open Open) m.Node { return worktreesPage(open) },
	}
}

// worktreesItem is one row in the repository's list: a worktree under .worktrees, one outside it, an archive or a local branch.
type worktreesItem struct {
	// record is a worktree under .worktrees, with the audit's verdict
	record *worktreesv1.TreeRecord
	// external is a worktree outside .worktrees
	external *worktreesv1.ExternalTree
	// archive is the snapshot of a removed worktree
	archive *worktreesv1.Archive
	// branch is a local branch, with the audit's verdict
	branch *worktreesv1.Branch
}

// worktreesMine is one row in the session's list: a worktree it owns, or one it or a subagent works in.
type worktreesMine struct {
	// owned is a worktree the session owns
	owned *worktreesv1.OwnedTree
	// used is a worktree the session or a subagent works in that the session does not own
	used *agentv1.SessionWorktree
}

// worktreesRepo is the session's repository and its audit.
type worktreesRepo struct {
	// repo is the repository's root, empty when the folder is in no git repository
	repo string
	// audit is the audit of the repository's worktrees, branches and archives
	audit *worktreesv1.AuditResponse
}

// worktreesSession is the session's own worktrees and the worktrees it and its subagents work in.
type worktreesSession struct {
	// owned are the worktrees the session owns, oldest first
	owned []*worktreesv1.OwnedTree
	// used are the worktrees the session and its subagents work in, without those in owned
	used []*agentv1.SessionWorktree
}

// worktreesVerdict says in words what pruning does with a worktree, by the audit's verdict code.
func worktreesVerdict(w *lang.Language, verdict string) (badge, said string, tone core.Tone) {
	switch verdict {
	case "keep":
		return w.T("kept"), w.T("Pruning keeps it."), core.ToneGood
	case "reap":
		return w.T("removable"), w.T("Pruning removes it."), core.ToneWarn
	case "reap-keep-branch":
		return w.T("removable"), w.T("Pruning removes it and keeps its branch."), core.ToneWarn
	case "reap-archive":
		return w.T("archivable"), w.T("Pruning saves its work to an archive and removes it."), core.ToneWarn
	}
	return verdict, verdict, core.ToneInfo
}

// worktreesStep says in words what the automatic sweep does with a worktree, by the sweep's action code.
func worktreesStep(w *lang.Language, action string) string {
	switch action {
	case "remove":
		return w.T("remove")
	case "remove-keep-branch":
		return w.T("remove, keep the branch")
	case "archive-remove":
		return w.T("archive and remove")
	case "skip-young":
		return w.T("skip, too new")
	case "skip-live-lock":
		return w.T("skip, locked")
	case "skip-live-process":
		return w.T("skip, in use")
	case "skip-kanban":
		return w.T("skip, a task board worktree")
	}
	return action
}

// worktreesWork says in words whether a worktree has work that removing it would lose, by its state code.
func worktreesWork(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "dirty":
		return w.T("Uncommitted changes"), core.ToneWarn
	case "unpushed":
		return w.T("Unpushed commits"), core.ToneWarn
	}
	return w.T("Clean, with every commit pushed"), core.ToneGood
}

// worktreesOutcome says in words what settling did with a worktree, by its outcome code.
func worktreesOutcome(w *lang.Language, outcome string) string {
	switch outcome {
	case "kept":
		return w.T("Kept")
	case "removed":
		return w.T("Removed, with nothing lost")
	case "archived":
		return w.T("Archived")
	case "discarded":
		return w.T("Discarded with its changes and branch")
	}
	return outcome
}

// worktreesWhen returns a time in words: its date and how long ago it was, and nothing when at is zero.
func worktreesWhen(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return w.When(at.Local()) + "  " + kit.Since(w, at)
}

// worktreesIdle says how long ago a worktree was last used, from the number of days since then.
func worktreesIdle(w *lang.Language, days float64) string {
	return w.Ago(time.Duration(days * float64(24*time.Hour)))
}

// worktreesSize returns a disk use in megabytes in words, and nothing when it was not measured.
func worktreesSize(w *lang.Language, mb *int32) string {
	if mb == nil {
		return ""
	}
	return w.Size(float64(*mb) * 1024 * 1024)
}

// worktreesInside reports whether dir is the folder root or a folder below it.
func worktreesInside(dir, root string) bool {
	if root == "" || dir == "" {
		return false
	}
	root = strings.TrimRight(root, `\/`)
	return dir == root || strings.HasPrefix(dir, root+"/") || strings.HasPrefix(dir, root+`\`)
}

// worktreesPage draws the session's repository with its worktrees, archives and branches, and the worktrees the session owns, in two
// tabs. It moves the session into a worktree, starts a session in one, makes, checks, settles, prunes and restores worktrees.
var worktreesPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	link := kit.UseLink(c)
	local := link.Reach.Local || link.Reach.Server == ""
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	dir := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string {
		if s.T != nil && s.T.State().GetDirectory() != "" {
			return s.T.State().GetDirectory()
		}
		return ""
	})
	if dir == "" && local {
		dir = app.Folder
	}
	words := strings.Fields(open.Argument)
	verb := ""
	if len(words) > 0 {
		verb = strings.ToLower(words[0])
	}
	first := "repository"
	if slices.Contains([]string{"mine", "finish", "recreate"}, verb) {
		first = "session"
	}
	tab, setTab := m.UseState(c, first)
	chosen, setChosen := m.UseState(c, "")
	settled := m.UseDebounce(c, chosen, 150*time.Millisecond)
	service := func(conn core.Conn) worktreesv1connect.WorktreeServiceClient {
		return worktreesv1connect.NewWorktreeServiceClient(conn)
	}

	repo := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (worktreesRepo, error) {
		if dir == "" {
			return worktreesRepo{}, nil
		}
		client := service(conn)
		status, err := client.Status(ctx, &worktreesv1.StatusRequest{Directory: dir})
		if err != nil || status.GetRepo() == "" {
			return worktreesRepo{}, err
		}
		audit, err := client.Audit(ctx, &worktreesv1.AuditRequest{Directory: dir})
		if core.Code(err) == connect.CodeFailedPrecondition {
			return worktreesRepo{}, nil
		}
		return worktreesRepo{repo: status.GetRepo(), audit: audit}, err
	}, nil, dir)
	mine := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (worktreesSession, error) {
		if session == "" {
			return worktreesSession{}, nil
		}
		owned, err := service(conn).Owned(ctx, &worktreesv1.OwnedRequest{SessionId: session})
		if err != nil {
			return worktreesSession{}, err
		}
		held := worktreesSession{owned: owned.GetTrees()}
		used, err := agentv1connect.NewAgentServiceClient(conn).Worktrees(ctx, &agentv1.WorktreesRequest{SessionId: session})
		if err != nil {
			return held, err
		}
		for _, tree := range used.GetWorktrees() {
			if !slices.ContainsFunc(held.owned, func(o *worktreesv1.OwnedTree) bool { return o.GetTree().GetPath() == tree.GetPath() }) {
				held.used = append(held.used, tree)
			}
		}
		return held, nil
	}, nil, session, dir)
	// continued is the newest session in the window's folder, which the session tab offers to continue while no session is open.
	continued := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.ContinueResponse, error) {
		if session != "" {
			return nil, nil
		}
		folder := ""
		if local {
			folder = app.Folder
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Continue(ctx, &sessionsv1.ContinueRequest{Folder: folder})
	}, nil, session, local)
	reread := func() {
		repo.Reload()
		mine.Reload()
	}

	// The chosen worktree's state is checked once the choice settles, and again on request.
	var checked *worktreesv1.Tree
	audit := repo.Value.audit
	for _, record := range audit.GetTrees() {
		if "tree:"+record.GetPath() == settled {
			checked = &worktreesv1.Tree{Path: record.GetPath(), Branch: record.GetBranch(), Repo: repo.Value.repo}
		}
	}
	for _, external := range audit.GetExternal() {
		if "external:"+external.GetPath() == settled && !external.GetMissing() {
			checked = &worktreesv1.Tree{Path: external.GetPath(), Branch: external.GetBranch(), Repo: repo.Value.repo}
		}
	}
	for _, owned := range mine.Value.owned {
		if "owned:"+owned.GetTree().GetPath() == settled && owned.GetPresent() {
			checked = owned.GetTree()
		}
	}
	for _, used := range mine.Value.used {
		if "used:"+used.GetPath() == settled {
			checked = &worktreesv1.Tree{Path: used.GetPath(), Branch: used.GetBranch(), Repo: used.GetRepo()}
		}
	}
	state := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*worktreesv1.StateResponse, error) {
		if checked == nil {
			return nil, nil
		}
		return service(conn).State(ctx, &worktreesv1.StateRequest{Tree: checked, SessionId: session})
	}, nil, settled, checked != nil)

	keep := dir
	for _, record := range audit.GetTrees() {
		if worktreesInside(dir, record.GetPath()) {
			keep = record.GetPath()
		}
	}
	for _, external := range audit.GetExternal() {
		if worktreesInside(dir, external.GetPath()) {
			keep = external.GetPath()
		}
	}
	say := func(lines []string, fallback string) {
		if text := strings.TrimSpace(strings.Join(lines, " ")); text != "" || fallback != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Worktrees"), Text: cmp.Or(text, fallback), Key: "worktrees"})
		}
	}
	noSession := off(session == "", w.T("Open a session first, or send a message to start a session."))
	enter := func(tree *worktreesv1.Tree) {
		run.Do(w.T("Worktrees"), func(ctx context.Context, conn core.Conn) error {
			answer, err := service(conn).Enter(ctx, &worktreesv1.EnterRequest{SessionId: session, Tree: tree, RequestId: uuid.NewString()})
			if err == nil {
				say(answer.GetLines(), w.T("This session works in %s.", tree.GetPath()))
			}
			return err
		}, reread)
	}
	startIn := func(path string) {
		var id string
		run.Do(w.T("Worktrees"), func(ctx context.Context, conn core.Conn) error {
			var err error
			id, err = projectsStart(ctx, app, conn, path, nil, "")
			return err
		}, func() { nav.Session(id) })
	}
	files := func(path string) { nav.Open("workspace", path) }
	copyText := func(text string) {
		clip.Copy(text)
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: text, Key: "copy"})
	}
	settle := func(tree *worktreesv1.Tree) {
		name := workspaceBase(tree.GetPath())
		finish := func(choice string) func(ctx context.Context) error {
			return func(ctx context.Context) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.SettleResponse, error) {
					return service(conn).Settle(ctx, &worktreesv1.SettleRequest{Tree: tree, Choice: choice, SessionId: session,
						RequestId: uuid.NewString()})
				})
				if err == nil {
					say(answer.GetLines(), worktreesOutcome(w, answer.GetSettled().GetOutcome()))
					reread()
				}
				return err
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Settle %s", name), Close: close,
				Options: []kit.Option{
					{Value: "", Title: w.T("By the server's rule"), About: w.T("Removes it when that loses nothing and nobody else works in it")},
					{Value: "archive", Title: w.T("Archive and remove"), About: w.T("Saves its work, untracked files too, to an archive first")},
					{Value: "keep", Title: w.T("Keep"), About: w.T("Keeps it with all its work")},
					{Value: "discard", Title: w.T("Discard"), About: w.T("Removes it with its changes and its branch")},
				},
				Submit: func(ctx context.Context, choice string) error {
					if choice != "discard" {
						return finish(choice)(ctx)
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Discard %s?", name), Detail: tree.GetPath(), Danger: true,
							Action: w.T("Discard"), Close: close,
							About: w.T("The worktree is removed with its uncommitted changes, its unpushed commits and its branch."),
							Run:   finish("discard")})
					})
					return nil
				}})
		})
	}
	create := func(name string) {
		then := "only"
		if session != "" {
			then = "move"
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("New worktree"), Action: w.T("Create"), Close: close,
				About: w.T("A worktree is a second checkout on its own branch, so work there never touches the main checkout."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Hint: "fix-login", Value: name,
						Help: w.T("Its branch is icebath/ followed by the name. Leave it out to get a generated name.")},
					{Key: "then", Label: w.T("Then"), Kind: kit.FieldChoice, Value: then, Options: []kit.Option{
						{Value: "move", Title: w.T("Move this session into it"), Off: session == "",
							About: w.T("The session owns the worktree and settles it when it ends")},
						{Value: "session", Title: w.T("Start a new session in it"), About: w.T("The new session owns the worktree")},
						{Value: "only", Title: w.T("Only make it"), About: w.T("No session owns it until one enters it")},
					}},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					named := strings.TrimSpace(values["name"])
					switch values["then"] {
					case "move":
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.OpenResponse, error) {
							return service(conn).Open(ctx, &worktreesv1.OpenRequest{SessionId: session, Name: named, RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						say(answer.GetLines(), w.T("This session works in %s.", answer.GetTree().GetPath()))
					case "session":
						id, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
							made := true
							return projectsStart(ctx, app, conn, dir, &made, named)
						})
						if err != nil {
							return err
						}
						nav.Session(id)
						return nil
					default:
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.CreateResponse, error) {
							return service(conn).Create(ctx, &worktreesv1.CreateRequest{Directory: dir, Name: named, RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						say(answer.GetLines(), w.T("Made the worktree %s.", answer.GetTree().GetPath()))
					}
					reread()
					return nil
				}})
		})
	}
	prune := func(what, older string, sweep bool) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Prune worktrees"), Action: w.T("Preview"), Close: close,
				About: w.T("Pruning removes worktrees and merged branches without unsaved work. The worktree this session works in stays."),
				Fields: []kit.Field{
					{Key: "what", Label: w.T("What to prune"), Kind: kit.FieldChoice, Value: what, Options: []kit.Option{
						{Value: "both", Title: w.T("Worktrees and merged branches")},
						{Value: "trees", Title: w.T("Worktrees only")},
						{Value: "branches", Title: w.T("Merged branches only")},
					}},
					{Key: "older", Label: w.T("Only worktrees idle for at least this many days"), Value: older, Hint: w.T("Any age")},
					{Key: "sweep", Label: w.T("Also archive idle worktrees with unsaved work, like the regular upkeep"), Kind: kit.FieldToggle,
						Value: strconv.FormatBool(sweep)},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					var days *float64
					if text := strings.TrimSpace(values["older"]); text != "" {
						parsed, err := strconv.ParseFloat(text, 64)
						if err != nil || parsed < 0 {
							return errors.New(w.T("The age is a number of days, 0 or more."))
						}
						days = &parsed
					}
					build := func(dry bool) *worktreesv1.PruneRequest {
						request := &worktreesv1.PruneRequest{Directory: dir, Keep: keep, Sweep: values["sweep"] == "true", DryRun: dry,
							TreesOnly: values["what"] == "trees", BranchesOnly: values["what"] == "branches", OlderThan: days}
						if !dry {
							request.RequestId = uuid.NewString()
						}
						return request
					}
					plan, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.PruneResponse, error) {
						return service(conn).Prune(ctx, build(true))
					})
					if err != nil {
						return err
					}
					lines := worktreesPlan(w, plan)
					if len(plan.GetActions()) == 0 {
						return errors.New(w.T("There is nothing to prune: every worktree and branch has work in it or is in use."))
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Prune these?"), Detail: strings.Join(lines, "\n"), Danger: true,
							Action: w.T("Prune"), Close: close, About: w.T("Nothing with unsaved work in it is removed."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.PruneResponse, error) {
									return service(conn).Prune(ctx, build(false))
								})
								if err == nil {
									say(answer.GetActions(), w.T("Pruned the repository."))
									reread()
								}
								return err
							}})
					})
					return nil
				}})
		})
	}
	restore := func(archive *worktreesv1.Archive) {
		name := archive.GetName()
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Restore %s", name), Action: w.T("Restore"), Close: close,
				About: w.T("The archive becomes a worktree again, with its work and its untracked files."),
				Fields: []kit.Field{{Key: "path", Label: w.T("Folder"), Hint: archive.GetPath(),
					Help: w.T("Leave it out to restore the worktree where it was.")}},
				Submit: func(ctx context.Context, values map[string]string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.RestoreResponse, error) {
						return service(conn).Restore(ctx, &worktreesv1.RestoreRequest{Directory: dir, Name: name,
							Path: strings.TrimSpace(values["path"]), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					if answer.GetError() != "" {
						return errors.New(answer.GetError())
					}
					lines := []string{w.T("Restored %s to `%s`.", name, answer.GetPath())}
					head := answer.GetHead()
					if len(head) > 12 {
						head = head[:12]
					}
					switch {
					case answer.GetDetached():
						lines = append(lines, w.T("Its HEAD is detached at commit `%s`, since its branch moved or is checked out elsewhere.", head)+" "+
							w.T("Make a branch with `git switch -c <name>`."))
					default:
						lines = append(lines, w.T("It is on the branch `%s`.", answer.GetBranch()))
					}
					for _, skipped := range answer.GetSkipped() {
						lines = append(lines, "- "+w.T("Not restored, too large: `%s`, %s", skipped.GetPath(), w.Size(float64(skipped.GetBytes()))))
					}
					reread()
					nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: w.T("Restored %s", name), Prose: strings.Join(lines, "\n\n"), Close: close})
					})
					return nil
				}})
		})
	}
	listing := func() {
		run.Do(w.T("Worktrees"), func(ctx context.Context, conn core.Conn) error {
			answer, err := service(conn).List(ctx, &worktreesv1.ListRequest{Directory: dir})
			if err != nil {
				return err
			}
			text := strings.Join(answer.GetLines(), "\n")
			if answer.GetRepo() == "" {
				text = w.T("This folder is in no git repository.")
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: "git worktree list", Text: text, Close: close})
			})
			return nil
		})
	}
	finish := func(choice string) {
		ending := func(choice string) func(ctx context.Context) error {
			return func(ctx context.Context) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*worktreesv1.FinishResponse, error) {
					return service(conn).Finish(ctx, &worktreesv1.FinishRequest{SessionId: session, Choice: choice, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				reread()
				lines := append([]string(nil), answer.GetLines()...)
				var pending []string
				for _, done := range answer.GetTrees() {
					if done.GetPending() {
						work, _ := worktreesWork(w, done.GetTree().GetState())
						pending = append(pending, "- `"+done.GetTree().GetTree().GetPath()+"`: "+work)
					}
				}
				if len(pending) > 0 {
					lines = append(lines, w.T("These worktrees stay because of their work. Settle each one with archive or discard:"))
					lines = append(lines, pending...)
				}
				if len(lines) == 0 {
					lines = append(lines, w.T("This session's worktrees are settled already."))
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Settled this session's worktrees"), Prose: strings.Join(lines, "\n"), Close: close})
				})
				return nil
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Settle every worktree this session owns"), Current: choice, Close: close,
				Options: []kit.Option{
					{Value: "", Title: w.T("By the server's rule"), About: w.T("Removes each one that loses nothing, and keeps the rest")},
					{Value: "archive", Title: w.T("Archive and remove"), About: w.T("Saves each one's work to an archive first")},
					{Value: "keep", Title: w.T("Keep"), About: w.T("Keeps them all")},
					{Value: "discard", Title: w.T("Discard"), About: w.T("Removes them with their changes and their branches")},
				},
				Submit: func(ctx context.Context, choice string) error {
					if choice != "discard" {
						return ending(choice)(ctx)
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Discard every worktree this session owns?"), Danger: true,
							Action: w.T("Discard"), Close: close,
							About: w.T("Each worktree is removed with its uncommitted changes, its unpushed commits and its branch."),
							Run:   ending("discard")})
					})
					return nil
				}})
		})
	}
	recreate := func() {
		run.Do(w.T("Worktrees"), func(ctx context.Context, conn core.Conn) error {
			answer, err := service(conn).Recreate(ctx, &worktreesv1.RecreateRequest{SessionId: session, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			said := w.T("This session's folder exists, or icebath cannot make it again, so nothing was made.")
			if answer.GetPath() != "" {
				said = w.T("Made this session's worktree again at %s.", answer.GetPath())
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Worktrees"), Text: said, Key: "worktrees"})
			return nil
		}, reread)
	}

	// The argument's verb opens its dialog once, as soon as the data it needs arrives.
	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !repo.Ready || !mine.Ready {
			return nil
		}
		acted.Current = true
		switch verb {
		case "list", "ls":
			listing()
		case "new", "add", "create":
			create(strings.Join(words[1:], " "))
		case "prune", "gc", "clean":
			what, older := "both", ""
			for n, word := range words {
				switch word {
				case "--trees-only":
					what = "trees"
				case "--branches-only":
					what = "branches"
				case "--older-than":
					if n+1 < len(words) {
						older = words[n+1]
					}
				}
			}
			prune(what, older, true)
		case "restore":
			if len(words) > 1 {
				for _, archive := range audit.GetArchives() {
					if archive.GetName() == words[1] || strings.HasSuffix(archive.GetRef(), "/"+words[1]) {
						restore(archive)
					}
				}
			}
		case "finish":
			if session != "" {
				choice := ""
				if len(words) > 1 {
					choice = strings.ToLower(words[1])
				}
				finish(choice)
			}
		case "recreate":
			if session != "" {
				recreate()
			}
		}
		return nil
	}, repo.Ready, mine.Ready)

	tabs := []kit.Tab{
		{ID: "repository", Title: w.T("Repository"), Count: len(audit.GetTrees()) + len(audit.GetExternal())},
		{ID: "session", Title: w.T("This session"), Count: len(mine.Value.owned) + len(mine.Value.used)},
	}
	pageActions := []kit.Action{
		{Key: "n", Title: w.T("new worktree"), Off: off(repo.Value.repo == "", w.T("This folder is in no git repository.")), Run: func() { create("") }},
		{Key: "p", Title: w.T("prune"), Off: off(repo.Value.repo == "", w.T("This folder is in no git repository.")),
			Run: func() { prune("both", "", true) }},
		{Key: "l", Title: w.T("git list"), Off: off(dir == "", w.T("There is no folder to look in.")), Run: listing},
		{Key: "R", Title: w.T("refresh"), Run: func() { reread(); state.Reload() }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.worktrees") }},
	}
	if tab == "session" {
		pageActions = append([]kit.Action{{Key: "f", Title: w.T("finish"), Off: cmp.Or(noSession,
			off(len(mine.Value.owned) == 0, w.T("This session has no worktree."))), Run: func() { finish("") }}}, pageActions...)
	}
	note := kit.Tilde(cmp.Or(repo.Value.repo, dir))
	page := kit.PageProps{Title: w.T("Worktrees"), Note: note, Close: open.Close, Tabs: tabs, Tab: tab, OnTab: setTab, Actions: pageActions,
		Busy: run.Busy || (repo.Loading && repo.Ready) || (mine.Loading && mine.Ready)}

	stateFacts := func(key string) []kit.Fact {
		if settled != key || state.Value == nil {
			return nil
		}
		work, tone := worktreesWork(w, state.Value.GetState())
		facts := []kit.Fact{{Name: w.T("Work in it"), Value: work, Tone: tone}}
		if state.Value.GetInUse() {
			facts = append(facts, kit.Fact{Name: w.T("In use"), Value: w.T("Another session or a process works in it."), Tone: core.ToneWarn})
		}
		return facts
	}
	check := kit.Action{Key: "t", Title: w.T("check"), Run: state.Reload}

	if tab == "session" {
		var items []worktreesMine
		for _, owned := range mine.Value.owned {
			items = append(items, worktreesMine{owned: owned})
		}
		for _, used := range mine.Value.used {
			items = append(items, worktreesMine{used: used})
		}
		empty := kit.EmptyProps{Loading: !mine.Ready && mine.Problem == "", Problem: mine.Problem, Title: w.T("This session has no worktree"),
			About:  w.T("With its own worktree, the session works on a branch without touching the main checkout."),
			Action: &kit.Action{Title: w.T("New worktree"), Run: func() { create("") }}}
		switch last := continued.Value.GetSession(); {
		case session == "" && last.GetId() != "":
			sid := last.GetId()
			empty = kit.EmptyProps{Title: w.T("No session is open"),
				About: w.T("A session owns the worktrees it works in. The newest session in this folder, \"%s\", was last used %s.",
					kit.OneLine(cmp.Or(last.GetTitle(), last.GetPreview(), w.T("Untitled"))), kit.Since(w, storageAt(last.GetUpdated()))),
				Action: &kit.Action{Title: w.T("Continue that session"), Run: func() { nav.Session(sid) }}}
		case session == "":
			empty = kit.EmptyProps{Title: w.T("No session yet"),
				About:  w.T("A session owns the worktrees it works in. Send a message to start a session."),
				Action: &kit.Action{Title: w.T("Write a message"), Run: nav.Home}}
		}
		return m.Box(m.Props{Key: "session", Style: kit.Fill()}, kit.Browse(kit.BrowseProps[worktreesMine]{
			Page: page, ID: "worktrees-session", Items: items, Empty: empty,
			Chosen: func(item worktreesMine) { setChosen(worktreesMineKey(item)) },
			Row: func(item worktreesMine) kit.Row {
				if item.used != nil {
					group := w.T("Used by this session")
					if item.used.GetSubagentId() != "" {
						group = w.T("Used by subagents")
					}
					return kit.Row{Key: worktreesMineKey(item), Title: workspaceBase(item.used.GetPath()), Note: item.used.GetBranch(),
						Badge: kit.OneLine(item.used.GetGoal()), Group: group, Tone: core.ToneInfo}
				}
				owned := item.owned
				row := kit.Row{Key: worktreesMineKey(item), Title: workspaceBase(owned.GetTree().GetPath()), Note: owned.GetTree().GetBranch(),
					Group: w.T("Owned by this session"), Tone: core.ToneGood}
				switch {
				case !owned.GetPresent():
					row.Badge, row.Dim, row.Tone = w.T("removed"), true, core.ToneInfo
				case owned.GetState() != "":
					row.Badge, row.Tone = owned.GetState(), core.ToneWarn
				case worktreesInside(dir, owned.GetTree().GetPath()):
					row.Badge = w.T("here")
				}
				return row
			},
			Detail: func(item worktreesMine) m.Node {
				key := worktreesMineKey(item)
				if item.used != nil {
					return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Heading(th, workspaceBase(item.used.GetPath()), item.used.GetGoal()),
						kit.Facts(append([]kit.Fact{
							{Name: w.T("Folder"), Value: item.used.GetPath(), Code: true},
							{Name: w.T("Branch"), Value: item.used.GetBranch()},
							{Name: w.T("Repository"), Value: item.used.GetRepo(), Code: true},
							{Name: w.T("Subagent"), Value: item.used.GetSubagentId(), Code: true},
						}, stateFacts(key)...)),
					)
				}
				owned := item.owned
				kind := w.T("Made for the session later")
				if owned.GetStarted() {
					kind = w.T("The session started in it")
				}
				present := w.T("Present")
				if !owned.GetPresent() {
					present = w.T("Removed. It is made again where it was when the session resumes or replies.")
				}
				made := ""
				if at := owned.GetMade(); at != nil {
					made = worktreesWhen(w, kit.At(at))
				}
				facts := []kit.Fact{
					{Name: w.T("Folder"), Value: owned.GetTree().GetPath(), Code: true},
					{Name: w.T("Branch"), Value: owned.GetTree().GetBranch()},
					{Name: w.T("Made from"), Value: owned.GetBase()},
					{Name: w.T("Made"), Value: made},
					{Name: w.T("Kind"), Value: kind},
					{Name: w.T("Now"), Value: present},
				}
				if owned.GetPresent() {
					facts = append(facts, stateFacts(key)...)
				}
				if done := owned.GetSettled(); done != nil {
					when := ""
					if done.GetAt() != nil {
						when = worktreesWhen(w, kit.At(done.GetAt()))
					}
					facts = append(facts,
						kit.Fact{Name: w.T("Last settled"), Value: worktreesOutcome(w, done.GetOutcome())},
						kit.Fact{Name: w.T("Why"), Value: done.GetReason()},
						kit.Fact{Name: w.As("noun", "Archive"), Value: done.GetArchive(), Code: true},
						kit.Fact{Name: w.T("Settled"), Value: when},
					)
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, workspaceBase(owned.GetTree().GetPath()), ""),
					kit.Facts(facts),
				)
			},
			Actions: func(item worktreesMine) []kit.Action {
				if item.used != nil {
					path := item.used.GetPath()
					tree := &worktreesv1.Tree{Path: path, Branch: item.used.GetBranch(), Repo: item.used.GetRepo()}
					acts := []kit.Action{}
					if agent := item.used.GetSubagentId(); agent != "" {
						acts = append(acts, kit.Action{Key: "enter", Title: w.T("open subagent"), Main: true, Run: func() { nav.Session(agent) }})
					} else {
						acts = append(acts, kit.Action{Key: "enter", Title: w.T("move here"), Main: true,
							Off: off(worktreesInside(dir, path), w.T("This session works here already.")), Run: func() { enter(tree) }})
					}
					return append(acts, check,
						kit.Action{Key: "o", Title: w.T("files"), Run: func() { files(path) }},
						kit.Action{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyText(path) }})
				}
				owned := item.owned
				tree, path := owned.GetTree(), owned.GetTree().GetPath()
				here := worktreesInside(dir, path)
				main := kit.Action{Key: "enter", Title: w.T("move here"), Main: true, Off: off(here, w.T("This session works here already.")),
					Run: func() { enter(tree) }}
				if !owned.GetPresent() {
					main = kit.Action{Key: "enter", Title: w.T("recreate"), Main: true,
						Off: off(!here, w.T("Only the session's own folder is made again, when it is a removed worktree.")), Run: recreate}
				}
				gone := off(!owned.GetPresent(), w.T("The worktree is removed."))
				return []kit.Action{main,
					{Key: "d", Title: w.T("settle"), Off: gone, Run: func() { settle(tree) }},
					{Key: "t", Title: w.T("check"), Off: gone, Run: state.Reload},
					{Key: "o", Title: w.T("files"), Off: gone, Run: func() { files(path) }},
					{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyText(path) }},
				}
			},
		}))
	}

	var items []worktreesItem
	for _, record := range audit.GetTrees() {
		items = append(items, worktreesItem{record: record})
	}
	for _, external := range audit.GetExternal() {
		items = append(items, worktreesItem{external: external})
	}
	for _, archive := range audit.GetArchives() {
		items = append(items, worktreesItem{archive: archive})
	}
	for _, branch := range audit.GetBranches() {
		items = append(items, worktreesItem{branch: branch})
	}
	empty := kit.EmptyProps{Loading: !repo.Ready && repo.Problem == "", Problem: repo.Problem, Title: w.T("No worktrees yet"),
		About:  w.T("A worktree is a second checkout on its own branch, so a session there never touches the main checkout."),
		Action: &kit.Action{Title: w.T("New worktree"), Run: func() { create("") }}}
	if repo.Ready && repo.Value.repo == "" {
		empty = kit.EmptyProps{Title: w.T("This folder is in no git repository"),
			About: w.T("Worktrees belong to a git repository. Open a session in a repository to see its worktrees.")}
	}
	choose := ""
	if verb == "restore" && len(words) > 1 {
		for _, archive := range audit.GetArchives() {
			if archive.GetName() == words[1] {
				choose = "archive:" + archive.GetRef()
			}
		}
	}
	return m.Box(m.Props{Key: "repository:" + strconv.FormatBool(repo.Ready), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[worktreesItem]{
		Page: page, ID: "worktrees-repository", Items: items, Empty: empty, Choose: choose,
		Chosen: func(item worktreesItem) { setChosen(worktreesKey(item)) },
		Row: func(item worktreesItem) kit.Row {
			key := worktreesKey(item)
			switch {
			case item.record != nil:
				badge, _, tone := worktreesVerdict(w, item.record.GetVerdict())
				note := strings.TrimSpace(item.record.GetBranch() + "  " + worktreesIdle(w, item.record.GetAgeDays()))
				return kit.Row{Key: key, Title: item.record.GetName(), Note: note, Badge: badge, Tone: tone, Group: w.T("Worktrees")}
			case item.external != nil:
				row := kit.Row{Key: key, Title: workspaceBase(item.external.GetPath()), Note: cmp.Or(item.external.GetBranch(), w.T("detached")),
					Group: w.T("Outside .worktrees"), Tone: core.ToneGood}
				switch {
				case item.external.GetMissing():
					row.Badge, row.Tone, row.Dim = w.T("missing"), core.ToneWarn, true
				case item.external.GetLocked():
					row.Badge = w.T("locked")
				}
				return row
			case item.archive != nil:
				note := item.archive.GetBranch()
				if at := item.archive.GetCreated(); at != nil {
					note = strings.TrimSpace(note + "  " + kit.Since(w, kit.At(at)))
				}
				return kit.Row{Key: key, Title: item.archive.GetName(), Note: note, Group: w.T("Archives"), Tone: core.ToneInfo,
					Find: item.archive.GetRef() + " " + item.archive.GetReason()}
			}
			row := kit.Row{Key: key, Title: item.branch.GetName(), Note: kit.OneLine(item.branch.GetReason()), Group: w.T("Branches"),
				Tone: core.ToneGood}
			if item.branch.GetVerdict() == "delete" {
				row.Badge, row.Tone = w.T("merged"), core.ToneWarn
			}
			return row
		},
		Detail: func(item worktreesItem) m.Node {
			key := worktreesKey(item)
			switch {
			case item.record != nil:
				record := item.record
				_, said, tone := worktreesVerdict(w, record.GetVerdict())
				untracked := record.GetUntracked()
				shown := untracked[:min(len(untracked), 20)]
				lines := append([]string(nil), shown...)
				if len(untracked) > len(shown) {
					lines = append(lines, w.T("and %d more", len(untracked)-len(shown)))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, record.GetName(), record.GetPath()),
					kit.Facts(append([]kit.Fact{
						{Name: w.T("Branch"), Value: cmp.Or(record.GetBranch(), w.T("Detached"))},
						{Name: w.T("Last worked in"), Value: worktreesIdle(w, record.GetAgeDays())},
						{Name: w.T("Size"), Value: worktreesSize(w, record.SizeMb)},
						{Name: w.T("Pruning"), Value: said, Tone: tone},
						{Name: w.T("Why"), Value: record.GetReason()},
					}, stateFacts(key)...)),
					kit.Part(th, w.T("Untracked files"), kit.Items(th, core.ToneInfo, lines...)),
				)
			case item.external != nil:
				external := item.external
				facts := []kit.Fact{
					{Name: w.T("Branch"), Value: cmp.Or(external.GetBranch(), w.T("Detached"))},
					{Name: w.T("Locked"), Value: worktreesYes(w, external.GetLocked())},
				}
				if external.GetMissing() {
					facts = append(facts, kit.Fact{Name: w.T("Folder"), Value: w.T("Gone, though git still lists it. Pruning drops the entry."),
						Tone: core.ToneWarn})
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, workspaceBase(external.GetPath()), external.GetPath()),
					kit.Facts(append(facts, stateFacts(key)...)),
					kit.Quiet(th, w.T("Pruning never touches worktrees outside .worktrees.")),
				)
			case item.archive != nil:
				archive := item.archive
				when := ""
				if at := archive.GetCreated(); at != nil {
					when = worktreesWhen(w, kit.At(at))
				}
				sha := archive.GetSha()
				if len(sha) > 12 {
					sha = sha[:12]
				}
				var skipped []string
				for _, file := range archive.GetSkipped() {
					skipped = append(skipped, file.GetPath()+"  "+w.Size(float64(file.GetBytes())))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, archive.GetName(), archive.GetReason()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Branch"), Value: archive.GetBranch()},
						{Name: w.T("Archived"), Value: when},
						{Name: w.T("Was in"), Value: archive.GetPath(), Code: true},
						{Name: w.T("Commit"), Value: sha, Code: true},
						{Name: w.T("Ref"), Value: archive.GetRef(), Code: true},
					}),
					kit.Part(th, w.T("Too large to save"), kit.Items(th, core.ToneWarn, skipped...)),
				)
			}
			said := w.T("Pruning keeps it.")
			if item.branch.GetVerdict() == "delete" {
				said = w.T("Merged upstream, so pruning deletes it.")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, item.branch.GetName(), item.branch.GetReason()),
				kit.Quiet(th, said),
			)
		},
		Actions: func(item worktreesItem) []kit.Action {
			switch {
			case item.record != nil, item.external != nil:
				path, branch := item.record.GetPath(), item.record.GetBranch()
				if item.external != nil {
					path, branch = item.external.GetPath(), item.external.GetBranch()
				}
				tree := &worktreesv1.Tree{Path: path, Branch: branch, Repo: repo.Value.repo}
				gone := off(item.external.GetMissing(), w.T("The worktree's folder is gone."))
				return []kit.Action{
					{Key: "enter", Title: w.T("move here"), Main: true, Off: cmp.Or(gone, noSession,
						off(worktreesInside(dir, path), w.T("This session works here already."))), Run: func() { enter(tree) }},
					{Key: "S", Title: w.T("new session"), Off: gone, Run: func() { startIn(path) }},
					{Key: "d", Title: w.T("settle"), Off: gone, Run: func() { settle(tree) }},
					{Key: "t", Title: w.T("check"), Off: gone, Run: state.Reload},
					{Key: "o", Title: w.T("files"), Off: gone, Run: func() { files(path) }},
					{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyText(path) }},
				}
			case item.archive != nil:
				archive := item.archive
				return []kit.Action{
					{Key: "enter", Title: w.T("restore"), Main: true, Run: func() { restore(archive) }},
					{Key: "c", Title: w.T("copy ref"), Run: func() { copyText(archive.GetRef()) }},
				}
			}
			name := item.branch.GetName()
			return []kit.Action{{Key: "c", Title: w.T("copy name"), Run: func() { copyText(name) }}}
		},
	}))
})

// worktreesPlan returns what a dry run of pruning would do, one line each: the steps it carries out, the automatic sweep's decisions
// and the worktrees it keeps for their work.
func worktreesPlan(w *lang.Language, plan *worktreesv1.PruneResponse) []string {
	lines := append([]string(nil), plan.GetActions()...)
	for _, decision := range plan.GetSweep() {
		lines = append(lines, w.T("%s: %s, %s", decision.GetName(), worktreesStep(w, decision.GetAction()), decision.GetReason()))
	}
	for _, kept := range plan.GetPreserved() {
		lines = append(lines, w.T("%s stays: %s", kept.GetName(), kept.GetReason()))
	}
	return lines
}

// worktreesKey returns a repository row's key.
func worktreesKey(item worktreesItem) string {
	switch {
	case item.record != nil:
		return "tree:" + item.record.GetPath()
	case item.external != nil:
		return "external:" + item.external.GetPath()
	case item.archive != nil:
		return "archive:" + item.archive.GetRef()
	}
	return "branch:" + item.branch.GetName()
}

// worktreesMineKey returns a session row's key.
func worktreesMineKey(item worktreesMine) string {
	if item.used != nil {
		return "used:" + item.used.GetPath()
	}
	return "owned:" + item.owned.GetTree().GetPath()
}

// worktreesYes says yes or no in the window's language.
func worktreesYes(w *lang.Language, yes bool) string {
	if yes {
		return w.T("Yes")
	}
	return w.T("No")
}
