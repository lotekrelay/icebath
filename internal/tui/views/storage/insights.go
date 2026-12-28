package storage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// usualDays is the default number of days that the insights and usage views cover.
const usualDays = 30

// knowing is the insights view's state. It outlives the components.
type knowing struct {
	profile string
	tab     *state.Store[string]
	days    *state.Store[int32]
	source  *state.Store[string] // Session source. Empty means every source.
	session *state.Store[chosen] // Session for the recap and the inventory. An empty ID means the chat's session.
	rows    map[string]*state.Store[string]
}

// row returns the store that keeps a table's selection.
func (k *knowing) row(table string) *state.Store[string] {
	if k.rows[table] == nil {
		k.rows[table] = state.NewStore("")
	}
	return k.rows[table]
}

// renderInsights returns the insights view for "[days] [source] [--days N] [--source name]", the same argument that /insights takes.
func renderInsights(arg string) element.Node {
	profile, rest := splitProfile(arg)
	k := &knowing{
		profile: profile, tab: state.NewStore("overview"), days: state.NewStore(int32(usualDays)), source: state.NewStore(""),
		session: state.NewStore(chosen{}), rows: map[string]*state.Store[string]{},
	}
	given := parse(rest, "days", "source")
	for _, word := range append([]string{given.value("days")}, given.words...) {
		if days, err := strconv.ParseInt(word, 10, 32); err == nil && days > 0 {
			k.days.Set(int32(days))
		} else if word != "" {
			k.source.Set(word)
		}
	}
	if source := given.value("source"); source != "" {
		k.source.Set(source)
	}
	return insights(k)
}

// askDays asks how many days a view should cover.
func askDays(env *kit.Env, set func(days int32)) {
	options := make([]kit.Choice, 0, 5)
	for _, days := range []int32{1, 7, 30, 90, 365} {
		options = append(options, kit.Choice{Value: strconv.Itoa(int(days)), Label: period(days)})
	}
	env.Choose(kit.Choosing{Title: kit.T("How many days to look back"), Options: options, Custom: true, Pick: func(_ context.Context, value string) error {
		days, err := strconv.ParseInt(strings.TrimSpace(value), 10, 32)
		if err != nil || days <= 0 {
			return errors.New(kit.T("Enter a number of days, such as 14."))
		}
		set(int32(days))
		return nil
	}})
}

