package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
)

// start opens the dialog the argument the view opened with asks for.
func (k kanbanKit) start(in kanbanIntent) {
	switch in.verb {
	case "create":
		draft := &kanbanv1.SaveRequest{}
		if in.title != "" {
			draft.Title = kanbanPtr(in.title)
		}
		k.create(draft)
	case "new-board":
		k.newBoard(in.title)
	case "import":
		k.importBoard()
	case "export":
		k.exportBoard(k.board)
	case "check":
		k.check(k.board)
	case "planning":
		k.planning()
	case "swarm":
		k.swarm()
	case "bulk":
		k.bulk()
	case "dispatch":
		k.dispatch()
	case "gc":
		k.clean()
	case "repair":
		k.repair()
	case "workflow":
		k.flow()
	case "specify-all":
		k.plan("specify")
	case "decompose-all":
		k.plan("decompose")
	default:
		if in.task != "" && in.verb != "" {
			k.withRow(in.task, func(row *kanbanv1.Row) { k.verb(row, in.verb) })
		}
	}
}

// verb opens the dialog for a /kanban verb that takes a task.
func (k kanbanKit) verb(row *kanbanv1.Row, verb string) {
	switch verb {
	case "runs":
		k.attempts(row)
	case "log":
		k.log(row.GetId(), row.GetTitle())
	case "context":
		k.context(row)
	case "attach":
		k.attach(row, nil)
	case "comment":
		k.comment(row)
	case "assign":
		k.assign(row)
	case "model":
		k.model(row)
	case "workspace":
		k.workspace(row, "")
	case "stop":
		k.reclaim(row)
	case "claim":
		k.claim(row)
	case "edit":
		k.withTask(row.GetId(), k.edit)
	case "estimate":
		k.estimate(row)
	case "follow":
		k.follow(row, nil)
	case "post":
		k.post(row, nil)
	case "remove":
		k.remove(row)
	case "split":
		k.split(row)
	default:
		name, found := strings.CutPrefix(verb, "move:")
		if !found {
			return
		}
		moves := k.moves(row)
		at := slices.IndexFunc(moves, func(move *kanbanv1.Move) bool { return move.GetVerb() == name })
		if at < 0 {
			k.warn(k.w.T("%[1]s cannot take the move %[2]s right now.", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId())), k.moveTitle(name)))
			return
		}
		k.move(row, moves[at])
	}
}

// pickBoard lets the user pick the board the view shows among the profile's boards.
func (k kanbanKit) pickBoard() {
	w := k.w
	var options []kit.Option
	for _, board := range k.boards.GetBoards() {
		if board.GetArchived() {
			continue
		}
		badge := ""
		if board.GetCurrent() {
			badge = w.T("default")
		}
		options = append(options, kit.Option{Value: board.GetSlug(), Title: kit.OneLine(cmp.Or(board.GetName(), board.GetSlug())),
			About: cmp.Or(kit.OneLine(board.GetDescription()), k.summary(board.GetCounts())), Badge: badge})
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Show a board"), Options: options, Current: k.board, Close: close,
			Submit: func(_ context.Context, slug string) error {
				k.setBoard(slug)
				return nil
			}})
	})
}

// extras returns what the board service does beyond the board's own keys, as quiet actions that the list of everything the view does
// shows.
func (k kanbanKit) extras() []kit.Action {
	w := k.w
	return []kit.Action{
		{Title: w.T("write up every task in triage"), Quiet: true, Run: func() { k.plan("specify") }},
		{Title: w.T("split every task in triage"), Quiet: true, Run: func() { k.plan("decompose") }},
		{Title: w.T("estimate an idea"), Quiet: true, Run: k.idea},
		{Title: w.T("how the board plans work"), Quiet: true, Run: k.planning},
		{Title: w.T("columns and moves"), Quiet: true, Run: k.flow},
		{Title: w.T("run /kanban words"), Quiet: true, Run: k.command},
		{Title: w.T("export this board"), Quiet: true, Run: func() { k.exportBoard(k.board) }},
		{Title: w.T("import a board"), Quiet: true, Run: k.importBoard},
		{Title: w.T("clean up"), Quiet: true, Run: k.clean},
		{Title: w.T("check and repair the database"), Quiet: true, Run: k.repair},
		{Title: w.T("settings for starting tasks"), Quiet: true, Run: func() { k.nav.Setting("kanban_dispatch") }},
		{Title: w.T("health warning settings"), Quiet: true, Run: func() { k.nav.Setting("kanban_health") }},
	}
}

