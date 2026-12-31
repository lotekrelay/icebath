package tools

import (
	"context"
	"strings"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type searchProps struct {
	visit shell.Visit
	open  func(tool string) // Shows a tool among the tools of the profile.
}

// searching asks the search the agent uses for tools that are not in every request, and shows what it would find.
var searching = component.New(func(c *state.Ctx, p searchProps) element.Node {
	words := link.Words(c)
	field := state.UseRef(c, component.TextHandle{})
	typed, set := state.UseState(c, "")
	asked, ask := state.UseState(c, "")
	shell.UseVisit(c, p.visit, func(v shell.Visit) {
		if v.Argument != "" {
			set(v.Argument)
			ask(v.Argument)
		}
	})
	ui.UseArrival(c, func() ui.Target { return field.Current })
	all := useTools(c)
	found := link.Load(c, func(ctx context.Context, conn link.Conn) (*toolsv1.SearchResponse, error) {
		if asked == "" {
			return &toolsv1.SearchResponse{}, nil
		}
		return toolsv1connect.NewToolServiceClient(conn).Search(ctx, &toolsv1.SearchRequest{Queries: []string{asked}})
	}, asked)

	var standing element.Node
	if now, ok := all.Value(); ok {
		s := now.GetSearching()
		at, cost := ui.Off, ""
		if s.GetOn() {
			at = ui.Good
		}
		if s.GetFound() > 0 {
			cost = words.Number(s.GetFound()) + " tools can be found this way. While it is off, they are in every request, " + tokens(words, s.GetTokens()) + "."
			if s.GetOn() {
				cost = words.Number(s.GetFound()) + " tools are found this way, so requests go without their " + tokens(words, s.GetTokens()) + "."
			}
		}
		standing = component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, kit.Plain(s.GetAbout())), ui.Quiet(cost, ui.Prose))
	}
	var result element.Node
	if asked != "" {
		result = ui.Show(found, func(r *toolsv1.SearchResponse) element.Node {
			var tools []*toolsv1.Found
			for _, a := range r.GetAnswers() {
				tools = append(tools, a.GetTools()...)
			}
			if len(tools) == 0 {
				return ui.Status(ui.Plain, "The agent would find nothing for "+kit.Plain(asked)+" among "+words.Number(r.GetTotal())+" tools.")
			}
			return ui.Browse(ui.Browser[*toolsv1.Found]{Label: "Found tools", Items: tools, Key: (*toolsv1.Found).GetName,
				Row: func(f *toolsv1.Found) ui.Row {
					about, _, _ := strings.Cut(f.GetDescription(), "\n")
					return ui.Row{Name: kit.Plain(f.GetTitle()), About: kit.Plain(about), Status: kit.Plain(f.GetGroup())}
				},
				Commands: func(f *toolsv1.Found) []ui.Command {
					return []ui.Command{ui.Can("Show it among the tools", "s", func() { p.open(f.GetName()) })}
				},
				Detail: func(f *toolsv1.Found) element.Node {
					return kit.Stack(ui.Sheet(ui.Fact{Label: "Name", Value: kit.Plain(f.GetName())}), component.Text(kit.Plain(f.GetDescription()), ui.Prose))
				}})
		})
	}
	return ui.Page(nil, standing, component.Input(component.InputProps{TextField: component.TextField{Ref: field, Placeholder: "github create issue",
		Field:    component.Field[string]{Props: component.Props{Label: "What the agent would look for", Style: style.Style{FlexShrink: style.Off}}, Value: state.Bind(typed, set), Hint: "Enter searches as the agent does."},
		OnSubmit: func(text string) { ask(strings.TrimSpace(text)) }}}), result)
})
