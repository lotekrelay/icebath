package agents

import (
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the session tools view.
const (
	tabOverview  = "overview"
	tabTasks     = "tasks"
	tabAsk       = "ask"
	tabReactions = "reactions"
	tabEvents    = "events"
	tabMethods   = "methods"
	tabLeaving   = "leaving"
	tabServer    = "server"
)

// sessionAt is the user's place in the session tools view.
type sessionAt struct {
	*desk
	span  *state.Store[*agentv1.VisitRequest]      // Time span for the overview to summarize
	after *state.Store[*agentv1.EventsRequest]     // Filter for the event list
	env   *state.Store[*agentv1.ReloadEnvResponse] // Latest result from reloading the environment file, or nil
}

// newSessionAt reads the view's argument, which selects the first tab to show.
func newSessionAt(arg string) *sessionAt {
	tab := strings.ToLower(strings.TrimSpace(arg))
	switch tab {
	case tabTasks, tabAsk, tabReactions, tabEvents, tabMethods, tabLeaving, tabServer:
	case "todos", "todo":
		tab = tabTasks
	case "btw", "background", "run":
		tab = tabAsk
	default:
		tab = tabOverview
	}
	return &sessionAt{
		desk: newDesk(tab), span: state.NewStore(&agentv1.VisitRequest{}), after: state.NewStore(&agentv1.EventsRequest{}),
		env: state.NewStore[*agentv1.ReloadEnvResponse](nil),
	}
}

// partProps are the props for the session tools tabs.
type partProps struct {
	at      *sessionAt
	session kit.Session
	beat    pulse
}

// session is the view with tools for the session open in the chat, for this window and for its server.
var session = component.New(func(c *state.Ctx, at *sessionAt) element.Node {
	env, s := kit.Use(c), kit.UseSession(c)
	props := partProps{at: at, session: s, beat: usePulse(c, s)}
	todos := useTodos(c, s, props.beat.todos)
	waiting := 0
	for _, a := range state.Use(c, answersOf(env)) {
		if a.waiting {
			waiting++
		}
	}
	// of returns a tab about the session, or a message if the chat does not have a session.
	of := func(node element.Node) element.Node {
		if s.ID == "" {
			return nobody(env)
		}
		return node
	}
	return kit.Body(kit.BodyProps{}, tabs(tabsProps{at: at.tab, all: []kit.Tab{
		{ID: tabOverview, Label: kit.T("Overview"), Content: of(overview(props))},
		{ID: tabTasks, Label: kit.T("Tasks"), Badge: count(openTodos(todos.Value.GetTodos())), Content: of(tasks(tasksProps{todos: todos}))},
		{ID: tabAsk, Label: kit.T("Ask"), Badge: count(waiting), Content: ask(props)},
		{ID: tabReactions, Label: kit.T("React"), Content: of(reactions(props))},
		{ID: tabEvents, Label: kit.T("Events"), Content: of(events(props))},
		{ID: tabMethods, Label: kit.T("Methods"), Content: methods(props)},
		{ID: tabLeaving, Label: kit.T("Leaving"), Content: leaving(props)},
		{ID: tabServer, Label: kit.T("Server"), Content: server(props)},
	}}))
})

// overview summarizes the session and shows its working folder.
var overview = component.New(func(c *state.Ctx, props partProps) element.Node {
	env, s, at := kit.Use(c), props.session, props.at
	span := state.Use(c, at.span)
	visit := kit.UseQuery(c, func(ctx context.Context) (*agentv1.VisitResponse, error) {
		return service(env).Visit(ctx, &agentv1.VisitRequest{SessionId: s.ID, Profile: s.Profile, Since: span.GetSince(), Until: span.GetUntil()})
	}, s.ID, s.Profile, span, props.beat.turns)
	folder := kit.UseQuery(c, func(ctx context.Context) (*agentv1.WorkdirResponse, error) {
		return service(env).Workdir(ctx, &agentv1.WorkdirRequest{SessionId: s.ID, Profile: s.Profile})
	}, s.ID, s.Profile, props.beat.turns)
	narrowed := span.GetSince() != nil || span.GetUntil() != nil
	move := func(request *agentv1.WorkdirRequest, title string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			request.SessionId, request.Profile = s.ID, s.Profile
			r, err := service(env).Workdir(ctx, request)
			if err != nil {
				return err
			}
			folder.Reload()
			if r.GetMoved() {
				env.Notify(style.Success, kit.T("Session moved"), r.GetSaid())
			} else {
				env.Notify(style.Primary, title, kit.T("The session stays where it is. %s", r.GetSaid()))
			}
			return nil
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Summarize a time span"), Key: "t", Do: func() { askSpan(env, at.span) }},
		{Label: kit.T("The whole session"), Key: "w", Hidden: !narrowed, Do: func() { at.span.Set(&agentv1.VisitRequest{}) }},
		{Label: kit.T("Repair the folder"), Key: "h", Primary: folder.Loaded && !folder.Value.GetExists(),
			Run: move(&agentv1.WorkdirRequest{Heal: true}, kit.T("Nothing to repair"))},
		{Label: kit.T("Follow the shell"), Key: "f", Run: move(&agentv1.WorkdirRequest{Follow: true}, kit.T("Nothing to follow"))},
		{Label: kit.T("Reload"), Key: "r", Do: func() {
			visit.Reload()
			folder.Reload()
		}},
	}}, scroll(
		inline(visit, func(r *agentv1.VisitResponse) element.Node {
			heading := kit.T("The whole session")
			if narrowed {
				heading = kit.T("From %s to %s", kit.Or(when(span.GetSince()), kit.T("the start")), kit.Or(when(span.GetUntil()), kit.T("the end")))
			}
			return kit.Section(heading, visitFacts(r))
		}),
		inline(folder, func(r *agentv1.WorkdirResponse) element.Node {
			return kit.Section(kit.T("Working folder"), folderFacts(r))
		}),
	))
})