// insights shows the activity and usage in recent sessions.
var insights = component.New(func(c *state.Ctx, k *knowing) element.Node {
	env := kit.Use(c)
	days, source, tab := state.Use(c, k.days), state.Use(c, k.source), state.Use(c, k.tab)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.InsightsResponse, error) {
		return stored(env).Insights(ctx, &sessionsv1.InsightsRequest{Profile: k.profile, Days: days, Source: source})
	}, days, source)
	about := period(days)
	if source != "" {
		about = kit.T("%s, only sessions from %s", about, sourceName(read.Value, source))
	}
	one := tab == "recap" || tab == "inventory"
	if one {
		about = ""
	}
	of := func(render func(r *sessionsv1.InsightsResponse) element.Node) element.Node {
		return kit.Load(read, func(r *sessionsv1.InsightsResponse) element.Node {
			if r.GetSessions() == 0 && r.GetCalls() == 0 {
				return kit.Empty(kit.T("There are no sessions in this period. Choose more days or every source."))
			}
			return render(r)
		})
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Days"), Key: "d", Hidden: one, Do: func() { askDays(env, k.days.Set) }},
		{Label: kit.T("Source"), Key: "s", Hidden: one, Do: func() {
			options := []kit.Choice{{Value: "", Label: kit.T("Every source")}}
			for _, t := range read.Value.GetSources() {
				options = append(options, kit.Choice{Value: t.GetName(), Label: kit.Or(t.GetTitle(), sourceOf(t.GetName())), About: kit.Number(t.GetCount())})
			}
			env.Choose(kit.Choosing{Title: kit.T("Session source"), Options: options, Custom: true, Pick: func(_ context.Context, value string) error {
				k.source.Set(strings.TrimSpace(value))
				return nil
			}})
		}},
		{Label: kit.T("Every source"), Key: "a", Hidden: one || source == "", Do: func() { k.source.Set("") }},
		{Label: kit.T("Tokens and costs"), Key: "u", Hidden: one, Do: func() { env.Open("usage", "") }},
		{Label: kit.T("Reload"), Key: "r", Hidden: one, Do: read.Reload},
	}},
		aboutProfile(k.profile),
		tabs(tabsProps{at: k.tab, all: []kit.Tab{
			{ID: "overview", Label: kit.T("Overview"), Content: of(totals)},
			{ID: "models", Label: kit.T("Models"), Content: of(func(r *sessionsv1.InsightsResponse) element.Node { return modelsPart(modelsProps{r: r, k: k}) })},
			{ID: "activity", Label: kit.T("Activity"), Content: of(activity)},
			{ID: "tools", Label: kit.T("Tools"), Content: of(toolUse)},
			{ID: "skills", Label: kit.T("Skills"), Content: of(func(r *sessionsv1.InsightsResponse) element.Node {
				return skillsPart(modelsProps{r: r, k: k})
			})},
			{ID: "notable", Label: kit.T("Notable"), Content: of(func(r *sessionsv1.InsightsResponse) element.Node {
				return notablePart(modelsProps{r: r, k: k})
			})},
			{ID: "recap", Label: kit.T("Recap"), Content: sessionPart(sessionPartProps{k: k, render: recapPage})},
			{ID: "inventory", Label: kit.T("Inventory"), Content: sessionPart(sessionPartProps{k: k, render: inventoryPage, none: true})},
		}}),
	)
})

// sourceName returns the server's name for a source.
func sourceName(r *sessionsv1.InsightsResponse, name string) string {
	for _, t := range r.GetSources() {
		if t.GetName() == name && t.GetTitle() != "" {
			return t.GetTitle()
		}
	}
	return sourceOf(name)
}

// totals shows the combined numbers for all sessions and the session sources.
func totals(r *sessionsv1.InsightsResponse) element.Node {
	active, average := "", ""
	if r.GetFinished() > 0 {
		total := time.Duration(r.GetActiveHours() * float64(time.Hour))
		active, average = kit.Span(total.Round(time.Minute)), kit.Span((total / time.Duration(r.GetFinished())).Round(time.Minute))
	}
	cost := dollars(r.GetCost())
	var except []string
	if n := r.GetUnpriced(); n > 0 {
		except = append(except, kit.N(n, "without %d call with an unknown price", "without %d calls with an unknown price", n))
	}
	if n := r.GetIncluded(); n > 0 {
		except = append(except, kit.N(n, "%d call was covered by a subscription", "%d calls were covered by a subscription", n))
	}
	if len(except) > 0 {
		cost += " (" + strings.Join(except, ", ") + ")"
	}
	billed := ""
	if r.GetActual() > 0 {
		billed = dollars(r.GetActual())
	}
	return focused(scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Sessions"), Value: kit.Number(r.GetSessions())},
			kit.Fact{Label: kit.T("Messages"), Value: kit.T("%s: %s from you, %s from the agent, %s tool results", kit.Number(r.GetMessages()),
				kit.Number(r.GetUserMessages()), kit.Number(r.GetAssistantMessages()), kit.Number(r.GetToolMessages()))},
			kit.Fact{Label: kit.T("Stored messages"), Value: kit.Number(r.GetStoredMessages()),
				Hint: kit.T("Includes messages that were undone, summarized or hidden.")},
			kit.Fact{Label: kit.T("Tool calls"), Value: kit.Number(r.GetToolCalls())},
			kit.Fact{Label: kit.T("Model calls"), Value: kit.Number(r.GetCalls())},
			kit.Fact{Label: kit.T("Days in use"), Value: kit.T("%d of %d, at most %d in a row", r.GetActiveDays(), r.GetDays(), r.GetStreak())},
			kit.Fact{Label: kit.T("Time in sessions"), Value: active},
			kit.Fact{Label: kit.T("Average session"), Value: average},
		),
		kit.Section(kit.T("Tokens"), kit.Facts(
			kit.Fact{Label: kit.T("Read"), Value: kit.Number(r.GetInput())},
			kit.Fact{Label: kit.T("Read from the cache"), Value: kit.Number(r.GetCached())},
			kit.Fact{Label: kit.T("Written to the cache"), Value: kit.Number(r.GetCacheWrite())},
			kit.Fact{Label: kit.T("Written"), Value: kit.Number(r.GetOutput())},
			kit.Fact{Label: kit.T("Used for thinking"), Value: kit.Number(r.GetReasoning())},
			kit.Fact{Label: kit.T("Estimated cost"), Value: cost},
			kit.Fact{Label: kit.T("Billed by providers"), Value: billed},
		)),
		tallies(kit.T("Session sources"), named(r.GetSources())),
	))
}

