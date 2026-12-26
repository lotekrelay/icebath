package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// kanbanBoardsTab lists the profile's boards, active boards first, each with its description or task counts, and makes, changes,
// archives, restores, deletes, exports and imports boards.
var kanbanBoardsTab = m.Component(func(c *m.Ctx, s kanbanShared) m.Node {
	k := kanbanUse(c, s)
	w := k.w
	again, setAgain := m.UseUpdater(c, 0)
	all := slices.Clone(s.boards.GetBoards())
	slices.SortStableFunc(all, func(a, b *kanbanv1.Board) int {
		switch {
		case a.GetArchived() == b.GetArchived():
			return 0
		case a.GetArchived():
			return 1
		}
		return -1
	})
	active := 0
	for _, board := range all {
		if !board.GetArchived() {
			active++
		}
	}
	return kit.Browse(kit.BrowseProps[*kanbanv1.Board]{
		Page: kit.PageProps{Title: w.T("Task board"), Note: w.N(active, "%d board", "%d boards", active), Tabs: s.tabs, Tab: s.tab, OnTab: s.setTab,
			Close: s.open.Close, Busy: k.run.Busy,
			Actions: []kit.Action{
				{Key: "n", Title: w.T("new board"), Run: func() { k.newBoard("") }},
				{Key: "I", Title: w.T("import"), Run: k.importBoard},
				{Key: "p", Title: w.T("planning"), Run: k.planning},
				{Key: "R", Title: w.T("refresh"), Run: func() { setAgain(func(n int) int { return n + 1 }) }},
				{Key: "s", Title: w.T("settings"), Run: func() { k.nav.Setting("kanban") }},
			}},
		ID: "kanban-boards", Items: all, Choose: s.board,
		Empty: kit.EmptyProps{Loading: !s.boardsReady && s.boardsProblem == "", Problem: s.boardsProblem, Title: w.T("No boards yet"),
			About:  w.T("A board sorts tasks into columns, from triage to done."),
			Action: &kit.Action{Title: w.T("New board"), Run: func() { k.newBoard("") }}},
		Row: func(board *kanbanv1.Board) kit.Row {
			note := kit.OneLine(board.GetDescription())
			if note == "" {
				note = cmp.Or(k.summary(board.GetCounts()), w.T("no tasks"))
			}
			row := kit.Row{Key: board.GetSlug(), Title: kit.OneLine(cmp.Or(board.GetName(), board.GetSlug())), Note: note, Tone: core.ToneGood,
				Plain: board.GetSlug() != s.board, Find: board.GetSlug() + " " + board.GetProjectName()}
			switch {
			case board.GetArchived():
				row.Group, row.Dim, row.Badge = w.T("Archived"), true, w.T("archived")
			case board.GetCurrent():
				row.Badge = w.T("default")
			}
			return row
		},
		Detail: func(board *kanbanv1.Board) m.Node {
			return kanbanBoardSheet(kanbanSheetProps{k: k, board: board, tick: s.tick, again: again})
		},
		Actions: k.boardOps,
	})
})

// boardOps returns what a user can do with a board: open it, make it the default or restore it, change it, and archive or delete it.
func (k kanbanKit) boardOps(board *kanbanv1.Board) []kit.Action {
	w := k.w
	slug := board.GetSlug()
	gone := board.GetArchived()
	restore := w.T("Restore the board first.")
	acts := []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Off: off(gone, restore), Run: func() {
		k.setBoard(slug)
		k.setTab(kanbanTabBoard)
	}}}
	if gone {
		acts = append(acts, kit.Action{Key: "space", Title: w.T("restore"), Run: func() { k.restoreBoard(board) }})
	} else {
		acts = append(acts, kit.Action{Key: "space", Title: w.T("make default"), Off: off(board.GetCurrent(), w.T("This is the default board already.")),
			Run: func() { k.useBoard(board) }})
	}
	removal := w.T("archive")
	if gone {
		removal = w.T("delete")
	}
	return append(acts,
		kit.Action{Key: "e", Title: w.T("edit"), Off: off(gone, restore), Run: func() { k.editBoard(board) }},
		kit.Action{Key: "r", Title: w.T("rename"), Off: off(gone, restore), Run: func() { k.renameBoard(board) }},
		kit.Action{Key: "d", Title: removal, Danger: true, Run: func() { k.removeBoard(board) }},
		kit.Action{Title: w.T("export"), Off: off(gone, restore), Run: func() { k.exportBoard(slug) }},
		kit.Action{Key: "t", Title: w.T("check"), Off: off(gone, restore), Run: func() { k.check(slug) }},
		kit.Action{Key: "c", Title: w.T("copy slug"), Run: func() { k.copy(slug) }},
	)
}