// command asks for the words after /kanban, runs them on the board, and shows what they answered.
func (k kanbanKit) command() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Run /kanban words"), About: w.T("The words after /kanban, run on this board."),
			Hint: "stats", Action: w.As("verb", "Run"), Close: close,
			Submit: func(_ context.Context, words string) error {
				if strings.TrimSpace(words) == "" {
					return errors.New(w.T("Type the words to run, such as stats."))
				}
				k.words(words)
				return nil
			}})
	})
}

// plan has the helper model write up, or split when work is "decompose", every task in triage, and tells what it did.
func (k kanbanKit) plan(work string) {
	w := k.w
	title, about := w.T("Write up every task in triage"), w.T("The helper model writes up each task in triage and moves it to %s.", k.label("todo"))
	if work == "decompose" {
		title, about = w.T("Split every task in triage"), w.T("The helper model splits each task in triage into subtasks for profiles.")
	}
	fields := []kit.Field{
		{Key: "tenant", Label: w.T("Tenant"), Help: w.T("Only this tenant's tasks. Leave it out for every task.")},
		{Key: "author", Label: w.T("Recorded as"), Hint: k.profile},
		{Key: "background", Label: w.T("Go on in the background"), Kind: kit.FieldToggle, Value: "false",
			Help: w.T("The outcomes reach this session, or the profile's notes, once they are ready.")},
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, About: about, Action: w.T("Start"), Fields: fields, Close: close,
			Submit: func(_ context.Context, values map[string]string) error {
				request := &kanbanv1.PlanRequest{Board: k.board, All: true, Tenant: strings.TrimSpace(values["tenant"]),
					Author: strings.TrimSpace(values["author"]), Background: values["background"] == "true", Session: k.session,
					RequestId: uuid.NewString()}
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.PlanResponse, error) {
					if work == "decompose" {
						return service.Decompose(ctx, request)
					}
					return service.Specify(ctx, request)
				})
				if err != nil {
					return err
				}
				k.planned(work, answer)
				return nil
			}})
	})
}

// planned shows what writing up or splitting the tasks in triage did to each of them.
func (k kanbanKit) planned(work string, answer *kanbanv1.PlanResponse) {
	w := k.w
	var lines []string
	failed := false
	for _, outcome := range answer.GetOutcomes() {
		title := k.title(outcome.GetTask())
		switch {
		case !outcome.GetOk():
			failed = true
			lines = append(lines, "- "+w.T("%s: %s", title, cmp.Or(outcome.GetReason(), w.T("unchanged"))))
		case len(outcome.GetChildren()) > 0:
			lines = append(lines, "- "+w.N(len(outcome.GetChildren()), "%s: split into %d subtask", "%s: split into %d subtasks", title,
				len(outcome.GetChildren())))
		case outcome.GetTitle() != "":
			lines = append(lines, "- "+w.T("%s: written up as %s", title, kit.OneLine(outcome.GetTitle())))
		default:
			lines = append(lines, "- "+w.T("%s: written up", title))
		}
	}
	for _, id := range answer.GetParked() {
		lines = append(lines, "- "+w.T("%s: left alone, its workspace is on another computer", k.title(id)))
	}
	for _, id := range answer.GetPending() {
		lines = append(lines, "- "+w.T("%s: in the works", k.title(id)))
	}
	if len(lines) == 0 {
		k.said(cmp.Or(answer.GetMessage(), w.T("No task in triage needed it.")))
		return
	}
	title := w.T("Tasks written up")
	if work == "decompose" {
		title = w.T("Tasks split")
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Show(kit.ShowProps{Title: title, Prose: strings.Join(lines, "\n"), Failed: failed, Close: close})
	})
}

// idea asks the helper model how big a task would be from its title and details, before it exists.
func (k kanbanKit) idea() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Estimate an idea"), Action: w.T("Estimate"), Close: close,
			About: w.T("The helper model guesses the tokens a whole run takes and how big the task is."),
			Fields: []kit.Field{
				{Key: "title", Label: w.T("Title"), Needed: true},
				{Key: "body", Label: w.T("Details"), Kind: kit.FieldLong},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.EstimateResponse, error) {
					return service.Estimate(ctx, &kanbanv1.EstimateRequest{Board: k.board, Title: strings.TrimSpace(values["title"]),
						Body: strings.TrimSpace(values["body"]), RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				k.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Estimate for %s", kit.OneLine(values["title"])), Prose: kanbanEstimate(k, answer),
						Failed: !answer.GetOk(), Close: close})
				})
				return nil
			}})
	})
}

