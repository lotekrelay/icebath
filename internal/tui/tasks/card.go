package tasks

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	icebath "github.com/lotekrelay/icebath-server/v2"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type cardProps struct {
	desk
	id string
}

// cardPage is one card in place of the board: what it waits for and the answer to that, what happened to it, and what its worker does now.
var cardPage = component.New(func(c *state.Ctx, p cardProps) element.Node {
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.TaskResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Task(ctx, &kanbanv1.TaskRequest{Board: p.slug, Id: p.id})
	}, p.slug, p.id)
	useAgain(c, p.rev, now.Reload)
	state.UseInterval(c, readEvery, now.Reload)
	return ui.Show(now, func(t *kanbanv1.TaskResponse) element.Node { return cardView(cardViewProps{p.desk, t, now.Reload}) })
})

type cardViewProps struct {
	d     desk
	t     *kanbanv1.TaskResponse
	again func()
}

// worked is the attempt whose conversation is worth opening: the one that runs, or the newest that had one.
func worked(t *kanbanv1.TaskResponse) *kanbanv1.Run {
	for _, run := range slices.Backward(t.GetRuns()) {
		if run.GetSession() != "" {
			return run
		}
	}
	return nil
}

var cardView = component.New(func(c *state.Ctx, p cardViewProps) element.Node {
	here := state.Use(c, ui.Here)
	nav, words, t, row := state.Use(c, shell.Current), link.Words(c), p.t, p.t.GetTask()
	whole, buttons := state.UseRef[*element.Host](c, nil), state.UseRef(c, element.FragmentHandle{})
	answer, comment := state.UseRef(c, component.TextHandle{}), state.UseRef(c, component.TextHandle{})
	asks := row.GetBlockKind() == needsInput && (row.GetStatus() == statusBlocked || row.GetStatus() == statusTriage)
	ui.UseArrival(c, func() ui.Target {
		if asks {
			return answer.Current
		}
		return first{whole.Current, buttons.Current}
	})
	commands := p.d.commands(t)
	if run := worked(t); run != nil {
		commands = append(commands, ui.Can("Open its conversation", "o", func() { nav.Chat(run.GetProfile(), run.GetSession()) }))
	}
	commands = append(commands, ui.Can("Comment", "c", func() { here.Claim(); comment.Current.Focus() }), ui.Can("Edit", "e", func() { p.d.open(sheet{kind: sheetEdit, task: t}) }),
		ui.Can("More", "x", func() { p.d.open(sheet{kind: sheetMore, task: t}) }))
	ui.UseCommands(c, commands...)

	at, word := standing(words, row)
	column := p.d.label(row.GetStatus())
	if word = cmp.Or(word, column); strings.HasPrefix(word, column) {
		column = "" // The status says it.
	}
	var reply element.Node
	if asks {
		reply = answering(answerProps{p.d, t, answer, p.again})
	}
	left := []element.Node{why(whyProps{p.d, t}), live(liveProps{p.d, t}), body(row)}
	about := []element.Node{facts(words, p.d, t), around(p.d, t)}
	right := []element.Node{timeline(lineProps{p.d, t})}
	return component.Col(ui.Filling(component.Props{Ref: whole, Gap: 1}),
		component.Col(component.Props{FlexShrink: style.Off}, ui.Title(flat(row.GetTitle()), style.Style{MaxHeight: 2}),
			component.Row(component.Props{Gap: 2, FlexWrap: style.On, RowGap: style.Zero}, ui.Status(at, word), ui.Quiet(strings.Join(some(column, assigned(row), row.GetId()), " · "), ui.Line))),
		element.FragmentWithRef(buttons, ui.Buttons(false, commands...)), reply,
		component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
			if size.W < 110 {
				return scrolled("The card", slices.Concat(left, right, about)...)
			}
			return component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}), scrolled("The card", slices.Concat(left, about)...), scrolled("What happened", right...))
		}),
		commenting(commentProps{p.d, row.GetId(), comment, p.again}))
})

func assigned(t *kanbanv1.Row) string {
	if t.GetAssignee() == "" {
		return "no assignee"
	}
	return "@" + flat(t.GetAssignee())
}

// scrolled is a part of a page that scrolls by itself.
func scrolled(label string, parts ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Label: label, Style: ui.Fill}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...))
}

// first puts the focus on the first of some buttons.
type first struct {
	*element.Host
	buttons element.FragmentHandle
}

func (f first) Focus() { f.buttons.Focus() }

type answerProps struct {
	d     desk
	t     *kanbanv1.TaskResponse
	field *state.RefObject[component.TextHandle]
	again func()
}

