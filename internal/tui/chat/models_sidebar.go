package chat

import (
	"fmt"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// ModelOption represents one selectable model entry inside a ProviderGroup.
type ModelOption struct {
	ID        string
	Title     string
	Note      string
	Abilities string
	Context   int64
	Canonical string
}

// ProviderGroup holds one configured provider and its selectable models for the right-side Model Picker.
type ProviderGroup struct {
	Name         string
	DisplayName  string
	DefaultModel string
	Ready        bool
	Local        bool
	Loading      bool
	Note         string
	Models       []ModelOption
}

type modelsSidebarProps struct {
	Groups          []ProviderGroup
	Loading         bool
	Err             string
	ActiveProvider  string
	ActiveModel     string
	PrimaryProvider string
	PrimaryModel    string
	InDrawer        bool
	PadRight        int
	Connected       bool
	ReadOnly        bool
	OnSelectModel   func(provider, model string)
	OnRefresh       func()
	OnRoute         func(nav.Route)
}

var modelsSidebar = component.New(func(c *state.Ctx, p modelsSidebarProps) element.Node {
	t := state.Use(c, app.Theme)
	filterQuery, setFilterQuery := state.UseState(c, "")
	collapsed, setCollapsed := state.UseState(c, map[string]bool{})

	qTrim := strings.TrimSpace(filterQuery)
	qLow := strings.ToLower(qTrim)
	compactQ := strings.NewReplacer("-", "", "_", "", " ", "", "/", "", ".", "").Replace(qLow)

	toggleGroup := func(name string) {
		next := make(map[string]bool, len(collapsed)+1)
		for k, v := range collapsed {
			next[k] = v
		}
		next[name] = !next[name]
		setCollapsed(next)
	}

	type filteredGroup struct {
		Group  ProviderGroup
		Models []ModelOption
	}
	var shown []filteredGroup
	var firstMatchProv, firstMatchModel string

	for _, g := range p.Groups {
		dispName := strings.TrimSpace(g.DisplayName)
		if dispName == "" {
			dispName = g.Name
		}
		provMatches := qLow == "" || matchesModelQuery(dispName+" "+g.Name, qLow, compactQ)
		var matched []ModelOption
		for _, m := range g.Models {
			if qLow == "" || provMatches || matchesModelQuery(m.ID+" "+m.Title+" "+m.Canonical+" "+m.Note+" "+m.Abilities, qLow, compactQ) {
				matched = append(matched, m)
				if firstMatchModel == "" && g.Ready {
					firstMatchProv = g.Name
					firstMatchModel = m.ID
				}
			}
		}
		if qLow != "" && !provMatches && len(matched) == 0 {
			continue
		}
		shown = append(shown, filteredGroup{Group: g, Models: matched})
	}

	sideElev := style.Elevation(0)
	if p.InDrawer {
		sideElev = 1
	}
	sideHair := func() element.Node {
		return component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 1}, FlexShrink: style.Off},
			kit.Hairline(t, sideElev),
		)
	}

	activeProv := strings.TrimSpace(p.ActiveProvider)
	activeModel := strings.TrimSpace(p.ActiveModel)
	if activeModel == "" {
		activeProv = strings.TrimSpace(p.PrimaryProvider)
		activeModel = strings.TrimSpace(p.PrimaryModel)
	}

	var rows []element.Node
	if p.Err != "" {
		rows = append(rows, component.Text("Failed to load models: "+p.Err, style.Style{FG: t.Danger, Padding: style.XY(1, 1), TextWrap: style.WrapWord}))
	}

	for gi, fg := range shown {
		g := fg.Group
		dispName := strings.TrimSpace(g.DisplayName)
		if dispName == "" {
			dispName = g.Name
		}
		if gi > 0 {
			rows = append(rows, sideHair())
		}
		isCollapsed := qLow == "" && collapsed[g.Name]
		chev := "▾"
		if isCollapsed {
			chev = "▸"
		}
		rightMeta := ""
		rightFG := t.FGDisabled
		switch {
		case !g.Ready:
			rightMeta = "setup"
			rightFG = t.Warning
		case g.Loading && len(fg.Models) == 0:
			rightMeta = "…"
		default:
			rightMeta = fmt.Sprintf("%d", len(fg.Models))
		}
		provName := g.Name
		rows = append(rows, component.Row(component.Props{
			Key:            "grp-" + provName,
			ID:             "side-models-group-" + provName,
			Label:          dispName,
			Role:           "button",
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            1,
			Padding:        style.Edges{Left: 1, Right: 1, Top: 1, Bottom: 0},
			FlexShrink:     style.Off,
			MouseShape:     style.MouseShapePointer,
			FG:             t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				toggleGroup(provName)
			},
		},
			component.Text(chev+" "+dispName, style.Style{Attrs: style.Bold, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
			component.Text(rightMeta, style.Style{FG: rightFG, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))

		if isCollapsed {
			continue
		}

		if !g.Ready {
			rows = append(rows, component.Box(component.Props{
				Key:        "setup-" + provName,
				ID:         "side-models-setup-" + provName,
				Label:      "Configure " + dispName,
				Tooltip:    "Open provider settings for " + dispName,
				Role:       "button",
				Width:      style.Full,
				Padding:    style.Edges{Left: 3, Right: 1, Top: 0, Bottom: 1},
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.Primary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) {
					if p.OnRoute != nil {
						p.OnRoute(nav.Route{View: nav.ViewModels, Section: "providers", Target: "prov:" + provName})
					}
				},
			}, component.Text("Connect →", style.Style{TextWrap: style.WrapNone})))
			continue
		}

		if g.Loading && len(fg.Models) == 0 {
			rows = append(rows, component.Text("Loading models...", style.Style{FG: t.FGDisabled, Padding: style.Edges{Left: 3, Right: 1, Bottom: 1}}))
			continue
		}
		if len(fg.Models) == 0 {
			note := strings.TrimSpace(g.Note)
			if note == "" {
				note = "No models listed"
			}
			rows = append(rows, component.Text(note, style.Style{FG: t.FGDisabled, Padding: style.Edges{Left: 3, Right: 1, Bottom: 1}, TextWrap: style.WrapWord}))
			continue
		}

		for _, mdl := range fg.Models {
			mID := mdl.ID
			label := modelRowLabel(g.Name, mdl)
			isActive := activeModel != "" && mID == activeModel && (activeProv == "" || activeProv == provName)
			isPrimary := p.PrimaryModel != "" && mID == p.PrimaryModel && (p.PrimaryProvider == "" || p.PrimaryProvider == provName)

			tipParts := []string{dispName + " · " + mID}
			if mdl.Context > 0 {
				tipParts = append(tipParts, formatTokens(mdl.Context)+" ctx")
			}
			if strings.TrimSpace(mdl.Abilities) != "" {
				tipParts = append(tipParts, strings.TrimSpace(mdl.Abilities))
			}
			if strings.TrimSpace(mdl.Note) != "" {
				tipParts = append(tipParts, strings.TrimSpace(mdl.Note))
			}
			if isPrimary && !isActive {
				tipParts = append(tipParts, "profile default")
			}
			tooltip := strings.Join(tipParts, " · ")

			navMat := style.Plain
			navTone := style.ToneAuto
			navFG := t.FGSecondary
			var rowWhen style.When
			if isActive {
				navMat = style.Tint
				navTone = style.Primary
				navFG = t.Primary
				surf := style.Surface{Material: navMat, Tone: navTone}
				bg, fg, _ := t.Paint(surf, 0)
				lock := style.Style{Ink: style.Ink{BG: bg, FG: fg}}
				rowWhen = style.When{
					style.Hovered: lock,
					style.Pressed: lock,
				}
			} else {
				rowWhen = style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				}
			}

			var spans []text.Span
			if isActive {
				spans = append(spans, text.Span{Text: "● ", Ink: style.Ink{FG: t.Primary}})
			}
			labelInk := style.Ink{}
			if isActive {
				labelInk.Attrs = style.Bold
			}
			spans = append(spans, text.Span{Text: label, Ink: labelInk})

			disabled := p.ReadOnly || !p.Connected
			mouseShape := style.MouseShapePointer
			if disabled {
				mouseShape = style.MouseShapeNotAllowed
			}

			rows = append(rows, component.Row(component.Props{
				Key:        "mdl-" + provName + "-" + mID,
				ID:         "side-model-" + provName + "-" + mID,
				Label:      label,
				Tooltip:    tooltip,
				Role:       "button",
				Disabled:   disabled,
				Width:      style.Full,
				Material:   navMat,
				Tone:       navTone,
				Padding:    style.Edges{Left: 2, Right: 1},
				Gap:        1,
				AlignItems: style.Center,
				FlexShrink: style.Off,
				MouseShape: mouseShape,
				FG:         navFG,
				When:       rowWhen,
				OnClick: func(*event.MouseEvent) {
					if !disabled && p.OnSelectModel != nil {
						p.OnSelectModel(provName, mID)
					}
				},
			}, component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}, spans...)))
		}
	}

	if len(shown) == 0 && p.Err == "" {
		switch {
		case p.Loading:
			rows = append(rows, component.Text("Loading models...", style.Style{FG: t.FGDisabled, Padding: style.XY(1, 1)}))
		case qTrim != "":
			rows = append(rows, component.Text("No matching models", style.Style{FG: t.FGDisabled, Padding: style.XY(1, 1)}))
		default:
			rows = append(rows, component.Col(component.Props{Width: style.Full, Padding: style.XY(1, 1), Gap: 1},
				component.Text("No models configured", style.Style{FG: t.FGDisabled}),
				component.Box(component.Props{
					ID:         "side-models-open-settings",
					Label:      "Open Models",
					Tooltip:    "Configure a provider and default model",
					Role:       "button",
					Focusable:  false,
					FlexShrink: style.Off,
					MouseShape: style.MouseShapePointer,
					FG:         t.Primary,
					When: style.When{
						style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
						style.Pressed: {Ink: style.Ink{FG: t.Primary}},
					},
					OnClick: func(*event.MouseEvent) {
						if p.OnRoute != nil {
							p.OnRoute(nav.Route{View: nav.ViewModels, Section: "providers", Target: "providers"})
						}
					},
				}, component.Text("Open Models →", style.Style{TextWrap: style.WrapNone})),
			))
		}
	}

	// Recessed 3-row filter input directly under Models header — mirrors Sessions filter box.
	filterBox := component.Box(component.Props{
		Width:      style.Full,
		Padding:    style.Edges{Left: 1},
		FlexShrink: style.Off,
	}, component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:    "side-models-filter",
					Width: style.Full,
					OnKeyDown: func(ev *event.KeyEvent) {
						if ev.Key == event.KeyEscape {
							if filterQuery != "" {
								setFilterQuery("")
							}
							ev.PreventDefault()
							ev.StopPropagation()
						}
					},
				},
				Value: state.Bind(filterQuery, setFilterQuery),
			},
			Placeholder: "Filter models...",
			OnSubmit: func(string) {
				if firstMatchModel != "" && !p.ReadOnly && p.Connected && p.OnSelectModel != nil {
					p.OnSelectModel(firstMatchProv, firstMatchModel)
				}
			},
		},
		Prefix: component.IconSearch.Glyph(),
	}))

	var headLeft element.Node
	if !p.InDrawer {
		headLeft = component.Text("Models", style.Style{FG: t.FGHighlight, Attrs: style.Bold, FlexShrink: style.Off})
	}
	var headRight []element.Node
	if p.OnRefresh != nil {
		refreshFG := t.FGSecondary
		if p.Loading {
			refreshFG = theme.Crimson(t)
		}
		headRight = append(headRight, component.Box(component.Props{
			ID:         "side-models-refresh",
			Label:      "Refresh models",
			Tooltip:    "Refresh provider models",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         refreshFG,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnRefresh()
			},
		}, component.Text("↻", style.Style{TextWrap: style.WrapNone})))
	}
	if p.OnRoute != nil {
		headRight = append(headRight, component.Box(component.Props{
			ID:         "side-models-manage",
			Label:      "Manage",
			Tooltip:    "Open Models & Providers settings",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnRoute(nav.Route{View: nav.ViewModels, Section: "providers", Target: "providers"})
			},
		}, component.Text("Manage", style.Style{TextWrap: style.WrapNone})))
	}

	headRow := component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            1,
		Padding:        style.Edges{Left: 2, Right: 1},
		FlexShrink:     style.Off,
	},
		headLeft,
		component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, headRight...),
	)

	sidePad := style.Edges{Top: 1, Left: 1, Right: style.Cells(p.PadRight)}
	if p.InDrawer {
		sidePad = style.Edges{}
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   sidePad,
		Gap:       0,
	},
		headRow,
		sideHair(),
		filterBox,
		sideHair(),
		component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
		),
	)
})

func modelRowLabel(providerName string, m ModelOption) string {
	if s := strings.TrimSpace(m.Title); s != "" {
		return s
	}
	id := strings.TrimSpace(m.ID)
	if providerName != "" && strings.HasPrefix(strings.ToLower(id), strings.ToLower(providerName)+"/") {
		if rest := id[len(providerName)+1:]; rest != "" {
			return rest
		}
	}
	return id
}

func matchesModelQuery(hay, cleanQ, compactQ string) bool {
	low := strings.ToLower(hay)
	if strings.Contains(low, cleanQ) {
		return true
	}
	if compactQ != "" {
		compactHay := strings.NewReplacer("-", "", "_", "", " ", "", "/", "", ".", "").Replace(low)
		if strings.Contains(compactHay, compactQ) {
			return true
		}
	}
	return false
}
