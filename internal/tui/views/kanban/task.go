package kanban

import (
	"context"
	"path/filepath"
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

// Tab IDs on a task's page.
const (
	partOverview = "overview"
	partComments = "comments"
	partLinks    = "links"
	partFiles    = "files"
	partWorker   = "worker"
	partEvents   = "events"
	partNotices  = "notices"
)

// Tab IDs in the Work tab on a task's page.
const (
	partAttempts = "attempts"
	partLog      = "log"
	partContext  = "context"
)

// taskProps are the props of taskPage.
type taskProps struct {
	desk  desk
	id    string
	tab   string // Tab to start on, which can be a nested tab
	leave func() // Called when the task is deleted
}

// partProps are the props for the tabs on a task's page.
type partProps struct {
	desk     desk
	whole    *kanbanv1.TaskResponse // The task with everything that belongs to it
	happened pulse                  // Changes when something happens on the board
	leave    func()
}

// taskPage is a task's page, which updates as the task changes. Parts of the page open pages for other tasks, so it is set when the
// program starts, because its value cannot depend on itself.
var taskPage component.FC[taskProps]

func init() { taskPage = component.New(renderTask) }

func renderTask(c *state.Ctx, props taskProps) element.Node {
	d := props.desk
	happened := usePulse(c, d)
	whole := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.TaskResponse, error) {
		return d.client().Task(ctx, &kanbanv1.TaskRequest{Board: d.board, Id: props.id})
	}, d.board, props.id, happened)
	return kit.Load(whole, func(r *kanbanv1.TaskResponse) element.Node {
		t := r.GetTask()
		part := partProps{desk: d, whole: r, happened: happened, leave: props.leave}
		tab, inner := props.tab, ""
		if tab == partAttempts || tab == partLog || tab == partContext {
			tab, inner = partWorker, tab
		}
		links := len(r.GetParents()) + len(r.GetChildren())
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0)})},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				component.Box(component.Props{MaxHeight: 2, Overflow: style.OverflowHidden}, kit.Strong(t.GetTitle())),
				kit.Badge(laneName(t.GetStatus()), laneTone(t.GetStatus())),
				kit.Badge(roleName(t.GetRole()), style.Neutral)),
			kit.Tabs(tab,
				kit.Tab{ID: partOverview, Label: kit.T("Overview"), Content: overview(part)},
				kit.Tab{ID: partComments, Label: kit.T("Comments"), Badge: count(len(r.GetComments())), Content: commentsPart(part)},
				kit.Tab{ID: partLinks, Label: kit.T("Links"), Badge: count(links), Content: linksPart(part)},
				kit.Tab{ID: partFiles, Label: kit.T("Files"), Badge: count(len(r.GetAttachments())), Content: filesPart(part)},
				kit.Tab{ID: partWorker, Label: kit.T("Work"), Badge: count(len(r.GetRuns())), Content: kit.Tabs(inner,
					kit.Tab{ID: partAttempts, Label: kit.T("Attempts"), Content: attemptsPart(part)},
					kit.Tab{ID: partLog, Label: kit.T("Log"), Content: logPart(part)},
					kit.Tab{ID: partContext, Label: kit.T("Context"), Content: contextPart(part)},
				)},
				kit.Tab{ID: partEvents, Label: kit.T("Events"),
					Content: eventsTab(eventsProps{desk: d, start: &kanbanv1.WatchEventsRequest{Task: t.GetId()}, alone: true})},
				kit.Tab{ID: partNotices, Label: kit.T("Notices"), Content: noticesTab(noticesProps{desk: d, task: t.GetId()})},
			),
		)
	})
}

// overview shows a task's status and description, with all of its actions.
var overview = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, r, t := props.desk, props.whole, props.whole.GetTask()
	var details, result, summary element.Node
	if t.GetBody() != "" {
		details = kit.Section(kit.T("Details"), prose(t.GetBody()))
	}
	if t.GetResult() != "" {
		result = kit.Section(kit.T("Result"), prose(t.GetResult()))
	}
	if r.GetLatestSummary() != "" && r.GetLatestSummary() != t.GetResult() {
		summary = kit.Section(kit.T("Latest attempt's summary"), prose(r.GetLatestSummary()))
	}
	warnings := make([]element.Node, len(r.GetWarnings()))
	for i, w := range r.GetWarnings() {
		warnings[i] = warningView(warningProps{desk: d, task: t, warning: w})
	}
	var wrong element.Node
	if len(warnings) > 0 {
		wrong = component.Col(component.Props{Gap: 1}, warnings...)
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This task"), Actions: d.taskActions(t, true, props.leave)},
		scroll(
			wrong,
			kit.Facts(standing(r)...), details, result, summary,
			kit.Section(kit.T("Setup"), kit.Facts(setup(r)...)),
		))
})

