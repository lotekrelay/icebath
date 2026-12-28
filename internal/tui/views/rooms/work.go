package rooms

import (
	"context"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// workTab shows a room's activity: the items that need the user's decision, and the unfinished replies.
var workTab = component.New(func(c *state.Ctx, props *followed) element.Node {
	env := kit.Use(c)
	r := props.room
	known := castOf(r.GetMembers(), props.events)
	var problem element.Node
	if said := r.GetStatus().GetError(); said != "" {
		problem = kit.Banner(style.Danger, sentence(said))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Hosts and their work"), Key: "h", Do: func() { env.Push(kit.T("Hosts of %s", r.GetName()), hosting(r)) }},
	}},
		problem,
		kit.Section(kit.T("Waiting for you"), focused(kit.Table(kit.TableProps[waiting]{
			Label: kit.T("Waiting for you"), Items: waitingFor(r), Key: waiting.key, Rows: 6,
			Empty: kit.T("Nothing is waiting for you."),
			Columns: []kit.Column[waiting]{
				{Title: kit.T("Request"), Width: style.Fr(1), Text: func(w waiting) string { return w.title(known) }},
				{Title: kit.T("Details"), Width: style.Fr(1), Quiet: true, Text: func(w waiting) string { return kit.Or(w.approval.GetCommand(), w.why()) }},
				{Title: kit.T("Since"), Width: 14, Quiet: true, Text: func(w waiting) string {
					if w.approval != nil {
						return short(w.approval.GetAsked())
					}
					return short(w.pending.GetSince())
				}},
			},
			OnOpen: func(w waiting) {
				if w.approval != nil {
					env.Show(w.title(known), kit.DetailOf(w.approval))
					return
				}
				env.Show(w.title(known), kit.DetailOf(w.pending))
			},
			Actions: func(w waiting) []kit.Action {
				if !live(r) {
					return nil
				}
				return w.actions(env, r, known)
			},
		}))),
		kit.Section(kit.T("Replies"), kit.Table(kit.TableProps[*roomsv1.Task]{
			Label: kit.T("Replies"), Items: r.GetStatus().GetTasks(), Key: (*roomsv1.Task).GetId, Rows: 8, NoSort: true,
			Empty: kit.T("No replies are running or queued."),
			Columns: []kit.Column[*roomsv1.Task]{
				{Title: kit.T("Member"), Width: style.Fr(2), Text: func(t *roomsv1.Task) string { return known.name(t.GetMember()) }},
				{Title: kit.T("Status"), Width: 11, Text: func(t *roomsv1.Task) string { said, _ := taskWords(t.GetStatus()); return said },
					Tone: func(t *roomsv1.Task) style.Tone { _, tone := taskWords(t.GetStatus()); return tone }},
				{Title: kit.T("Tool"), Width: style.Fr(1), Text: (*roomsv1.Task).GetTool},
				{Title: kit.T("Round"), Width: 7, Align: style.End, Text: func(t *roomsv1.Task) string { return kit.Number(t.GetRound() + 1) }},
				{Title: kit.T("Try"), Width: 5, Align: style.End, Text: func(t *roomsv1.Task) string { return kit.Number(t.GetGeneration()) }},
				{Title: kit.T("Last active"), Width: 14, Quiet: true, Text: func(t *roomsv1.Task) string {
					return kit.Or(short(t.GetProgressed()), short(t.GetUpdated()))
				}},
			},
			OnOpen: func(t *roomsv1.Task) { env.Show(kit.T("%s's reply", known.name(t.GetMember())), kit.DetailOf(t)) },
		})),
	)
})

