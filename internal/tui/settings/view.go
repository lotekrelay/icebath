package settings

import (
	"context"
	"fmt"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// ViewProps configures the unified 6-category -> 37-leaf Settings workbench (TUI_SPEC.md Section 5).
type ViewProps struct {
	Runtime      *rt.Runtime
	Viewport     style.Size
	Route        nav.Route
	ReturnLabel  string
	OnReturn     func()
	RefreshRev   int
	OnNavigate   func(nav.Route)
	OnReplace    func(nav.Route)
	OnSignIn     func(engines.SignInRequest)
	OnOpenWidget func(w *extensionsv1.Widget, arg string)
	OnNotice     func(string)
}

type archiveModalState struct {
	Action engines.ArchiveAction
	Target string
}

// View renders the permanent 2-level left Tree (Select + filter below WideFrom) with in-place
// local + ConfigService.Find filtering and the uniform 3-part right pane:
// (1) Header (<- Return, title, badge), (2) Items/Actions or InlineWorkflow, (3) Owned Config.
var View = component.New(func(c *state.Ctx, p ViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)

	filter, setFilter := state.UseState(c, "")
	remoteHits, setRemoteHits := state.UseState(c, []*configv1.Hit(nil))
	activeTab, setActiveTab := state.UseState(c, p.Route.Tab)
	newProfName, setNewProfName := state.UseState(c, "")
	doctorLive, setDoctorLive := state.UseState(c, false)
	tabRev, setTabRev := state.UseState[uint64](c, 0)

	langOpen, setLangOpen := state.UseState(c, false)
	libraryTab, setLibraryTab := state.UseState(c, "")
	shellPathOpen, setShellPathOpen := state.UseState(c, false)
	uninstallOpen, setUninstallOpen := state.UseState(c, false)
	archiveModal, setArchiveModal := state.UseState[*archiveModalState](c, nil)

	// Sync active intra-leaf tab when NavSeq or Route changes; clear stale tree filter on external Palette/deep-link jumps.
	state.UseEffect(c, func() state.Cleanup {
		setActiveTab(p.Route.Tab)
		if p.Route.Target != "" {
			setFilter("")
		}
		return nil
	}, state.On(p.Route.NavSeq, p.Route.Category, p.Route.Leaf, p.Route.Tab))

	cfg := useConfigEngine(c, p.Runtime, shell, p.OnNotice)

	cat := p.Route.EffectiveCategory()
	leafID := p.Route.EffectiveLeaf()
	part := DefaultRegistry.PartitionSettings(cfg.Data.Sections, cfg.Data.Settings)

	// Resolve active leaf metadata (registered or synthesized).
	activeLeaf, ok := DefaultRegistry.LeafFor(cat, leafID)
	if !ok {
		for _, sl := range part.Synthesized {
			if sl.Category == cat && sl.ID == leafID {
				activeLeaf = sl
				ok = true
				break
			}
		}
	}
	if !ok {
		activeLeaf, _ = DefaultRegistry.LeafFor(nav.SettingsGeneral, "preferences")
	}

	aux, reloadAux := useLeafAuxLoader(c, p.Runtime, activeLeaf.Key(), shell)

	// Debounced ConfigService.Find enrichment for in-place tree search.
	fq := strings.TrimSpace(filter)
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil || len(fq) < 2 {
			setRemoteHits(nil)
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		timer := time.AfterFunc(140*time.Millisecond, func() {
			if ctx.Err() != nil {
				return
			}
			reqCtx, reqCancel := context.WithTimeout(ctx, 2*time.Second)
			defer reqCancel()
			resp, err := svcs.Config.Find(reqCtx, &configv1.FindRequest{Query: fq})
			if err == nil && ctx.Err() == nil {
				setRemoteHits(resp.GetHits())
			}
		})
		return func() {
			timer.Stop()
			cancel()
		}
	}, state.On(fq, p.Runtime))

	replace := p.OnReplace
	if replace == nil {
		replace = p.OnNavigate
	}
	selectLeaf := func(nextCat nav.SettingsCategory, nextLeaf string) {
		if replace != nil {
			replace(nav.SettingsRoute(nextCat, nextLeaf, "", ""))
		}
	}

	// Compute per-leaf search match counts for in-place filtering badges.
	fqLow := strings.ToLower(fq)
	secMap := make(map[string]*configv1.Section, len(cfg.Data.Sections))
	for _, s := range cfg.Data.Sections {
		if s != nil && s.GetKey() != "" {
			secMap[strings.ToLower(strings.TrimSpace(s.GetKey()))] = s
		}
	}
	remoteByLeaf := make(map[string]int)
	for _, h := range remoteHits {
		if h == nil {
			continue
		}
		cCat, cLeaf := DefaultRegistry.WayOut(h.GetKey(), secMap, nil)
		remoteByLeaf[string(cCat)+"."+cLeaf]++
	}

	leafMatchCount := func(l Leaf) (matched bool, count int) {
		if fqLow == "" {
			return true, 0
		}
		titleMatch := strings.Contains(strings.ToLower(l.Title+" "+l.Subtitle+" "+string(l.Category)), fqLow)
		for _, st := range part.ByLeaf[l.Key()] {
			if st == nil {
				continue
			}
			hay := strings.ToLower(st.GetKey() + " " + st.GetTitle() + " " + st.GetDescription() + " " + st.GetShown())
			if strings.Contains(hay, fqLow) {
				count++
			}
		}
		if rc := remoteByLeaf[l.Key()]; rc > count {
			count = rc
		}
		return titleMatch || count > 0, count
	}

	// Build permanent 2-level left Tree (never hides on search; filters in place with match badges).
	// Return link and filter input stay pinned above the scrollable category tree.
	var stickyHeader []element.Node
	var treeRows []element.Node
	var compactChoices []component.Choice[string]
	if p.ReturnLabel != "" && p.OnReturn != nil {
		stickyHeader = append(stickyHeader, component.Row(component.Props{
			ID:         "settings-return",
			Label:      "Return to " + p.ReturnLabel,
			Role:       "button",
			Width:      style.Full,
			Padding:    style.Edges{Left: 1, Right: 1, Top: 1},
			FG:         t.Primary,
			MouseShape: style.MouseShapePointer,
			FlexShrink: style.Off,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) { p.OnReturn() },
		}, component.Text("← Return to "+p.ReturnLabel, style.Style{TextWrap: style.WrapTruncate})))
	}
	stickyHeader = append(stickyHeader, component.Box(component.Props{
		Width:      style.Full,
		Padding:    style.Edges{Left: 1, Right: 1, Top: 1, Bottom: 1},
		FlexShrink: style.Off,
	}, component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:    "settings-tree-filter",
					Width: style.Full,
					OnKeyDown: func(ev *event.KeyEvent) {
						if ev != nil && ev.Key == event.KeyEscape && filter != "" {
							setFilter("")
							ev.PreventDefault()
							ev.StopPropagation()
						}
					},
				},
				Value: state.Bind(filter, setFilter),
			},
			Placeholder: "Filter...",
		},
		Prefix: component.IconSearch.Glyph(),
	})))

	firstCat := true
	for _, catSpec := range nav.SettingsCategories {
		cs := catSpec
		leaves := DefaultRegistry.LeavesIn(cs.ID)
		for _, sl := range part.Synthesized {
			if sl.Category == cs.ID {
				leaves = append(leaves, sl)
			}
		}
		var catLeafNodes []element.Node
		for _, lf := range leaves {
			leafItem := lf
			matched, hitCount := leafMatchCount(leafItem)
			if !matched {
				continue
			}
			active := activeLeaf.Category == leafItem.Category && activeLeaf.ID == leafItem.ID
			keyVal := leafItem.Key()

			compactLbl := cs.Title + " / " + leafItem.Title
			if hitCount > 0 {
				compactLbl = fmt.Sprintf("%s (%d)", compactLbl, hitCount)
			}
			compactChoices = append(compactChoices, component.Choice[string]{
				Item:  component.Item{ID: "set-compact-" + keyVal, Label: compactLbl, Group: cs.Title},
				Value: keyVal,
			})

			fg := t.FGSecondary
			var bg style.Color
			var attrs style.Attr
			if active {
				fg = t.Primary
				bg = style.Mix(t.BG, t.Primary, 0.18)
				attrs = style.Bold
			}
			var badgeNode element.Node
			if hitCount > 0 {
				badgeNode = component.Text(fmt.Sprintf("%d", hitCount), style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off})
			} else {
				modCount := 0
				for _, st := range part.ByLeaf[keyVal] {
					if st != nil && st.GetChanged() {
						modCount++
					}
				}
				if modCount > 0 {
					badgeNode = component.Text("•", style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off})
				}
			}

			catLeafNodes = append(catLeafNodes, component.Row(component.Props{
				ID:             "set-leaf-" + keyVal,
				Label:          leafItem.Title,
				Role:           "option",
				Width:          style.Full,
				Padding:        style.Edges{Left: 2, Right: 1},
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				BG:             bg,
				FG:             fg,
				MouseShape:     style.MouseShapePointer,
				FlexShrink:     style.Off,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				},
				OnClick: func(*event.MouseEvent) { selectLeaf(leafItem.Category, leafItem.ID) },
			},
				component.Text(leafItem.Title, style.Style{Attrs: attrs, TextWrap: style.WrapTruncate}),
				badgeNode,
			))
		}
		if len(catLeafNodes) == 0 {
			continue
		}
		topPad := 1
		if firstCat {
			topPad = 0
			firstCat = false
		}
		treeRows = append(treeRows, component.Text(strings.ToUpper(cs.Title), style.Style{
			FG:         t.FGDisabled,
			Attrs:      style.Bold,
			Padding:    style.Edges{Left: 1, Right: 1, Top: style.Cells(topPad)},
			TextWrap:   style.WrapNone,
			FlexShrink: style.Off,
		}))
		treeRows = append(treeRows, catLeafNodes...)
	}

	leftRail := component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	},
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, stickyHeader...),
		component.ScrollView(component.ScrollViewProps{
			Props: component.Props{
				ID:        "settings-tree-rail",
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
				MinHeight: style.Zero,
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 0, Padding: style.Edges{Bottom: 1}}, treeRows...)),
	)

	activePair := activeLeaf.Key()
	compactTop := component.Col(component.Props{Width: style.Full, Gap: 1, Padding: style.Edges{Top: 1, Bottom: 1}, FlexShrink: style.Off},
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			func() element.Node {
				if p.ReturnLabel != "" && p.OnReturn != nil {
					return kit.PlainBtn("settings-compact-return", "← "+p.ReturnLabel, t.Primary, false, p.OnReturn)
				}
				return nil
			}(),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "settings-compact-leaf",
						FlexGrow:  1,
						FlexBasis: style.Zero,
						MinWidth:  style.Cells(18),
					},
					Value: state.Bind(activePair, func(v string) {
						cPart, lPart, ok := strings.Cut(v, ".")
						if ok {
							selectLeaf(nav.SettingsCategory(cPart), lPart)
						}
					}),
				},
				Choices: component.Choices[string]{Options: compactChoices},
			}),
		),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "settings-compact-filter", Width: style.Full},
					Value: state.Bind(filter, setFilter),
				},
				Placeholder: "Filter...",
			},
			Prefix: component.IconSearch.Glyph(),
		}),
	)

	// Uniform 3-part right pane:
	// (1) Header (<- Return on wide if no left-rail back needed, title, subtitle, modified count)
	owned := part.ByLeaf[activeLeaf.Key()]
	modifiedCount := 0
	for _, st := range owned {
		if st != nil && st.GetChanged() {
			modifiedCount++
		}
	}
	var headerBadge element.Node
	if modifiedCount > 0 {
		headerBadge = component.Text(fmt.Sprintf("%d modified", modifiedCount), style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off})
	}
	part1Header := kit.SectionHead(t, activeLeaf.Title, activeLeaf.Subtitle, headerBadge)

	// (2) Items / Actions / InlineWorkflow
	modals := leafModalCallbacks{
		OpenLanguage:  func() { setLangOpen(true) },
		OpenLibrary:   func(tab string) { setLibraryTab(tab) },
		OpenShellPath: func() { setShellPathOpen(true) },
		OpenUninstall: func() { setUninstallOpen(true) },
		OpenArchive:   func(act engines.ArchiveAction, target string) { setArchiveModal(&archiveModalState{Action: act, Target: target}) },
		OpenRaw:       cfg.OpenRaw,
	}
	part2Workflow := renderLeafWorkflow(
		c, t, p, activeLeaf, aux, reloadAux, cfg, modals,
		newProfName, setNewProfName, activeTab, func(next string) {
			setActiveTab(next)
			setTabRev(tabRev + 1)
		}, tabRev, doctorLive, setDoctorLive,
	)

	// (3) Owned Config (uniform ItemRow + Advanced Accordion)
	part3Owned := cfg.RenderOwnedRows(t, activeLeaf, owned, fq, p.Route.Target, p.OnNavigate)

	// Every leaf embeds inline-flow content inside one unified right-pane ScrollView (zero double-scroll).
	rightContent := component.ScrollView(component.ScrollViewProps{
		Props: component.Props{
			Key:    "settings-leaf-" + activeLeaf.Key(),
			ID:     "settings-right-scroll",
			Width:  style.Full,
			Height: style.Full,
		},
	}, component.Col(component.Props{
		Width:   style.Full,
		Gap:     1,
		Padding: style.Edges{Left: 2, Right: 2, Top: 1, Bottom: 2},
	}, part1Header, part2Workflow, part3Owned))

	wb := kit.ResponsiveWorkbench("settings-split", p.Viewport, 25, compactTop, leftRail, rightContent)

	var overlays []element.Node
	overlays = append(overlays, cfg.RenderOverlays(t)...)
	if langOpen {
		overlays = append(overlays, engines.LanguageDialog(engines.LanguageDialogProps{
			Runtime:   p.Runtime,
			OnClose:   func() { setLangOpen(false) },
			OnChanged: func() { reloadAux(); cfg.Reload() },
		}))
	}
	if libraryTab != "" {
		overlays = append(overlays, engines.LibraryDialog(engines.LibraryDialogProps{
			Runtime:  p.Runtime,
			Tab:      libraryTab,
			OnClose:  func() { setLibraryTab("") },
			OnNotice: p.OnNotice,
		}))
	}
	if shellPathOpen {
		overlays = append(overlays, engines.ShellPathDialog(engines.ShellPathDialogProps{
			Runtime: p.Runtime,
			Report:  aux.ShellPath,
			Err:     aux.ShellPathErr,
			OnClose: func() { setShellPathOpen(false) },
			Reload:  reloadAux,
		}))
	}
	if uninstallOpen {
		overlays = append(overlays, engines.UninstallDialog(engines.UninstallDialogProps{
			Runtime: p.Runtime,
			OnClose: func() { setUninstallOpen(false) },
		}))
	}
	if archiveModal != nil {
		overlays = append(overlays, engines.ArchiveDialog(engines.ArchiveDialogProps{
			Runtime: p.Runtime,
			Action:  archiveModal.Action,
			Target:  archiveModal.Target,
			OnClose: func() { setArchiveModal(nil) },
			OnDone: func(msg string) {
				if p.OnNotice != nil {
					p.OnNotice(msg)
				}
				reloadAux()
			},
		}))
	}

	if len(overlays) == 0 {
		return wb
	}
	children := append([]element.Node{wb}, overlays...)
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	}, children...)
})
