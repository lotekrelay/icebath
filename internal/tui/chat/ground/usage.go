package ground

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// usageView shows what the conversation has used: tokens by kind, calls and cost, for the main model, the helpers and the subagents.
var usageView = component.View(func(c *state.Ctx) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	if chat.ID == "" {
		return note("Usage", "Nothing is used yet. The first message starts the count.")
	}
	return usageSheet(words)
})

var usageSheet = component.New(func(c *state.Ctx, words *lang.Language) element.Node {
	chat := state.Use(c, thread.Current)
	now := chat.State()
	working := "" // Changes with everything the subagents tell about themselves.
	if talk, has := chat.Now(); has {
		for _, a := range talk.Subagents() {
			working += a.GetId() + a.GetStatus() + strconv.Itoa(int(a.GetApiCalls()+a.GetToolCount())) + " "
		}
	}
	used := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (spent, error) {
		return readSpent(ctx, conn, chat.Profile, chat.ID)
	}, chat.ID, chat.Profile).On(c, link.TopicSessions), now.GetCost(), now.GetReplyOutput(), now.GetContextUsed(), chat.Busy(), working)
	ask := ui.Can("Limits of the account", "l", func() { chat.Say("/usage") })
	ask.Description = "The server answers in the conversation with what the account has left."
	ask.Disabled = !chat.Mine()
	ui.UseCommands(c, ask)
	return ui.Page(nil, component.Col(component.Props{Style: ui.Fill}, ui.Show(used, func(s spent) element.Node {
		return sheet("Usage", totals(words, s.session), pace(words, now, s.session.GetUsage()), helperLines(words, s.session.GetHelpers()), agentLines(words, s.agents), modelLines(words, s))
	})), foot(ask))
})

// spent is what a conversation and its subagents have used.
type spent struct {
	session *sessionsv1.Session
	agents  []agent
}

// agent is a subagent of the conversation, whichever reply started it, or of another subagent.
type agent struct {
	id, goal, model string
	usage           *sessionsv1.Usage
}

// readSpent reads the usage of a session and of every subagent under it. Each subagent works in a session of its own, which the server lists
// with its parent. The sessions a summary split off belong to the ones they continue.
func readSpent(ctx context.Context, conn link.Conn, profile, id string) (spent, error) {
	sessions := sessionsv1connect.NewSessionServiceClient(conn)
	got, err := sessions.Get(ctx, &sessionsv1.GetRequest{Id: id, Profile: profile})
	if err != nil {
		return spent{}, err
	}
	out := spent{session: got.GetSession()}
	first := out.session
	if root := first.GetConversationId(); root != "" && root != id {
		began, err := sessions.Get(ctx, &sessionsv1.GetRequest{Id: root, Profile: profile})
		if err != nil {
			return spent{}, err
		}
		first = began.GetSession()
	}
	listed, err := sessions.List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: profile, StartedAfter: first.GetCreated(), Relations: []string{"subagent", "continuation"},
		IncludeChildren: true, IncludeArchived: true, IncludeHidden: true, IncludeEmpty: true}})
	if err != nil {
		return spent{}, err
	}
	const own = -1 // The place of the conversation itself among the subagents.
	at := map[string]int{id: own, first.GetId(): own}
	left := listed.GetSessions()
	slices.SortStableFunc(left, func(a, b *sessionsv1.Session) int { return a.GetCreated().AsTime().Compare(b.GetCreated().AsTime()) })
	for grew := true; grew; { // A parent can be listed after its child when both began in the same second.
		grew = false
		left = slices.DeleteFunc(left, func(s *sessionsv1.Session) bool {
			under, known := at[s.GetParentId()]
			if !known {
				return false
			}
			grew = true
			if s.GetRelation() == "subagent" {
				under = len(out.agents)
				out.agents = append(out.agents, agent{id: s.GetId(), goal: goalOf(cmp.Or(s.GetPreview(), s.GetTitle(), s.GetSubagentId())), model: s.GetModel(), usage: &sessionsv1.Usage{}})
			}
			at[s.GetId()] = under
			if under != own {
				add(out.agents[under].usage, s.GetUsage())
			}
			return true
		})
	}
	return out, nil
}

