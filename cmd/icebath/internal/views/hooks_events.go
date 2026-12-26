package views

import (
	"cmp"
	"context"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	hooksv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// hooksEvents draws the events tab: every agent event for hooks and webhooks, the parts of icebath that fire it, the sample a hook
// reads there and the answers a hook can give.
var hooksEvents = m.Component(func(c *m.Ctx, p hooksTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	list := p.held.list
	hooked := map[string]int{}
	for _, hook := range list.GetHooks() {
		hooked[hook.GetEvent()]++
	}
	return kit.Browse(kit.BrowseProps[*hooksv1.Point]{
		Page:   hooksFrame(w, p, run.Busy, hooksCommon(w, nav, app, p)),
		ID:     "hooks-events",
		Items:  list.GetDescribed(),
		Choose: p.item,
		Empty: kit.EmptyProps{Loading: !p.ready, Problem: off(list == nil, p.held.gone), Title: w.T("No events"),
			About: w.T("There are no events for hooks.")},
		Row: func(point *hooksv1.Point) kit.Row {
			badge := ""
			switch {
			case !point.GetShell():
				badge = w.T("plugins only")
			case point.GetBlocking():
				badge = w.T("can block")
			case point.GetTool():
				badge = w.T("per tool")
			}
			// Every row leaves out the mark, so the titles line up, and the note counts the shell hooks on the event.
			note := ""
			if n := hooked[point.GetName()]; n > 0 {
				note = w.N(n, "%d hook", "%d hooks", n)
			}
			return kit.Row{Key: point.GetName(), Title: cmp.Or(point.GetTitle(), point.GetName()), Note: note, Badge: badge, Plain: true,
				Group: cmp.Or(point.GetGroup(), w.T("Other events")), Dim: len(point.GetSites()) == 0,
				Find: point.GetName() + " " + point.GetAbout()}
		},
		Detail: func(point *hooksv1.Point) m.Node { return hooksPointDetail(th, w, point, hooked[point.GetName()]) },
		Actions: func(point *hooksv1.Point) []kit.Action {
			event := point.GetName()
			test := func(tool, payload string) {
				hooksTest(nav, w, hooksTestProps{title: w.T("Testing the hooks on %s", cmp.Or(point.GetTitle(), event)),
					run: func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.TestResponse, error) {
						return service.Test(ctx, &hooksv1.TestRequest{Profile: p.profile, Event: event, Tool: tool, Payload: payload,
							RequestId: uuid.NewString()})
					}})
			}
			noHooks := off(hooked[event] == 0, w.T("No shell hook runs on this event."))
			first := ""
			for _, hook := range list.GetHooks() {
				if first == "" && hook.GetEvent() == event {
					first = hook.GetEvent() + "\x00" + hook.GetCommand()
				}
			}
			// Enter shows the event's hooks when it has any, and otherwise runs the main action, which adds a hook to the event.
			var acts []kit.Action
			if hooked[event] > 0 {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("show its hooks"), Quiet: true, Run: func() { p.move(hooksTabShell, first) }})
			}
			return append(acts, []kit.Action{
				{Key: "n", Title: w.T("add a hook here"), Main: point.GetShell(), Off: off(!point.GetShell(), w.T("Only a plugin can answer this event.")),
					Run: func() { hooksHookForm(nav, w, app, p.profile, list, nil, event, nil) }},
				{Key: "t", Title: w.T("test its hooks"), Off: noHooks, Run: func() { test("", "") }},
				{Title: w.T("test with a sample"), Off: noHooks, Run: func() { hooksSample(nav, w, point.GetTool(), test) }},
				{Key: "c", Title: w.T("copy the sample"), Off: off(point.GetExample() == "", w.T("It has no sample.")), Run: func() {
					mcpCopy(app, clip, point.GetExample(), w.T("Copied sample event to clipboard."))
				}},
			}...)
		},
	})
})

// hooksPointDetail draws one event in full: the parts of icebath that fire it, whether a hook can pick tools or block there, the
// sample a hook reads on its input, and the answers a hook can give. hooked counts the shell hooks on it.
func hooksPointDetail(th m.Theme, w *lang.Language, point *hooksv1.Point, hooked int) m.Node {
	shell := w.T("Shell hooks and hook folders run on it, and webhooks post it.")
	if !point.GetShell() {
		shell = w.T("Only a plugin can answer it. Webhooks can post it.")
	}
	var sites []string
	for _, site := range point.GetSites() {
		sites = append(sites, site.GetBy()+"  "+kit.OneLine(site.GetWhen()))
	}
	answers := make([]m.Node, 0, len(point.GetAnswers()))
	for _, answer := range point.GetAnswers() {
		answers = append(answers, kit.Block(th, mcpPretty(answer)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(point.GetTitle(), point.GetName()), point.GetAbout()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Name"), Value: point.GetName(), Code: true},
			{Name: w.T("Group"), Value: point.GetGroup()},
			{Name: w.T("Hooks"), Value: shell},
			{Name: w.T("Per tool call"), Value: off(point.GetTool(), w.T("It fires for each tool call, and a hook can pick the tools."))},
			{Name: w.T("Can block"), Value: off(point.GetBlocking(), w.T("A hook can stop what it guards."))},
			{Name: w.T("Hooks on it"), Value: off(hooked > 0, w.Number(hooked))},
			{Name: w.T("Never fires"), Value: off(len(point.GetSites()) == 0, w.T("Nothing in this build fires it.")), Tone: core.ToneWarn},
		}),
		kit.Part(th, w.T("Fired by"), kit.Items(th, core.ToneInfo, sites...)),
		kit.Part(th, w.T("Sample input"), kit.Block(th, mcpPretty(point.GetExample()))),
		kit.Part(th, w.T("Possible answers"), answers...),
	)
}
