package storage

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// spending is the usage view's state. It outlives the components.
type spending struct {
	profile string
	tab     *state.Store[string]
	window  *state.Store[since]
	models  *state.Store[bool] // Counts only sessions with a model
	rows    map[string]*state.Store[string]
	start   *starting
}

// since is the period that the usage covers: a number of recent days or everything after a point in time. The zero value means all
// sessions.
type since struct {
	days  int32
	after time.Time
}

// said describes the period.
func (s since) said() string {
	switch {
	case s.days > 0:
		return period(s.days)
	case !s.after.IsZero():
		return kit.T("Since %s", kit.When(s.after))
	}
	return kit.T("All sessions")
}

// renderUsage returns the usage view for "[reset [--force]]", the same argument that /usage takes.
func renderUsage(arg string) element.Node {
	profile, rest := splitProfile(arg)
	s := &spending{
		profile: profile, tab: state.NewStore("session"), window: state.NewStore(since{days: usualDays}), models: state.NewStore(false),
		rows: map[string]*state.Store[string]{}, start: &starting{},
	}
	for _, part := range []string{"days", "models", "providers", "tasks"} {
		s.rows[part] = state.NewStore("")
	}
	given := parse(rest)
	switch word := given.word(0); word {
	case "reset":
		s.start.run = func(env *kit.Env) { askReset(env, given.has("force"), nil) }
	case "days", "models", "providers", "tasks":
		s.tab.Set(word)
	}
	return usage(s)
}

// usage shows the usage for the chat's session, and for all sessions by day, model, provider and helper task.
var usage = component.New(func(c *state.Ctx, s *spending) element.Node {
	env := kit.Use(c)
	useStart(c, s.start)
	window, models, tab := state.Use(c, s.window), state.Use(c, s.models), state.Use(c, s.tab)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.AnalyticsResponse, error) {
		request := &sessionsv1.AnalyticsRequest{Profile: s.profile, Days: window.days, ModelRowsOnly: models}
		if !window.after.IsZero() {
			request.After = timestamppb.New(window.after)
		}
		return stored(env).Analytics(ctx, request)
	}, window, models)
	about := window.said()
	if models {
		about = kit.T("%s, only sessions with a model", about)
	}
	one := tab == "session"
	if one {
		about = ""
	}
	r := read.Value
	part := func(id string, rows []*sessionsv1.UsageRow, key func(*sessionsv1.UsageRow) string, columns ...kit.Column[*sessionsv1.UsageRow]) element.Node {
		return kit.Load(read, func(r *sessionsv1.AnalyticsResponse) element.Node {
			return column(together(r.GetTotals()), usageTable(usageTableProps{rows: rows, key: key, columns: columns, at: s.rows[id]}))
		})
	}
	name := func(title string, get func(*sessionsv1.UsageRow) string, width style.Dimension) kit.Column[*sessionsv1.UsageRow] {
		return kit.Column[*sessionsv1.UsageRow]{Title: title, Width: width,
			Text: func(row *sessionsv1.UsageRow) string { return kit.Or(get(row), kit.T("Unknown")) }}
	}
	route := func(row *sessionsv1.UsageRow) string { return row.GetProvider() + "\n" + row.GetModel() }
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Period"), Key: "d", Hidden: one, Do: func() { askWindow(env, s.window.Set) }},
		{Label: kit.T("Only sessions with a model"), Key: "m", Hidden: one || models, Do: func() { s.models.Set(true) }},
		{Label: kit.T("Include sessions without a model"), Key: "m", Hidden: one || !models, Do: func() { s.models.Set(false) }},
		{Label: kit.T("Insights"), Key: "i", Hidden: one, Do: func() { env.Open("insights", "") }},
		{Label: kit.T("Reload"), Key: "r", Hidden: one, Do: read.Reload},
	}},
		aboutProfile(s.profile),
		tabs(tabsProps{at: s.tab, all: []kit.Tab{
			{ID: "session", Label: kit.T("This session"), Content: sessionUsage(s)},
			{ID: "days", Label: kit.T("By day"), Content: part("days", newestFirst(r.GetDaily()), (*sessionsv1.UsageRow).GetDay,
				name(kit.T("Day"), (*sessionsv1.UsageRow).GetDay, style.Fr(1)))},
			{ID: "models", Label: kit.T("By model"), Content: part("models", r.GetModels(), (*sessionsv1.UsageRow).GetModel,
				name(kit.T("Model"), (*sessionsv1.UsageRow).GetModel, style.Fr(1)))},
			{ID: "providers", Label: kit.T("By provider"), Content: part("providers", routes(r), route,
				name(kit.T("Provider"), (*sessionsv1.UsageRow).GetProvider, style.Fr(1)), name(kit.T("Model"), (*sessionsv1.UsageRow).GetModel, style.Fr(1)))},
			{ID: "tasks", Label: kit.T("Agent and helpers"), Content: part("tasks", work(r),
				func(row *sessionsv1.UsageRow) string { return row.GetTask() + "\n" + route(row) },
				kit.Column[*sessionsv1.UsageRow]{Title: kit.T("Work"), Width: style.Fr(1), Text: taskName},
				name(kit.T("Model"), (*sessionsv1.UsageRow).GetModel, style.Fr(1)))},
		}}),
	)
})

