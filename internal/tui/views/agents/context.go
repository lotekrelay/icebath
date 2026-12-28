package agents

import (
	"context"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// contextAt is the user's place in the context window view.
type contextAt struct {
	*desk
	all *state.Store[bool] // Whether each skill and each toolset is counted separately
}

// newContextAt reads the /context argument. With "all", each skill and each toolset is counted separately.
func newContextAt(arg string) *contextAt {
	return &contextAt{desk: newDesk("parts"), all: state.NewStore(strings.EqualFold(strings.TrimSpace(arg), "all"))}
}

// contextView shows what fills the model's context window.
var contextView = component.New(func(c *state.Ctx, at *contextAt) element.Node {
	env, s := kit.Use(c), kit.UseSession(c)
	beat := usePulse(c, s)
	all := state.Use(c, at.all)
	asked := kit.UseQuery(c, func(ctx context.Context) (*agentv1.ContextViewResponse, error) {
		if s.ID == "" {
			return nil, nil
		}
		return service(env).ContextView(ctx, &agentv1.ContextViewRequest{SessionId: s.ID, Profile: s.Profile, All: all})
	}, s.ID, s.Profile, all, beat.turns)
	if s.ID == "" {
		return kit.Body(kit.BodyProps{}, nobody(env))
	}
	each := kit.Action{Label: kit.T("Count each skill and tool"), Key: "a", Hidden: all, Do: func() { at.all.Set(true) }}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		each,
		{Label: kit.T("Count the parts only"), Key: "a", Hidden: !all, Do: func() { at.all.Set(false) }},
		{Label: kit.T("Show as text"), Key: "t", Disabled: asked.Value == nil, Do: func() {
			env.Show(kit.T("Context"), markdown(asked.Value.GetText()))
		}},
		{Label: kit.T("Reload"), Key: "r", Do: asked.Reload},
	}}, kit.Load(asked, func(r *agentv1.ContextViewResponse) element.Node {
		each := each
		each.Key = ""
		apart := func(empty string, table element.Node) element.Node {
			if !all {
				return kit.Empty(empty, each)
			}
			return table
		}
		return column(windowSummary(r), tabs(tabsProps{at: at.tab, all: []kit.Tab{
			{ID: "parts", Label: kit.T("Parts"), Content: partsTable(r)},
			{ID: "files", Label: kit.T("Context files"), Badge: count(len(r.GetContextFiles())), Content: filesTable(filesProps{at: at.desk, files: r.GetContextFiles()})},
			{ID: "skills", Label: kit.T("Skills"), Badge: count(len(r.GetSkills())),
				Content: apart(kit.T("The skills were counted together. Count them separately to see which take the most room."), skillsTable(r))},
			{ID: "tools", Label: kit.T("Tools"), Badge: count(len(r.GetToolsets())),
				Content: apart(kit.T("The tools were counted together. Count each toolset separately to see which take the most room."), toolsetsTable(r))},
		}}))
	}))
})

// windowSummary shows how full the context window is and where the numbers come from.
func windowSummary(r *agentv1.ContextViewResponse) element.Node {
	var meter element.Node
	said := kit.T("%s tokens are in use. The model's window size is not known.", kit.Number(r.GetUsed()))
	if r.GetMax() > 0 {
		said = kit.T("%s of %s tokens are in use, which is %d%%.", kit.Number(r.GetUsed()), kit.Number(r.GetMax()), r.GetPercent())
		tone := style.Primary
		switch {
		case r.GetPercent() >= 90:
			tone = style.Danger
		case r.GetPercent() >= 70:
			tone = style.Warning
		}
		meter = component.Progress(component.ProgressProps{
			Props: component.Props{Label: kit.T("Context window"), Style: style.Style{Surface: style.Surface{Tone: tone}}},
			Value: float64(r.GetUsed()), Max: float64(r.GetMax()),
		})
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Text(said), meter,
		kit.Facts(
			kit.Fact{Label: kit.T("Model"), Value: r.GetModel()},
			kit.Fact{Label: kit.T("How it is counted"), Value: countedBy(r)},
			kit.Fact{Label: kit.T("Window size"), Value: windowFrom(r.GetWindowMarker())},
		),
	)
}

