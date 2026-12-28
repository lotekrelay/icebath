package runs

import (
	"context"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// pageSize is the number of history entries shown at a time, unless the filter sets another number.
const pageSize = 100

// attemptsProps are the props of attemptsTab.
type attemptsProps struct {
	profile string
	marks   string // Changes when the attempts may have changed
	run     string // Only this run's attempts are shown at first. Empty means all runs.
	inRun   bool   // Set on the run's own page
}

// attemptsTab is the history. It lists every run attempt and every delivery attempt in the server's ledger.
var attemptsTab = component.New(func(c *state.Ctx, props attemptsProps) element.Node {
	env := kit.Use(c)
	filter, setFilter := state.UseState(c, &runnerv1.AttemptsRequest{Run: props.run})
	offset, setOffset := state.UseState(c, 0)
	size := min(int(filter.GetLimit()), 500)
	if size <= 0 {
		size = pageSize
	}
	listed := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.AttemptsResponse, error) {
		request := proto.Clone(filter).(*runnerv1.AttemptsRequest)
		request.Profile, request.Limit, request.Offset = props.profile, int32(size), int32(offset)
		return runner(env).Attempts(ctx, request)
	}, props.profile, props.marks, filter, offset)
	narrow := func(next *runnerv1.AttemptsRequest) {
		setOffset(0)
		setFilter(next)
	}
	shown, total := len(listed.Value.GetAttempts()), int(listed.Value.GetTotal())
	narrowed := filterWords(filter, props.inRun)
	actions := []kit.Action{
		{Label: kit.T("Filter"), Key: "f", Run: func(ctx context.Context) error { return askFilter(ctx, env, props, filter, narrow) }},
		{Label: kit.T("Clear the filter"), Key: "c", Hidden: narrowed == "", Do: func() {
			next := &runnerv1.AttemptsRequest{}
			if props.inRun {
				next.Run = props.run
			}
			narrow(next)
		}},
		runOfChat(c, env, props.profile, props.inRun),
		{Label: kit.T("Older"), Key: "n", Hidden: offset+shown >= total || shown == 0, Do: func() { setOffset(offset + size) }},
		{Label: kit.T("Newer"), Key: "p", Hidden: offset == 0, Do: func() { setOffset(max(offset-size, 0)) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}
	where := kit.T("Nothing found.")
	if shown > 0 {
		where = kit.T("%d to %d of %d", offset+1, offset+shown, total)
	}
	if !listed.Loaded {
		where = ""
	}
	if narrowed != "" {
		where = strings.TrimSpace(kit.T("Only %s.", narrowed) + " " + where)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions},
		kit.Quiet(where),
		kit.Load(listed, func(r *runnerv1.AttemptsResponse) element.Node {
			all := r.GetAttempts()
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*runnerv1.Attempt]{
					stateColumn((*runnerv1.Attempt).GetStatus),
					{Title: kit.T("When"), Width: 17, Text: func(a *runnerv1.Attempt) string { return short(began(a)) }},
					{Title: kit.T("Type"), Width: style.Fr(2), Text: attemptWhat},
					{Title: kit.T("Title"), Width: style.Fr(2), Text: func(a *runnerv1.Attempt) string { return kit.Or(a.GetTitle(), a.GetSource()) }},
					{Title: kit.T("Took"), Width: 8, Align: style.End, Text: func(a *runnerv1.Attempt) string {
						if a.GetFinished() == nil && !oneOf(a.GetStatus(), "claimed", "running") {
							return ""
						}
						return took(began(a), a.GetFinished())
					}},
					{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: func(a *runnerv1.Attempt) string {
						return kit.Or(a.GetError(), a.GetHalt())
					}},
				}
				if !roomy {
					columns = without(columns, kit.T("Took"))
				}
				return lead(len(all), kit.Table(kit.TableProps[*runnerv1.Attempt]{
					Label: kit.T("History"), Items: all, Key: (*runnerv1.Attempt).GetId, Selected: firstRow(all, (*runnerv1.Attempt).GetId),
					Empty: kit.T("The history has no matching run or delivery."), NoSort: true,
					Columns: columns,
					OnOpen: func(a *runnerv1.Attempt) {
						env.Push(attemptWhat(a), attemptPage(attemptPageProps{props.profile, a, props.inRun}))
					},
					Actions: func(a *runnerv1.Attempt) []kit.Action {
						return attemptActions(env, props.profile, a, props.inRun)
					},
				}))
			})
		}))
})

