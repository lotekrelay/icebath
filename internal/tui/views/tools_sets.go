package views

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func toolPlaceChanged(pl *toolsv1.Place) bool {
	return pl.GetBase() != pl.GetBundle() || len(pl.GetOn()) > 0 || len(pl.GetOff()) > 0
}

// toolsPlaceHasSet mirrors web places.js: explicit off/on lists win, otherwise all enabled tools in the set must be reached.
func toolsPlaceHasSet(place *toolsv1.Place, set *toolsv1.Set, reached map[string]bool) bool {
	if slices.Contains(place.GetOff(), set.GetName()) {
		return false
	}
	if slices.Contains(place.GetOn(), set.GetName()) {
		return true
	}
	disabled := map[string]bool{}
	for _, name := range set.GetDisabled() {
		disabled[name] = true
	}
	activeCount := 0
	for _, tool := range set.GetTools() {
		if disabled[tool] {
			continue
		}
		activeCount++
		if !reached[tool] {
			return false
		}
	}
	return activeCount > 0
}

func toolsPlaceDisplay(pl *toolsv1.Place) (title, about string) {
	title = strings.TrimSpace(pl.GetTitle())
	about = strings.TrimSpace(pl.GetAbout())
	if strings.EqualFold(title, "One answer") {
		title = "One-shot"
	}
	if strings.EqualFold(strings.TrimSuffix(about, "."), "Single answers a client asks for") {
		about = "Single-turn CLI and API prompts"
	}
	return title, about
}

