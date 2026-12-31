package tasks

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// workers lists who works on the board this moment, with what each one does.
var workers = component.New(func(c *state.Ctx, d desk) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	busy := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*kanbanv1.Worker, error) {
		got, err := kanbanv1connect.NewKanbanServiceClient(conn).Workers(ctx, &kanbanv1.WorkersRequest{Board: d.slug})
		return got.GetWorkers(), err
	}, d.slug)
	useAgain(c, d.rev, busy.Reload)
	state.UseInterval(c, readEvery, busy.Reload)
	stop := link.Do(c, link.Act[halt]{Name: "Stop the worker", Done: func(halt, link.Outcome) { busy.Reload() },
		Ask: func(h halt) *link.Question {
			return &link.Question{Title: "Stop the worker of “" + h.title + "”?", Yes: "Stop it", Danger: true, Text: "The card goes back to its queue, so another attempt can start."}
		},
		Call: func(ctx context.Context, conn link.Conn, h halt) (link.Outcome, error) {
			done, err := kanbanv1connect.NewKanbanServiceClient(conn).Terminate(ctx, &kanbanv1.TerminateRequest{Board: h.board, Run: h.run, RequestId: request()})
			return warned(done.GetMessage()), err
		}})
	begin := ui.Can("Start ready cards", "g", func() { d.open(sheet{kind: sheetStart}) })
	return ui.Show(busy, func(all []*kanbanv1.Worker) element.Node {
		return ui.Browse(ui.Browser[*kanbanv1.Worker]{Label: "Workers", Items: all, Key: func(w *kanbanv1.Worker) string { return strconv.FormatInt(w.GetRun().GetId(), 10) },
			Row: func(w *kanbanv1.Worker) ui.Row {
				at, word := ui.Working, "works for "+words.Span(time.Since(w.GetRun().GetStarted().AsTime()).Round(time.Second))
				if !w.GetLive() {
					at, word = ui.Attention, "driven by another icebath"
				}
				if w.GetRun().GetLeaseSeconds() > 0 { // Only a card taken by hand has a lease.
					at, word = ui.Plain, "taken by hand"
				}
				return ui.Row{State: at, Name: flat(w.GetTitle()), About: "@" + flat(cmp.Or(w.GetRun().GetProfile(), w.GetAssignee())), Status: word}
			},
			Commands: func(w *kanbanv1.Worker) []ui.Command {
				all := []ui.Command{ui.Can("Open the card", "", func() { d.show(w.GetRun().GetTask(), w.GetTitle()) })}
				if id := w.GetRun().GetSession(); id != "" {
					all = append(all, ui.Can("Open its conversation", "o", func() { nav.Chat(w.GetRun().GetProfile(), id) }))
				}
				return append(all, ui.Do("Stop the worker", "s", stop, halt{d.slug, flat(w.GetTitle()), w.GetRun().GetId()}))
			},
			Detail: func(w *kanbanv1.Worker) element.Node {
				return worker(workerProps{d.slug, w}).Key(strconv.FormatInt(w.GetRun().GetId(), 10))
			},
			Empty: ui.Empty("Nobody works right now", "A worker starts by itself when a card is ready and has an assignee.", begin), Page: []ui.Command{begin}})
	})
})

// halt names an attempt to stop.
type halt struct {
	board, title string
	run          int64
}

type workerProps struct {
	slug string
	w    *kanbanv1.Worker
}

var worker = component.New(func(c *state.Ctx, p workerProps) element.Node {
	l, words, run := state.Use(c, link.Current), link.Words(c), p.w.GetRun().GetId()
	seen := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.InspectResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Inspect(ctx, &kanbanv1.RunRequest{Board: p.slug, Run: run})
	}, p.slug, run)
	tail := link.Load(c, logged(p.slug, p.w.GetRun().GetTask(), 16<<10), p.slug, p.w.GetRun().GetTask())
	state.UseInterval(c, 2*time.Second, func() { seen.Reload(); tail.Reload() })
	ongoing := state.Use(c, l.Ongoing())
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Show(seen, func(at *kanbanv1.InspectResponse) element.Node {
		if !at.GetAlive() {
			return ui.Status(ui.Attention, sentence(words, cmp.Or(at.GetReason(), "This server does not drive the worker")))
		}
		return ui.Status(ui.Working, doing(words, at, ongoing))
	}), ui.Show(tail, func(text string) element.Node {
		if strings.TrimSpace(text) == "" {
			return ui.Quiet("It wrote nothing yet.")
		}
		return section("Its log", component.Text(safe(strings.TrimRight(text, "\n"))))
	}))
})

