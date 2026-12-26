package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	promptv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/prompt/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/prompt/v1/promptv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// How wide a measured row's name and bar are, in character cells. The name has the width a facts sheet gives its widest name column,
// so a report that draws facts with kit.FactsWide and this width starts their values where the bars start.
const (
	sizeName  = 24
	sizeWidth = 24
)

// sizeView is the report of how large the prompt is for a new session in the window's folder, part by part.
func sizeView() View {
	return View{
		Target: "size", Title: "Prompt size", About: "How large the prompt is for a new session here, part by part",
		Group: GroupSession, Words: "system prompt bytes characters tool schemas cache tier channel client",
		Render: func(open Open) m.Node { return sizePage(open) },
	}
}

// sizePage measures a new session's starting prompt on the surface the user picks, in the shown session's folder or the window's
// folder, and reads the /size answer when the user asks about another profile.
var sizePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	link := kit.UseLink(c)
	profile, named := sizeArgument(open.Argument)
	other := profile != "" && profile != link.Reach.Profile
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	folder := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string {
		if s.T == nil {
			return ""
		}
		return s.T.State().GetDirectory()
	})
	if folder == "" && (link.Reach.Local || link.Reach.Server == "") {
		folder = app.Folder
	}
	surface, setSurface := m.UseState(c, named)
	surfaces := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*promptv1.SurfacesResponse, error) {
		return promptv1connect.NewPromptServiceClient(conn).Surfaces(ctx, &promptv1.SurfacesRequest{})
	}, nil)
	sized := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*promptv1.SizeResponse, error) {
		if other {
			return nil, nil
		}
		return promptv1connect.NewPromptServiceClient(conn).Size(ctx, &promptv1.SizeRequest{Directory: folder, Platform: surface})
	}, nil, folder, surface, other)
	told := kit.UseLoad(c, func(ctx context.Context, _ core.Conn) (string, error) {
		if !other {
			return "", nil
		}
		answer, err := app.Run(ctx, strings.TrimSpace("/size "+open.Argument))
		return answer.GetOutput(), err
	}, nil, other, open.Argument)

	titles := map[string]string{}
	for _, each := range surfaces.Value.GetSurfaces() {
		titles[each.GetName()] = each.GetTitle()
	}
	platform := cmp.Or(sized.Value.GetPlatform(), surface, surfaces.Value.GetCaller())
	pick := func() {
		nav.Ask(func(close func()) m.Node {
			options := make([]kit.Option, 0, len(surfaces.Value.GetSurfaces()))
			for _, each := range surfaces.Value.GetSurfaces() {
				option := kit.Option{Value: each.GetName(), Title: cmp.Or(each.GetTitle(), each.GetName()), About: each.GetName()}
				if each.GetName() == surfaces.Value.GetCaller() {
					option.Badge = w.T("this window")
				}
				options = append(options, option)
			}
			return kit.Pick(kit.PickProps{
				Title: w.T("Pick the channel"), Options: options, Current: platform, Custom: true, Close: close,
				Loading: !surfaces.Ready && surfaces.Problem == "", Problem: surfaces.Problem,
				Submit: func(_ context.Context, value string) error {
					setSurface(value)
					return nil
				},
			})
		})
	}
	page := kit.PageProps{
		Title: w.T("Prompt size"), Close: open.Close, Busy: sized.Loading && sized.Ready || told.Loading && told.Ready,
		Note: cmp.Or(titles[platform], platform),
		Actions: []kit.Action{
			{Key: "p", Title: w.T("channel"), Run: pick, Off: off(other, w.T("Another profile's prompt comes from its /size answer."))},
			{Key: "R", Title: w.T("refresh"), Run: func() {
				sized.Reload()
				told.Reload()
			}},
			{Title: w.T("this session's context window"), Off: off(shown == "", w.T("Open a session first.")), Run: func() { nav.Open("context", "") }},
		},
	}
	if other {
		page.Note = w.T("Profile %s", profile)
		if !told.Ready {
			return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: told.Problem == "", Problem: told.Problem}))
		}
		return kit.Page(page, kit.Scroll("size", kit.Prose(told.Value)))
	}
	if !sized.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: sized.Problem == "", Problem: sized.Problem}))
	}
	answer := sized.Value
	total := float64(max(answer.GetBytes(), 1))
	tiers := make([]m.Node, 0, len(answer.GetTiers()))
	for _, tier := range answer.GetTiers() {
		tiers = append(tiers, sizeBar(th, "tier:"+tier.GetName(), tier.GetName(), float64(tier.GetBytes())/total, w.Size(float64(tier.GetBytes()))))
	}
	// The sections come in the order of their cache tiers, so each tier heads the sections it has, the way a list heads its groups.
	sections := make([]m.Node, 0, len(answer.GetSections())+len(answer.GetTiers()))
	tier := ""
	for n, section := range answer.GetSections() {
		if section.GetTier() != tier {
			tier = section.GetTier()
			sections = append(sections, m.Text(w.T("%s tier", kit.OneLine(tier)), kit.Line().FGColor(kit.Faint(th))).Key("tier-head:"+strconv.Itoa(n)))
		}
		sections = append(sections, sizeBar(th, "section:"+strconv.Itoa(n), section.GetName(), float64(section.GetBytes())/total,
			w.Size(float64(section.GetBytes()))))
	}
	schemas := float64(max(answer.GetToolBytes(), 1))
	toolsets := make([]m.Node, 0, len(answer.GetToolsets()))
	for _, toolset := range answer.GetToolsets() {
		toolsets = append(toolsets, sizeBar(th, "toolset:"+toolset.GetName(), toolset.GetName(), float64(toolset.GetBytes())/schemas,
			w.T("%s, %s", w.N(toolset.GetTools(), "%d tool", "%d tools", toolset.GetTools()), w.Size(float64(toolset.GetBytes())))))
	}
	files := make([]m.Node, 0, len(answer.GetContextFiles()))
	for _, file := range answer.GetContextFiles() {
		files = append(files, sizeFile(th, w.T("%s tokens", kit.Short(file.GetTokens())), file.GetLabel(), file.GetPath(), file.GetStatus(),
			file.GetLoaded()))
	}
	var more m.Node
	if shown != "" {
		more = kit.Buttons("size-more", kit.Action{Title: w.T("This session's context window"), Run: func() { nav.Open("context", "") }})
	}
	return kit.Page(page, kit.Scroll("size",
		kit.FactsWide([]kit.Fact{
			{Name: w.T("Channel"), Value: cmp.Or(titles[platform], platform)},
			{Name: w.T("Model"), Value: answer.GetModel(), Code: true},
			{Name: w.T("Folder"), Value: kit.Tilde(folder), Code: true},
			{Name: w.T("Whole prompt"), Value: w.T("%s, %s characters", w.Size(float64(answer.GetBytes())), w.Number(answer.GetChars()))},
			{Name: w.T("Tool schemas"), Value: w.T("%s, %s", w.N(answer.GetTools(), "%d tool", "%d tools", answer.GetTools()),
				w.Size(float64(answer.GetToolBytes())))},
		}, sizeName),
		kit.Part(th, w.T("By cache tier"), sizeRows(tiers)),
		kit.Part(th, w.T("Sections in the order they are sent"), sizeRows(sections)),
		kit.Part(th, w.T("Tool schemas by toolset"), sizeRows(toolsets)),
		kit.Part(th, w.T("Context files, in search order"), sizeRows(files)),
		more,
	))
})