// standing returns a task's status as facts.
func standing(r *kanbanv1.TaskResponse) []kit.Fact {
	t := r.GetTask()
	works := ""
	if t.GetRun() != 0 {
		works = kit.T("Attempt %d is running, started %s.", t.GetRun(), kit.Ago(at(t.GetStarted())))
		switch {
		case t.GetHere():
			works += " " + kit.T("It runs on this server.")
		case !t.GetLive():
			works += " " + kit.T("Its worker is not running here.")
		}
	}
	waiting := 0
	for _, p := range r.GetParents() {
		if p.GetStatus() != "done" && p.GetStatus() != "archived" {
			waiting++
		}
	}
	waits := ""
	if waiting > 0 {
		waits = kit.N(waiting, "%d unfinished task", "%d unfinished tasks", waiting)
	}
	failures := ""
	if t.GetFailures() > 0 {
		failures = kit.T("%d of %d in a row", t.GetFailures(), r.GetRetries())
	}
	wakes := when(t.GetUntil())
	if wakes == "" && t.GetStatus() == "scheduled" {
		wakes = kit.T("When you unblock it")
	}
	return []kit.Fact{
		{Label: kit.T("Assignee"), Value: kit.Or(t.GetAssignee(), kit.T("Nobody"))},
		{Label: kit.T("Priority"), Value: count(int(t.GetPriority()))},
		{Label: kit.T("Worker"), Value: works, Tone: style.Primary},
		{Label: kit.T("Last heartbeat"), Value: ago(t.GetHeartbeat())},
		{Label: kit.T("Waits for"), Value: waits, Tone: style.Warning},
		{Label: kit.T("Blocked"), Value: blockName(t.GetBlockKind()), Tone: style.Danger},
		{Label: kit.T("Wakes up"), Value: wakes, Tone: style.Warning},
		{Label: kit.T("Failures"), Value: failures, Tone: style.Danger},
		{Label: kit.T("Latest failure"), Value: t.GetLastError(), Tone: style.Danger},
		{Label: kit.T("Created"), Value: strings.TrimSpace(when(t.GetCreated()) + " " + by(t.GetCreatedBy()))},
		{Label: kit.T("Completed"), Value: when(t.GetCompleted())},
	}
}

// by returns text that says who did something.
func by(who string) string {
	if who == "" {
		return ""
	}
	return kit.T("by %s", who)
}

// setup returns a task's configuration as facts. A default value is either marked as a default or left out.
func setup(r *kanbanv1.TaskResponse) []kit.Fact {
	t := r.GetTask()
	limit := kit.T("Blocked after %d failures in a row", r.GetRetries())
	if r.GetRetriesFrom() == "task" {
		limit += ", " + kit.T("set on the task")
	}
	goal := ""
	if t.GetGoal() {
		goal = kit.T("Yes")
		if t.GetGoalTurns() > 0 {
			goal = kit.N(t.GetGoalTurns(), "Yes, for at most %d turn", "Yes, for at most %d turns", t.GetGoalTurns())
		}
	}
	return []kit.Fact{
		{Label: kit.T("Model"), Value: kit.Or(model(t.GetModel(), t.GetProvider()), kit.T("Profile default"))},
		{Label: kit.T("Effort"), Value: t.GetEffort()},
		{Label: kit.T("Workspace"), Value: t.GetWorkspace()},
		{Label: kit.T("Branch"), Value: t.GetBranch()},
		{Label: kit.T("Project"), Value: t.GetProject()},
		{Label: kit.T("May write to"), Value: strings.Join(t.GetWritable(), "\n")},
		{Label: kit.T("Skills"), Value: strings.Join(t.GetSkills(), ", ")},
		{Label: kit.T("Time limit"), Value: seconds(t.GetMaxRuntimeSeconds())},
		{Label: kit.T("Failures"), Value: limit},
		{Label: kit.T("Works until done"), Value: goal},
		{Label: kit.T("Pull request"), Value: t.GetContract()},
		{Label: kit.T("Tenant"), Value: t.GetTenant()},
		{Label: kit.T("Key"), Value: t.GetKey()},
		{Label: kit.T("Created in session"), Value: t.GetSession()},
		{Label: kit.T("ID"), Value: t.GetId()},
	}
}

