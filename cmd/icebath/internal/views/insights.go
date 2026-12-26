package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// insightsDays is how many days back the view looks when its argument has no number.
const insightsDays = 30

// insightsView is the usage and activity report for the profile's recent sessions.
func insightsView() View {
	return View{
		Target: "insights", Title: "Insights", About: "Usage and activity in recent sessions", Group: GroupSession,
		Words:  "statistics stats usage tokens cost spend models activity streak tools skills analytics",
		Render: func(open Open) m.Node { return insightsPage(open) },
	}
}

// insightsArgument reads the /insights argument: a number of days and a source, as words or as --days and --source.
func insightsArgument(argument string) (days int, source string) {
	days = insightsDays
	words := strings.Fields(argument)
	for n := 0; n < len(words); n++ {
		// A phone keyboard may turn an option's two hyphens into a single typographic dash, which counts the same.
		word := strings.TrimLeftFunc(words[n], func(r rune) bool { return unicode.Is(unicode.Pd, r) })
		name, value, inline := strings.Cut(word, "=")
		if word == words[n] || (!strings.EqualFold(name, "days") && !strings.EqualFold(name, "source")) {
			name = ""
		}
		if name != "" && !inline && n+1 < len(words) {
			value, n = words[n+1], n+1
		}
		switch {
		case strings.EqualFold(name, "days"):
			if count, err := strconv.Atoi(value); err == nil && count > 0 {
				days = count
			}
		case strings.EqualFold(name, "source"):
			source = value
		case word != words[n]:
		default:
			if count, err := strconv.Atoi(words[n]); err == nil && count > 0 {
				days = count
				continue
			}
			source = words[n]
		}
	}
	return days, source
}

// insightsAt returns the time in a timestamp, and the zero time when there is none.
func insightsAt(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// insightsStamp says the date and time in a timestamp, and nothing when there is none.
func insightsStamp(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at))
}

// insightsProps are the data for drawing each tab in the view.
type insightsProps struct {
	// page is the frame every tab shares, with the tabs and the view's own actions
	page kit.PageProps
	// insights and usage are what the server summed up, and days the window they cover
	insights *sessionsv1.InsightsResponse
	usage    *sessionsv1.AnalyticsResponse
	days     int
}