// flow shows a board's columns and every move between them, what each move does, and the inputs it takes.
func (k kanbanKit) flow() {
	w := k.w
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.WorkflowResponse, error) {
		return service.Workflow(ctx, &kanbanv1.WorkflowRequest{})
	}, func(answer *kanbanv1.WorkflowResponse) {
		var out []string
		labels := make([]string, 0, len(answer.GetColumns()))
		for _, column := range answer.GetColumns() {
			labels = append(labels, cmp.Or(column.GetLabel(), column.GetKey()))
		}
		out = append(out, w.T("The columns, in order: %s.", w.List(labels...)), "")
		for _, move := range answer.GetMoves() {
			from := make([]string, 0, len(move.GetSources()))
			for _, source := range move.GetSources() {
				from = append(from, k.label(source))
			}
			line := "- **" + kit.OneLine(cmp.Or(move.GetTitle(), move.GetVerb())) + "** " + w.T("from %s to %s: %s", w.Either(from...), k.label(move.GetTo()),
				kit.OneLine(move.GetAbout()))
			var asks []string
			if move.GetAsks() {
				asks = append(asks, strings.ToLower(cmp.Or(move.GetReason(), w.T("Reason"))))
			}
			if move.GetUntil() {
				asks = append(asks, w.T("a wake time"))
			}
			if len(move.GetKinds()) > 0 {
				asks = append(asks, w.T("what it waits on"))
			}
			if move.GetResult() {
				asks = append(asks, w.T("a result"))
			}
			if move.GetReviewer() {
				asks = append(asks, w.T("a reviewer"))
			}
			if move.GetMetadata() {
				asks = append(asks, w.T("handoff metadata"))
			}
			if len(asks) > 0 {
				line += " " + w.T("It takes %s.", w.List(asks...))
			}
			out = append(out, line)
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Columns and moves"), Prose: strings.Join(out, "\n"), Close: close})
		})
	})
}

// clean removes the workspaces of archived tasks, and the events and logs older than the days the user keeps.
func (k kanbanKit) clean() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Clean up %s", cmp.Or(k.tasks.GetName(), k.board)), Action: w.T("Clean up"), Close: close,
			About: w.T("The workspaces of archived tasks are removed, and so are events of finished tasks and worker logs older than the days below."),
			Fields: []kit.Field{
				{Key: "events", Label: w.T("Days events are kept"), Value: "30", Help: w.T("0 keeps every event.")},
				{Key: "logs", Label: w.T("Days logs are kept"), Value: "30", Help: w.T("0 keeps every log.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				events, err := kanbanNumber(w, values["events"])
				if err != nil {
					return err
				}
				logs, err := kanbanNumber(w, values["logs"])
				if err != nil {
					return err
				}
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.GcResponse, error) {
					return service.Gc(ctx, &kanbanv1.GcRequest{Board: k.board, EventDays: kanbanPtr(int32(events)), LogDays: kanbanPtr(int32(logs)),
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				k.said(w.T("Removed %s, %s and %s.", w.N(answer.GetWorkspaces(), "%d workspace", "%d workspaces", answer.GetWorkspaces()),
					w.N(answer.GetEvents(), "%d event", "%d events", answer.GetEvents()), w.N(answer.GetLogs(), "%d log", "%d logs", answer.GetLogs())))
				return nil
			}})
	})
}

// repair checks the board's database and repairs damage to its indexes after a backup of the file, and shows how it went.
func (k kanbanKit) repair() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Check and repair %s?", cmp.Or(k.tasks.GetName(), k.board)), Action: w.T("Check"), Close: close,
			About: w.T("The board's database is checked. Damage to its indexes is repaired after its file is backed up."),
			Run: func(context.Context) error {
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.RepairResponse, error) {
					return service.Repair(ctx, &kanbanv1.RepairRequest{Board: k.board, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				var out []string
				failed := false
				switch answer.GetStatus() {
				case "ok":
					out = append(out, w.T("The database is sound. Nothing needed a repair."))
				case "repaired":
					out = append(out, w.T("The database was repaired, and is sound now."))
				case "missing":
					out = append(out, w.T("The board has no database yet, so there is nothing to repair."))
				default:
					failed = true
					out = append(out, kit.Clean(answer.GetMessage()))
				}
				if reindexed := answer.GetReindexed(); len(reindexed) > 0 {
					out = append(out, w.T("Indexes rebuilt: %s.", w.List(reindexed...)))
				}
				if backup := answer.GetBackup(); backup != "" {
					out = append(out, w.T("Backup: `%s`", backup))
				}
				for _, message := range answer.GetMessages() {
					out = append(out, "- "+kit.OneLine(message))
				}
				if after := answer.GetAfter(); len(after) > 0 {
					out = append(out, w.T("After the repair:"))
					for _, message := range after {
						out = append(out, "- "+kit.OneLine(message))
					}
				}
				out = append(out, w.T("Database: `%s`", answer.GetFile()))
				k.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Database repair for %s", cmp.Or(k.tasks.GetName(), k.board)), Prose: strings.Join(out, "\n\n"),
						Failed: failed, Close: close})
				})
				return nil
			}})
	})
}