// commentsPart shows a task's comments, oldest first.
var commentsPart = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, r := props.desk, props.whole
	add := kit.Action{Label: kit.T("Comment"), Key: "a", Primary: true, Do: func() { d.comment(r.GetTask().GetId()) }}
	if len(r.GetComments()) == 0 {
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{add}}, kit.Empty(kit.T("There are no comments on this task.")))
	}
	all := make([]element.Node, len(r.GetComments()))
	for i, m := range r.GetComments() {
		all[i] = kit.Section(kit.T("%s, %s", kit.Or(m.GetAuthor(), "-"), ago(m.GetAt())), prose(m.GetBody()))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{add}},
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}, FollowEnd: true},
			component.Col(component.Props{Gap: 1}, all...)))
})

// link is a link between the page's task and another task.
type link struct {
	task   *kanbanv1.Row
	parent bool // The page's task waits for this task
}

// linksPart shows which tasks a task waits for, and which tasks wait for it.
var linksPart = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, r, me := props.desk, props.whole, props.whole.GetTask()
	var links []link
	linked := map[string]bool{me.GetId(): true}
	for _, t := range r.GetParents() {
		links = append(links, link{t, true})
		linked[t.GetId()] = true
	}
	for _, t := range r.GetChildren() {
		links = append(links, link{t, false})
		linked[t.GetId()] = true
	}
	request := func(other string, parent bool) *kanbanv1.LinkRequest {
		q := &kanbanv1.LinkRequest{Board: d.board, Parent: me.GetId(), Child: other, RequestId: uuid.NewString()}
		if parent {
			q.Parent, q.Child = other, me.GetId()
		}
		return q
	}
	add := func(title string, parent bool) func() {
		return func() {
			d.env.Go(title, func(ctx context.Context) error {
				board, err := d.client().Tasks(ctx, &kanbanv1.TasksRequest{Board: d.board, Archived: false})
				if err != nil {
					return err
				}
				var options []kit.Choice
				for _, t := range board.GetTasks() {
					if !linked[t.GetId()] {
						options = append(options, kit.Choice{Value: t.GetId(), Label: t.GetTitle(), Badge: laneName(t.GetStatus())})
					}
				}
				if len(options) == 0 {
					d.env.Notify(style.Warning, title, kit.T("The board does not have any other task to link."))
					return nil
				}
				d.env.Choose(kit.Choosing{Title: title, Options: options, Pick: func(ctx context.Context, other string) error {
					answer, err := d.client().Link(ctx, request(other, parent))
					return d.told(answer.GetMessage(), err)
				}})
				return nil
			})
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Wait for a task"), Key: "a", Primary: true, Do: add(kit.T("Wait for a task"), true)},
		{Label: kit.T("Make a task wait"), Key: "n", Do: add(kit.T("Make a task wait"), false)},
	}}, kit.Table(kit.TableProps[link]{
		Label: kit.T("Links"), Items: links, Key: func(l link) string { return l.task.GetId() },
		Empty: kit.T("This task does not wait for any other task, and no other task waits for it."),
		Columns: []kit.Column[link]{
			{Title: kit.T("Link"), Width: 14, Quiet: true, Text: func(l link) string {
				if l.parent {
					return kit.T("Waits for")
				}
				return kit.T("Needed by")
			}},
			{Title: kit.T("Task"), Width: style.Fr(1), Text: func(l link) string { return l.task.GetTitle() }},
			{Title: kit.T("State"), Width: 11, Text: func(l link) string { return laneName(l.task.GetStatus()) },
				Tone: func(l link) style.Tone { return laneTone(l.task.GetStatus()) }},
			{Title: kit.T("Assignee"), Width: 14, Text: func(l link) string { return l.task.GetAssignee() }},
		},
		OnOpen: func(l link) { d.openRow(l.task) },
		Actions: func(l link) []kit.Action {
			return []kit.Action{{Label: kit.T("Remove the link"), Key: "d", Tone: style.Danger,
				Confirm: kit.T("Remove the link to %s? The two tasks no longer wait for each other.", l.task.GetTitle()),
				Run: func(ctx context.Context) error {
					answer, err := d.client().Unlink(ctx, request(l.task.GetId(), l.parent))
					return d.told(answer.GetMessage(), err)
				}}}
		},
	}))
})