// add counts more usage into u.
func add(u, more *sessionsv1.Usage) {
	u.Input += more.GetInput()
	u.Output += more.GetOutput()
	u.CacheRead += more.GetCacheRead()
	u.CacheWrite += more.GetCacheWrite()
	u.Reasoning += more.GetReasoning()
	u.ApiCalls += more.GetApiCalls()
	u.EstimatedCost += more.GetEstimatedCost()
	u.ActualCost += more.GetActualCost()
}

// prompted returns every token the model read, from the cache or not.
func prompted(u *sessionsv1.Usage) int64 { return u.GetInput() + u.GetCacheRead() + u.GetCacheWrite() }

// totals shows the tokens of the conversation by kind, with their cost.
func totals(words *lang.Language, s *sessionsv1.Session) element.Node {
	u := s.GetUsage()
	read, wrote := prompted(u), u.GetOutput()
	line := func(label string, tokens int64) element.Node {
		return partLine(words, label, tokens, max(read, wrote, 1), read+wrote)
	}
	rows := []element.Node{line("Read, new", u.GetInput()), line("Read, cached", u.GetCacheRead()), line("Put in cache", u.GetCacheWrite()), line("Written", wrote),
		partLine(words, "Together", read+wrote, 0, read+wrote)}
	if u.GetReasoning() > 0 {
		rows = append(rows, ui.Quiet(words.Number(u.GetReasoning())+" of the written tokens were reasoning.", ui.Prose))
	}
	said, note := costOf(words, u)
	if under := s.GetHelpers()[forSubagents]; briefCost(under) != "" {
		note = append(note, "It includes what the subagents cost, "+briefCost(under)+".")
	}
	facts := []ui.Fact{{Label: "Model calls", Value: words.Number(u.GetApiCalls())}, {Label: "Cost", Value: said, Notes: note}}
	if u.GetTier() != "" {
		facts = append(facts, ui.Fact{Label: "Speed", Value: u.GetTier()})
	}
	return element.Fragment(group("Tokens", rows...), ui.Sheet(facts...))
}

// forSubagents is where the server notes what the subagents cost. That is part of the cost of the conversation, and their tokens are not.
const forSubagents = "subagent"

// costOf says what usage cost, and how sure that is. A cost the server does not know is never a zero.
func costOf(words *lang.Language, u *sessionsv1.Usage) (string, []string) {
	var note []string
	if source := u.GetCostSource(); source != "" && source != "none" {
		note = []string{cmp.Or(sources[source], "Price from "+strings.ReplaceAll(source, "_", " ")+".")}
	}
	switch {
	case u.GetBilled() || u.GetActualCost() > 0:
		return dollars(u.GetActualCost()), []string{"Billed by the provider."}
	case u.GetCostStatus() == "included" || u.GetMode() == "subscription_included":
		return "Included in your plan", nil
	case u.GetEstimatedCost() > 0:
		return "About " + dollars(u.GetEstimatedCost()), note
	case u.GetApiCalls() == 0:
		return "Nothing yet", nil
	}
	return "Not known", []string{"The server has no price for this model."}
}

// sources says where a price is from, by the names the server gives.
var sources = map[string]string{"provider_models_api": "At the provider's own prices.", "endpoint_models_api": "At the provider's own prices.",
	"models.dev": "At the prices of models.dev.", forSubagents: "At the prices of the subagents' models."}

// dollars writes an amount with cents, and with more places when it is less than a cent.
func dollars(amount float64) string {
	if amount > 0 && amount < 0.01 {
		return "$" + strconv.FormatFloat(amount, 'f', 4, 64)
	}
	return "$" + strconv.FormatFloat(amount, 'f', 2, 64)
}