// named returns the source counts with readable source names.
func named(all []*sessionsv1.Tally) []*sessionsv1.Tally {
	out := make([]*sessionsv1.Tally, len(all))
	for i, t := range all {
		out[i] = proto.CloneOf(t)
		out[i].Title = kit.Or(t.GetTitle(), sourceOf(t.GetName()))
	}
	return out
}

// tallies shows counts as bars.
func tallies(title string, all []*sessionsv1.Tally) element.Node {
	most := int64(0)
	for _, t := range all {
		most = max(most, t.GetCount())
	}
	if most == 0 {
		return nil
	}
	facts := make([]kit.Fact, 0, len(all))
	for _, t := range all {
		name := kit.Or(t.GetTitle(), t.GetName(), kit.T("Unknown"))
		text := kit.Number(t.GetCount())
		if t.GetShare() > 0 {
			text = sum(text, percent(t.GetShare()))
		}
		if t.GetTokens() > 0 {
			text = sum(text, kit.T("%s tokens", kit.Number(t.GetTokens())))
		}
		if t.GetCost() > 0 {
			text = sum(text, dollars(t.GetCost()))
		}
		facts = append(facts, kit.Fact{Label: name, Node: barLine(t.GetCount(), most, text)})
	}
	return kit.Section(title, kit.Facts(facts...))
}

// activity shows when the user worked and in which folders.
func activity(r *sessionsv1.InsightsResponse) element.Node {
	days := make([]*sessionsv1.Tally, 0, len(r.GetPerDay()))
	for _, t := range r.GetPerDay() {
		if t.GetCount() > 0 {
			days = append(days, t)
		}
	}
	weekdays := make([]*sessionsv1.Tally, 0, 7)
	all := int64(0)
	for _, n := range r.GetWeekdays() {
		all += n
	}
	for i, n := range r.GetWeekdays() {
		weekdays = append(weekdays, &sessionsv1.Tally{Name: weekday(i), Count: n, Share: 100 * float64(n) / float64(max(all, 1))})
	}
	return focused(scroll(
		kit.Section(kit.T("Sessions started by hour"),
			component.Text(spark(r.GetHours())), kit.Quiet("0     6     12    18    ")),
		tallies(kit.T("By weekday"), weekdays),
		tallies(kit.T("By day"), days),
		tallies(kit.T("Folders"), r.GetDirectories()),
	))
}

// weekday returns a weekday's name. It counts from Sunday, like the server.
func weekday(i int) string {
	names := []string{kit.T("Sunday"), kit.T("Monday"), kit.T("Tuesday"), kit.T("Wednesday"), kit.T("Thursday"), kit.T("Friday"), kit.T("Saturday")}
	return names[i%len(names)]
}