// askSpan asks for a time span to summarize.
func askSpan(env *kit.Env, span *state.Store[*agentv1.VisitRequest]) {
	env.Ask(kit.T("Summarize a time span"), kit.FormProps{
		Message: span.Get(), Only: []string{"since", "until"}, Yes: kit.T("Summarize"),
		Labels: map[string]string{"since": kit.T("From"), "until": kit.T("Until")},
		Hints: map[string]string{
			"since": kit.T("If you leave it empty, the summary starts with the first message."), "until": kit.T("If you leave it empty, the summary ends with the newest message."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			span.Set(m.(*agentv1.VisitRequest))
			return nil
		},
	})
}

// visitFacts shows what happened in a session during a time span.
func visitFacts(r *agentv1.VisitResponse) element.Node {
	edited := ""
	if n := r.GetFilesEdited(); n > 0 {
		edited = kit.N(n, "%s file, %s lines added and %s removed", "%s files, %s lines added and %s removed",
			kit.Number(n), kit.Number(r.GetLinesAdded()), kit.Number(r.GetLinesRemoved()))
	}
	lasted := ""
	if r.GetDurationMs() > 0 {
		lasted = kit.Span((time.Duration(r.GetDurationMs()) * time.Millisecond).Round(time.Second))
	}
	u := r.GetUsage()
	return kit.Facts(
		kit.Fact{Label: kit.T("Title"), Value: r.GetTitle()},
		kit.Fact{Label: kit.T("In short"), Value: r.GetLine()},
		kit.Fact{Label: kit.T("Started"), Value: when(r.GetSince())},
		kit.Fact{Label: kit.T("Lasted"), Value: lasted},
		kit.Fact{Label: kit.T("Messages"), Value: kit.T("%s, including %s from you", kit.Number(r.GetMessages()), kit.Number(r.GetFromYou()))},
		kit.Fact{Label: kit.T("Tool calls"), Value: kit.Number(r.GetToolCalls())},
		kit.Fact{Label: kit.T("Tokens"), Value: usageSaid(u)},
		kit.Fact{Label: kit.T("Cost"), Value: costSaid(u)},
		kit.Fact{Label: kit.T("Edited"), Value: edited},
		kit.Fact{Label: kit.T("Summary"), Value: strings.Join(r.GetLines(), "\n")},
		kit.Fact{Label: kit.T("Reopen with"), Value: r.GetResume()},
	)
}

// usageSaid describes how many tokens were used, or returns an empty string if no tokens were used.
func usageSaid(u *sessionsv1.Usage) string {
	if u.GetInput()+u.GetOutput()+u.GetCacheRead()+u.GetCacheWrite() == 0 {
		return ""
	}
	said := kit.T("%s read, %s written", kit.Number(u.GetInput()), kit.Number(u.GetOutput()))
	if u.GetCacheRead() > 0 {
		said += ", " + kit.T("%s from the cache", kit.Number(u.GetCacheRead()))
	}
	return said
}

// costSaid describes what the tokens cost: the provider's bill if there is one, otherwise an estimate from the provider's prices.
func costSaid(u *sessionsv1.Usage) string {
	if u.GetBilled() {
		return kit.Or(money(u.GetActualCost()), kit.T("Nothing"))
	}
	if said := money(u.GetEstimatedCost()); said != "" {
		return kit.T("About %s", said)
	}
	return ""
}

// folderFacts shows where a session's commands run.
func folderFacts(r *agentv1.WorkdirResponse) element.Node {
	place := map[string]string{
		"local": kit.T("On the server's computer"), "container": kit.T("In a container"), "remote": kit.T("On another computer"),
	}[r.GetPlace()]
	tone := style.ToneAuto
	if !r.GetExists() {
		tone = style.Danger
	}
	inside := r.GetTerminalDirectory()
	if inside == r.GetDirectory() {
		inside = ""
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("In short"), Value: r.GetSaid(), Tone: tone},
		kit.Fact{Label: kit.T("Folder"), Value: r.GetDirectory(), Tone: tone},
		kit.Fact{Label: kit.T("Commands run in"), Value: inside},
		kit.Fact{Label: kit.T("The shell is in"), Value: r.GetShellDirectory()},
		kit.Fact{Label: kit.T("Where"), Value: kit.Or(place, kit.Humanize(r.GetPlace()))},
		kit.Fact{Label: kit.T("Terminal"), Value: kit.Humanize(r.GetBackend())},
	)
}

