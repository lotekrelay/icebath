package nav

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// PaletteProps configures the universal Ctrl+K CommandPalette.
type PaletteProps struct {
	Open           state.Prop[bool]
	InitialQuery   string
	CurrentRoute   Route
	Shell          rt.ShellSnapshot
	BaseCmds       []component.Command
	OnRoute        func(Route)
	OnSession      func(sessionID string)
	OnSlashRun     func(line string)
	OnSlashPrefill func(prefix string)
	OnClose        func()
}

type paletteCmd struct {
	ID          string
	Label       string
	Description string
	Shortcut    string
	Badge       string // Compact right-side category pill shown in flat search mode
	Group       string
	Scope       string // "views", "sessions", "actions", "commands", "skills"
	Priority    int    // Tie-breaker weight (workspaces > views/actions > sessions > commands > skills)
	Uses        int64
	Bundled     bool
	TopBrowse   bool // Shown on empty "All" browse screen
	Keywords    []string
	Run         func()
}

type paletteScope struct {
	ID    string
	Label string
}

var paletteScopes = []paletteScope{
	{ID: "all", Label: "All"},
	{ID: "views", Label: "Views"},
	{ID: "sessions", Label: "Sessions"},
	{ID: "actions", Label: "Actions"},
	{ID: "commands", Label: "/Commands"},
	{ID: "skills", Label: "Skills"},
}

type paletteRow struct {
	isHeader  bool
	isDivider bool
	header    string
	cmdIdx    int // index into filtered, or -1 for headers/dividers
}

// CommandPalette merges workspaces, canonical views, all live sessions, global actions,
// and deduplicated server slash/skill commands into a top-anchored, fixed-height modal
// whose dimensions never jump while scrolling or filtering.
var CommandPalette = component.New(func(c *state.Ctx, p PaletteProps) element.Node {
	open := state.UseBinding(c, p.Open)
	if !open.Get() {
		return nil
	}
	// Mount body only while open so search/scroll state resets atomically with zero stale flash.
	return commandPaletteBody(paletteBodyArgs{Props: p, Open: open})
})

type paletteBodyArgs struct {
	Props PaletteProps
	Open  state.Binding[bool]
}