// answering shows what a card asks and takes the answer right there, which sends the card back to work.
var answering = component.New(func(c *state.Ctx, p answerProps) element.Node {
	row := p.t.GetTask()
	i := slices.IndexFunc(p.t.GetMoves(), func(m *kanbanv1.Move) bool { return m.GetVerb() == "unblock" })
	label, yes := "Answer", "Answer it"
	if i >= 0 {
		label = cmp.Or(p.t.GetMoves()[i].GetReason(), label)
	}
	tell := useComment(c, p.d.slug, row.GetId(), p.again)
	return component.Form(component.FormProps[string]{Action: func(ctx context.Context, text string) error {
		if i < 0 {
			return tell.Submit(ctx, text) // It is in Triage after it asked again and again, and the planner reads the comments.
		}
		return p.d.acts.move.Submit(ctx, taking{form: true, board: p.d.slug, id: row.GetId(), verb: "unblock", reason: strings.TrimSpace(text)})
	}, Render: func(text state.Binding[string]) element.Node {
		return component.Col(component.Props{FlexShrink: style.Off}, ui.Status(ui.Attention, cmp.Or(safe(question(p.t)), "It needs an answer, and did not say to what.")),
			component.Row(component.Props{Gap: 1, AlignItems: style.End}, component.Input(component.InputProps{TextField: component.TextField{Ref: p.field, Field: component.Field[string]{
				Props: component.Props{Label: label, Style: ui.Fill}, Required: true, Value: text}}}), send(sendProps{label: yes})))
	}})
})

// useComment is a hook that writes a comment on a card and reads the card again.
func useComment(c *state.Ctx, slug, id string, again func()) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Comment", Done: func(string, link.Outcome) { again() }, Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
		_, err := kanbanv1connect.NewKanbanServiceClient(conn).Comment(ctx, &kanbanv1.CommentRequest{Board: slug, Id: id, Text: strings.TrimSpace(text), RequestId: request()})
		return link.Outcome{}, err
	}})
}

type commentProps struct {
	d     desk
	id    string
	field *state.RefObject[component.TextHandle]
	again func()
}

// commenting writes a comment on a card. Its worker reads it, also while it works.
var commenting = component.New(func(c *state.Ctx, p commentProps) element.Node {
	add := useComment(c, p.d.slug, p.id, p.again)
	return component.Form(component.FormProps[string]{Action: add.Submit, Render: func(text state.Binding[string]) element.Node {
		return component.Input(component.InputProps{TextField: component.TextField{Ref: p.field, Placeholder: "Write a comment. The worker reads it.", Field: component.Field[string]{Props: component.Props{Label: "Comment"}, Value: text}}})
	}})
})

type whyProps struct {
	d desk
	t *kanbanv1.TaskResponse
}

// why says what keeps a card from being done: why it does not start in the server's words, what it waits for, and what is wrong with it,
// each with what helps.
var why = component.New(func(c *state.Ctx, p whyProps) element.Node {
	nav, words, row := state.Use(c, shell.Current), link.Words(c), p.t.GetTask()
	idle := row.GetStatus() == statusReady && !row.GetLive()
	// The server says why ready cards wait for each assignee among the cards that are listed, so only those like this one are.
	waits := link.Load(c, func(ctx context.Context, conn link.Conn) ([]string, error) {
		if !idle {
			return nil, nil
		}
		got, err := kanbanv1connect.NewKanbanServiceClient(conn).Tasks(ctx, &kanbanv1.TasksRequest{Board: p.d.slug, Status: statusReady, Assignee: row.GetAssignee()})
		return append(got.GetWaits(), some(got.GetStuck())...), err
	}, p.d.slug, row.GetId(), idle, row.GetAssignee())
	state.UseInterval(c, readEvery, waits.Reload)
	var parts []element.Node
	add := func(at ui.State, text string) { parts = append(parts, ui.Status(at, text)) }
	all, _ := waits.Value()
	for _, why := range all {
		add(ui.Attention, safe(why))
	}
	switch {
	case idle && waits.Phase() == link.Broken:
		add(ui.Failed, "The server did not say why it waits. "+link.Sentence(waits.Err()))
	case idle && len(all) == 0 && waits.Phase() == link.Ready && row.GetAssignee() != "":
		add(ui.Plain, "It starts at the next look at the board. g on the board starts it now.")
	case row.GetStatus() == statusBlocked && row.GetBlockKind() != needsInput:
		if text := question(p.t); text != "" {
			add(ui.Attention, safe(text))
		}
	}
	for _, parent := range p.t.GetParents() {
		if s := parent.GetStatus(); s != statusDone && s != statusArchived {
			add(ui.Off, "Waits for “"+flat(parent.GetTitle())+"”, which is "+strings.ToLower(cmp.Or(p.d.label(s), s))+".")
		}
	}
	if row.GetLastError() != "" && row.GetFailures() > 0 {
		limit := ""
		if n := p.t.GetRetries(); n > 0 {
			limit = fmt.Sprintf(" It is blocked after %d in a row.", n)
		}
		add(ui.Failed, sentence(words, safe(row.GetLastError()))+limit)
	}
	for _, w := range p.t.GetWarnings() {
		at := ui.Attention
		if w.GetSeverity() != "warning" {
			at = ui.Failed
		}
		var helps []ui.Command
		for _, a := range w.GetActions() {
			if run := p.d.remedy(nav, p.t, a); run != nil {
				helps = append(helps, ui.Can(a.GetLabel(), "", run))
			}
		}
		parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, flat(w.GetTitle())), component.Col(component.Props{Padding: style.Edges{Left: 2}},
			ui.Quiet(safe(w.GetDetail()), ui.Prose), ui.Buttons(false, helps...))))
	}
	if len(parts) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, parts...)
})