// insightsPage reads the insights and the usage breakdown for the days and source the user picked, and draws the current tab.
var insightsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	firstDays, firstSource := insightsArgument(open.Argument)
	days, setDays := m.UseState(c, firstDays)
	source, setSource := m.UseState(c, firstSource)
	tab, setTab := m.UseState(c, "overview")
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.InsightsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Insights(ctx, &sessionsv1.InsightsRequest{Days: int32(days), Source: source})
	}, nil, days, source)
	// The usage breakdown reads the same days as the insights, so both tabs count the same sessions.
	usage := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.AnalyticsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Analytics(ctx, &sessionsv1.AnalyticsRequest{Days: int32(days)})
	}, nil, days)

	insights := read.Value
	period := func() {
		nav.Ask(func(close func()) m.Node {
			options := make([]kit.Option, 0, 6)
			for _, n := range []int{1, 7, 14, 30, 90, 365} {
				options = append(options, kit.Option{Value: strconv.Itoa(n), Title: w.N(n, "The last day", "The last %d days", n)})
			}
			return kit.Pick(kit.PickProps{
				Title: w.T("Show the last"), Options: options, Current: strconv.Itoa(days), Custom: true, Close: close,
				Submit: func(_ context.Context, value string) error {
					n, err := strconv.Atoi(strings.TrimSpace(value))
					if err != nil || n <= 0 {
						return errors.New(w.T("Type a number of days, such as 7."))
					}
					setDays(n)
					return nil
				},
			})
		})
	}
	from := func() {
		nav.Ask(func(close func()) m.Node {
			options := []kit.Option{{Value: "", Title: w.T("Every source")}}
			for _, tally := range insights.GetSources() {
				options = append(options, kit.Option{Value: tally.GetName(), Title: cmp.Or(tally.GetTitle(), tally.GetName()), About: tally.GetName(),
					Badge: w.N(tally.GetCount(), "%d session", "%d sessions", tally.GetCount())})
			}
			return kit.Pick(kit.PickProps{
				Title: w.T("Pick a source"), Options: options, Current: source, Custom: true, Close: close,
				Submit: func(_ context.Context, value string) error {
					setSource(strings.TrimSpace(value))
					return nil
				},
			})
		})
	}
	note := w.N(days, "The last day", "The last %d days", days)
	if source != "" {
		note = w.T("%s, from %s", note, source)
	}
	page := kit.PageProps{
		Title: w.T("Insights"), Close: open.Close, Note: note, Busy: read.Loading && read.Ready || usage.Loading && usage.Ready,
		Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{
			{ID: "overview", Title: w.T("Overview")},
			{ID: "models", Title: w.T("Models"), Count: len(insights.GetModels())},
			{ID: "activity", Title: w.T("Activity")},
			{ID: "tools", Title: w.T("Tools")},
			{ID: "skills", Title: w.T("Skills")},
			{ID: "spend", Title: w.T("Spend")},
			{ID: "sessions", Title: w.T("Standouts")},
		},
		Actions: []kit.Action{
			{Key: "p", Title: w.T("period"), Run: period},
			{Key: "f", Title: w.T("source"), Run: from},
			{Key: "R", Title: w.T("refresh"), Run: func() {
				read.Reload()
				usage.Reload()
			}},
		},
	}
	if !read.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: read.Problem == "", Problem: read.Problem}))
	}
	if insights.GetSessions() == 0 {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No sessions in this period"),
			About:  w.T("Insights sum up the sessions you had. Look further back, or start a session."),
			Action: &kit.Action{Title: w.T("Look back further"), Run: period}}))
	}
	props := insightsProps{page: page, insights: insights, usage: usage.Value, days: days}
	switch tab {
	case "models":
		return insightsModels(props)
	case "activity":
		return insightsActivity(props)
	case "tools":
		return insightsTools(props)
	case "skills":
		return insightsSkills(props)
	case "spend":
		return insightsSpend(insightsSpendProps{props: props, problem: usage.Problem, ready: usage.Ready})
	case "sessions":
		return insightsStandouts(props)
	}
	return insightsOverview(props)
})

// insightsTallies draws tallies as bars, each as long as its share of all of them, with its count and what it says beside it. Days
// read as dates, and a day without a session is left out.
func insightsTallies(th m.Theme, w *lang.Language, key string, tallies []*sessionsv1.Tally) m.Node {
	most := int64(1)
	for _, tally := range tallies {
		most = max(most, tally.GetCount())
	}
	rows := make([]m.Node, 0, len(tallies))
	for n, tally := range tallies {
		// A long period has many days without a session, and the days that had one are what the list is for.
		if key == "day" && tally.GetCount() == 0 {
			continue
		}
		share := tally.GetShare() / 100
		if share <= 0 {
			share = float64(tally.GetCount()) / float64(most)
		}
		// Days, sources and folders count sessions, tools count calls and results count the results stored.
		count := tally.GetCount()
		value := w.N(count, "%d session", "%d sessions", count)
		switch key {
		case "tool":
			value = w.N(count, "%d call", "%d calls", count)
		case "result":
			value = w.N(count, "%d result", "%d results", count)
		}
		if tokens := tally.GetTokens(); tokens > 0 {
			value = w.T("%s, %s tokens", value, kit.Short(tokens))
		}
		if cost := kit.Cost(tally.GetCost()); cost != "" {
			value = w.T("%s, %s", value, cost)
		}
		name := cmp.Or(tally.GetTitle(), kit.Tilde(tally.GetName()))
		if key == "day" {
			name = insightsDay(w, tally.GetName())
		}
		rows = append(rows, sizeBar(th, key+":"+strconv.Itoa(n), name, share, value))
	}
	return sizeRows(rows)
}