// sizeArgument reads the /size argument: an "@profile" to ask about and the surface to build the prompt for.
func sizeArgument(argument string) (profile, surface string) {
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	return profile, strings.Join(words, " ")
}

// sizeRows stacks measured rows, and is nothing when there are none, so the part that holds them is left out.
func sizeRows(rows []m.Node) m.Node {
	if len(rows) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// sizeShare draws how much of a whole one part takes as a bar of width cells. It is drawn in quiet ink, since a share of a whole says
// nothing about health the way a fullness does. The share is a heavy line and the rest a thin faint one, so an empty bar never looks
// like a full one.
func sizeShare(th m.Theme, share float64, width int) m.Node {
	share = max(0, min(1, share))
	filled := int(share*float64(width) + 0.5)
	if share > 0 && filled == 0 {
		filled = 1
	}
	return m.RichText(m.Props{Style: m.NewStyle().H(1).W(width).Fixed().NoWrapText()},
		m.S(strings.Repeat("━", filled), m.NewStyle().FGColor(th.FG)),
		m.S(strings.Repeat("─", width-filled), m.NewStyle().FGColor(kit.Faint(th))),
	)
}

// sizeBar draws one measured part of a whole on one row: its name, a bar as long as its share of the whole, and how large it is.
func sizeBar(th m.Theme, key, name string, share float64, value string) m.Node {
	return m.Row(m.Props{Key: key, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
		m.Text(kit.OneLine(name), kit.Line().W(sizeName).FGColor(th.FG)),
		sizeShare(th, share, sizeWidth),
		m.Text(value, kit.Line().Flex(1).MinW(0).FGColor(th.FGSecondary)),
	)
}

// sizeFile draws one context file a prompt looks for: a mark for how it fared, what it is to the prompt, where it is, its status in
// the server's words, and its size.
func sizeFile(th m.Theme, size, label, path, status string, loaded bool) m.Node {
	tone := core.ToneInfo
	switch status {
	case "loaded":
		tone = core.ToneGood
	case "truncated", "flagged", "shadowed":
		tone = core.ToneWarn
	case "blocked", "unreadable":
		tone = core.ToneError
	}
	ink := th.FG
	if !loaded {
		ink = th.FGSecondary
		size = ""
	}
	return m.Row(m.Props{Key: "file:" + path, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
		kit.Dot(th, tone),
		m.Text(kit.OneLine(label), kit.Line().W(sizeName-2).FGColor(ink)),
		m.Text(kit.Tilde(path), kit.Line().Flex(1).MinW(0).FGColor(th.FGSecondary)),
		m.Text(status, kit.Line().FGColor(kit.Tone(th, tone))),
		m.Text(size, kit.Line().FGColor(th.FGSecondary)),
	)
}

// contextView is the report of what fills the shown session's context window.
func contextView() View {
	return View{
		Target: "context", Also: []string{"ctx"}, Title: "Context window", About: "The parts that fill this session's context window",
		Group: GroupSession, Words: "tokens window usage skills toolsets files mcp compress",
		Render: func(open Open) m.Node { return contextPage(open) },
	}
}

// contextPage draws how full the shown session's context window is and what fills it: its categories, toolsets, skills and context
// files, and the tools, skills and MCP servers the session runs with.
var contextPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	id := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	busy := m.UseStoreSelect(c, app.Shown, func(s core.Shown) bool { return s.Busy() })
	viewed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.ContextViewResponse, error) {
		if id == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).ContextView(ctx, &agentv1.ContextViewRequest{SessionId: id, All: true})
	}, nil, id, busy)
	held := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.InventoryResponse, error) {
		if id == "" {
			return nil, nil
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Inventory(ctx, &sessionsv1.InventoryRequest{Id: id})
	}, nil, id)

	answer, inventory := viewed.Value, held.Value
	compress := func() {
		app.Send(core.Outgoing{Text: "/compress"}, func(err error) {
			if err != nil {
				app.Fail(w.T("Compress"), err)
			}
		})
		nav.Home()
	}
	page := kit.PageProps{
		Title: w.T("Context window"), Close: open.Close, Busy: viewed.Loading && viewed.Ready || held.Loading && held.Ready,
		Note: answer.GetModel(),
		Actions: []kit.Action{
			{Key: "o", Title: w.T("system prompt"), Off: off(inventory.GetSystemPrompt() == "", w.T("The session has not built its system prompt yet.")),
				Run: func() {
					prompt := inventory.GetSystemPrompt()
					nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: w.T("System prompt"), Text: prompt, Close: close})
					})
				}},
			{Key: "c", Title: w.T("copy report"), Off: off(answer.GetText() == "", w.T("There is nothing to copy yet.")),
				Run: func() { clip.Copy(answer.GetText()) }},
			{Key: "R", Title: w.T("refresh"), Run: func() {
				viewed.Reload()
				held.Reload()
			}},
			{Title: w.T("compress older messages"), Off: off(id == "", w.T("Open a session first.")), Run: compress},
			{Title: w.T("prompt size"), Run: func() { nav.Open("size", "") }},
		},
	}
	if id == "" {
		return kit.Page(page, kit.Empty(kit.EmptyProps{
			Title: w.T("No session yet"), About: w.T("The context window fills as you talk with the agent. Send a message to start a session."),
			Action: &kit.Action{Title: w.T("Write a message"), Run: nav.Home},
		}))
	}
	if !viewed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: viewed.Problem == "", Problem: viewed.Problem}))
	}

	window := answer.GetMax()
	whole := float64(max(window, answer.GetEstimatedTotal(), 1))
	used := w.T("%s tokens", kit.Short(answer.GetUsed()))
	if window > 0 {
		used = w.T("%s of %s tokens, %d%%", kit.Short(answer.GetUsed()), kit.Short(window), answer.GetPercent())
	}
	counted := w.T("Reported by the provider")
	if answer.GetEstimated() {
		counted = w.T("Estimated here")
	}
	sized := ""
	switch answer.GetWindowMarker() {
	case "pinned":
		sized = w.T("Set in the settings")
	case "fallback":
		sized = w.T("Assumed, since the model does not say")
	}
	var meter m.Node
	if window > 0 {
		meter = m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
			kit.Meter(th, float64(answer.GetUsed())/float64(window), sizeName+sizeWidth+2),
			m.Text(w.T("%d%% full", answer.GetPercent()), kit.Line().FGColor(th.FGSecondary)))
	}
	categories := make([]m.Node, 0, len(answer.GetCategories()))
	for _, category := range answer.GetCategories() {
		categories = append(categories, sizeBar(th, "category:"+category.GetId(), cmp.Or(category.GetLabel(), category.GetId()),
			float64(category.GetTokens())/whole, w.T("%s tokens", kit.Short(category.GetTokens()))))
	}
	schemas := int64(0)
	for _, toolset := range answer.GetToolsets() {
		schemas += toolset.GetSchemaTokens()
	}
	toolsets := make([]m.Node, 0, len(answer.GetToolsets()))
	for _, toolset := range answer.GetToolsets() {
		toolsets = append(toolsets, sizeBar(th, "toolset:"+toolset.GetToolset(), toolset.GetToolset(),
			float64(toolset.GetSchemaTokens())/float64(max(schemas, 1)),
			w.T("%s, %s tokens", w.N(toolset.GetTools(), "%d tool", "%d tools", toolset.GetTools()), kit.Short(toolset.GetSchemaTokens()))))
	}
	skilled := int64(0)
	for _, skill := range answer.GetSkills() {
		skilled += skill.GetIndexTokens() + skill.GetSkillTokens()
	}
	skills := make([]m.Node, 0, len(answer.GetSkills()))
	for _, skill := range answer.GetSkills() {
		cost := skill.GetIndexTokens() + skill.GetSkillTokens()
		value := w.T("%s tokens in the index", kit.Short(skill.GetIndexTokens()))
		if skill.GetSkillTokens() > 0 {
			value = w.T("%s tokens in the index, %s loaded", kit.Short(skill.GetIndexTokens()), kit.Short(skill.GetSkillTokens()))
		}
		skills = append(skills, sizeBar(th, "skill:"+skill.GetName(), skill.GetName(), float64(cost)/float64(max(skilled, 1)), value))
	}
	files := make([]m.Node, 0, len(answer.GetContextFiles()))
	for _, file := range answer.GetContextFiles() {
		files = append(files, sizeFile(th, w.T("%s tokens", kit.Short(file.GetTokens())), file.GetLabel(), file.GetPath(), file.GetStatus(),
			file.GetLoaded()))
	}
	servers := make([]m.Node, 0, len(inventory.GetMcpServers()))
	for _, server := range inventory.GetMcpServers() {
		servers = append(servers, contextServer(th, w.N(server.GetTools(), "%d tool", "%d tools", server.GetTools()), server))
	}
	offered := make([]m.Node, 0, len(inventory.GetTools()))
	for _, group := range inventory.GetTools() {
		offered = append(offered, contextGroup(th, "tools:"+group.GetName(), group.GetName(), group.GetItems()))
	}
	known := make([]m.Node, 0, len(inventory.GetSkills()))
	for _, group := range inventory.GetSkills() {
		known = append(known, contextGroup(th, "skills:"+group.GetName(), group.GetName(), group.GetItems()))
	}
	warnings := append([]string(nil), inventory.GetWarnings()...)
	if unknown := inventory.GetUnknownToolsets(); len(unknown) > 0 {
		warnings = append(warnings, w.T("The profile asks for toolsets that nothing provides: %s.", w.List(unknown...)))
	}
	var problem m.Node
	if held.Problem != "" {
		problem = m.Text(held.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	return kit.Page(page, kit.Scroll("context",
		meter,
		kit.FactsWide([]kit.Fact{
			{Name: w.T("In use"), Value: used},
			{Name: w.T("Counted"), Value: counted},
			{Name: w.T("Window size"), Value: sized},
			{Name: w.T("All parts together"), Value: w.T("%s tokens", kit.Short(answer.GetEstimatedTotal()))},
			{Name: w.T("Tools offered"), Value: w.Number(inventory.GetToolCount())},
			{Name: w.T("Folder"), Value: kit.Tilde(inventory.GetDirectory()), Code: true},
		}, sizeName),
		kit.Part(th, w.T("By part"), sizeRows(categories)),
		kit.Part(th, w.T("Tool schemas by toolset"), sizeRows(toolsets)),
		kit.Part(th, w.T("Skills"), sizeRows(skills)),
		kit.Part(th, w.T("Context files, in search order"), sizeRows(files)),
		kit.Part(th, w.T("MCP servers"), sizeRows(servers)),
		kit.Part(th, w.T("Tools by toolset"), sizeRows(offered)),
		kit.Part(th, w.T("Skills by category"), sizeRows(known)),
		kit.Part(th, w.T("What cannot run in this setup"), kit.Items(th, core.ToneInfo, warnings...)),
		problem,
		kit.Buttons("context-act",
			kit.Action{Title: w.T("Compress older messages"), Main: window > 0 && answer.GetPercent() >= 75, Run: compress},
			kit.Action{Title: w.T("Prompt size"), Run: func() { nav.Open("size", "") }},
		),
	))
})

