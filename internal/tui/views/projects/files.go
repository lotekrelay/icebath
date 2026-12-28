package projects

import (
	"context"
	"maps"
	"path"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// workspaceService returns a client for a workspace's files.
func workspaceService(env *kit.Env) workspacev1connect.WorkspaceServiceClient {
	return workspacev1connect.NewWorkspaceServiceClient(env.Conn())
}

// draft is a file's unsaved text.
type draft struct {
	text  string // Text in the editor
	stamp string // The file's stamp when the changes began
}

// drafts are the unsaved changes, by file path. They last as long as the view, so that nothing is lost when an editor page closes.
type drafts struct {
	mu sync.Mutex
	of map[string]draft
}

func (d *drafts) get(file string) (draft, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	got, ok := d.of[file]
	return got, ok
}

func (d *drafts) set(file string, to draft) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.of[file] = to
}

func (d *drafts) drop(file string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.of, file)
}

// opening is the starting point for a files view.
type opening struct {
	where *workspacev1.WhereResponse
	root  string // Top folder in the tree
	file  string // File to show, or empty
}

// begin finds the folder to show for a path. A folder shows itself. A file shows the workspace's folder if it is in there, or its own
// parent folder otherwise. An empty path shows the workspace's folder.
func begin(ctx context.Context, env *kit.Env, scope *workspacev1.Scope, at string) (*opening, error) {
	client := workspaceService(env)
	where, err := client.Where(ctx, &workspacev1.WhereRequest{Scope: scope})
	if err != nil {
		return nil, err
	}
	out := &opening{where: where, root: where.GetFolder()}
	if at == "" {
		return out, nil
	}
	listed, err := client.List(ctx, &workspacev1.ListRequest{Scope: scope, Path: at})
	if err == nil {
		out.root = listed.GetPath()
		return out, nil
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		return nil, err
	}
	// The path is not a folder, so it is either a file or missing.
	if _, failed := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: at}); failed != nil {
		return nil, failed
	}
	if !strings.HasPrefix(slashed(at), "/") && !strings.Contains(slashed(at), ":/") && !strings.HasPrefix(at, "~") {
		at = path.Join(slashed(where.GetFolder()), slashed(at))
	}
	if home := where.GetHome(); strings.HasPrefix(at, "~/") && home != "" {
		at = path.Join(slashed(home), at[2:])
	}
	out.root, out.file = parentOf(at), at
	if folder := where.GetFolder(); within(at, folder) {
		out.root = folder
	}
	return out, nil
}

// folder is the loaded state of a folder in the tree.
type folder struct {
	entries []*workspacev1.Entry
	loaded  bool
	err     error
}

// folders are the opened folders in the tree, by path.
type folders struct {
	of     map[string]folder
	load   func(path string) // Loads a folder
	forget func()            // Forgets all folders
}

// useFolders returns the folders that the component has loaded so far. It leaves out entries with one of the hidden names.
func useFolders(c *state.Ctx, scope *workspacev1.Scope, hidden []string) folders {
	env := kit.Use(c)
	of, change := state.UseReducer(c, func(now map[string]folder, set func(map[string]folder)) map[string]folder {
		next := maps.Clone(now)
		set(next)
		return next
	}, map[string]folder{})
	return folders{of: of, load: func(path string) {
		go func() {
			answer, err := workspaceService(env).List(env.Life(), &workspacev1.ListRequest{Scope: scope, Path: path, Hidden: hidden})
			change(func(m map[string]folder) {
				if err != nil {
					was := m[path]
					was.err = err
					m[path] = was
					return
				}
				m[path] = folder{entries: answer.GetEntries(), loaded: true}
			})
		}()
	}, forget: func() { change(func(m map[string]folder) { clear(m) }) }}
}

// leaf is a row in the file tree: a file, a folder, or a message about its parent folder.
type leaf struct {
	entry *workspacev1.Entry
	path  string // The entry's path, or the folder's path for a message
	said  string
	err   bool
}

