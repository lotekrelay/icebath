package kit

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// Layout breakpoints matching Matrix's own cmd/guide idioms.
const (
	WideFrom  = 104 // show sidebar / side-by-side workbenches
	RoomyFrom = 30  // 3-row header and spacious vertical rhythm
)

// FlexFill is the standard Matrix flex-fill quartet so scroll/split panes expand and shrink cleanly.
var FlexFill = component.Props{
	FlexGrow:  1,
	FlexBasis: style.Zero,
	MinWidth:  style.Zero,
	MinHeight: style.Zero,
}

// TextOrNil renders styled text only when s is non-empty, preventing blank phantom rows inside Gap: 1 containers.
func TextOrNil(s string, st style.Style) element.Node {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return component.Text(s, st)
}

func panelElevation(t style.Theme, elev style.Elevation) style.Elevation {
	if t.Scheme == style.Light && elev < 0 {
		return -elev
	}
	return elev
}

// StillPanel renders a borderless tonal panel using FramePad (half-row top/bottom fill inset + half-row margin)
// with hover locked on BG, FG, and Border.Color so child mouseovers never flash the container.
// Guarantees: ZERO visible line border on filled BG, ZERO 0-vertical-padding background, ZERO touching lines.
func StillPanel(t style.Theme, elev style.Elevation, padX int, gap int, children ...element.Node) *element.Element {
	surf := style.Surface{Material: style.Panel, Elevation: panelElevation(t, elev)}
	return component.Col(component.Props{
		Width:      style.Full,
		Material:   surf.Material,
		Elevation:  surf.Elevation,
		Border:     style.Border{Frame: style.FramePad},
		Padding:    style.XY(padX, 0),
		Gap:        style.Cells(gap),
		When:       theme.Still(t, surf),
		FlexShrink: style.Off,
	}, children...)
}

// StillPanelGrow is like StillPanel but fills remaining vertical/horizontal flex space.
func StillPanelGrow(t style.Theme, elev style.Elevation, padX int, gap int, children ...element.Node) *element.Element {
	surf := style.Surface{Material: style.Panel, Elevation: panelElevation(t, elev)}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Material:  surf.Material,
		Elevation: surf.Elevation,
		Border:    style.Border{Frame: style.FramePad},
		Padding:   style.XY(padX, 0),
		Gap:       style.Cells(gap),
		When:      theme.Still(t, surf),
	}, children...)
}

// TintBar renders a standalone semantic 3-row (FramePad) tinted bar with half-row pad and margin above/below.
func TintBar(t style.Theme, tone style.Tone, padX int, children ...element.Node) *element.Element {
	surf := style.Surface{Material: style.Tint, Tone: tone}
	return component.Row(component.Props{
		Width:          style.Full,
		Material:       surf.Material,
		Tone:           surf.Tone,
		Border:         style.Border{Frame: style.FramePad},
		Padding:        style.XY(padX, 0),
		Gap:            2,
		AlignItems:     style.Center,
		JustifyContent: style.SpaceBetween,
		When:           theme.Still(t, surf),
		FlexShrink:     style.Off,
	}, children...)
}

// TintPanel renders a multi-line semantic tinted container using FramePad with locked hover.
func TintPanel(t style.Theme, tone style.Tone, padX int, gap int, children ...element.Node) *element.Element {
	surf := style.Surface{Material: style.Tint, Tone: tone}
	return component.Col(component.Props{
		Width:      style.Full,
		Material:   surf.Material,
		Tone:       surf.Tone,
		Border:     style.Border{Frame: style.FramePad},
		Padding:    style.XY(padX, 0),
		Gap:        style.Cells(gap),
		When:       theme.Still(t, surf),
		FlexShrink: style.Off,
	}, children...)
}

// rowPadEntry records built-in vertical blank rows inside a listRowLayout element (e.g. a 2-line row beside
// a 3-row FramePad button already has 1 blank row below text) so GroupCard keeps top/bottom gaps strictly symmetric.
type rowPadEntry struct {
	el       *element.Element
	emptyTop int
	emptyBot int
}

var (
	kitMetaMu  sync.RWMutex
	tallRing   [512]*element.Element
	tallHead   int
	rowPadRing [512]rowPadEntry
	rowPadHead int
)

// MarkTall records that el renders at 3-row FramePad height (Button, SplitButton, Input, Select, SegmentedBar)
// so listRowLayout and GroupCard compute exact symmetric vertical padding around sibling text lines.
func MarkTall(el *element.Element) *element.Element {
	if el == nil {
		return nil
	}
	kitMetaMu.Lock()
	tallRing[tallHead] = el
	tallHead = (tallHead + 1) % len(tallRing)
	kitMetaMu.Unlock()
	return el
}

func isTallNode(n element.Node) bool {
	el, ok := n.(*element.Element)
	if !ok || el == nil {
		return false
	}
	kitMetaMu.RLock()
	defer kitMetaMu.RUnlock()
	for i := range tallRing {
		if tallRing[i] == el {
			return true
		}
	}
	return false
}

func markRowPad(el *element.Element, emptyTop, emptyBot int) {
	if el == nil {
		return
	}
	kitMetaMu.Lock()
	rowPadRing[rowPadHead] = rowPadEntry{el: el, emptyTop: emptyTop, emptyBot: emptyBot}
	rowPadHead = (rowPadHead + 1) % len(rowPadRing)
	kitMetaMu.Unlock()
}

func lookupRowPad(n element.Node) (emptyTop, emptyBot int) {
	el, ok := n.(*element.Element)
	if !ok || el == nil {
		return 0, 0
	}
	kitMetaMu.RLock()
	defer kitMetaMu.RUnlock()
	for i := range rowPadRing {
		if rowPadRing[i].el == el {
			return rowPadRing[i].emptyTop, rowPadRing[i].emptyBot
		}
	}
	return 0, 0
}

// cleanDesc trims whitespace and removes trailing single periods on single-sentence UI descriptions
// so every row and subtitle across the app has consistent, crisp punctuation without stray periods.
func cleanDesc(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, "...") {
		return s
	}
	if strings.HasSuffix(s, ".") && !strings.Contains(s, ". ") {
		return strings.TrimSuffix(s, ".")
	}
	return s
}