// renderToolPlaces renders the toolset each session type runs with.
func renderToolPlaces(t style.Theme, data toolsData, onEdit func(string), reload func()) []element.Node {
	rows := []element.Node{kit.SectionHead(t, "Toolsets", "Tools available in each session type",
		kit.SecondaryBtn("places-refresh", "Refresh", style.ToneAuto, reload))}
	if data.ToolsErr != "" && data.Tools == nil {
		return append(rows, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.ToolsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if data.Tools == nil {
		if data.ToolsLoading {
			return append(rows, kit.LoadingRow(t, "Loading toolsets..."))
		}
		return append(rows, kit.EmptyState(t, "No session types reported", "", nil))
	}
	for _, problem := range data.Tools.GetProblems() {
		rows = append(rows, kit.StatusRow(t.Warning, t.Warning, problem))
	}
	var cardRows []element.Node
	for _, pl := range data.Tools.GetPlaces() {
		place := pl
		meta := kit.Plural(len(place.GetTools()), "tool", "tools")
		if toolPlaceChanged(place) {
			meta += " · modified"
		}
		var notes []element.Node
		for _, problem := range place.GetProblems() {
			notes = append(notes, component.Text(problem, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
		}
		pTitle, pAbout := toolsPlaceDisplay(place)
		cardRows = append(cardRows, kit.AlignedListRow(t, pTitle, meta, pAbout, notes, 0,
			kit.SecondaryBtn("place-edit-"+place.GetName(), "Edit", style.ToneAuto, func() { onEdit(place.GetName()) })))
	}
	if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
		rows = append(rows, card)
	}
	return rows
}

type toolPlaceDialogProps struct {
	Runtime   *rt.Runtime
	Place     *toolsv1.Place
	Sets      []*toolsv1.Set
	OnClose   func()
	OnNotice  func(string)
	OnChanged func()
}

// toolPlaceDialog changes the base toolset of a session type and turns its toolsets on or off.
var toolPlaceDialog = component.New(func(c *state.Ctx, p toolPlaceDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	filter, setFilter := state.UseState(c, "")
	errMsg, setErrMsg := state.UseState(c, "")
	resetOpen, setResetOpen := state.UseState(c, false)
	place := p.Place

	arrange := func(req *toolsv1.ArrangeRequest) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Tools == nil {
			return
		}
		req.Place = place.GetName()
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Tools.Arrange(bg, req)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(resp.GetSaid())
			}
			p.OnChanged()
		}()
	}

	reached := map[string]bool{}
	for _, tool := range place.GetTools() {
		reached[tool.GetTool()] = true
	}
	var bases []component.Choice[string]
	var setRows []element.Node
	q := strings.ToLower(strings.TrimSpace(filter))
	for _, st := range p.Sets {
		set := st
		title := set.GetTitle()
		if title == "" {
			title = set.GetName()
		}
		baseDesc := fmt.Sprintf("%s · %s", set.GetName(), kit.Plural(len(set.GetTools()), "tool", "tools"))
		if set.GetName() == place.GetBundle() {
			baseDesc += " · default"
		}
		bases = append(bases, component.Choice[string]{
			Item:  component.Item{ID: set.GetName(), Label: title, Description: baseDesc},
			Value: set.GetName(),
		})
		if set.GetName() == place.GetBase() {
			continue
		}
		if len(set.GetTools()) == 0 || (q != "" && !strings.Contains(strings.ToLower(title+" "+set.GetName()+" "+set.GetAbout()), q)) {
			continue
		}
		on := 0
		for _, tool := range set.GetTools() {
			if reached[tool] {
				on++
			}
		}
		active := toolsPlaceHasSet(place, set, reached)
		meta := fmt.Sprintf("%d / %d", on, len(set.GetTools()))
		if len(set.GetDisabled()) > 0 {
			meta += fmt.Sprintf(" · %d disabled", len(set.GetDisabled()))
		}
		if set.GetTokens() > 0 {
			meta += fmt.Sprintf(" · %s tok", toolsFormatInt(int64(set.GetTokens())))
		}
		if len(setRows) > 0 {
			setRows = append(setRows, kit.Hairline(t, 1))
		}
		setRows = append(setRows, kit.ListRow(t, title, meta, set.GetAbout(),
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "place-set-" + set.GetName()},
					Value: state.Bind(active, func(next bool) {
						arrange(&toolsv1.ArrangeRequest{Turn: []string{set.GetName()}, On: next})
					}),
				},
			}),
		))
	}
	if !slices.ContainsFunc(bases, func(ch component.Choice[string]) bool { return ch.Value == place.GetBase() }) {
		bases = append(bases, component.Choice[string]{Item: component.Item{Label: place.GetBase()}, Value: place.GetBase()})
	}

	body := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Base toolset", style.Style{FG: t.FGSecondary}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "place-base", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
					Value: state.Bind(place.GetBase(), func(next string) {
						if next == place.GetBase() {
							return
						}
						target := next
						if target == place.GetBundle() {
							target = ""
						}
						arrange(&toolsv1.ArrangeRequest{Base: &target})
					}),
				},
				Choices: component.Choices[string]{Options: bases},
			}),
		),
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	body = append(body, component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: "place-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
				Value: state.Bind(filter, setFilter),
			},
			Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(p.Sets), "toolset", "toolsets")),
		},
		Prefix: "⌕ ",
	}), kit.Hairline(t, 1))
	if len(setRows) == 0 {
		body = append(body, component.Text("No matching toolsets", style.Style{FG: t.FGSecondary}))
	} else {
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, setRows...))
	}

	var acts []element.Node
	if toolPlaceChanged(place) {
		acts = append(acts, kit.SecondaryBtn("place-reset", "Reset", style.Danger, func() { setResetOpen(true) }))
	}
	acts = append(acts, kit.PrimaryBtn("place-done", "Done", style.Primary, p.OnClose))
	pTitle, _ := toolsPlaceDisplay(place)
	dlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "place-dialog",
		Title:    "Toolsets · " + pTitle,
		Subtitle: fmt.Sprintf("%s · ~%s tokens per request", kit.Plural(len(place.GetTools()), "tool", "tools"), toolsFormatInt(int64(place.GetTokens()))),
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmDlg element.Node
	if resetOpen {
		confirmDlg = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "place-reset-confirm",
			Title:        "Reset " + pTitle + "?",
			Message:      "Restores the default toolsets and removes your changes.",
			ConfirmLabel: "Reset",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setResetOpen(false) },
			OnConfirm: func() {
				setResetOpen(false)
				arrange(&toolsv1.ArrangeRequest{Reset_: true})
			},
		})
	}
	return component.Col(component.Props{}, dlg, confirmDlg)
})

