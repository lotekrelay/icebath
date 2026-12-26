package views

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	linesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lines/v1"
	workspacev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
)

// workspaceView browses the shown session's workspace files, wherever its terminal runs.
func workspaceView() View {
	return View{
		Target: "workspace", Also: []string{"files"}, Title: "Files", About: "Browse, read, edit and find files in this session's workspace",
		Group: GroupWorkspace, Words: "files folders browse explorer read edit code open mention",
		Render: func(open Open) m.Node { return workspacePage(open) },
	}
}

// workspacePage shows a file browser for the shown session's workspace, and starts the browser over for each session the window shows.
var workspacePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	return workspaceFiles(workspaceFilesProps{session: session, argument: open.Argument, close: open.Close}).Key("session:" + session)
})

// workspaceFilesProps configure one session's file browser.
type workspaceFilesProps struct {
	// session is the shown session's ID, empty while the conversation has no session yet
	session string
	// argument is the path the view opens on, a folder or a file
	argument string
	// close leaves the view
	close func()
}

// workspacePlace is where the file browser is.
type workspacePlace struct {
	// folder is the folder listed, where empty means the browser's starting folder
	folder string
	// choose is the entry chosen when the folder shows, where empty means the first entry
	choose string
	// turn counts the moves, so each move lists its folder again
	turn int
}

// workspaceStart is the workspace and the place the browser starts in.
type workspaceStart struct {
	// where describes the workspace
	where *workspacev1.WhereResponse
	// folder is the folder the browser starts in, and choose the entry chosen there
	folder, choose string
}

// workspaceListed is one folder's listing and the move it answers.
type workspaceListed struct {
	// turn is the move the listing answers
	turn int
	// list is the listing
	list *workspacev1.ListResponse
}

// workspaceItem is one row in the file browser: a folder entry, or the way up to the folder above.
type workspaceItem struct {
	// entry is the file or folder
	entry *workspacev1.Entry
	// up marks the row that leads to the folder above
	up bool
}

// workspaceShown is the chosen entry's detail: a file's first part, or a folder's entries.
type workspaceShown struct {
	// path is the entry the detail answers
	path string
	// piece is the start of a file
	piece workspacePiece
	// inside is a folder's listing
	inside *workspacev1.ListResponse
}