func countWrappedLines(s string, maxW int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if maxW <= 0 {
		return 1
	}
	total := 0
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			total++
			continue
		}
		lines := 1
		lineW := text.Width(words[0])
		for _, w := range words[1:] {
			ww := text.Width(w)
			if lineW+1+ww > maxW {
				lines++
				lineW = ww
			} else {
				lineW += 1 + ww
			}
		}
		total += lines
	}
	return total
}

// PrimaryBtn renders a native 3-row Matrix Solid primary CTA button.
func PrimaryBtn(id, label string, tone style.Tone, onClick func()) *element.Element {
	if tone == style.ToneAuto {
		tone = style.Primary
	}
	return MarkTall(component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         id,
			Label:      label,
			Material:   style.Solid,
			Tone:       tone,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if onClick != nil {
					onClick()
				}
			},
		},
	}))
}

// SecondaryBtn renders a native 3-row Matrix Tint button with crisp contrast in both Dark and Light polarity.
func SecondaryBtn(id, label string, tone style.Tone, onClick func()) *element.Element {
	return MarkTall(component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         id,
			Label:      label,
			Material:   style.Tint,
			Tone:       tone,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if onClick != nil {
					onClick()
				}
			},
		},
	}))
}

// SplitOption describes one dropdown entry inside a multipart SplitButton's Popover menu.
type SplitOption struct {
	ID    string
	Label string
	Run   func()
}

// SplitButtonProps configures a native 3-row Matrix multipart split button:
// left half executes the default action; right chevron opens a Popover list of alternative actions.
type SplitButtonProps struct {
	ID        string
	Label     string
	Primary   bool
	Tone      style.Tone
	OnDefault func()
	Options   []SplitOption
}

// SplitButton renders a borderless 3-row FramePad two-part action button (default action + ▾ Popover menu).
func SplitButton(p SplitButtonProps) *element.Element {
	return MarkTall(splitButtonComp(p))
}

var splitButtonComp = component.New(func(c *state.Ctx, p SplitButtonProps) element.Node {
	t := state.Use(c, app.Theme)
	open, setOpen := state.UseState(c, false)
	tone := p.Tone
	if tone == style.ToneAuto && p.Primary {
		tone = style.Primary
	}

	leftMat := style.Tint
	rightMat := style.Tint
	if p.Primary {
		leftMat = style.Solid
	}

	mainBtn := component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         p.ID,
			Label:      p.Label,
			Material:   leftMat,
			Tone:       tone,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if p.OnDefault != nil {
					p.OnDefault()
				}
			},
		},
	})
	if len(p.Options) == 0 {
		return mainBtn
	}

	activeOpt, setActiveOpt := state.UseState(c, "")
	if activeOpt == "" && len(p.Options) > 0 {
		activeOpt = p.Options[0].ID
	}

	menu := component.List(component.ListProps[SplitOption]{
		Collection: component.Collection[SplitOption]{
			Props: component.Props{
				ID:        p.ID + "-list",
				Label:     p.Label + " options",
				Width:     style.Full,
				AutoFocus: true,
			},
			Items:    p.Options,
			ItemKey:  func(o SplitOption) string { return o.ID },
			ItemText: func(o SplitOption) string { return o.Label },
			Selected: state.Bind(activeOpt, setActiveOpt),
			OnSelect: func(e component.Entry[SplitOption]) {
				setActiveOpt(e.Key)
			},
			OnActivate: func(e component.Entry[SplitOption]) {
				setOpen(false)
				if e.Item.Run != nil {
					e.Item.Run()
				}
			},
		},
	})

	moreGlyph := "▾"
	if open {
		moreGlyph = "▴"
	}

	moreProps := component.Props{
		ID:             p.ID + "-more",
		Label:          moreGlyph,
		Material:       rightMat,
		Tone:           tone,
		Padding:        style.XY(1, 0),
		JustifyContent: style.Center,
		AlignItems:     style.Center,
		FlexShrink:     style.Off,
	}
	if !p.Primary {
		// Give secondary split buttons a subtle 1-step shade difference on the chevron cap so the two halves read cleanly without borders.
		tintBG, tintFG, _ := t.Paint(style.Surface{Material: rightMat, Tone: tone}, 0)
		capBG := style.Mix(tintBG, t.BG, 0.30)
		capHover := style.Mix(tintBG, t.Primary, 0.18)
		if t.Scheme == style.Light {
			capBG = style.Mix(tintBG, t.FG, 0.08)
		}
		moreProps.BG = capBG
		moreProps.FG = tintFG
		moreProps.When = style.When{
			style.Hovered:  {Ink: style.Ink{BG: capHover, FG: t.FGHighlight}},
			style.Selected: {Ink: style.Ink{BG: capHover, FG: t.FGHighlight}},
		}
	}
	if open {
		moreProps.State = style.Selected
	}
	moreBtn := component.Button(component.ButtonProps{
		Props: moreProps,
	})

	popW := 22
	for _, o := range p.Options {
		if n := text.Width(o.Label) + 8; n > popW {
			popW = n
		}
	}
	if popW > 56 {
		popW = 56
	}

	return component.Row(component.Props{
		Gap:        0,
		AlignItems: style.Center,
		FlexShrink: style.Off,
	},
		mainBtn,
		component.Popover(component.PopoverProps{
			Props: component.Props{
				ID:        p.ID + "-popover",
				Label:     p.Label + " menu",
				Material:  style.Panel,
				Elevation: 1,
				Border:    style.Border{Frame: style.FrameNone},
				Width:     style.Cells(popW),
			},
			Side:    style.Bottom | style.Right,
			Open:    state.Bind(open, setOpen),
			Content: menu,
		}, moreBtn),
	)
})

// PlainBtn renders a clean zero-BG interactive text button (no 0-pad colored slab).
func PlainBtn(id, label string, fg style.Color, zeroPad bool, onClick func()) *element.Element {
	if zeroPad {
		return component.Box(component.Props{
			ID:         id,
			Label:      label,
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			OnClick: func(*event.MouseEvent) {
				if onClick != nil {
					onClick()
				}
			},
		}, component.Text(label, style.Style{FG: fg, TextWrap: style.WrapNone}))
	}
	return MarkTall(component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         id,
			Label:      label,
			Material:   style.Plain,
			Height:     style.Cells(3),
			FG:         fg,
			TabIndex:   -1,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if onClick != nil {
					onClick()
				}
			},
		},
	}))
}