// countedBy describes how the tokens in use were counted.
func countedBy(r *agentv1.ContextViewResponse) string {
	switch r.GetSource() {
	case "provider_usage":
		return kit.T("The provider counted it.")
	case "provider_usage_plus_estimate":
		return kit.T("The provider counted most of it. Everything after that is an estimate.")
	case "local_estimate":
		return kit.T("It is an estimate until the provider has counted a reply.")
	}
	if r.GetEstimated() {
		return kit.T("It is an estimate.")
	}
	return ""
}

// windowFrom describes how the context window's size is known, if that is worth mentioning.
func windowFrom(marker string) string {
	switch marker {
	case "pinned":
		return kit.T("It comes from the settings.")
	case "fallback":
		return kit.T("It is a guess, because this model's window size is not known.")
	}
	return ""
}

// partsTable shows how many tokens each part of the context uses.
func partsTable(r *agentv1.ContextViewResponse) element.Node {
	total := r.GetEstimatedTotal()
	share := func(p *agentv1.ContextCategory) float64 {
		if total <= 0 {
			return 0
		}
		return float64(p.GetTokens()) / float64(total)
	}
	return column(
		kit.Quiet(kit.T("The parts add up to about %s tokens when counted separately. The shares are based on that total.", kit.Number(total))),
		focused(kit.Table(kit.TableProps[*agentv1.ContextCategory]{
			Label: kit.T("Context parts"), Items: r.GetCategories(), Key: (*agentv1.ContextCategory).GetId, NoSort: true,
			Columns: []kit.Column[*agentv1.ContextCategory]{
				{Title: kit.T("Part"), Width: style.Fr(1), Text: (*agentv1.ContextCategory).GetLabel},
				{Title: kit.T("Tokens"), Width: 12, Align: style.End, Text: func(p *agentv1.ContextCategory) string { return kit.Number(p.GetTokens()) }},
				{Title: kit.T("Share"), Width: 7, Align: style.End, Text: func(p *agentv1.ContextCategory) string { return kit.T("%.0f%%", 100*share(p)) }},
				{Title: "", Width: style.Fr(1), Cell: func(p *agentv1.ContextCategory) element.Node {
					return component.Progress(component.ProgressProps{Value: share(p)})
				}},
			},
		})),
	)
}

// skillsTable shows how many tokens each skill uses, both for its line in the skill list and for its text once the agent has read
// it.
func skillsTable(r *agentv1.ContextViewResponse) element.Node {
	return focused(kit.Table(kit.TableProps[*agentv1.ContextSkillCost]{
		Label: kit.T("Skills"), Items: r.GetSkills(), Key: (*agentv1.ContextSkillCost).GetName, Filter: len(r.GetSkills()) > 8, NoSort: true,
		Empty: kit.T("No skill is in the context."),
		Columns: []kit.Column[*agentv1.ContextSkillCost]{
			{Title: kit.T("Skill"), Width: style.Fr(1), Text: (*agentv1.ContextSkillCost).GetName},
			{Title: kit.T("In the list"), Width: 14, Align: style.End, Text: func(s *agentv1.ContextSkillCost) string { return kit.Number(s.GetIndexTokens()) }},
			{Title: kit.T("Once read"), Width: 16, Align: style.End, Text: func(s *agentv1.ContextSkillCost) string { return kit.Number(s.GetSkillTokens()) }},
		},
	}))
}

