package cron

import (
	"context"
	"strings"

	"github.com/google/uuid"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// suggestionsTab lists proposed jobs. A proposed job is not scheduled until the user accepts it.
var suggestionsTab = component.New(func(c *state.Ctx, listed *cronv1.ListResponse) element.Node {
	env := kit.Use(c)
	client := service(env)
	ids := make([]string, len(listed.GetSuggestions()))
	for i, s := range listed.GetSuggestions() {
		ids[i] = s.GetId()
	}
	pending := kit.UseQuery(c, func(ctx context.Context) (*cronv1.SuggestionsResponse, error) {
		return client.Suggestions(ctx, &cronv1.SuggestionsRequest{})
	}, strings.Join(ids, " "))
	items := pending.Value.GetSuggestions()
	selected, current := useRow(c, items, (*cronv1.Suggestion).GetId)

	accept := func(s *cronv1.Suggestion) kit.Action {
		return kit.Action{Label: kit.T("Schedule this job"), Key: "a", Primary: true, Run: func(ctx context.Context) error {
			answer, err := client.Accept(ctx, &cronv1.SuggestionRequest{Id: s.GetId(), RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			pending.Reload()
			told(env, kit.T("%s is scheduled", answer.GetJob().GetTitle()), answer.GetNotices())
			return nil
		}}
	}
	starters := kit.Action{Label: kit.T("Add starters"), Key: "s", Run: func(ctx context.Context) error {
		answer, err := client.Catalog(ctx, &cronv1.CatalogRequest{RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		pending.Reload()
		if n := len(answer.GetAdded()); n > 0 {
			env.Done(kit.N(n, "%d suggestion was added", "%d suggestions were added", n))
		} else {
			env.Notify(style.Neutral, kit.T("Nothing was added"), kit.T("Every starter has already been offered, or the list is full."))
		}
		return nil
	}}
	forget := kit.Action{Label: kit.T("Forget accepted suggestions"), Key: "c",
		Confirm: kit.T("Forget which suggestions you have accepted? Their jobs stay, and accepted starters can be offered again."),
		Run: func(ctx context.Context) error {
			answer, err := client.ClearSuggestions(ctx, &cronv1.ClearSuggestionsRequest{RequestId: uuid.NewString()})
			if err == nil {
				pending.Reload()
				env.Done(kit.N(answer.GetCleared(), "%d accepted suggestion was forgotten", "%d accepted suggestions were forgotten",
					answer.GetCleared()))
			}
			return err
		}}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Jobs suggested by the agent or icebath. Nothing runs until you schedule it."),
		Actions: []kit.Action{starters, forget, {Label: kit.T("Reload"), Key: "r", Do: pending.Reload}},
	},
		kit.Load(pending, func(*cronv1.SuggestionsResponse) element.Node {
			table := kit.Table(kit.TableProps[*cronv1.Suggestion]{
				Label: kit.T("Suggestions"), Items: items, Key: (*cronv1.Suggestion).GetId, Selected: selected,
				Empty: kit.T("There are no suggestions. Use \"Add starters\" to add the suggestions that come with icebath."),
				Columns: []kit.Column[*cronv1.Suggestion]{
					{Title: kit.T("Suggestion"), Width: style.Fr(1), Text: (*cronv1.Suggestion).GetTitle},
					{Title: kit.T("From"), Width: 10, Quiet: true, Text: suggestedBy},
				},
				Actions: func(s *cronv1.Suggestion) []kit.Action {
					return []kit.Action{accept(s), {Label: kit.T("Dismiss"), Key: "d", Tone: style.Danger,
						Confirm: kit.T("Dismiss %s? It will not be suggested again.", s.GetTitle()),
						Run: func(ctx context.Context) error {
							_, err := client.Dismiss(ctx, &cronv1.SuggestionRequest{Id: s.GetId(), RequestId: uuid.NewString()})
							if err == nil {
								pending.Reload()
								env.Done(kit.T("%s was dismissed", s.GetTitle()))
							}
							return err
						}}}
				},
			})
			if current == nil {
				return table
			}
			s := *current
			return kit.Split("cron-suggestions", 0.45, table, scroll(
				component.Text(s.GetDescription()),
				kit.Facts(kit.Fact{Label: kit.T("Schedule"), Value: kit.Or(s.GetMeaning(), s.GetSchedule())}),
				kit.Section(kit.T("Prompt"), component.Markdown(component.MarkdownProps{Content: s.GetPrompt()})),
			))
		}))
})

// suggestedBy returns the label for a suggestion's source.
func suggestedBy(s *cronv1.Suggestion) string {
	switch s.GetSource() {
	case "catalog":
		return kit.T("icebath")
	case "agent":
		return kit.T("The agent")
	}
	return kit.Humanize(s.GetSource())
}
