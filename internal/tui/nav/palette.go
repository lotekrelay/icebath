package nav

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// PaletteProps configures the universal Palette-first browser and fuzzy command search.
type PaletteProps struct {
	Open           state.Prop[bool]
	InitialQuery   string
	CurrentRoute   Route
	ReturnLabel    string // Non-empty when nav.Stack can pop back to a warm caller
	OnReturn       func()
	Shell          rt.ShellSnapshot
	BaseCmds       []component.Command
	OnFindConfig   func(ctx context.Context, query string) ([]*configv1.Hit, error)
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
	Scope       string // "settings", "sessions", "actions", "commands", "skills"
	Priority    int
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
	{ID: "sessions", Label: "Sessions"},
	{ID: "settings", Label: "Settings"},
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

// CommandPalette merges Canvases, Settings categories & 37 leaves, live ConfigService keys,
// non-archived sessions, app actions, and deduplicated /commands & skills into a top-anchored,
// strictly fixed-height overlay whose dimensions never jump while scrolling or filtering.
var CommandPalette = component.New(func(c *state.Ctx, p PaletteProps) element.Node {
	open := state.UseBinding(c, p.Open)
	if !open.Get() {
		return nil
	}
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
	km := component.UseKeyMap(c)

	query, setQuery := state.UseState(c, p.InitialQuery)
	scope, setScope := state.UseState(c, "all")
	activeIdx, setActiveIdx := state.UseState(c, 0)
	rowScroll, setRowScroll := state.UseState(c, 0)
	remoteHits, setRemoteHits := state.UseState(c, []*configv1.Hit(nil))
	searchRef := state.UseRef[*element.Host](c, nil)

	qTrim := strings.TrimSpace(query)

	// Debounced ConfigService.Find enrichment when typing >= 2 chars so server-side descriptions/help/vars match too.
	state.UseEffect(c, func() state.Cleanup {
		if p.OnFindConfig == nil || len(qTrim) < 2 || strings.HasPrefix(qTrim, "/") {
			setRemoteHits(nil)
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(120*time.Millisecond, func() {
			if ctx.Err() != nil {
				return
			}
			reqCtx, reqCancel := context.WithTimeout(ctx, 2*time.Second)
			defer reqCancel()
			hits, err := p.OnFindConfig(reqCtx, qTrim)
			if err == nil && ctx.Err() == nil {
				setRemoteHits(hits)
			}
		})
		return func() {
			timer.Stop()
			cancel()
		}
	}, state.On(qTrim))

	closePalette := func() {
		args.Open.Set(false)
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	// Build slash-command keyword index so canonical OPEN_VIEW slash commands fold into leaf/sub-view keywords without duplicates.
	routeSlashKW := make(map[string][]string)
	routeSlashSeen := make(map[string]bool)
	for _, cmd := range p.Shell.SlashCommands {
		if cmd == nil || cmd.GetSkill() || cmd.GetBundle() {
			continue
		}
		ua := cmd.GetUiAction()
		if ua == nil || ua.GetKind() != slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW {
			continue
		}
		r := ResolveOpenView(ua.GetTarget(), ua.GetArgument())
		if r.IsPrimaryChat() {
			continue
		}
		key := string(r.EffectiveView()) + ":" + string(r.Category) + ":" + r.EffectiveLeaf()
		name := strings.TrimSpace(cmd.GetName())
		if name != "" {
			routeSlashKW[key] = append(routeSlashKW[key], name, "/"+name)
			for _, a := range cmd.GetAliases() {
				if al := strings.TrimSpace(a); al != "" {
					routeSlashKW[key] = append(routeSlashKW[key], al, "/"+al)
				}
			}
			routeSlashSeen[name] = true
		}
	}

	var all []paletteCmd
	slashCount := 0
	skillCount := 0
	sessCount := 0

	// 0. Optional "<- Return" entry at very top when nav.Stack can pop back (or outside Chat).
	if p.ReturnLabel != "" && p.OnReturn != nil {
		all = append(all, paletteCmd{
			ID:          "nav-return",
			Label:       "← Return to " + p.ReturnLabel,
			Description: "Resume previous canvas",
			Shortcut:    keys.Format(km.First(keys.CmdBack, "esc")),
			Badge:       "Back",
			Group:       "Navigation",
			Scope:       "actions",
			Priority:    42,
			TopBrowse:   true,
			Keywords:    []string{"back", "return", "previous", strings.ToLower(p.ReturnLabel)},
			Run: func() {
				closePalette()
				p.OnReturn()
			},
		})
	} else if !p.CurrentRoute.IsPrimaryChat() {
		all = append(all, paletteCmd{
			ID:          "nav-return-chat",
			Label:       "← Return to Chat",
			Description: "Return to active conversation",
			Badge:       "Conversations",
			Group:       "Navigation",
			Scope:       "actions",
			Priority:    40,
			TopBrowse:   true,
			Keywords:    []string{"chat", "home", "back", "return", "conversation"},
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(CanvasRoute(ViewConversations, "chat", "", "", ""))
				}
			},
		})
	}

	// 1. CANVASES (all 4 shown immediately at top of empty "All" browse).
	for _, cv := range Canvases {
		cSpec := cv
		all = append(all, paletteCmd{
			ID:          "canvas-" + string(cSpec.View),
			Label:       cSpec.Title,
			Description: cSpec.Description,
			Badge:       "Canvas",
			Group:       "Canvases",
			Scope:       "actions",
			Priority:    32,
			TopBrowse:   true,
			Keywords:    append([]string{strings.ToLower(cSpec.Title), "canvas"}, cSpec.Keywords...),
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(CanvasRoute(cSpec.View, cSpec.DefaultLeaf, "", "", ""))
				}
			},
		})
	}

	// 2. SETTINGS CATEGORIES (all 6 one-word categories shown immediately below CANVASES on empty "All" browse).
	for _, cat := range SettingsCategories {
		catSpec := cat
		all = append(all, paletteCmd{
			ID:          "settings-cat-" + string(catSpec.ID),
			Label:       catSpec.Title,
			Description: catSpec.Description,
			Badge:       "Settings",
			Group:       "Settings",
			Scope:       "settings",
			Priority:    30,
			TopBrowse:   true,
			Keywords:    append([]string{strings.ToLower(catSpec.Title), "settings"}, catSpec.Keywords...),
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(SettingsRoute(catSpec.ID, catSpec.DefaultLeaf, "", ""))
				}
			},
		})
	}

	// 3. All canonical Canvas sub-views & 37 one-word Settings leaves (browsable in their scope, searchable everywhere).
	for _, entry := range PaletteEntries {
		e := entry
		kw := append([]string(nil), e.Keywords...)
		rKey := string(e.Route.EffectiveView()) + ":" + string(e.Route.Category) + ":" + e.Route.EffectiveLeaf()
		if extra := routeSlashKW[rKey]; len(extra) > 0 {
			kw = append(kw, extra...)
		}
		badge := e.Group
		if e.Scope == "settings" {
			badge = "Settings / " + e.Group
		}
		all = append(all, paletteCmd{
			ID:          e.ID,
			Label:       e.Title,
			Description: e.Description,
			Badge:       badge,
			Group:       e.Group,
			Scope:       e.Scope,
			Priority:    36,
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

	// 4. Live non-archived Sessions (top 5 shown on empty "All" browse; all searchable).
	for _, s := range p.Shell.Sessions {
		if s == nil || s.GetArchived() {
			continue
		}
		title := strings.TrimSpace(s.GetTitle())
		if title == "" {
			title = strings.TrimSpace(s.GetId())
		}
		if title == "" {
			title = "Untitled conversation"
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
			Priority:    20,
			TopBrowse:   sessCount <= 5,
			Keywords:    []string{sid, desc},
			Run: func() {
				closePalette()
				if p.OnSession != nil {
					p.OnSession(sid)
				}
			},
		})
	}

	// 5. Global & session app actions (shortcuts derived live from KeyBindings; zero hardcoded keystrings).
	quickActionIDs := map[string]bool{
		keys.CmdNewChat:       true,
		keys.CmdSessions:      true,
		keys.CmdModels:        true,
		keys.CmdTheme:         true,
		keys.CmdEmergencyStop: true,
		"shell-command":       true,
	}
	for _, k := range p.BaseCmds {
		if k.ID == keys.CmdPalette || k.ID == keys.CmdBack || k.Disabled {
			continue
		}
		cmd := k
		sc := ""
		if resolved := km.First(cmd.ID, cmd.Keys...); resolved != "" {
			sc = keys.Format(resolved)
		}
		grp := cmp.Or(cmd.Group, "Actions")
		topBrowse := quickActionIDs[cmd.ID]
		if topBrowse {
			grp = "Quick actions"
		}
		all = append(all, paletteCmd{
			ID:          cmd.ID,
			Label:       cmd.Label,
			Description: cmd.Description,
			Shortcut:    sc,
			Badge:       "Action",
			Group:       grp,
			Scope:       "actions",
			Priority:    24,
			TopBrowse:   topBrowse,
			Keywords:    cmd.Keywords,
			Run: func() {
				closePalette()
				if cmd.Run != nil {
					cmd.Run()
				}
			},
		})
	}

	// 6. Live ConfigService settings (0ms local index + debounced Find enrichment; search mode only).
	if qTrim != "" {
		seenCfg := make(map[string]bool)
		addCfg := func(cfgKey, section, title, desc string, prio int) {
			ck := strings.TrimSpace(cfgKey)
			if ck == "" || seenCfg[ck] {
				return
			}
			seenCfg[ck] = true
			dest := ResolveConfigRoute(ck, section)
			lbl := strings.TrimSpace(title)
			if lbl == "" {
				lbl = ck
			}
			badge := CategoryTitle(dest.Category) + " / " + LeafTitle(ViewSettings, dest.Category, dest.Leaf)
			all = append(all, paletteCmd{
				ID:          "cfg:" + ck,
				Label:       lbl,
				Description: cmp.Or(strings.TrimSpace(desc), ck),
				Badge:       badge,
				Group:       "Config",
				Scope:       "settings",
				Priority:    prio,
				TopBrowse:   false,
				Keywords:    []string{ck, section, badge},
				Run: func() {
					closePalette()
					if p.OnRoute != nil {
						p.OnRoute(dest)
					}
				},
			})
		}
		for _, h := range remoteHits {
			if h == nil || h.GetKey() == "" {
				continue
			}
			prio := 22 - int(h.GetRank())*2
			addCfg(h.GetKey(), h.GetSection(), h.GetTitle(), h.GetDescription(), prio)
		}
		for _, st := range p.Shell.ConfigSettings {
			if st == nil || st.GetInternal() || st.GetCoveredBy() != "" || st.GetEntryOf() != "" {
				continue
			}
			addCfg(st.GetKey(), cmp.Or(st.GetPlace(), st.GetSection()), st.GetTitle(), st.GetDescription(), 14)
		}
	}

	// 7. Server slash commands split into /Commands vs Skills (deduplicating canonical OPEN_VIEW commands).
	for _, cmd := range p.Shell.SlashCommands {
		if cmd == nil {
			continue
		}
		rawName := strings.TrimSpace(cmd.GetName())
		if rawName == "" {
			continue
		}
		isSkill := cmd.GetSkill() || cmd.GetBundle()
		if !isSkill && routeSlashSeen[rawName] && !cmd.GetArgumentRequired() {
			continue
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

	isSlashQuery := strings.HasPrefix(qTrim, "/")

	filterForScope := func(targetScope string) []paletteCmd {
		var scoped []paletteCmd
		for _, item := range all {
			if targetScope == "all" {
				if qTrim == "" {
					if !item.TopBrowse {
						continue
					}
				} else {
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

	// Strictly fixed viewport-aware height: shows all 4 Canvases + 6 Settings above the fold on 144x44
	// and fits cleanly inside 80x24 without overflowing the footer or jumping across filter/scroll/scope changes.
	listRows := min(max(vp.H-15, 5), 16)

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

	maxRowStart := max(0, len(rows)-listRows)
	if len(filtered) == 0 {
		activeIdx = 0
		rowScroll = 0
	} else {
		activeIdx = max(0, min(len(filtered)-1, activeIdx))
		rowScroll = max(0, min(maxRowStart, rowScroll))
	}

	ensureVisible := func(idx int) int {
		if idx < 0 || idx >= len(itemToRow) {
			return 0
		}
		r := itemToRow[idx]
		nextStart := rowScroll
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

	// Strictly single-row scope bar (FlexWrap: Off so height NEVER shifts on narrow viewports).
	compactScopes := vp.W < 92
	scopeNodes := make([]element.Node, 0, len(visibleScopes))
	for _, sc := range visibleScopes {
		scItem := sc
		active := scope == scItem.ID
		cnt := scopeCounts[scItem.ID]
		lbl := scItem.Label
		if compactScopes {
			switch scItem.ID {
			case "commands":
				lbl = "/Cmds"
			case "sessions":
				lbl = "Sess"
			}
		}
		if qTrim != "" && !compactScopes {
			lbl = fmt.Sprintf("%s %d", lbl, cnt)
		} else if !compactScopes && scItem.ID == "commands" && slashCount > 0 {
			lbl = fmt.Sprintf("/Cmds %d", slashCount)
		} else if !compactScopes && scItem.ID == "skills" && skillCount > 0 {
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
		}, component.Text(lbl, style.Style{Attrs: tabAttrs, TextWrap: style.WrapNone, Ornament: style.On})))
	}
	scopeBar := component.Row(component.Props{
		Width:      style.Full,
		Height:     style.Cells(1),
		Gap:        1,
		FlexWrap:   style.Off,
		Overflow:   style.OverflowHidden,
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
					// Leading '/' boosts /Commands and Skills non-destructively without mutating scope.
					setQuery(v)
					setActiveIdx(0)
					setRowScroll(0)
				}),
			},
			Placeholder: "Jump to a canvas, setting, session, or /command...",
		},
		Prefix: "⌕ ",
	})

	headerNode := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		searchInput,
		scopeBar,
		component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Color: palHair},
			FlexShrink: style.Off,
		}),
	)

	var listNodes []element.Node
	firstShownItem, lastShownItem := 0, 0
	if len(filtered) == 0 {
		emptyMsg := "No matches."
		if scope != "all" && scopeCounts["all"] > 0 {
			emptyMsg = fmt.Sprintf("No matches in %s — press Tab or switch to All (%d).", scope, scopeCounts["all"])
		}
		listNodes = append(listNodes, component.Box(
			component.Props{Width: style.Full, Padding: style.Edges{Top: 1, Left: 1, Right: 1}},
			component.Text(emptyMsg, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, Ornament: style.On}),
		))
	} else {
		rowEnd := min(len(rows), rowScroll+listRows)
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
						Ornament: style.On,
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
					Ornament:   style.On,
				}))
			}
			if qTrim != "" && item.Badge != "" {
				rightParts = append(rightParts, component.Text(item.Badge, style.Style{
					FG:         t.FGDisabled,
					TextWrap:   style.WrapNone,
					FlexShrink: style.Off,
					Ornament:   style.On,
				}))
			}
			if item.Shortcut != "" {
				rightParts = append(rightParts, component.Text(item.Shortcut, style.Style{
					FG:         t.Primary,
					TextWrap:   style.WrapNone,
					FlexShrink: style.Off,
					Ornament:   style.On,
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
				Ornament:       style.On,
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
					Ornament:   style.On,
				}),
				rightEl,
			))
		}
	}

	// Fixed 1-cell scrollbar column ALWAYS reserved; clicking snaps activeIdx inside the visible window.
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
					scrollWindow(target - rowScroll)
				}
				if h := searchRef.Current; h != nil {
					h.Focus()
				}
			}
		}
		barCells = append(barCells, component.Box(cellProps, component.Text(ch, style.Style{FG: fg, TextWrap: style.WrapNone, Ornament: style.On})))
	}

	listViewport := component.Row(component.Props{
		Width:      style.Full,
		Height:     style.Cells(listRows),
		MinHeight:  style.Cells(listRows),
		MaxHeight:  style.Cells(listRows),
		Overflow:   style.OverflowHidden,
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

	// Always-mounted 2-row Footer (shows match count + selected item detail or navigation hint).
	footLeft := fmt.Sprintf("%d matches", len(filtered))
	if len(filtered) > 0 && scrollable && firstShownItem > 0 {
		footLeft = fmt.Sprintf("%d–%d of %d", firstShownItem, lastShownItem, len(filtered))
	} else if len(filtered) == 1 {
		footLeft = "1 match"
	}
	escHint := cmp.Or(keys.Format(km.First(keys.CmdBack, "esc")), "Esc")
	footHint := fmt.Sprintf("↑↓ move · Enter open · Tab scope · %s close", escHint)
	if activeIdx >= 0 && activeIdx < len(filtered) && filtered[activeIdx].Description != "" && qTrim != "" {
		footHint = filtered[activeIdx].Description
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
			component.Text(footLeft, style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off, Ornament: style.On}),
			component.Text(footHint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapTruncate, Ornament: style.On}),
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

func filterPaletteCmds(all []paletteCmd, rawQuery string) []paletteCmd {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return all
	}
	slashBoost := strings.HasPrefix(q, "/")
	matchQ := q
	if slashBoost && len(q) > 1 {
		matchQ = strings.TrimPrefix(q, "/")
	}
	tokens := strings.Fields(matchQ)
	type scored struct {
		cmd   paletteCmd
		score int
		idx   int
	}
	var out []scored
	for i, cmd := range all {
		s := scorePaletteCmd(matchQ, q, tokens, slashBoost, cmd)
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

func scorePaletteCmd(matchQ, rawQ string, tokens []string, slashBoost bool, cmd paletteCmd) int {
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

	// Lone "/" lists all /Commands and Skills non-destructively while letting Backspace restore All immediately.
	if rawQ == "/" {
		if cmd.Scope == "commands" {
			return 200 + cmd.Priority
		}
		if cmd.Scope == "skills" {
			return 120 + cmd.Priority
		}
		return 0
	}

	var base int
	if len(tokens) <= 1 {
		base = scoreToken(matchQ)
		if slashBoost {
			if sRaw := scoreToken(rawQ); sRaw > base {
				base = sRaw
			}
		}
		if base == 0 {
			return 0
		}
	} else {
		total := 0
		for _, tok := range tokens {
			ts := scoreToken(tok)
			if ts == 0 {
				return 0
			}
			total += ts
		}
		base = total / len(tokens)
		if full := scorePaletteField(matchQ, cmd.Label, 140, false); full > base {
			base = full + 15
		}
		for _, kw := range cmd.Keywords {
			if fullKW := scorePaletteField(matchQ, kw, 130, false); fullKW > base {
				base = fullKW + 15
			}
		}
	}

	bonus := cmd.Priority
	if slashBoost {
		switch cmd.Scope {
		case "commands":
			bonus += 55
		case "skills":
			bonus += 30
		}
	}
	return base + bonus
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
		if idx == 0 || f[idx-1] == ' ' || f[idx-1] == '-' || f[idx-1] == '/' || f[idx-1] == '(' || f[idx-1] == '.' {
			return base + 40
		}
		return base + 25
	}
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
