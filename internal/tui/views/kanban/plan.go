package kanban

import (
	"context"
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

// planning is a job for the helper model on tasks in Triage.
type planning int

// Planning kinds.
const (
	planWrite planning = iota // Writes up a task
	planSplit                 // Splits a task into others
)

// title returns the title for a planning kind.
func (p planning) title() string {
	if p == planSplit {
		return kit.T("Split tasks")
	}
	return kit.T("Write up tasks")
}

// plan asks the helper model to write up or split the tasks in a request, and shows each result.
func (d desk) plan(kind planning, request *kanbanv1.PlanRequest) {
	request.Board, request.RequestId = d.board, kit.Or(request.GetRequestId(), uuid.NewString())
	d.env.Task(kit.Task{Title: kind.title(), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The helper model is working"), 0, 0)
		// The titles are read first, because the helper model may change them. Only new tasks are looked up afterwards.
		name := d.titles(ctx)
		call := d.client().Specify
		if kind == planSplit {
			call = d.client().Decompose
		}
		r, err := call(ctx, request)
		if err != nil {
			return err
		}
		for _, o := range r.GetOutcomes() {
			if !o.GetOk() {
				log.Say(style.Warning, kit.T("%s was not changed: %s", name(o.GetTask()), o.GetReason()))
				continue
			}
			log.Say(style.Success, kit.T("%s is done.", name(o.GetTask())))
			if o.GetTitle() != "" {
				log.Line(kit.T("Its new title: %s", o.GetTitle()))
			}
			if len(o.GetChildren()) > 0 {
				log.Line(kit.T("Its new tasks: %s", all(d.titles(ctx), o.GetChildren())))
			}
			if o.GetReason() != "" {
				log.Quiet(o.GetReason())
			}
		}
		if len(r.GetPending()) > 0 {
			log.Line(kit.T("Still running in the background: %s", all(name, r.GetPending())))
		}
		if len(r.GetParked()) > 0 {
			log.Say(style.Warning, kit.T("Skipped because they were imported with a folder from another computer: %s", all(name, r.GetParked())))
		}
		if len(r.GetOutcomes()) == 0 {
			log.Line(r.GetMessage())
		}
		return nil
	}})
}

// planAll asks how to write up or split every task in Triage.
func (d desk) planAll(kind planning) {
	session := d.env.Session().ID
	d.env.Ask(kind.title(), kit.FormProps{
		Message: &kanbanv1.PlanRequest{All: true}, Only: []string{"tenant", "author", "background"}, Yes: kit.T("Start"),
		Labels: map[string]string{"author": kit.T("Changed by"), "background": kit.T("Run in the background")},
		Hints: map[string]string{
			"tenant":     kit.T("Includes only this tenant's tasks. Leave it empty to include every task in Triage."),
			"author":     kit.T("Leave it empty to use this window's profile."),
			"background": kit.T("The server continues on its own and reports the result to the chat's session or to the profile."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*kanbanv1.PlanRequest)
			if request.GetBackground() {
				request.Session = session
			}
			d.plan(kind, request)
			return nil
		},
	})
}

// planTab shows how the board plans its work: who splits tasks, who takes them, and which moves a task can make.
var planTab = component.New(func(c *state.Ctx, d desk) element.Node {
	rules := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.OrchestrationResponse, error) {
		return d.client().Orchestration(ctx, &kanbanv1.OrchestrationRequest{})
	})
	flow := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.WorkflowResponse, error) {
		return d.client().Workflow(ctx, &kanbanv1.WorkflowRequest{})
	})
	edit := kit.Action{Label: kit.T("Edit"), Key: "e", Primary: true, Disabled: !rules.Loaded, Do: func() {
		d.withWho(kit.T("Edit"), func(who []kit.Choice) {
			d.env.Dialog(kit.Dialog{Title: kit.T("How the board plans work"), Width: 84, Body: func(shut func()) element.Node {
				return rulesSheet(rulesProps{desk: d, rules: rules.Value, who: who, shut: shut, saved: rules.Reload})
			}})
		})
	}}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		edit,
		{Label: kit.T("Write up all ideas"), Key: "p", Do: func() { d.planAll(planWrite) }},
		{Label: kit.T("Split all ideas"), Key: "s", Do: func() { d.planAll(planSplit) }},
		{Label: kit.T("All settings"), Key: "o", Do: func() { d.env.Open(kit.SettingsView, "kanban_dispatch") }},
	}},
		component.Col(component.Props{FlexShrink: style.Off}, rulesView(rules)),
		kit.Load(flow, func(r *kanbanv1.WorkflowResponse) element.Node {
			labels := map[string]string{"archived": laneName("archived")}
			for _, l := range r.GetColumns() {
				labels[l.GetKey()] = l.GetLabel()
			}
			lane := func(key string) string { return kit.Or(labels[key], laneName(key)) }
			return kit.Table(kit.TableProps[*kanbanv1.Move]{
				Label: kit.T("Task moves"), Items: r.GetMoves(), Key: (*kanbanv1.Move).GetVerb,
				Columns: []kit.Column[*kanbanv1.Move]{
					{Title: kit.T("Task move"), Width: 18, Text: (*kanbanv1.Move).GetTitle},
					{Title: kit.T("To"), Width: 10, Text: func(m *kanbanv1.Move) string { return lane(m.GetTo()) },
						Tone: func(m *kanbanv1.Move) style.Tone { return laneTone(m.GetTo()) }},
					{Title: kit.T("From"), Width: style.Fr(1), Text: func(m *kanbanv1.Move) string {
						from := make([]string, len(m.GetSources()))
						for i, s := range m.GetSources() {
							from[i] = lane(s)
						}
						return strings.Join(from, ", ")
					}},
					{Title: kit.T("Meaning"), Width: style.Fr(1), Quiet: true, Text: (*kanbanv1.Move).GetAbout},
				},
				OnOpen: func(m *kanbanv1.Move) { d.env.Show(m.GetTitle(), kit.Facts(moveFacts(m, lane)...)) },
			})
		}))
})