// askFilter asks how to filter the history. It offers the sources that started recent runs as choices.
func askFilter(ctx context.Context, env *kit.Env, props attemptsProps, filter *runnerv1.AttemptsRequest,
	narrow func(*runnerv1.AttemptsRequest)) error {
	runs, err := runner(env).List(ctx, &runnerv1.ListRequest{Profile: props.profile})
	if err != nil {
		return err
	}
	only := []string{"kind", "status", "source", "origin", "session", "before", "limit", "run"}
	if props.inRun {
		only = []string{"kind", "status", "session", "before", "limit"}
	}
	env.Ask(kit.T("Filter the history"), kit.FormProps{
		Message: filter, Only: only, Yes: kit.T("Show"),
		Labels: map[string]string{
			"run": kit.T("Run"), "source": kit.T("Started by"), "origin": kit.T("Origin"), "kind": kit.T("Kind"), "status": kit.T("State"),
			"session": kit.T("Session"), "before": kit.T("Before"), "limit": kit.T("Per page"),
		},
		Hints: map[string]string{
			"run":     kit.T("A run ID."),
			"source":  kit.T("The source that starts the runs, such as scheduled jobs."),
			"origin":  kit.T("The ID of whatever started them, such as a scheduled job."),
			"kind":    kit.T("Runs are the work itself. Deliveries send its results to their destinations."),
			"status":  kit.T("The attempt's state."),
			"session": kit.T("The run's final session ID."),
			"before":  kit.T("Only entries that started before this time."),
			"limit":   kit.T("How many entries to show at a time, up to 500. The default is 100."),
		},
		Choices: map[string][]kit.Choice{
			"source": sourceChoices(runs, filter.GetSource()),
			"kind":   {{Value: "run", Label: kit.T("Runs")}, {Value: "delivery", Label: kit.T("Deliveries")}},
			"status": choices("claimed", "running", "completed", "failed", "cancelled", "interrupted", "unknown", "missed"),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			narrow(m.(*runnerv1.AttemptsRequest))
			return nil
		},
	})
	return nil
}

// sourceChoices returns the sources that started recent runs as options, including the chosen source.
func sourceChoices(runs *runnerv1.ListResponse, chosen string) []kit.Choice {
	seen := map[string]bool{"": true}
	var all []kit.Choice
	for _, r := range everyRun(runs) {
		if !seen[r.GetSource()] {
			seen[r.GetSource()] = true
			all = append(all, kit.Choice{Value: r.GetSource(), Label: r.GetSourceTitle(), About: r.GetSource()})
		}
	}
	if !seen["cron"] {
		seen["cron"] = true
		all = append(all, kit.Choice{Value: "cron", Label: kit.T("Scheduled jobs")})
	}
	if !seen[chosen] {
		all = append(all, kit.Choice{Value: chosen})
	}
	return all
}

// filterWords describes the active history filter. It returns an empty string when the history is not filtered.
func filterWords(f *runnerv1.AttemptsRequest, inRun bool) string {
	var all []string
	add := func(said, value string) {
		if value != "" {
			all = append(all, said+" "+value)
		}
	}
	switch f.GetKind() {
	case "":
	case "run":
		all = append(all, kit.T("runs"))
	case "delivery":
		all = append(all, kit.T("deliveries"))
	}
	if f.GetStatus() != "" {
		add(kit.T("in the state"), stateOf(f.GetStatus()).word)
	}
	if !inRun {
		add(kit.T("for the run"), f.GetRun())
	}
	add(kit.T("started by"), f.GetSource())
	add(kit.T("from the origin"), f.GetOrigin())
	add(kit.T("in the session"), f.GetSession())
	if f.GetBefore() != nil {
		add(kit.T("before"), kit.When(local(f.GetBefore())))
	}
	return strings.Join(all, ", ")
}