// remedy returns what an action the server suggests does here, and nil for one this client has no way to do.
func (d desk) remedy(nav shell.Nav, t *kanbanv1.TaskResponse, a *kanbanv1.Action) func() {
	switch {
	case a.GetKind() == "reclaim":
		return func() { d.acts.stop.Run(cardOf(d.slug, t.GetTask())) }
	case a.GetKind() == "reassign":
		return func() { d.open(sheet{kind: sheetAssign, task: t}) }
	case a.GetKind() == "workspace":
		return func() { d.open(sheet{kind: sheetWorkspace, task: t}) }
	case a.GetSlash() != "":
		return func() { nav.Say(a.GetSlash()) }
	case a.GetCommand() != "":
		return func() { nav.Say("/kanban " + strings.TrimPrefix(a.GetCommand(), "/kanban ")) }
	}
	return nil
}

type liveProps struct {
	d desk
	t *kanbanv1.TaskResponse
}

// live follows the worker of a card: whether it is there, what it does this moment, and the end of what it wrote.
var live = component.New(func(c *state.Ctx, p liveProps) element.Node {
	l, words, row := state.Use(c, link.Current), link.Words(c), p.t.GetTask()
	run, on, attempts := row.GetRun(), row.GetLive(), len(p.t.GetRuns())
	seen := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.InspectResponse, error) {
		if run == 0 || !on {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Inspect(ctx, &kanbanv1.RunRequest{Board: p.d.slug, Run: run})
	}, p.d.slug, run, on)
	tail := link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
		if attempts == 0 {
			return "", nil
		}
		return logged(p.d.slug, row.GetId(), 4<<10)(ctx, conn)
	}, p.d.slug, row.GetId(), attempts, on)
	state.UseInterval(c, 2*time.Second, func() {
		if on {
			seen.Reload()
			tail.Reload()
		}
	})
	ongoing := state.Use(c, l.Ongoing())
	text, _ := tail.Value()
	at, _ := seen.Value()
	var how element.Node
	if on && at != nil {
		how = ui.Status(ui.Working, doing(words, at, ongoing))
		if !at.GetAlive() {
			how = ui.Status(ui.Attention, sentence(words, cmp.Or(at.GetReason(), "The worker does not answer")))
		}
	}
	var wrote, broken element.Node
	if lines := linesOf(text); len(lines) > 0 {
		lines = lines[max(len(lines)-8, 0):]
		wrote = component.Col(component.Props{}, element.Each(lines, func(string) string { return "" }, func(i int, line string) element.Node {
			return ui.Quiet(safe(line), ui.Line).(*element.Element).Key(strconv.Itoa(i))
		}))
	}
	if tail.Phase() == link.Broken {
		broken = ui.Status(ui.Failed, "The log could not be read. "+link.Sentence(tail.Err()))
	}
	title := "The end of its log"
	if on {
		title = "What its worker does"
	}
	return section(title, how, wrote, broken)
})

// doing says what a worker does this moment.
func doing(words *lang.Language, at *kanbanv1.InspectResponse, ongoing []*agentv1.LiveSession) string {
	said := []string{"Works for " + words.Span(time.Duration(at.GetRuntimeSeconds())*time.Second)}
	if n := at.GetTurns(); n > 0 {
		said = append(said, "turn "+words.Number(n))
	}
	for _, s := range ongoing {
		switch {
		case s.GetSessionId() != at.GetSession():
		case s.GetWaiting():
			said = append(said, "waits for you in its conversation")
		case s.GetActivity() != "":
			said = append(said, flat(s.GetActivity()))
		}
	}
	if at.GetHeartbeat() != nil {
		said = append(said, "last sign "+words.Ago(time.Duration(at.GetHeartbeatAgeSeconds())*time.Second))
	}
	return strings.Join(said, ", ") + "."
}