// kanbanSheetProps are the inputs for drawing a board's detail.
type kanbanSheetProps struct {
	// k is what the detail works with, and board the list's copy of the board
	k     kanbanKit
	board *kanbanv1.Board
	// tick and again change when the detail reads the board again: on the board's events, and when the user asks
	tick  uint64
	again int
}

// kanbanSheetRead is what a board's detail reads: the board in full, its counts, who can take its tasks, and how work is planned.
type kanbanSheetRead struct {
	// shown is the board with its counts, stats its tasks by assignee, ready who can take its tasks, and plans how work is planned
	shown *kanbanv1.ShowBoardResponse
	stats *kanbanv1.StatsResponse
	ready *kanbanv1.InitBoardResponse
	plans *kanbanv1.OrchestrationResponse
}

// kanbanBoardSheet draws a board in full: what it is, its tasks by column and by assignee, who can take its tasks and why ready ones
// wait, and how the profile plans work.
var kanbanBoardSheet = m.Component(func(c *m.Ctx, p kanbanSheetProps) m.Node {
	th := m.UseTheme(c)
	k := p.k
	w := k.w
	slug, gone := p.board.GetSlug(), p.board.GetArchived()
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (kanbanSheetRead, error) {
		service := kanbanv1connect.NewKanbanServiceClient(conn)
		var out kanbanSheetRead
		shown, err := service.ShowBoard(ctx, &kanbanv1.ShowBoardRequest{Slug: slug})
		if err != nil {
			return out, err
		}
		out.shown = shown
		if !gone {
			if stats, err := service.Stats(ctx, &kanbanv1.StatsRequest{Board: slug}); err == nil {
				out.stats = stats
			}
			if ready, err := service.InitBoard(ctx, &kanbanv1.InitBoardRequest{Board: slug}); err == nil {
				out.ready = ready
			}
		}
		if plans, err := service.Orchestration(ctx, &kanbanv1.OrchestrationRequest{}); err == nil {
			out.plans = plans
		}
		return out, nil
	}, []string{"projects"}, slug, gone, p.tick, p.again)
	board := read.Value.shown.GetBoard()
	if board.GetSlug() != slug {
		board = p.board
	}
	yes := ""
	if board.GetCurrent() {
		yes = w.T("Yes")
	}
	nodes := []m.Node{kit.Heading(th, kit.OneLine(cmp.Or(board.GetName(), slug)), board.GetDescription())}
	if read.Problem != "" {
		nodes = append(nodes, m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	// The sheets are built first and drawn with one name column, so the values of all of them start in one column.
	main := []kit.Fact{
		{Name: w.T("Slug"), Value: slug, Code: true},
		{Name: w.T("Default board"), Value: yes},
		{Name: w.T("Tasks"), Value: w.Number(board.GetTotal())},
		{Name: w.T("Project"), Value: board.GetProjectName()},
		{Name: w.T("Repository"), Value: board.GetWorkdir(), Code: true},
		{Name: w.T("Workers may also edit"), Value: strings.Join(board.GetWritable(), ", "), Code: true},
		{Name: w.T("Database"), Value: board.GetFile(), Code: true},
		{Name: w.T("Created"), Value: kanbanAt(w, board.GetCreated())},
	}
	counts := read.Value.shown.GetCounts()
	if len(counts) == 0 {
		counts = board.GetCounts()
	}
	columns := k.tally(counts)
	var people, starting, plans []kit.Fact
	oldest := ""
	if stats := read.Value.stats; stats != nil {
		for _, name := range slices.Sorted(maps.Keys(stats.GetByAssignee())) {
			people = append(people, kit.Fact{Name: name, Value: k.summary(stats.GetByAssignee()[name].GetCounts())})
		}
		if seconds := stats.GetOldestReadySeconds(); seconds > 0 {
			oldest = w.T("Waits for %s", kit.Took(time.Duration(seconds)*time.Second))
		}
	}
	if ready := read.Value.ready; ready != nil {
		start, every := w.T("Off"), ""
		if ready.GetDispatching() {
			start, every = w.T("On"), w.T("Every %s", ready.GetInterval())
		}
		starting = []kit.Fact{
			{Name: w.T("Start tasks"), Value: start},
			{Name: w.T("Looks for ready tasks"), Value: every},
			{Name: w.T("Can take tasks"), Value: w.List(ready.GetProfiles()...)},
			{Name: w.T("Oldest ready task"), Value: oldest, Tone: core.ToneWarn},
		}
	}
	if planned := read.Value.plans; planned != nil {
		plans = []kit.Fact{
			{Name: w.T("Planner"), Value: kanbanSetting(w, planned.GetPlanner(), planned.GetResolvedPlanner())},
			{Name: w.T("Fallback assignee"), Value: kanbanSetting(w, planned.GetDefaultAssignee(), planned.GetResolvedDefaultAssignee())},
			{Name: w.T("Split triage automatically"), Value: w.OnOff(planned.GetAutoDecompose())},
			{Name: w.T("Start subtasks at once"), Value: w.OnOff(planned.GetAutoPromote())},
		}
	}
	width := kit.FactsWidth(main, columns, people, starting, plans)
	nodes = append(nodes, kanbanFacts(main, width), kit.Part(th, w.T("Tasks by column"), kanbanFacts(columns, width)),
		kit.Part(th, w.T("Who works on what"), kanbanFacts(people, width)))
	if read.Value.ready != nil {
		nodes = append(nodes, kit.Part(th, w.T("Starting tasks"), kanbanFacts(starting, width),
			kit.Items(th, core.ToneWarn, read.Value.ready.GetWaits()...)))
	}
	nodes = append(nodes, kit.Part(th, w.T("How the profile plans work"), kanbanFacts(plans, width)))
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// kanbanFacts draws facts with their name column at least width cells wide, and nothing when none of them has a value.
func kanbanFacts(facts []kit.Fact, width int) m.Node {
	for _, fact := range facts {
		if strings.TrimSpace(fact.Value) != "" {
			return kit.FactsWide(facts, width)
		}
	}
	return nil
}

// kanbanSetting says which profile a setting names and which one is in effect, when the two differ.
func kanbanSetting(w *lang.Language, set, resolved string) string {
	switch {
	case set == "":
		return w.T("%s, the profile in use", resolved)
	case set != resolved:
		return w.T("%s, since %s does not exist", resolved, set)
	}
	return resolved
}

// newBoard asks for a board to make and makes it, or brings back the archived board with the same slug.
func (k kanbanKit) newBoard(slug string) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("New board"), Action: w.T("Create"), Close: close,
			About: w.T("A board has its own tasks. An archived board with the same slug comes back instead."),
			Fields: []kit.Field{
				{Key: "slug", Label: w.T("Slug"), Value: slug, Hint: w.T("work"), Needed: true, Help: w.T("The short name commands use.")},
				{Key: "name", Label: w.T("Name"), Hint: w.T("Work")},
				{Key: "description", Label: w.T("Purpose"), Kind: kit.FieldLong},
				{Key: "workdir", Label: w.T("Repository"), Hint: "/srv/repo", Help: w.T("Where worktree tasks are created on the host.")},
				{Key: "project", Label: w.T("Project"), Kind: kit.FieldChoice, Options: k.projects(w.T("No project"), "", ""),
					Help: w.T("New tasks are linked to it unless they say otherwise.")},
				{Key: "writable", Label: w.T("Folders workers may also edit"), Kind: kit.FieldLong,
					Help: w.T("One absolute folder path on the host per line.")},
				{Key: "use", Label: w.T("Make it the default board"), Kind: kit.FieldToggle, Value: "false"},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				slug := strings.TrimSpace(values["slug"])
				request := &kanbanv1.SaveBoardRequest{Slug: slug, Create: true, Use: values["use"] == "true", RequestId: uuid.NewString()}
				if name := strings.TrimSpace(values["name"]); name != "" {
					request.Name = kanbanPtr(name)
				}
				if description := strings.TrimSpace(values["description"]); description != "" {
					request.Description = kanbanPtr(description)
				}
				if workdir := strings.TrimSpace(values["workdir"]); workdir != "" {
					request.Workdir = kanbanPtr(workdir)
				}
				if project := values["project"]; project != "" {
					request.Project = kanbanPtr(project)
				}
				if folders := kanbanLines(values["writable"]); len(folders) > 0 {
					request.Writable = &kanbanv1.Folders{Folders: folders}
				}
				err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.SaveBoard(ctx, request)
					return answer.GetMessage(), err
				})
				if err == nil {
					k.setBoard(slug)
					k.setTab(kanbanTabBoard)
				}
				return err
			}})
	})
}