// useTodos returns a session's task list and keeps it current.
func useTodos(c *state.Ctx, s kit.Session, mark int64) kit.Query[*agentv1.Todos] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*agentv1.Todos, error) {
		if s.ID == "" {
			return nil, nil
		}
		r, err := service(env).Todos(ctx, &agentv1.TodosRequest{SessionId: s.ID, Profile: s.Profile})
		return r.GetTodos(), err
	}, s.ID, s.Profile, mark)
}

// openTodos counts the unfinished tasks.
func openTodos(all []*agentv1.Todo) int {
	n := 0
	for _, t := range all {
		if t.GetStatus() == "pending" || t.GetStatus() == "in_progress" {
			n++
		}
	}
	return n
}

// tasksProps are the props for tasks.
type tasksProps struct {
	todos kit.Query[*agentv1.Todos]
}

// tasks shows the task list that the agent keeps while it works.
var tasks = component.New(func(c *state.Ctx, props tasksProps) element.Node {
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("The agent keeps this list while it works on something with several steps."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: props.todos.Reload}},
	}, kit.Load(props.todos, func(r *agentv1.Todos) element.Node {
		all := r.GetTodos()
		if len(all) == 0 {
			return kit.Empty(kit.T("The agent has not written a task list in this session."))
		}
		known := map[string]bool{}
		for _, t := range all {
			known[t.GetId()] = true
		}
		var roots []*agentv1.Todo
		below := map[string][]*agentv1.Todo{}
		var open []string
		for _, t := range all {
			if parent := t.GetParent(); parent != "" && parent != t.GetId() && known[parent] {
				below[parent] = append(below[parent], t)
			} else {
				roots = append(roots, t)
			}
			open = append(open, t.GetId())
		}
		return column(
			kit.Quiet(kit.T("%d of %d tasks are left.", openTodos(all), len(all))),
			focused(component.Tree(component.TreeProps[*agentv1.Todo]{
				Collection: component.Collection[*agentv1.Todo]{
					Props: component.Props{Label: kit.T("Tasks"), Style: kit.Fill}, Items: roots,
					ItemKey: (*agentv1.Todo).GetId, ItemText: (*agentv1.Todo).GetContent,
				},
				Children: func(t *agentv1.Todo) []*agentv1.Todo { return below[t.GetId()] },
				Expanded: state.Default(open),
				Render: func(e component.Entry[*agentv1.Todo]) element.Node {
					said, tone := todoState(e.Item.GetStatus())
					return component.Row(component.Props{Gap: 1}, kit.Badge(said, tone), component.Text(e.Item.GetContent()))
				},
			})),
		)
	}))
})

// todoState describes a task's progress.
func todoState(status string) (string, style.Tone) {
	switch status {
	case "pending":
		return kit.T("To do"), style.Neutral
	case "in_progress":
		return kit.T("In progress"), style.Primary
	case "completed":
		return kit.T("Done"), style.Success
	case "cancelled":
		return kit.T("Canceled"), style.Warning
	}
	return kit.Humanize(status), style.Neutral
}

