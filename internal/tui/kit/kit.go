package kit

import (
	"cmp"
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

// TintBar renders a standalone semantic 3-row (FramePad) tinted bar with balanced alignment and responsive wrap.
func TintBar(t style.Theme, tone style.Tone, padX int, children ...element.Node) *element.Element {
	surf := style.Surface{Material: style.Tint, Tone: tone}
	nonNil := 0
	for _, ch := range children {
		if ch != nil {
			nonNil++
		}
	}
	justify := style.SpaceBetween
	when := theme.Still(t, surf)
	if nonNil == 1 {
		justify = style.Center
	} else if nonNil > 1 {
		merged := style.When{
			style.MaxWidth(76): {FlexDirection: style.Column, AlignItems: style.Stretch, Gap: 1},
		}
		for k, v := range when {
			merged[k] = v
		}
		when = merged
	}
	return component.Row(component.Props{
		Width:          style.Full,
		Material:       surf.Material,
		Tone:           surf.Tone,
		Border:         style.Border{Frame: style.FramePad},
		Padding:        style.XY(padX, 0),
		Gap:            2,
		AlignItems:     style.Center,
		JustifyContent: justify,
		When:           when,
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

// ActionMenuItem describes one selectable entry inside an ActionMenu popover.
type ActionMenuItem struct {
	ID            string
	Label         string
	Tooltip       string
	DividerBefore bool
	Danger        bool
	Disabled      bool
	Run           func()
}

// ActionMenuProps configures a borderless Elevation-2 popover action menu with
// symmetric divider spacing and keyboard/mouse navigation.
type ActionMenuProps struct {
	ID          string
	Label       string
	Items       []ActionMenuItem
	SelectFirst bool   // start with item 0 active (used by SplitButton dropdowns)
	OnClose     func() // optional callback invoked before item.Run when an item is chosen
}

// ActionMenu renders a focusable vertical action menu where every item and standalone
// divider is separated by an exact 1-row gap and 1-row top/bottom menu padding.
func ActionMenu(p ActionMenuProps) *element.Element {
	return actionMenuComp(p)
}

var actionMenuComp = component.New(func(c *state.Ctx, p ActionMenuProps) element.Node {
	t := state.Use(c, app.Theme)
	firstEnabled := func() int {
		for i, it := range p.Items {
			if !it.Disabled {
				return i
			}
		}
		return -1
	}
	stepEnabled := func(from, dir int) int {
		for i := from + dir; i >= 0 && i < len(p.Items); i += dir {
			if !p.Items[i].Disabled {
				return i
			}
		}
		return -1
	}
	initIdx := -1
	if p.SelectFirst {
		initIdx = firstEnabled()
	}
	activeIdx, setActiveIdx := state.UseState(c, initIdx)
	keyNav, setKeyNav := state.UseState(c, false)
	rowRefs := state.UseMemo(c, func() map[int]*state.RefObject[*element.Host] {
		return make(map[int]*state.RefObject[*element.Host])
	}, state.OnMount)

	if len(p.Items) == 0 {
		activeIdx = -1
	} else if activeIdx >= len(p.Items) {
		activeIdx = len(p.Items) - 1
	} else if activeIdx < -1 {
		activeIdx = -1
	}
	if activeIdx >= 0 && p.Items[activeIdx].Disabled {
		activeIdx = firstEnabled()
	}

	state.UseLayoutEffect(c, func() state.Cleanup {
		if keyNav && activeIdx >= 0 {
			if ref := rowRefs[activeIdx]; ref != nil && ref.Current != nil {
				ref.Current.ScrollIntoView(style.AlignAuto)
			}
		}
		return nil
	}, state.On(activeIdx, keyNav))

	activate := func(it ActionMenuItem) {
		if it.Disabled {
			return
		}
		if p.OnClose != nil {
			p.OnClose()
		}
		if it.Run != nil {
			it.Run()
		}
	}

	popSurf := style.Surface{Material: style.Panel, Elevation: 2}
	popBG, _, _ := t.Paint(popSurf, 0)
	popHair := style.Mix(t.Border, popBG, 0.35)
	hoverBG := style.Mix(popBG, t.FG, 0.08)

	nodes := make([]element.Node, 0, len(p.Items)*2)
	for i, item := range p.Items {
		it := item
		idx := i
		itemKey := it.ID
		if itemKey == "" {
			itemKey = itoa(idx)
		}
		if it.DividerBefore && idx > 0 {
			nodes = append(nodes, component.Box(component.Props{
				Key:        "div-" + itemKey,
				Width:      style.Full,
				Padding:    style.XY(2, 0),
				FlexShrink: style.Off,
			}, component.Divider(component.Props{
				Width:      style.Full,
				Border:     style.Border{Color: popHair},
				FlexShrink: style.Off,
			})))
		}
		if rowRefs[idx] == nil {
			rowRefs[idx] = new(state.RefObject[*element.Host])
		}
		fg := t.FG
		hoverFG := t.FGHighlight
		selFG := t.FGHighlight
		if it.Disabled {
			fg = t.FGDisabled
		} else if it.Danger {
			fg = t.Danger
			hoverFG = t.Danger
			selFG = t.Danger
		}
		rowID := ""
		if p.ID != "" && it.ID != "" {
			rowID = p.ID + "-item-" + it.ID
		}
		rowProps := component.Props{
			Key:        itemKey,
			Ref:        rowRefs[idx],
			ID:         rowID,
			Label:      it.Label,
			Tooltip:    it.Tooltip,
			Role:       "option",
			Disabled:   it.Disabled,
			State:      style.Selected.If(!it.Disabled && keyNav && idx == activeIdx) | style.Disabled.If(it.Disabled),
			Width:      style.Full,
			Height:     style.Cells(1),
			Padding:    style.XY(2, 0),
			AlignItems: style.Center,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         fg,
		}
		if it.Disabled {
			rowProps.MouseShape = style.MouseShapeNotAllowed
		} else {
			rowProps.When = style.When{
				style.Hovered:                  {Ink: style.Ink{BG: hoverBG, FG: hoverFG}},
				style.Selected:                 {Ink: style.Ink{BG: t.Selection, FG: selFG}},
				style.Selected | style.Hovered: {Ink: style.Ink{BG: t.Selection, FG: selFG}},
			}
			rowProps.OnClick = func(*event.MouseEvent) {
				activate(it)
			}
		}
		nodes = append(nodes, component.Row(rowProps, component.Text(it.Label, style.Style{TextWrap: style.WrapTruncate})))
	}

	menuGap := style.Cells(1)
	if len(p.Items) > 8 {
		menuGap = style.Zero
	}
	return component.Col(component.Props{
		ID:         p.ID,
		Label:      p.Label,
		Role:       "menu",
		Focusable:  true,
		AutoFocus:  true,
		Width:      style.Full,
		Padding:    style.XY(0, 1),
		Gap:        menuGap,
		FlexShrink: style.Off,
		BG:         popBG,
		When: style.When{
			style.Focused:      {BG: popBG},
			style.FocusVisible: {BG: popBG},
		},
		OnKeyDown: func(ev *event.KeyEvent) {
			if len(p.Items) == 0 || ev.Mod != 0 {
				return
			}
			switch {
			case ev.Key == event.KeyDown:
				if next := stepEnabled(activeIdx, 1); next >= 0 {
					setActiveIdx(next)
					setKeyNav(true)
				}
			case ev.Key == event.KeyUp:
				start := activeIdx
				if start < 0 {
					start = len(p.Items)
				}
				if next := stepEnabled(start, -1); next >= 0 {
					setActiveIdx(next)
					setKeyNav(true)
				}
			case ev.Key == event.KeyHome:
				if next := firstEnabled(); next >= 0 {
					setActiveIdx(next)
					setKeyNav(true)
				}
			case ev.Key == event.KeyEnd:
				if next := stepEnabled(len(p.Items), -1); next >= 0 {
					setActiveIdx(next)
					setKeyNav(true)
				}
			case ev.Key == event.KeyEnter || ev.Key == event.KeySpace || ev.Rune == ' ':
				pick := activeIdx
				if pick < 0 {
					pick = firstEnabled()
				}
				if pick >= 0 {
					activate(p.Items[pick])
				}
			default:
				return
			}
			ev.PreventDefault()
			ev.StopPropagation()
		},
	}, nodes...)
})

// SplitOption describes one dropdown entry inside a multipart SplitButton's Popover menu.
type SplitOption struct {
	ID            string
	Label         string
	Run           func()
	DividerBefore bool
	Danger        bool
}

// SplitButtonProps configures a native 3-row Matrix multipart split button:
// left half executes the default action (or opens the menu when OnDefault is nil);
// right chevron opens a Popover list of alternative actions.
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
				} else if len(p.Options) > 0 {
					setOpen(!open)
				}
			},
		},
	})
	if len(p.Options) == 0 {
		return mainBtn
	}

	menuItems := make([]ActionMenuItem, 0, len(p.Options))
	for _, o := range p.Options {
		opt := o
		menuItems = append(menuItems, ActionMenuItem{
			ID:            opt.ID,
			Label:         opt.Label,
			DividerBefore: opt.DividerBefore,
			Danger:        opt.Danger,
			Run:           opt.Run,
		})
	}
	menu := ActionMenu(ActionMenuProps{
		ID:          p.ID + "-list",
		Label:       p.Label + " options",
		Items:       menuItems,
		SelectFirst: true,
		OnClose:     func() { setOpen(false) },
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
				Elevation: 2,
				Border:    style.Border{Frame: style.FrameNone},
				Padding:   style.All(0),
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

// SegmentOption describes one item in a uniform SegmentedBar or SidebarWorkbench nav list.
type SegmentOption struct {
	ID    string
	Label string
	Value string
	Group string // Optional section heading above this item in SidebarWorkbench.
	Badge string // Optional short trailing count or status badge in SidebarWorkbench.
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
	return navItemStyled(t, id, label, "", active, false, onClick)
}

func navItemStyled(t style.Theme, id, label, badge string, active, compact bool, onClick func()) *element.Element {
	if compact {
		fg := t.FGSecondary
		var bg style.Color
		var attrs style.Attr
		if active {
			fg = t.Primary
			bg = t.Selection
			attrs = style.Bold
		}
		hoverBG := style.Mix(t.BG, t.Primary, 0.12)
		rowWhen := style.When{
			style.Hovered:      {Ink: style.Ink{FG: t.FGHighlight, BG: hoverBG}},
			style.FocusVisible: {Ink: style.Ink{FG: t.FGHighlight, BG: t.Selection}},
		}
		if active {
			rowWhen = style.When{
				style.Hovered:      {Ink: style.Ink{FG: t.Primary, BG: t.Selection}},
				style.FocusVisible: {Ink: style.Ink{FG: t.FGHighlight, BG: t.Selection}},
			}
		}
		var badgeEl element.Node
		if badge != "" {
			badgeEl = component.Text(badge, style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off})
		}
		return component.Row(component.Props{
			ID:             id,
			Label:          label,
			Role:           "tab",
			Focusable:      true,
			Width:          style.Full,
			Height:         style.Cells(1),
			Padding:        style.XY(1, 0),
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            1,
			BG:             bg,
			FG:             fg,
			MouseShape:     style.MouseShapePointer,
			FlexShrink:     style.Off,
			When:           rowWhen,
			OnClick: func(*event.MouseEvent) {
				if onClick != nil {
					onClick()
				}
			},
		},
			component.Text(label, style.Style{Attrs: attrs, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
			badgeEl,
		)
	}
	mat := style.Plain
	tone := style.ToneAuto
	fg := t.FGSecondary
	if active {
		mat = style.Tint
		tone = style.Primary
		fg = t.Primary
	}
	disp := label
	if badge != "" {
		disp = label + " (" + badge + ")"
	}
	return component.Button(component.ButtonProps{
		Props: component.Props{
			ID:             id,
			Label:          disp,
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

	var compactTop, leftPane element.Node
	if vp.W < WideFrom {
		choices := make([]component.Choice[string], 0, len(items))
		for _, it := range items {
			choices = append(choices, component.Choice[string]{
				Item:  component.Item{Label: it.Label, Group: it.Group},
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
					Choices: component.Choices[string]{
						Options: choices,
						Filter:  component.Filter{Show: len(items) > 10, Placeholder: "Filter..."},
					},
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
		compactTop = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, compactNodes...)
	} else {
		leftNodes := make([]element.Node, 0, len(items)+len(extraLeft)+4)
		if title != "" {
			leftNodes = append(leftNodes, component.Text(title, style.Style{
				FG:         t.FGHighlight,
				Attrs:      style.Bold,
				Padding:    style.Edges{Left: 1, Bottom: 1},
				FlexShrink: style.Off,
			}))
		}
		compactNav := len(items) > 7 || vp.H < 30
		if !compactNav {
			for _, it := range items {
				if it.Group != "" {
					compactNav = true
					break
				}
			}
		}
		lastGroup := ""
		for _, it := range items {
			opt := it
			if opt.Group != "" && opt.Group != lastGroup {
				topPad := 0
				if lastGroup != "" {
					topPad = 1
				}
				leftNodes = append(leftNodes, component.Text(strings.ToUpper(opt.Group), style.Style{
					FG:         t.FGDisabled,
					Attrs:      style.Bold,
					Padding:    style.Edges{Left: 1, Top: style.Cells(topPad)},
					TextWrap:   style.WrapNone,
					FlexShrink: style.Off,
				}))
				lastGroup = opt.Group
			}
			btnID := opt.ID
			if btnID == "" {
				btnID = id + "-nav-" + opt.Value
			}
			leftNodes = append(leftNodes, navItemStyled(t, btnID, opt.Label, opt.Badge, active == opt.Value, compactNav, func() {
				if onSelect != nil {
					onSelect(opt.Value)
				}
			}))
		}
		leftNodes = append(leftNodes, extraLeft...)

		leftPane = component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
		},
			component.ScrollView(component.ScrollViewProps{Props: FlexFill},
				component.Col(component.Props{Width: style.Full, Gap: 0, Padding: style.Edges{Bottom: 1}, FlexShrink: style.Off}, leftNodes...),
			),
		)
	}
	return ResponsiveWorkbench(id, vp, leftCols, compactTop, leftPane, right)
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
			hdrLeft = append(hdrLeft, component.Text(sub, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		parts.Header = component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            2,
		},
			component.Col(component.Props{Gap: 0, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, hdrLeft...),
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

// SettingRow renders one sleek 2-column horizontal setting row (Title + short single tag + quiet width-clamped
// description on left, aligned right-hand control on right), stacking automatically below 56 columns.
func SettingRow(t style.Theme, title, meta, desc string, control element.Node, highlighted bool) *element.Element {
	rightCount := 0
	if control != nil {
		rightCount = 1
	}
	return listRowLayout(t, style.NoColor, title, meta, desc, nil, control, isTallNode(control), rightCount, 0, highlighted, true)
}

// ListRow renders one clean borderless item row for use inside GroupCard.
func ListRow(t style.Theme, title, meta, desc string, rightNodes ...element.Node) *element.Element {
	var right element.Node
	tall := false
	rightCount := 0
	for _, rn := range rightNodes {
		if rn != nil {
			rightCount++
		}
		if isTallNode(rn) {
			tall = true
		}
	}
	if rightCount > 0 {
		right = component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, rightNodes...)
	}
	return listRowLayout(t, style.NoColor, title, meta, desc, nil, right, tall, rightCount, 0, false, false)
}

// DotListRow renders a minimalist list row with a fixed left status-dot gutter beside a cleanly aligned
// column of bold Title, quiet description, and muted metadata (never jammed inline onto the title line).
func DotListRow(t style.Theme, dotColor style.Color, title, meta, desc string, rightNodes ...element.Node) *element.Element {
	var right element.Node
	tall := false
	rightCount := 0
	for _, rn := range rightNodes {
		if rn != nil {
			rightCount++
		}
		if isTallNode(rn) {
			tall = true
		}
	}
	if rightCount > 0 {
		right = component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, rightNodes...)
	}
	return listRowLayout(t, dotColor, title, meta, desc, nil, right, tall, rightCount, 0, false, false)
}

// AlignedListRow renders a 2-column row where optional extra notes stay strictly inside the left column and the
// right column reserves at least rightMinWidth cells so wrapped descriptions align cleanly across sibling rows.
func AlignedListRow(t style.Theme, title, meta, desc string, leftNotes []element.Node, rightMinWidth int, rightNodes ...element.Node) *element.Element {
	return AlignedDotListRow(t, style.NoColor, title, meta, desc, leftNotes, rightMinWidth, rightNodes...)
}

// AlignedDotListRow combines a fixed leading status-dot gutter with cleanly stacked title/description/meta,
// width-clamped left notes, and a uniform right-hand control rail.
func AlignedDotListRow(t style.Theme, dotColor style.Color, title, meta, desc string, leftNotes []element.Node, rightMinWidth int, rightNodes ...element.Node) *element.Element {
	var right element.Node
	tall := false
	rightCount := 0
	for _, rn := range rightNodes {
		if rn != nil {
			rightCount++
		}
		if isTallNode(rn) {
			tall = true
		}
	}
	if rightCount > 0 {
		right = component.Row(component.Props{
			Gap:            1,
			FlexWrap:       style.On,
			AlignItems:     style.Center,
			JustifyContent: style.End,
			MinWidth:       style.Cells(rightMinWidth),
			FlexShrink:     style.Off,
		}, rightNodes...)
	} else if rightMinWidth > 0 {
		right = component.Box(component.Props{MinWidth: style.Cells(rightMinWidth), FlexShrink: style.Off})
	}
	return listRowLayout(t, dotColor, title, meta, desc, leftNotes, right, tall, rightCount, rightMinWidth, false, false)
}

const descMaxWidth = 64

func listRowLayout(t style.Theme, dotColor style.Color, title, meta, desc string, leftNotes []element.Node, control element.Node, tallControl bool, rightCount int, rightMinWidth int, highlighted bool, allowInlineTag bool) *element.Element {
	desc = cleanDesc(desc)
	meta = strings.TrimSpace(meta)
	titleColor := t.FG
	if highlighted {
		titleColor = t.Primary
	}

	inlineMeta := allowInlineTag && meta != "" && !strings.Contains(meta, "·") && text.Width(meta) <= 22
	var titleNode element.Node
	if inlineMeta {
		titleNode = component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
			text.Span{Text: title, Ink: style.Ink{FG: titleColor, Attrs: style.Bold}},
			text.Span{Text: "  "},
			text.Span{Text: meta, Ink: style.Ink{FG: t.FGSecondary}},
		)
	} else {
		titleNode = component.Text(title, style.Style{FG: titleColor, Attrs: style.Bold, TextWrap: style.WrapWord})
	}

	descWrapW := descMaxWidth
	if control == nil && rightMinWidth == 0 {
		descWrapW = 104
	}
	if dotColor != style.NoColor {
		descWrapW -= 2
	}
	contentNodes := []element.Node{titleNode}
	if desc != "" {
		contentNodes = append(contentNodes, component.Text(desc, style.Style{
			FG:       t.FGSecondary,
			MaxWidth: style.Cells(descWrapW),
			TextWrap: style.WrapWord,
		}))
	}
	if meta != "" && !inlineMeta {
		metaFG := t.FGSecondary
		if desc != "" {
			metaFG = t.FGDisabled
		}
		contentNodes = append(contentNodes, component.Text(meta, style.Style{
			FG:       metaFG,
			MaxWidth: style.Cells(descWrapW),
			TextWrap: style.WrapWord,
		}))
	}
	nonNilNotes := 0
	for _, n := range leftNotes {
		if n != nil {
			nonNilNotes++
			contentNodes = append(contentNodes, component.Box(component.Props{
				MaxWidth: style.Cells(descWrapW),
			}, n))
		}
	}

	var leftCol element.Node
	textCol := component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, contentNodes...)
	if dotColor != style.NoColor {
		leftCol = component.Row(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0, AlignItems: style.Start},
			component.Text("● ", style.Style{FG: dotColor, Width: style.Cells(2), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			textCol,
		)
	} else {
		leftCol = textCol
	}

	stackAt := 56
	if rightCount >= 3 {
		stackAt = 64
	}
	rowProps := component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            2,
		FlexShrink:     style.Off,
		When: style.When{
			style.MaxWidth(stackAt): {FlexDirection: style.Column, AlignItems: style.Stretch, Gap: 1},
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
	el := component.Row(rowProps, leftCol, rightNode)

	// Record built-in blank rows inside 3-row FramePad button rows so GroupCard maintains exact vertical symmetry.
	if tallControl && nonNilNotes == 0 {
		textLines := 1 + countWrappedLines(desc, descWrapW)
		if meta != "" && !inlineMeta {
			textLines += countWrappedLines(meta, descWrapW)
		}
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
// (never stretched inline into trailing actions) and right-aligned action buttons that wrap cleanly on narrow widths.
func SectionHead(t style.Theme, title, meta string, actions ...element.Node) *element.Element {
	left := []element.Node{
		component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}),
	}
	if sub := cleanDesc(meta); sub != "" {
		left = append(left, component.Text(sub, style.Style{FG: t.FGSecondary, MaxWidth: style.Cells(68), TextWrap: style.WrapWord, FlexShrink: style.Off}))
	}
	var right element.Node
	if len(actions) > 0 {
		right = component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, actions...)
	}
	return component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		FlexWrap:       style.On,
		Gap:            1,
		FlexShrink:     style.Off,
	},
		component.Col(component.Props{Gap: 0, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(20)}, left...),
		right,
	)
}

// WorkspaceTab describes one top-level workspace rendered in HeaderBar.
type WorkspaceTab struct {
	ID          string
	Label       string
	Description string
	Shortcut    string
}

// HeaderProps configures the persistent, dynamically adaptable top HeaderBar.
type HeaderProps struct {
	ViewTitle         string         // Fallback breadcrumb label when Workspaces is empty.
	SessionTitle      string         // Active session title (used when Workspaces is empty).
	Workspaces        []WorkspaceTab // Persistent top-level workspaces (Chat, Work, Models, Tools, Automate, Connect, System).
	ActiveWorkspace   string         // ID of the currently active workspace tab.
	OnSelectWorkspace func(id string)
	ActiveTasks       int // Count of active background agents/processes/jobs (shows ● N badge when > 0).
	OnActivity        func()
	ServerName        string // e.g. "local" or remote host
	ProfileName       string // e.g. "default"
	Paused            bool
	VoiceEnabled      bool
	VoiceActive       bool
	VoiceWakeArmed    bool
	VoiceWakePhrase   string
	UpdateVersion     string
	HasUnread         bool
	NotifTooltip      string // optional tooltip override for bell (e.g. "Notifications (2 actions required)")
	OnBackChat        func()
	OnToggleVoice     func()
	OnOpenVoice       func() // fallback when clicking Voice while not yet enabled
	OnServer          func()
	OnProfile         func()
	OnPaused          func()
	OnUpdate          func()
	OnSearch          func()
	OnNotifications   func()
	OnShortcuts       func()
}

type headerBarArgs struct {
	Theme style.Theme
	VP    style.Size
	Props HeaderProps
}

// HeaderBar renders the single razor-minimal, dynamically adaptable top bar with persistent
// workspace tabs (collapsing smoothly to a clickable workspace picker on narrow viewports).
func HeaderBar(t style.Theme, vp style.Size, p HeaderProps) *element.Element {
	return headerBarComp(headerBarArgs{Theme: t, VP: vp, Props: p})
}

var headerBarComp = component.New(func(c *state.Ctx, args headerBarArgs) element.Node {
	t := args.Theme
	vp := args.VP
	p := args.Props
	wsMenuOpen, setWsMenuOpen := state.UseState(c, false)

	roomy := vp.H >= RoomyFrom && vp.W >= WideFrom
	showInlineTabs := len(p.Workspaces) > 0 && vp.W >= 88
	showFullSearch := roomy && vp.W >= 134
	showMidSearch := roomy && vp.W >= 112 && vp.W < 134
	showServerAndProfile := roomy && vp.W >= 134
	showProfileOnly := roomy && vp.W >= 118 && vp.W < 134
	red := theme.Crimson(t)

	height := 1
	if roomy {
		height = 3
	}

	quiet := style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}
	faint := style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}

	brandTip := "icebath"
	if p.ActiveWorkspace != "" && p.ActiveWorkspace != "chat" {
		brandTip = "Back to Chat"
	}
	brand := component.Box(component.Props{
		ID:         "hdr-back-chat",
		Label:      "icebath",
		Tooltip:    brandTip,
		Role:       "button",
		Focusable:  false,
		FlexShrink: style.Off,
		MouseShape: style.MouseShapePointer,
		When: style.When{
			style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
		},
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

	var leftItems []element.Node
	leftItems = append(leftItems, brand)

	if showInlineTabs {
		tabGap := style.Cells(2)
		if vp.W < 112 {
			tabGap = style.Cells(1)
		}
		var tabNodes []element.Node
		for _, ws := range p.Workspaces {
			w := ws
			active := w.ID == p.ActiveWorkspace
			fg := t.FGSecondary
			var attrs style.Attr
			if active {
				fg = t.Primary
				attrs = style.Bold
			}
			tip := w.Description
			if tip == "" {
				tip = w.Label
			}
			if roomy {
				accentLine := " "
				if active {
					accentLine = strings.Repeat("▁", text.Width(w.Label))
				}
				tabNodes = append(tabNodes, component.Col(component.Props{
					ID:             "hdr-ws-" + w.ID,
					Label:          w.Label,
					Tooltip:        tip,
					Shortcut:       w.Shortcut,
					Role:           "tab",
					Focusable:      false,
					Height:         style.Cells(3),
					AlignItems:     style.Center,
					JustifyContent: style.Center,
					Gap:            0,
					FlexShrink:     style.Off,
					MouseShape:     style.MouseShapePointer,
					FG:             fg,
					When: style.When{
						style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
					},
					OnClick: func(*event.MouseEvent) {
						if p.OnSelectWorkspace != nil {
							p.OnSelectWorkspace(w.ID)
						}
					},
				},
					component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
					component.Text(w.Label, style.Style{Attrs: attrs, Height: style.Cells(1), TextWrap: style.WrapNone}),
					component.Text(accentLine, style.Style{FG: t.Primary, Height: style.Cells(1), TextWrap: style.WrapNone}),
				))
			} else {
				var under style.Underline
				if active {
					under = style.UnderlineSingle
				}
				tabNodes = append(tabNodes, component.Box(component.Props{
					ID:         "hdr-ws-" + w.ID,
					Label:      w.Label,
					Tooltip:    tip,
					Shortcut:   w.Shortcut,
					Role:       "tab",
					Focusable:  false,
					FlexShrink: style.Off,
					MouseShape: style.MouseShapePointer,
					FG:         fg,
					When: style.When{
						style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
					},
					OnClick: func(*event.MouseEvent) {
						if p.OnSelectWorkspace != nil {
							p.OnSelectWorkspace(w.ID)
						}
					},
				}, component.Text(w.Label, style.Style{Attrs: attrs, Underline: under, TextWrap: style.WrapNone})))
			}
		}
		leftItems = append(leftItems, component.Row(component.Props{
			Gap:        tabGap,
			Padding:    style.Edges{Left: 2},
			AlignItems: style.Center,
			FlexShrink: style.Off,
		}, tabNodes...))
	} else if len(p.Workspaces) > 0 {
		// Narrow viewport (<88 cols): collapse 7 tabs into one clean clickable workspace picker popover.
		activeLabel := "Chat"
		for _, ws := range p.Workspaces {
			if ws.ID == p.ActiveWorkspace {
				activeLabel = ws.Label
				break
			}
		}
		menuItems := make([]ActionMenuItem, 0, len(p.Workspaces)+2)
		for _, ws := range p.Workspaces {
			w := ws
			lbl := w.Label
			if w.Shortcut != "" {
				lbl = fmt.Sprintf("%-10s %s", w.Label, w.Shortcut)
			}
			menuItems = append(menuItems, ActionMenuItem{
				ID:      "ws-pick-" + w.ID,
				Label:   lbl,
				Tooltip: w.Description,
				Run: func() {
					if p.OnSelectWorkspace != nil {
						p.OnSelectWorkspace(w.ID)
					}
				},
			})
		}
		if p.OnServer != nil || p.OnProfile != nil {
			if p.OnProfile != nil {
				prof := cmp.Or(p.ProfileName, "default")
				menuItems = append(menuItems, ActionMenuItem{
					ID:            "ws-pick-profile",
					Label:         "Profile @" + prof,
					DividerBefore: true,
					Run:           p.OnProfile,
				})
			}
			if p.OnServer != nil {
				srv := cmp.Or(p.ServerName, "local")
				menuItems = append(menuItems, ActionMenuItem{
					ID:    "ws-pick-server",
					Label: "Server (" + srv + ")",
					Run:   p.OnServer,
				})
			}
		}
		pickerTrigger := component.Row(component.Props{
			ID:         "hdr-ws-picker",
			Label:      activeLabel,
			Tooltip:    "Switch workspace",
			Role:       "button",
			Focusable:  false,
			Gap:        1,
			AlignItems: style.Center,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGHighlight,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.Primary}},
			},
		},
			component.Text(activeLabel, style.Style{Attrs: style.Bold, TextWrap: style.WrapNone}),
			component.Text("▾", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
		)
		leftItems = append(leftItems,
			component.Text("/", faint),
			component.Popover(component.PopoverProps{
				Props: component.Props{
					ID:        "hdr-ws-popover",
					Label:     "Workspaces",
					Material:  style.Panel,
					Elevation: 2,
					Border:    style.Border{Frame: style.FrameNone},
					Padding:   style.All(0),
					Width:     style.Cells(26),
				},
				Side: style.Bottom | style.Left,
				Open: state.Bind(wsMenuOpen, setWsMenuOpen),
				Content: ActionMenu(ActionMenuProps{
					ID:          "hdr-ws-menu",
					Label:       "Workspaces",
					Items:       menuItems,
					SelectFirst: true,
					OnClose:     func() { setWsMenuOpen(false) },
				}),
			}, pickerTrigger),
		)
	} else {
		// Legacy fallback when Workspaces is empty (unit tests).
		leftItems = append(leftItems, component.Text("/", faint))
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
	}

	var rightItems []element.Node

	// Quiet live Activity pill when background agents/processes/jobs are active.
	if p.ActiveTasks > 0 && p.OnActivity != nil {
		actLabel := fmt.Sprintf("● %d", p.ActiveTasks)
		rightItems = append(rightItems, component.RichText(component.Props{
			ID:         "hdr-activity",
			Label:      "Active work",
			Tooltip:    fmt.Sprintf("%s running", Plural(p.ActiveTasks, "task", "tasks")),
			Role:       "button",
			Focusable:  false,
			TextWrap:   style.WrapNone,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			Attrs:      style.Bold,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) { p.OnActivity() },
		}, text.Span{Text: actLabel}))
	}

	if p.Paused {
		if p.OnPaused != nil {
			rightItems = append(rightItems, component.RichText(component.Props{
				ID:         "hdr-paused",
				Label:      "Paused",
				Tooltip:    "Manage emergency stop",
				Role:       "button",
				Focusable:  false,
				TextWrap:   style.WrapNone,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         red,
				Attrs:      style.Bold,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: red, Attrs: style.Bold, Underline: style.UnderlineSingle}},
					style.Pressed: {Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) { p.OnPaused() },
			}, text.Span{Text: "❚❚ PAUSED"}))
		} else {
			rightItems = append(rightItems, component.Text("❚❚ PAUSED", style.Style{FG: red, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}))
		}
	}

	if p.UpdateVersion != "" && showServerAndProfile {
		if p.OnUpdate != nil {
			rightItems = append(rightItems, component.RichText(component.Props{
				ID:         "hdr-update",
				Label:      "Update " + p.UpdateVersion,
				Tooltip:    "View available update",
				Role:       "button",
				Focusable:  false,
				TextWrap:   style.WrapNone,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.Primary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
					style.Pressed: {Ink: style.Ink{FG: t.Primary, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) { p.OnUpdate() },
			}, text.Span{Text: "↑ " + p.UpdateVersion}))
		} else {
			rightItems = append(rightItems, component.Text("↑ "+p.UpdateVersion, style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off}))
		}
	}

	hdrLink := func(id, label, tooltip string, fn func()) *element.Element {
		if fn == nil {
			return component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off})
		}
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
			OnClick: func(*event.MouseEvent) { fn() },
		}, text.Span{Text: label})
	}

	if showServerAndProfile {
		srv := cmp.Or(p.ServerName, "local")
		prof := cmp.Or(p.ProfileName, "default")
		rightItems = append(rightItems, component.Row(component.Props{
			Gap:        0,
			AlignItems: style.Center,
			FlexShrink: style.Off,
		},
			hdrLink("hdr-server", srv, "Server and remote connections", p.OnServer),
			component.Text(" / ", faint),
			hdrLink("hdr-profile", "@"+prof, "Switch profile", p.OnProfile),
		))
	} else if showProfileOnly {
		prof := cmp.Or(p.ProfileName, "default")
		rightItems = append(rightItems, hdrLink("hdr-profile", "@"+prof, "Switch profile", p.OnProfile))
	}

	// Tooltip- and hover-preserving compact icon trigger (fixes compact header stripping tooltips!).
	compactIcon := func(id, glyph, label, tooltip, shortcut string, fg style.Color, fn func()) *element.Element {
		return component.Box(component.Props{
			ID:         id,
			Label:      label,
			Tooltip:    tooltip,
			Shortcut:   shortcut,
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         fg,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				if fn != nil {
					fn()
				}
			},
		}, component.Text(glyph, style.Style{TextWrap: style.WrapNone}))
	}

	// Adaptive Search trigger: full pill (>=134), compact pill (112..133), icon (<112).
	searchFG := style.Mix(t.FGSecondary, t.FGDisabled, 0.55)
	kbdFG := style.Mix(t.FGDisabled, t.BGInset, 0.16)
	switch {
	case showFullSearch:
		rightItems = append(rightItems, component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "hdr-search",
				Label:          "Search",
				Tooltip:        "Command palette",
				Material:       style.Panel,
				Elevation:      -1,
				JustifyContent: style.Start,
				FG:             searchFG,
				Width:          style.Cells(22),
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
			component.Text("Ctrl+K", style.Style{FG: kbdFG, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))
	case showMidSearch:
		rightItems = append(rightItems, component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "hdr-search",
				Label:          "",
				Tooltip:        "Command palette",
				Material:       style.Panel,
				Elevation:      -1,
				JustifyContent: style.Center,
				FG:             searchFG,
				Width:          style.Cells(12),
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
			component.Text("Ctrl+K", style.Style{FG: kbdFG, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))
	default:
		rightItems = append(rightItems, compactIcon("hdr-search", component.IconSearch.Glyph(), "Search", "Command palette", "Ctrl+K", t.FGSecondary, p.OnSearch))
	}

	const (
		micGlyph  = "\uf130"
		bellGlyph = "\uf49a"
		helpGlyph = "\uf420"
	)
	notifTip := cmp.Or(p.NotifTooltip, "Notifications")

	// Always-visible Voice mic (dim when unconfigured, ready/lit when enabled/active).
	micFG := t.FGDisabled
	voiceTip := "Voice (set up hands-free speech)"
	voiceClick := p.OnOpenVoice
	if p.VoiceActive {
		micFG = t.Primary
		voiceTip = "Voice active (click to stop)"
		voiceClick = p.OnToggleVoice
	} else if p.VoiceEnabled {
		micFG = t.FGSecondary
		voiceTip = "Voice (click to talk)"
		voiceClick = p.OnToggleVoice
		if p.VoiceWakeArmed {
			if phrase := strings.TrimSpace(p.VoiceWakePhrase); phrase != "" {
				voiceTip = `Voice · say "` + phrase + `" or click to talk`
			} else {
				voiceTip = "Voice · wake word active"
			}
		}
	}
	if voiceClick == nil {
		voiceClick = p.OnToggleVoice
	}

	roomyIcon := func(id, glyph, bottomGlyph, label, tooltip, shortcut string, fg, bottomFG style.Color, fn func()) *element.Element {
		return component.Col(component.Props{
			ID:             id,
			Label:          label,
			Tooltip:        tooltip,
			Shortcut:       shortcut,
			Role:           "button",
			TabIndex:       -1,
			Width:          style.Cells(3),
			Height:         style.Cells(3),
			AlignItems:     style.Center,
			JustifyContent: style.Center,
			Gap:            0,
			FlexShrink:     style.Off,
			MouseShape:     style.MouseShapePointer,
			FG:             fg,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				if fn != nil {
					fn()
				}
			},
		},
			component.Text(" ", style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			component.Text(glyph, style.Style{Height: style.Cells(1), TextWrap: style.WrapNone}),
			component.Text(bottomGlyph, style.Style{FG: bottomFG, Height: style.Cells(1), TextWrap: style.WrapNone}),
		)
	}

	var voiceBtn, notifBtn, helpBtn *element.Element
	if !roomy {
		bellFG := t.FGSecondary
		if p.HasUnread {
			bellFG = t.Primary
		}
		if voiceClick != nil {
			voiceBtn = compactIcon("hdr-voice", micGlyph, "Voice", voiceTip, "Alt+V", micFG, voiceClick)
		}
		notifBtn = compactIcon("hdr-notifications", bellGlyph, "Notifications", notifTip, "Alt+N", bellFG, p.OnNotifications)
		helpBtn = compactIcon("hdr-help", helpGlyph, "Keyboard shortcuts", "Keyboard shortcuts", "?", t.FGSecondary, p.OnShortcuts)
	} else {
		dotTxt := " "
		if p.HasUnread {
			dotTxt = "⠈"
		}
		if voiceClick != nil {
			voiceBtn = roomyIcon("hdr-voice", micGlyph, " ", "Voice", voiceTip, "Alt+V", micFG, t.FG, voiceClick)
		}
		notifBtn = roomyIcon("hdr-notifications", bellGlyph, dotTxt, "Notifications", notifTip, "Alt+N", t.FGSecondary, t.FG, p.OnNotifications)
		helpBtn = roomyIcon("hdr-help", helpGlyph, " ", "Keyboard shortcuts", "Keyboard shortcuts", "?", t.FGSecondary, t.FG, p.OnShortcuts)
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
	rightItems = append(rightItems, component.Row(component.Props{Gap: iconsGap, AlignItems: style.Center, FlexShrink: style.Off}, iconNodes...))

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
})

// ResponsiveWorkbench renders a zero-remount Master-Detail layout: the outer Col always keeps
// slot 0 for compactTop and slot 1 for SplitPane, while SplitPane keeps slot 2 for right so
// resizing across WideFrom never unmounts or remounts right or open dialogs.
func ResponsiveWorkbench(id string, vp style.Size, leftCols int, compactTop, left, right element.Node) *element.Element {
	return responsiveWorkbench(id, vp, leftCols, 1, false, compactTop, left, right, nil)
}

// ResponsiveWorkbenchFlushCollapsible renders a flush (zero divider margin, zero outer right padding)
// Master-Detail SplitPane where dragging the divider past the collapse threshold invokes onCollapseLeft.
func ResponsiveWorkbenchFlushCollapsible(id string, vp style.Size, leftCols int, compactTop, left, right element.Node, onCollapseLeft func()) *element.Element {
	return responsiveWorkbench(id, vp, leftCols, 0, true, compactTop, left, right, onCollapseLeft)
}

// ResponsiveDualWorkbenchFlushCollapsible renders a flush three-pane Chat workbench with optional
// collapsible left and right sidebars (each independently resizable and drag-to-collapse on wide
// viewports) while keeping center permanently mounted across sidebar toggles and viewport resizes.
func ResponsiveDualWorkbenchFlushCollapsible(
	leftID, rightID string,
	vp style.Size,
	leftCols, rightCols int,
	left, center, right element.Node,
	onCollapseLeft, onCollapseRight func(),
) *element.Element {
	wide := vp.W >= WideFrom
	avail := max(vp.W, WideFrom) - 1
	if avail < 1 {
		avail = 1
	}

	leftRatio := float64(leftCols) / float64(avail)
	if leftRatio < 0.12 {
		leftRatio = 0.12
	}
	if leftRatio > 0.35 {
		leftRatio = 0.35
	}
	minLeft := leftCols - 2
	if minLeft > 16 {
		minLeft = 16
	}
	if minLeft < 14 {
		minLeft = 14
	}

	rightAvail := avail
	if wide && left != nil {
		rightAvail = max(avail-leftCols-1, 60)
	}
	rightFrac := float64(rightCols) / float64(rightAvail)
	if rightFrac < 0.12 {
		rightFrac = 0.12
	}
	if rightFrac > 0.38 {
		rightFrac = 0.38
	}
	minRight := rightCols - 2
	if minRight > 16 {
		minRight = 16
	}
	if minRight < 14 {
		minRight = 14
	}

	var leftSlot, rightSlot element.Node
	if wide {
		leftSlot = left
		rightSlot = right
	}

	inner := component.SplitPane(component.SplitPaneProps{
		Props: component.Props{
			Key:       rightID + "-split",
			ID:        rightID,
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
		},
		Ratio:            state.Default(1.0 - rightFrac),
		MinFirst:         44,
		MinSecond:        minRight,
		Flush:            true,
		OnCollapseSecond: onCollapseRight,
	},
		component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
		}, center),
		rightSlot,
	)

	return component.SplitPane(component.SplitPaneProps{
		Props: component.Props{
			Key:       leftID + "-split",
			ID:        leftID,
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
		},
		Ratio:           state.Default(leftRatio),
		MinFirst:        minLeft,
		MinSecond:       44,
		Flush:           true,
		OnCollapseFirst: onCollapseLeft,
	},
		leftSlot,
		inner,
	)
}