// insightsDay returns a day the server wrote as a date, such as 2026-11-27, in the window's language, and the text as written when it
// is not such a date.
func insightsDay(w *lang.Language, day string) string {
	at, err := time.ParseInLocation(time.DateOnly, day, time.Local)
	if err != nil {
		return day
	}
	if at.Year() == time.Now().Year() {
		return w.As("weekday and date", "%s, %s", w.Day(at), w.DayMonth(at))
	}
	return w.Date(at)
}

// insightsOverview draws the period's totals: sessions, messages, tokens, cost and the days the user was active.
var insightsOverview = m.Component(func(c *m.Ctx, p insightsProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	in := p.insights
	messages := w.Number(in.GetMessages())
	if in.GetUserMessages()+in.GetAssistantMessages()+in.GetToolMessages() > 0 {
		messages = w.T("%s: %s from you, %s replies, %s tool results", w.Number(in.GetMessages()), w.Number(in.GetUserMessages()),
			w.Number(in.GetAssistantMessages()), w.Number(in.GetToolMessages()))
	}
	stored := ""
	// The stored messages get their own line only where they differ from the messages the period had.
	if in.GetStoredMessages() > 0 && (in.GetStoredMessages() != in.GetMessages() || in.GetStoredUserMessages() != in.GetUserMessages() ||
		in.GetStoredAssistantMessages() != in.GetAssistantMessages() || in.GetStoredToolMessages() != in.GetToolMessages()) {
		stored = w.T("%s: %s from you, %s replies, %s tool results", w.Number(in.GetStoredMessages()), w.Number(in.GetStoredUserMessages()),
			w.Number(in.GetStoredAssistantMessages()), w.Number(in.GetStoredToolMessages()))
	}
	active := w.T("%s of %s", w.N(in.GetActiveDays(), "%d day", "%d days", in.GetActiveDays()), w.N(in.GetDays(), "%d day", "%d days", in.GetDays()))
	if in.GetStreak() > 1 {
		active = w.T("%s, at most %s in a row", active, w.N(in.GetStreak(), "%d day", "%d days", in.GetStreak()))
	}
	spent := ""
	if hours := in.GetActiveHours(); hours > 0 {
		spent = w.T("%s across %s", kit.Took(time.Duration(hours*float64(time.Hour))),
			w.N(in.GetFinished(), "%d finished session", "%d finished sessions", in.GetFinished()))
	}
	tokens := w.T("%s in, %s out", kit.Short(in.GetInput()), kit.Short(in.GetOutput()))
	cache := ""
	if in.GetCached()+in.GetCacheWrite() > 0 {
		cache = w.T("%s read, %s written", kit.Short(in.GetCached()), kit.Short(in.GetCacheWrite()))
	}
	calls := w.Number(in.GetCalls())
	notes := make([]string, 0, 4)
	if n := in.GetUnpriced(); n > 0 {
		notes = append(notes, w.N(n, "The cost leaves out %d call whose price is not known.", "The cost leaves out %d calls whose price is not known.", n))
	}
	if n := in.GetIncluded(); n > 0 {
		notes = append(notes, w.N(n, "%d call was covered by a subscription.", "%d calls were covered by a subscription.", n))
	}
	if n := in.GetToolsRead(); n > 0 && n < in.GetSessions() {
		notes = append(notes, w.N(n, "Tool counts come from the newest session.", "Tool counts come from the newest %d sessions.", n))
	}
	if n := in.GetSkillsRead(); n > 0 && n < in.GetSessions() {
		notes = append(notes, w.N(n, "Skill and message counts come from the newest session.", "Skill and message counts come from the newest %d sessions.", n))
	}
	models := in.GetModels()
	if len(models) > 5 {
		models = models[:5]
	}
	most := int64(1)
	for _, model := range models {
		most = max(most, model.GetInput()+model.GetOutput())
	}
	busiest := make([]m.Node, 0, len(models))
	for n, model := range models {
		used := model.GetInput() + model.GetOutput()
		busiest = append(busiest, sizeBar(th, "model:"+strconv.Itoa(n), model.GetModel(), float64(used)/float64(most),
			w.T("%s tokens, %s", kit.Short(used), w.N(model.GetSessions(), "%d session", "%d sessions", model.GetSessions()))))
	}
	return kit.Page(p.page, kit.Scroll("insights",
		kit.FactsWide([]kit.Fact{
			{Name: w.T("Profile"), Value: in.GetProfile()},
			{Name: w.T("Sessions"), Value: w.Number(in.GetSessions())},
			{Name: w.T("Messages"), Value: messages},
			{Name: w.T("Stored messages"), Value: stored},
			{Name: w.T("Tool calls"), Value: w.Number(in.GetToolCalls())},
			{Name: w.T("Active"), Value: active},
			{Name: w.T("Time in sessions"), Value: spent},
			{Name: w.T("Tokens"), Value: tokens},
			{Name: w.T("Cache"), Value: cache},
			{Name: w.T("Reasoning"), Value: insightsTokens(w, in.GetReasoning())},
			{Name: w.T("Model calls"), Value: calls},
			{Name: w.T("Estimated cost"), Value: kit.Cost(in.GetCost())},
			{Name: w.T("Billed"), Value: kit.Cost(in.GetActual())},
			{Name: w.T("Source"), Value: in.GetSource()},
		}, sizeName),
		kit.Quiet(th, strings.Join(notes, " ")),
		kit.Part(th, w.T("Busiest models"), sizeRows(busiest)),
		kit.Part(th, w.T("Where sessions came from"), insightsTallies(th, w, "source", in.GetSources())),
	))
})