// runOfChat returns the action that finds the run behind a chat. Its prompt starts with the open chat's session.
func runOfChat(c *state.Ctx, env *kit.Env, profile string, hidden bool) kit.Action {
	session := kit.UseSession(c).ID
	hint := kit.T("Enter a session ID. The open chat does not have a session yet.")
	if session != "" {
		hint = kit.T("Enter a session ID. The default is the open chat's session.")
	}
	return kit.Action{Label: kit.T("Find a chat's run"), Key: "w", Hidden: hidden, Do: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Find a chat's run"), Label: kit.T("Session"), Value: session, Hint: hint, Yes: kit.T("Find"),
			Submit: func(ctx context.Context, id string) error {
				answer, err := runner(env).RunOf(ctx, &runnerv1.RunOfRequest{Profile: profile, Session: strings.TrimSpace(id)})
				switch {
				case err != nil:
					return err
				case !answer.GetFound():
					env.Notify(style.Warning, kit.T("No run was found for this chat"), kit.T("It was started by hand, or the history no longer has the run."))
				default:
					env.Push(attemptWhat(answer.GetAttempt()), attemptPage(attemptPageProps{profile: profile, attempt: answer.GetAttempt()}))
				}
				return nil
			},
		})
	}}
}

// attemptPageProps are the props of attemptPage.
type attemptPageProps struct {
	profile string
	attempt *runnerv1.Attempt
	inRun   bool // Set when opened from the run's own page
}

// attemptPage shows an attempt in full.
var attemptPage component.FC[attemptPageProps]

// attemptPage is assigned in init because it links to other pages that link back to it. A plain initial value would be an initialization
// cycle.
func init() {
	attemptPage = component.New(func(c *state.Ctx, props attemptPageProps) element.Node {
		env, a := kit.Use(c), props.attempt
		return kit.Body(kit.BodyProps{Group: kit.T("This attempt"), Actions: attemptActions(env, props.profile, a, props.inRun)},
			heading(kit.Or(a.GetTitle(), a.GetSource(), attemptWhat(a)), stateOf(a.GetStatus()), attemptWhat(a)),
			scroll(component.Selectable(component.SelectableProps{}, kit.Facts(attemptFacts(a)...))))
	})
}

// attemptActions returns the actions for opening an attempt's chat, its run and the other runs from the same origin.
func attemptActions(env *kit.Env, profile string, a *runnerv1.Attempt, inRun bool) []kit.Action {
	run := a.GetRun()
	if inRun {
		run = ""
	}
	return []kit.Action{
		openChat(env, profile, a.GetSession()),
		showRun(env, profile, run, a.GetTitle()),
		{Label: kit.T("Runs from the same origin"), Key: "s", Hidden: a.GetOrigin() == "", Do: func() {
			env.Push(kit.T("Runs from %s", kit.Or(a.GetTitle(), a.GetOrigin())), component.Col(
				component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0)})},
				chatsTab(chatsProps{profile: profile, source: a.GetSource(), origin: a.GetOrigin()})))
		}},
	}
}

// began returns an attempt's start time, or the time it was claimed if it has not started.
func began(a *runnerv1.Attempt) *timestamppb.Timestamp {
	if a.GetStarted() != nil {
		return a.GetStarted()
	}
	return a.GetClaimed()
}

// attemptWhat describes a history entry as a run or a delivery, including the delivery address.
func attemptWhat(a *runnerv1.Attempt) string {
	if a.GetKind() == "delivery" {
		return kit.T("Delivery to %s", a.GetAddress())
	}
	if a.GetNumber() > 1 {
		return kit.T("Run, attempt %d", a.GetNumber())
	}
	return kit.T("Run")
}