// workspaceFiles lists a folder in the session's workspace, folders first, and shows the chosen file with syntax colors or the chosen
// folder's entries. It moves between folders, reads whole files a part at a time, edits, makes, renames and deletes files and folders,
// finds files by name and by the text in them, and mentions a file or a folder in the conversation.
var workspaceFiles = m.Component(func(c *m.Ctx, p workspaceFilesProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	link := kit.UseLink(c)
	scope := &workspacev1.Scope{SessionId: p.session}
	lineFolder := ""
	if p.session == "" && (link.Reach.Local || link.Reach.Server == "") {
		scope.Folder, lineFolder = app.Folder, app.Folder
	}
	service := func(conn core.Conn) workspacev1connect.WorkspaceServiceClient {
		return workspacev1connect.NewWorkspaceServiceClient(conn)
	}

	start := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (workspaceStart, error) {
		client := service(conn)
		where, err := client.Where(ctx, &workspacev1.WhereRequest{Scope: scope})
		if err != nil {
			return workspaceStart{}, err
		}
		begin := workspaceStart{where: where, folder: where.GetFolder()}
		if asked := strings.TrimSpace(p.argument); asked != "" {
			if stat, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: asked}); err == nil {
				begin.folder, begin.choose = workspaceParent(stat.GetPath()), stat.GetPath()
			} else {
				begin.folder = asked
			}
		}
		return begin, nil
	}, nil, scope.Folder)
	where := start.Value.where
	home, top := where.GetHome(), where.GetFolder()

	place, setPlace := m.UseUpdater(c, workspacePlace{})
	folder, choose := place.folder, place.choose
	if place.turn == 0 {
		folder, choose = start.Value.folder, start.Value.choose
	}
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (workspaceListed, error) {
		if folder == "" {
			return workspaceListed{turn: -1}, nil
		}
		list, err := service(conn).List(ctx, &workspacev1.ListRequest{Scope: scope, Path: folder})
		return workspaceListed{turn: place.turn, list: list}, err
	}, nil, folder, place.turn)
	current := listed.Value.list
	fresh := current != nil && listed.Value.turn == place.turn
	same := current != nil && (fresh || current.GetPath() == folder)
	at := folder
	if same {
		at = current.GetPath()
	}
	parent := workspaceParent(at)
	moveTo := func(folder, choose string) {
		setPlace(func(was workspacePlace) workspacePlace {
			return workspacePlace{folder: folder, choose: choose, turn: was.turn + 1}
		})
	}

	var items []workspaceItem
	if same {
		if parent != "" && parent != at {
			items = append(items, workspaceItem{entry: &workspacev1.Entry{Name: "..", Path: parent, Folder: true}, up: true})
		}
		for _, entry := range current.GetEntries() {
			items = append(items, workspaceItem{entry: entry})
		}
	}

	chosen, setChosen := m.UseState(c, "")
	settled := m.UseDebounce(c, chosen, 120*time.Millisecond)
	var picked *workspacev1.Entry
	for _, item := range items {
		if !item.up && item.entry.GetPath() == settled {
			picked = item.entry
		}
	}
	shown := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (workspaceShown, error) {
		if picked == nil {
			return workspaceShown{}, nil
		}
		if picked.GetFolder() {
			inside, err := service(conn).List(ctx, &workspacev1.ListRequest{Scope: scope, Path: picked.GetPath()})
			return workspaceShown{path: picked.GetPath(), inside: inside}, err
		}
		piece, err := workspaceRead(ctx, conn, scope, picked.GetPath(), 0, workspacePreviewSize)
		return workspaceShown{path: picked.GetPath(), piece: piece}, err
	}, nil, settled, place.turn, same)
	git := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*workspacev1.GitResponse, error) {
		if !same {
			return nil, nil
		}
		return service(conn).Git(ctx, &workspacev1.GitRequest{Scope: scope, Path: at})
	}, nil, at, same)

	session := p.session
	shell := func(title, line, shellName, end, choose string) {
		nav.Ask(func(close func()) m.Node {
			return workspaceTask(workspaceTaskProps{title: title, close: close,
				run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					code, err := workspaceLine(ctx, conn, w, &linesv1.RunRequest{SessionId: session, Folder: lineFolder, Line: line,
						Shell: shellName}, tell)
					switch {
					case err != nil:
						return "", err
					case code != 0:
						return "", errors.New(w.T("The command ended with exit code %d.", code))
					}
					return end, nil
				},
				done: func() { moveTo(at, choose) }})
		})
	}
	grep := func() {
		here := at
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Search in files"), Action: w.T("Search"), Hint: w.T("Text to find"), Close: close,
				About: w.T("A shell line in this session's terminal looks for the text in every file below %s.", workspaceTilde(here, home)),
				Submit: func(_ context.Context, value string) error {
					text := strings.TrimSpace(value)
					if text == "" {
						return errors.New(w.T("Give the text to find."))
					}
					line, shellName := workspaceGrep(here, text)
					nav.Ask(func(close func()) m.Node {
						return workspaceTask(workspaceTaskProps{title: w.T("Search for %s", text), close: close,
							run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
								found, open := 0, false
								code, err := workspaceLine(ctx, conn, w, &linesv1.RunRequest{SessionId: session, Folder: lineFolder, Line: line,
									Shell: shellName}, func(output string) {
									found += strings.Count(output, "\n")
									open = !strings.HasSuffix(output, "\n")
									tell(output)
								})
								if open {
									found++
								}
								switch {
								case err != nil:
									return "", err
								case code > 1:
									return "", errors.New(w.T("The command ended with exit code %d.", code))
								case found == 0:
									return w.T("No file has the text."), nil
								}
								return w.N(found, "%d matching line", "%d matching lines", found), nil
							}})
					})
					return nil
				}})
		})
	}
	read := func(path string) {
		nav.Ask(func(close func()) m.Node {
			return workspaceReader(workspaceReaderProps{scope: scope, path: path, home: home, close: close})
		})
	}
	mention := func(path string, isFolder bool) {
		var text string
		run.Do(w.T("Mention"), func(ctx context.Context, _ core.Conn) error {
			var err error
			text, err = app.Reference(ctx, path, isFolder)
			return err
		}, func() { nav.Compose(text + " ") })
	}
	copyPath := func(path string) {
		clip.Copy(path)
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: path, Key: "copy"})
	}
	edit := func(path string) {
		name := workspaceBase(path)
		var text, stamp string
		run.Do(w.T("Edit"), func(ctx context.Context, conn core.Conn) error {
			client := service(conn)
			got, err := client.Read(ctx, &workspacev1.ReadRequest{Scope: scope, Path: path})
			if err != nil {
				return err
			}
			if data := got.GetData(); bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
				return errors.New(w.T("This file is not text, so it cannot be edited here."))
			}
			stat, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: path})
			if err != nil {
				return err
			}
			text, stamp = string(got.GetData()), stat.GetStamp()
			return nil
		}, func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Form(kit.FormProps{Title: w.T("Edit %s", name), Action: w.T("Save"), Close: close,
					About:  w.T("Saving replaces the whole file with this text."),
					Fields: []kit.Field{{Key: "text", Label: workspaceTilde(path, home), Kind: kit.FieldLong, Value: text}},
					Submit: func(ctx context.Context, values map[string]string) error {
						_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*workspacev1.WriteResponse, error) {
							client := service(conn)
							now, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: path})
							if err != nil {
								return nil, err
							}
							if now.GetStamp() != stamp {
								return nil, errors.New(w.T("The file changed on disk after you opened it. Close this form and edit the file again."))
							}
							return client.Write(ctx, &workspacev1.WriteRequest{Scope: scope, Path: path, Text: values["text"]})
						})
						if err == nil {
							moveTo(at, path)
						}
						return err
					}})
			})
		})
	}
	create := func() {
		here := at
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("New file"), Action: w.T("Create"), Close: close,
				About: w.T("The file goes into %s.", workspaceTilde(here, home)),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Hint: "notes.md", Needed: true,
						Help: w.T("A name with a slash goes into a folder below this one, which must exist.")},
					{Key: "text", Label: w.T("Text"), Kind: kit.FieldLong},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					name := strings.TrimSpace(values["name"])
					path := workspaceJoin(here, name)
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*workspacev1.WriteResponse, error) {
						client := service(conn)
						_, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: path})
						switch {
						case err == nil:
							return nil, errors.New(w.T("A file named %s is already there.", name))
						case core.Code(err) != connect.CodeNotFound:
							return nil, err
						}
						return client.Write(ctx, &workspacev1.WriteRequest{Scope: scope, Path: path, Text: values["text"]})
					})
					if err == nil {
						moveTo(workspaceParent(path), path)
					}
					return err
				}})
		})
	}
	taken := func(name string) bool {
		for _, item := range items {
			if !item.up && item.entry.GetName() == name {
				return true
			}
		}
		return false
	}
	makeFolder := func() {
		here := at
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("New folder"), Action: w.T("Create"), Hint: w.As("example name", "docs"), Close: close,
				About: w.T("A shell line in this session's terminal makes the folder in %s.", workspaceTilde(here, home)),
				Submit: func(_ context.Context, value string) error {
					name := strings.TrimSpace(value)
					switch {
					case name == "":
						return errors.New(w.T("Give the folder a name."))
					case taken(name):
						return errors.New(w.T("A file or folder named %s is already there.", name))
					}
					path := workspaceJoin(here, name)
					line, shellName := workspaceMake(path)
					shell(w.T("New folder %s", name), line, shellName, w.T("Made the folder %s.", name), path)
					return nil
				}})
		})
	}
	rename := func(path string) {
		name := workspaceBase(path)
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", name), Value: name, Action: w.T("Rename"), Close: close,
				About: w.T("The new name stays in the same folder."),
				Submit: func(ctx context.Context, value string) error {
					to := strings.TrimSpace(value)
					if to == name {
						return nil
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*workspacev1.RenameResponse, error) {
						return service(conn).Rename(ctx, &workspacev1.RenameRequest{Scope: scope, Path: path, Name: to, RequestId: uuid.NewString()})
					})
					if err == nil {
						moveTo(at, answer.GetPath())
					}
					return err
				}})
		})
	}
	remove := func(path string, isFolder bool) {
		name := workspaceBase(path)
		about := w.T("The file is deleted from disk.")
		if isFolder {
			about = w.T("The folder is deleted from disk with everything in it.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete %s?", name), Detail: workspaceTilde(path, home), Danger: true,
				Action: w.T("Delete"), Close: close,
				About: about + " " + w.T("A shell line in this session's terminal deletes it, through the session's approvals."),
				Run: func(context.Context) error {
					line, shellName := workspaceRemove(path, isFolder)
					shell(w.T("Delete %s", name), line, shellName, w.T("Deleted %s.", name), "")
					return nil
				}})
		})
	}
	goTo := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Go to"), Value: at, Action: w.As("verb", "Go"), Close: close,
				About: w.T("A folder or a file in this workspace. A relative path starts in the session's folder, and ~ is the home folder."),
				Submit: func(ctx context.Context, value string) error {
					asked := strings.TrimSpace(value)
					if asked == "" {
						return errors.New(w.T("Give a path."))
					}
					target, err := core.Call(app, func(_ context.Context, conn core.Conn) (workspacePlace, error) {
						client := service(conn)
						if stat, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: asked}); err == nil {
							return workspacePlace{folder: workspaceParent(stat.GetPath()), choose: stat.GetPath()}, nil
						}
						list, err := client.List(ctx, &workspacev1.ListRequest{Scope: scope, Path: asked})
						if err != nil {
							return workspacePlace{}, err
						}
						return workspacePlace{folder: list.GetPath()}, nil
					})
					if err == nil {
						moveTo(target.folder, target.choose)
					}
					return err
				}})
		})
	}
	search := func() {
		nav.Ask(func(close func()) m.Node {
			return workspaceFind(workspaceFindProps{base: top, close: close, pick: func(path string, isFolder bool) {
				if isFolder {
					moveTo(path, "")
					return
				}
				moveTo(workspaceParent(path), path)
			}})
		})
	}

	waiting := off(!same, w.T("The folder is still being read."))
	// The way up is the row ".." on enter and backspace while that row is chosen, and the page's backspace everywhere else.
	actions := []kit.Action{}
	if up := parent != "" && parent != at; !up || chosen != parent {
		actions = append(actions, kit.Action{Key: "backspace", Title: w.T("up"), Off: off(!up, w.T("This is the top folder.")),
			Run: func() { moveTo(parent, at) }})
	}
	actions = append(actions, []kit.Action{
		{Key: "f", Title: w.T("find"), Off: off(top == "", w.T("The workspace is still being read.")), Run: search},
		{Key: "F", Title: w.T("search in files"), Off: waiting, Run: grep},
		{Key: "n", Title: w.T("new file"), Off: waiting, Run: create},
		{Key: "N", Title: w.T("new folder"), Off: waiting, Run: makeFolder},
		{Key: "ctrl+l", Title: w.T("go to"), Run: goTo},
		{Key: "w", Title: w.T("session folder"), Off: off(top == "" || at == top, w.T("This is the session's folder.")),
			Run: func() { moveTo(top, "") }},
		{Key: "~", Title: w.T("home"), Off: off(home == "" || at == home, w.T("This is the home folder.")), Run: func() { moveTo(home, "") }},
		{Key: "R", Title: w.T("refresh"), Run: func() { start.Reload(); listed.Reload(); shown.Reload(); git.Reload() }},
	}...)
	note := workspaceTilde(at, home)
	if branch := git.Value.GetBranch(); same && branch != "" {
		note += "  " + branch
	}
	page := kit.PageProps{Title: w.T("Files"), Note: note, Close: p.close, Actions: actions,
		Busy: run.Busy || (listed.Loading && same) || (start.Loading && start.Ready)}
	if !same {
		problem := cmp.Or(start.Problem, listed.Problem)
		loading := start.Loading || listed.Loading || problem == ""
		empty := kit.EmptyProps{Loading: loading, Problem: problem}
		if !loading && top != "" && at != top {
			empty.Action = &kit.Action{Title: w.T("Go to the session's folder"), Run: func() { moveTo(top, "") }}
		}
		return m.Box(m.Props{Key: "files:" + strconv.Itoa(place.turn), Style: kit.Fill()}, kit.Page(page, kit.Empty(empty)))
	}

	renameOff := off(!where.GetRenames(), w.T("Renaming here needs python3 on the workspace machine."))
	// A folder opens on its first entry, so the detail shows one of its files or folders rather than the way up.
	if choose == "" && len(items) > 1 && items[0].up {
		choose = items[1].entry.GetPath()
	}
	return m.Box(m.Props{Key: "files:" + strconv.Itoa(place.turn), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[workspaceItem]{
		Page:   page,
		ID:     "workspace",
		Items:  items,
		Choose: choose,
		Chosen: func(item workspaceItem) { setChosen(item.entry.GetPath()) },
		Empty: kit.EmptyProps{Title: w.T("There are no files in this folder"), About: w.T("Make a file here, or go to another folder."),
			Action: &kit.Action{Title: w.T("New file"), Run: create}},
		Row: func(item workspaceItem) kit.Row {
			if item.up {
				return kit.Row{Key: "..", Title: "..", Note: w.T("the folder above"), Plain: true}
			}
			entry := item.entry
			title := kit.OneLine(entry.GetName())
			if entry.GetFolder() {
				title += "/"
			}
			return kit.Row{Key: entry.GetPath(), Title: title, Plain: true, Dim: strings.HasPrefix(entry.GetName(), ".")}
		},
		Detail: func(item workspaceItem) m.Node {
			return workspaceDetail(workspaceDetailProps{item: item, shown: shown.Value, problem: shown.Problem, settled: settled, home: home,
				git: git.Value, empty: len(current.GetEntries()) == 0})
		},
		Actions: func(item workspaceItem) []kit.Action {
			entry := item.entry
			path := entry.GetPath()
			if item.up {
				return []kit.Action{{Key: "enter", Also: []string{"backspace"}, Title: w.T("up"), Main: true, Run: func() { moveTo(path, at) }}}
			}
			if entry.GetFolder() {
				return []kit.Action{
					{Key: "enter", Title: w.T("open"), Main: true, Run: func() { moveTo(path, "") }},
					{Key: "@", Title: w.T("mention"), Run: func() { mention(path, true) }},
					{Key: "r", Title: w.T("rename"), Off: renameOff, Run: func() { rename(path) }},
					{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { remove(path, true) }},
					{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyPath(path) }},
				}
			}
			binary := off(shown.Value.path == path && shown.Value.piece.binary, w.T("This file is not text."))
			return []kit.Action{
				{Key: "enter", Title: w.T("read"), Main: true, Off: binary, Run: func() { read(path) }},
				{Key: "e", Title: w.T("edit"), Off: binary, Run: func() { edit(path) }},
				{Key: "@", Title: w.T("mention"), Run: func() { mention(path, false) }},
				{Key: "r", Title: w.T("rename"), Off: renameOff, Run: func() { rename(path) }},
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { remove(path, false) }},
				{Key: "c", Title: w.T("copy path"), Quiet: true, Run: func() { copyPath(path) }},
			}
		},
	}))
})

