package kanban

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// draft is a task while the user edits it, with every value in its editable form.
type draft struct {
	Title, Body, BodyPath           string
	Assignee, Priority              string
	Triage, Blocked                 bool
	Kind, Path, Branch              string // Workspace
	Project, Writable, Contract     string
	Model, Provider, Effort, Skills string
	Parents                         []string
	Longest, Retries                string
	Goal                            bool
	GoalTurns                       string
	Tenant, Key, CreatedBy          string
	Linked                          bool // Belongs to the chat's session
}

// draftOf returns the draft for changing a task.
func draftOf(t *kanbanv1.Row) draft {
	return draft{Title: t.GetTitle(), Body: t.GetBody(), Priority: strconv.Itoa(int(t.GetPriority())),
		Writable: strings.Join(t.GetWritable(), "\n")}
}

// named returns an error about a field, starting with the field's name.
func named(field string, err error) error {
	return errors.New(field + ": " + err.Error())
}

// change returns the request that updates a task to match the draft. It includes only the values that differ from the old draft.
func (d draft) change(was draft) (*kanbanv1.SaveRequest, error) {
	r := &kanbanv1.SaveRequest{}
	if d.Title != was.Title {
		r.Title = &d.Title
	}
	if d.Body != was.Body {
		r.Body = &d.Body
	}
	if d.Priority != was.Priority {
		n, err := wholeOf(d.Priority)
		if err != nil {
			return nil, named(kit.T("Priority"), err)
		}
		r.Priority = &n
	}
	if d.Writable != was.Writable {
		r.Writable = &kanbanv1.Folders{Folders: lines(d.Writable)}
	}
	return r, nil
}

// create returns the request that creates a new task from the draft.
func (d draft) create(session string) (*kanbanv1.SaveRequest, error) {
	if strings.TrimSpace(d.Title) == "" {
		return nil, errors.New(kit.T("The task needs a title."))
	}
	r := &kanbanv1.SaveRequest{
		Title: &d.Title, Assignee: d.Assignee, Skills: lines(d.Skills), Effort: d.Effort, Triage: d.Triage, Parents: d.Parents,
		Project: d.Project, Workspace: workspaceText(d.Kind, d.Path), Tenant: strings.TrimSpace(d.Tenant), Key: strings.TrimSpace(d.Key),
		Model: strings.TrimSpace(d.Model), Provider: strings.TrimSpace(d.Provider), Contract: strings.TrimSpace(d.Contract), Goal: d.Goal,
		Blocked: d.Blocked, CreatedBy: strings.TrimSpace(d.CreatedBy), BodyPath: strings.TrimSpace(d.BodyPath),
	}
	if d.Body != "" {
		r.Body = &d.Body
	}
	if d.Kind == workWorktree {
		r.Branch = strings.TrimSpace(d.Branch)
	}
	if d.Linked {
		r.Session = session
	}
	if folders := lines(d.Writable); len(folders) > 0 {
		r.Writable = &kanbanv1.Folders{Folders: folders}
	}
	if strings.TrimSpace(d.Priority) != "" {
		n, err := wholeOf(d.Priority)
		if err != nil {
			return nil, named(kit.T("Priority"), err)
		}
		r.Priority = &n
	}
	var err error
	if r.MaxRuntimeSeconds, err = lengthOf(d.Longest); err != nil {
		return nil, named(kit.T("Time limit"), err)
	}
	if r.MaxRetries, err = wholeOf(d.Retries); err != nil {
		return nil, named(kit.T("Failure limit"), err)
	}
	if d.Goal {
		if r.GoalTurns, err = wholeOf(d.GoalTurns); err != nil {
			return nil, named(kit.T("Turn limit"), err)
		}
	}
	return r, nil
}

// editorProps are the props of editor.
type editorProps struct {
	desk   desk
	task   *kanbanv1.Row       // Task to change. Nil creates a new task.
	start  draft               // Initial values for a new task
	done   func(*kanbanv1.Row) // Called with the task after it is saved
	cancel func()              // Called to leave without saving
}

