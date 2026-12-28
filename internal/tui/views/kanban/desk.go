package kanban

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// desk is the shared context for every part of the view: a board and the connection to the server.
type desk struct {
	env   *kit.Env
	board string // The board's short name
}

// client returns the client for the server's task boards.
func (d desk) client() kanbanv1connect.KanbanServiceClient {
	return kanbanv1connect.NewKanbanServiceClient(d.env.Conn())
}

// told shows the server's message about a successful change in a toast. If the change failed, it returns the error.
func (d desk) told(message string, err error) error {
	if err == nil {
		d.env.Done(kit.Or(message, kit.T("Done.")))
	}
	return err
}

// open opens a task's page.
func (d desk) open(id, title string) {
	d.env.Push(kit.Or(title, id), taskPage(taskProps{desk: d, id: id, leave: func() { d.env.Back() }}))
}

// openRow opens the page for a task in a list.
func (d desk) openRow(t *kanbanv1.Row) { d.open(t.GetId(), t.GetTitle()) }

// near reports whether the server runs on this computer, so that both use the same folders.
func (d desk) near() bool {
	return icebath.SameComputer(d.env.Client.Reach().Server)
}

// pulse counts what has happened on a board, so that queries know when to load again.
type pulse struct {
	Events int
	Gaps   int // Times that events were missed, after which the whole board has to be read again
}

// usePulse follows the board's events and returns a value that changes after each event. The value also changes after a gap in the events,
// so that everything that depends on it is loaded again.
func usePulse(c *state.Ctx, d desk) pulse {
	return kit.UseStream(c, func(ctx context.Context, emit func(pulse)) error {
		var now pulse
		f := d.env.Client.FollowBoardEvents(ctx, &kanbanv1.WatchEventsRequest{Board: d.board}, func(*kanbanv1.Event) {
			now.Events++
			emit(now)
		}, func() {
			now.Gaps++
			emit(now)
		}, icebath.FollowOptions{})
		err := f.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, d.board).Value
}

// who returns the profiles that can take tasks, with the number of open tasks for each profile.
func (d desk) who(ctx context.Context) ([]kit.Choice, error) {
	r, err := d.client().Assignees(ctx, &kanbanv1.AssigneesRequest{Board: d.board})
	if err != nil {
		return nil, err
	}
	var all []kit.Choice
	for _, a := range r.GetAssignees() {
		open := 0
		for status, n := range a.GetCounts() {
			if status != "done" {
				open += int(n)
			}
		}
		choice := kit.Choice{Value: a.GetName(), About: kit.N(open, "%d open task", "%d open tasks", open)}
		if !a.GetOnDisk() {
			choice.Badge = kit.T("no profile")
		}
		all = append(all, choice)
	}
	return all, nil
}

// withWho loads the profiles and then calls open with them.
func (d desk) withWho(title string, open func(who []kit.Choice)) {
	d.env.Go(title, func(ctx context.Context) error {
		who, err := d.who(ctx)
		if err == nil {
			open(who)
		}
		return err
	})
}

// titles returns a function that looks up a task's title by its ID, for answers in which the server sends only IDs. It returns the ID when
// the board does not have the task.
func (d desk) titles(ctx context.Context) func(id string) string {
	known := map[string]string{}
	if r, err := d.client().Tasks(ctx, &kanbanv1.TasksRequest{Board: d.board, Archived: true}); err == nil {
		for _, t := range r.GetTasks() {
			known[t.GetId()] = t.GetTitle()
		}
	}
	return func(id string) string { return kit.Or(known[id], id) }
}

// all looks up each ID with name and joins the results with commas.
func all(name func(string) string, ids []string) string {
	named := make([]string, len(ids))
	for i, id := range ids {
		named[i] = name(id)
	}
	return strings.Join(named, ", ")
}

// nobody is the option for removing the assignee in forms where an empty value keeps the current assignee.
func nobody() kit.Choice { return kit.Choice{Value: "none", Label: kit.T("Nobody")} }

// efforts returns the options for how much a model thinks.
func efforts() []kit.Choice {
	return []kit.Choice{
		{Value: "none", Label: kit.T("No thinking")}, {Value: "minimal", Label: kit.T("Minimal")}, {Value: "low", Label: kit.T("Low")},
		{Value: "medium", Label: kit.T("Medium")}, {Value: "high", Label: kit.T("High")}, {Value: "xhigh", Label: kit.T("Very high")},
		{Value: "max", Label: kit.T("Highest")},
	}
}

// way is a way for a task to reach another lane. Move is nil when the user claims the task by hand.
type way struct {
	lane string
	move *kanbanv1.Move
}

// ways returns where a task can go right now. The user can claim a task that waits for a worker or a reviewer, which runs it without the
// dispatcher.
func ways(t *kanbanv1.Row) []way {
	var all []way
	for _, m := range t.GetMoves() {
		all = append(all, way{lane: m.GetTo(), move: m})
	}
	if t.GetStatus() == "ready" || t.GetStatus() == "review" {
		all = append(all, way{lane: "running"})
	}
	return all
}

// wayTo returns the way for a task to reach a lane, and whether such a way exists. A blocked task can be promoted as well as unblocked.
// Unblocking is preferred, because it answers what the task waits for.
func wayTo(t *kanbanv1.Row, lane string) (way, bool) {
	var found way
	ok := false
	for _, w := range ways(t) {
		if w.lane == lane && (!ok || w.move.GetVerb() == "unblock") {
			found, ok = w, true
		}
	}
	return found, ok
}

// step moves a task to the nearest possible lane on one side: to the right if side is 1, and to the left if it is -1.
func (d desk) step(t *kanbanv1.Row, lanes []string, side int) {
	from := slices.Index(lanes, t.GetStatus())
	for i := from + side; from >= 0 && i >= 0 && i < len(lanes); i += side {
		if w, ok := wayTo(t, lanes[i]); ok {
			d.take(t, w)
			return
		}
	}
	said := kit.T("The task cannot move to any lane further to the right.")
	if side < 0 {
		said = kit.T("The task cannot move to any lane further to the left.")
	}
	d.env.Notify(style.Warning, t.GetTitle(), said)
}

// drop moves a dragged task to a lane.
func (d desk) drop(t *kanbanv1.Row, lane string) {
	if t.GetStatus() == lane {
		return
	}
	if w, ok := wayTo(t, lane); ok {
		d.take(t, w)
		return
	}
	d.env.Notify(style.Warning, t.GetTitle(), kit.T("The task cannot move from %s to %s.", laneName(t.GetStatus()), laneName(lane)))
}

// choose offers every possible move for a task.
func (d desk) choose(t *kanbanv1.Row) {
	all := ways(t)
	options := make([]kit.Choice, len(all))
	for i, w := range all {
		options[i] = kit.Choice{Value: "claim", Label: kit.T("Claim it yourself"), About: kit.T("you work on it outside of icebath"),
			Badge: laneName(w.lane)}
		if w.move != nil {
			options[i] = kit.Choice{Value: w.move.GetVerb(), Label: w.move.GetTitle(), About: w.move.GetAbout(), Badge: laneName(w.lane)}
		}
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Move %s", t.GetTitle()), Options: options, Pick: func(_ context.Context, picked string) error {
		for i, w := range all {
			if options[i].Value == picked {
				d.take(t, w)
			}
		}
		return nil
	}})
}