// hosting shows the icebaths that have hosted a room and the last work report from each of them.
var hosting = component.New(func(c *state.Ctx, r *roomsv1.Room) element.Node {
	env := kit.Use(c)
	known := castOf(r.GetMembers(), nil)
	read := kit.UseQuery(c, func(ctx context.Context) (*roomsv1.WorkResponse, error) {
		return service(env).Work(ctx, &roomsv1.WorkRequest{Room: r.GetId()})
	}, r.GetId())
	return kit.Body(kit.BodyProps{
		About:   kit.T("A room has one host at a time. A new epoch begins each time the host changes."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: read.Reload}},
	}, kit.Load(read, func(w *roomsv1.WorkResponse) element.Node {
		return column(
			kit.Section(kit.T("Hosts"), kit.Table(kit.TableProps[*roomsv1.Span]{
				Label: kit.T("Hosts"), Items: w.GetSpans(), Key: func(s *roomsv1.Span) string { return kit.Number(s.GetEpoch()) }, Rows: 5, NoSort: true,
				Columns: []kit.Column[*roomsv1.Span]{
					{Title: kit.T("Epoch"), Width: 7, Align: style.End, Text: func(s *roomsv1.Span) string { return kit.Number(s.GetEpoch()) }},
					{Title: kit.T("Installation"), Width: style.Fr(2), Text: (*roomsv1.Span).GetAuthority},
					{Title: kit.T("From event"), Width: 12, Align: style.End, Text: func(s *roomsv1.Span) string { return kit.Number(s.GetFrom()) }},
				},
			})),
			kit.Section(kit.T("Reported work"), kit.Table(kit.TableProps[*roomsv1.Evidence]{
				Label: kit.T("Reported work"), Items: w.GetRecords(), Rows: 8, NoSort: true,
				Key:   func(e *roomsv1.Evidence) string { return e.GetAuthority() + "/" + kit.Number(e.GetEpoch()) },
				Empty: kit.T("No host has reported its work yet."),
				Columns: []kit.Column[*roomsv1.Evidence]{
					{Title: kit.T("Epoch"), Width: 7, Align: style.End, Text: func(e *roomsv1.Evidence) string { return kit.Number(e.GetEpoch()) }},
					{Title: kit.T("Installation"), Width: style.Fr(2), Text: (*roomsv1.Evidence).GetAuthority},
					{Title: kit.T("Open replies"), Width: 13, Align: style.End, Text: func(e *roomsv1.Evidence) string { return kit.Number(len(e.GetTasks())) }},
					{Title: kit.T("Up to event"), Width: 12, Align: style.End, Text: func(e *roomsv1.Evidence) string { return kit.Number(e.GetThrough()) }},
					{Title: kit.T("Reported"), Width: 14, Quiet: true, Text: func(e *roomsv1.Evidence) string { return short(e.GetCaptured()) }},
				},
				OnOpen: func(e *roomsv1.Evidence) { env.Show(kit.T("Work at epoch %d", e.GetEpoch()), report(e, known)) },
			})),
		)
	}))
})

// report shows a host's report about its work.
func report(e *roomsv1.Evidence, known cast) element.Node {
	if e == nil {
		return kit.Quiet(kit.T("The host has not reported its work yet."))
	}
	stopped := ""
	if e.GetStopSeq() > 0 {
		stopped = kit.T("At event %d", e.GetStopSeq())
	}
	parts := []element.Node{kit.Facts(
		kit.Fact{Label: kit.T("Installation"), Value: e.GetAuthority()},
		kit.Fact{Label: kit.T("Reported"), Value: when(e.GetCaptured())},
		kit.Fact{Label: kit.T("Up to event"), Value: kit.Number(e.GetThrough())},
		kit.Fact{Label: kit.T("Last stop"), Value: stopped, Hint: e.GetStop()},
		kit.Fact{Label: kit.T("Incomplete"), Value: e.GetPartialWords(), Tone: style.Warning},
	)}
	for _, said := range e.GetLimits() {
		parts = append(parts, kit.Quiet(said))
	}
	replies := make([]kit.Fact, len(e.GetTasks()))
	for i, t := range e.GetTasks() {
		said, tone := taskWords(t.GetStatus())
		replies[i] = kit.Fact{Label: known.name(t.GetMember()), Tone: tone,
			Value: kit.T("%s, by %s, attempt %d, to event %d", said, t.GetAnswers(), t.GetGeneration(), t.GetSource())}
	}
	if len(replies) > 0 {
		parts = append(parts, kit.Section(kit.T("Open replies"), kit.Facts(replies...)))
	}
	runs := make([]kit.Fact, len(e.GetRuns()))
	for i, run := range e.GetRuns() {
		runs[i] = kit.Fact{Label: known.name(run.GetMember()),
			Value: kit.T("Run %s by %s at %s, attempt %d", run.GetRun(), run.GetProfile(), run.GetInstallation(), run.GetGeneration())}
	}
	if len(runs) > 0 {
		parts = append(parts, kit.Section(kit.T("Runs on peers"), kit.Facts(runs...)))
	}
	return component.Col(component.Props{Gap: 1}, parts...)
}