// attemptFacts returns everything known about an attempt, with the most important facts first.
func attemptFacts(a *runnerv1.Attempt) []kit.Fact {
	exit := ""
	if a.GetExited() {
		exit = kit.Number(a.GetExit())
	}
	process := ""
	if a.GetPid() != 0 {
		process = strconv.Itoa(int(a.GetPid()))
	}
	outcome := outcomeOf(a.GetOutcome())
	return []kit.Fact{
		{Label: kit.T("Error"), Value: a.GetError(), Tone: style.Danger},
		{Label: kit.T("Stop reason"), Value: a.GetHalt(), Tone: style.Warning},
		{Label: kit.T("Cause"), Value: words(a.GetCause())},
		{Label: kit.T("Reason"), Value: words(a.GetReason())},
		{Label: kit.T("Result"), Value: outcome.word, Tone: outcome.tone},
		{Label: kit.T("Scheduled for"), Value: when(a.GetScheduled())},
		{Label: kit.T("Picked up"), Value: when(a.GetClaimed())},
		{Label: kit.T("Started"), Value: when(a.GetStarted())},
		{Label: kit.T("Last progress"), Value: when(a.GetProgress())},
		{Label: kit.T("Ended"), Value: when(a.GetFinished())},
		{Label: kit.T("Exit code"), Value: exit},
		{Label: kit.T("Tokens sent"), Value: number(a.GetInputTokens())},
		{Label: kit.T("Tokens received"), Value: number(a.GetOutputTokens())},
		{Label: kit.T("Cost"), Value: money(a.GetCost())},
		{Label: kit.T("Address"), Value: a.GetAddress()},
		{Label: kit.T("Number"), Value: kit.Number(a.GetNumber())},
		{Label: kit.T("Started by"), Value: a.GetSource()},
		{Label: kit.T("Origin"), Value: a.GetOrigin()},
		{Label: kit.T("Session"), Value: a.GetSession()},
		{Label: kit.T("Delivery"), Value: a.GetDelivery()},
		{Label: kit.T("Run"), Value: a.GetRun()},
		{Label: kit.T("Process"), Value: process},
		{Label: kit.T("ID"), Value: a.GetId()},
	}
}

// words returns a server code as readable words. An empty code stays empty.
func words(code string) string {
	if code == "" {
		return ""
	}
	return kit.Humanize(code)
}

// outcomeOf describes the delivery outcome for a run's result.
func outcomeOf(outcome string) said {
	switch outcome {
	case "":
		return said{}
	case "delivered":
		return said{kit.T("Delivered"), style.Success}
	case "partly delivered":
		return said{kit.T("Delivered to some destinations"), style.Warning}
	case "waiting":
		return said{kit.T("Waiting to be delivered"), style.Secondary}
	case "given up":
		return said{kit.T("Not delivered"), style.Danger}
	case "unknown":
		return said{kit.T("It is not known whether it arrived"), style.Warning}
	case "silent":
		return said{kit.T("Nothing to send"), style.Neutral}
	case "withheld":
		return said{kit.T("Not sent because the same failure was already reported"), style.Neutral}
	case "local":
		return said{kit.T("Only in the run's saved output"), style.Neutral}
	}
	return said{kit.Humanize(outcome), style.Neutral}
}

// chatsProps are the props of chatsTab.
type chatsProps struct {
	profile        string
	marks          string // Changes when the runs may have changed
	source, origin string // Source and origin to filter by. Empty means any.
}