// take starts a way. It asks for the move's inputs, if any, and then moves the task.
func (d desk) take(t *kanbanv1.Row, w way) {
	m := w.move
	switch {
	case m == nil:
		d.claim(t)
		return
	case m.GetVerb() == "specify":
		d.plan(planWrite, &kanbanv1.PlanRequest{Id: t.GetId()})
		return
	}
	about := kit.T("%s moves from %s to %s: %s.", t.GetTitle(), laneName(t.GetStatus()), laneName(m.GetTo()), m.GetAbout())
	stops := ""
	if m.GetStops() {
		stops = kit.T("The task's worker is stopped.")
	}
	request := &kanbanv1.MoveRequest{Board: d.board, Id: t.GetId(), Verb: m.GetVerb()}
	move := func(ctx context.Context, request *kanbanv1.MoveRequest) error {
		answer, err := d.client().Move(ctx, request)
		return d.told(answer.GetMessage(), err)
	}
	var fields []string
	for _, f := range []struct {
		name  string
		takes bool
	}{{"reason", m.GetAsks()}, {"until", m.GetUntil()}, {"kind", len(m.GetKinds()) > 0}, {"dry_run", m.GetDryRun()},
		{"result", m.GetResult()}, {"metadata", m.GetMetadata()}, {"reviewer", m.GetReviewer()}} {
		if f.takes {
			fields = append(fields, f.name)
		}
	}
	if len(fields) == 0 {
		request.RequestId = uuid.NewString()
		d.env.Confirm(kit.Confirmation{Title: m.GetTitle(), Body: strings.TrimSpace(about + " " + stops),
			Run: func(ctx context.Context) error { return move(ctx, request) }})
		return
	}
	hints := map[string]string{
		"reason":   kit.T("Optional. It is kept on the task as a comment."),
		"until":    kit.T("When the task wakes up automatically. Leave it empty to wait until you unblock it."),
		"kind":     kit.T("The reason why the task is waiting."),
		"dry_run":  kit.T("Checks whether the task could move there, without moving it."),
		"result":   kit.T("The task's result, for the tasks that wait for it."),
		"metadata": kit.T("Optional. Facts for whoever continues the work, as a JSON object."),
		"reviewer": kit.T("The profile that reviews the task. Leave it empty to keep the previous reviewer."),
	}
	if m.GetReasonRequired() {
		hints["reason"] = kit.T("Required. It is kept on the task as a comment.")
	}
	kinds := make([]kit.Choice, len(m.GetKinds()))
	for i, k := range m.GetKinds() {
		kinds[i] = kit.Choice{Value: k.GetValue(), Label: k.GetTitle(), About: k.GetAbout()}
	}
	show := func(who []kit.Choice) {
		d.env.Dialog(kit.Dialog{Title: m.GetTitle(), Width: 84, Body: func(shut func()) element.Node {
			var warning element.Node
			if stops != "" {
				warning = kit.Banner(style.Warning, stops)
			}
			return component.Col(component.Props{Gap: 1}, kit.Quiet(about), warning, kit.Form(kit.FormProps{
				Message: request, Only: fields, Hints: hints, Yes: m.GetTitle(), Lines: []string{"reason", "result", "metadata"},
				Labels: map[string]string{
					"reason": kit.Or(m.GetReason(), kit.T("Why")), "until": kit.T("Until"), "kind": kit.T("Waits for"),
					"dry_run": kit.T("Only check"), "result": kit.T("Result"), "metadata": kit.T("Facts"), "reviewer": kit.T("Reviewer"),
				},
				Choices: map[string][]kit.Choice{"kind": kinds, "reviewer": who},
				OnSubmit: func(ctx context.Context, filled proto.Message) error {
					return move(ctx, filled.(*kanbanv1.MoveRequest))
				},
				OnCancel: shut, OnSent: shut,
			}))
		}})
	}
	if m.GetReviewer() {
		d.withWho(m.GetTitle(), show)
		return
	}
	show(nil)
}