// body shows the details of a card as they were written.
func body(t *kanbanv1.Row) element.Node {
	if strings.TrimSpace(t.GetBody()) == "" {
		return nil
	}
	return section("Details", written(t.GetBody()))
}

// written shows text a person or a model wrote. A link in it opens once the person chose it.
var written = component.New(func(c *state.Ctx, text string) element.Node {
	l := state.Use(c, link.Current)
	return component.Markdown(component.MarkdownProps{Content: safe(text), OnLinkClick: l.Follow, Props: component.Props{Style: style.Style{MaxWidth: 88}}})
})

func facts(words *lang.Language, d desk, t *kanbanv1.TaskResponse) element.Node {
	row := t.GetTask()
	var all []ui.Fact
	add := func(label, value string, notes ...string) {
		if value = strings.TrimSpace(value); value != "" {
			all = append(all, ui.Fact{Label: label, Value: value, Notes: some(notes...)})
		}
	}
	if row.GetPriority() != 0 {
		add("Priority", words.Number(row.GetPriority()))
	}
	add("Project", flat(row.GetProject()))
	add("Result", safe(row.GetResult()))
	add("Works in", flat(cmp.Or(row.GetWorkspacePath(), row.GetWorkspaceKind())))
	add("Branch", flat(row.GetBranch()))
	add("Model", flat(strings.Join(some(row.GetModel(), row.GetProvider(), row.GetEffort()), ", ")))
	if row.GetGoal() {
		add("Goes on", "until a judge says it is done")
	}
	if row.GetContract() != "local-only" { // The card ends without a pull request, as most do.
		add("Pull request", flat(row.GetContract()))
	}
	if n := row.GetMaxRuntimeSeconds(); n > 0 {
		add("May take", words.Span(time.Duration(n)*time.Second))
	}
	for i, folder := range row.GetWritable() {
		add(map[bool]string{true: "May change", false: " "}[i == 0], flat(folder))
	}
	add("Written", ago(words, row.GetCreated()), map[bool]string{true: "by " + flat(row.GetCreatedBy())}[row.GetCreatedBy() != ""])
	return section("About it", ui.Sheet(all...))
}

// around lists the cards a card is tied to, and its files.
func around(d desk, t *kanbanv1.TaskResponse) element.Node {
	line := func(row *kanbanv1.Row) element.Node {
		at := map[string]ui.State{statusDone: ui.Good, statusRunning: ui.Working, statusBlocked: ui.Attention}[row.GetStatus()]
		return component.Row(component.Props{Gap: 1}, ui.Mark(at), component.Text(flat(row.GetTitle()), ui.Line), ui.Quiet(cmp.Or(d.label(row.GetStatus()), row.GetStatus()), firm))
	}
	list := func(title string, all []*kanbanv1.Row) element.Node {
		var lines []element.Node
		for _, row := range all {
			lines = append(lines, line(row))
		}
		return section(title, lines...)
	}
	var files []element.Node
	for _, file := range t.GetAttachments() {
		files = append(files, component.Text(flat(file.GetName()), ui.Line))
	}
	return element.Fragment(list("It waits for", t.GetParents()), list("These wait for it", t.GetChildren()), section("Files", files...))
}

type lineProps struct {
	d desk
	t *kanbanv1.TaskResponse
}

// happening is one entry of what happened to a card.
type happening struct {
	at          time.Time
	who, title  string
	text        string
	state       ui.State
	key         string
	fromComment bool
}

// untold are the events the timeline leaves out: signs of life, and those that a comment or an attempt in it tells already.
var untold = []string{"heartbeat", "commented", "claimed", "spawned", "attached", "attachment_removed", "completed", "crashed", "timed_out", "tip_scratch_workspace"}