// editBoard changes what a board is called and is for, its repository, its project, and the folders its workers may also edit.
func (k kanbanKit) editBoard(board *kanbanv1.Board) {
	w := k.w
	writable := strings.Join(board.GetWritable(), "\n")
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Edit %s", cmp.Or(board.GetName(), board.GetSlug())), Action: w.T("Save"), Close: close,
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Name"), Value: board.GetName()},
				{Key: "description", Label: w.T("Purpose"), Kind: kit.FieldLong, Value: board.GetDescription()},
				{Key: "workdir", Label: w.T("Repository"), Value: board.GetWorkdir(), Help: w.T("Where worktree tasks are created on the host.")},
				{Key: "project", Label: w.T("Project"), Kind: kit.FieldChoice, Value: board.GetProject(), Options: k.projects(w.T("No project"), "", "")},
				{Key: "writable", Label: w.T("Folders workers may also edit"), Kind: kit.FieldLong, Value: writable,
					Help: w.T("One absolute folder path on the host per line.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				request := &kanbanv1.SaveBoardRequest{Slug: board.GetSlug(), RequestId: uuid.NewString()}
				changed := false
				for key, field := range map[string]struct {
					was string
					to  **string
				}{"name": {board.GetName(), &request.Name}, "description": {board.GetDescription(), &request.Description},
					"workdir": {board.GetWorkdir(), &request.Workdir}, "project": {board.GetProject(), &request.Project}} {
					if value := strings.TrimSpace(values[key]); value != field.was {
						*field.to, changed = kanbanPtr(value), true
					}
				}
				if folders := kanbanLines(values["writable"]); strings.Join(folders, "\n") != writable {
					request.Writable, changed = &kanbanv1.Folders{Folders: folders}, true
				}
				if !changed {
					return nil
				}
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.SaveBoard(ctx, request)
					return answer.GetMessage(), err
				})
			}})
	})
}