func (l leaf) key() string {
	if l.entry == nil {
		return l.path + "\x00"
	}
	return l.path
}

// leaves returns the rows for a folder's content.
func (f folders) leaves(at string) []leaf {
	got, ok := f.of[at]
	switch {
	case got.err != nil:
		return []leaf{{path: at, said: kit.Said(got.err), err: true}}
	case !ok || !got.loaded:
		return []leaf{{path: at, said: kit.T("Loading")}}
	case len(got.entries) == 0:
		return []leaf{{path: at, said: kit.T("This folder is empty.")}}
	}
	out := make([]leaf, len(got.entries))
	for i, e := range got.entries {
		out[i] = leaf{entry: e, path: e.GetPath()}
	}
	return out
}

// entry returns the entry with the given path from the loaded folders, or nil.
func (f folders) entry(at string) *workspacev1.Entry {
	for _, folder := range f.of {
		for _, e := range folder.entries {
			if e.GetPath() == at {
				return e
			}
		}
	}
	return nil
}

// filesView shows the workspace files for the chat's session, or a folder on the server's computer while the chat has no session. Its
// argument is a path to a folder or a file.
func filesView(arg string) element.Node {
	arg = strings.TrimSpace(arg)
	if n := len(arg); n > 1 && (arg[0] == '"' || arg[0] == '\'') && arg[n-1] == arg[0] {
		arg = arg[1 : n-1]
	}
	return filesPage(arg)
}

var filesPage = component.New(func(c *state.Ctx, arg string) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	switch {
	case session.ID != "":
		return browser(browserProps{scope: &workspacev1.Scope{SessionId: session.ID}, start: arg}).Key("session:" + session.ID)
	case here(env):
		return browser(browserProps{scope: &workspacev1.Scope{Folder: env.Folder}, start: arg}).Key("folder")
	}
	return noSession(env, kit.T("The chat has no session yet. Open a session to see the server's files from this computer."))
})

// browserProps are browser's props.
type browserProps struct {
	scope *workspacev1.Scope
	start string // First path to show. Empty means the workspace's folder.
}