var commandPaletteBody = component.New(func(c *state.Ctx, args paletteBodyArgs) element.Node {
	p := args.Props
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)

	query, setQuery := state.UseState(c, p.InitialQuery)
	scope, setScope := state.UseState(c, "all")
	activeIdx, setActiveIdx := state.UseState(c, 0)
	rowScroll, setRowScroll := state.UseState(c, 0)
	searchRef := state.UseRef[*element.Host](c, nil)

	closePalette := func() {
		args.Open.Set(false)
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	// Build slash-command keyword index for deduplicating OPEN_VIEW slash commands with canonical views.
	viewSlashKW := make(map[string][]string)
	viewSlashSeen := make(map[string]bool)
	for _, cmd := range p.Shell.SlashCommands {
		if cmd == nil || cmd.GetSkill() || cmd.GetBundle() {
			continue
		}
		ua := cmd.GetUiAction()
		if ua == nil || ua.GetKind() != slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW {
			continue
		}
		r := ResolveOpenView(ua.GetTarget(), ua.GetArgument())
		if r.View == ViewChat {
			continue
		}
		key := string(r.View) + ":" + r.Section
		name := strings.TrimSpace(cmd.GetName())
		if name != "" {
			viewSlashKW[key] = append(viewSlashKW[key], name, "/"+name)
			for _, a := range cmd.GetAliases() {
				if al := strings.TrimSpace(a); al != "" {
					viewSlashKW[key] = append(viewSlashKW[key], al, "/"+al)
				}
			}
			viewSlashSeen[name] = true
		}
	}

	var all []paletteCmd
	slashCount := 0
	skillCount := 0
	sessCount := 0

	// 0. Back to chat when outside Chat (high priority, top browse).
	if p.CurrentRoute.View != "" && p.CurrentRoute.View != ViewChat {
		all = append(all, paletteCmd{
			ID:          "go-back-chat",
			Label:       "Back to chat",
			Description: "Return to active conversation",
			Shortcut:    "Alt+1",
			Badge:       "Chat",
			Group:       "Workspaces",
			Scope:       "views",
			Priority:    36,
			TopBrowse:   true,
			Keywords:    []string{"chat", "home", "back", "conversation"},
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(Route{View: ViewChat})
				}
			},
		})
	}

	// 1. The 7 top-level Workspaces (always shown cleanly on empty "All" browse).
	for _, ws := range Workspaces {
		w := ws
		if w.ID == WorkspaceChat && p.CurrentRoute.View != "" && p.CurrentRoute.View != ViewChat {
			continue // Already offered as "Back to chat" above.
		}
		all = append(all, paletteCmd{
			ID:          "ws-" + string(w.ID),
			Label:       w.Label,
			Description: w.Description,
			Shortcut:    w.Shortcut,
			Badge:       "Workspace",
			Group:       "Workspaces",
			Scope:       "views",
			Priority:    32,
			TopBrowse:   true,
			Keywords:    []string{strings.ToLower(w.Label), "workspace"},
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(w.DefaultRoute)
				}
			},
		})
	}

	// 2. All canonical sub-views (browsable under Views, immediately searchable in All).
	for _, entry := range PaletteEntries {
		e := entry
		kw := append([]string(nil), e.Keywords...)
		vKey := string(e.Route.View) + ":" + e.Route.Section
		if extra := viewSlashKW[vKey]; len(extra) > 0 {
			kw = append(kw, extra...)
		}
		all = append(all, paletteCmd{
			ID:          e.ID,
			Label:       e.Title,
			Description: e.Description,
			Badge:       e.Group,
			Group:       e.Group,
			Scope:       "views",
			Priority:    24,
			TopBrowse:   false,
			Keywords:    kw,
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(e.Route)
				}
			},
		})
	}

	// 3. ALL live non-archived sessions (searchable beyond 12; top 6 shown on empty "All").
	for _, s := range p.Shell.Sessions {
		if s == nil || s.GetArchived() {
			continue
		}
		title := strings.TrimSpace(s.GetTitle())
		if title == "" {
			title = strings.TrimSpace(s.GetId())
		}
		if title == "" {
			title = "Untitled session"
		}
		sid := s.GetId()
		desc := strings.TrimSpace(s.GetDirectory())
		if desc != "" {
			parts := strings.Split(strings.TrimRight(desc, "/"), "/")
			if last := parts[len(parts)-1]; last != "" {
				desc = last
			}
		}
		sessCount++
		all = append(all, paletteCmd{
			ID:          "sess:" + sid,
			Label:       title,
			Description: desc,
			Badge:       "Session",
			Group:       "Recent sessions",
			Scope:       "sessions",
			Priority:    18,
			TopBrowse:   sessCount <= 6,
			Keywords:    []string{sid, desc},
			Run: func() {
				closePalette()
				if p.OnSession != nil {
					p.OnSession(sid)
				}
			},
		})
	}

	// 4. Global app actions (excluding palette self-trigger, Esc back handler, and duplicate Alt+1..7 workspace triggers).
	for _, k := range p.BaseCmds {
		if k.ID == "search" || k.ID == "back" || strings.HasPrefix(k.ID, "ws-") || k.Disabled {
			continue
		}
		cmd := k
		sc := ""
		if len(cmd.Keys) > 0 {
			sc = formatPaletteShortcut(cmd.Keys[0])
		}
		grp := cmp.Or(cmd.Group, "Actions")
		if grp == "Session" {
			grp = "Current session"
		}
		all = append(all, paletteCmd{
			ID:          cmd.ID,
			Label:       cmd.Label,
			Description: cmd.Description,
			Shortcut:    sc,
			Badge:       "Action",
			Group:       grp,
			Scope:       "actions",
			Priority:    22,
			TopBrowse:   sc != "",
			Keywords:    cmd.Keywords,
			Run: func() {
				closePalette()
				if cmd.Run != nil {
					cmd.Run()
				}
			},
		})
	}

	// 5. Server slash commands split cleanly into built-in /Commands vs Skills (deduplicating canonical OPEN_VIEW commands).
	for _, cmd := range p.Shell.SlashCommands {
		if cmd == nil {
			continue
		}
		rawName := strings.TrimSpace(cmd.GetName())
		if rawName == "" {
			continue
		}
		isSkill := cmd.GetSkill() || cmd.GetBundle()
		if !isSkill && viewSlashSeen[rawName] && !cmd.GetArgumentRequired() {
			continue // Already merged as keyword on the canonical view entry.
		}
		name := "/" + rawName
		help := strings.TrimSpace(cmd.GetHelp())
		needsArg := cmd.GetArgumentRequired()
		var kw []string
		for _, a := range cmd.GetAliases() {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				kw = append(kw, trimmed, "/"+trimmed)
			}
		}
		if g := strings.TrimSpace(cmd.GetGroup()); g != "" {
			kw = append(kw, g)
		}
		itemScope := "commands"
		itemGroup := "Commands"
		itemBadge := "/Command"
		prio := 12
		if isSkill {
			itemScope = "skills"
			itemGroup = "Skills"
			itemBadge = "Skill"
			prio = 4
			skillCount++
		} else {
			slashCount++
		}
		slashLine := name
		all = append(all, paletteCmd{
			ID:          "slash:" + rawName,
			Label:       name,
			Description: help,
			Badge:       itemBadge,
			Group:       itemGroup,
			Scope:       itemScope,
			Priority:    prio,
			Uses:        cmd.GetUses(),
			Bundled:     cmd.GetBundled(),
			Keywords:    kw,
			Run: func() {
				closePalette()
				if needsArg && p.OnSlashPrefill != nil {
					p.OnSlashPrefill(slashLine + " ")
					return
				}
				if p.OnSlashRun != nil {
					p.OnSlashRun(slashLine)
				}
			},
		})
	}

	qTrim := strings.TrimSpace(query)
	isSlashQuery := strings.HasPrefix(qTrim, "/")

	// Build scoped slice and live per-scope match counts so tabs always tell you where results are.
	filterForScope := func(targetScope string) []paletteCmd {
		var scoped []paletteCmd
		for _, item := range all {
			if targetScope == "all" {
				if qTrim == "" {
					if !item.TopBrowse {
						continue
					}
				} else {
					// Avoid flooding "All" with hundreds of unused bundled skills on 1–2 chars.
					if item.Scope == "skills" && item.Bundled && item.Uses == 0 && !isSlashQuery && len(qTrim) < 3 {
						continue
					}
				}
			} else if item.Scope != targetScope {
				continue
			}
			scoped = append(scoped, item)
		}
		return filterPaletteCmds(scoped, qTrim)
	}

	visibleScopes := make([]paletteScope, 0, len(paletteScopes))
	for _, sc := range paletteScopes {
		if sc.ID == "commands" && slashCount == 0 {
			continue
		}
		if sc.ID == "skills" && skillCount == 0 {
			continue
		}
		if sc.ID == "sessions" && sessCount == 0 {
			continue
		}
		visibleScopes = append(visibleScopes, sc)
	}

	scopeCounts := make(map[string]int, len(visibleScopes))
	var filtered []paletteCmd
	for _, sc := range visibleScopes {
		res := filterForScope(sc.ID)
		scopeCounts[sc.ID] = len(res)
		if sc.ID == scope {
			filtered = res
		}
	}

	// Fixed viewport-aware list height in terminal rows: NEVER changes on scroll or filter!
	listRows := min(max(vp.H-13, 7), 15)

	// Build the exact renderable row sequence:
	// - When browsing (qTrim == ""): grouped with clean section headings (no vertical-jumping dividers).
	// - When searching (qTrim != ""): pure flat relevance-ranked rows (zero alternating header explosion!).
	var rows []paletteRow
	itemToRow := make([]int, len(filtered))
	if qTrim == "" {
		lastGroup := ""
		for i, item := range filtered {
			if item.Group != "" && item.Group != lastGroup {
				if len(rows) > 0 {
					rows = append(rows, paletteRow{isDivider: true, cmdIdx: -1})
				}
				rows = append(rows, paletteRow{isHeader: true, header: strings.ToUpper(item.Group), cmdIdx: -1})
				lastGroup = item.Group
			}
			itemToRow[i] = len(rows)
			rows = append(rows, paletteRow{cmdIdx: i})
		}
	} else {
		rows = make([]paletteRow, len(filtered))
		for i := range filtered {
			itemToRow[i] = i
			rows[i] = paletteRow{cmdIdx: i}
		}
	}

	// Clamp activeIdx and rowScroll cleanly.
	maxRowStart := max(0, len(rows)-listRows)
	if len(filtered) == 0 {
		activeIdx = 0
		rowScroll = 0
	} else {
		if activeIdx >= len(filtered) {
			activeIdx = len(filtered) - 1
		} else if activeIdx < 0 {
			activeIdx = 0
		}
		if rowScroll > maxRowStart {
			rowScroll = maxRowStart
		} else if rowScroll < 0 {
			rowScroll = 0
		}
	}

	ensureVisible := func(idx int) int {
		if idx < 0 || idx >= len(itemToRow) {
			return 0
		}
		r := itemToRow[idx]
		nextStart := rowScroll
		// Include the heading immediately above the first item in a group when scrolling up.
		topTarget := r
		if r > 0 && rows[r-1].isHeader {
			topTarget = r - 1
		}
		if topTarget < nextStart {
			nextStart = topTarget
		} else if r >= nextStart+listRows {
			nextStart = min(maxRowStart, r-listRows+1)
		}
		return max(0, min(maxRowStart, nextStart))
	}

	moveActive := func(next int) {
		if len(filtered) == 0 {
			return
		}
		next = max(0, min(len(filtered)-1, next))
		setActiveIdx(next)
		setRowScroll(ensureVisible(next))
	}

	scrollWindow := func(delta int) {
		if maxRowStart == 0 || delta == 0 {
			return
		}
		nextStart := max(0, min(maxRowStart, rowScroll+delta))
		setRowScroll(nextStart)
		// Keep active item inside the visible row window.
		if len(filtered) > 0 {
			curRow := itemToRow[activeIdx]
			if curRow < nextStart || curRow >= nextStart+listRows {
				for r := nextStart; r < min(len(rows), nextStart+listRows); r++ {
					if rows[r].cmdIdx >= 0 {
						setActiveIdx(rows[r].cmdIdx)
						break
					}
				}
			}
		}
	}

	selectScope := func(next string) {
		setScope(next)
		setActiveIdx(0)
		setRowScroll(0)
		if h := searchRef.Current; h != nil {
			h.Focus()
		}
	}

	cycleScope := func(dir int) {
		if len(visibleScopes) == 0 {
			return
		}
		cur := 0
		for i, sc := range visibleScopes {
			if sc.ID == scope {
				cur = i
				break
			}
		}
		next := (cur + dir + len(visibleScopes)) % len(visibleScopes)
		selectScope(visibleScopes[next].ID)
	}

	runActive := func() {
		if activeIdx >= 0 && activeIdx < len(filtered) && filtered[activeIdx].Run != nil {
			filtered[activeIdx].Run()
		}
	}

	// Container-level key handler: clicking tabs, headers, padding, or scrollbar NEVER breaks keyboard nav!
	handleKey := func(ev *event.KeyEvent) {
		if ev == nil {
			return
		}
		switch {
		case ev.Key == event.KeyEscape:
			ev.PreventDefault()
			ev.StopPropagation()
			if query != "" {
				setQuery("")
				setActiveIdx(0)
				setRowScroll(0)
				if h := searchRef.Current; h != nil {
					h.Focus()
				}
			} else {
				closePalette()
			}
		case ev.Key == event.KeyTab && ev.Mod == 0:
			ev.PreventDefault()
			ev.StopPropagation()
			cycleScope(1)
		case (ev.Key == event.KeyTab && ev.Mod == event.ModShift) || ev.Key == event.KeyBackTab:
			ev.PreventDefault()
			ev.StopPropagation()
			cycleScope(-1)
		case ev.Key == event.KeyEnter:
			ev.PreventDefault()
			ev.StopPropagation()
			if !ev.Repeat {
				runActive()
			}
		case ev.Key == event.KeyDown || (ev.Mod&event.ModCtrl != 0 && ev.Rune == 'n'):
			ev.PreventDefault()
			ev.StopPropagation()
			if len(filtered) > 0 {
				if activeIdx+1 >= len(filtered) {
					moveActive(0)
				} else {
					moveActive(activeIdx + 1)
				}
			}
		case ev.Key == event.KeyUp || (ev.Mod&event.ModCtrl != 0 && ev.Rune == 'p'):
			ev.PreventDefault()
			ev.StopPropagation()
			if len(filtered) > 0 {
				if activeIdx == 0 {
					moveActive(len(filtered) - 1)
				} else {
					moveActive(activeIdx - 1)
				}
			}
		case ev.Key == event.KeyPageDown:
			ev.PreventDefault()
			ev.StopPropagation()
			moveActive(activeIdx + max(1, listRows-2))
		case ev.Key == event.KeyPageUp:
			ev.PreventDefault()
			ev.StopPropagation()
			moveActive(activeIdx - max(1, listRows-2))
		case ev.Key == event.KeyHome && ev.Mod&event.ModCtrl != 0:
			ev.PreventDefault()
			ev.StopPropagation()
			moveActive(0)
		case ev.Key == event.KeyEnd && ev.Mod&event.ModCtrl != 0:
			ev.PreventDefault()
			ev.StopPropagation()
			moveActive(len(filtered) - 1)
		}
	}

	surf := style.Surface{Material: style.Panel, Elevation: 1}
	panelBG, _, _ := t.Paint(surf, 0)
	selBG := style.Mix(panelBG, t.Primary, 0.22)
	hoverBG := style.Mix(panelBG, t.Primary, 0.12)
	palHair := style.Mix(t.Border, panelBG, 0.45)

	// Scope tabs with live counts and wrapping on narrow viewports.
	scopeNodes := make([]element.Node, 0, len(visibleScopes))
	for _, sc := range visibleScopes {
		scItem := sc
		active := scope == scItem.ID
		cnt := scopeCounts[scItem.ID]
		lbl := scItem.Label
		if qTrim != "" {
			lbl = fmt.Sprintf("%s %d", scItem.Label, cnt)
		} else if scItem.ID == "commands" && slashCount > 0 {
			lbl = fmt.Sprintf("/Cmds %d", slashCount)
		} else if scItem.ID == "skills" && skillCount > 0 {
			lbl = fmt.Sprintf("Skills %d", skillCount)
		}
		tabFG := t.FGSecondary
		if qTrim != "" && cnt == 0 && !active {
			tabFG = t.FGDisabled
		}
		var tabBG style.Color
		var tabAttrs style.Attr
		if active {
			tabFG = t.Primary
			tabBG = selBG
			tabAttrs = style.Bold
		}
		scopeNodes = append(scopeNodes, component.Box(component.Props{
			ID:         "pal-scope-" + scItem.ID,
			Label:      scItem.Label,
			Role:       "tab",
			Padding:    style.XY(1, 0),
			BG:         tabBG,
			FG:         tabFG,
			MouseShape: style.MouseShapePointer,
			FlexShrink: style.Off,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, BG: hoverBG}},
			},
			OnClick: func(*event.MouseEvent) { selectScope(scItem.ID) },
		}, component.Text(lbl, style.Style{Attrs: tabAttrs, TextWrap: style.WrapNone})))
	}
	scopeBar := component.Row(component.Props{
		Width:      style.Full,
		Gap:        1,
		FlexWrap:   style.On,
		Padding:    style.Edges{Left: 1, Right: 1},
		AlignItems: style.Center,
		FlexShrink: style.Off,
	}, scopeNodes...)

	searchInput := component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "command-palette-search",
					Ref:       searchRef,
					Width:     style.Full,
					Material:  style.Panel,
					Elevation: style.Flat,
					AutoFocus: true,
				},
				Value: state.Bind(query, func(v string) {
					setQuery(v)
					setActiveIdx(0)
					setRowScroll(0)
					// Typing leading '/' on a non-command tab automatically switches to /Commands.
					if strings.HasPrefix(strings.TrimSpace(v), "/") && scope != "all" && scope != "commands" && scope != "skills" && slashCount > 0 {
						setScope("commands")
					}
				}),
			},
			Placeholder: "Jump to a workspace, view, session, or /command...",
		},
		Prefix: "⌕ ",
	})

	// Pinned Header (search input + scope tabs + divider) — never scrolls out of view!
	headerNode := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		searchInput,
		scopeBar,
		component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Color: palHair},
			FlexShrink: style.Off,
		}),
	)

	// Fixed-height body rows: ALWAYS fills exactly `listRows` rows so dialog height NEVER jumps!
	var listNodes []element.Node
	firstShownItem, lastShownItem := 0, 0
	if len(filtered) == 0 {
		emptyMsg := "No matches."
		if scope != "all" && scopeCounts["all"] > 0 {
			emptyMsg = fmt.Sprintf("No matches in %s — press Tab or check All (%d).", scope, scopeCounts["all"])
		}
		listNodes = append(listNodes, component.Box(
			component.Props{Width: style.Full, Padding: style.Edges{Top: 1, Left: 1, Right: 1}},
			component.Text(emptyMsg, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		))
	} else {
		rowEnd := min(len(rows), rowScroll+listRows)
		// Avoid rendering an orphan section heading or divider on the very last visible row.
		for rowEnd > rowScroll && (rows[rowEnd-1].isHeader || rows[rowEnd-1].isDivider) {
			rowEnd--
		}
		for r := rowScroll; r < rowEnd; r++ {
			pr := rows[r]
			if pr.isDivider {
				listNodes = append(listNodes, component.Divider(component.Props{
					Width:      style.Full,
					Border:     style.Border{Color: palHair},
					FlexShrink: style.Off,
				}))
				continue
			}
			if pr.isHeader {
				listNodes = append(listNodes, component.Box(
					component.Props{
						Width:      style.Full,
						Height:     style.Cells(1),
						Padding:    style.Edges{Left: 1, Right: 1},
						FlexShrink: style.Off,
					},
					component.Text(pr.header, style.Style{
						FG:       t.FGDisabled,
						Attrs:    style.Bold,
						TextWrap: style.WrapNone,
					}),
				))
				continue
			}

			idx := pr.cmdIdx
			if firstShownItem == 0 {
				firstShownItem = idx + 1
			}
			lastShownItem = idx + 1

			item := filtered[idx]
			selected := idx == activeIdx
			var rowBG style.Color
			labelFG := t.FG
			var labelAttrs style.Attr
			if selected {
				rowBG = selBG
				labelFG = t.FGHighlight
				labelAttrs = style.Bold
			}

			var rightParts []element.Node
			if item.Description != "" {
				rightParts = append(rightParts, component.Text(item.Description, style.Style{
					FG:         t.FGSecondary,
					TextWrap:   style.WrapTruncate,
					FlexShrink: style.On,
				}))
			}
			if qTrim != "" && item.Badge != "" {
				rightParts = append(rightParts, component.Text(item.Badge, style.Style{
					FG:         t.FGDisabled,
					TextWrap:   style.WrapNone,
					FlexShrink: style.Off,
				}))
			}
			if item.Shortcut != "" {
				rightParts = append(rightParts, component.Text(item.Shortcut, style.Style{
					FG:         t.Primary,
					TextWrap:   style.WrapNone,
					FlexShrink: style.Off,
				}))
			}
			var rightEl element.Node
			if len(rightParts) > 0 {
				rightEl = component.Row(component.Props{
					Gap:        2,
					AlignItems: style.Center,
					FlexShrink: style.On,
					MinWidth:   style.Zero,
				}, rightParts...)
			}

			rowWhen := style.When{style.Hovered: {BG: hoverBG}}
			if selected {
				rowWhen = style.When{style.Hovered: {BG: selBG}}
			}

			listNodes = append(listNodes, component.Row(component.Props{
				ID:             "pal-item-" + item.ID,
				Label:          item.Label,
				Role:           "option",
				Width:          style.Full,
				Height:         style.Cells(1),
				Padding:        style.Edges{Left: 1, Right: 1},
				BG:             rowBG,
				MouseShape:     style.MouseShapePointer,
				When:           rowWhen,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				Gap:            2,
				FlexShrink:     style.Off,
				OnClick: func(*event.MouseEvent) {
					setActiveIdx(idx)
					if item.Run != nil {
						item.Run()
					}
				},
			},
				component.Text(item.Label, style.Style{
					FG:         labelFG,
					Attrs:      labelAttrs,
					TextWrap:   style.WrapTruncate,
					FlexShrink: style.Off,
					MaxWidth:   style.Pct(48),
				}),
				rightEl,
			))
		}
	}

	// Fixed 1-cell scrollbar column ALWAYS reserved (zero width shift across filter/scroll!).
	barCells := make([]element.Node, 0, listRows)
	scrollable := maxRowStart > 0
	thumbH := listRows
	thumbTop := 0
	if scrollable && len(rows) > 0 {
		thumbH = max(1, (listRows*listRows)/len(rows))
		if listRows > thumbH {
			thumbTop = (rowScroll * (listRows - thumbH)) / maxRowStart
		}
	}
	for r := range listRows {
		rowPos := r
		ch, fg := " ", palHair
		if scrollable {
			ch = "│"
			if r >= thumbTop && r < thumbTop+thumbH {
				ch, fg = "┃", t.FGSecondary
			}
		}
		cellProps := component.Props{
			Height:     style.Cells(1),
			Width:      style.Cells(1),
			FlexShrink: style.Off,
		}
		if scrollable {
			cellProps.MouseShape = style.MouseShapePointer
			cellProps.OnClick = func(*event.MouseEvent) {
				if listRows > 1 {
					target := (rowPos * maxRowStart) / (listRows - 1)
					setRowScroll(max(0, min(maxRowStart, target)))
				}
				if h := searchRef.Current; h != nil {
					h.Focus()
				}
			}
		}
		barCells = append(barCells, component.Box(cellProps, component.Text(ch, style.Style{FG: fg, TextWrap: style.WrapNone})))
	}

	listViewport := component.Row(component.Props{
		Width:      style.Full,
		Height:     style.Cells(listRows),
		MinHeight:  style.Cells(listRows),
		MaxHeight:  style.Cells(listRows),
		Gap:        0,
		AlignItems: style.Stretch,
		FlexShrink: style.Off,
	},
		component.Col(component.Props{
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			Height:    style.Full,
			Gap:       0,
		}, listNodes...),
		component.Col(component.Props{
			Width:      style.Cells(1),
			Height:     style.Full,
			Gap:        0,
			FlexShrink: style.Off,
		}, barCells...),
	)

	// Always-mounted 2-row Footer (never pops in/out at boundary, keeping palette height strictly constant!).
	footLeft := fmt.Sprintf("%d matches", len(filtered))
	if len(filtered) > 0 && scrollable && firstShownItem > 0 {
		footLeft = fmt.Sprintf("%d–%d of %d", firstShownItem, lastShownItem, len(filtered))
	} else if len(filtered) == 1 {
		footLeft = "1 match"
	}
	footHint := "↑↓ navigate · Enter open · Tab scope · Esc close"
	if scope == "all" && qTrim == "" && slashCount > 0 {
		footHint = fmt.Sprintf("Type to search %d views & %d /commands · Tab scope", len(PaletteEntries), slashCount)
	}
	footerNode := component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Color: palHair},
			FlexShrink: style.Off,
		}),
		component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			Gap:            2,
			Padding:        style.Edges{Left: 1, Right: 1},
			FlexShrink:     style.Off,
		},
			component.Text(footLeft, style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(footHint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapTruncate}),
		),
	)

	return component.Dialog(component.DialogProps{
		Props: component.Props{
			ID:        "command-palette",
			Label:     "Command palette",
			Material:  surf.Material,
			Elevation: surf.Elevation,
			BG:        panelBG,
			When: style.When{
				style.Focused:      {BG: panelBG},
				style.FocusVisible: {BG: panelBG},
			},
			Border:    style.Border{Frame: style.FrameNone},
			Width:     style.Clamp(style.Cells(46), style.Full-4, style.Cells(88)),
			OnKeyDown: handleKey,
			OnWheel: func(ev *event.WheelEvent) {
				if ev == nil || ev.Delta.Y == 0 {
					return
				}
				scrollWindow(ev.Delta.Y)
				ev.PreventDefault()
				ev.StopPropagation()
			},
		},
		Parts: component.Parts{
			Header: headerNode,
			Footer: footerNode,
		},
		Open: state.Bind(true, func(next bool) {
			if !next {
				closePalette()
			}
		}),
		Align:    style.Start,
		NoClose:  true,
		NoScroll: true,
	}, listViewport)
})