// chatsTab lists the runs with an existing chat, which the user can open and continue.
var chatsTab = component.New(func(c *state.Ctx, props chatsProps) element.Node {
	env := kit.Use(c)
	filter, setFilter := state.UseState(c, chatsProps{source: props.source, origin: props.origin})
	offset, setOffset := state.UseState(c, 0)
	listed := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.RunsResponse, error) {
		return runner(env).Runs(ctx, &runnerv1.RunsRequest{
			Profile: props.profile, Source: filter.source, Origin: filter.origin, Limit: pageSize, Offset: int32(offset),
		})
	}, props.profile, props.marks, filter, offset)
	narrow := func(source, origin string) {
		setOffset(0)
		setFilter(chatsProps{source: source, origin: origin})
	}
	narrowed := filterWords(&runnerv1.AttemptsRequest{Source: filter.source, Origin: filter.origin}, false)
	about := kit.T("Every run has its own chat. Open it to read what the agent did and to continue from there.")
	if narrowed != "" {
		about = kit.T("Only %s.", narrowed)
	}
	key := func(r *runnerv1.RunSession) string { return r.GetAttempt().GetId() }
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Filter"), Key: "f", Run: func(ctx context.Context) error {
			runs, err := runner(env).List(ctx, &runnerv1.ListRequest{Profile: props.profile})
			if err != nil {
				return err
			}
			env.Ask(kit.T("Filter the chats"), kit.FormProps{
				Message: &runnerv1.RunsRequest{Source: filter.source, Origin: filter.origin}, Only: []string{"source", "origin"},
				Yes: kit.T("Show"), Labels: map[string]string{"source": kit.T("Started by"), "origin": kit.T("Origin")},
				Hints: map[string]string{
					"source": kit.T("The source that starts the runs, such as scheduled jobs."),
					"origin": kit.T("The ID of whatever started them, such as a scheduled job."),
				},
				Choices: map[string][]kit.Choice{"source": sourceChoices(runs, filter.source)},
				OnSubmit: func(_ context.Context, m proto.Message) error {
					narrow(m.(*runnerv1.RunsRequest).GetSource(), m.(*runnerv1.RunsRequest).GetOrigin())
					return nil
				},
			})
			return nil
		}},
		{Label: kit.T("Clear the filter"), Key: "c", Hidden: narrowed == "", Do: func() { narrow("", "") }},
		runOfChat(c, env, props.profile, false),
		{Label: kit.T("Older"), Key: "n", Hidden: len(listed.Value.GetRuns()) < pageSize, Do: func() { setOffset(offset + pageSize) }},
		{Label: kit.T("Newer"), Key: "p", Hidden: offset == 0, Do: func() { setOffset(max(offset-pageSize, 0)) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}},
		kit.Load(listed, func(r *runnerv1.RunsResponse) element.Node {
			all := r.GetRuns()
			return lead(len(all), kit.Table(kit.TableProps[*runnerv1.RunSession]{
				Label: kit.T("Run chats"), Items: all, Key: key, Selected: firstRow(all, key), Filter: len(all) > 10, NoSort: true,
				Empty: kit.T("There are no run chats here."),
				Columns: []kit.Column[*runnerv1.RunSession]{
					stateColumn(func(r *runnerv1.RunSession) string { return r.GetAttempt().GetStatus() }),
					{Title: kit.T("When"), Width: 17, Text: func(r *runnerv1.RunSession) string { return short(began(r.GetAttempt())) }},
					{Title: kit.T("Run"), Width: style.Fr(2), Text: func(r *runnerv1.RunSession) string {
						return kit.Or(r.GetAttempt().GetTitle(), r.GetAttempt().GetSource())
					}},
					{Title: kit.T("Chat"), Width: style.Fr(3), Text: chatTitle},
					{Title: kit.T("Messages"), Width: 9, Align: style.End, Text: func(r *runnerv1.RunSession) string {
						return kit.Number(r.GetSession().GetMessages())
					}},
				},
				OnOpen: func(r *runnerv1.RunSession) { env.OpenSession(chatOf(r), props.profile) },
				Actions: func(r *runnerv1.RunSession) []kit.Action {
					a := r.GetAttempt()
					return []kit.Action{openChat(env, props.profile, chatOf(r)), showRun(env, props.profile, a.GetRun(), a.GetTitle()),
						{Label: kit.T("Details"), Key: "i", Do: func() {
							env.Push(attemptWhat(a), attemptPage(attemptPageProps{profile: props.profile, attempt: a}))
						}}}
				},
			}))
		}))
})

// chatOf returns the session ID for a run's chat.
func chatOf(r *runnerv1.RunSession) string {
	return kit.Or(r.GetSession().GetId(), r.GetAttempt().GetSession())
}

// chatTitle returns the title for a run's chat.
func chatTitle(r *runnerv1.RunSession) string {
	return kit.Or(r.GetSession().GetTitle(), r.GetSession().GetPreview(), kit.T("Untitled session"))
}