func responsiveWorkbench(id string, vp style.Size, leftCols, rightTop int, flush bool, compactTop, left, right element.Node, onCollapseLeft func()) *element.Element {
	wide := vp.W >= WideFrom
	avail := max(vp.W, WideFrom) - 4 // outer Left:2 + Right:1 + 1-cell SplitPane divider
	if flush {
		avail = max(vp.W, WideFrom) - 1
	}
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

	var topSlot, leftSlot element.Node
	rightPad := style.Edges{Top: style.Cells(rightTop)}
	if wide {
		leftSlot = left
		if leftSlot != nil && !flush {
			rightPad.Left = 1
		}
	} else if compactTop != nil {
		topSlot = component.Box(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Top: 1},
			FlexShrink: style.Off,
		}, compactTop)
	}

	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Gap:       0,
	},
		topSlot,
		component.SplitPane(component.SplitPaneProps{
			Props: component.Props{
				Key:       id + "-split",
				ID:        id,
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
				MinHeight: style.Zero,
			},
			Ratio:           state.Default(ratio),
			MinFirst:        minFirst,
			MinSecond:       54,
			Flush:           flush,
			OnCollapseFirst: onCollapseLeft,
		},
			leftSlot,
			component.Col(component.Props{
				Width:     style.Full,
				Height:    style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
				MinHeight: style.Zero,
				Padding:   rightPad,
			}, right),
		),
	)
}