// renameBoard gives a board another name. Its slug stays.
func (k kanbanKit) renameBoard(board *kanbanv1.Board) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", cmp.Or(board.GetName(), board.GetSlug())), Value: board.GetName(),
			About: w.T("The slug %s stays.", board.GetSlug()), Action: w.T("Rename"), Close: close,
			Submit: func(_ context.Context, name string) error {
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.SaveBoard(ctx, &kanbanv1.SaveBoardRequest{Slug: board.GetSlug(), Name: kanbanPtr(strings.TrimSpace(name)),
						RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// removeBoard archives a board, and deletes an archived one for good. Both ask first.
func (k kanbanKit) removeBoard(board *kanbanv1.Board) {
	w := k.w
	name := kit.OneLine(cmp.Or(board.GetName(), board.GetSlug()))
	gone := board.GetArchived()
	props := kit.ConfirmProps{Title: w.T("Archive %s?", name), Action: w.T("Archive"),
		About: w.T("Its tasks stay in it, and you can restore it. Its workers stop taking tasks.")}
	if gone {
		props = kit.ConfirmProps{Title: w.T("Delete %s for good?", name), Action: w.T("Delete"), Danger: true,
			About: w.T("Every task on it is deleted with its comments, attempts, attachments and history.")}
	}
	k.nav.Ask(func(close func()) m.Node {
		props.Close = close
		props.Run = func(context.Context) error {
			return k.send(func(ctx context.Context, service kanbanService) (string, error) {
				answer, err := service.RemoveBoard(ctx, &kanbanv1.RemoveBoardRequest{Slug: board.GetSlug(), Delete: gone, RequestId: uuid.NewString()})
				return answer.GetMessage(), err
			})
		}
		return kit.Confirm(props)
	})
}

// useBoard makes a board the default, which the agent and the /kanban command use when no board is given.
func (k kanbanKit) useBoard(board *kanbanv1.Board) {
	k.do(func(ctx context.Context, service kanbanService) (string, error) {
		answer, err := service.UseBoard(ctx, &kanbanv1.UseBoardRequest{Slug: board.GetSlug()})
		return answer.GetMessage(), err
	})
}

// restoreBoard brings an archived board back.
func (k kanbanKit) restoreBoard(board *kanbanv1.Board) {
	k.do(func(ctx context.Context, service kanbanService) (string, error) {
		answer, err := service.SaveBoard(ctx, &kanbanv1.SaveBoardRequest{Slug: board.GetSlug(), Create: true, RequestId: uuid.NewString()})
		return answer.GetMessage(), err
	})
}

// kanbanTable returns what an archive's count of the table name counts, and the name itself for a table it does not know.
func kanbanTable(w *lang.Language, name string) string {
	switch name {
	case "tasks":
		return w.T("Tasks")
	case "task_links":
		return w.T("Dependencies")
	case "task_comments":
		return w.T("Comments")
	case "task_events":
		return w.T("Events")
	case "task_runs":
		return w.T("Attempts")
	case "task_attachments":
		return w.T("Attachments")
	case "attachment_files":
		return w.T("Attachment files")
	case "log_files":
		return w.T("Log files")
	}
	return name
}

// kanbanTables returns an archive's counts by table as a list, in the order of the table names.
func kanbanTables(w *lang.Language, counts map[string]int32) []string {
	lines := make([]string, 0, len(counts))
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		lines = append(lines, "- "+kanbanTable(w, name)+": "+w.Number(counts[name]))
	}
	return lines
}

// exportBoard writes a board into a portable archive on the host, and from a remote server saves a copy on
// this computer too when the user asks.
func (k kanbanKit) exportBoard(slug string) {
	w := k.w
	fields := []kit.Field{
		{Key: "to", Label: w.T("Host path"), Hint: "/srv/backups",
			Help: w.T("A folder, or the full path to the archive. Leave it out for the boards folder.")},
		{Key: "attachments", Label: w.T("Include attachments"), Kind: kit.FieldToggle, Value: "true"},
		{Key: "logs", Label: w.T("Include worker logs"), Kind: kit.FieldToggle, Value: "false"},
	}
	if !k.here {
		fields = append(fields,
			kit.Field{Key: "copy", Label: w.T("Save a copy on this computer"), Kind: kit.FieldToggle, Value: "true"},
			kit.Field{Key: "copyto", Label: w.T("Where on this computer"), Hint: kit.Tilde(k.folder),
				Help: w.T("A folder, or the full path to the copy. Leave it out for the folder icebath started in.")})
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Export %s", slug), Action: w.As("verb", "Export"), Close: close, Fields: fields,
			About: w.T("The archive has the board's tasks with their history, and another icebath imports it."),
			Submit: func(_ context.Context, values map[string]string) error {
				copied := values["copy"] == "true"
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.ExportBoardResponse, error) {
					return service.ExportBoard(ctx, &kanbanv1.ExportBoardRequest{Slug: slug, To: strings.TrimSpace(values["to"]),
						SkipAttachments: values["attachments"] != "true", Logs: values["logs"] == "true", Content: copied, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				out := []string{w.T("The archive is at `%s`, %s.", answer.GetArchive(), w.Size(float64(answer.GetSize())))}
				if copied {
					path := kanbanSaveAs(strings.TrimSpace(values["copyto"]), k.folder, filepath.Base(answer.GetArchive()))
					if _, err := os.Stat(path); err == nil {
						return errors.New(w.T("%s already exists. Pick another place for the copy.", kit.Tilde(path)))
					}
					if err := fsx.Write(path, answer.GetContent(), 0o644); err != nil {
						return errors.New(w.T("%s could not be written.", kit.Tilde(path)))
					}
					out = append(out, w.T("A copy is at `%s` on this computer.", kit.Tilde(path)))
				}
				out = append(out, strings.Join(kanbanTables(w, answer.GetCounts()), "\n"))
				k.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Exported %s", cmp.Or(answer.GetBoard(), slug)), Prose: strings.Join(out, "\n\n"), Close: close})
				})
				return nil
			}})
	})
}