// check sets the database of board up when it needs it, and shows who can take its tasks and why ready tasks would wait.
func (k kanbanKit) check(board string) {
	w := k.w
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.InitBoardResponse, error) {
		return service.InitBoard(ctx, &kanbanv1.InitBoardRequest{Board: board})
	}, func(answer *kanbanv1.InitBoardResponse) {
		out := []string{w.T("Start tasks is off, so this server does not start ready tasks automatically.")}
		if answer.GetDispatching() {
			out = []string{w.T("Start tasks is on: this server looks for ready tasks every %s.", answer.GetInterval())}
		}
		if profiles := answer.GetProfiles(); len(profiles) > 0 {
			out = append(out, w.T("Profiles that can take tasks: %s.", w.List(profiles...)))
		} else {
			out = append(out, w.T("No profile on this computer can take tasks."))
		}
		if waits := answer.GetWaits(); len(waits) > 0 {
			out = append(out, w.T("Why ready tasks would wait:"))
			for _, why := range waits {
				out = append(out, "- "+kit.OneLine(why))
			}
		}
		out = append(out, w.T("Database: `%s`", answer.GetFile()))
		k.nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Check results for %s", cmp.Or(board, k.board)), Prose: strings.Join(out, "\n\n"),
				Failed: len(answer.GetWaits()) > 0, Close: close})
		})
	})
}

// dispatch starts the board's ready tasks at once, or shows what would start, and shows what the pass did.
func (k kanbanKit) dispatch() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Dispatch %s", cmp.Or(k.tasks.GetName(), k.board)), Action: w.As("verb", "Dispatch"), Close: close,
			About: w.T("One pass starts the ready tasks that have an assignee, and settles the attempts that ended."),
			Fields: []kit.Field{
				{Key: "dry", Label: w.T("Only show what would start"), Kind: kit.FieldToggle, Value: "false"},
				{Key: "max", Label: w.T("Most tasks to start"), Hint: "0", Help: w.T("Leave it out to use the settings.")},
				{Key: "limit", Label: w.T("Failures in a row that block a task"), Hint: "0", Help: w.T("Leave it out for the Failure limit setting.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				most, err := kanbanNumber(w, values["max"])
				if err != nil {
					return err
				}
				limit, err := kanbanNumber(w, values["limit"])
				if err != nil {
					return err
				}
				dry := values["dry"] == "true"
				answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.DispatchResponse, error) {
					return service.Dispatch(ctx, &kanbanv1.DispatchRequest{Board: k.board, DryRun: dry, Max: int32(most), FailureLimit: int32(limit),
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				title := w.As("noun", "Dispatch")
				if dry {
					title = w.T("What would start")
				}
				k.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: title, Prose: k.dispatched(answer), Close: close})
				})
				return nil
			}})
	})
}