// WorkbenchCols renders Archetype A (Master-Detail SplitPane) with a snug content-fitted sidebar width in cells
// matching Matrix cmd/guide's sidebar sizing so wide viewports never leave dead empty voids in the left rail.
func WorkbenchCols(id string, vp style.Size, leftCols int, left, right element.Node) *element.Element {
	return ResponsiveWorkbench(id, vp, leftCols, nil, left, right)
}

// Workbench renders Archetype A (Master-Detail SplitPane) following Matrix cmd/guide's borderless split pattern.
func Workbench(id string, vp style.Size, ratio float64, left, right element.Node) *element.Element {
	cols := int(float64(max(vp.W-4, 1)) * ratio)
	if cols < 18 {
		cols = 18
	}
	return WorkbenchCols(id, vp, cols, left, right)
}

// KeyedScrollBody wraps scrollable content with an explicit reconciliation key so switching sections
// resets scroll offset cleanly without remounting on viewport resize.
func KeyedScrollBody(key string, followEnd bool, children ...element.Node) *element.Element {
	props := FlexFill
	props.Key = key
	return component.ScrollView(component.ScrollViewProps{
		Props:     props,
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

// ScrollBody wraps scrollable content with symmetric right-edge alignment (ScrollView already reserves 1 cell for its scrollbar).
func ScrollBody(followEnd bool, children ...element.Node) *element.Element {
	return KeyedScrollBody("", followEnd, children...)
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

// AutoTextAreaProps configures a single-row-starting, auto-growing multi-line TextArea
// suitable for reasons, descriptions, prompts, commands, notes, JSON/YAML, and long paths.
type AutoTextAreaProps struct {
	ID            string
	Value         state.Binding[string]
	Placeholder   string
	MinRows       int // defaults to 1
	MaxRows       int // defaults to 6
	SubmitOnEnter bool
	AutoFocus     bool
	Disabled      bool
	InModal       bool // Elevation: Flat on Elevation-1 modals; recessed (-1) on Elevation-0 pages
	Width         style.Dimension
	OnSubmit      func(string)
	OnKeyDown     func(*event.KeyEvent)
}

// AutoTextArea renders a clean recessed auto-growing TextArea that starts compact (1 row by default),
// expands smoothly on newlines or word wrap up to MaxRows, and scrolls beyond MaxRows.
func AutoTextArea(p AutoTextAreaProps) *element.Element {
	minRows := p.MinRows
	if minRows <= 0 {
		minRows = 1
	}
	maxRows := p.MaxRows
	if maxRows < minRows {
		maxRows = max(minRows+4, 6)
	}
	w := p.Width
	if w == 0 {
		w = style.Full
	}
	elev := style.Elevation(-1)
	if p.InModal {
		elev = style.Flat
	}
	return component.TextArea(component.TextAreaProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:         p.ID,
					Width:      w,
					Material:   style.Panel,
					Elevation:  elev,
					AutoFocus:  p.AutoFocus,
					Disabled:   p.Disabled,
					FlexShrink: style.Off,
					OnKeyDown:  p.OnKeyDown,
				},
				Value: p.Value,
			},
			Placeholder: p.Placeholder,
			OnSubmit:    p.OnSubmit,
		},
		Rows:           minRows,
		MaxRows:        maxRows,
		SubmitOnEnter:  p.SubmitOnEnter,
		ExternalEditor: true,
	})
}

