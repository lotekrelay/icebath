package tasks

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// useBoards is a hook that follows the boards.
func useBoards(c *state.Ctx, archived bool) link.Data[*kanbanv1.BoardsResponse] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*kanbanv1.BoardsResponse), opts icebath.FollowOptions) error {
		return w.FollowBoards(ctx, &kanbanv1.BoardsRequest{Archived: archived}, emit, opts).Wait()
	}, archived)
}

// blocked counts the cards that wait on a person, for the page's row of the rail.
func blocked(c *state.Ctx) shell.Count {
	all, _ := useBoards(c, false).Value()
	n := 0
	for _, b := range all.GetBoards() {
		n += int(b.GetCounts()[statusBlocked])
	}
	return shell.Count{N: n, Urgent: n > 0}
}

// The statuses the client treats in a way of its own. Every other one shows as the server names it.
const (
	statusTriage    = "triage"
	statusTodo      = "todo"
	statusScheduled = "scheduled"
	statusReady     = "ready"
	statusRunning   = "running"
	statusBlocked   = "blocked"
	statusDone      = "done"
	statusArchived  = "archived"
	needsInput      = "needs_input"
)

// desk is a board on screen: what is on it, and what a person can do to its cards.
type desk struct {
	slug     string // The board that was asked for, empty for the one in use.
	archived bool   // The archived cards show too.
	tasks    link.Data[*kanbanv1.TasksResponse]
	rev      int                    // Grows with every event of the board.
	open     func(sheet)            // Opens a form over the page.
	shut     func()                 // Shuts the one that is open.
	show     func(id, title string) // Opens a card.
	follow   func(id string)        // Puts the person on a card once the board has it.
	acts     acts
}

// label is what the server calls a column.
func (d desk) label(status string) string {
	now, _ := d.tasks.Value()
	for _, column := range now.GetColumns() {
		if column.GetKey() == status {
			return column.GetLabel()
		}
	}
	return map[string]string{statusArchived: "Archived"}[status]
}

// assignees are the profiles that can take a card.
func (d desk) assignees() []string {
	now, _ := d.tasks.Value()
	return now.GetAssignees()
}

// useRev is a hook that counts the events of a board, those of one card when task is set. Events that come together count once in a while,
// so a busy board is read a few times a second at most.
func useRev(c *state.Ctx, slug, task string) (link.Data[int], int) {
	events := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		n := 0
		more := func() { n++; emit(n) }
		return w.FollowBoardEvents(ctx, &kanbanv1.WatchEventsRequest{Board: slug, Task: task}, func(*kanbanv1.Event) { more() }, more, opts).Wait()
	}, slug, task)
	n, _ := events.Value()
	return events, state.UseThrottle(c, n, 300*time.Millisecond)
}

// useAgain is a hook that runs again when now is another value than before, and not as the page shows.
func useAgain(c *state.Ctx, now any, again func()) {
	was := state.UseRef(c, now)
	state.UseEffect(c, func() state.Cleanup {
		if was.Current != now {
			was.Current = now
			again()
		}
		return nil
	}, state.On(now))
}

// useTasks is a hook that keeps the cards of a board as they are. The board's events say what changed, and the rest, such as why ready cards
// wait, is read every few seconds.
func useTasks(c *state.Ctx, slug string, archived bool) (link.Data[*kanbanv1.TasksResponse], int) {
	tasks := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.TasksResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Tasks(ctx, &kanbanv1.TasksRequest{Board: slug, Archived: archived})
	}, slug, archived)
	_, rev := useRev(c, slug, "")
	useAgain(c, rev, tasks.Reload)
	state.UseInterval(c, readEvery, tasks.Reload)
	return tasks, rev
}

// taking is a move of a card with what the person filled in.
type taking struct {
	board, id, verb, reason, kind, reviewer, result, metadata string
	until                                                     time.Time
	dry                                                       bool   // Only asks whether the card can take it.
	form                                                      bool   // A form sent it, which shows a refusal and nothing else.
	stops                                                     string // The title of a card whose worker the move stops, empty when it stops none.
}

