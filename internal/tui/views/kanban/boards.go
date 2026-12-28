package kanban

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// boardsProps are the props of boardsTab.
type boardsProps struct {
	desk     desk
	show     func(board string) // Shows a board
	leave    func()             // Returns to the default board after the visible board is removed
	archived bool               // Lists archived boards as well at first
}

// boardsTab lists the profile's boards with their actions.
var boardsTab = component.New(func(c *state.Ctx, props boardsProps) element.Node {
	d := props.desk
	archived, setArchived := state.UseState(c, props.archived)
	followed := useBoards(c, archived)
	// A list that the user reloads shows until the server sends its next list.
	asked, setAsked := state.UseState(c, (*kanbanv1.BoardsResponse)(nil))
	state.UseEffect(c, func() state.Cleanup {
		setAsked(nil)
		return nil
	}, state.On(followed.Value))
	listed := followed
	if asked != nil {
		listed.Value = asked
	}
	reload := kit.Action{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error {
		r, err := d.client().Boards(ctx, &kanbanv1.BoardsRequest{Archived: archived})
		if err == nil {
			setAsked(r)
		}
		return err
	}}
	old := kit.Action{Label: kit.T("Show the archive"), Key: "v", Do: func() { setArchived(!archived) }}
	if archived {
		old.Label = kit.T("Hide the archive")
	}
	create := kit.Action{Label: kit.T("New board"), Key: "a", Primary: true, Disabled: !listed.Loaded, Do: func() {
		d.editBoard(nil, listed.Value.GetProjects())
	}}
	bring := kit.Action{Label: kit.T("Import"), Key: "m", Do: func() { d.bring(props.show) }}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{create, bring, old, reload}},
		kit.Load(listed, func(r *kanbanv1.BoardsResponse) element.Node {
			return kit.Table(kit.TableProps[*kanbanv1.Board]{
				Label: kit.T("Boards"), Items: r.GetBoards(), Key: (*kanbanv1.Board).GetSlug,
				Columns: []kit.Column[*kanbanv1.Board]{
					{Title: kit.T("Board"), Width: style.Fr(2), Text: func(b *kanbanv1.Board) string { return kit.Or(b.GetName(), b.GetSlug()) }},
					{Title: kit.T("Short name"), Width: style.Fr(1), Quiet: true, Text: (*kanbanv1.Board).GetSlug},
					{Title: kit.T("State"), Width: 10, Text: func(b *kanbanv1.Board) string {
						switch {
						case b.GetArchived():
							return kit.T("Archived")
						case b.GetCurrent():
							return kit.T("Default")
						}
						return ""
					}, Tone: func(b *kanbanv1.Board) style.Tone {
						if b.GetCurrent() {
							return style.Success
						}
						return style.Neutral
					}},
					{Title: kit.T("Tasks"), Width: 9, Align: style.End, Text: func(b *kanbanv1.Board) string { return strconv.Itoa(int(b.GetTotal())) }},
					{Title: kit.T("Running"), Width: 11, Align: style.End, Text: func(b *kanbanv1.Board) string { return count(int(b.GetCounts()["running"])) }},
					{Title: kit.T("Project"), Width: style.Fr(1), Text: (*kanbanv1.Board).GetProjectName},
				},
				OnOpen: func(b *kanbanv1.Board) {
					if b.GetArchived() {
						d.env.Go(b.GetName(), func(ctx context.Context) error { return d.details(ctx, b.GetSlug()) })
						return
					}
					props.show(b.GetSlug())
				},
				Actions: func(b *kanbanv1.Board) []kit.Action {
					return d.boardActions(b, r.GetProjects(), props.show, props.leave)
				},
			})
		}))
})