// toolsetsTable shows how many tokens each toolset's tool descriptions use.
func toolsetsTable(r *agentv1.ContextViewResponse) element.Node {
	return focused(kit.Table(kit.TableProps[*agentv1.ContextToolsetCost]{
		Label: kit.T("Toolsets"), Items: r.GetToolsets(), Key: (*agentv1.ContextToolsetCost).GetToolset, Filter: len(r.GetToolsets()) > 8,
		NoSort: true, Empty: kit.T("No tool is in the context."),
		Columns: []kit.Column[*agentv1.ContextToolsetCost]{
			{Title: kit.T("Toolset"), Width: style.Fr(1), Text: (*agentv1.ContextToolsetCost).GetToolset},
			{Title: kit.T("Tools"), Width: 8, Align: style.End, Text: func(t *agentv1.ContextToolsetCost) string { return kit.Number(t.GetTools()) }},
			{Title: kit.T("Tokens"), Width: 14, Align: style.End, Text: func(t *agentv1.ContextToolsetCost) string { return kit.Number(t.GetSchemaTokens()) }},
		},
	}))
}

// filesProps are the props for filesTable.
type filesProps struct {
	at    *desk
	files []*agentv1.ContextFile
}

// filesTable lists the files the server considered for the prompt, in the order it considered them.
var filesTable = component.New(func(c *state.Ctx, props filesProps) element.Node {
	env := kit.Use(c)
	selected := useRow(c, props.at.row("files"), keysOf(props.files, (*agentv1.ContextFile).GetPath))
	return focused(kit.Table(kit.TableProps[*agentv1.ContextFile]{
		Label: kit.T("Context files"), Items: props.files, Key: (*agentv1.ContextFile).GetPath, Selected: selected, NoSort: true,
		Empty: kit.T("There are no instruction files for the agent, such as AGENTS.md, in the session's working folder."),
		OnOpen: func(f *agentv1.ContextFile) {
			said, tone := fileState(f)
			included := kit.T("No")
			if f.GetLoaded() {
				included = kit.T("Yes")
			}
			env.Show(f.GetLabel(), kit.Facts(
				kit.Fact{Label: kit.T("Path"), Value: f.GetPath()},
				kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
				kit.Fact{Label: kit.T("In the prompt"), Value: included},
				kit.Fact{Label: kit.T("Characters"), Value: positive(f.GetChars())},
				kit.Fact{Label: kit.T("Tokens"), Value: positive(f.GetTokens())},
			))
		},
		Actions: func(f *agentv1.ContextFile) []kit.Action {
			return []kit.Action{{Label: kit.T("Copy the path"), Key: "y", Do: func() { env.Copy(f.GetPath()) }}}
		},
		Columns: []kit.Column[*agentv1.ContextFile]{
			{Title: kit.T("File"), Width: style.Fr(1), Text: (*agentv1.ContextFile).GetLabel},
			{Title: kit.T("State"), Width: 26, Text: func(f *agentv1.ContextFile) string { said, _ := fileState(f); return said },
				Tone: func(f *agentv1.ContextFile) style.Tone { _, tone := fileState(f); return tone }},
			{Title: kit.T("Tokens"), Width: 10, Align: style.End, Text: func(f *agentv1.ContextFile) string { return kit.Number(f.GetTokens()) }},
			{Title: kit.T("Path"), Width: style.Fr(2), Quiet: true, Text: (*agentv1.ContextFile).GetPath},
		},
	}))
})

// fileState describes a context file's status.
func fileState(f *agentv1.ContextFile) (string, style.Tone) {
	switch f.GetStatus() {
	case "loaded":
		return kit.T("In the prompt"), style.Success
	case "truncated":
		return kit.T("In the prompt, cut short"), style.Warning
	case "flagged":
		return kit.T("Looks unsafe"), style.Warning
	case "shadowed":
		return kit.T("Another file is used"), style.Neutral
	case "blocked":
		return kit.T("Blocked as unsafe"), style.Danger
	case "empty":
		return kit.T("Empty"), style.Neutral
	case "unreadable":
		return kit.T("Could not be read"), style.Danger
	case "skipped":
		return kit.T("Skipped"), style.Neutral
	}
	return kit.Humanize(f.GetStatus()), style.Neutral
}