// insightsTokens says a token count, and nothing when there are no tokens.
func insightsTokens(w *lang.Language, tokens int64) string {
	if tokens <= 0 {
		return ""
	}
	return w.T("%s tokens", kit.Short(tokens))
}

// insightsModels lists the models the period's sessions used, the busiest first, with each model's usage and cost.
var insightsModels = m.Component(func(c *m.Ctx, p insightsProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	return kit.Browse(kit.BrowseProps[*sessionsv1.ModelInsight]{
		Page: p.page, ID: "insights-models", Items: p.insights.GetModels(),
		Empty: kit.EmptyProps{Title: w.T("No model calls in this period")},
		Row: func(model *sessionsv1.ModelInsight) kit.Row {
			return kit.Row{Key: model.GetProvider() + "\x00" + model.GetModel(), Title: model.GetModel(), Note: model.GetProvider(), Plain: true,
				Badge: w.T("%s tokens", kit.Short(model.GetInput()+model.GetOutput()))}
		},
		Detail: func(model *sessionsv1.ModelInsight) m.Node {
			routes := make([]string, 0, 4)
			for _, row := range p.usage.GetRoutes() {
				if row.GetModel() == model.GetModel() && (model.GetProvider() == "" || row.GetProvider() == model.GetProvider()) {
					routes = append(routes, insightsUsage(w, row))
				}
			}
			for _, row := range p.usage.GetTasks() {
				if row.GetModel() == model.GetModel() && (model.GetProvider() == "" || row.GetProvider() == model.GetProvider()) {
					routes = append(routes, w.T("%s: %s", cmp.Or(row.GetTask(), w.T("Replies")), insightsUsage(w, row)))
				}
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, model.GetModel(), model.GetProvider()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Sessions"), Value: w.Number(model.GetSessions())},
					{Name: w.T("Model calls"), Value: w.Number(model.GetCalls())},
					{Name: w.T("Tokens in"), Value: kit.Short(model.GetInput())},
					{Name: w.T("Tokens out"), Value: kit.Short(model.GetOutput())},
					{Name: w.T("Cache read"), Value: insightsTokens(w, model.GetCacheRead())},
					{Name: w.T("Cache written"), Value: insightsTokens(w, model.GetCacheWrite())},
					{Name: w.T("Reasoning"), Value: insightsTokens(w, model.GetReasoning())},
					{Name: w.T("Tool calls"), Value: w.Number(model.GetToolCalls())},
					{Name: w.T("Estimated cost"), Value: kit.Cost(model.GetCost())},
					{Name: w.T("Billed"), Value: kit.Cost(model.GetActual())},
					{Name: w.T("Price not known"), Value: insightsCalls(w, model.GetUnpriced())},
					{Name: w.T("Covered by a subscription"), Value: insightsCalls(w, model.GetIncluded())},
				}),
				kit.Part(th, w.T("Helper tasks it served"), kit.Items(th, core.ToneInfo, model.GetTasks()...)),
				kit.Part(th, w.T("Since the period began"), kit.Items(th, core.ToneInfo, routes...)),
			)
		},
	})
})