// dispatched says what a dispatch pass did: what started, what it settled, and what it held back and why.
func (k kanbanKit) dispatched(answer *kanbanv1.DispatchResponse) string {
	w := k.w
	titles := func(ids []string) string {
		named := make([]string, 0, len(ids))
		for _, id := range ids {
			named = append(named, k.title(id))
		}
		return w.List(named...)
	}
	var out []string
	if answer.GetWaited() {
		out = append(out, w.T("Another icebath server was dispatching the board, so this pass waited for it."))
	}
	started := answer.GetStarted()
	switch {
	case len(started) == 0 && answer.GetDryRun():
		out = append(out, w.T("No task would start."))
	case len(started) == 0:
		out = append(out, w.T("No task started."))
	default:
		head := w.N(len(started), "%d task started:", "%d tasks started:", len(started))
		if answer.GetDryRun() {
			head = w.N(len(started), "%d task would start:", "%d tasks would start:", len(started))
		}
		lines := []string{head}
		for _, start := range started {
			line := w.T("%s, by %s", k.title(start.GetTask()), cmp.Or(start.GetAssignee(), w.T("nobody")))
			if workspace := start.GetWorkspace(); workspace != "" {
				line = w.T("%s, by %s, in `%s`", k.title(start.GetTask()), cmp.Or(start.GetAssignee(), w.T("nobody")), workspace)
			}
			lines = append(lines, "- "+line)
		}
		out = append(out, strings.Join(lines, "\n"))
	}
	var settled []string
	for _, count := range []struct {
		label string
		n     int32
		ids   []string
	}{
		{w.T("Attempts reclaimed"), answer.GetReclaimed(), nil},
		{w.T("Tasks promoted to ready"), answer.GetPromoted(), nil},
		{w.T("Scheduled tasks woken"), answer.GetWoke(), nil},
		{w.T("Running tasks without a worker sent back"), answer.GetReconciled(), nil},
		{w.T("Attempts interrupted"), answer.GetInterrupted(), nil},
		{w.T("Attempts that crashed"), answer.GetCrashed(), answer.GetCrashedTasks()},
		{w.T("Attempts that ran out of time"), answer.GetTimedOut(), answer.GetTimedOutTasks()},
		{w.T("Attempts that went quiet"), answer.GetStale(), answer.GetStaleTasks()},
		{w.T("Tasks blocked after too many failures"), answer.GetGaveUp(), answer.GetGaveUpTasks()},
		{w.T("Tasks back to ready after a rate limit"), answer.GetRateLimited(), answer.GetRateLimitedTasks()},
	} {
		if count.n <= 0 {
			continue
		}
		line := "- " + count.label + ": " + w.Number(count.n)
		if len(count.ids) > 0 {
			line += ", " + titles(count.ids)
		}
		settled = append(settled, line)
	}
	if len(settled) > 0 {
		out = append(out, strings.Join(settled, "\n"))
	}
	var held []string
	if defaulted := answer.GetDefaulted(); len(defaulted) > 0 {
		held = append(held, "- "+w.T("Given to the fallback profile %s: %s", answer.GetFallback(), titles(defaulted)))
	}
	if unassigned := answer.GetUnassigned(); len(unassigned) > 0 {
		held = append(held, "- "+w.T("Skipped because they have no assignee: %s", titles(unassigned)))
	}
	if nonspawnable := answer.GetNonspawnable(); len(nonspawnable) > 0 {
		held = append(held, "- "+w.T("Skipped because their assignee cannot run workers: %s", titles(nonspawnable)))
	}
	for _, capped := range answer.GetCapped() {
		held = append(held, "- "+w.N(capped.GetRunning(), "%s waits, %s already runs %d task", "%s waits, %s already runs %d tasks",
			k.title(capped.GetTask()), capped.GetAssignee(), capped.GetRunning()))
	}
	for _, guarded := range answer.GetGuarded() {
		held = append(held, "- "+w.T("%s held back: %s", k.title(guarded.GetTask()), guarded.GetReason()))
	}
	if len(held) > 0 {
		out = append(out, strings.Join(held, "\n"))
	}
	if pressure := answer.GetPressure(); pressure != "" {
		out = append(out, w.T("Memory pressure is %s, so fewer workers start.", pressure))
	}
	if stuck := strings.TrimSpace(answer.GetStuck()); stuck != "" {
		out = append(out, kit.Clean(stuck))
	}
	return strings.Join(out, "\n\n")
}

// narrow asks which tasks the board shows and in what order.
func (k kanbanKit) narrow(filters kanbanFilters, set func(kanbanFilters), session string) {
	w := k.w
	who := filters.assignee
	if filters.mine {
		who = "\x00mine"
	}
	people := append([]kit.Option{{Value: "", Title: w.T("Anyone")}, {Value: "\x00mine", Title: w.T("This window's profile")}},
		k.assignees(false)...)
	statuses := []kit.Option{{Value: "", Title: w.T("Every column")}}
	for _, column := range k.columns() {
		statuses = append(statuses, kit.Option{Value: column.GetKey(), Title: cmp.Or(column.GetLabel(), column.GetKey())})
	}
	sessions := []kit.Option{{Value: "", Title: w.T("Any session")}}
	if session != "" {
		sessions = append(sessions, kit.Option{Value: session, Title: w.T("The session this window shows")})
	}
	if filters.session != "" && filters.session != session {
		sessions = append(sessions, kit.Option{Value: filters.session, Title: filters.session})
	}
	sorts := []kit.Option{
		{Value: "", Title: w.T("Highest priority first")},
		{Value: "priority", Title: w.T("Lowest priority first")},
		{Value: "created-desc", Title: w.T("Newest first")},
		{Value: "created", Title: w.T("Oldest first")},
		{Value: "updated", Title: w.T("Changed most lately first")},
		{Value: "completed-desc", Title: w.T("Finished most lately first")},
		{Value: "title", Title: w.T("By title")},
		{Value: "assignee", Title: w.T("By assignee")},
		{Value: "status", Title: w.T("By status")},
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Choose what the board shows"), Action: w.T("Show"), Close: close,
			Fields: []kit.Field{
				{Key: "who", Label: w.T("Assigned to"), Kind: kit.FieldChoice, Value: who, Options: people},
				{Key: "status", Label: w.T("Column"), Kind: kit.FieldChoice, Value: filters.status, Options: statuses},
				{Key: "project", Label: w.T("Project"), Kind: kit.FieldChoice, Value: filters.project,
					Options: k.projects(w.T("Any project"), "", w.T("No project"))},
				{Key: "session", Label: w.T("Made in"), Kind: kit.FieldChoice, Value: filters.session, Options: sessions},
				{Key: "tenant", Label: w.T("Tenant"), Value: filters.tenant},
				{Key: "sort", Label: w.T("Order"), Kind: kit.FieldChoice, Value: filters.sort, Options: sorts},
				{Key: "archived", Label: w.T("Show archived tasks in their own column"), Kind: kit.FieldToggle, Value: strconv.FormatBool(filters.archived)},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				next := kanbanFilters{status: values["status"], project: values["project"], session: values["session"], tenant: strings.TrimSpace(values["tenant"]),
					sort: values["sort"], archived: values["archived"] == "true"}
				if values["who"] == "\x00mine" {
					next.mine = true
				} else {
					next.assignee = values["who"]
				}
				set(next)
				return nil
			}})
	})
}