// browser shows a workspace's file tree with the opened file beside it.
var browser = component.New(func(c *state.Ctx, props browserProps) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	client, scope := workspaceService(env), props.scope
	at, setAt := state.UseState(c, props.start)
	hidden, setHidden := state.UseState(c, []string{".git", ".DS_Store"})
	open, setOpen := state.UseState(c, []string(nil))
	selected, setSelected := state.UseState(c, "")
	shown, setShown := state.UseState(c, "")
	mark, bump := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	kept := state.UseMemo(c, func() *drafts { return &drafts{of: map[string]draft{}} }, state.OnMount)
	began := kit.UseQuery(c, func(ctx context.Context) (*opening, error) { return begin(ctx, env, scope, at) }, at)
	root := ""
	if began.Value != nil {
		root = began.Value.root
	}
	git := kit.UseQuery(c, func(ctx context.Context) (*workspacev1.GitResponse, error) {
		if root == "" {
			return nil, nil
		}
		return client.Git(ctx, &workspacev1.GitRequest{Scope: scope, Path: root})
	}, root, mark)
	tree := useFolders(c, scope, hidden)
	// The tree loads again when the top folder or the hidden names change. It also loads again when a reply ends, because the agent
	// may have changed files.
	state.UseEffect(c, func() state.Cleanup {
		if root == "" {
			return nil
		}
		tree.load(root)
		for _, p := range open {
			if within(p, root) {
				tree.load(p)
			}
		}
		return nil
	}, state.On(root, mark, strings.Join(hidden, "/")))
	useChange(c, func() {
		if !session.Busy {
			bump(struct{}{})
		}
	}, session.Busy)
	useChange(c, func() {
		setShown(began.Value.file)
		setSelected(began.Value.file)
	}, began.Value)
	refresh := func() { bump(struct{}{}) }

	expand := func(keys []string) {
		for _, key := range keys {
			if _, known := tree.of[key]; !known {
				tree.load(key)
			}
		}
		setOpen(keys)
	}
	edit := func(file string, fresh bool) {
		env.Push(baseOf(file), editor(editorProps{scope: scope, path: file, fresh: fresh, drafts: kept, saved: func(saved string) {
			refresh()
			setShown(saved)
			setSelected(saved)
		}}))
	}
	create := func(folder string) {
		env.Prompt(kit.Prompt{
			Title: kit.T("New file"), Label: kit.T("Name"), Yes: kit.T("Start writing"), Placeholder: "notes.md",
			Hint: kit.T("The file goes into %s. It is created when you save it.", folder),
			Submit: func(_ context.Context, name string) error {
				edit(path.Join(slashed(folder), strings.TrimSpace(name)), true)
				return nil
			},
		})
	}
	target := root
	current := tree.entry(selected)
	if current != nil {
		if target = parentOf(selected); current.GetFolder() {
			target = selected
		}
	}
	rename := func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Rename %s", current.GetName()), Label: kit.T("New name"), Value: current.GetName(), Yes: kit.T("Rename"),
			Submit: func(ctx context.Context, name string) error {
				answer, err := client.Rename(ctx, &workspacev1.RenameRequest{
					Scope: scope, Path: current.GetPath(), Name: strings.TrimSpace(name), RequestId: uuid.NewString(),
				})
				if err != nil {
					return err
				}
				env.Notify(style.Success, kit.T("Renamed"), answer.GetPath())
				setSelected(answer.GetPath())
				if shown == current.GetPath() {
					setShown(answer.GetPath())
				}
				refresh()
				return nil
			},
		})
	}
	var where *workspacev1.WhereResponse
	if began.Value != nil {
		where = began.Value.where
	}
	file, dir := current != nil && !current.GetFolder(), current != nil && current.GetFolder()
	ofEntry := []kit.Action{
		{Label: kit.T("Edit"), Key: "e", Hidden: !file, Do: func() { edit(selected, false) }},
		{Label: kit.T("Open folder"), Key: "o", Hidden: !dir, Do: func() { setAt(selected) }},
		{Label: kit.T("Rename"), Key: "n", Hidden: current == nil, Disabled: !where.GetRenames(), Do: rename},
		{Label: kit.T("Show changes"), Key: "d", Hidden: !file || git.Value.GetRoot() == "", Do: func() {
			env.Push(kit.T("Changes"), changesPage(changesProps{scope: scope, folder: root, file: selected, local: where.GetLocal()}))
		}},
		{Label: kit.T("About"), Key: "i", Hidden: !file, Run: func(ctx context.Context) error { return aboutFile(ctx, env, scope, selected) }},
		{Label: kit.T("Copy path"), Key: "c", Hidden: current == nil, Do: func() { env.Copy(selected) }},
	}
	head := joined(root, git.Value.GetBranch())
	if where != nil && !where.GetLocal() {
		head = joined(head, kit.T("on %s", where.GetTerminal()))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Files"), Actions: []kit.Action{
		{Label: kit.T("Changes"), Key: "g", Disabled: git.Value.GetRoot() == "", Do: func() {
			env.Push(kit.T("Changes"), changesPage(changesProps{scope: scope, folder: root, local: where.GetLocal()}))
		}},
		{Label: kit.T("New file"), Key: "a", Disabled: root == "", Do: func() { create(target) }},
		{Label: kit.T("Up"), Key: "u", Disabled: root == "" || parentOf(root) == root, Do: func() { setAt(parentOf(root)) }},
		{Label: kit.T("Another folder"), Key: "f", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Open a folder or a file"), Label: kit.T("Path"), Value: root, Optional: true, Yes: kit.T("Open"),
				Hint: kit.T("A path on the computer where the agent works. Leave it empty to open the workspace's folder."),
				Submit: func(_ context.Context, p string) error {
					setAt(strings.TrimSpace(p))
					return nil
				},
			})
		}},
		{Label: kit.T("Names to hide"), Key: "h", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Names to hide"), Label: kit.T("Names"), Value: strings.Join(hidden, ", "), Optional: true, Yes: kit.T("Save"),
				Hint: kit.T("Separate the names with commas. Files and folders with these names are hidden. Leave it empty to show everything."),
				Submit: func(_ context.Context, text string) error {
					var names []string
					for _, name := range strings.Split(text, ",") {
						if name = strings.TrimSpace(name); name != "" {
							names = append(names, name)
						}
					}
					setHidden(names)
					return nil
				},
			})
		}},
		{Label: kit.T("Reload"), Key: "r", Do: refresh},
	}}, kit.Load(began, func(o *opening) element.Node {
		var viewer element.Node
		if shown == "" {
			viewer = kit.Empty(kit.T("Choose a file to see it here."))
		} else {
			viewer = fileView(fileProps{scope: scope, path: shown, mark: mark}).Key(shown)
		}
		return component.Col(component.Props{Style: kit.Fill},
			short(head),
			kit.Split("files", 0.36,
				component.Tree(component.TreeProps[leaf]{
					Collection: component.Collection[leaf]{
						Props: component.Props{Label: kit.T("Files"), AutoFocus: true, Style: kit.Fill},
						Items: tree.leaves(o.root), ItemKey: leaf.key,
						ItemText: func(l leaf) string {
							if l.entry == nil {
								return l.said
							}
							return l.entry.GetName()
						},
						Selected: state.Bind(selected, setSelected),
						OnActivate: func(e component.Entry[leaf]) {
							switch l := e.Item; {
							case l.entry == nil:
								tree.load(l.path)
							case !l.entry.GetFolder():
								setShown(l.path)
							}
						},
					},
					Children: func(l leaf) []leaf { return tree.leaves(l.path) },
					Leaf:     func(l leaf) bool { return l.entry == nil || !l.entry.GetFolder() },
					Expanded: state.Bind(open, expand),
					Render: func(e component.Entry[leaf]) element.Node {
						switch l := e.Item; {
						case l.err:
							return kit.Toned(line(l.said), style.Danger)
						case l.entry == nil:
							return kit.Quiet(l.said)
						case l.entry.GetFolder():
							return component.Text(l.entry.GetName()+"/", style.Style{TextWrap: style.WrapTruncate})
						default:
							name := l.entry.GetName()
							if _, changed := kept.get(l.path); changed {
								name += " *"
							}
							return component.Text(name, style.Style{TextWrap: style.WrapTruncate})
						}
					},
				}),
				viewer,
			),
			rowActions(rowActionsProps{group: kit.T("Selected file"), actions: ofEntry}),
		)
	}))
})