// claim takes a task by hand and shows its working folder.
func (d desk) claim(t *kanbanv1.Row) {
	d.env.Ask(kit.T("Claim %s", t.GetTitle()), kit.FormProps{
		Message: &kanbanv1.ClaimRequest{Board: d.board, Id: t.GetId()}, Only: []string{"ttl_seconds", "author"}, Yes: kit.T("Claim"),
		Labels: map[string]string{"ttl_seconds": kit.T("Claim duration, in seconds"), "author": kit.T("Claimed by")},
		Hints: map[string]string{
			"ttl_seconds": kit.T("The task goes back to its queue unless you confirm within this time that you are still working on it. Leave it empty to use the default time."),
			"author":      kit.T("Leave it empty to use this window's profile."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.client().Claim(ctx, m.(*kanbanv1.ClaimRequest))
			if err != nil {
				return err
			}
			run := answer.GetRun()
			d.env.Show(kit.T("You claimed the task"), component.Col(component.Props{Gap: 1},
				component.Text(kit.T("%s is yours. To extend your claim, press h on the task's page to confirm that you are still working on it.", t.GetTitle())),
				kit.Facts(
					kit.Fact{Label: kit.T("Folder"), Value: answer.GetWorkspace()},
					kit.Fact{Label: kit.T("Claimed by"), Value: run.GetClaim()},
					kit.Fact{Label: kit.T("Claimed until"), Value: when(run.GetExpires())},
					kit.Fact{Label: kit.T("Attempt"), Value: count(int(run.GetId()))},
				)))
			return nil
		},
	})
}

// beat tells the board that the user is still working on a task.
func (d desk) beat(t *kanbanv1.Row) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Still working on it"), Label: kit.T("Progress"), Optional: true, Yes: kit.T("Update the board"),
		Hint: kit.T("An optional note about your progress. If you claimed the task, your claim is renewed for its full duration."),
		Submit: func(ctx context.Context, note string) error {
			answer, err := d.client().Heartbeat(ctx, &kanbanv1.HeartbeatRequest{
				Board: d.board, Id: t.GetId(), Note: note, RequestId: uuid.NewString(),
			})
			return d.told(answer.GetMessage(), err)
		},
	})
}