// newestFirst returns the rows in reverse order.
func newestFirst(rows []*sessionsv1.UsageRow) []*sessionsv1.UsageRow {
	out := make([]*sessionsv1.UsageRow, len(rows))
	for i, r := range rows {
		out[len(rows)-1-i] = r
	}
	return out
}

// routes returns the usage by provider and model. It adds the tool calls, which the server counts separately.
func routes(r *sessionsv1.AnalyticsResponse) []*sessionsv1.UsageRow {
	calls := map[[2]string]*int64{}
	for _, row := range r.GetRouteToolCalls() {
		calls[[2]string{row.GetProvider(), row.GetModel()}] = row.ToolCalls
	}
	for _, row := range r.GetRoutes() {
		if row.ToolCalls == nil {
			row.ToolCalls = calls[[2]string{row.GetProvider(), row.GetModel()}]
		}
	}
	return r.GetRoutes()
}

// work returns the agent's own usage, followed by each helper task's usage.
func work(r *sessionsv1.AnalyticsResponse) []*sessionsv1.UsageRow {
	return append(append([]*sessionsv1.UsageRow(nil), r.GetCallRoutes()...), r.GetTasks()...)
}

// taskName returns the label for a row from work.
func taskName(row *sessionsv1.UsageRow) string {
	if row.GetTask() == "" {
		return kit.T("The agent")
	}
	return kit.Humanize(row.GetTask())
}

// together shows the total usage as one line.
func together(t *sessionsv1.UsageRow) element.Node {
	billed, cost := "", ""
	if t.GetEstimatedCost() > 0 {
		cost = kit.T("about %s", dollars(t.GetEstimatedCost()))
	}
	if t.GetActualCost() > 0 {
		billed = kit.T("%s billed", dollars(t.GetActualCost()))
	}
	return kit.Banner(style.Primary, sum(
		kit.N(t.GetSessions(), "%s session", "%s sessions", kit.Number(t.GetSessions())),
		kit.T("%s tokens read", kit.Number(t.GetInput()+t.GetCacheRead()+t.GetCacheWrite())),
		kit.T("%s written", kit.Number(t.GetOutput())),
		cost, billed,
	))
}

// usageTableProps are the props of usageTable.
type usageTableProps struct {
	rows    []*sessionsv1.UsageRow
	key     func(*sessionsv1.UsageRow) string
	columns []kit.Column[*sessionsv1.UsageRow] // Leading columns that identify a row
	at      *state.Store[string]
}

// usageTable is a table with tokens and costs.
var usageTable = component.New(func(c *state.Ctx, props usageTableProps) element.Node {
	env := kit.Use(c)
	selected := rowsOf(c, props.at, props.rows, props.key)
	number := func(title string, wide int, get func(*sessionsv1.UsageRow) int64) kit.Column[*sessionsv1.UsageRow] {
		return kit.Column[*sessionsv1.UsageRow]{Title: title, Width: style.Cells(wide), Align: style.End,
			Text: func(r *sessionsv1.UsageRow) string { return count(get(r)) }}
	}
	return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
		columns := append([]kit.Column[*sessionsv1.UsageRow](nil), props.columns...)
		columns = append(columns, number(kit.T("Sessions"), 9, (*sessionsv1.UsageRow).GetSessions), number(kit.T("Calls"), 7, (*sessionsv1.UsageRow).GetApiCalls))
		if size.W >= 100 {
			columns = append(columns, number(kit.T("Tools"), 7, (*sessionsv1.UsageRow).GetToolCalls))
		}
		columns = append(columns, number(kit.T("Read"), 12, (*sessionsv1.UsageRow).GetInput))
		if size.W >= 100 {
			columns = append(columns, number(kit.T("From cache"), 12, (*sessionsv1.UsageRow).GetCacheRead))
		}
		columns = append(columns, number(kit.T("Written"), 11, (*sessionsv1.UsageRow).GetOutput),
			kit.Column[*sessionsv1.UsageRow]{Title: kit.T("Cost"), Width: 9, Align: style.End,
				Text: func(r *sessionsv1.UsageRow) string { return dollars(r.GetEstimatedCost()) }})
		return focused(kit.Table(kit.TableProps[*sessionsv1.UsageRow]{
			Label: kit.T("Usage"), Items: props.rows, Key: props.key, Selected: selected, NoSort: true, Columns: columns,
			Empty: kit.T("There was no usage in this period."),
			OnOpen: func(r *sessionsv1.UsageRow) {
				env.Show(kit.Or(r.GetDay(), sum(r.GetTask(), r.GetModel(), r.GetProvider()), kit.T("Usage")), kit.DetailOf(r))
			},
		}))
	})
})

