package settings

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

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// KeybindingsPanelProps configures the client-local keybinding editor inside General -> Preferences.
type KeybindingsPanelProps struct {
	OnNotice func(string)
}

// KeybindingsPanel lets the user inspect, rebind, unbind, and reset every TUI shortcut stored in
// the client-local Keybinding Service (never stored on icebath-server).
var KeybindingsPanel = component.New(func(c *state.Ctx, p KeybindingsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	km := component.UseKeyMap(c)
	keySvc := state.Use(c, keys.Current)

	editingID, setEditingID := state.UseState(c, "")
	captured, setCaptured := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "")

	notify := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	var editingSpec keys.Spec
	if editingID != "" {
		editingSpec, _ = keys.SpecByID(editingID)
	}

	q := strings.ToLower(strings.TrimSpace(filter))
	var overrides map[string][]string
	if keySvc != nil {
		overrides = keySvc.Overrides()
	}

	var resetAllBtn element.Node
	if len(overrides) > 0 && keySvc != nil {
		resetAllBtn = kit.SecondaryBtn("keys-reset-all", "Reset all defaults", style.ToneAuto, func() {
			if err := keySvc.ResetAll(); err != nil {
				notify(err.Error())
				return
			}
			notify("Reset all keybindings to defaults")
		})
	}

	filterBox := component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:    "keys-filter",
					Width: style.Full,
				},
				Value: state.Bind(filter, setFilter),
			},
			Placeholder: "Filter shortcuts...",
		},
		Prefix: component.IconSearch.Glyph(),
	})

	var rows []element.Node
	rows = append(rows, filterBox)

	lastGroup := ""
	for _, spec := range keys.Catalog {
		sp := spec
		bound := km.Keys(sp.ID, sp.Default...)
		primary := ""
		if len(bound) > 0 {
			primary = keys.Format(bound[0])
		}
		if q != "" {
			hay := strings.ToLower(sp.Label + " " + sp.Description + " " + sp.Group + " " + primary + " " + strings.Join(bound, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		if sp.Group != lastGroup {
			lastGroup = sp.Group
			rows = append(rows, component.Text(strings.ToUpper(sp.Group), style.Style{
				FG:         t.FGDisabled,
				Attrs:      style.Bold,
				Padding:    style.Edges{Top: 1},
				TextWrap:   style.WrapNone,
				FlexShrink: style.Off,
			}))
		}

		isCustom := keySvc != nil && keySvc.IsCustom(sp.ID)
		badge := ""
		if isCustom {
			badge = "custom"
		}
		keyDisplay := primary
		keyFG := t.Primary
		if keyDisplay == "" {
			keyDisplay = "Unbound"
			keyFG = t.FGDisabled
		}

		var trailingBtns []element.Node
		trailingBtns = append(trailingBtns, component.Text(keyDisplay, style.Style{
			FG:         keyFG,
			Attrs:      style.Bold,
			TextWrap:   style.WrapNone,
			FlexShrink: style.Off,
		}))
		if keySvc != nil {
			trailingBtns = append(trailingBtns, kit.SecondaryBtn("keys-rebind-"+sp.ID, "Rebind", style.ToneAuto, func() {
				setEditingID(sp.ID)
				if len(bound) > 0 {
					setCaptured(bound[0])
				} else {
					setCaptured("")
				}
			}))
			if isCustom {
				trailingBtns = append(trailingBtns, kit.PlainBtn("keys-reset-"+sp.ID, "Reset", t.FGSecondary, false, func() {
					if err := keySvc.Reset(sp.ID); err != nil {
						notify(err.Error())
						return
					}
					notify("Reset " + sp.Label)
				}))
			}
		}

		rows = append(rows, component.ItemRow(component.ItemRowProps{
			Props: component.Props{
				ID:         "keys-row-" + sp.ID,
				Width:      style.Full,
				FlexShrink: style.Off,
			},
			Item: component.Item{
				Label:       sp.Label,
				Description: sp.Description,
				Badge:       badge,
			},
			Trailing: component.Row(component.Props{
				Gap:        1,
				AlignItems: style.Center,
				FlexShrink: style.Off,
			}, trailingBtns...),
			StackBelow: 64,
		}))
	}

	card := kit.GroupCard(t, "Keybindings", "Client-local terminal shortcuts (saved only on this device)", resetAllBtn, rows...)

	var captureModal element.Node
	if editingID != "" && keySvc != nil {
		// Check for conflict with another action using the captured chord.
		conflictLabel := ""
		if captured != "" {
			for _, other := range keys.Catalog {
				if other.ID == editingID {
					continue
				}
				if slices.Contains(km.Keys(other.ID, other.Default...), captured) {
					conflictLabel = other.Label
					break
				}
			}
		}
		shown := keys.Format(captured)
		if shown == "" {
			shown = "Press any key combination..."
		}
		var conflictNode element.Node
		if conflictLabel != "" {
			conflictNode = component.Text(fmt.Sprintf("Conflicts with %q — saving replaces its active lookup.", conflictLabel), style.Style{
				FG:       t.Warning,
				TextWrap: style.WrapWord,
			})
		}

		captureBox := component.Box(component.Props{
			ID:         "keys-capture-target",
			Label:      "Key capture",
			Material:   style.Panel,
			Elevation:  -1,
			Padding:    style.XY(2, 1),
			Width:      style.Full,
			Focusable:  true,
			AutoFocus:  true,
			AlignItems: style.Center,
			OnKeyDown: func(ev *event.KeyEvent) {
				if ev == nil {
					return
				}
				if ev.Key == event.KeyEscape && ev.Mod == 0 {
					ev.PreventDefault()
					ev.StopPropagation()
					setEditingID("")
					return
				}
				pat := strings.ToLower(strings.TrimSpace(ev.String()))
				if pat == "" {
					return
				}
				ev.PreventDefault()
				ev.StopPropagation()
				setCaptured(pat)
			},
		}, component.Text(shown, style.Style{
			FG:       t.Primary,
			Attrs:    style.Bold,
			TextWrap: style.WrapNone,
		}))

		captureModal = kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "keys-capture-dialog",
			Title:    "Rebind: " + cmp.Or(editingSpec.Label, editingID),
			MaxWidth: 56,
			OnClose:  func() { setEditingID("") },
			Actions: []element.Node{
				kit.SecondaryBtn("keys-capture-unbind", "Unbind", style.ToneAuto, func() {
					if err := keySvc.Set(editingID, nil); err != nil {
						notify(err.Error())
						return
					}
					setEditingID("")
					notify("Unbound " + editingSpec.Label)
				}),
				kit.SecondaryBtn("keys-capture-default", "Default", style.ToneAuto, func() {
					if err := keySvc.Reset(editingID); err != nil {
						notify(err.Error())
						return
					}
					setEditingID("")
					notify("Restored default for " + editingSpec.Label)
				}),
				kit.PrimaryBtn("keys-capture-save", "Save", style.Primary, func() {
					if captured == "" {
						setEditingID("")
						return
					}
					if err := keySvc.Set(editingID, []string{captured}); err != nil {
						notify(err.Error())
						return
					}
					setEditingID("")
					notify("Bound " + editingSpec.Label + " to " + keys.Format(captured))
				}),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 1},
				component.Text("Press the desired shortcut chord below (Esc cancels).", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				captureBox,
				conflictNode,
			),
		)
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, card, captureModal)
})