// comment writes a comment on a task.
func (d desk) comment(id string) {
	d.env.Ask(kit.T("Comment"), kit.FormProps{
		Message: &kanbanv1.CommentRequest{Board: d.board, Id: id}, Only: []string{"text", "author", "max_len"}, Yes: kit.T("Comment"),
		Labels: map[string]string{"text": kit.T("Comment"), "author": kit.T("Author"), "max_len": kit.T("Maximum length")},
		Hints: map[string]string{
			"text":    kit.T("The task's worker reads it."),
			"author":  kit.T("Leave it empty to use this window's profile."),
			"max_len": kit.T("A comment with more characters than this is cut off with a note. Leave it empty to keep the full comment."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.client().Comment(ctx, m.(*kanbanv1.CommentRequest))
			return d.told(answer.GetMessage(), err)
		},
	})
}

// assign gives a task to a profile, or to nobody.
func (d desk) assign(t *kanbanv1.Row) {
	d.withWho(kit.T("Assign"), func(who []kit.Choice) {
		only := []string{"assignee"}
		if t.GetStatus() == "running" {
			only = append(only, "reclaim", "reason")
		}
		d.env.Ask(kit.T("Assign %s", t.GetTitle()), kit.FormProps{
			Message: &kanbanv1.AssignRequest{Board: d.board, Id: t.GetId(), Assignee: t.GetAssignee()}, Only: only, Yes: kit.T("Assign"),
			Labels: map[string]string{
				"assignee": kit.T("Assignee"), "reclaim": kit.T("Stop the worker"), "reason": kit.T("Reason for stopping"),
			},
			Hints: map[string]string{
				"assignee": kit.T("This profile's worker takes the task. Leave it empty to assign the task to nobody."),
				"reclaim":  kit.T("A running task can only be reassigned after its worker is stopped."),
				"reason":   kit.T("Optional. It is kept with the attempt."),
			},
			Choices: map[string][]kit.Choice{"assignee": who},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				answer, err := d.client().Assign(ctx, m.(*kanbanv1.AssignRequest))
				return d.told(answer.GetMessage(), err)
			},
		})
	})
}

// reclaim stops a task's worker and puts the task back into its queue.
func (d desk) reclaim(id string) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Stop the worker"), Label: kit.T("Reason"), Optional: true, Yes: kit.T("Stop the worker"),
		Hint: kit.T("The task goes back to its queue. The reason is optional and is kept with the attempt."),
		Submit: func(ctx context.Context, reason string) error {
			answer, err := d.client().Reclaim(ctx, &kanbanv1.ReclaimRequest{
				Board: d.board, Id: id, Reason: reason, RequestId: uuid.NewString(),
			})
			return d.told(answer.GetMessage(), err)
		},
	})
}

// removal returns the action that takes a task off the board. It archives the task, or deletes it if it is already archived.
func (d desk) removal(t *kanbanv1.Row, leave func()) kit.Action {
	gone := t.GetStatus() == "archived"
	a := kit.Action{Label: kit.T("Archive"), Key: "d", Tone: style.Danger,
		Confirm: kit.T("Archive %s? If a worker is running the task, it is stopped. You can reopen the task from the archive.", t.GetTitle())}
	if gone {
		a.Label = kit.T("Delete for good")
		a.Confirm = kit.T("Delete %s for good? Its comments, files, attempts and events are deleted too.", t.GetTitle())
	}
	a.Run = func(ctx context.Context) error {
		answer, err := d.client().Remove(ctx, &kanbanv1.RemoveRequest{
			Board: d.board, Id: t.GetId(), Delete: gone, RequestId: uuid.NewString(),
		})
		if err == nil && gone && leave != nil {
			leave()
		}
		return d.told(answer.GetMessage(), err)
	}
	return a
}

// edit opens the editor for an existing task.
func (d desk) edit(t *kanbanv1.Row) {
	back := func() { d.env.Back() }
	d.env.Push(kit.T("Edit %s", t.GetTitle()), editor(editorProps{desk: d, task: t, done: func(*kanbanv1.Row) { back() }, cancel: back}))
}

// create opens the editor for a new task.
func (d desk) create(start draft) {
	d.env.Push(kit.T("New task"), editor(editorProps{desk: d, start: start, done: func(t *kanbanv1.Row) {
		d.env.Back()
		d.openRow(t)
	}, cancel: func() { d.env.Back() }}))
}