// bulk lets the user mark several tasks, then changes all of them the same way.
func (k kanbanKit) bulk() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{Title: w.T("Change many tasks"), Options: k.choices(""), Action: w.T("Next"), Close: close,
			About: w.T("Select the tasks to change, then choose what to update on the next step."),
			Submit: func(_ context.Context, ids []string) error {
				if len(ids) == 0 {
					return errors.New(w.T("Mark at least one task."))
				}
				k.nav.Ask(func(close func()) m.Node {
					return kanbanModelForm(kanbanModelFormProps{form: func(models []kanbanModel) kit.FormProps { return k.change(ids, models, close) }})
				})
				return nil
			}})
	})
}

// change returns the form of what changes on every task of ids.
func (k kanbanKit) change(ids []string, models []kanbanModel, close func()) kit.FormProps {
	w := k.w
	keep := kit.Option{Value: "\x00keep", Title: w.T("Leave unchanged")}
	statuses := []kit.Option{keep}
	for _, column := range k.columns() {
		statuses = append(statuses, kit.Option{Value: column.GetKey(), Title: cmp.Or(column.GetLabel(), column.GetKey())})
	}
	people := append([]kit.Option{keep}, k.assignees(true)...)
	choices := append([]kit.Option{keep}, kanbanModelOptions(models, kit.Option{Value: "", Title: w.T("The profile's model")})...)
	efforts := append([]kit.Option{keep}, kanbanEffortOptions(models, "", kit.Option{Value: "", Title: w.T("The model's default")})...)
	return kit.FormProps{Title: w.N(len(ids), "Change %d task", "Change %d tasks", len(ids)), Action: w.As("verb", "Change"), Close: close,
		About: w.T("Each task changes independently, so one that cannot change leaves the others unaffected."),
		Fields: []kit.Field{
			{Key: "status", Label: w.T("Move to"), Kind: kit.FieldChoice, Value: keep.Value, Options: statuses,
				Help: w.T("Each task takes the move that reaches the column.")},
			{Key: "archive", Label: w.T("Archive them"), Kind: kit.FieldToggle, Value: "false"},
			{Key: "assignee", Label: w.T("Assignee"), Kind: kit.FieldChoice, Value: keep.Value, Options: people},
			{Key: "reclaim", Label: w.T("Stop their workers first"), Kind: kit.FieldToggle, Value: "false",
				Help: w.T("A running task goes to another assignee only once its worker stops.")},
			{Key: "priority", Label: w.T("Priority"), Help: w.T("Leave it out to keep each task's priority.")},
			{Key: "model", Label: w.T("Model"), Kind: kit.FieldChoice, Value: keep.Value, Options: choices},
			{Key: "effort", Label: w.T("Reasoning effort"), Kind: kit.FieldChoice, Value: keep.Value, Options: efforts},
			{Key: "result", Label: w.T("Result"), Kind: kit.FieldLong, Help: w.T("For a move to done.")},
			{Key: "summary", Label: w.T("Handoff summary"), Kind: kit.FieldLong, Help: w.T("For a move to done or to review.")},
			{Key: "metadata", Label: w.T("Handoff metadata"), Kind: kit.FieldLong, Hint: `{"files": 2}`, Help: w.T("A JSON object, for a move to done.")},
		},
		Submit: func(_ context.Context, values map[string]string) error {
			request := &kanbanv1.BulkRequest{Board: k.board, Ids: ids, Archive: values["archive"] == "true", Reclaim: values["reclaim"] == "true",
				RequestId: uuid.NewString()}
			changed := request.Archive
			if status := values["status"]; status != keep.Value {
				request.Status, changed = kanbanPtr(status), true
			}
			if assignee := values["assignee"]; assignee != keep.Value {
				request.Assignee, changed = kanbanPtr(assignee), true
			}
			if typed := strings.TrimSpace(values["priority"]); typed != "" {
				n, err := kanbanNumber(w, typed)
				if err != nil {
					return err
				}
				request.Priority, changed = kanbanPtr(int32(n)), true
			}
			if model := values["model"]; model != keep.Value {
				provider, id, _ := strings.Cut(model, "\x00")
				request.Model, changed = kanbanPtr(id), true
				if provider != "" {
					request.Provider = kanbanPtr(provider)
				}
			}
			if effort := values["effort"]; effort != keep.Value {
				request.Effort, changed = kanbanPtr(effort), true
			}
			for key, field := range map[string]**string{"result": &request.Result, "summary": &request.Summary, "metadata": &request.Metadata} {
				if text := strings.TrimSpace(values[key]); text != "" {
					*field, changed = kanbanPtr(text), true
				}
			}
			if !changed {
				return errors.New(w.T("Say what changes."))
			}
			answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.BulkResponse, error) {
				return service.Bulk(ctx, request)
			})
			if err != nil {
				return err
			}
			var failed []string
			for _, outcome := range answer.GetResults() {
				if !outcome.GetOk() {
					failed = append(failed, "- "+w.T("%s: %s", k.title(outcome.GetId()), kit.OneLine(outcome.GetError())))
				}
			}
			if len(failed) == 0 {
				k.said(w.N(len(answer.GetResults()), "Changed %d task.", "Changed %d tasks.", len(answer.GetResults())))
				return nil
			}
			done := len(answer.GetResults()) - len(failed)
			report := w.N(done, "%d task changed. These did not:", "%d tasks changed. These did not:", done) + "\n\n" + strings.Join(failed, "\n")
			k.nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Change many tasks"), Prose: report, Failed: true, Close: close})
			})
			return nil
		},
	}
}

