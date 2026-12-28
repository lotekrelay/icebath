package hooks

import (
	"context"
	"time"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// everyTool is the pattern that matches every tool.
const everyTool = "*"

// addPattern adds a tool to a tool pattern.
func addPattern(now, picked string) string {
	if picked == everyTool || now == "" || now == everyTool {
		return picked
	}
	return addTo(now, "|", "", picked)
}

// matcherField edits a tool pattern, with a button that offers the available tools.
func matcherField[D any](f form[D], at func(*D) *string) element.Node {
	return f.pick(kit.T("Tools"), kit.T("Tool names joined by |, or a regular expression such as web_.*. Leave it empty for all tools."),
		"tool-pattern", at, addPattern)
}

// matchProps are the props for matching a tool pattern.
type matchProps struct {
	desk
	event   string
	pattern string
}

// useMatch asks the server which tools a pattern matches, after the user stops typing.
func useMatch(c *state.Ctx, props matchProps) kit.Query[*hooksv1.MatchResponse] {
	pattern := state.UseDebounce(c, props.pattern, 250*time.Millisecond)
	return kit.UseQuery(c, func(ctx context.Context) (*hooksv1.MatchResponse, error) {
		return props.hooks().Match(ctx, &hooksv1.MatchRequest{Profile: props.profile, Event: props.event, Matcher: pattern})
	}, props.profile, props.event, pattern)
}

// matchSaid returns a sentence that describes what a pattern matches or what is wrong with it.
func matchSaid(q kit.Query[*hooksv1.MatchResponse]) element.Node {
	m := q.Value
	switch {
	case q.Err != nil:
		return kit.Toned(kit.Said(q.Err), style.Danger)
	case !q.Loaded:
		return kit.Quiet(kit.T("Matching tools appear here."))
	case !m.GetValid():
		return kit.Toned(m.GetProblem(), style.Danger)
	}
	n := len(matchedTools(m))
	if n == 0 {
		return kit.Toned(kit.T("No tool in this profile matches."), style.Warning)
	}
	return kit.Toned(kit.N(n, "It matches %d tool: %s.", "It matches %d tools: %s.", n, m.GetWords()), style.Success)
}

// matchedTools returns the tools that a pattern matches.
func matchedTools(m *hooksv1.MatchResponse) []*hooksv1.MatchedTool {
	var out []*hooksv1.MatchedTool
	for _, t := range m.GetTools() {
		if t.GetNamed() || t.GetCovered() {
			out = append(out, t)
		}
	}
	return out
}

// matchNote shows what a pattern matches, below the pattern's field.
var matchNote = component.New(func(c *state.Ctx, props matchProps) element.Node {
	return matchSaid(useMatch(c, props))
})

// patternDraft is the user's input in patternTab.
type patternDraft struct {
	Event, Pattern string
	All            bool // Also shows the tools that do not match
}

// patternTab tries out a pattern and shows which of the profile's tools it matches.
var patternTab = component.New(func(c *state.Ctx, props listingProps) element.Node {
	draft := state.UseBinding(c, state.Default(patternDraft{}))
	d := draft.Get()
	q := useMatch(c, matchProps{desk: props.desk, event: d.Event, pattern: d.Pattern})
	f := form[patternDraft]{desk: props.desk, draft: draft}
	events := []kit.Choice{{Label: kit.T("Any tool call")}}
	for _, p := range props.listed.GetDescribed() {
		if p.GetTool() {
			events = append(events, kit.Choice{Value: p.GetName(), Label: p.GetTitle()})
		}
	}
	tools := matchedTools(q.Value)
	if d.All {
		tools = q.Value.GetTools()
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		matcherField(f, func(d *patternDraft) *string { return &d.Pattern }),
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			f.choose(kit.T("Event"), "", func(d *patternDraft) *string { return &d.Event }, events...),
			f.toggle(kit.T("Show every tool"), "", func(d *patternDraft) *bool { return &d.All })),
		matchSaid(q),
		kit.Table(kit.TableProps[*hooksv1.MatchedTool]{
			Label: kit.T("Tools"), Items: tools, Key: (*hooksv1.MatchedTool).GetName, Empty: kit.T("No tool matches."),
			Columns: []kit.Column[*hooksv1.MatchedTool]{
				{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*hooksv1.MatchedTool).GetTitle},
				{Title: kit.T("Name"), Width: style.Fr(2), Text: (*hooksv1.MatchedTool).GetName},
				{Title: kit.T("Match"), Width: 12, Text: matchHow, Tone: func(t *hooksv1.MatchedTool) style.Tone {
					if t.GetNamed() || t.GetCovered() {
						return style.Success
					}
					return style.Neutral
				}},
				{Title: kit.T("About"), Width: style.Fr(3), Text: (*hooksv1.MatchedTool).GetAbout, Quiet: true},
			},
		}),
	)
})

// matchHow says how a pattern matches a tool.
func matchHow(t *hooksv1.MatchedTool) string {
	switch {
	case t.GetNamed():
		return kit.T("By name")
	case t.GetCovered():
		return kit.T("By pattern")
	}
	return kit.T("No")
}