// boardActions returns the actions for a board.
func (d desk) boardActions(b *kanbanv1.Board, projects []*kanbanv1.Project, show func(string), leave func()) []kit.Action {
	slug, gone := b.GetSlug(), b.GetArchived()
	remove := func(forGood bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := d.client().RemoveBoard(ctx, &kanbanv1.RemoveBoardRequest{Slug: slug, Delete: forGood, RequestId: uuid.NewString()})
			if err == nil && slug == d.board {
				leave()
			}
			return d.told(answer.GetMessage(), err)
		}
	}
	return []kit.Action{
		{Label: kit.T("Show"), Key: "s", Hidden: gone, Do: func() { show(slug) }},
		{Label: kit.T("Make default"), Key: "u", Hidden: gone || b.GetCurrent(), Run: func(ctx context.Context) error {
			answer, err := d.client().UseBoard(ctx, &kanbanv1.UseBoardRequest{Slug: slug})
			return d.told(answer.GetMessage(), err)
		}},
		{Label: kit.T("Restore"), Key: "u", Hidden: !gone, Run: func(ctx context.Context) error {
			answer, err := d.client().SaveBoard(ctx, &kanbanv1.SaveBoardRequest{Slug: slug, Create: true, RequestId: uuid.NewString()})
			return d.told(answer.GetMessage(), err)
		}},
		{Label: kit.T("Edit"), Key: "e", Hidden: gone, Do: func() { d.editBoard(b, projects) }},
		{Label: kit.T("Details"), Key: "i", Run: func(ctx context.Context) error { return d.details(ctx, slug) }},
		{Label: kit.T("Export"), Key: "o", Hidden: gone, Do: func() { d.export(slug) }},
		{Label: kit.T("Archive"), Key: "d", Tone: style.Danger, Hidden: gone || slug == "default",
			Confirm: kit.T("Archive the board %s? Its tasks are archived with it and stop running. You can restore it later.", kit.Or(b.GetName(), slug)),
			Run:     remove(false)},
		{Label: kit.T("Delete for good"), Key: "x", Tone: style.Danger, Hidden: slug == "default",
			Confirm: kit.T("Delete the board %s for good? All of its tasks, comments, files and logs are deleted. This cannot be undone.",
				kit.Or(b.GetName(), slug)),
			Run: remove(true)},
	}
}

// details shows everything about a board, including how many tasks are archived.
func (d desk) details(ctx context.Context, slug string) error {
	r, err := d.client().ShowBoard(ctx, &kanbanv1.ShowBoardRequest{Slug: slug})
	if err != nil {
		return err
	}
	b := r.GetBoard()
	var counts []kit.Fact
	for _, key := range laneKeys {
		if n := r.GetCounts()[key]; n > 0 {
			counts = append(counts, kit.Fact{Label: laneName(key), Value: strconv.Itoa(int(n))})
		}
	}
	if len(counts) == 0 {
		counts = append(counts, kit.Fact{Label: kit.T("Tasks"), Value: kit.T("None")})
	}
	d.env.Show(kit.Or(b.GetName(), slug), component.Col(component.Props{Gap: 1},
		kit.Quiet(b.GetDescription()),
		kit.Facts(
			kit.Fact{Label: kit.T("Short name"), Value: b.GetSlug()},
			kit.Fact{Label: kit.T("Default board"), Value: yes(b.GetCurrent())},
			kit.Fact{Label: kit.T("Archived"), Value: yes(b.GetArchived())},
			kit.Fact{Label: kit.T("Project"), Value: b.GetProjectName()},
			kit.Fact{Label: kit.T("Repository"), Value: b.GetWorkdir()},
			kit.Fact{Label: kit.T("May write to"), Value: strings.Join(b.GetWritable(), "\n")},
			kit.Fact{Label: kit.T("Created"), Value: when(b.GetCreated())},
			kit.Fact{Label: kit.T("File"), Value: b.GetFile()},
		),
		kit.Section(kit.T("Tasks, including the archive"), kit.Facts(counts...))))
	return nil
}

// boardSheetProps are the props of boardSheet.
type boardSheetProps struct {
	desk     desk
	board    *kanbanv1.Board // Board to change. Nil creates a new board.
	projects []*kanbanv1.Project
	shut     func()
}