func formatPaletteShortcut(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "+")
	for i, part := range parts {
		switch strings.ToLower(part) {
		case "ctrl":
			parts[i] = "Ctrl"
		case "alt":
			parts[i] = "Alt"
		case "shift":
			parts[i] = "Shift"
		case "esc":
			parts[i] = "Esc"
		case "enter":
			parts[i] = "Enter"
		case "tab":
			parts[i] = "Tab"
		default:
			if len(part) == 1 {
				parts[i] = strings.ToUpper(part)
			} else if len(part) > 1 {
				parts[i] = strings.ToUpper(part[:1]) + part[1:]
			}
		}
	}
	return strings.Join(parts, "+")
}

func filterPaletteCmds(all []paletteCmd, rawQuery string) []paletteCmd {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return all
	}
	tokens := strings.Fields(q)
	type scored struct {
		cmd   paletteCmd
		score int
		idx   int
	}
	var out []scored
	for i, cmd := range all {
		s := scorePaletteCmd(q, tokens, cmd)
		if s > 0 {
			out = append(out, scored{cmd: cmd, score: s, idx: i})
		}
	}
	slices.SortStableFunc(out, func(a, b scored) int {
		return cmp.Or(
			cmp.Compare(b.score, a.score),
			cmp.Compare(b.cmd.Uses, a.cmd.Uses),
			cmp.Compare(a.idx, b.idx),
		)
	})
	res := make([]paletteCmd, len(out))
	for i, s := range out {
		res[i] = s.cmd
	}
	return res
}