// swarm builds a swarm on the board: the user adds its workers one by one, then says what it should achieve.
func (k kanbanKit) swarm() {
	k.nav.Ask(func(close func()) m.Node { return kanbanSwarm(kanbanSwarmProps{k: k, close: close}) })
}

// kanbanSwarmProps are the data for drawing the swarm builder.
type kanbanSwarmProps struct {
	// k is what the builder works with
	k kanbanKit
	// close closes the builder
	close func()
}

// kanbanSwarm lists the workers in a swarm being built, adds and removes them, and then moves on to the swarm's goal.
var kanbanSwarm = m.Component(func(c *m.Ctx, p kanbanSwarmProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	workers, setWorkers := m.UseUpdater(c, []*kanbanv1.SwarmWorker(nil))
	k := p.k
	add := func() {
		k.nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Add a worker"), Action: w.T("Add"), Close: close,
				About: w.T("Each worker works on its own task in parallel with the others."),
				Fields: []kit.Field{
					{Key: "profile", Label: w.T("Profile"), Kind: kit.FieldChoice, Options: k.assignees(false), Needed: true},
					{Key: "title", Label: w.T("Title"), Needed: true},
					{Key: "body", Label: w.T("Details"), Kind: kit.FieldLong, Help: w.T("Leave it out to use the title.")},
					{Key: "skills", Label: w.T("Skills"), Hint: "skill-a, skill-b"},
					{Key: "priority", Label: w.T("Priority"), Hint: "0"},
					{Key: "runtime", Label: w.T("Longest attempt"), Hint: "30m", Help: w.T("Leave it out for no limit.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					priority, err := kanbanNumber(w, values["priority"])
					if err != nil {
						return err
					}
					runtime, err := kanbanSpan(w, values["runtime"])
					if err != nil {
						return err
					}
					worker := &kanbanv1.SwarmWorker{Profile: values["profile"], Title: strings.TrimSpace(values["title"]),
						Body: strings.TrimSpace(values["body"]), Skills: kanbanWords(values["skills"]), Priority: int32(priority),
						MaxRuntimeSeconds: int64(runtime / time.Second)}
					setWorkers(func(held []*kanbanv1.SwarmWorker) []*kanbanv1.SwarmWorker { return append(slices.Clone(held), worker) })
					return nil
				}})
		})
	}
	next := func() {
		if len(workers) == 0 {
			return
		}
		k.nav.Ask(func(close func()) m.Node {
			return kanbanModelForm(kanbanModelFormProps{form: func(models []kanbanModel) kit.FormProps {
				return k.goal(workers, models, func() {
					close()
					p.close()
				}, close)
			}})
		})
	}
	rows := []m.Node{m.Text(w.T("A swarm has a root task with a shared blackboard, workers in parallel, a verifier and a synthesizer."),
		m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord))}
	if len(workers) == 0 {
		rows = append(rows, m.Text(w.T("No worker yet. Add the first one."), m.NewStyle().FGColor(kit.Faint(th))))
	}
	for n, worker := range workers {
		rows = append(rows, m.Row(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
			m.RichText(m.Props{Style: kit.Line().Flex(1).MinW(0)}, m.S(kit.OneLine(worker.GetTitle()), m.NewStyle().FGColor(th.FG)),
				m.S("  "+strings.Join(append([]string{worker.GetProfile()}, worker.GetSkills()...), " · "), m.NewStyle().FGColor(th.FGSecondary))),
			m.Button(m.ButtonProps{ID: "kanban-swarm-drop-" + strconv.Itoa(n), Label: w.T("remove"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() {
					setWorkers(func(held []*kanbanv1.SwarmWorker) []*kanbanv1.SwarmWorker {
						return slices.DeleteFunc(slices.Clone(held), func(each *kanbanv1.SwarmWorker) bool { return each == worker })
					})
				}}),
		))
	}
	rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100)},
		m.Button(m.ButtonProps{ID: "kanban-swarm-add", Label: w.T("Add a worker"), Variant: m.ButtonFlat, Compact: true, AutoFocus: true, OnClick: add})))
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("New swarm"), Width: kit.DialogWidth(win.W, 84), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "kanban-swarm-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.close}),
			m.Button(m.ButtonProps{ID: "kanban-swarm-next", Label: w.T("Next"), Variant: m.ButtonSolid, Compact: true, Disabled: len(workers) == 0,
				OnClick: next}),
		)}, m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// goal returns the form of what a swarm with workers should achieve and how its tasks work. done closes the builder once it is made.
