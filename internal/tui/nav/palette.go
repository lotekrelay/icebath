package nav

import (
	"cmp"
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// PaletteProps configures the universal Ctrl+K CommandPalette.
type PaletteProps struct {
	Open           state.Prop[bool]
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
	Group       string
	Keywords    []string
	Run         func()
}

// CommandPalette merges all canonical plain-English views, live recent sessions,
// server SlashService commands, and global actions into one crisp Elevation-1 modal palette
// with flat recessed search input, symmetric full-width rows, and muted uppercase group headers.
var CommandPalette = component.New(func(c *state.Ctx, p PaletteProps) element.Node {
	t := state.Use(c, app.Theme)
	open := state.UseBinding(c, p.Open)
	query, setQuery := state.UseState(c, "")
	activeIdx, setActiveIdx := state.UseState(c, 0)

	isOpen := open.Get()
	state.UseEffect(c, func() state.Cleanup {
		if isOpen {
			setQuery("")
			setActiveIdx(0)
		}
		return nil
	}, state.On(isOpen))

	if !isOpen {
		return nil
	}

	closePalette := func() {
		open.Set(false)
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	var all []paletteCmd

	// 1. Canonical plain-English views
	for _, entry := range PaletteEntries {
		e := entry
		all = append(all, paletteCmd{
			ID:       e.ID,
			Label:    e.Title,
			Group:    e.Group,
			Keywords: e.Keywords,
			Run: func() {
				closePalette()
				if p.OnRoute != nil {
					p.OnRoute(e.Route)
				}
			},
		})
	}

	// 2. Live non-archived sessions from SessionService.List (filter archived before slicing!)
	shownSess := 0
	for _, s := range p.Shell.Sessions {
		if shownSess >= 12 {
			break
		}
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
		shownSess++
		all = append(all, paletteCmd{
			ID:    "sess:" + sid,
			Label: title,
			Group: "Sessions",
			Run: func() {
				closePalette()
				if p.OnSession != nil {
					p.OnSession(sid)
				}
			},
		})
	}

	// 3. Server slash commands from SlashService.List
	for _, cmd := range p.Shell.SlashCommands {
		if cmd == nil {
			continue
		}
		name := "/" + cmd.GetName()
		help := strings.TrimSpace(cmd.GetHelp())
		needsArg := cmd.GetArgumentRequired()
		var kw []string
		for _, a := range cmd.GetAliases() {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				kw = append(kw, trimmed, "/"+trimmed)
			}
		}
		slashLine := name
		all = append(all, paletteCmd{
			ID:          "slash:" + cmd.GetName(),
			Label:       name,
			Description: help,
			Group:       "Commands",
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

	// 4. Global app commands (excluding palette self-trigger and Esc back handler)
	for _, k := range p.BaseCmds {
		if k.ID == "search" || k.ID == "back" {
			continue
		}
		cmd := k
		sc := ""
		if len(cmd.Keys) > 0 {
			sc = strings.TrimSpace(cmd.Keys[0])
		}
		all = append(all, paletteCmd{
			ID:          cmd.ID,
			Label:       cmd.Label,
			Description: cmd.Description,
			Shortcut:    sc,
			Group:       cmp.Or(cmd.Group, "General"),
			Keywords:    cmd.Keywords,
			Run: func() {
				closePalette()
				if cmd.Run != nil {
					cmd.Run()
				}
			},
		})
	}

	// Filter and rank matches cleanly
	filtered := filterPaletteCmds(all, query)
	if len(filtered) == 0 {
		activeIdx = 0
	} else if activeIdx >= len(filtered) {
		activeIdx = len(filtered) - 1
	} else if activeIdx < 0 {
		activeIdx = 0
	}

	runActive := func() {
		if activeIdx >= 0 && activeIdx < len(filtered) && filtered[activeIdx].Run != nil {
			filtered[activeIdx].Run()
		}
	}

	surf := style.Surface{Material: style.Panel, Elevation: 1}
	panelBG, _, _ := t.Paint(surf, 0)
	selBG := style.Mix(panelBG, t.Primary, 0.22)
	hoverBG := style.Mix(panelBG, t.Primary, 0.12)

	// Window up to 11 rows around activeIdx so the palette stays compact, balanced, and flush with the search input.
	const maxVisible = 11
	start := 0
	if activeIdx >= maxVisible {
		start = activeIdx - maxVisible + 1
	}
	end := min(len(filtered), start+maxVisible)

	var listNodes []element.Node
	if len(filtered) == 0 {
		listNodes = append(listNodes, component.Box(
			component.Props{Width: style.Full, Padding: style.Edges{Top: 1, Bottom: 1, Left: 1, Right: 1}},
			component.Text("No matching views or commands.", style.Style{FG: t.FGSecondary}),
		))
	} else {
		lastGroup := ""
		for i := start; i < end; i++ {
			item := filtered[i]
			grp := item.Group
			if grp != "" && grp != lastGroup {
				topPad := style.Zero
				if lastGroup != "" {
					topPad = style.Cells(1)
				}
				listNodes = append(listNodes, component.Box(
					component.Props{
						Width:      style.Full,
						Padding:    style.Edges{Top: topPad, Left: 1, Right: 1},
						FlexShrink: style.Off,
					},
					component.Text(strings.ToUpper(grp), style.Style{
						FG:       t.FGDisabled,
						Attrs:    style.Bold,
						TextWrap: style.WrapNone,
					}),
				))
				lastGroup = grp
			}

			idx := i
			selected := idx == activeIdx
			var rowBG style.Color
			labelFG := t.FG
			var labelAttrs style.Attr
			if selected {
				rowBG = selBG
				labelFG = t.FGHighlight
				labelAttrs = style.Bold
			}
			var rightEl element.Node
			rightTxt := item.Shortcut
			if rightTxt == "" {
				rightTxt = item.Description
			}
			if rightTxt != "" {
				rightEl = component.Text(rightTxt, style.Style{
					FG:         t.FGSecondary,
					TextWrap:   style.WrapTruncate,
					FlexShrink: style.On,
				})
			}

			rowProps := component.Props{
				ID:         "pal-item-" + item.ID,
				Label:      item.Label,
				Role:       "option",
				Width:      style.Full,
				Padding:    style.Edges{Left: 1, Right: 1},
				BG:         rowBG,
				MouseShape: style.MouseShapePointer,
				FlexShrink: style.Off,
				When: style.When{
					style.Hovered: {BG: hoverBG},
				},
				OnClick: func(*event.MouseEvent) {
					setActiveIdx(idx)
					if item.Run != nil {
						item.Run()
					}
				},
			}
			if selected {
				rowProps.When = style.When{style.Hovered: {BG: selBG}}
			}

			listNodes = append(listNodes, component.Row(component.Props{
				ID:             rowProps.ID,
				Label:          rowProps.Label,
				Role:           rowProps.Role,
				Width:          style.Full,
				Padding:        rowProps.Padding,
				BG:             rowProps.BG,
				MouseShape:     rowProps.MouseShape,
				When:           rowProps.When,
				OnClick:        rowProps.OnClick,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				Gap:            2,
				FlexShrink:     style.Off,
			},
				component.Text(item.Label, style.Style{
					FG:         labelFG,
					Attrs:      labelAttrs,
					TextWrap:   style.WrapNone,
					FlexShrink: style.Off,
				}),
				rightEl,
			))
		}
	}

	searchInput := component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "command-palette-search",
					Width:     style.Full,
					Material:  style.Panel,
					Elevation: style.Flat,
					AutoFocus: true,
					OnKeyDown: func(ev *event.KeyEvent) {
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
							} else {
								closePalette()
							}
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
								setActiveIdx((activeIdx + 1) % len(filtered))
							}
						case ev.Key == event.KeyUp || (ev.Mod&event.ModCtrl != 0 && ev.Rune == 'p'):
							ev.PreventDefault()
							ev.StopPropagation()
							if len(filtered) > 0 {
								setActiveIdx((activeIdx - 1 + len(filtered)) % len(filtered))
							}
						}
					},
				},
				Value: state.Bind(query, func(v string) {
					setQuery(v)
					setActiveIdx(0)
				}),
			},
			Placeholder: "Jump to a view, session, or /command...",
		},
		Prefix: "⌕ ",
	})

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
			Border: style.Border{Frame: style.FrameNone},
			Width:  style.Clamp(style.Cells(36), style.Full-6, style.Cells(72)),
		},
		Open:    open,
		NoClose: true,
	},
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			searchInput,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, listNodes...),
		),
	)
})

