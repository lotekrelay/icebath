package projects

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Number of sessions to request at a time, and the maximum that the server returns at once.
const (
	pageSize = 25
	pageMost = 200
)

// branch is a project in the tree with its loaded sessions.
type branch struct {
	node *projectsv1.TreeNode // The project with its session pages so far
	busy bool                 // A page is loading
	gone bool                 // The project is not in the tree
	err  error                // The latest page's error
}

// pages are the projects with loaded sessions, by node ID.
type pages struct {
	of   map[string]branch
	load func(project string, more bool) // Loads a project's next page, or reloads its loaded sessions
}

// usePages returns the session pages that the component has loaded so far.
func usePages(c *state.Ctx) pages {
	env := kit.Use(c)
	of, change := state.UseReducer(c, func(now map[string]branch, set func(map[string]branch)) map[string]branch {
		next := maps.Clone(now)
		set(next)
		return next
	}, map[string]branch{})
	load := func(project string, more bool) {
		before := of[project]
		request := &projectsv1.SessionsRequest{Project: project, Page: proto.Int32(pageSize)}
		if more {
			request.Cursor = before.node.GetCursor()
		} else if n := len(sessionsOf(before.node)); n > pageSize {
			request.Page = proto.Int32(int32(min(n, pageMost)))
		}
		change(func(m map[string]branch) {
			b := m[project]
			b.busy = true
			m[project] = b
		})
		go func() {
			answer, err := projectService(env).Sessions(env.Life(), request)
			change(func(m map[string]branch) {
				b := m[project]
				b.busy, b.err = false, err
				switch {
				case err != nil:
				case answer.GetProject() == nil:
					b.node, b.gone = nil, true
				case more && b.node.GetCursor() != request.GetCursor():
					// The project was reloaded in the meantime, so this page does not continue the current list.
				case more:
					b.node = merged(b.node, answer.GetProject())
				default:
					b.node, b.gone = answer.GetProject(), false
				}
				m[project] = b
			})
		}()
	}
	return pages{of: of, load: load}
}

// merged returns a project with the sessions from have followed by the sessions from its next page.
func merged(have, next *projectsv1.TreeNode) *projectsv1.TreeNode {
	out := proto.CloneOf(next)
	out.Shelf = have.GetShelf()
	lanes := map[string][]*sessionsv1.Session{}
	for _, repo := range have.GetRepos() {
		for _, lane := range repo.GetLanes() {
			lanes[repo.GetId()+"\x00"+lane.GetId()] = lane.GetSessions()
		}
	}
	for _, repo := range out.GetRepos() {
		for _, lane := range repo.GetLanes() {
			lane.Sessions = append(slices.Clone(lanes[repo.GetId()+"\x00"+lane.GetId()]), lane.GetSessions()...)
		}
	}
	return out
}

// useChange runs fn whenever a value in deps changes. It does not run fn for the initial values.
func useChange(c *state.Ctx, fn func(), deps ...any) {
	last := state.UseRef(c, deps)
	state.UseEffect(c, func() state.Cleanup {
		// The effect also runs when a covered page becomes visible again, even if nothing changed.
		if !slices.Equal(last.Current, deps) {
			last.Current = deps
			fn()
		}
		return nil
	}, state.On(deps...))
}

// twig is a row in the tree: a project, one of its repositories or folders, a repository lane such as a branch, a session, or a
// message.
type twig struct {
	key     string
	project *projectsv1.TreeNode
	repo    *projectsv1.TreeRepo
	lane    *projectsv1.TreeLane
	session *sessionsv1.Session
	more    bool   // Loads the project's next page
	said    string // Message text, or the heading for the shelf
	shelf   bool   // Groups the pinned and running sessions that are older than the page
	failed  bool   // The message is an error
}

// folder returns a row's folder, or an empty string.
func (t twig) folder() string {
	switch {
	case t.session != nil:
		return t.session.GetDirectory()
	case t.lane != nil:
		return t.lane.GetPath()
	case t.repo != nil:
		return t.repo.GetPath()
	}
	return t.project.GetPath()
}

// text returns a row's text for searching.
func (t twig) text() string {
	switch {
	case t.session != nil:
		return titleOf(t.session)
	case t.said != "":
		return t.said
	case t.lane != nil:
		return t.lane.GetLabel()
	case t.repo != nil:
		return t.repo.GetLabel()
	}
	return t.project.GetLabel() + " " + t.project.GetPath()
}