// insightsCalls says a count of model calls, and nothing when there are no calls.
func insightsCalls(w *lang.Language, calls int64) string {
	if calls <= 0 {
		return ""
	}
	return w.N(calls, "%d call", "%d calls", calls)
}

// insightsUsage describes a row in the usage breakdown: its sessions, calls, tokens and cost.
func insightsUsage(w *lang.Language, row *sessionsv1.UsageRow) string {
	parts := make([]string, 0, 5)
	if n := row.GetSessions(); n > 0 {
		parts = append(parts, w.N(n, "%d session", "%d sessions", n))
	}
	if n := row.GetApiCalls(); n > 0 {
		parts = append(parts, w.N(n, "%d call", "%d calls", n))
	}
	if n := row.GetToolCalls(); n > 0 {
		parts = append(parts, w.N(n, "%d tool call", "%d tool calls", n))
	}
	parts = append(parts, w.T("%s tokens", kit.Short(row.GetInput()+row.GetOutput())))
	if cost := kit.Cost(max(row.GetActualCost(), row.GetEstimatedCost())); cost != "" {
		parts = append(parts, cost)
	}
	return strings.Join(parts, ", ")
}

// insightsActivity draws when the period's sessions started: day by day, by the hour of the day and by the day of the week.
var insightsActivity = m.Component(func(c *m.Ctx, p insightsProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	in := p.insights
	hours := in.GetHours()
	most := int64(1)
	for _, n := range hours {
		most = max(most, n)
	}
	byHour := make([]m.Node, 0, len(hours))
	for hour, n := range hours {
		at := time.Date(2001, time.January, 1, hour, 0, 0, 0, time.Local)
		byHour = append(byHour, sizeBar(th, "hour:"+strconv.Itoa(hour), w.Clock(at), float64(n)/float64(most), w.Number(n)))
	}
	weekdays := in.GetWeekdays()
	most = 1
	for _, n := range weekdays {
		most = max(most, n)
	}
	byDay := make([]m.Node, 0, len(weekdays))
	for day, n := range weekdays {
		// The weekdays start on Sunday, and the first of January 2023 was a Sunday.
		at := time.Date(2023, time.January, 1+day, 12, 0, 0, 0, time.Local)
		byDay = append(byDay, sizeBar(th, "weekday:"+strconv.Itoa(day), w.Day(at), float64(n)/float64(most), w.Number(n)))
	}
	return kit.Page(p.page, kit.Scroll("insights-activity",
		kit.Part(th, w.T("Sessions started each day"), insightsTallies(th, w, "day", in.GetPerDay())),
		kit.Part(th, w.T("By the hour they started"), sizeRows(byHour)),
		kit.Part(th, w.T("By the day of the week"), sizeRows(byDay)),
	))
})

// insightsTools draws which tools the period's sessions called, which results they stored, and the folders they worked in.
var insightsTools = m.Component(func(c *m.Ctx, p insightsProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	in := p.insights
	return kit.Page(p.page, kit.Scroll("insights-tools",
		kit.Part(th, w.T("Tool calls"), insightsTallies(th, w, "tool", in.GetTools())),
		kit.Part(th, w.T("Tool results stored"), insightsTallies(th, w, "result", in.GetToolResults())),
		kit.Part(th, w.T("Folders"), insightsTallies(th, w, "folder", in.GetDirectories())),
		kit.Part(th, w.T("Sources"), insightsTallies(th, w, "source", in.GetSources())),
	))
})