// editBoard opens the form for creating or changing a board.
func (d desk) editBoard(b *kanbanv1.Board, projects []*kanbanv1.Project) {
	title := kit.T("New board")
	if b != nil {
		title = kit.T("Edit %s", kit.Or(b.GetName(), b.GetSlug()))
	}
	d.env.Dialog(kit.Dialog{Title: title, Width: 84, Body: func(shut func()) element.Node {
		return boardSheet(boardSheetProps{desk: d, board: b, projects: projects, shut: shut})
	}})
}

// boardSheet asks for a board's name, its project and its folders.
var boardSheet = component.New(func(c *state.Ctx, props boardSheetProps) element.Node {
	d, b := props.desk, props.board
	slug := state.UseBinding(c, state.Default(b.GetSlug()))
	name := state.UseBinding(c, state.Default(b.GetName()))
	about := state.UseBinding(c, state.Default(b.GetDescription()))
	folder := state.UseBinding(c, state.Default(b.GetWorkdir()))
	project := state.UseBinding(c, state.Default(b.GetProject()))
	writable := state.UseBinding(c, state.Default(strings.Join(b.GetWritable(), "\n")))
	use := state.UseBinding(c, state.Default(false))
	var fields []element.Node
	if b == nil {
		fields = append(fields, textField(kit.T("Short name"),
			kit.T("Lowercase letters, digits and dashes. If an archived board has this name, it is restored."), "", slug))
	}
	fields = append(fields,
		textField(kit.T("Name"), "", "", name),
		textField(kit.T("Description"), kit.T("The board's purpose."), "", about),
		chooseField(kit.T("Project"), kit.T("New tasks belong to this project."), kit.T("No project"), project, projectChoices(props.projects)),
		d.folderField(kit.T("Repository"), kit.T("The full path to the repository for the tasks' worktrees."), folder),
		d.foldersField(kit.T("May write to"), kit.T("Folders that the board's workers may write to without asking."), writable))
	if !b.GetCurrent() {
		fields = append(fields, switchField(kit.T("Make default"), kit.T("The default board opens first, and commands use it."), use))
	}
	return sheet(sheetProps{fields: fields, yes: kit.T("Save"), shut: props.shut, send: func(ctx context.Context) error {
		request := &kanbanv1.SaveBoardRequest{Slug: strings.TrimSpace(slug.Get()), Create: b == nil, Use: use.Get(), RequestId: uuid.NewString()}
		// Only changed values are sent, so that a restored board keeps the values that are left empty here.
		for _, f := range []struct {
			was, now string
			to       **string
		}{{b.GetName(), name.Get(), &request.Name}, {b.GetDescription(), about.Get(), &request.Description},
			{b.GetWorkdir(), folder.Get(), &request.Workdir}, {b.GetProject(), project.Get(), &request.Project}} {
			if text := strings.TrimSpace(f.now); text != f.was {
				*f.to = &text
			}
		}
		if folders := lines(writable.Get()); !slices.Equal(folders, b.GetWritable()) {
			request.Writable = &kanbanv1.Folders{Folders: folders}
		}
		answer, err := d.client().SaveBoard(ctx, request)
		return d.told(answer.GetMessage(), err)
	}})
})

// tables logs the item counts for an export or an import, one line per kind.
func tables(counts map[string]int32, log *kit.Log) {
	for _, t := range []struct{ key, name string }{
		{"tasks", kit.T("Tasks")}, {"task_links", kit.T("Links")}, {"task_comments", kit.T("Comments")}, {"task_events", kit.T("Events")},
		{"task_runs", kit.T("Attempts")}, {"attachment_files", kit.T("Files")}, {"log_files", kit.T("Logs")},
	} {
		if n := counts[t.key]; n > 0 {
			log.Quiet(t.name + ": " + strconv.Itoa(int(n)))
		}
	}
}