// card names a card for an action, with what the question about it says.
type card struct {
	board, id, title string
	live, archived   bool
}

func cardOf(slug string, t *kanbanv1.Row) card {
	return card{board: slug, id: t.GetId(), title: flat(t.GetTitle()), live: t.GetLive(), archived: t.GetStatus() == statusArchived}
}

// giving is a card with who gets it.
type giving struct {
	card
	to   string
	form bool // A form sent it.
}

// planning is a card the planner writes up, or splits into cards of their own.
type planning struct {
	card
	split bool
}

// tie is a dependency: child waits for parent.
type tie struct{ board, parent, child string }

// paper is a file of a card, with where it goes on this computer.
type paper struct {
	board, name, to string
	id              int64
}

// notifying is a chat app that hears of a card, or no longer does.
type notifying struct {
	board, id, app string
	off            bool
}

// passing is a pass over the ready cards of a board, or only what one would do.
type passing struct {
	board string
	dry   bool
}

// acts are the changes the page makes to cards. They belong to the page, so one goes on while the person looks at another card.
type acts struct {
	move   link.Doing[taking, struct{}]
	assign link.Doing[giving, struct{}]
	remove link.Doing[card, struct{}]
	stop   link.Doing[card, struct{}]
	plan   link.Doing[planning, struct{}]
	untie  link.Doing[tie, struct{}]
	tear   link.Doing[paper, struct{}]
	save   link.Doing[paper, struct{}]
	tell   link.Doing[notifying, struct{}]
	pass   link.Doing[passing, struct{}]
	stand  link.Doing[string, struct{}]
}