// insightsSkill is one of the profile's skills in the skills tab: one the period used, or one it did not.
type insightsSkill struct {
	// used is the skill the period used, and unused the one it did not
	used   *sessionsv1.SkillInsight
	unused *sessionsv1.UnusedSkill
}

// insightsSkills lists the skills the period's sessions loaded or edited, the busiest first, then the profile's skills they did not
// use.
var insightsSkills = m.Component(func(c *m.Ctx, p insightsProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	skills := p.insights.GetSkills()
	items := make([]insightsSkill, 0, len(skills.GetUsed())+len(skills.GetUnused()))
	for _, used := range skills.GetUsed() {
		items = append(items, insightsSkill{used: used})
	}
	for _, unused := range skills.GetUnused() {
		items = append(items, insightsSkill{unused: unused})
	}
	page := p.page
	if skills.GetLoads()+skills.GetEdits() > 0 {
		page.Note = w.T("%s, %s, %s", page.Note, w.N(skills.GetLoads(), "%d load", "%d loads", skills.GetLoads()),
			w.N(skills.GetEdits(), "%d edit", "%d edits", skills.GetEdits()))
	}
	return kit.Browse(kit.BrowseProps[insightsSkill]{
		Page: page, ID: "insights-skills", Items: items,
		Empty: kit.EmptyProps{Title: w.T("No skill was used in this period"),
			About: w.T("A skill is a set of instructions the agent loads when a task needs it.")},
		Row: func(item insightsSkill) kit.Row {
			if item.used != nil {
				return kit.Row{Key: "used:" + item.used.GetName(), Title: item.used.GetName(), Note: item.used.GetCategory(), Group: w.T("Used"),
					Badge: w.N(item.used.GetLoads(), "%d load", "%d loads", item.used.GetLoads()), Plain: true}
			}
			// Only a skill used before the period says when, so the list does not repeat that the others were never used.
			return kit.Row{Key: "unused:" + item.unused.GetName(), Title: item.unused.GetName(), Note: item.unused.GetCategory(),
				Group: w.T("Not used in this period"), Dim: true, Plain: true, Badge: kit.Since(w, insightsAt(item.unused.GetLast()))}
		},
		Detail: func(item insightsSkill) m.Node {
			if item.unused != nil {
				last := w.T("Never")
				if at := insightsAt(item.unused.GetLast()); !at.IsZero() {
					last = w.When(at)
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, item.unused.GetName(), item.unused.GetCategory()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Last used"), Value: last},
						{Name: w.T("Used in all"), Value: w.N(item.unused.GetUses(), "%d time", "%d times", item.unused.GetUses())},
					}),
				)
			}
			used := item.used
			trend := used.GetTrend()
			step := max(int(skills.GetStep()), 1)
			most := int64(1)
			for _, n := range trend {
				most = max(most, n)
			}
			now := time.Now()
			start := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()).AddDate(0, 0, 1-p.days)
			buckets := make([]m.Node, 0, len(trend))
			for n, count := range trend {
				buckets = append(buckets, sizeBar(th, "trend:"+strconv.Itoa(n), w.DayMonth(start.AddDate(0, 0, n*step)),
					float64(count)/float64(most), w.Number(count)))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, used.GetName(), used.GetCategory()),
				kit.FactsWide([]kit.Fact{
					{Name: w.T("Loaded"), Value: w.N(used.GetLoads(), "%d time", "%d times", used.GetLoads())},
					{Name: w.T("Edited"), Value: w.N(used.GetEdits(), "%d time", "%d times", used.GetEdits())},
					{Name: w.T("Share of all skill use"), Value: w.T("%s%%", w.Number(used.GetShare()))},
					{Name: w.T("Last used"), Value: kit.Since(w, insightsAt(used.GetLast()))},
					{Name: w.T("Sessions"), Value: w.Number(used.GetSessionCount())},
				}, sizeName),
				kit.Part(th, w.N(step, "Uses per day", "Uses per %d days", step), sizeRows(buckets)),
			)
		},
		Actions: func(item insightsSkill) []kit.Action {
			name := cmp.Or(item.used.GetName(), item.unused.GetName())
			acts := []kit.Action{{Key: "enter", Title: w.T("open skill"), Main: true, Run: func() {
				if !nav.Open("skills", "show "+name) {
					nav.Command("/skills show " + name)
				}
			}}}
			if sessions := item.used.GetSessions(); len(sessions) > 0 {
				newest := sessions[0]
				acts = append(acts, kit.Action{Key: "o", Title: w.T("newest session"), Run: func() { nav.Session(newest) }})
			}
			return acts
		},
	})
})