// askWindow asks for the period that the usage should cover.
func askWindow(env *kit.Env, set func(since)) {
	const all, from = "all", "from"
	env.Choose(kit.Choosing{
		Title: kit.T("Which period"),
		Options: []kit.Choice{
			{Value: "days", Label: kit.T("The last days")}, {Value: from, Label: kit.T("Since a date")}, {Value: all, Label: kit.T("All sessions")},
		},
		Pick: func(_ context.Context, value string) error {
			switch value {
			case all:
				set(since{})
			case from:
				env.Prompt(kit.Prompt{
					Title: kit.T("Start date"), Label: kit.T("Date"), Placeholder: "2026-05-01 14:30",
					Hint: kit.T("A date with an optional time, in this computer's time zone."),
					Submit: func(_ context.Context, value string) error {
						for _, layout := range []string{"2006-01-02 15:04", "2006-01-02"} {
							if when, err := time.ParseInLocation(layout, strings.TrimSpace(value), time.Local); err == nil {
								set(since{after: when})
								return nil
							}
						}
						return errors.New(kit.T("Enter a date such as 2026-05-01 or 2026-05-01 14:30."))
					},
				})
			default:
				askDays(env, func(days int32) { set(since{days: days}) })
			}
			return nil
		},
	})
}

// askReset asks whether to use one of the subscription's saved limit resets, like /usage reset.
func askReset(env *kit.Env, force bool, done func()) {
	line, body := "/usage reset", kit.T("Use one of your subscription's saved resets? It resets the account's limits and can only be used once.")
	if force {
		line, body = "/usage reset --force", kit.T("Use one of the saved resets even if you have not reached the limits yet? It can only be used once.")
	}
	env.Confirm(kit.Confirmation{Title: kit.T("Reset the limits"), Tone: style.Warning, Body: body, Run: func(ctx context.Context) error {
		text, err := ran(ctx, env, line)
		if err != nil {
			return err
		}
		if done != nil {
			done()
		}
		env.Show(kit.T("Reset the limits"), component.Markdown(component.MarkdownProps{Content: text}))
		return nil
	}})
}

// sessionUsage shows the usage and context size for the chat's session, and its account's limits.
var sessionUsage = component.New(func(c *state.Ctx, s *spending) element.Node {
	env := kit.Use(c)
	chat := kit.UseSession(c)
	read := kit.UseQuery(c, func(ctx context.Context) (string, error) {
		if chat.ID == "" {
			return "", nil
		}
		return ran(ctx, env, "/usage")
	}, chat.ID, chat.Busy)
	if chat.ID == "" {
		return kit.Body(kit.BodyProps{Plain: true}, kit.Empty(
			kit.T("The chat has no session yet. Send a message to start a session. The other tabs show the usage for all sessions."),
			kit.Action{Label: kit.T("View by day"), Primary: true, Do: func() { s.tab.Set("days") }},
		))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This session"), Actions: []kit.Action{
		{Label: kit.T("Reset the limits"), Key: "x", Do: func() { askReset(env, false, read.Reload) }},
		{Label: kit.T("Reset the limits early"), Key: "f", Do: func() { askReset(env, true, read.Reload) }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(text string) element.Node {
			// Markdown would join the answer's lines, so each line ends with a hard line break.
			return focused(scroll(component.Markdown(component.MarkdownProps{Content: strings.ReplaceAll(text, "\n", "  \n")})))
		}),
	)
})