// warnings lists the cards the server says something is wrong with.
var warnings = component.New(func(c *state.Ctx, d desk) element.Node {
	nav := state.Use(c, shell.Current)
	found := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*kanbanv1.TaskDiagnostics, error) {
		got, err := kanbanv1connect.NewKanbanServiceClient(conn).Diagnostics(ctx, &kanbanv1.DiagnosticsRequest{Board: d.slug})
		return got.GetTasks(), err
	}, d.slug)
	useAgain(c, d.rev, found.Reload)
	state.UseInterval(c, readEvery, found.Reload)
	look := ui.Can("Look again", "r", found.Reload)
	return ui.Show(found, func(all []*kanbanv1.TaskDiagnostics) element.Node {
		return ui.Browse(ui.Browser[*kanbanv1.TaskDiagnostics]{Label: "Warnings", Items: all, Key: (*kanbanv1.TaskDiagnostics).GetTask,
			Row: func(t *kanbanv1.TaskDiagnostics) ui.Row {
				row := ui.Row{State: ui.Attention, Name: flat(t.GetTitle()), About: d.label(t.GetStatus())}
				if all := t.GetWarnings(); len(all) > 0 {
					if row.Status = flat(all[0].GetTitle()); all[0].GetSeverity() != "warning" {
						row.State = ui.Failed
					}
				}
				return row
			},
			Commands: func(t *kanbanv1.TaskDiagnostics) []ui.Command {
				return []ui.Command{ui.Can("Open the card", "", func() { d.show(t.GetTask(), t.GetTitle()) })}
			},
			Detail: func(t *kanbanv1.TaskDiagnostics) element.Node {
				held := &kanbanv1.TaskResponse{Task: &kanbanv1.Row{Id: t.GetTask(), Title: t.GetTitle(), Status: t.GetStatus(), Assignee: t.GetAssignee()}}
				parts := make([]element.Node, len(t.GetWarnings()))
				for i, w := range t.GetWarnings() {
					var helps []ui.Command
					for _, a := range w.GetActions() {
						if run := d.remedy(nav, held, a); run != nil {
							helps = append(helps, ui.Can(a.GetLabel(), "", run))
						}
					}
					parts[i] = component.Col(component.Props{FlexShrink: style.Off}, component.Text(flat(w.GetTitle()), ui.Prose), ui.Quiet(safe(w.GetDetail()), ui.Prose), ui.Buttons(false, helps...))
				}
				return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
			},
			Empty: ui.Empty("Nothing is wrong", "The server watches for cards that fail again and again, wait too long or lost their worker.", look), Page: []ui.Command{look}})
	})
})

type boardsProps struct {
	d    desk
	pick func(slug string)
}

// boardForm is what a board is called and what it is for.
type boardForm struct{ name, about string }

// boards lists every board, archived ones as well.
var boards = component.New(func(c *state.Ctx, p boardsProps) element.Node {
	here, words := state.Use(c, ui.Here), link.Words(c)
	all := useBoards(c, true)
	naming, name := state.UseState[*kanbanv1.Board](c, nil) // The board that is changed, one without a slug for a new one.
	use := link.Do(c, link.Act[string]{Name: "Use the board", Call: func(ctx context.Context, conn link.Conn, slug string) (link.Outcome, error) {
		done, err := kanbanv1connect.NewKanbanServiceClient(conn).UseBoard(ctx, &kanbanv1.UseBoardRequest{Slug: slug})
		return warned(done.GetMessage()), err
	}})
	restore := link.Do(c, link.Act[string]{Name: "Restore the board", Call: func(ctx context.Context, conn link.Conn, slug string) (link.Outcome, error) {
		done, err := kanbanv1connect.NewKanbanServiceClient(conn).SaveBoard(ctx, &kanbanv1.SaveBoardRequest{Slug: slug, Create: true, RequestId: request()})
		return warned(done.GetMessage()), err
	}})
	remove := link.Do(c, link.Act[boardAct]{Name: "Remove the board",
		Ask: func(b boardAct) *link.Question {
			if b.gone {
				return &link.Question{Title: "Delete the board " + b.name + " for good?", Yes: "Delete", Danger: true, Text: "Every card on it goes too, with its comments and its files. It cannot be brought back."}
			}
			return &link.Question{Title: "Archive the board " + b.name + "?", Yes: "Archive", Text: "No worker starts on it any more. It can be restored with everything on it."}
		},
		Call: func(ctx context.Context, conn link.Conn, b boardAct) (link.Outcome, error) {
			done, err := kanbanv1connect.NewKanbanServiceClient(conn).RemoveBoard(ctx, &kanbanv1.RemoveBoardRequest{Slug: b.slug, Delete: b.gone, RequestId: request()})
			return warned(done.GetMessage()), err
		}})
	add := ui.Can("New board", "n", func() { name(&kanbanv1.Board{}) })
	var form element.Node
	if naming != nil {
		form = nameBoard(namingProps{naming, func() { name(nil) }})
	}
	return element.Fragment(ui.Show(all, func(all *kanbanv1.BoardsResponse) element.Node {
		list := ui.Browse(ui.Browser[*kanbanv1.Board]{Label: "Boards", Items: all.GetBoards(), Key: (*kanbanv1.Board).GetSlug,
			Row: func(b *kanbanv1.Board) ui.Row {
				row := ui.Row{Name: flat(cmp.Or(b.GetName(), b.GetSlug())), About: flat(b.GetDescription()), Status: counted(words, int(b.GetTotal()), "card", "cards")}
				switch {
				case b.GetArchived():
					row.State, row.Status = ui.Off, "archived"
				case b.GetCurrent():
					row.State, row.Status = ui.Good, row.Status+", in use"
				}
				return row
			},
			Page: []ui.Command{add},
			Commands: func(b *kanbanv1.Board) []ui.Command {
				title := flat(cmp.Or(b.GetName(), b.GetSlug()))
				if b.GetArchived() {
					return []ui.Command{ui.Do("Restore", "", restore, b.GetSlug()), ui.Do("Delete for good", "delete", remove, boardAct{b.GetSlug(), title, true})}
				}
				all := []ui.Command{ui.Can("Show it", "", func() { p.pick(b.GetSlug()) })}
				if !b.GetCurrent() {
					all = append(all, ui.Do("Use it by default", "u", use, b.GetSlug()))
				}
				return append(all, ui.Can("Rename", "e", func() { name(b) }), ui.Do("Archive", "delete", remove, boardAct{b.GetSlug(), title, false}))
			},
			Detail: func(b *kanbanv1.Board) element.Node { return boardFacts(b).Key(b.GetSlug()) },
			Empty:  ui.Empty("No boards", "A board holds the cards of one piece of work.", add)})
		return footed(here, list, add)
	}), form)
})