// insightsSpendProps are the data for drawing the spend tab: the tab's frame and data, and how reading the usage breakdown went.
type insightsSpendProps struct {
	// props are the view's frame and data
	props insightsProps
	// problem says why the usage breakdown could not be read, and ready says it was read at least once
	problem string
	ready   bool
}

// insightsSpend draws the period's usage breakdown: day by day, by model and provider, and by the helper tasks that ran beside the replies.
var insightsSpend = m.Component(func(c *m.Ctx, p insightsSpendProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	if !p.ready {
		return kit.Page(p.props.page, kit.Empty(kit.EmptyProps{Loading: p.problem == "", Problem: p.problem}))
	}
	usage := p.props.usage
	bars := func(key string, rows []*sessionsv1.UsageRow, name func(*sessionsv1.UsageRow) string) m.Node {
		most := int64(1)
		for _, row := range rows {
			most = max(most, row.GetInput()+row.GetOutput())
		}
		nodes := make([]m.Node, 0, len(rows))
		for n, row := range rows {
			nodes = append(nodes, sizeBar(th, key+":"+strconv.Itoa(n), name(row), float64(row.GetInput()+row.GetOutput())/float64(most),
				insightsUsage(w, row)))
		}
		return sizeRows(nodes)
	}
	route := func(row *sessionsv1.UsageRow) string {
		model := cmp.Or(row.GetModel(), w.T("No model"))
		if row.GetProvider() == "" {
			return model
		}
		return w.T("%s, %s", model, row.GetProvider())
	}
	totals := usage.GetTotals()
	count := func(n int64) string {
		if n <= 0 {
			return ""
		}
		return w.Number(n)
	}
	tokens := func(n int64) string {
		if n <= 0 {
			return ""
		}
		return kit.Short(n)
	}
	return kit.Page(p.props.page, kit.Scroll("insights-spend",
		kit.FactsWide([]kit.Fact{
			{Name: w.T("Sessions"), Value: count(totals.GetSessions())},
			{Name: w.T("Model calls"), Value: count(totals.GetApiCalls())},
			{Name: w.T("Tool calls"), Value: count(totals.GetToolCalls())},
			{Name: w.T("Tokens in"), Value: tokens(totals.GetInput())},
			{Name: w.T("Tokens out"), Value: tokens(totals.GetOutput())},
			{Name: w.T("Cache read"), Value: tokens(totals.GetCacheRead())},
			{Name: w.T("Cache written"), Value: tokens(totals.GetCacheWrite())},
			{Name: w.T("Reasoning"), Value: tokens(totals.GetReasoning())},
			{Name: w.T("Estimated cost"), Value: kit.Cost(totals.GetEstimatedCost())},
			{Name: w.T("Billed"), Value: kit.Cost(totals.GetActualCost())},
			{Name: w.T("Last used"), Value: kit.Since(w, insightsAt(totals.GetLastUsed()))},
		}, sizeName),
		kit.Part(th, w.T("Day by day"), bars("daily", usage.GetDaily(), func(row *sessionsv1.UsageRow) string { return insightsDay(w, row.GetDay()) })),
		kit.Part(th, w.T("By model and provider"), bars("route", usage.GetRoutes(), route)),
		kit.Part(th, w.T("Replies by model and provider"), bars("call", usage.GetCallRoutes(), route)),
		kit.Part(th, w.T("Helper tasks"), bars("task", usage.GetTasks(), func(row *sessionsv1.UsageRow) string {
			return w.T("%s, %s", cmp.Or(row.GetTask(), w.T("Replies")), route(row))
		})),
		kit.Part(th, w.T("Sessions by model"), bars("model", usage.GetModels(), func(row *sessionsv1.UsageRow) string {
			return cmp.Or(row.GetModel(), w.T("No model"))
		})),
	))
})