// moveFacts returns what a move does and which inputs it takes.
func moveFacts(m *kanbanv1.Move, lane func(string) string) []kit.Fact {
	from := make([]string, len(m.GetSources()))
	for i, s := range m.GetSources() {
		from[i] = lane(s)
	}
	var takes []string
	for _, f := range []struct {
		on   bool
		name string
	}{{m.GetAsks(), m.GetReason()}, {m.GetUntil(), kit.T("Until")}, {len(m.GetKinds()) > 0, kit.T("Waits for")},
		{m.GetResult(), kit.T("Result")}, {m.GetMetadata(), kit.T("Facts")}, {m.GetReviewer(), kit.T("Reviewer")},
		{m.GetDryRun(), kit.T("Only check")}} {
		if f.on {
			takes = append(takes, f.name)
		}
	}
	return []kit.Fact{
		{Label: kit.T("From"), Value: strings.Join(from, ", ")}, {Label: kit.T("To"), Value: lane(m.GetTo())},
		{Label: kit.T("Meaning"), Value: m.GetAbout()},
		{Label: kit.T("Asks for"), Value: kit.Or(strings.Join(takes, ", "), kit.T("Nothing"))},
	}
}

// rulesView shows how the board plans its work.
func rulesView(q kit.Query[*kanbanv1.OrchestrationResponse]) element.Node {
	switch {
	case q.Err != nil:
		return kit.Banner(style.Danger, kit.Said(q.Err))
	case !q.Loaded:
		return kit.Loading("")
	}
	r := q.Value
	// in returns who does something: the configured profile, or the profile that is used instead.
	in := func(set, used string) string {
		if set == used {
			return used
		}
		if set == "" {
			return kit.T("%s, because nobody is set", used)
		}
		return kit.T("%s, because the profile %s does not exist", used, set)
	}
	switched := func(on bool, yes, no string) string {
		if on {
			return yes
		}
		return no
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Splits tasks"), Value: in(r.GetPlanner(), r.GetResolvedPlanner())},
		kit.Fact{Label: kit.T("Takes unassigned tasks"), Value: in(r.GetDefaultAssignee(), r.GetResolvedDefaultAssignee())},
		kit.Fact{Label: kit.T("Ideas in Triage"),
			Value: switched(r.GetAutoDecompose(), kit.T("Are split automatically"), kit.T("Wait until someone splits them"))},
		kit.Fact{Label: kit.T("Tasks created by a split"),
			Value: switched(r.GetAutoPromote(), kit.T("Become ready automatically"), kit.T("Wait until someone promotes them"))},
	)
}

// rulesProps are the props of rulesSheet.
type rulesProps struct {
	desk        desk
	rules       *kanbanv1.OrchestrationResponse
	who         []kit.Choice
	shut, saved func()
}

// rulesSheet changes how the board plans its work.
var rulesSheet = component.New(func(c *state.Ctx, props rulesProps) element.Node {
	d, r := props.desk, props.rules
	planner := state.UseBinding(c, state.Default(r.GetPlanner()))
	taker := state.UseBinding(c, state.Default(r.GetDefaultAssignee()))
	split := state.UseBinding(c, state.Default(r.GetAutoDecompose()))
	promote := state.UseBinding(c, state.Default(r.GetAutoPromote()))
	return sheet(sheetProps{yes: kit.T("Save"), shut: props.shut, fields: []element.Node{
		kit.Quiet(kit.T("This applies to all boards and profiles on the server.")),
		chooseField(kit.T("Splits tasks"), kit.T("The profile that plans how tasks are split."), kit.T("The window's profile"), planner, props.who),
		chooseField(kit.T("Takes unassigned tasks"), kit.T("The profile that takes ready tasks without an assignee."), kit.T("Nobody"), taker, props.who),
		switchField(kit.T("Split ideas automatically"), kit.T("The helper model splits tasks in Triage without being asked."), split),
		switchField(kit.T("Make new tasks ready automatically"), kit.T("Tasks created by a split start without being promoted."), promote),
	}, send: func(ctx context.Context) error {
		who, takes, splits, promotes := planner.Get(), taker.Get(), split.Get(), promote.Get()
		_, err := d.client().Orchestration(ctx, &kanbanv1.OrchestrationRequest{
			Planner: &who, DefaultAssignee: &takes, AutoDecompose: &splits, AutoPromote: &promotes,
		})
		if err == nil {
			props.saved()
		}
		return d.told(kit.T("Saved."), err)
	}})
})