// useActs is a hook that returns the changes of the page. changed runs after each one that worked.
func useActs(c *state.Ctx, changed func()) acts {
	words, l := link.Words(c), state.Use(c, link.Current)
	return acts{
		move: link.Do(c, link.Act[taking]{Name: "Move the card", Done: func(t taking, out link.Outcome) { changed(); say(l, "Move the card", t.form, out) },
			Ask: func(t taking) *link.Question {
				if t.stops == "" || t.dry {
					return nil
				}
				return &link.Question{Title: "Stop the worker of “" + t.stops + "”?", Yes: "Stop it and move", Danger: true, Text: "A worker is on this card. This move stops it."}
			},
			Call: func(ctx context.Context, conn link.Conn, t taking) (link.Outcome, error) {
				request := &kanbanv1.MoveRequest{Board: t.board, Id: t.id, Verb: t.verb, Reason: t.reason, Kind: t.kind, Reviewer: t.reviewer, Result: t.result,
					Metadata: t.metadata, DryRun: t.dry, RequestId: request()}
				if !t.until.IsZero() {
					request.Until = timestamppb.New(t.until)
				}
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Move(ctx, request)
				if t.dry {
					return warned(cmp.Or(done.GetMessage(), "The card can take this move.")), err
				}
				return quiet(done.GetMessage()), err
			}}),
		assign: link.Do(c, link.Act[giving]{Name: "Assign the card", Done: func(g giving, out link.Outcome) { changed(); say(l, "Assign the card", g.form, out) },
			Ask: func(g giving) *link.Question {
				if !g.live {
					return nil
				}
				return &link.Question{Title: "Take “" + g.title + "” from its worker?", Yes: "Stop it and assign", Danger: true,
					Text: "A worker is on this card. It is stopped before the card goes to " + cmp.Or(g.to, "nobody") + "."}
			},
			Call: func(ctx context.Context, conn link.Conn, g giving) (link.Outcome, error) {
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Assign(ctx, &kanbanv1.AssignRequest{Board: g.board, Id: g.id, Assignee: g.to, Reclaim: g.live, RequestId: request()})
				return quiet(done.GetMessage()), err
			}}),
		remove: link.Do(c, link.Act[card]{Name: "Take the card off the board", Done: func(card, link.Outcome) { changed() },
			Ask: func(t card) *link.Question {
				switch {
				case t.archived:
					return &link.Question{Title: "Delete “" + t.title + "” for good?", Yes: "Delete", Danger: true, Text: "It goes with its comments, its attempts and its files, and cannot be brought back."}
				case t.live:
					return &link.Question{Title: "Archive “" + t.title + "”?", Yes: "Stop it and archive", Danger: true, Text: "A worker is on this card and is stopped. The card can be reopened from the archive."}
				}
				return &link.Question{Title: "Archive “" + t.title + "”?", Yes: "Archive", Text: "It leaves the board. It can be reopened from the archive."}
			},
			Call: func(ctx context.Context, conn link.Conn, t card) (link.Outcome, error) {
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Remove(ctx, &kanbanv1.RemoveRequest{Board: t.board, Id: t.id, Delete: t.archived, RequestId: request()})
				return warned(done.GetMessage()), err
			}}),
		stop: link.Do(c, link.Act[card]{Name: "Stop the worker", Done: func(card, link.Outcome) { changed() },
			Ask: func(t card) *link.Question {
				return &link.Question{Title: "Stop the worker of “" + t.title + "”?", Yes: "Stop it", Danger: true, Text: "The card goes back to its queue, so another attempt can start."}
			},
			Call: func(ctx context.Context, conn link.Conn, t card) (link.Outcome, error) {
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Reclaim(ctx, &kanbanv1.ReclaimRequest{Board: t.board, Id: t.id, RequestId: request()})
				return warned(done.GetMessage()), err
			}}),
		plan: link.Do(c, link.Act[planning]{Name: "Plan the card", Done: func(planning, link.Outcome) { changed() },
			Call: func(ctx context.Context, conn link.Conn, p planning) (link.Outcome, error) {
				service, ask := kanbanv1connect.NewKanbanServiceClient(conn), &kanbanv1.PlanRequest{Board: p.board, Id: p.id, RequestId: request()}
				var done *kanbanv1.PlanResponse
				var err error
				if p.split {
					done, err = service.Decompose(ctx, ask)
				} else {
					done, err = service.Specify(ctx, ask)
				}
				for _, o := range done.GetOutcomes() {
					if !o.GetOk() {
						return link.Judge(false, cmp.Or(sentence(words, o.GetReason()), done.GetMessage()), ""), err
					}
				}
				return warned(done.GetMessage()), err
			}}),
		untie: link.Do(c, link.Act[tie]{Name: "Stop waiting for the card", Done: func(tie, link.Outcome) { changed() },
			Call: func(ctx context.Context, conn link.Conn, t tie) (link.Outcome, error) {
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Unlink(ctx, &kanbanv1.LinkRequest{Board: t.board, Parent: t.parent, Child: t.child, RequestId: request()})
				return warned(done.GetMessage()), err
			}}),
		tear: link.Do(c, link.Act[paper]{Name: "Remove the file", Done: func(paper, link.Outcome) { changed() },
			Ask: func(p paper) *link.Question {
				return &link.Question{Title: "Remove " + p.name + "?", Yes: "Remove", Danger: true, Text: "The copy the board keeps is deleted. Workers no longer get it."}
			},
			Call: func(ctx context.Context, conn link.Conn, p paper) (link.Outcome, error) {
				_, err := kanbanv1connect.NewKanbanServiceClient(conn).Detach(ctx, &kanbanv1.DetachRequest{Board: p.board, Attachment: p.id, RequestId: request()})
				return link.Outcome{}, err
			}}),
		save: link.Do(c, link.Act[paper]{Name: "Save the file", Done: func(_ paper, out link.Outcome) { say(l, "Save the file", true, out) }, Call: func(ctx context.Context, conn link.Conn, p paper) (link.Outcome, error) {
			got, err := kanbanv1connect.NewKanbanServiceClient(conn).Download(ctx, &kanbanv1.DownloadRequest{Board: p.board, Attachment: p.id})
			if err != nil {
				return link.Outcome{}, err
			}
			if err := keep(p.to, got.GetContent()); err != nil {
				return link.Outcome{}, err
			}
			return link.Outcome{Said: "Saved " + p.name + ".", Detail: safe(p.to)}, nil
		}}),
		tell: link.Do(c, link.Act[notifying]{Name: "Tell a chat app", Done: func(notifying, link.Outcome) { changed() },
			Call: func(ctx context.Context, conn link.Conn, n notifying) (link.Outcome, error) {
				service, ask := kanbanv1connect.NewKanbanServiceClient(conn), &kanbanv1.HomeSubscribeRequest{Board: n.board, Id: n.id, App: n.app, RequestId: request()}
				if n.off {
					done, err := service.HomeUnsubscribe(ctx, ask)
					return warned(done.GetMessage()), err
				}
				done, err := service.HomeSubscribe(ctx, ask)
				return warned(done.GetMessage()), err
			}}),
		pass: link.Do(c, link.Act[passing]{Name: "Start ready cards", Done: func(passing, link.Outcome) { changed() },
			Call: func(ctx context.Context, conn link.Conn, p passing) (link.Outcome, error) {
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Dispatch(ctx, &kanbanv1.DispatchRequest{Board: p.board, DryRun: p.dry, RequestId: request()})
				return passed(done), err
			}}),
		stand: link.Do(c, link.Act[string]{Name: "Choose who takes unassigned cards", Done: func(string, link.Outcome) { changed() },
			Call: func(ctx context.Context, conn link.Conn, profile string) (link.Outcome, error) {
				done, err := kanbanv1connect.NewKanbanServiceClient(conn).Orchestration(ctx, &kanbanv1.OrchestrationRequest{DefaultAssignee: &profile})
				return link.Did("Cards without an assignee go to " + done.GetResolvedDefaultAssignee() + "."), err
			}}),
	}
}