// StatusDot renders a compact colored dot + short label with NO background fill (for concise status pills).
func StatusDot(dotColor, textColor style.Color, label string) *element.Element {
	return component.RichText(component.Props{TextWrap: style.WrapNone, FlexShrink: style.Off},
		text.Span{Text: "● ", Ink: style.Ink{FG: dotColor}},
		text.Span{Text: label, Ink: style.Ink{FG: textColor}},
	)
}

// StatusRow renders a colored dot + hanging-indented wrappable prose line (for Doctor findings, Status rows, and paths).
func StatusRow(dotColor, textColor style.Color, label string) *element.Element {
	return component.Row(component.Props{
		Width:      style.Full,
		AlignItems: style.Start,
		Gap:        0,
		FlexShrink: style.Off,
	},
		component.Text("● ", style.Style{FG: dotColor, Width: style.Cells(2), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(label, style.Style{FG: textColor, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
}

// SegmentOption describes one item in a uniform 3-row SegmentedBar or NavItem list.
type SegmentOption struct {
	ID    string
	Label string
	Value string
}

// SegmentedBar renders a uniform row of native 3-row FramePad options:
// active option uses soft primary Tint (3 rows via FramePad), inactive options use Plain at Height: 3
// so hover/focus NEVER paints a 1-row 0-vertical-padding slab and every option matches adjacent 3-row buttons.
func SegmentedBar(idPrefix string, opts []SegmentOption, active string, onSelect func(string)) *element.Element {
	nodes := make([]element.Node, 0, len(opts))
	for _, o := range opts {
		opt := o
		mat := style.Plain
		tone := style.ToneAuto
		if opt.Value == active {
			mat = style.Tint
			tone = style.Primary
		}
		id := opt.ID
		if id == "" {
			id = idPrefix + "-" + opt.Value
		}
		nodes = append(nodes, component.Button(component.ButtonProps{
			Props: component.Props{
				ID:         id,
				Label:      opt.Label,
				Material:   mat,
				Tone:       tone,
				Height:     style.Cells(3),
				FlexShrink: style.Off,
				OnClick: func(*event.MouseEvent) {
					if onSelect != nil {
						onSelect(opt.Value)
					}
				},
			},
		}))
	}
	return MarkTall(component.Row(component.Props{
		ID:         idPrefix + "-bar",
		Gap:        1,
		FlexWrap:   style.On,
		AlignItems: style.Center,
		FlexShrink: style.Off,
	}, nodes...))
}

// NavItem renders a uniform full-width sidebar navigation item at constant 3-row FramePad height
// (eliminating the 2-row layout jump between active and inactive items AND preventing 1-row hover fills).
func NavItem(t style.Theme, id, label string, active bool, onClick func()) *element.Element {
	mat := style.Plain
	tone := style.ToneAuto
	fg := t.FGSecondary
	if active {
		mat = style.Tint
		tone = style.Primary
		fg = t.Primary
	}
	return component.Button(component.ButtonProps{
		Props: component.Props{
			ID:             id,
			Label:          label,
			Width:          style.Full,
			Height:         style.Cells(3),
			JustifyContent: style.Start,
			Material:       mat,
			Tone:           tone,
			FG:             fg,
			FlexShrink:     style.Off,
			OnClick: func(*event.MouseEvent) {
				if onClick != nil {
					onClick()
				}
			},
		},
	})
}

// SidebarWorkbench renders a uniform Archetype A Master-Detail view with a left NavItem sidebar on wide
// viewports and an automatic native Select section switcher on narrow (<104 col) viewports so NO section is ever unreachable.
func SidebarWorkbench(
	t style.Theme,
	id string,
	vp style.Size,
	title string,
	items []SegmentOption,
	active string,
	onSelect func(string),
	extraLeft []element.Node,
	right element.Node,
) *element.Element {
	if vp.W < WideFrom {
		choices := make([]component.Choice[string], 0, len(items))
		for _, it := range items {
			choices = append(choices, component.Choice[string]{
				Item:  component.Item{Label: it.Label},
				Value: it.Value,
			})
		}
		compactNodes := []element.Node{
			component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: id + "-compact-sec", Width: style.Full},
						Value: state.Bind(active, onSelect),
					},
					Choices: component.Choices[string]{Options: choices},
				}),
			),
		}
		if len(extraLeft) > 0 {
			compactNodes = append(compactNodes, component.Row(component.Props{
				Width:      style.Full,
				Padding:    style.Edges{Right: 1},
				Gap:        1,
				FlexWrap:   style.On,
				AlignItems: style.Center,
				FlexShrink: style.Off,
			}, extraLeft...))
		}
		compactNodes = append(compactNodes, right)
		return component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
			Gap:       1,
		}, compactNodes...)
	}

	leftNodes := make([]element.Node, 0, len(items)+len(extraLeft)+1)
	if title != "" {
		leftNodes = append(leftNodes, component.Text(title, style.Style{
			FG:         t.FGHighlight,
			Attrs:      style.Bold,
			Padding:    style.Edges{Left: 1, Bottom: 1},
			FlexShrink: style.Off,
		}))
	}
	for _, it := range items {
		opt := it
		btnID := opt.ID
		if btnID == "" {
			btnID = id + "-nav-" + opt.Value
		}
		leftNodes = append(leftNodes, NavItem(t, btnID, opt.Label, active == opt.Value, func() {
			if onSelect != nil {
				onSelect(opt.Value)
			}
		}))
	}
	leftNodes = append(leftNodes, extraLeft...)

	// Matrix Guide transparent rail on page ground, sized tightly to its longest label (ZERO wasted dead space).
	longest := text.Width(title)
	for _, it := range items {
		if w := text.Width(it.Label); w > longest {
			longest = w
		}
	}
	// NavItem pad (4) + breathing room (2) + ScrollView bar (1) + SplitPane clear (1) = longest + 8.
	leftCols := longest + 8
	if leftCols < 19 {
		leftCols = 19
	}
	if leftCols > 26 {
		leftCols = 26
	}
	leftPane := component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Top: 1},
	},
		component.ScrollView(component.ScrollViewProps{Props: FlexFill},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, leftNodes...),
		),
	)
	return WorkbenchCols(id, vp, leftCols, leftPane, right)
}