func scorePaletteCmd(fullQ string, tokens []string, cmd paletteCmd) int {
	// Fast path: full-query match on primary fields gets a strong boost.
	scoreToken := func(tok string) int {
		best := scorePaletteField(tok, cmd.Label, 140, true)
		for _, kw := range cmd.Keywords {
			if s := scorePaletteField(tok, kw, 95, true); s > best {
				best = s
			}
		}
		if s := scorePaletteField(tok, cmd.Group, 70, false); s > best {
			best = s
		}
		if s := scorePaletteField(tok, cmd.Description, 55, false); s > best {
			best = s
		}
		return best
	}

	if len(tokens) <= 1 {
		s := scoreToken(fullQ)
		if s == 0 {
			return 0
		}
		return s + cmd.Priority
	}

	// Multi-token query: EVERY token must match at least one field.
	total := 0
	for _, tok := range tokens {
		ts := scoreToken(tok)
		if ts == 0 {
			return 0
		}
		total += ts
	}
	avg := total / len(tokens)
	// Bonus if the full phrase matches continuously in Label or Description.
	if full := scorePaletteField(fullQ, cmd.Label, 140, false); full > avg {
		avg = full + 15
	}
	return avg + cmd.Priority
}

func scorePaletteField(q, field string, base int, allowSubseq bool) int {
	f := strings.ToLower(strings.TrimSpace(field))
	if f == "" {
		return 0
	}
	if f == q {
		return base + 80
	}
	if strings.HasPrefix(f, q) {
		return base + 55
	}
	if idx := strings.Index(f, q); idx >= 0 {
		if idx == 0 || f[idx-1] == ' ' || f[idx-1] == '-' || f[idx-1] == '/' || f[idx-1] == '(' {
			return base + 40
		}
		return base + 25
	}
	// Tight subsequence match only on primary Label/Keywords when query has >= 2 chars.
	if allowSubseq && len(q) >= 2 {
		qi := 0
		for i := 0; i < len(f) && qi < len(q); i++ {
			if f[i] == q[qi] {
				qi++
			}
		}
		if qi == len(q) {
			return max(10, base/3)
		}
	}
	return 0
}