// contextServer draws one MCP server the session runs with: a mark for how it is doing, its name, its state in the server's words,
// how many tools it offers, and why it failed.
func contextServer(th m.Theme, tools string, server *sessionsv1.InventoryServer) m.Node {
	tone := core.ToneInfo
	switch server.GetStatus() {
	case "connected":
		tone = core.ToneGood
	case "connecting":
		tone = core.ToneWarn
	case "failed":
		tone = core.ToneError
	}
	note := tools
	if server.GetError() != "" {
		note = kit.OneLine(server.GetError())
	}
	return m.Row(m.Props{Key: "server:" + server.GetName(), Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
		kit.Dot(th, tone),
		m.Text(kit.OneLine(server.GetName()), kit.Line().W(sizeName-2).FGColor(th.FG)),
		m.Text(server.GetStatus(), kit.Line().W(12).FGColor(kit.Tone(th, tone))),
		m.Text(note, kit.Line().Flex(1).MinW(0).FGColor(th.FGSecondary)),
	)
}

// contextGroup draws one named group in an inventory, such as one toolset's tools: its name and its items.
func contextGroup(th m.Theme, key, name string, items []string) m.Node {
	return m.Row(m.Props{Key: key, Style: m.NewStyle().WPct(100).GapAll(2)},
		m.Text(kit.OneLine(name), kit.Line().W(sizeName).FGColor(th.FG)),
		m.Text(kit.Clean(strings.Join(items, ", ")), m.NewStyle().Flex(1).MinW(0).FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
	)
}