// kanbanSaveAs returns where a copy named name goes: typed, or name inside typed when typed is a folder, or name inside folder when the
// user typed nothing.
func kanbanSaveAs(typed, folder, name string) string {
	if typed == "" {
		return filepath.Join(folder, name)
	}
	if info, err := os.Stat(typed); err == nil && info.IsDir() {
		return filepath.Join(typed, name)
	}
	return typed
}

// importBoard makes a board from an archive an export wrote: a file on this computer, or one on the host.
func (k kanbanKit) importBoard() {
	w := k.w
	title := w.T("Import a board")
	k.source(title,
		func(_ context.Context, path string) error {
			if k.here {
				k.imported(&kanbanv1.ImportBoardRequest{Path: path})
				return nil
			}
			data, err := kanbanLocal(w, path)
			if err != nil {
				return err
			}
			k.imported(&kanbanv1.ImportBoardRequest{Content: data})
			return nil
		},
		func(_ context.Context, path string) error {
			k.imported(&kanbanv1.ImportBoardRequest{Path: strings.TrimSpace(path)})
			return nil
		})
}

// imported asks what to call the board that an archive makes, imports it, and shows what the import did.
func (k kanbanKit) imported(request *kanbanv1.ImportBoardRequest) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Import a board"), Action: w.As("verb", "Import"), Close: close,
			Fields: []kit.Field{
				{Key: "slug", Label: w.T("Slug"), Help: w.T("Leave it out to keep the archive's slug, which changes when another board has it.")},
				{Key: "use", Label: w.T("Make it the default board"), Kind: kit.FieldToggle, Value: "false"},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				request.Slug, request.Use, request.RequestId = strings.TrimSpace(values["slug"]), values["use"] == "true", uuid.NewString()
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.ImportBoardResponse, error) {
					return service.ImportBoard(ctx, request)
				})
				if err != nil {
					return err
				}
				out := []string{w.T("The board %s came in as %s.", cmp.Or(answer.GetName(), answer.GetBoard()), answer.GetBoard())}
				if answer.GetRenamed() {
					out = append(out, w.T("Another board had the slug %s, so it got another one.", answer.GetRequested()))
				}
				if source := answer.GetSource(); source["board"] != "" {
					out = append(out, w.T("It came from the board %s.", source["board"]))
				}
				if n := answer.GetRestored(); n > 0 {
					out = append(out, w.N(n, "%d attachment file came back.", "%d attachment files came back.", n))
				}
				if n := answer.GetParked(); n > 0 {
					out = append(out, w.N(n, "%d task waits in triage, since its workspace is on another computer.",
						"%d tasks wait in triage, since their workspaces are on another computer.", n))
				}
				for _, warning := range answer.GetWarnings() {
					out = append(out, "- "+kit.OneLine(warning))
				}
				if answer.GetUsed() {
					out = append(out, w.T("It is the default board now."))
				}
				out = append(out, strings.Join(kanbanTables(w, answer.GetCounts()), "\n"), w.T("Folder: `%s`", answer.GetFolder()))
				k.setBoard(answer.GetBoard())
				k.setTab(kanbanTabBoard)
				k.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Imported %s", answer.GetBoard()), Prose: strings.Join(out, "\n\n"), Close: close})
				})
				return nil
			}})
	})
}