// editor creates a task, or changes a task's text, priority and folders. The task's page has actions for changing everything else.
var editor = component.New(func(c *state.Ctx, props editorProps) element.Node {
	d, env := props.desk, props.desk.env
	creating := props.task == nil
	was := state.UseMemo(c, func() draft {
		if creating {
			return props.start
		}
		return draftOf(props.task)
	}, state.OnMount)
	form := state.UseBinding(c, state.Default(was))
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	session := kit.UseSession(c)
	board := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.TasksResponse, error) {
		return d.client().Tasks(ctx, &kanbanv1.TasksRequest{Board: d.board})
	}, d.board)
	skills := kit.UseQuery(c, func(ctx context.Context) (*skillsv1.ListResponse, error) {
		if !creating {
			return nil, nil
		}
		return skillsv1connect.NewSkillsServiceClient(env.Conn()).List(ctx, &skillsv1.ListRequest{})
	})
	// Only an editor that is still open calls done after a save. If the user has already left it, there is nothing to close.
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)
	now := form.Get()

	save := kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy, Do: func() {
		var request *kanbanv1.SaveRequest
		var err error
		if creating {
			request, err = now.create(session.ID)
		} else {
			request, err = now.change(was)
		}
		if err != nil {
			setFailed(err.Error())
			return
		}
		request.Board, request.Id, request.RequestId = d.board, props.task.GetId(), uuid.NewString()
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := d.client().Save(env.Life(), request)
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			_ = d.told(answer.GetMessage(), nil)
			if shows.Load() {
				props.done(answer.GetTask())
			}
		}()
	}}
	if creating {
		save.Label = kit.T("Create task")
	}
	guess := kit.Action{Label: kit.T("Estimate"), Key: "ctrl+t", Global: true, Disabled: strings.TrimSpace(now.Title) == "", Do: func() {
		d.estimate(&kanbanv1.EstimateRequest{Title: now.Title, Body: now.Body})
	}}
	cancel := kit.Action{Label: kit.T("Cancel"), Do: props.cancel}
	if changed, err := now.change(was); err != nil || len(kit.JSON(changed)) > len("{}") {
		cancel.Confirm = kit.T("Leave the editor? Your changes are not saved.")
	}
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	at := fields{form: form, desk: d, board: board.Value, skills: skills.Value.GetSkills(), session: session.ID}
	content := scroll(append(at.text(false), at.access(false)...)...)
	if creating {
		content = kit.Tabs("",
			kit.Tab{ID: "task", Label: kit.T("Task"), Content: scroll(at.text(true)...)},
			kit.Tab{ID: "place", Label: kit.T("Workspace"), Content: scroll(at.place()...)},
			kit.Tab{ID: "model", Label: kit.T("Model"), Content: scroll(at.model()...)},
			kit.Tab{ID: "order", Label: kit.T("Order"), Content: scroll(at.order()...)},
			kit.Tab{ID: "limits", Label: kit.T("Limits"), Content: scroll(at.limits()...)},
		)
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Task editor"), Actions: []kit.Action{save, guess, cancel}},
		status, component.Col(component.Props{Key: "fields", Style: kit.Fill}, content))
})

// fields builds the editor's controls.
type fields struct {
	form    state.Binding[draft]
	desk    desk
	board   *kanbanv1.TasksResponse // The board with its tasks, or nil while it loads
	skills  []*skillsv1.Skill
	session string // The chat's session, if any
}

// text returns the controls for describing the task.
func (f fields) text(creating bool) []element.Node {
	all := []element.Node{
		textField(kit.T("Title"), "", "", f.form.Field(func(d *draft) *string { return &d.Title })),
		linesField(kit.T("Details"), kit.T("Describe the work and how to tell when it is done. The worker only knows what you write here."), "", 5,
			f.form.Field(func(d *draft) *string { return &d.Body })),
		textField(kit.T("Priority"), kit.T("Tasks with higher numbers go first."), "0", f.form.Field(func(d *draft) *string { return &d.Priority })),
	}
	if !creating {
		return all
	}
	who := make([]kit.Choice, len(f.board.GetAssignees()))
	for i, name := range f.board.GetAssignees() {
		who[i] = kit.Choice{Value: name}
	}
	return append(all,
		chooseField(kit.T("Assignee"), kit.T("This profile's worker takes the task."), kit.T("Nobody"),
			f.form.Field(func(d *draft) *string { return &d.Assignee }), who),
		switchField(kit.T("Only an idea"), kit.T("The task goes to Triage, where the helper model can write it up or split it."),
			f.form.Field(func(d *draft) *bool { return &d.Triage })),
	)
}

// place returns the controls for the task's project and workspace.
func (f fields) place() []element.Node {
	projects := append([]kit.Choice{{Value: "none", Label: kit.T("No project")}}, projectChoices(f.board.GetProjects())...)
	usual := kit.T("Board default")
	if name := f.board.GetProjectName(); name != "" {
		usual = kit.T("Board default (%s)", name)
	}
	all := []element.Node{chooseField(kit.T("Project"), kit.T("The task's project."), usual,
		f.form.Field(func(d *draft) *string { return &d.Project }), projects)}
	all = append(all, f.desk.workspaceFields(kit.T("Board or project default"),
		f.form.Field(func(d *draft) *string { return &d.Kind }), f.form.Field(func(d *draft) *string { return &d.Path }),
		f.form.Field(func(d *draft) *string { return &d.Branch }))...)
	return append(all, f.access(true)...)
}