// filesPart shows a task's files. File contents travel between this computer and the server's computer as bytes.
var filesPart = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, id := props.desk, props.whole.GetTask().GetId()
	send := func(ctx context.Context, m proto.Message) error {
		answer, err := d.client().Attach(ctx, m.(*kanbanv1.AttachRequest))
		return d.told(answer.GetMessage(), err)
	}
	labels := map[string]string{
		"name": kit.T("Name"), "content_type": kit.T("File type"), "author": kit.T("Attached by"), "path": kit.T("Path"),
	}
	hints := map[string]string{
		"name":         kit.T("The file's name on the task."),
		"content_type": kit.T("Optional. The file's media type, such as text/plain."),
		"author":       kit.T("Leave it empty to use this window's profile."),
		"path":         kit.T("The full path to the file on the server's computer."),
	}
	add := kit.Action{Label: kit.T("Attach a file"), Key: "a", Primary: true, Do: func() {
		d.env.PickFile(kit.FilePick{Title: kit.T("Attach a file"), Pick: func(_ context.Context, path string) error {
			content, err := readFile(path)
			if err != nil {
				return err
			}
			d.env.Ask(kit.T("Attach a file"), kit.FormProps{
				Message: &kanbanv1.AttachRequest{Board: d.board, Id: id, Name: filepath.Base(path), Content: content},
				Only:    []string{"name", "content_type", "author"}, Labels: labels, Hints: hints, Yes: kit.T("Attach"), OnSubmit: send,
			})
			return nil
		}})
	}}
	there := kit.Action{Label: kit.T("Attach a file from the server"), Key: "s", Hidden: d.near(), Do: func() {
		d.env.Ask(kit.T("Attach a file from the server"), kit.FormProps{
			Message: &kanbanv1.AttachRequest{Board: d.board, Id: id}, Only: []string{"path", "name", "content_type", "author"},
			Labels: labels, Hints: hints, Yes: kit.T("Attach"), OnSubmit: send,
		})
	}}
	fetch := func(ctx context.Context, a *kanbanv1.Attachment) (*kanbanv1.DownloadResponse, error) {
		return d.client().Download(ctx, &kanbanv1.DownloadRequest{Board: d.board, Attachment: a.GetId()})
	}
	show := func(a *kanbanv1.Attachment) {
		d.env.Go(a.GetName(), func(ctx context.Context) error {
			answer, err := fetch(ctx, a)
			if err != nil {
				return err
			}
			facts := kit.Facts(
				kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(a.GetSize()))},
				kit.Fact{Label: kit.T("File type"), Value: a.GetContentType()},
				kit.Fact{Label: kit.T("Attached"), Value: strings.TrimSpace(when(a.GetAt()) + " " + by(a.GetBy()))},
				kit.Fact{Label: kit.T("On the server"), Value: a.GetPath()})
			d.env.Show(a.GetName(), component.Col(component.Props{Gap: 1}, facts, fileText(a.GetName(), answer.GetContent())))
			return nil
		})
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{add, there}}, kit.Table(kit.TableProps[*kanbanv1.Attachment]{
		Label: kit.T("Files"), Items: props.whole.GetAttachments(), Empty: kit.T("No files are attached to this task."),
		Key: func(a *kanbanv1.Attachment) string { return count(int(a.GetId())) },
		Columns: []kit.Column[*kanbanv1.Attachment]{
			{Title: kit.T("Name"), Width: style.Fr(2), Text: (*kanbanv1.Attachment).GetName},
			{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(a *kanbanv1.Attachment) string { return kit.Size(float64(a.GetSize())) }},
			{Title: kit.T("Attached by"), Width: style.Fr(1), Text: (*kanbanv1.Attachment).GetBy},
			{Title: kit.T("When"), Width: 17, Quiet: true, Text: func(a *kanbanv1.Attachment) string { return kit.Short(at(a.GetAt())) }},
		},
		OnOpen: show,
		Actions: func(a *kanbanv1.Attachment) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Open"), Key: "o", Do: func() { show(a) }},
				{Label: kit.T("Save to this computer"), Key: "k", Run: func(ctx context.Context) error {
					answer, err := fetch(ctx, a)
					if err == nil {
						d.keep(a.GetName(), answer.GetContent())
					}
					return err
				}},
				{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Remove %s from the task? The board's copy is deleted.", a.GetName()),
					Run: func(ctx context.Context) error {
						answer, err := d.client().Detach(ctx, &kanbanv1.DetachRequest{
							Board: d.board, Attachment: a.GetId(), RequestId: uuid.NewString(),
						})
						return d.told(answer.GetMessage(), err)
					}},
			}
		},
	}))
})