// GroupCard renders a flagship Matrix Guide transparent rounded section card (FrameRounded on page BG —
// ZERO filled slab, ZERO half-width bleed) with strictly symmetric vertical padding around Divider hairlines.
func GroupCard(t style.Theme, title, subtitle string, headerRight element.Node, rows ...element.Node) *element.Element {
	var valid []element.Node
	for _, r := range rows {
		if r != nil {
			valid = append(valid, r)
		}
	}
	if len(valid) == 0 {
		return nil
	}

	spacer := func() *element.Element {
		return component.Box(component.Props{Width: style.Full, Height: style.Cells(1), FlexShrink: style.Off})
	}

	var body []element.Node
	for i, r := range valid {
		if i > 0 {
			_, prevEmptyBot := lookupRowPad(valid[i-1])
			curEmptyTop, _ := lookupRowPad(r)
			if prevEmptyBot == 0 {
				body = append(body, spacer())
			}
			body = append(body, component.Divider(component.Props{FlexShrink: style.Off}))
			if curEmptyTop == 0 {
				body = append(body, spacer())
			}
		}
		body = append(body, r)
	}

	parts := component.Parts{
		Title:    title,
		Subtitle: cleanDesc(subtitle),
	}
	if headerRight != nil && title != "" {
		var hdrLeft []element.Node
		hdrLeft = append(hdrLeft, component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}))
		if sub := cleanDesc(subtitle); sub != "" {
			hdrLeft = append(hdrLeft, component.Text(sub, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}))
		}
		parts.Header = component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            2,
		},
			component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, hdrLeft...),
			headerRight,
		)
	}

	topPad := style.Cells(1)
	if title == "" && subtitle == "" && headerRight == nil {
		if firstTop, _ := lookupRowPad(valid[0]); firstTop > 0 {
			topPad = 0
		}
	}
	botPad := style.Cells(1)
	if _, lastBot := lookupRowPad(valid[len(valid)-1]); lastBot > 0 {
		botPad = 0
	}

	// Unset Material/Elevation/Tone/BG -> Matrix Card renders crisp transparent FrameRounded region on exact page BG!
	return component.Card(component.CardProps{
		Props: component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Left: 2, Right: 2, Top: topPad, Bottom: botPad},
			FlexShrink: style.Off,
		},
		Parts: parts,
	}, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, body...))
}

// SettingRow renders one sleek 2-column horizontal setting row (Title + inline tags + quiet width-clamped
// description on left, aligned right-hand control on right), stacking automatically below 56 columns.
func SettingRow(t style.Theme, title, meta, desc string, control element.Node, highlighted bool) *element.Element {
	return listRowLayout(t, style.NoColor, title, meta, desc, nil, control, isTallNode(control), 0, highlighted)
}

// ListRow renders one clean borderless item row for use inside GroupCard.
func ListRow(t style.Theme, title, meta, desc string, rightNodes ...element.Node) *element.Element {
	var right element.Node
	tall := false
	for _, rn := range rightNodes {
		if isTallNode(rn) {
			tall = true
		}
	}
	if len(rightNodes) > 0 {
		right = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, rightNodes...)
	}
	return listRowLayout(t, style.NoColor, title, meta, desc, nil, right, tall, 0, false)
}

// DotListRow renders a minimalist list row with the colored status dot BEFORE the title
// ("● Title  meta") and width-clamped description aligned directly beneath the title.
func DotListRow(t style.Theme, dotColor style.Color, title, meta, desc string, rightNodes ...element.Node) *element.Element {
	var right element.Node
	tall := false
	for _, rn := range rightNodes {
		if isTallNode(rn) {
			tall = true
		}
	}
	if len(rightNodes) > 0 {
		right = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, rightNodes...)
	}
	return listRowLayout(t, dotColor, title, meta, desc, nil, right, tall, 0, false)
}

// AlignedListRow renders a 2-column row where optional extra notes stay strictly inside the left column and the
// right column reserves at least rightMinWidth cells so wrapped descriptions align cleanly across sibling rows.
func AlignedListRow(t style.Theme, title, meta, desc string, leftNotes []element.Node, rightMinWidth int, rightNodes ...element.Node) *element.Element {
	return AlignedDotListRow(t, style.NoColor, title, meta, desc, leftNotes, rightMinWidth, rightNodes...)
}

// AlignedDotListRow combines a leading status dot before the title with width-clamped left notes and a
// uniform right-hand control rail.
func AlignedDotListRow(t style.Theme, dotColor style.Color, title, meta, desc string, leftNotes []element.Node, rightMinWidth int, rightNodes ...element.Node) *element.Element {
	var right element.Node
	tall := false
	for _, rn := range rightNodes {
		if isTallNode(rn) {
			tall = true
		}
	}
	if len(rightNodes) > 0 {
		right = component.Row(component.Props{
			Gap:            1,
			AlignItems:     style.Center,
			JustifyContent: style.End,
			MinWidth:       style.Cells(rightMinWidth),
			FlexShrink:     style.Off,
		}, rightNodes...)
	} else if rightMinWidth > 0 {
		right = component.Box(component.Props{MinWidth: style.Cells(rightMinWidth), FlexShrink: style.Off})
	}
	return listRowLayout(t, dotColor, title, meta, desc, leftNotes, right, tall, rightMinWidth, false)
}

const descMaxWidth = 64