// passed is how a pass over the ready cards went: what the server says of it, and each card it held back.
func passed(done *kanbanv1.DispatchResponse) link.Outcome {
	out := link.Outcome{Said: strings.TrimSpace(done.GetMessage())}
	var held []string
	for _, id := range done.GetUnassigned() {
		held = append(held, id+" has no assignee.")
	}
	for _, id := range done.GetNonspawnable() {
		held = append(held, id+" is assigned to a profile that cannot run workers.")
	}
	for _, t := range done.GetCapped() {
		held = append(held, fmt.Sprintf("%s waits because %s runs %d already.", t.GetTask(), t.GetAssignee(), t.GetRunning()))
	}
	for _, t := range done.GetGuarded() {
		held = append(held, t.GetTask()+" is held back: "+strings.ReplaceAll(t.GetReason(), "_", " ")+".")
	}
	if done.GetWaited() {
		held = append(held, "Another icebath starts the cards of this board right now.")
	}
	held = append(held, some(done.GetStuck())...)
	held = slices.DeleteFunc(held, func(line string) bool { return strings.Contains(out.Said, strings.TrimSuffix(line, ".")) })
	if len(held) > 0 {
		out.Tone, out.Detail = link.Warned, strings.Join(held, "\n")
	}
	return out
}

// keep writes a file on this computer and never replaces one.
func keep(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return fmt.Errorf("%s exists already. Choose another name.", safe(path))
	}
	if err != nil {
		return fmt.Errorf("The file could not be written: %w", err)
	}
	if _, err = f.Write(content); err != nil {
		_ = f.Close()
		return fmt.Errorf("The file could not be written: %w", err)
	}
	return f.Close()
}

// home resolves a path the person typed on this computer.
func home(path string) string {
	path = strings.TrimSpace(path)
	if rest, found := strings.CutPrefix(path, "~"); found && (rest == "" || os.IsPathSeparator(rest[0])) {
		if dir, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(dir, rest)
		}
	}
	if whole, err := filepath.Abs(path); err == nil {
		return whole
	}
	return path
}