// toolUse shows which tools the agent called and how often.
func toolUse(r *sessionsv1.InsightsResponse) element.Node {
	if len(r.GetTools()) == 0 && len(r.GetToolResults()) == 0 {
		return kit.Empty(kit.T("The agent did not use any tools in this period."))
	}
	return focused(scroll(
		kit.Quiet(kit.N(r.GetToolsRead(), "Counted in the newest %d session.", "Counted in the newest %d sessions and the sessions they continue.", r.GetToolsRead())),
		tallies(kit.T("Calls"), r.GetTools()),
		tallies(kit.T("Stored results"), r.GetToolResults()),
	))
}

// modelsProps are the props for the tabs with a table.
type modelsProps struct {
	r *sessionsv1.InsightsResponse
	k *knowing
}

// modelsPart is a table with the models used.
var modelsPart = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	env := kit.Use(c)
	key := func(m *sessionsv1.ModelInsight) string { return m.GetProvider() + "/" + m.GetModel() }
	all := props.r.GetModels()
	selected := rowsOf(c, props.k.row("models"), all, key)
	return focused(kit.Table(kit.TableProps[*sessionsv1.ModelInsight]{
		Label: kit.T("Models"), Items: all, Key: key, Selected: selected, NoSort: true, Empty: kit.T("No model was called in this period."),
		Columns: []kit.Column[*sessionsv1.ModelInsight]{
			{Title: kit.T("Model"), Width: style.Fr(2), Text: func(m *sessionsv1.ModelInsight) string { return kit.Or(m.GetModel(), kit.T("Unknown")) }},
			{Title: kit.T("Provider"), Width: style.Fr(1), Quiet: true, Text: (*sessionsv1.ModelInsight).GetProvider},
			{Title: kit.T("Sessions"), Width: 9, Align: style.End, Text: func(m *sessionsv1.ModelInsight) string { return count(m.GetSessions()) }},
			{Title: kit.T("Calls"), Width: 8, Align: style.End, Text: func(m *sessionsv1.ModelInsight) string { return count(m.GetCalls()) }},
			{Title: kit.T("Read"), Width: 12, Align: style.End, Text: func(m *sessionsv1.ModelInsight) string {
				return count(m.GetInput() + m.GetCacheRead() + m.GetCacheWrite())
			}},
			{Title: kit.T("Written"), Width: 11, Align: style.End, Text: func(m *sessionsv1.ModelInsight) string { return count(m.GetOutput()) }},
			{Title: kit.T("Cost"), Width: 9, Align: style.End, Text: func(m *sessionsv1.ModelInsight) string { return dollars(m.GetCost()) }},
		},
		OnOpen: func(m *sessionsv1.ModelInsight) { env.Show(kit.Or(m.GetModel(), kit.T("Unknown")), kit.DetailOf(m)) },
	}))
})

// skillRow is a used or unused skill.
type skillRow struct {
	name, category string
	used           *sessionsv1.SkillInsight
	unused         *sessionsv1.UnusedSkill
}