func listRowLayout(t style.Theme, dotColor style.Color, title, meta, desc string, leftNotes []element.Node, control element.Node, tallControl bool, rightMinWidth int, highlighted bool) *element.Element {
	desc = cleanDesc(desc)
	titleColor := t.FG
	if highlighted {
		titleColor = t.Primary
	}
	var titleSpans []text.Span
	if dotColor != style.NoColor {
		titleSpans = append(titleSpans, text.Span{Text: "● ", Ink: style.Ink{FG: dotColor}})
	}
	titleSpans = append(titleSpans, text.Span{Text: title, Ink: style.Ink{FG: titleColor, Attrs: style.Bold}})
	if meta != "" {
		titleSpans = append(titleSpans,
			text.Span{Text: "  "},
			text.Span{Text: meta, Ink: style.Ink{FG: t.FGSecondary}},
		)
	}
	leftNodes := []element.Node{
		component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord}, titleSpans...),
	}
	descPad := style.Edges{}
	descWrapW := descMaxWidth
	if dotColor != style.NoColor {
		descPad.Left = style.Cells(2)
		descWrapW = descMaxWidth - 2
	}
	if desc != "" {
		leftNodes = append(leftNodes, component.Text(desc, style.Style{
			FG:       t.FGSecondary,
			MaxWidth: style.Cells(descMaxWidth),
			Padding:  descPad,
			TextWrap: style.WrapWord,
		}))
	}
	nonNilNotes := 0
	for _, n := range leftNotes {
		if n != nil {
			nonNilNotes++
			leftNodes = append(leftNodes, component.Box(component.Props{
				MaxWidth: style.Cells(descMaxWidth),
				Padding:  descPad,
			}, n))
		}
	}

	rowProps := component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            2,
		FlexShrink:     style.Off,
		When: style.When{
			style.MaxWidth(56): {FlexDirection: style.Column, AlignItems: style.Stretch, Gap: 1},
		},
	}
	if nonNilNotes > 0 {
		rowProps.AlignItems = style.Start
	}

	var rightNode element.Node
	if control != nil {
		rp := component.Props{FlexShrink: style.Off}
		if rightMinWidth > 0 {
			rp.MinWidth = style.Cells(rightMinWidth)
			rp.JustifyContent = style.End
		}
		rightNode = component.Box(rp, control)
	}
	el := component.Row(rowProps,
		component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, leftNodes...),
		rightNode,
	)

	// Record built-in blank rows inside 3-row FramePad button rows so GroupCard maintains exact 33-34px symmetry.
	if tallControl && nonNilNotes == 0 {
		textLines := 1 + countWrappedLines(desc, descWrapW)
		switch textLines {
		case 1:
			markRowPad(el, 1, 1) // Center places 1-line text at row 1 of 3 -> 1 blank above, 1 blank below.
		case 2:
			markRowPad(el, 0, 1) // Center places 2-line text at rows 0..1 of 3 -> 0 above, 1 blank below.
		}
	}
	return el
}

// SectionHead renders a clean bold heading with its optional quiet subtitle stacked directly beneath it
// (never stretched inline into trailing actions) and right-aligned action buttons.
func SectionHead(t style.Theme, title, meta string, actions ...element.Node) *element.Element {
	left := []element.Node{
		component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}),
	}
	if sub := cleanDesc(meta); sub != "" {
		left = append(left, component.Text(sub, style.Style{FG: t.FGSecondary, MaxWidth: style.Cells(68), TextWrap: style.WrapWord, FlexShrink: style.Off}))
	}
	var right element.Node
	if len(actions) > 0 {
		right = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, actions...)
	}
	return component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            2,
		FlexShrink:     style.Off,
	},
		component.Col(component.Props{Gap: 0, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, left...),
		right,
	)
}

// HeaderProps configures the top chrome bar following Matrix cmd/guide's exact roomy/compact pattern.
type HeaderProps struct {
	ViewTitle       string // empty when in chat
	SessionTitle    string // empty on welcome
	ServerName      string // e.g. "local" or remote host
	ProfileName     string // e.g. "default"
	Paused          bool
	VoiceEnabled    bool
	VoiceActive     bool
	VoiceWakeArmed  bool
	VoiceWakePhrase string
	UpdateVersion   string
	HasUnread       bool
	NotifTooltip    string // optional tooltip override for bell (e.g. "Notifications (2 actions required)")
	OnBackChat      func()
	OnToggleSess    func()
	OnToggleVoice   func()
	OnServerClick   func()
	OnProfileClick  func()
	OnSearch        func()
	OnNotifications func()
	OnShortcuts     func()
}