func (k kanbanKit) goal(workers []*kanbanv1.SwarmWorker, models []kanbanModel, done, close func()) kit.FormProps {
	w := k.w
	profiles := k.assignees(false)
	return kit.FormProps{Title: w.T("Swarm goal"), Action: w.T("Create"), Close: close,
		Fields: []kit.Field{
			{Key: "goal", Label: w.T("Goal"), Kind: kit.FieldLong, Needed: true},
			{Key: "title", Label: w.T("Title of the root task"), Help: w.T("Leave it out to derive a title from the goal.")},
			{Key: "verifier", Label: w.T("Verifier"), Kind: kit.FieldChoice, Options: profiles, Needed: true,
				Help: w.T("The profile that checks the workers' results.")},
			{Key: "synthesizer", Label: w.T("Synthesizer"), Kind: kit.FieldChoice, Options: profiles, Needed: true,
				Help: w.T("The profile that puts the work together.")},
			{Key: "workspace", Label: w.T("Workspace"), Kind: kit.FieldChoice, Options: kanbanWorkspaces(w, w.T("As the board sets it"))},
			{Key: "path", Label: w.T("Workspace folder"), Hint: "/srv/repo"},
			{Key: "branch", Label: w.T("Branch")},
			{Key: "project", Label: w.T("Project"), Kind: kit.FieldChoice,
				Options: k.projects(w.T("The board's project"), k.tasks.GetProjectName(), w.T("No project"))},
			{Key: "effort", Label: w.T("Reasoning effort"), Kind: kit.FieldChoice,
				Options: kanbanEffortOptions(models, "", kit.Option{Value: "", Title: w.T("The model's default")})},
			{Key: "priority", Label: w.T("Priority"), Hint: "0"},
			{Key: "tenant", Label: w.T("Tenant")},
			{Key: "key", Label: w.As("identifier", "Key"), Help: w.T("A second swarm made with the same key returns this one.")},
			{Key: "by", Label: w.T("Created by"), Hint: k.profile},
		},
		Submit: func(_ context.Context, values map[string]string) error {
			priority, err := kanbanNumber(w, values["priority"])
			if err != nil {
				return err
			}
			answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.SwarmResponse, error) {
				return service.Swarm(ctx, &kanbanv1.SwarmRequest{Board: k.board, Goal: strings.TrimSpace(values["goal"]), Workers: workers,
					Verifier: values["verifier"], Synthesizer: values["synthesizer"], Title: strings.TrimSpace(values["title"]),
					Workspace: kanbanPlace(values["workspace"], values["path"]), Branch: strings.TrimSpace(values["branch"]),
					Project: values["project"], Tenant: strings.TrimSpace(values["tenant"]), Priority: int32(priority),
					Key: strings.TrimSpace(values["key"]), Effort: values["effort"], CreatedBy: strings.TrimSpace(values["by"]),
					RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			k.said(answer.GetMessage())
			done()
			if root := answer.GetRoot(); root != "" && k.show != nil {
				k.show(root)
			}
			return nil
		},
	}
}