// skillsPart is the skills table. Used skills come first.
var skillsPart = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	env := kit.Use(c)
	s := props.r.GetSkills()
	var all []skillRow
	for _, u := range s.GetUsed() {
		all = append(all, skillRow{name: u.GetName(), category: u.GetCategory(), used: u})
	}
	for _, u := range s.GetUnused() {
		all = append(all, skillRow{name: u.GetName(), category: u.GetCategory(), unused: u})
	}
	selected := rowsOf(c, props.k.row("skills"), all, func(r skillRow) string { return r.name })
	note := kit.T("%s loads and %s edits, with %d of %d skills in use.", kit.Number(s.GetLoads()), kit.Number(s.GetEdits()), len(s.GetUsed()), s.GetKnown())
	if !s.GetRead() {
		note = kit.T("%s loads and %s edits. The unused skills could not be listed.", kit.Number(s.GetLoads()), kit.Number(s.GetEdits()))
	}
	return column(
		kit.Quiet(note),
		focused(kit.Table(kit.TableProps[skillRow]{
			Label: kit.T("Skills"), Items: all, Key: func(r skillRow) string { return r.name }, Selected: selected, NoSort: true, Filter: len(all) > 10,
			Empty: kit.T("The profile has no skills."),
			Columns: []kit.Column[skillRow]{
				{Title: kit.T("Skill"), Width: style.Fr(2), Text: func(r skillRow) string { return r.name }},
				{Title: kit.T("Category"), Width: style.Fr(1), Quiet: true, Text: func(r skillRow) string { return r.category }},
				{Title: kit.T("Loads"), Width: 7, Align: style.End, Text: func(r skillRow) string { return count(r.used.GetLoads()) }},
				{Title: kit.T("Edits"), Width: 7, Align: style.End, Text: func(r skillRow) string { return count(r.used.GetEdits()) }},
				{Title: kit.T("Over time"), Width: 16, Text: func(r skillRow) string {
					if r.used == nil {
						return ""
					}
					return spark(r.used.GetTrend())
				}},
				{Title: kit.T("Last used"), Width: 18, Text: func(r skillRow) string {
					switch {
					case r.used != nil:
						return kit.Short(at(r.used.GetLast()))
					case r.unused.GetLast() == nil:
						return kit.T("Never")
					}
					return kit.Short(at(r.unused.GetLast()))
				}},
			},
			OnOpen: func(r skillRow) {
				if r.used == nil {
					env.Show(r.name, kit.DetailOf(r.unused))
					return
				}
				options := make([]kit.Choice, len(r.used.GetSessions()))
				for i, id := range r.used.GetSessions() {
					options[i] = kit.Choice{Value: id}
				}
				env.Choose(kit.Choosing{Title: kit.T("Sessions that used %s", r.name), Options: options, Pick: func(_ context.Context, id string) error {
					env.Push(kit.T("Recap"), recapPage(id, props.k.profile))
					return nil
				}})
			},
		})),
	)
})

// notablePart is a table with the sessions that stand out.
var notablePart = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	env := kit.Use(c)
	all := props.r.GetNotable()
	selected := rowsOf(c, props.k.row("notable"), all, (*sessionsv1.NotableSession).GetKind)
	kinds := map[string]string{
		"longest": kit.T("Longest"), "messages": kit.T("Most messages"), "tokens": kit.T("Most tokens"), "tools": kit.T("Most tool calls"),
	}
	return focused(kit.Table(kit.TableProps[*sessionsv1.NotableSession]{
		Label: kit.T("Notable sessions"), Items: all, Key: (*sessionsv1.NotableSession).GetKind, Selected: selected, NoSort: true,
		Empty: kit.T("No session stands out."),
		Columns: []kit.Column[*sessionsv1.NotableSession]{
			{Title: kit.T("Record"), Width: 18, Text: func(n *sessionsv1.NotableSession) string {
				return kit.Or(kinds[n.GetKind()], kit.Humanize(n.GetKind()))
			}},
			{Title: kit.T("Amount"), Width: 20, Text: func(n *sessionsv1.NotableSession) string {
				if n.GetKind() == "longest" {
					return kit.Span(time.Duration(n.GetValue() * float64(time.Second)).Round(time.Second))
				}
				return kit.Number(int64(n.GetValue()))
			}},
			{Title: kit.T("Session"), Width: style.Fr(1), Text: func(n *sessionsv1.NotableSession) string { return titleOf(n.GetSession()) }},
			{Title: kit.T("Last used"), Width: 18, Text: func(n *sessionsv1.NotableSession) string { return kit.Short(usedAt(n.GetSession())) }},
		},
		OnOpen: func(n *sessionsv1.NotableSession) {
			env.Push(titleOf(n.GetSession()), recapPage(n.GetSession().GetId(), props.k.profile))
		},
		Actions: func(n *sessionsv1.NotableSession) []kit.Action {
			return []kit.Action{{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(n.GetSession().GetId(), props.k.profile) }}}
		},
	}))
})