// HeaderBar renders the single razor-minimal top bar with exact 1-space breadcrumbs and guide-style Search/Theme/?.
func HeaderBar(t style.Theme, vp style.Size, p HeaderProps) *element.Element {
	roomy := vp.H >= RoomyFrom && vp.W >= WideFrom
	red := theme.Crimson(t)

	height := 1
	var iconH style.Dimension
	if roomy {
		height = 3
		iconH = style.Cells(3)
	}

	quiet := style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}
	faint := style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}

	brand := component.Box(component.Props{
		ID:         "hdr-back-chat",
		Label:      "icebath",
		Role:       "button",
		Focusable:  false,
		FlexShrink: style.Off,
		MouseShape: style.MouseShapePointer,
		OnClick: func(*event.MouseEvent) {
			if p.OnBackChat != nil {
				p.OnBackChat()
			}
		},
	}, component.RichText(component.Props{TextWrap: style.WrapNone, FlexShrink: style.Off},
		text.Span{Text: "ice", Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
		text.Span{Text: "┃", Ink: style.Ink{FG: red, Attrs: style.Bold}},
		text.Span{Text: "bath", Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
	))

	// Clean top-level header:
	// - In Chat: "☰  ice┃bath / New chat" or "☰  ice┃bath / refactor-device-bridge" (toggle at far left, NEVER inside "/"!)
	// - In Domain Views: "ice┃bath / Settings" (clicking "ice┃bath" returns home to Chat).
	var leftItems []element.Node
	if p.ViewTitle == "" {
		leftItems = append(leftItems, PlainBtn("hdr-sessions", "☰", t.FGSecondary, true, p.OnToggleSess))
	}
	leftItems = append(leftItems, brand, component.Text("/", faint))
	if p.ViewTitle != "" {
		leftItems = append(leftItems,
			component.Text(p.ViewTitle, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
		)
	} else if p.SessionTitle != "" {
		leftItems = append(leftItems,
			component.Text(p.SessionTitle, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
		)
	} else {
		leftItems = append(leftItems, component.Text("New chat", quiet))
	}

	var rightItems []element.Node
	if p.Paused {
		rightItems = append(rightItems, component.Text("❚❚ PAUSED", style.Style{FG: red, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}))
	}
	if p.UpdateVersion != "" && roomy {
		rightItems = append(rightItems, component.Text("↑ "+p.UpdateVersion, style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off}))
	}

	// Independent clickable backend ("local" or host) and "@<profile>" links with hover underline & highlight.
	if roomy {
		srv := p.ServerName
		if srv == "" {
			srv = "local"
		}
		prof := p.ProfileName
		if prof == "" {
			prof = "default"
		}
		hdrLink := func(id, label, tooltip string, fn func()) *element.Element {
			return component.RichText(component.Props{
				ID:         id,
				Label:      label,
				Tooltip:    tooltip,
				Role:       "button",
				Focusable:  false,
				TextWrap:   style.WrapNone,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
					style.Pressed: {Ink: style.Ink{FG: t.Primary, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) {
					if fn != nil {
						fn()
					}
				},
			}, text.Span{Text: label})
		}
		rightItems = append(rightItems, component.Row(component.Props{
			Gap:        0,
			AlignItems: style.Center,
			FlexShrink: style.Off,
		},
			hdrLink("hdr-server", srv, "Switch server or backend", p.OnServerClick),
			component.Text(" / ", faint),
			hdrLink("hdr-profile", "@"+prof, "Switch profile", p.OnProfileClick),
		))
	}

	iconBtn := func(id string, icon component.Icon, tooltip string, fn func()) *element.Element {
		if !roomy {
			// Compact 1-row header: pure zero-pad icon trigger so spacing is completely uniform and never paints 1-row slabs.
			return PlainBtn(id, icon.Glyph(), t.FGSecondary, true, fn)
		}
		return component.Button(component.ButtonProps{
			Props: component.Props{
				ID:         id,
				Tooltip:    tooltip,
				Material:   style.Plain,
				Height:     iconH,
				TabIndex:   -1,
				FlexShrink: style.Off,
				OnClick: func(*event.MouseEvent) {
					if fn != nil {
						fn()
					}
				},
			},
			Icon: icon,
		})
	}

	// Guide-style Search trigger (3-row Panel Elevation:-1 when roomy; muted Search + even quieter Ctrl+K closer together)
	if roomy {
		searchFG := style.Mix(t.FGSecondary, t.FGDisabled, 0.55)
		kbdFG := style.Mix(t.FGDisabled, t.BGInset, 0.16)
		rightItems = append(rightItems, component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "hdr-search",
				Label:          "Search",
				Material:       style.Panel,
				Elevation:      -1,
				JustifyContent: style.Start,
				FG:             searchFG,
				Width:          style.Cells(20),
				Focusable:      false,
				TabIndex:       -1,
				FlexShrink:     style.Off,
				OnClick: func(*event.MouseEvent) {
					if p.OnSearch != nil {
						p.OnSearch()
					}
				},
			},
			Icon: component.IconSearch,
		},
			component.Spacer(),
			component.Text("Ctrl+K", style.Style{
				FG: kbdFG, TextWrap: style.WrapNone, FlexShrink: style.Off,
			}),
		))
	} else {
		rightItems = append(rightItems, iconBtn("hdr-search", component.IconSearch, "Search", p.OnSearch))
	}

	// Monochrome utility icons: optional Voice mic (ONLY when voice is enabled/active; NEVER red!),
	// Notification bell (\uf49a oct-bell), and Help (\uf420 oct-question) with matched stroke weight.
	const (
		micIdleGlyph   = "\uec12" // cod-mic outlined
		micActiveGlyph = "\uec1c" // cod-mic_filled
		bellGlyph      = "\uf49a"
		helpGlyph      = "\uf420"
	)
	notifTip := p.NotifTooltip
	if notifTip == "" {
		notifTip = "Notifications"
	}
	showVoice := p.VoiceEnabled || p.VoiceActive
	var voiceBtn, notifBtn, helpBtn *element.Element
	if showVoice {
		micGlyph := micIdleGlyph
		micFG := t.FGSecondary
		voiceTip := "Voice (click to talk)"
		if p.VoiceActive {
			micGlyph = micActiveGlyph
			micFG = t.Primary // glacial accent when active; NEVER red!
			voiceTip = "Voice active (click to stop)"
		} else if p.VoiceWakeArmed {
			if phrase := strings.TrimSpace(p.VoiceWakePhrase); phrase != "" {
				voiceTip = `Voice · say "` + phrase + `" or click to talk`
			} else {
				voiceTip = "Voice · wake word active (click to talk)"
			}
		}
		if !roomy {
			voiceBtn = PlainBtn("hdr-voice", micGlyph, micFG, true, p.OnToggleVoice)
		} else {
			voiceBtn = component.Col(component.Props{
				ID:             "hdr-voice",
				Label:          "Voice",
				Tooltip:        voiceTip,
				Shortcut:       "Ctrl+V",
				Role:           "button",
				TabIndex:       -1,
				Width:          style.Cells(3),
				Height:         style.Cells(3),
				AlignItems:     style.Center,
				JustifyContent: style.Center,
				Gap:            0,
				FlexShrink:     style.Off,
				MouseShape:     style.MouseShapePointer,
				FG:             micFG,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				},
				OnClick: func(*event.MouseEvent) {
					if p.OnToggleVoice != nil {
						p.OnToggleVoice()
					}
				},
			},
				component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
				component.Text(micGlyph, style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
				component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			)
		}
	}
	if !roomy {
		lbl := bellGlyph
		if p.HasUnread {
			lbl = "·" + bellGlyph
		}
		notifBtn = PlainBtn("hdr-notifications", lbl, t.FGSecondary, true, p.OnNotifications)
		helpBtn = PlainBtn("hdr-help", helpGlyph, t.FGSecondary, true, p.OnShortcuts)
	} else {
		// U+2808 (top-right braille dot) sits at +7.5px in a 10px cell (matching \uf49a's exact visual center)
		// and +2.5px from the top of row 2 (snugly beneath the bell clapper).
		dotTxt := " "
		if p.HasUnread {
			dotTxt = "⠈"
		}
		notifBtn = component.Col(component.Props{
			ID:             "hdr-notifications",
			Label:          "Notifications",
			Tooltip:        notifTip,
			Role:           "button",
			TabIndex:       -1,
			Width:          style.Cells(3),
			Height:         style.Cells(3),
			AlignItems:     style.Center,
			JustifyContent: style.Center,
			Gap:            0,
			FlexShrink:     style.Off,
			MouseShape:     style.MouseShapePointer,
			FG:             t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				if p.OnNotifications != nil {
					p.OnNotifications()
				}
			},
		},
			component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			component.Text(bellGlyph, style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			component.Text(dotTxt, style.Style{FG: t.FG, Height: style.Cells(1), TextWrap: style.WrapNone}),
		)
		helpBtn = component.Col(component.Props{
			ID:             "hdr-help",
			Label:          "Keyboard shortcuts",
			Tooltip:        "Keyboard shortcuts",
			Shortcut:       "?",
			Role:           "button",
			TabIndex:       -1,
			Width:          style.Cells(3),
			Height:         style.Cells(3),
			AlignItems:     style.Center,
			JustifyContent: style.Center,
			Gap:            0,
			FlexShrink:     style.Off,
			MouseShape:     style.MouseShapePointer,
			FG:             t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				if p.OnShortcuts != nil {
					p.OnShortcuts()
				}
			},
		},
			component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			component.Text(helpGlyph, style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
		)
	}

	iconsGap := style.Cells(1)
	if !roomy {
		iconsGap = style.Cells(2)
	}
	var iconNodes []element.Node
	if voiceBtn != nil {
		iconNodes = append(iconNodes, voiceBtn)
	}
	iconNodes = append(iconNodes, notifBtn, helpBtn)
	icons := component.Row(component.Props{Gap: iconsGap, AlignItems: style.Center, FlexShrink: style.Off}, iconNodes...)
	rightItems = append(rightItems, icons)

	// Top-edge hairline (▔ at y=0..2 of row 3) keeps header top (10px) and bottom (10px) padding strictly symmetric.
	hairColor := style.Mix(t.Border, t.BG, 0.25)
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Row(component.Props{
			Width:      style.Full,
			Height:     style.Cells(height),
			AlignItems: style.Center,
			Gap:        2,
		},
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, leftItems...),
			component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, rightItems...),
		),
		component.Divider(component.Props{
			Width:  style.Full,
			Border: style.Border{Frame: style.Frame("▔▔▔  ▁▁▁"), Sides: style.Top, Color: hairColor},
		}),
	)
}