// ModalDialogProps configures the unified calm tonal Elevation-1 modal dialog used across icebath.
// Eliminates washed-out Elevation-4 overlays, borders on filled surfaces, and accidental red focus boxes on ×.
type ModalDialogProps struct {
	ID         string
	Key        string
	Title      string
	Subtitle   string
	SubHeader  element.Node // optional pinned tabs/sub-bar rendered below header with its own hairline divider
	MinWidth   int          // default 36
	MaxWidth   int          // default 64
	Width      style.Dimension
	Height     style.Dimension
	Side       style.Side
	Open       state.Prop[bool]
	OnClose    func()
	FooterLeft element.Node
	Actions    []element.Node
}

// modalToastGuard clears active floating toasts when a modal opens so stale banners
// never sit over the dialog, while keeping every entry in toast history for the Bell drawer.
var modalToastGuard = component.New(func(c *state.Ctx, _ struct{}) element.Node {
	toasts := state.Use(c, component.Toasts)
	state.UseLayoutEffect(c, func() state.Cleanup {
		toasts.Clear()
		return nil
	}, state.OnMount)
	return nil
})

type modalDialogArgs struct {
	Theme    style.Theme
	Props    ModalDialogProps
	Children []element.Node
}

// ModalDialog renders a borderless Elevation-1 tonal modal with a pinned header, non-focusable × close glyph,
// top-edge hairline, optional pinned SubHeader, native scrollable body, and full-width bottom hairline above footer actions.
func ModalDialog(t style.Theme, p ModalDialogProps, children ...element.Node) *element.Element {
	el := modalDialogComp(modalDialogArgs{Theme: t, Props: p, Children: children})
	if p.ID != "" {
		return el.Key(p.ID)
	}
	return el
}