// leaf reports whether a row cannot have rows below it.
func (t twig) leaf() bool {
	switch {
	case t.session != nil || t.more:
		return true
	case t.shelf:
		return false
	case t.said != "":
		return true
	case t.lane != nil:
		return len(t.lane.GetSessions()) == 0
	case t.repo != nil:
		return len(t.repo.GetLanes()) == 0
	}
	return false
}

// below returns the rows below a row.
func (t twig) below(of map[string]branch) []twig {
	b := of[t.project.GetId()]
	sessions := func(all []*sessionsv1.Session) []twig {
		out := make([]twig, len(all))
		for i, s := range all {
			out[i] = twig{key: t.key + "/s:" + s.GetId(), project: t.project, session: s}
		}
		return out
	}
	switch {
	case t.session != nil || t.more:
		return nil
	case t.shelf:
		return sessions(b.node.GetShelf())
	case t.said != "":
		return nil
	case t.lane != nil:
		return sessions(t.lane.GetSessions())
	case t.repo != nil:
		if lanes := t.repo.GetLanes(); len(lanes) == 1 {
			// A single lane shows beside the repository's name.
			return sessions(lanes[0].GetSessions())
		}
		out := make([]twig, len(t.repo.GetLanes()))
		for i, lane := range t.repo.GetLanes() {
			out[i] = twig{key: t.key + "/l:" + lane.GetId(), project: t.project, repo: t.repo, lane: lane}
		}
		return out
	}
	var out []twig
	switch {
	case b.node == nil && b.err != nil:
		return []twig{{key: t.key + "/failed", project: t.project, said: kit.Said(b.err), failed: true}}
	case b.node == nil && b.gone:
		return []twig{{key: t.key + "/none", project: t.project, said: kit.T("The project has no sessions yet.")}}
	case b.node == nil:
		return []twig{{key: t.key + "/loading", project: t.project, said: kit.T("Loading")}}
	}
	if len(b.node.GetShelf()) > 0 {
		out = append(out, twig{key: t.key + "/shelf", project: t.project, shelf: true, said: kit.T("Pinned and running")})
	}
	for _, repo := range b.node.GetRepos() {
		out = append(out, twig{key: t.key + "/r:" + repo.GetId(), project: t.project, repo: repo})
	}
	if b.err != nil {
		out = append(out, twig{key: t.key + "/failed", project: t.project, said: kit.Said(b.err), failed: true})
	}
	if b.node.GetCursor() != "" {
		said := kit.T("Show older sessions")
		if b.busy {
			said = kit.T("Loading")
		}
		out = append(out, twig{key: t.key + "/more", project: t.project, more: true, said: said})
	}
	if len(out) == 0 {
		out = append(out, twig{key: t.key + "/none", project: t.project, said: kit.T("The project has no folders or sessions yet.")})
	}
	return out
}

// find returns the visible row with the given key, or nil.
func find(rows []twig, of map[string]branch, open []string, key string) *twig {
	for i := range rows {
		if rows[i].key == key {
			return &rows[i]
		}
		if slices.Contains(open, rows[i].key) {
			if got := find(rows[i].below(of), of, open, key); got != nil {
				return got
			}
		}
	}
	return nil
}

// before finds the visible row directly above the row with the given key, and returns its key or an empty string.
func before(rows []twig, of map[string]branch, open []string, key string) string {
	last := ""
	var walk func(rows []twig) bool
	walk = func(rows []twig) bool {
		for _, t := range rows {
			if t.key == key {
				return true
			}
			if last = t.key; slices.Contains(open, t.key) && walk(t.below(of)) {
				return true
			}
		}
		return false
	}
	if !walk(rows) {
		return ""
	}
	return last
}

// treeKept keeps the tree's open and selected rows while another tab shows.
type treeKept struct {
	open     *state.Store[[]string]
	selected *state.Store[string]
}