// pace shows how fast the model answers and how much of the prompt came from the cache.
func pace(words *lang.Language, now *agentv1.State, u *sessionsv1.Usage) element.Node {
	var facts []ui.Fact
	if now.GetLatency() > 0 {
		facts = append(facts, ui.Fact{Label: "A call takes", Value: words.Span(time.Duration(now.GetLatency()*1000) * time.Millisecond)})
	}
	if now.GetTokensPerSecond() > 0 {
		facts = append(facts, ui.Fact{Label: "Writes", Value: words.Number(int64(math.Round(now.GetTokensPerSecond()))) + " tokens a second"})
	}
	if read := prompted(u); read > 0 {
		facts = append(facts, ui.Fact{Label: "Cache hits", Value: shareOf(words, u.GetCacheRead(), read) + " of what the model read"})
	}
	if len(facts) == 0 {
		return nil
	}
	return group("Pace", ui.Sheet(facts...))
}

// spending is a line of who used what.
func spending(words *lang.Language, key, name string, tokens, calls int64, cost ...element.Node) element.Node {
	return component.Row(component.Props{Key: key, Gap: 1, FlexShrink: style.Off}, component.Text(name, ui.Line, ui.Fill), number(words.Number(tokens), 9),
		number(count(words, calls, "call", "calls"), 10), element.Fragment(cost...))
}

// helperLines shows the calls the server made beside the conversation, such as for a title or a summary. The main count leaves them out.
func helperLines(words *lang.Language, helpers map[string]*sessionsv1.Usage) element.Node {
	var rows []element.Node
	for _, task := range slices.Sorted(maps.Keys(helpers)) {
		u := helpers[task]
		if task == forSubagents || prompted(u)+u.GetOutput()+u.GetApiCalls() == 0 && briefCost(u) == "" {
			continue
		}
		rows = append(rows, spending(words, task, plainName(task), prompted(u)+u.GetOutput(), u.GetApiCalls(), number(briefCost(u), 11)))
	}
	if len(rows) == 0 {
		return nil
	}
	return group("Helpers, counted apart", rows...)
}

// briefCost writes a cost in a column: "~" before an estimate, and nothing when the server knows none.
func briefCost(u *sessionsv1.Usage) string {
	switch {
	case u.GetActualCost() > 0:
		return dollars(u.GetActualCost())
	case u.GetEstimatedCost() > 0:
		return "~" + dollars(u.GetEstimatedCost())
	}
	return ""
}

// goalOf returns what a subagent was asked to do, on one line. The server adds instructions for a worktree of its own after it.
func goalOf(text string) string {
	goal, _, _ := strings.Cut(text, "[WORKTREE ISOLATION]")
	return oneLine(goal)
}

// agentLines shows what each subagent of the conversation used.
func agentLines(words *lang.Language, agents []agent) element.Node {
	if len(agents) == 0 {
		return nil
	}
	rows := make([]element.Node, len(agents))
	for i, a := range agents {
		rows[i] = spending(words, a.id, a.goal, prompted(a.usage)+a.usage.GetOutput(), a.usage.GetApiCalls(), number(briefCost(a.usage), 11))
	}
	return group("Subagents, tokens counted apart", rows...)
}

// modelLines adds up the models the server tells apart: the one of the conversation, and those of its subagents.
func modelLines(words *lang.Language, s spent) element.Node {
	by := map[string]*sessionsv1.Usage{}
	for _, a := range s.agents {
		if a.model != "" {
			if by[a.model] == nil {
				by[a.model] = &sessionsv1.Usage{}
			}
			add(by[a.model], a.usage)
		}
	}
	own := s.session.GetUsage()
	rows := []element.Node{spending(words, "main", strings.TrimSuffix(cmp.Or(s.session.GetModel(), "Model not recorded")+", "+s.session.GetProvider(), ", "), prompted(own)+own.GetOutput(), own.GetApiCalls())}
	for _, model := range slices.Sorted(maps.Keys(by)) {
		rows = append(rows, spending(words, "sub:"+model, model+", subagents", prompted(by[model])+by[model].GetOutput(), by[model].GetApiCalls()))
	}
	return group("Models", append(rows, ui.Quiet("The server counts a conversation as a whole, so what it used before a change of model stands under the newest one.", ui.Prose))...)
}