// boardAct names a board to put away.
type boardAct struct {
	slug, name string
	gone       bool // It is deleted rather than archived.
}

var boardFacts = component.New(func(c *state.Ctx, b *kanbanv1.Board) element.Node {
	words := link.Words(c)
	shown := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.ShowBoardResponse, error) {
		if b.GetArchived() {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).ShowBoard(ctx, &kanbanv1.ShowBoardRequest{Slug: b.GetSlug()})
	}, b.GetSlug(), b.GetArchived(), b.GetTotal())
	return ui.Show(shown, func(got *kanbanv1.ShowBoardResponse) element.Node {
		facts := []ui.Fact{{Label: "In commands", Value: b.GetSlug()}}
		add := func(label, value string) {
			if value != "" {
				facts = append(facts, ui.Fact{Label: label, Value: value})
			}
		}
		add("For", safe(b.GetDescription()))
		add("Project", flat(b.GetProjectName()))
		add("Worktrees come from", flat(b.GetWorkdir()))
		for i, folder := range b.GetWritable() {
			add(map[bool]string{true: "Workers may change", false: " "}[i == 0], flat(folder))
		}
		if n := got.GetCounts()[statusArchived]; n > 0 {
			add("In its archive", counted(words, int(n), "card", "cards"))
		}
		add("Kept in", flat(cmp.Or(got.GetBoard().GetFile(), b.GetFile())))
		add("Made", ago(words, b.GetCreated()))
		return ui.Sheet(facts...)
	})
})

type namingProps struct {
	of   *kanbanv1.Board
	shut func()
}

// nameBoard makes a board, or changes what one is called.
var nameBoard = component.New(func(c *state.Ctx, p namingProps) element.Node {
	fresh := p.of.GetSlug() == ""
	save := link.Do(c, link.Act[boardForm]{Name: "Save the board", Call: func(ctx context.Context, conn link.Conn, f boardForm) (link.Outcome, error) {
		name, about, slug := strings.TrimSpace(f.name), strings.TrimSpace(f.about), p.of.GetSlug()
		if fresh {
			slug = cmp.Or(slugged(name), "board-"+strings.ToLower(request()[:6]))
		}
		_, err := kanbanv1connect.NewKanbanServiceClient(conn).SaveBoard(ctx, &kanbanv1.SaveBoardRequest{Slug: slug, Create: fresh, Name: &name, Description: &about, RequestId: request()})
		if err == nil {
			p.shut()
		}
		return link.Outcome{}, err
	}})
	title, yes := "Rename "+p.of.GetName(), "Save"
	if fresh {
		title, yes = "New board", "Make it"
	}
	return dialog(dialogProps[boardForm]{title: title, yes: yes, start: boardForm{p.of.GetName(), p.of.GetDescription()}, shut: p.shut, submit: save.Submit, fields: func(f state.Binding[boardForm]) element.Node {
		return component.Col(component.Props{Gap: 1}, entry{label: "Name", first: true, needed: true}.draw(f.Field(func(f *boardForm) *string { return &f.name })),
			entry{label: "What it is for"}.draw(f.Field(func(f *boardForm) *string { return &f.about })))
	}})
})

// slugged turns a name into the short form commands use.
func slugged(name string) string {
	return strings.Trim(strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }), "-"), "-")
}