// timeline is what happened to a card, the newest first: comments, attempts and moves.
var timeline = component.New(func(c *state.Ctx, p lineProps) element.Node {
	words, slug, id := link.Words(c), p.d.slug, p.t.GetTask().GetId()
	kinds := link.Load(c, func(ctx context.Context, conn link.Conn) (map[string]*kanbanv1.EventKind, error) {
		got, err := kanbanv1connect.NewKanbanServiceClient(conn).EventKinds(ctx, &kanbanv1.EventKindsRequest{})
		all := map[string]*kanbanv1.EventKind{}
		for _, kind := range got.GetKinds() {
			all[kind.GetKind()] = kind
		}
		return all, err
	})
	events := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]*kanbanv1.Event), opts icebath.FollowOptions) error {
		var all []*kanbanv1.Event
		return w.FollowBoardEvents(ctx, &kanbanv1.WatchEventsRequest{Board: slug, Task: id, Recent: true}, func(e *kanbanv1.Event) {
			all = append(slices.Clone(all), e)
			emit(all)
		}, nil, opts).Wait()
	}, slug, id)
	names, _ := kinds.Value()
	told, _ := events.Value()

	var all []happening
	for _, comment := range p.t.GetComments() {
		all = append(all, happening{at: comment.GetAt().AsTime(), who: "@" + flat(comment.GetAuthor()), title: "wrote", text: comment.GetBody(), key: fmt.Sprint("comment ", comment.GetId()), fromComment: true})
	}
	for _, run := range p.t.GetRuns() {
		for _, h := range attempt(words, run) {
			if h.text != "" && slices.ContainsFunc(p.t.GetComments(), func(c *kanbanv1.Comment) bool { return strings.HasSuffix(c.GetBody(), ": "+h.text) }) {
				h.text = "" // The board keeps the reason as a comment too, which stands beside it.
			}
			all = append(all, h)
		}
	}
	for _, e := range told {
		if slices.Contains(untold, e.GetKind()) {
			continue
		}
		var payload struct{ Reason, Assignee, Actor string }
		_ = json.Unmarshal([]byte(e.GetPayload()), &payload) // What an event of another shape carries is nothing the timeline shows.
		if e.GetKind() == statusBlocked && payload.Reason != "" {
			continue // The attempt that ended with it says so.
		}
		text := payload.Reason
		if !strings.Contains(text, " ") {
			text = strings.ReplaceAll(text, "_", " ") // A reason the board gives by itself is a word for programs, such as parent_not_done.
		}
		if e.GetKind() == "assigned" {
			text = cmp.Or(payload.Assignee, "nobody")
		}
		all = append(all, happening{at: e.GetAt().AsTime(), who: cmp.Or(flat(payload.Actor), "The board"), title: cmp.Or(names[e.GetKind()].GetTitle(), strings.ReplaceAll(e.GetKind(), "_", " ")), text: text, key: fmt.Sprint("event ", e.GetId())})
	}
	slices.Reverse(all) // What happened in the same second stands with the later one first.
	slices.SortStableFunc(all, func(a, b happening) int { return b.at.Compare(a.at) })
	var broken element.Node
	if err := cmp.Or(events.Err(), kinds.Err()); err != nil {
		broken = ui.Status(ui.Failed, "Some of it could not be read. "+link.Sentence(err))
	}
	return section("What happened", broken, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, element.Each(all, func(h happening) string { return h.key }, func(_ int, h happening) element.Node {
		var text element.Node
		if strings.TrimSpace(h.text) != "" {
			text = written(h.text)
		}
		return component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(h.state), component.Col(component.Props{Style: ui.Fill},
			ui.Quiet(strings.Join(some(h.who, h.title, words.Ago(time.Since(h.at))), " · "), ui.Line), text))
	})))
})

// attempt is what the timeline tells of an attempt: that it began, and how it ended.
func attempt(words *lang.Language, run *kanbanv1.Run) []happening {
	who, key := "@"+flat(run.GetProfile()), fmt.Sprint("attempt ", run.GetId())
	what := "started to work on it"
	if run.GetLane() == "review" {
		what = "started to review it"
	}
	var all []happening
	if run.GetStarted() != nil && (run.GetEnded() == nil || run.GetEnded().AsTime().After(run.GetStarted().AsTime())) { // A move by hand leaves an attempt that nobody worked on.
		all = append(all, happening{at: run.GetStarted().AsTime(), who: who, title: what, key: key})
	}
	if run.GetEnded() == nil {
		return all
	}
	at := map[string]ui.State{"completed": ui.Good, "blocked": ui.Attention, "review": ui.Good, "crashed": ui.Failed, "timed_out": ui.Failed, "gave_up": ui.Failed, "spawn_failed": ui.Failed, "stale": ui.Failed}[run.GetOutcome()]
	return append(all, happening{at: run.GetEnded().AsTime(), who: who, title: strings.ReplaceAll(run.GetOutcome(), "_", " "), text: cmp.Or(run.GetSummary(), run.GetError()), state: at, key: key + " end"})
}