// treeTab shows the project tree: the projects, their repositories and folders, the branches and worktrees in each repository, and
// the sessions that work there.
var treeTab = component.New(func(c *state.Ctx, kept *treeKept) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	listed := useProjects(c, true)
	signal := useSessionSignal(c)
	tree := kit.UseQuery(c, func(ctx context.Context) (*projectsv1.TreeResponse, error) {
		return projectService(env).Tree(ctx, &projectsv1.TreeRequest{Previews: proto.Int32(1)})
	}, listed.Value, signal)
	pages := usePages(c)
	open, selected := state.Use(c, kept.open), state.Use(c, kept.selected)
	useStart(c, func() {
		for _, key := range open {
			if id, ok := strings.CutPrefix(key, "p:"); ok && !strings.Contains(id, "/r:") {
				pages.load(id, false)
			}
		}
	})
	// The open projects reload together with the tree, so that both show the same sessions.
	useChange(c, func() {
		for id := range pages.of {
			pages.load(id, false)
		}
	}, tree.Value)
	expand := func(keys []string) {
		for _, n := range tree.Value.GetProjects() {
			if _, loaded := pages.of[n.GetId()]; !loaded && slices.Contains(keys, "p:"+n.GetId()) {
				pages.load(n.GetId(), false)
			}
		}
		kept.open.Set(keys)
	}
	reload := func() {
		listed.Reload()
		tree.Reload()
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("New project"), Key: "a", Primary: true, Do: func() { createProject(env, nil, reload) }},
		{Label: kit.T("Reload"), Key: "r", Do: reload},
	}}, kit.Load(tree, func(r *projectsv1.TreeResponse) element.Node {
		rows := make([]twig, len(r.GetProjects()))
		for i, n := range r.GetProjects() {
			rows[i] = twig{key: "p:" + n.GetId(), project: n}
		}
		if len(rows) == 0 {
			return kit.Empty(kit.T("There are no projects or sessions yet. Create a project with \"New project\", or start a session in a folder."))
		}
		current := find(rows, pages.of, open, selected)
		if current == nil {
			current = &rows[0]
		}
		enter := func(t twig) {
			switch {
			case t.session != nil:
				env.OpenSession(t.session.GetId(), t.session.GetProfile())
			case t.more:
				// This row disappears after the last page, so select the session above it.
				kept.selected.Set(before(rows, pages.of, open, t.key))
				pages.load(t.project.GetId(), true)
			case t.failed:
				pages.load(t.project.GetId(), false)
			}
		}
		return component.Col(component.Props{Style: kit.Fill},
			component.Tree(component.TreeProps[twig]{
				Collection: component.Collection[twig]{
					Props:    component.Props{Label: kit.T("Projects"), AutoFocus: true, Style: kit.Fill},
					Items:    rows,
					ItemKey:  func(t twig) string { return t.key },
					ItemText: twig.text,
					Selected: state.Bind(selected, kept.selected.Set),
					Filter:   component.Filter{Show: len(rows) > 8},
					OnActivate: func(e component.Entry[twig]) {
						enter(e.Item)
					},
				},
				Children: func(t twig) []twig { return t.below(pages.of) },
				Leaf:     twig.leaf,
				Expanded: state.Bind(open, expand),
				Branches: style.FrameRounded,
				Render: func(e component.Entry[twig]) element.Node {
					return twigRow(twigProps{twig: e.Item, list: listed.Value, active: r.GetActive(), session: session.ID})
				},
			}),
			rowActions(rowActionsProps{group: kit.T("Tree"), actions: twigActions(env, *current, listed.Value, reload, enter)}),
		)
	}))
})

// rowActionsProps are the props of rowActions.
type rowActionsProps struct {
	group   string
	actions []kit.Action
}

// rowActions sets up the keys and shows the buttons for the selected row's actions when the rows are not in a table.
var rowActions = component.New(func(c *state.Ctx, props rowActionsProps) element.Node {
	kit.UseActions(c, props.group, props.actions...)
	return kit.Buttons(props.actions...)
})