type toolGroupDialogProps struct {
	Runtime    *rt.Runtime
	Group      *toolsv1.Group
	Tools      []*toolsv1.Tool
	OnClose    func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
	OnChanged  func()
}

// toolGroupDialog inspects and toggles individual tools within one tool group.
var toolGroupDialog = component.New(func(c *state.Ctx, p toolGroupDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	expanded, setExpanded := state.UseState(c, map[string]bool{})
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	grp := p.Group
	isExternal := grp.GetManagement() == toolsv1.GroupManagement_GROUP_MANAGEMENT_EXTERNAL

	var members []*toolsv1.Tool
	for _, tl := range p.Tools {
		if tl.GetGroup() == grp.GetTitle() {
			members = append(members, tl)
		}
	}

	toggleTool := func(toolName string, next bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Tools == nil || busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Tools.Turn(bg, &toolsv1.TurnRequest{Words: []string{toolName}, On: next})
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil && strings.TrimSpace(resp.GetSaid()) != "" {
				p.OnNotice(resp.GetSaid())
			}
			p.OnChanged()
		}()
	}

	var body []element.Node
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if isExternal {
		note := strings.TrimSpace(grp.GetManagedNote())
		if lk := grp.GetLink(); lk != nil && strings.TrimSpace(lk.GetGuidance()) != "" {
			if note != "" {
				note += " "
			}
			note += strings.TrimSpace(lk.GetGuidance())
		}
		if note != "" {
			body = append(body, component.Text(note, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
	}

	var refBtns []element.Node
	if p.OnNavigate != nil {
		if lk := grp.GetLink(); lk != nil {
			lbl := lk.GetLabel()
			if lbl == "" {
				lbl = "Configure"
			}
			if lk.GetConfigSection() != "" {
				sec, res := lk.GetConfigSection(), lk.GetResourceId()
				refBtns = append(refBtns, kit.SecondaryBtn("tool-grp-link", lbl, style.ToneAuto, func() {
					p.OnClose()
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: sec, Target: sec, Argument: res})
				}))
			} else if lk.GetSlashCommand() != "" {
				cmd, res := lk.GetSlashCommand(), lk.GetResourceId()
				refBtns = append(refBtns, kit.SecondaryBtn("tool-grp-slash", lbl, style.ToneAuto, func() {
					p.OnClose()
					p.OnNavigate(nav.ResolveOpenView(cmd, res))
				}))
			}
		}
		for i, ref := range grp.GetSectionRefs() {
			r := ref
			lbl := r.GetTitle()
			if lbl == "" {
				lbl = r.GetKey()
			}
			refBtns = append(refBtns, kit.SecondaryBtn(fmt.Sprintf("tool-grp-ref-%d", i), lbl, style.ToneAuto, func() {
				p.OnClose()
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: r.GetKey(), Target: r.GetKey()})
			}))
		}
	}
	if len(refBtns) > 0 {
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, FlexShrink: style.Off}, refBtns...))
	}

	if len(members) == 0 {
		body = append(body, component.Text("No individual tools listed in this group.", style.Style{FG: t.FGSecondary}))
	} else {
		var toolRows []element.Node
		for _, tl := range members {
			tool := tl
			tname := tool.GetName()
			title := tool.GetTitle()
			if title == "" {
				title = tname
			}
			dot := t.FGDisabled
			switch {
			case tool.GetDisabled():
				dot = t.FGDisabled
			case tool.GetLacks() != "":
				dot = t.Warning
			case tool.GetAvailable():
				dot = t.Success
			}
			var metaParts []string
			if tname != "" && tname != title {
				metaParts = append(metaParts, tname)
			}
			if tool.GetTokens() > 0 {
				tokUnit := "tokens"
				if tool.GetTokens() == 1 {
					tokUnit = "token"
				}
				metaParts = append(metaParts, toolsFormatInt(int64(tool.GetTokens()))+" "+tokUnit)
			}
			if tool.GetSearch() != "" {
				metaParts = append(metaParts, "on demand")
			}
			var notes []element.Node
			if tool.GetLacks() != "" {
				notes = append(notes, component.Text(tool.GetLacks(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
			}
			if tool.GetSearch() != "" {
				notes = append(notes, component.Text(tool.GetSearch(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			isOpen := expanded[tname]
			if isOpen && strings.TrimSpace(tool.GetDescription()) != "" {
				notes = append(notes, component.Text(strings.TrimSpace(tool.GetDescription()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}

			var right []element.Node
			if strings.TrimSpace(tool.GetDescription()) != "" {
				detLbl := "Details"
				if isOpen {
					detLbl = "Hide"
				}
				right = append(right, kit.PlainBtn("tool-item-det-"+tname, detLbl, t.Primary, false, func() {
					next := make(map[string]bool, len(expanded)+1)
					for k, v := range expanded {
						next[k] = v
					}
					next[tname] = !isOpen
					setExpanded(next)
				}))
			}
			if !isExternal {
				right = append(right, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "tool-item-turn-" + tname},
						Value: state.Bind(!tool.GetDisabled(), func(next bool) {
							toggleTool(tname, next)
						}),
					},
				}))
			}
			if len(toolRows) > 0 {
				toolRows = append(toolRows, kit.Hairline(t, 1))
			}
			toolRows = append(toolRows, kit.AlignedDotListRow(t, dot, title, strings.Join(metaParts, " · "), tool.GetAbout(), notes, 0, right...))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, toolRows...))
	}

	sub := fmt.Sprintf("%d of %d enabled", grp.GetOn(), grp.GetTotal())
	if isExternal && grp.GetManagedState() != "" {
		sub = grp.GetManagedState()
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "tool-group-dialog",
		Title:    grp.GetTitle(),
		Subtitle: sub,
		MaxWidth: 74,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.PrimaryBtn("tool-group-done", "Done", style.Primary, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type toolSearchDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// toolSearchDialog searches the profile's on-demand discoverable tools.
var toolSearchDialog = component.New(func(c *state.Ctx, p toolSearchDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	query, setQuery := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	found, setFound := state.UseState[*toolsv1.SearchResponse](c, nil)

	search := func() {
		svcs := p.Runtime.Services()
		q := strings.TrimSpace(query)
		if svcs == nil || svcs.Tools == nil || q == "" || busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Tools.Search(bg, &toolsv1.SearchRequest{Queries: []string{q}})
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setFound(resp)
		}()
	}

	body := []element.Node{component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "tool-search-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
					Value: state.Bind(query, setQuery),
				},
				Placeholder: "github create issue",
				OnSubmit:    func(string) { search() },
			},
			Prefix: "⌕ ",
		}),
		kit.PrimaryBtn("tool-search-run", "Search", style.Primary, search),
	)}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	sub := "Tools the agent can discover on demand"
	if found != nil {
		sub = kit.Plural(int(found.GetTotal()), "searchable tool", "searchable tools")
		var hits []element.Node
		for _, ans := range found.GetAnswers() {
			for _, hit := range ans.GetTools() {
				if len(hits) > 0 {
					hits = append(hits, kit.Hairline(t, 1))
				}
				hits = append(hits, kit.ListRow(t, hit.GetTitle(), hit.GetGroup(), firstLine(hit.GetDescription(), 160)))
			}
		}
		if len(hits) == 0 {
			hits = append(hits, component.Text("No matching tools", style.Style{FG: t.FGSecondary}))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, hits...))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "tool-search-dialog",
		Title:    "Search tools",
		Subtitle: sub,
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.PrimaryBtn("tool-search-done", "Close", style.Primary, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