// export writes a board to an archive on the server's computer and saves a copy on this computer if the user wants it.
func (d desk) export(slug string) {
	d.env.Ask(kit.T("Export the board %s", slug), kit.FormProps{
		Message: &kanbanv1.ExportBoardRequest{Slug: slug, Content: !d.near()}, Hide: []string{"slug"}, Yes: kit.T("Export"),
		Labels: map[string]string{
			"to": kit.T("Destination"), "skip_attachments": kit.T("Leave out the tasks' files"), "logs": kit.T("Include the workers' logs"),
			"content": kit.T("Save a copy on this computer"),
		},
		Hints: map[string]string{
			"to":      kit.T("The full path to a folder or an archive file on the server's computer. Leave it empty to use the folder that contains the boards."),
			"content": kit.T("You choose where to save it once the archive is ready."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.env.Task(kit.Task{Title: kit.T("Export the board %s", slug), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Writing the archive"), 0, 0)
				r, err := d.client().ExportBoard(ctx, m.(*kanbanv1.ExportBoardRequest))
				if err != nil {
					return err
				}
				log.Say(style.Success, kit.T("The board was exported to %s (%s).", r.GetArchive(), kit.Size(float64(r.GetSize()))))
				tables(r.GetCounts(), log)
				if len(r.GetContent()) > 0 {
					// The path comes from the server's computer, which may use different separators than this computer.
					name := r.GetArchive()[strings.LastIndexAny(r.GetArchive(), `/\`)+1:]
					d.keep(name, r.GetContent())
				}
				return nil
			}})
			return nil
		},
	})
}

// bring imports a board from an archive on this computer or on the server's computer.
func (d desk) bring(show func(string)) {
	if d.near() {
		d.bringHere(show)
		return
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Where is the archive?"), Options: []kit.Choice{
		{Value: "here", Label: kit.T("On this computer")}, {Value: "there", Label: kit.T("On the server's computer")},
	}, Pick: func(_ context.Context, where string) error {
		if where == "here" {
			d.bringHere(show)
		} else {
			d.bringAs(&kanbanv1.ImportBoardRequest{}, show)
		}
		return nil
	}})
}

// bringHere asks for an archive on this computer.
func (d desk) bringHere(show func(string)) {
	d.env.PickFile(kit.FilePick{Title: kit.T("Board archive"), Pick: func(_ context.Context, path string) error {
		content, err := readFile(path)
		if err == nil {
			d.bringAs(&kanbanv1.ImportBoardRequest{Content: content}, show)
		}
		return err
	}})
}

// bringAs asks for the imported board's short name and imports the board.
func (d desk) bringAs(request *kanbanv1.ImportBoardRequest, show func(string)) {
	only := []string{"slug", "use"}
	if len(request.GetContent()) == 0 {
		only = append(only, "path")
	}
	d.env.Ask(kit.T("Import a board"), kit.FormProps{
		Message: request, Only: only, Yes: kit.T("Import"),
		Labels: map[string]string{"path": kit.T("Archive"), "slug": kit.T("Short name"), "use": kit.T("Make default")},
		Hints: map[string]string{
			"path": kit.T("The full path to the archive on the server's computer."),
			"slug": kit.T("Leave it empty to use the name from the archive. If that name is taken, a number is added."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.env.Task(kit.Task{Title: kit.T("Import a board"), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Reading the archive"), 0, 0)
				r, err := d.client().ImportBoard(ctx, m.(*kanbanv1.ImportBoardRequest))
				if err != nil {
					return err
				}
				log.Say(style.Success, kit.T("The board %s was imported.", kit.Or(r.GetName(), r.GetBoard())))
				if r.GetUsed() {
					log.Line(kit.T("It is the default board."))
				}
				if r.GetRenamed() {
					log.Say(style.Warning, kit.T("The name %s is already taken, so this board is called %s.", r.GetRequested(), r.GetBoard()))
				}
				tables(r.GetCounts(), log)
				if r.GetParked() > 0 {
					log.Say(style.Warning, kit.N(r.GetParked(), "%d task is waiting in Triage because its folder is on another computer.",
						"%d tasks are waiting in Triage because their folders are on another computer.", r.GetParked()))
				}
				for _, w := range r.GetWarnings() {
					log.Say(style.Warning, w)
				}
				log.Quiet(kit.T("Board folder: %s", r.GetFolder()))
				show(r.GetBoard())
				return nil
			}})
			return nil
		},
	})
}