// planning changes how the profile plans work on its boards: the planner, the fallback assignee, and what happens automatically.
func (k kanbanKit) planning() {
	w := k.w
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.OrchestrationResponse, error) {
		return service.Orchestration(ctx, &kanbanv1.OrchestrationRequest{})
	}, func(plans *kanbanv1.OrchestrationResponse) {
		profiles := append([]kit.Option{{Value: "", Title: w.T("The profile in use"), About: plans.GetActiveProfile()}}, k.assignees(false)...)
		decompose, promote := plans.GetAutoDecompose(), plans.GetAutoPromote()
		k.nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("How the board plans work"), Action: w.T("Save"), Close: close,
				About: w.T("This applies to every board in the profile. The planner in effect is %s, and the fallback assignee %s.",
					plans.GetResolvedPlanner(), plans.GetResolvedDefaultAssignee()),
				Fields: []kit.Field{
					{Key: "planner", Label: w.T("Planner"), Kind: kit.FieldChoice, Value: plans.GetPlanner(), Options: profiles,
						Help: w.T("The profile that splits tasks in triage and looks after their plans.")},
					{Key: "assignee", Label: w.T("Fallback assignee"), Kind: kit.FieldChoice, Value: plans.GetDefaultAssignee(), Options: profiles,
						Help: w.T("The profile that takes ready tasks without an assignee.")},
					{Key: "decompose", Label: w.T("Split triage automatically"), Kind: kit.FieldToggle, Value: kanbanBool(decompose),
						Help: w.T("The helper model splits and routes the tasks in triage.")},
					{Key: "promote", Label: w.T("Start subtasks at once"), Kind: kit.FieldToggle, Value: kanbanBool(promote),
						Help: w.T("Subtasks move on as soon as they are made.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					request := &kanbanv1.OrchestrationRequest{}
					changed := false
					if values["planner"] != plans.GetPlanner() {
						request.Planner, changed = kanbanPtr(values["planner"]), true
					}
					if values["assignee"] != plans.GetDefaultAssignee() {
						request.DefaultAssignee, changed = kanbanPtr(values["assignee"]), true
					}
					if on := values["decompose"] == "true"; on != decompose {
						request.AutoDecompose, changed = kanbanPtr(on), true
					}
					if on := values["promote"] == "true"; on != promote {
						request.AutoPromote, changed = kanbanPtr(on), true
					}
					if !changed {
						return nil
					}
					if _, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.OrchestrationResponse, error) {
						return service.Orchestration(ctx, request)
					}); err != nil {
						return err
					}
					k.said(w.T("Saved how the board plans work."))
					return nil
				}})
		})
	})
}

// kanbanBool returns on as a toggle field's value.
func kanbanBool(on bool) string {
	if on {
		return "true"
	}
	return "false"
}