// record changes a finished task's result, summary and facts.
func (d desk) record(t *kanbanv1.Row) {
	d.env.Ask(kit.T("Change the result for %s", t.GetTitle()), kit.FormProps{
		Message: &kanbanv1.SaveRequest{Board: d.board, Id: t.GetId(), Result: proto.String(t.GetResult())},
		Only:    []string{"result", "summary", "metadata"}, Lines: []string{"result", "summary", "metadata"}, Yes: kit.T("Save"),
		Labels: map[string]string{"result": kit.T("Result"), "summary": kit.T("Summary"), "metadata": kit.T("Facts")},
		Hints: map[string]string{
			"result":   kit.T("The task's result."),
			"summary":  kit.T("A summary for the tasks that wait for this task. Leave it empty to keep the current summary."),
			"metadata": kit.T("Facts as a JSON object. Leave it empty to keep the current facts."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.client().Save(ctx, m.(*kanbanv1.SaveRequest))
			return d.told(answer.GetMessage(), err)
		},
	})
}

// estimate asks the helper model how much work a task is.
func (d desk) estimate(request *kanbanv1.EstimateRequest) {
	request.Board, request.RequestId = d.board, uuid.NewString()
	d.env.Dialog(kit.Dialog{Title: kit.T("Estimate"), Width: 72, Body: func(func()) element.Node {
		return estimateView(estimateProps{desk: d, request: request})
	}})
}

// estimateProps are the props of estimateView.
type estimateProps struct {
	desk    desk
	request *kanbanv1.EstimateRequest
}

// estimateView shows the helper model's estimate for a task.
var estimateView = component.New(func(c *state.Ctx, props estimateProps) element.Node {
	guess := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.EstimateResponse, error) {
		return props.desk.client().Estimate(ctx, props.request)
	})
	switch r := guess.Value; {
	case guess.Err != nil:
		return kit.Banner(style.Danger, kit.Said(guess.Err))
	case !guess.Loaded:
		return kit.Loading(kit.T("The helper model is making an estimate"))
	case !r.GetOk():
		return kit.Banner(style.Warning, kit.Or(r.GetReason(), kit.T("No estimate is available.")))
	default:
		tokens := ""
		if r.GetTokens() > 0 {
			tokens = kit.T("About %s", kit.Number(r.GetTokens()))
		}
		size := map[string]string{"S": kit.T("Small"), "M": kit.T("Medium"), "L": kit.T("Large")}[r.GetComplexity()]
		return component.Col(component.Props{Gap: 1},
			kit.Facts(kit.Fact{Label: kit.T("Size"), Value: kit.Or(size, r.GetComplexity())},
				kit.Fact{Label: kit.T("Tokens"), Value: tokens}),
			component.Text(r.GetRationale()))
	}
})

// taskActions returns the actions for a task in its current state. The board shows only the common actions, and the task's page shows all
// of them. After the task is deleted, leave is called.
func (d desk) taskActions(t *kanbanv1.Row, all bool, leave func()) []kit.Action {
	status := t.GetStatus()
	running, triage := status == "running", status == "triage"
	return []kit.Action{
		{Label: kit.T("Move"), Key: "m", Primary: all, Hidden: len(ways(t)) == 0, Do: func() { d.choose(t) }},
		{Label: kit.T("Edit"), Key: "e", Hidden: status == "archived", Do: func() { d.edit(t) }},
		{Label: kit.T("Comment"), Key: "c", Do: func() { d.comment(t.GetId()) }},
		{Label: kit.T("Assign"), Key: "g", Hidden: status == "archived", Do: func() { d.assign(t) }},
		{Label: kit.T("Write up"), Key: "p", Hidden: !all || !triage,
			Do: func() { d.plan(planWrite, &kanbanv1.PlanRequest{Id: t.GetId()}) }},
		{Label: kit.T("Split"), Key: "s", Hidden: !all || !triage,
			Do: func() { d.plan(planSplit, &kanbanv1.PlanRequest{Id: t.GetId()}) }},
		{Label: kit.T("Still working"), Key: "h", Hidden: !all || !running, Do: func() { d.beat(t) }},
		{Label: kit.T("Stop the worker"), Key: "u", Tone: style.Danger, Hidden: !all || !running, Do: func() { d.reclaim(t.GetId()) }},
		{Label: kit.T("Model"), Key: "o", Hidden: !all || status == "archived", Do: func() { d.setModel(t) }},
		{Label: kit.T("Workspace"), Key: "w", Hidden: !all || status == "archived", Do: func() { d.setWorkspace(t, "") }},
		{Label: kit.T("Change the result"), Key: "n", Hidden: !all || status != "done", Do: func() { d.record(t) }},
		{Label: kit.T("Estimate"), Key: "t", Hidden: !all || status == "archived" || status == "done",
			Do: func() { d.estimate(&kanbanv1.EstimateRequest{Id: t.GetId()}) }},
		{Label: kit.T("Copy ID"), Key: "y", Hidden: !all, Do: func() { d.env.Copy(t.GetId()) }},
		d.removal(t, leave),
	}
}