// WorkbenchCols renders Archetype A (Master-Detail SplitPane) with a snug content-fitted sidebar width in cells
// matching Matrix cmd/guide's sidebar sizing so wide viewports never leave dead empty voids in the left rail.
func WorkbenchCols(id string, vp style.Size, leftCols int, left, right element.Node) *element.Element {
	if vp.W < WideFrom {
		return component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
		}, right)
	}
	avail := vp.W - 4 // outer Left:2 + Right:1 + 1-cell SplitPane divider
	if avail < 1 {
		avail = 1
	}
	ratio := float64(leftCols) / float64(avail)
	if ratio < 0.12 {
		ratio = 0.12
	}
	if ratio > 0.35 {
		ratio = 0.35
	}
	minFirst := leftCols - 2
	if minFirst > 16 {
		minFirst = 16
	}
	if minFirst < 14 {
		minFirst = 14
	}
	return component.SplitPane(component.SplitPaneProps{
		Props: component.Props{
			ID:        id,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
		},
		Ratio:     state.Default(ratio),
		MinFirst:  minFirst,
		MinSecond: 54,
	},
		left,
		component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Left: 1, Top: 1},
		}, right),
	)
}

// Workbench renders Archetype A (Master-Detail SplitPane) following Matrix cmd/guide's borderless split pattern.
func Workbench(id string, vp style.Size, ratio float64, left, right element.Node) *element.Element {
	cols := int(float64(max(vp.W-4, 1)) * ratio)
	if cols < 18 {
		cols = 18
	}
	return WorkbenchCols(id, vp, cols, left, right)
}

// ScrollBody wraps scrollable content with symmetric right-edge alignment (ScrollView already reserves 1 cell for its scrollbar).
func ScrollBody(followEnd bool, children ...element.Node) *element.Element {
	return component.ScrollView(component.ScrollViewProps{
		Props:     FlexFill,
		FollowEnd: followEnd,
	},
		component.Col(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Bottom: 1},
			Gap:        1,
			FlexShrink: style.Off,
		}, children...),
	)
}

// LoadingRow renders a uniform native Matrix Spinner paired with a plain-English loading label.
func LoadingRow(t style.Theme, label string) *element.Element {
	return component.Row(component.Props{
		Gap:        1,
		AlignItems: style.Center,
		Padding:    style.Edges{Top: 1, Bottom: 1},
		FlexShrink: style.Off,
	},
		component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}),
		component.Text(label, style.Style{FG: t.FGSecondary}),
	)
}

// EmptyState renders a calm flush-left notice aligned cleanly with section headings above it.
// Title and hint sit tightly together (Gap: 0), clamped to readable line width.
func EmptyState(t style.Theme, title, hint string, action element.Node) *element.Element {
	textNodes := []element.Node{
		component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
	}
	if h := cleanDesc(hint); h != "" {
		textNodes = append(textNodes, component.Text(h, style.Style{FG: t.FGSecondary, MaxWidth: style.Cells(64), TextWrap: style.WrapWord}))
	}
	nodes := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, textNodes...),
	}
	if action != nil {
		nodes = append(nodes, action)
	}
	return component.Col(component.Props{
		Width:          style.Full,
		FlexShrink:     style.Off,
		JustifyContent: style.Start,
		AlignItems:     style.Start,
		Padding:        style.Edges{Top: 1, Bottom: 1},
		Gap:            1,
	}, nodes...)
}

// CodeEditorBG returns a recessed charcoal background for code editors and git diffs inside dark modals/cards
// (darker than the modal/card itself, and clean recessed paper in light mode).
func CodeEditorBG(t style.Theme) style.Color {
	if t.Scheme == style.Light {
		return style.RGB(0xE6, 0xEC, 0xF2)
	}
	return style.RGB(0x11, 0x15, 0x1C)
}

// Hairline renders a subtle surface-blended horizontal divider for flat layouts inside Elevation-1 modals and drawers.
func Hairline(t style.Theme, elev style.Elevation) *element.Element {
	bg, _, _ := t.Paint(style.Surface{Material: style.Panel, Elevation: elev}, 0)
	return component.Divider(component.Props{
		Width:      style.Full,
		Border:     style.Border{Color: style.Mix(t.Border, bg, 0.30)},
		FlexShrink: style.Off,
	})
}

// ModalDialogProps configures the unified calm tonal Elevation-1 modal dialog used across icebath.
// Eliminates washed-out Elevation-4 overlays, borders on filled surfaces, and accidental red focus boxes on ×.
type ModalDialogProps struct {
	ID         string
	Key        string
	Title      string
	Subtitle   string
	MinWidth   int // default 36
	MaxWidth   int // default 64
	Width      style.Dimension
	Height     style.Dimension
	Side       style.Side
	Open       state.Prop[bool]
	OnClose    func()
	FooterLeft element.Node
	Actions    []element.Node
}

