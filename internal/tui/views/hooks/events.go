package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// eventsTab lists the events that can trigger hooks and webhooks, and shows what each event sends.
var eventsTab = component.New(func(c *state.Ctx, props listingProps) element.Node {
	r := props.listed
	start := ""
	if props.at.Tab == tabEvents {
		start = props.at.Name
	}
	selected, point := useRow(c, start, r.GetDescribed(), (*hooksv1.Point).GetName)
	used := map[string]int{}
	for _, h := range r.GetHooks() {
		used[h.GetEvent()]++
	}
	var shown element.Node
	if point != nil {
		shown = component.Col(component.Props{Key: (*point).GetName(), Style: kit.Fill}, scroll(eventView(*point)))
	}
	return kit.Split("hook-events", 0.45,
		kit.Table(kit.TableProps[*hooksv1.Point]{
			Label: kit.T("Events"), Items: r.GetDescribed(), Key: (*hooksv1.Point).GetName, Selected: selected, Filter: true,
			Columns: []kit.Column[*hooksv1.Point]{
				{Title: kit.T("Event"), Width: style.Fr(3), Text: (*hooksv1.Point).GetTitle},
				{Title: kit.T("Group"), Width: style.Fr(2), Text: (*hooksv1.Point).GetGroup, Quiet: true},
				{Title: kit.T("Hooks"), Width: 9, Text: func(p *hooksv1.Point) string { return count(used[p.GetName()]) }},
			},
			Actions: func(p *hooksv1.Point) []kit.Action {
				return []kit.Action{
					{Label: kit.T("New hook here"), Key: "a", Hidden: !p.GetShell(), Do: func() {
						props.env.Push(kit.T("New hook"), hookPage(hookPageProps{
							desk: props.desk, event: p.GetName(), mode: modeNew, leave: func() { props.env.Back() },
						}))
					}},
					{Label: kit.T("Test its hooks"), Key: "t", Hidden: used[p.GetName()] == 0, Run: func(ctx context.Context) error {
						return askTest(ctx, props.desk, p, "", "")
					}},
				}
			},
		}),
		shown,
	)
})

// eventView describes an event: when it happens, what a hook reads about it and what the hook can answer.
func eventView(p *hooksv1.Point) element.Node {
	kinds := kit.T("Shell hooks, hook folders and webhooks")
	if !p.GetShell() {
		kinds = kit.T("Webhooks and plugins only")
	}
	tools := ""
	switch {
	case p.GetTool() && p.GetBlocking():
		tools = kit.T("It happens for each tool call. A hook can be limited to certain tools and can block the call.")
	case p.GetTool():
		tools = kit.T("It happens for each tool call. A hook can be limited to certain tools.")
	}
	facts := []kit.Fact{
		{Label: kit.T("Name"), Value: p.GetName()},
		{Label: kit.T("Available to"), Value: kinds},
		{Label: kit.T("Tools"), Value: tools},
	}
	sites := make([]string, len(p.GetSites()))
	for i, s := range p.GetSites() {
		sites[i] = strs.Capital(s.GetBy()) + ": " + s.GetWhen()
	}
	if len(sites) > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Caused by"), Value: strings.Join(sites, "\n")})
	} else {
		facts = append(facts, kit.Fact{Label: kit.T("Caused by"), Value: kit.T("Nothing in this version of icebath."), Tone: style.Warning})
	}
	var answers, example element.Node
	if len(p.GetAnswers()) > 0 {
		all := make([]element.Node, len(p.GetAnswers()))
		for i, a := range p.GetAnswers() {
			all[i] = component.Text(a)
		}
		answers = kit.Section(kit.T("Possible answers"), all...)
	}
	if p.GetExample() != "" {
		example = kit.Section(kit.T("Hook input"), code("json", indented(p.GetExample())))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Col(component.Props{FlexShrink: style.Off}, kit.Strong(p.GetTitle()), kit.Quiet(p.GetAbout())),
		kit.Facts(facts...), answers, example)
}

// indented returns JSON spread over several lines. Text that is not JSON is returned unchanged.
func indented(text string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(text), "", "  "); err != nil {
		return text
	}
	return out.String()
}