// access returns the controls for the worker's writable folders.
func (f fields) access(creating bool) []element.Node {
	hint := kit.T("Folders on the server's computer that the worker may write to without asking, in addition to its workspace.")
	if creating {
		hint += " " + kit.T("Leave it empty to use the board's folders.")
	}
	return []element.Node{f.desk.foldersField(kit.T("May write to"), hint, f.form.Field(func(d *draft) *string { return &d.Writable }))}
}

// model returns the controls for the worker's model and skills.
func (f fields) model() []element.Node {
	all := f.desk.modelFields(f.form.Field(func(d *draft) *string { return &d.Model }),
		f.form.Field(func(d *draft) *string { return &d.Provider }), f.form.Field(func(d *draft) *string { return &d.Effort }))
	value := f.form.Field(func(d *draft) *string { return &d.Skills })
	known := make([]kit.Choice, len(f.skills))
	for i, s := range f.skills {
		known[i] = kit.Choice{Value: s.GetName(), About: s.GetDescription()}
	}
	return append(all, component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 6, TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Skills"), Style: kit.Fill}, Hint: kit.T("The worker loads these skills."), Value: value,
			},
			Placeholder: kit.T("One per line"),
		}}),
		component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.T("Add"), Tooltip: kit.T("Skills"), Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
			Listeners: kit.OnClick(func() {
				f.desk.env.Choose(kit.Choosing{Title: kit.T("Skills"), Options: known, Custom: true, Pick: func(_ context.Context, name string) error {
					value.Update(func(now string) string { return addLine(now, name) })
					return nil
				}})
			}),
		}}),
	))
}

// order returns the controls for the task's dependencies and for keeping tasks apart.
func (f fields) order() []element.Node {
	parents := f.form.Field(func(d *draft) *[]string { return &d.Parents })
	var options []component.Choice[string]
	known := map[string]bool{}
	for _, t := range f.board.GetTasks() {
		known[t.GetId()] = true
		options = append(options, component.Choice[string]{
			Item: component.Item{ID: t.GetId(), Label: t.GetTitle(), Badge: laneName(t.GetStatus())}, Value: t.GetId(),
		})
	}
	for _, id := range parents.Get() {
		if !known[id] {
			options = append(options, component.Choice[string]{Item: component.Item{Label: id}, Value: id})
		}
	}
	var waits element.Node = kit.Quiet(kit.T("When the board has other tasks, this task can wait for them."))
	if len(options) > 0 {
		waits = component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: kit.T("Waits for"), Style: style.Style{MaxHeight: 10}},
				Hint:  kit.T("The task starts once these are done."), Value: parents,
			},
			Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 8}},
		})
	}
	all := []element.Node{waits,
		switchField(kit.T("Start blocked"), kit.T("The task stays in Blocked until you unblock it."), f.form.Field(func(d *draft) *bool { return &d.Blocked })),
	}
	if f.session != "" {
		all = append(all, switchField(kit.T("Belongs to this chat"), kit.T("Records that the task comes from the chat's session."),
			f.form.Field(func(d *draft) *bool { return &d.Linked })))
	}
	return append(all,
		textField(kit.T("Tenant"), kit.T("A name that separates tasks for different customers or purposes."), "",
			f.form.Field(func(d *draft) *string { return &d.Tenant })),
		textField(kit.T("Created by"), kit.T("Leave it empty to use this window's profile."), "", f.form.Field(func(d *draft) *string { return &d.CreatedBy })),
		textField(kit.T("Key"), kit.T("While a task with this key is open, a second task with the same key is not created."), "", f.form.Field(func(d *draft) *string { return &d.Key })),
		textField(kit.T("Details from a file"), kit.T("The full path to a text file on the server's computer, to use instead of the Details field."), "",
			f.form.Field(func(d *draft) *string { return &d.BodyPath })),
	)
}

// limits returns the controls for how long the task may take and when it counts as done.
func (f fields) limits() []element.Node {
	all := []element.Node{
		textField(kit.T("Time limit"), kit.T("An attempt is stopped after this time. Leave it empty for no limit."), "30m",
			f.form.Field(func(d *draft) *string { return &d.Longest })),
		textField(kit.T("Failure limit"), kit.T("The task is blocked after this many failures in a row. Leave it empty to use the value from the settings."), "",
			f.form.Field(func(d *draft) *string { return &d.Retries })),
		textField(kit.T("Pull request"), kit.T("The pull request that the task needs before it is done: OWNER/REPO, a link to a pull request, or local-only to finish without a pull request."), "",
			f.form.Field(func(d *draft) *string { return &d.Contract })),
		switchField(kit.T("Work until done"), kit.T("The worker continues turn after turn until a judge decides that the task is done."),
			f.form.Field(func(d *draft) *bool { return &d.Goal })),
	}
	if f.form.Get().Goal {
		all = append(all, textField(kit.T("Turn limit"), kit.T("Leave it empty for no limit."), "", f.form.Field(func(d *draft) *string { return &d.GoalTurns })))
	}
	return all
}