// workspaceDetailProps configure the chosen entry's detail.
type workspaceDetailProps struct {
	// item is the chosen row
	item workspaceItem
	// shown is the detail as last read, and problem why the last read failed
	shown   workspaceShown
	problem string
	// settled is the entry the detail was last asked for
	settled string
	// home is the workspace user's home folder
	home string
	// git is the listed folder's repository
	git *workspacev1.GitResponse
	// empty says the listed folder has no entries
	empty bool
}

// workspaceDetail draws the chosen entry: a file's size and its first part with syntax colors, or a folder's entries.
var workspaceDetail = m.Component(func(c *m.Ctx, p workspaceDetailProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	entry := p.item.entry
	path := entry.GetPath()
	if p.item.up {
		rows := []m.Node{kit.Heading(th, w.T("The folder above"), workspaceTilde(path, p.home))}
		if p.empty {
			rows = append(rows, kit.Quiet(th, w.T("There are no files in this folder.")))
		}
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)
	}
	ready := p.shown.path == path
	facts := []kit.Fact{{Name: w.T("Path"), Value: workspaceTilde(path, p.home), Code: true}}
	var body m.Node
	switch {
	case !ready && p.problem != "" && p.settled == path:
		body = m.Text(p.problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !ready:
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	case entry.GetFolder():
		inside := p.shown.inside.GetEntries()
		facts = append(facts, kit.Fact{Name: w.T("Entries"), Value: w.Number(len(inside))})
		names := make([]string, 0, min(len(inside), 30)+1)
		for _, each := range inside[:min(len(inside), 30)] {
			name := each.GetName()
			if each.GetFolder() {
				name += "/"
			}
			names = append(names, name)
		}
		if len(inside) > 30 {
			names = append(names, w.T("and %d more", len(inside)-30))
		}
		if len(names) == 0 {
			body = kit.Quiet(th, w.T("There are no files in this folder."))
		} else {
			body = kit.Part(th, w.T("Inside"), kit.Items(th, core.ToneInfo, names...))
		}
	default:
		piece := p.shown.piece
		facts = append(facts, kit.Fact{Name: w.T("Size"), Value: w.Size(float64(piece.size))})
		switch {
		case piece.binary:
			body = kit.Quiet(th, w.T("This file is not text, so it cannot be shown here."))
		case piece.text == "":
			body = kit.Quiet(th, w.T("This file has no text."))
		default:
			count := workspaceLines(piece.text)
			header := w.N(count, "%d line", "%d lines", count)
			if piece.end < piece.size {
				header = w.T("The first %s, %s", w.Size(float64(piece.end)), header)
			}
			code := m.CodeBlock(m.CodeBlockProps{Code: kit.Clean(piece.text), Lang: entry.GetName(), ShowLineNumbers: true, SoftWrap: true,
				Header: m.Text(header, kit.Line().FGColor(th.FGSecondary)), Style: m.NewStyle().WPct(100)})
			if piece.end < piece.size {
				body = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, code, kit.Quiet(th, w.T("Open the file to read it in full.")))
			} else {
				body = code
			}
		}
	}
	// The header shows the folder's branch, so the detail shows the repository only where its root is not the listed folder.
	if root := p.git.GetRoot(); root != "" && root != workspaceParent(path) {
		facts = append(facts, kit.Fact{Name: w.T("Repository"), Value: workspaceTilde(root, p.home), Code: true})
	}
	name := entry.GetName()
	if entry.GetFolder() {
		name += "/"
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(name), ""),
		kit.Facts(facts),
		body,
	)
})