// aboutFile shows a file's details without reading its content.
func aboutFile(ctx context.Context, env *kit.Env, scope *workspacev1.Scope, file string) error {
	client := workspaceService(env)
	found, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: file})
	if err != nil {
		return err
	}
	git, err := client.Git(ctx, &workspacev1.GitRequest{Scope: scope, Path: file})
	if err != nil {
		return err
	}
	target := ""
	if found.GetPath() != file {
		target = found.GetPath()
	}
	size := kit.Size(float64(found.GetSize()))
	if found.GetSize() >= 1024 {
		size = joined(size, kit.N(found.GetSize(), "%s byte", "%s bytes", kit.Number(found.GetSize())))
	}
	env.Show(baseOf(file), kit.Facts(
		kit.Fact{Label: kit.T("Path"), Value: file},
		kit.Fact{Label: kit.T("Link target"), Value: target},
		kit.Fact{Label: kit.T("Size"), Value: size},
		kit.Fact{Label: kit.T("Repository"), Value: kit.Or(git.GetRoot(), kit.T("Not in a git repository"))},
		kit.Fact{Label: kit.T("Branch"), Value: git.GetBranch()},
		kit.Fact{Label: kit.T("Change stamp"), Value: found.GetStamp(), Hint: kit.T("The stamp changes whenever the file changes.")},
	))
	return nil
}