// insightsStandout is one session that stands out in the period, and why.
type insightsStandout struct {
	// session is the session
	session *sessionsv1.Session
	// kind is what it stands out by: "longest", "messages", "tokens" or "tools", and value how much of it
	kind  string
	value float64
}

// insightsStandouts lists the sessions that stand out in the period: the one that ran longest, and the ones with the most messages,
// tokens and tool calls. Each opens in the conversation.
var insightsStandouts = m.Component(func(c *m.Ctx, p insightsProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	items := make([]insightsStandout, 0, len(p.insights.GetNotable())+1)
	for _, notable := range p.insights.GetNotable() {
		items = append(items, insightsStandout{session: notable.GetSession(), kind: notable.GetKind(), value: notable.GetValue()})
	}
	if longest := p.insights.GetLongest(); longest.GetId() != "" {
		items = append(items, insightsStandout{session: longest, kind: "messages", value: float64(longest.GetMessages())})
	}
	seen := map[string]bool{}
	items = slices.DeleteFunc(items, func(item insightsStandout) bool {
		key := item.kind + "\x00" + item.session.GetId()
		if seen[key] || item.session.GetId() == "" {
			return true
		}
		seen[key] = true
		return false
	})
	why := func(item insightsStandout) string {
		switch item.kind {
		case "longest":
			return w.T("Ran longest, %s", kit.Took(time.Duration(item.value*float64(time.Second))))
		case "messages":
			return w.T("Most messages, %s", w.Number(int64(item.value)))
		case "tokens":
			return w.T("Most tokens, %s", kit.Short(int64(item.value)))
		case "tools":
			return w.T("Most tool calls, %s", w.Number(int64(item.value)))
		}
		return w.T("%s, %s", item.kind, w.Number(item.value))
	}
	return kit.Browse(kit.BrowseProps[insightsStandout]{
		Page: p.page, ID: "insights-standouts", Items: items,
		Empty: kit.EmptyProps{Title: w.T("No session stands out in this period")},
		Row: func(item insightsStandout) kit.Row {
			session := item.session
			return kit.Row{Key: item.kind + "\x00" + session.GetId(), Title: kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), w.T("Untitled"))),
				Note: why(item), Plain: true}
		},
		Detail: func(item insightsStandout) m.Node {
			session := item.session
			usage := session.GetUsage()
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), w.T("Untitled"))), why(item)),
				kit.Facts([]kit.Fact{
					{Name: w.T("Started"), Value: insightsStamp(w, session.GetCreated())},
					{Name: w.T("Last active"), Value: kit.Since(w, insightsAt(session.GetUpdated()))},
					{Name: w.T("Messages"), Value: w.Number(session.GetMessages())},
					{Name: w.T("Tool calls"), Value: w.Number(session.GetToolCalls())},
					{Name: w.T("Model"), Value: session.GetModel(), Code: true},
					{Name: w.T("Provider"), Value: session.GetProvider()},
					{Name: w.T("Tokens"), Value: w.T("%s in, %s out", kit.Short(usage.GetInput()), kit.Short(usage.GetOutput()))},
					{Name: w.T("Cost"), Value: kit.Cost(max(usage.GetActualCost(), usage.GetEstimatedCost()))},
					{Name: w.T("Folder"), Value: kit.Tilde(cmp.Or(session.GetWorkspace(), session.GetDirectory())), Code: true},
					{Name: w.T("Source"), Value: cmp.Or(session.GetSourceTitle(), session.GetSource())},
				}),
			)
		},
		Actions: func(item insightsStandout) []kit.Action {
			id := item.session.GetId()
			return []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Run: func() { nav.Session(id) }}}
		},
	})
})