var modalDialogComp = component.New(func(c *state.Ctx, args modalDialogArgs) element.Node {
	t := args.Theme
	p := args.Props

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

	headerNodes := []element.Node{
		modalToastGuard(struct{}{}),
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
	}
	if p.SubHeader != nil {
		headerNodes = append(headerNodes,
			component.Box(component.Props{Width: style.Full, Padding: style.Edges{Top: 1}, FlexShrink: style.Off}, p.SubHeader),
			component.Divider(component.Props{
				Width:      style.Full,
				Border:     style.Border{Color: edgeHair},
				FlexShrink: style.Off,
			}),
		)
	}
	header := component.Col(component.Props{
		Width:      style.Full,
		Gap:        0,
		FlexShrink: style.Off,
	}, headerNodes...)

	parts := component.Parts{
		Header: header,
	}
	if p.FooterLeft != nil || len(p.Actions) > 0 {
		var leftFoot element.Node
		if p.FooterLeft != nil {
			leftFoot = component.Box(component.Props{
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinWidth:  style.Zero,
			}, p.FooterLeft)
		} else {
			leftFoot = component.Spacer()
		}
		var rightAct element.Node
		if len(p.Actions) > 0 {
			rightAct = component.Row(component.Props{
				Gap:        1,
				AlignItems: style.Center,
				FlexShrink: style.Off,
			}, p.Actions...)
		}
		parts.Footer = component.Col(component.Props{
			Width:      style.Full,
			Gap:        0,
			FlexShrink: style.Off,
		},
			component.Divider(component.Props{
				Width:      style.Full,
				Border:     style.Border{Color: edgeHair},
				FlexShrink: style.Off,
			}),
			component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				Gap:            2,
				FlexShrink:     style.Off,
			}, leftFoot, rightAct),
		)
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
	}, args.Children...)
})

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

// Plural formats an int count with its singular or plural noun (e.g. "1 item", "3 items").
func Plural(n int, singular, plural string) string {
	return Plural64(int64(n), singular, plural)
}

// Plural64 formats an int64 count with its singular or plural noun (e.g. "1 item", "3 items").
func Plural64(n int64, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", n, plural)
}

// FormatDurationShort formats a duration cleanly (e.g. "<1s", "45s", "3m 12s", "1h 20m").
func FormatDurationShort(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Second {
		return "<1s"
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