// ModalDialog renders a borderless Elevation-1 tonal modal with a pinned header, non-focusable × close glyph,
// top-edge hairline, native scrollable body, and optional right-aligned footer actions.
func ModalDialog(t style.Theme, p ModalDialogProps, children ...element.Node) *element.Element {
	surf := style.Surface{Material: style.Panel, Elevation: 1}
	panelBG, _, _ := t.Paint(surf, 0)
	edgeHair := style.Mix(t.Border, panelBG, 0.45)

	minW := p.MinWidth
	if minW <= 0 {
		minW = 36
	}
	maxW := p.MaxWidth
	if maxW <= 0 {
		maxW = 64
	}
	width := p.Width
	if width == 0 {
		width = style.Clamp(style.Cells(minW), style.Full-6, style.Cells(maxW))
	}

	openProp := p.Open
	if openProp == nil {
		openProp = state.Bind(true, func(open bool) {
			if !open && p.OnClose != nil {
				p.OnClose()
			}
		})
	}

	closeID := "modal-close"
	if p.ID != "" {
		closeID = p.ID + "-close"
	}

	var titleCol []element.Node
	if p.Title != "" {
		titleCol = append(titleCol, component.Text(p.Title, style.Style{
			FG:       t.FGHighlight,
			Attrs:    style.Bold,
			TextWrap: style.WrapTruncate,
		}))
	}
	if p.Subtitle != "" {
		titleCol = append(titleCol, component.Text(p.Subtitle, style.Style{
			FG:       t.FGSecondary,
			TextWrap: style.WrapWord,
		}))
	}

	header := component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Start,
			Gap:            2,
			FlexShrink:     style.Off,
		},
			component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, titleCol...),
			component.Box(component.Props{
				ID:         closeID,
				Label:      "Close",
				Tooltip:    "Close",
				Role:       "button",
				TabIndex:   -1,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
					style.Pressed: {Ink: style.Ink{FG: t.Danger}},
				},
				OnClick: func(*event.MouseEvent) {
					if p.OnClose != nil {
						p.OnClose()
					}
				},
			}, component.Text("×", style.Style{TextWrap: style.WrapNone})),
		),
		component.Divider(component.Props{
			Width:      style.Full,
			Border:     style.Border{Color: edgeHair},
			FlexShrink: style.Off,
		}),
	)

	parts := component.Parts{
		Header: header,
		Footer: p.FooterLeft,
	}
	if len(p.Actions) > 0 {
		parts.Actions = component.Row(component.Props{
			Gap:        1,
			AlignItems: style.Center,
			FlexShrink: style.Off,
		}, p.Actions...)
	}

	key := p.Key
	if key == "" {
		key = p.ID
	}

	return component.Dialog(component.DialogProps{
		Props: component.Props{
			Key:       key,
			ID:        p.ID,
			Label:     p.Title,
			Material:  surf.Material,
			Elevation: surf.Elevation,
			BG:        panelBG,
			When: style.When{
				style.Focused:      {BG: panelBG},
				style.FocusVisible: {BG: panelBG},
			},
			Border: style.Border{Frame: style.FrameNone},
			Width:  width,
			Height: p.Height,
		},
		Open:    openProp,
		Side:    p.Side,
		NoClose: true,
		Parts:   parts,
	}, children...)
}

// ConfirmDialogProps configures a single-title confirmation modal built on ModalDialog.
type ConfirmDialogProps struct {
	ID           string
	Title        string
	Message      string
	Detail       string
	ConfirmLabel string
	CancelLabel  string
	ConfirmTone  style.Tone
	OnConfirm    func()
	OnCancel     func()
}

// ConfirmDialog renders a clean confirmation dialog with one heading, wrapped message, and [ Cancel ] [ Confirm ] actions.
func ConfirmDialog(t style.Theme, p ConfirmDialogProps) *element.Element {
	confirmLbl := p.ConfirmLabel
	if confirmLbl == "" {
		confirmLbl = "Confirm"
	}
	cancelLbl := p.CancelLabel
	if cancelLbl == "" {
		cancelLbl = "Cancel"
	}
	tone := p.ConfirmTone
	if tone == style.ToneAuto {
		tone = style.Danger
	}
	id := p.ID
	if id == "" {
		id = "confirm-dialog"
	}
	var body []element.Node
	if p.Message != "" {
		body = append(body, component.Text(p.Message, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}
	if p.Detail != "" {
		body = append(body, component.Text(p.Detail, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	return ModalDialog(t, ModalDialogProps{
		ID:       id,
		Title:    p.Title,
		MaxWidth: 56,
		OnClose:  p.OnCancel,
		Actions: []element.Node{
			SecondaryBtn(id+"-cancel", cancelLbl, style.ToneAuto, p.OnCancel),
			PrimaryBtn(id+"-confirm", confirmLbl, tone, p.OnConfirm),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}

// FormatBytes formats a byte count into a concise human-readable unit string (B, KB, MB, GB, TB).
func FormatBytes(b int64) string {
	if b < 0 {
		return "-" + FormatBytes(-b)
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 3; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), suffixes[exp])
}

// FormatRate formats a per-second transfer or processing rate into a concise label.
func FormatRate(rate float64, unit string) string {
	if rate <= 0 {
		return ""
	}
	if strings.EqualFold(unit, "bytes") {
		return FormatBytes(int64(rate)) + "/s"
	}
	if unit == "" {
		return fmt.Sprintf("%.1f/s", rate)
	}
	return fmt.Sprintf("%.1f %s/s", rate, unit)
}

// FormatDurationShort formats a duration cleanly (e.g. "45s", "3m 12s", "1h 20m").
func FormatDurationShort(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	sec := int64(d.Round(time.Second).Seconds())
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := sec / 60
	remSec := sec % 60
	if mins < 60 {
		if remSec == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, remSec)
	}
	hrs := mins / 60
	remMin := mins % 60
	if remMin == 0 {
		return fmt.Sprintf("%dh", hrs)
	}
	return fmt.Sprintf("%dh %dm", hrs, remMin)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