// sheet is a form or a list that is open over the board.
type sheet struct {
	kind  string
	task  *kanbanv1.TaskResponse // The card it is about. The board opens one with the row alone.
	moves []*kanbanv1.Move       // The moves to choose from.
	paper *kanbanv1.Attachment
}

// The sheets of the board.
const (
	sheetNew       = "new"
	sheetMove      = "move"
	sheetAssign    = "assign"
	sheetEdit      = "edit"
	sheetMore      = "more"
	sheetLink      = "link"
	sheetAttach    = "attach"
	sheetSave      = "save"
	sheetModel     = "model"
	sheetWorkspace = "workspace"
	sheetContext   = "context"
	sheetLog       = "log"
	sheetTell      = "tell"
	sheetStart     = "start"
)

// of wraps a card of the board, whose row is all the board knows of it.
func of(t *kanbanv1.Row) *kanbanv1.TaskResponse {
	return &kanbanv1.TaskResponse{Task: t, Moves: t.GetMoves()}
}

// take moves a card with one of several moves. One that asks for nothing happens at once, and any other opens a form.
func (d desk) take(t *kanbanv1.TaskResponse, moves []*kanbanv1.Move) {
	if len(moves) == 1 {
		if m := moves[0]; m.GetTo() == statusArchived {
			d.acts.remove.Run(cardOf(d.slug, t.GetTask()))
			return
		} else if !asks(m) {
			d.follow(t.GetTask().GetId())
			d.acts.move.Run(taking{board: d.slug, id: t.GetTask().GetId(), verb: m.GetVerb()})
			return
		}
	}
	d.open(sheet{kind: sheetMove, task: t, moves: moves})
}

// asks reports whether a move asks the person for something, or stops a worker, before it happens.
func asks(m *kanbanv1.Move) bool {
	return m.GetAsks() || m.GetUntil() || len(m.GetKinds()) > 0 || m.GetReviewer() || m.GetResult() || m.GetMetadata() || m.GetDryRun() || m.GetStops()
}

// commands are what can be done with a card, on the board and in the card alike. The first one is for the card itself to add to.
func (d desk) commands(t *kanbanv1.TaskResponse) []ui.Command {
	row := t.GetTask()
	all := []ui.Command{
		ui.Can("Move", "m", func() { d.open(sheet{kind: sheetMove, task: t, moves: t.GetMoves()}) }),
		ui.Can("Assign", "a", func() { d.open(sheet{kind: sheetAssign, task: t}) }),
	}
	if row.GetLive() {
		all = append(all, ui.Can("Stop the worker", "s", func() { d.acts.stop.Run(cardOf(d.slug, row)) }))
	}
	return all
}

// sheets draws the sheet that is open.
func (d desk) sheets(at sheet) element.Node {
	p := sheetProps{d, at, d.shut}
	switch at.kind {
	case sheetNew:
		return newCard(p)
	case sheetMove:
		if len(at.moves) != 1 {
			return moves(p)
		}
		return moveCard(p)
	case sheetAssign:
		return assignCard(p)
	case sheetEdit:
		return editCard(p)
	case sheetMore:
		return moreOf(p)
	case sheetLink:
		return linkCard(p)
	case sheetAttach:
		return attachFile(p)
	case sheetSave:
		return saveFile(p)
	case sheetModel:
		return modelOf(p)
	case sheetWorkspace:
		return workspaceOf(p)
	case sheetContext:
		return contextOf(p)
	case sheetLog:
		return logOf(p)
	case sheetTell:
		return tellApps(p)
	case sheetStart:
		return startCards(p)
	}
	return nil
}

type sheetProps struct {
	d    desk
	at   sheet
	shut func()
}

func (p sheetProps) row() *kanbanv1.Row { return p.at.task.GetTask() }