func filterPaletteCmds(all []paletteCmd, rawQuery string) []paletteCmd {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return all
	}
	type scored struct {
		cmd   paletteCmd
		score int
		idx   int
	}
	var out []scored
	for i, cmd := range all {
		best := scorePaletteField(q, cmd.Label, 100)
		for _, kw := range cmd.Keywords {
			if s := scorePaletteField(q, kw, 70); s > best {
				best = s
			}
		}
		if s := scorePaletteField(q, cmd.Group, 40); s > best {
			best = s
		}
		if s := scorePaletteField(q, cmd.Description, 20); s > best {
			best = s
		}
		if best > 0 {
			out = append(out, scored{cmd: cmd, score: best, idx: i})
		}
	}
	slices.SortStableFunc(out, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.idx, b.idx))
	})
	res := make([]paletteCmd, len(out))
	for i, s := range out {
		res[i] = s.cmd
	}
	return res
}

func scorePaletteField(q, field string, base int) int {
	f := strings.ToLower(strings.TrimSpace(field))
	if f == "" {
		return 0
	}
	if f == q {
		return base + 60
	}
	if strings.HasPrefix(f, q) {
		return base + 40
	}
	if idx := strings.Index(f, q); idx >= 0 {
		if idx == 0 || f[idx-1] == ' ' || f[idx-1] == '-' || f[idx-1] == '/' {
			return base + 30
		}
		return base + 20
	}
	// Subsequence match
	qi := 0
	for i := 0; i < len(f) && qi < len(q); i++ {
		if f[i] == q[qi] {
			qi++
		}
	}
	if qi == len(q) {
		return base + 5
	}
	return 0
}