// reactions lists the latest messages with their reactions and offers ways to react.
var reactions = component.New(func(c *state.Ctx, props partProps) element.Node {
	env, s := kit.Use(c), props.session
	all := props.beat.recent
	key := func(m *sessionsv1.Message) string { return kit.Number(m.GetId()) }
	selected := useRow(c, props.at.row(tabReactions), keysOf(all, key))
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("The agent sees your reaction at the start of its next reply. Reacting twice with the same emoji removes it."),
		Actions: []kit.Action{
			{Label: kit.T("React to the newest reply"), Key: "n", Do: func() {
				react(env, kit.T("React to the newest reply"), &agentv1.ReactRequest{SessionId: s.ID, Profile: s.Profile, NewestRole: "assistant"})
			}},
			{Label: kit.T("React to your newest message"), Key: "m", Do: func() {
				react(env, kit.T("React to your newest message"), &agentv1.ReactRequest{SessionId: s.ID, Profile: s.Profile, NewestRole: "user"})
			}},
		},
	}, focused(kit.Table(kit.TableProps[*sessionsv1.Message]{
		Label: kit.T("Latest messages"), Items: all, Key: key, Selected: selected, NoSort: true, Empty: kit.T("There are no messages to react to."),
		OnOpen: func(m *sessionsv1.Message) { env.Show(writer(m), markdown(m.GetText())) },
		Actions: func(m *sessionsv1.Message) []kit.Action {
			request := func(author string) *agentv1.ReactRequest {
				return &agentv1.ReactRequest{SessionId: s.ID, Profile: s.Profile, MessageId: m.GetId(), Author: author}
			}
			take := func(author string) func(ctx context.Context) error {
				return func(ctx context.Context) error { return sendReaction(ctx, env, request(author)) }
			}
			mine, its := reactionBy(m, "user"), reactionBy(m, "agent")
			return []kit.Action{
				{Label: kit.T("React"), Key: "e", Primary: true, Do: func() { react(env, kit.T("React"), request("")) }},
				{Label: kit.T("Remove your reaction"), Key: "x", Hidden: mine == "", Run: take("user")},
				{Label: kit.T("React as the agent"), Key: "g", Do: func() { react(env, kit.T("React as the agent"), request("agent")) }},
				{Label: kit.T("Remove the agent's reaction"), Key: "y", Hidden: its == "", Run: take("agent")},
			}
		},
		Columns: []kit.Column[*sessionsv1.Message]{
			{Title: kit.T("From"), Width: 8, Text: writer},
			{Title: kit.T("Message"), Width: style.Fr(1), Text: (*sessionsv1.Message).GetText},
			{Title: kit.T("Reactions"), Width: 20, Text: func(m *sessionsv1.Message) string { return reactionsSaid(m.GetReactions()) }},
			{Title: kit.T("Sent"), Width: 14, Quiet: true, Text: func(m *sessionsv1.Message) string { return short(m.GetTime()) }},
		},
	})))
})

// writer returns a label for a message's author.
func writer(m *sessionsv1.Message) string {
	if m.GetRole() == sessionsv1.Role_ROLE_USER {
		return kit.T("You")
	}
	return kit.T("Agent")
}

// reactionBy returns an author's emoji on a message, or an empty string if the author has not reacted.
func reactionBy(m *sessionsv1.Message, author string) string {
	for _, r := range m.GetReactions() {
		if r.GetAuthor() == author {
			return r.GetEmoji()
		}
	}
	return ""
}

// reactionsSaid lists a message's reactions and their authors.
func reactionsSaid(all []*sessionsv1.Reaction) string {
	said := make([]string, len(all))
	for i, r := range all {
		who := kit.Humanize(r.GetAuthor())
		switch r.GetAuthor() {
		case "user":
			who = kit.T("You")
		case "agent":
			who = kit.T("Agent")
		}
		said[i] = r.GetEmoji() + " " + who
	}
	return strings.Join(said, ", ")
}

// react asks for an emoji and adds it to the message in the request.
func react(env *kit.Env, title string, request *agentv1.ReactRequest) {
	env.Choose(kit.Choosing{
		Title: title, Custom: true,
		Options: []kit.Choice{
			{Value: "👍", Label: "👍", About: kit.T("Good")}, {Value: "👎", Label: "👎", About: kit.T("Not good")},
			{Value: "❤️", Label: "❤️", About: kit.T("Love it")}, {Value: "🎉", Label: "🎉", About: kit.T("Well done")},
			{Value: "😄", Label: "😄", About: kit.T("Funny")}, {Value: "🤔", Label: "🤔", About: kit.T("Not sure about this")},
			{Value: "👀", Label: "👀", About: kit.T("Looking at it")}, {Value: "✅", Label: "✅", About: kit.T("Settled")},
		},
		Pick: func(ctx context.Context, emoji string) error {
			next := proto.CloneOf(request)
			next.Emoji = &emoji
			return sendReaction(ctx, env, next)
		},
	})
}

// sendReaction sends a reaction and shows the message's updated reactions in a toast.
func sendReaction(ctx context.Context, env *kit.Env, request *agentv1.ReactRequest) error {
	request.RequestId = newRequest()
	r, err := service(env).React(ctx, request)
	if err != nil {
		return err
	}
	env.Notify(style.Success, kit.T("Reactions changed"), kit.Or(reactionsSaid(r.GetReactions()), kit.T("The message has no reactions left.")))
	return nil
}