// twigActions returns the actions for a tree row.
func twigActions(env *kit.Env, t twig, r *projectsv1.ListResponse, reload func(), enter func(twig)) []kit.Action {
	folder := t.folder()
	files := kit.Action{Label: kit.T("Show the files"), Key: "o", Hidden: folder == "", Do: func() { env.Open("files", folder) }}
	about := kit.Action{Label: kit.T("About the folder"), Key: "i", Hidden: folder == "", Do: func() { env.Push(baseOf(folder), folderPage(folder)) }}
	switch {
	case t.session != nil:
		return []kit.Action{{Label: kit.T("Open in the chat"), Key: "g", Primary: true, Do: func() { enter(t) }}, files}
	case t.more:
		return []kit.Action{{Label: kit.T("Show older sessions"), Key: "g", Primary: true, Do: func() { enter(t) }}}
	case t.failed:
		return []kit.Action{{Label: kit.T("Try again"), Key: "g", Primary: true, Do: func() { enter(t) }}}
	case t.said != "":
		return nil
	case t.lane != nil || t.repo != nil:
		return []kit.Action{files, about}
	}
	if p := projectNamed(r.GetProjects(), t.project.GetId()); p != nil {
		return append([]kit.Action{
			{Label: kit.T("Details"), Key: "s", Do: func() { openProject(env, p.GetId(), p.GetName()) }},
			{Label: kit.T("Add a folder"), Key: "f", Do: func() { addFolder(env, p.GetId(), "", reload) }},
		}, projectActions(env, r, p, reload, nil)...)
	}
	return []kit.Action{
		{Label: kit.T("Make it a project"), Key: "p", Hidden: folder == "", Do: func() {
			createProject(env, &projectsv1.CreateRequest{Name: t.project.GetLabel(), Folders: []string{folder}}, reload)
		}},
		files, about,
	}
}

// twigProps are twigRow's props.
type twigProps struct {
	twig    twig
	list    *projectsv1.ListResponse
	active  string // The default project's ID
	session string // The chat's session ID
}

// twigRow draws a tree row.
var twigRow = component.New(func(c *state.Ctx, props twigProps) element.Node {
	t := props.twig
	sessions := func(n int32) string {
		if n == 0 {
			return kit.T("no sessions")
		}
		return kit.N(n, "%d session", "%d sessions", n)
	}
	row := func(parts ...element.Node) element.Node { return component.Row(component.Props{Gap: 1}, parts...) }
	switch {
	case t.session != nil:
		s := t.session
		said, tone := sessionState(s)
		var mine element.Node
		if s.GetId() == props.session {
			mine = kit.Badge(kit.T("In the chat"), style.Primary)
		}
		return row(short(titleOf(s)), kit.Badge(said, tone), mine, dimmed(kit.Ago(at(s.GetUpdated()))))
	case t.failed:
		return kit.Toned(line(t.said), style.Danger)
	case t.more:
		return kit.Toned(t.said, style.Primary)
	case t.said != "":
		return kit.Quiet(t.said)
	case t.lane != nil:
		return row(short(t.lane.GetLabel()), kit.Badge(purpose(t.lane), style.Neutral), dimmed(joined(sessions(t.lane.GetCount()), t.lane.GetPath())))
	case t.repo != nil:
		branch, kind := "", ""
		if lanes := t.repo.GetLanes(); len(lanes) == 1 {
			if kind = purpose(lanes[0]); lanes[0].GetLabel() != t.repo.GetLabel() {
				branch = lanes[0].GetLabel()
			}
		}
		return row(short(t.repo.GetLabel()), kit.Badge(kind, style.Neutral), dimmed(joined(branch, sessions(t.repo.GetCount()), t.repo.GetPath())))
	}
	n := t.project
	var badges []element.Node
	if n.GetId() == props.list.GetHere() && !n.GetHome() {
		badges = append(badges, kit.Badge(kit.T("This session"), style.Primary))
	}
	if n.GetId() == props.active && !n.GetHome() {
		badges = append(badges, kit.Badge(kit.T("Default"), style.Success))
	}
	kind := ""
	switch {
	case n.GetHome():
		kind = kit.T("sessions without a project")
	case n.GetAuto():
		kind = kit.T("found folder")
	}
	active := ""
	if n.GetActive() != nil && time.Since(at(n.GetActive())) > 0 {
		active = kit.Ago(at(n.GetActive()))
	}
	return row(kit.Strong(kit.Or(n.GetLabel(), n.GetPath())), element.Fragment(badges...),
		dimmed(joined(kind, sessions(n.GetCount()), active, n.GetPath())))
})

// purpose describes a worktree lane's purpose. It returns an empty string for any other lane.
func purpose(l *projectsv1.TreeLane) string {
	switch l.GetKind() {
	case "":
		return ""
	case "session":
		return kit.T("Session's worktree")
	case "subagent":
		return kit.T("Subagent's worktree")
	case "task":
		return kit.T("Task's worktree")
	}
	return kit.Humanize(l.GetKind())
}
