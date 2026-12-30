package chat

import (
	"math"
	"strings"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// ComposerProps configures the chat composer strictly obeying Matrix Guide + user rules:
// - Single seamless FramePad recessed well (3 rows tall on 1 line, auto-grows to 5 lines).
// - Placeholder reflects the live agent config/mode (never static "Ask anything...").
// - Inline animated water/ice braille breathing/flowing wave right beside the live agent state during activity
//   (gliding cleanly to the right cluster while typing so it never collides with user text) + context usage + inline "■" stop icon.
// - NOTHING rendered below the chat input.
type ComposerProps struct {
	Value    state.Binding[string]
	Shell    rt.ShellSnapshot
	Session  rt.SessionSnapshot
	Voice    rt.VoiceSnapshot
	Phase    int
	Compact  bool
	OnSubmit func(string)
	OnStop   func()
}

// Composer renders the clean full-width input well as the bottom-most element of Chat.
func Composer(t style.Theme, p ComposerProps) *element.Element {
	surf := style.Surface{Material: style.Panel, Elevation: -1}
	restBG, restFG, _ := t.Paint(surf, 0)
	focBG, focFG, _ := t.Paint(surf, style.FocusVisible)
	rest := style.Style{Ink: style.Ink{BG: restBG, FG: restFG}}
	focused := style.Style{Ink: style.Ink{BG: focBG, FG: focFG}}

	placeholder := composerPlaceholder(p)
	emptyInput := p.Value.Get() == ""

	var waveCanvas *element.Element
	if p.Session.Busy {
		energy := computeActivityEnergy(p)
		simPhase := float64(p.Phase) * 0.22
		if emptyInput {
			// Stretch across the ENTIRE remaining empty width between placeholder and right-hand context meter.
			gapAfter := 2
			gapBeforeRight := 1 // + parent Row Gap: 1 => balanced 2-cell margin on both sides
			if p.Compact {
				gapAfter = 1
				gapBeforeRight = 0
			}
			waveProps := component.Props{
				ID:            "composer-activity-wave",
				Label:         "Agent active",
				Position:      style.PositionAbsolute,
				Left:          style.Cells(text.Width(placeholder) + gapAfter),
				Right:         style.Cells(gapBeforeRight),
				Bottom:        style.Zero,
				Height:        style.Cells(1),
				PointerEvents: style.PointerNone,
				Ornament:      style.On,
			}
			waveCanvas = component.Canvas(component.CanvasProps{
				Props:  waveProps,
				Deps:   state.On(p.Phase, t.Scheme, int(energy*20)),
				Cells:  func(b *graphics.Buffer) { theme.DrawActivityWaveBraille(b, t, simPhase, energy) },
				Pixels: func(fb *graphics.Framebuffer) { theme.DrawActivityWavePixels(fb, t, simPhase, energy) },
			})
		} else if !p.Compact {
			// While typing on wide terminals, dock a sleek 10-cell wave beside the context meter without colliding with text.
			waveCanvas = component.Canvas(component.CanvasProps{
				Props: component.Props{
					ID:         "composer-activity-wave",
					Label:      "Agent active",
					Width:      style.Cells(10),
					Height:     style.Cells(1),
					FlexShrink: style.Off,
					Ornament:   style.On,
				},
				Deps:   state.On(p.Phase, t.Scheme, int(energy*20)),
				Cells:  func(b *graphics.Buffer) { theme.DrawActivityWaveBraille(b, t, simPhase, energy) },
				Pixels: func(fb *graphics.Framebuffer) { theme.DrawActivityWavePixels(fb, t, simPhase, energy) },
			})
		}
	}

	inputArea := component.TextArea(component.TextAreaProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "chat-composer",
					Material:  style.Plain,
					FlexGrow:  1,
					FlexBasis: style.Zero,
					MinWidth:  style.Zero,
				},
				Value: p.Value,
			},
			Placeholder: placeholder,
			OnSubmit: func(val string) {
				if p.OnSubmit != nil {
					p.OnSubmit(val)
				}
			},
		},
		Rows:           1,
		MaxRows:        5,
		SubmitOnEnter:  true,
		ExternalEditor: true,
	})

	var leftSlot element.Node = inputArea
	if waveCanvas != nil && emptyInput {
		leftSlot = component.Row(component.Props{
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			Overflow:  style.OverflowHidden,
		}, inputArea, waveCanvas)
	}

	items := []element.Node{leftSlot}
	if waveCanvas != nil && !emptyInput {
		items = append(items, waveCanvas)
	}

	if p.Session.ContextMax > 0 {
		ctxTxt := formatTokens(p.Session.ContextUse) + " / " + formatTokens(p.Session.ContextMax)
		items = append(items, component.Text(ctxTxt, style.Style{
			FG:         t.FGSecondary,
			TextWrap:   style.WrapNone,
			FlexShrink: style.Off,
		}))
	}

	if p.Session.Busy {
		items = append(items, component.Box(component.Props{
			ID:         "composer-stop",
			Label:      "Stop",
			Tooltip:    "Stop response (Esc)",
			Role:       "button",
			TabIndex:   -1,
			Padding:    style.Edges{Left: 1},
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         theme.Crimson(t),
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				style.Pressed: {Ink: style.Ink{FG: t.Danger}},
			},
			OnClick: func(*event.MouseEvent) {
				if p.OnStop != nil {
					p.OnStop()
				}
			},
		}, component.Text("■", style.Style{TextWrap: style.WrapNone})))
	}

	return component.Row(component.Props{
		Width:      style.Full,
		FlexShrink: style.Off,
		Material:   surf.Material,
		Elevation:  surf.Elevation,
		Border:     style.Border{Frame: style.FramePad},
		Padding:    style.XY(1, 0),
		AlignItems: style.End,
		Gap:        1,
		MouseShape: style.MouseShapeText,
		When: style.When{
			style.Hovered:                     rest,
			style.Pressed:                     rest,
			style.FocusWithin:                 focused,
			style.FocusWithin | style.Hovered: focused,
		},
	}, items...)
}

func composerPlaceholder(p ComposerProps) string {
	if !p.Shell.Connected {
		return "Connecting..."
	}
	if p.Shell.Paused {
		if r := strings.TrimSpace(p.Shell.PauseReason); r != "" && len(r) <= 48 {
			return "Paused · " + r
		}
		return "Paused"
	}

	var parts []string
	prov := p.Session.Provider
	mdl := p.Session.Model
	if mdl == "" {
		prov = p.Shell.PrimaryProvider
		mdl = p.Shell.PrimaryModel
	}
	if prov != "" && mdl != "" && !strings.Contains(mdl, "/") {
		parts = append(parts, prov+"/"+mdl)
	} else if mdl != "" {
		parts = append(parts, mdl)
	}

	if p.Session.Effort != "" {
		parts = append(parts, p.Session.Effort)
	}
	if p.Session.Speed != "" {
		parts = append(parts, p.Session.Speed)
	}
	if p.Session.Yolo {
		parts = append(parts, "yolo")
	}

	if len(parts) == 0 {
		return "No model configured"
	}
	return strings.Join(parts, " · ")
}

// computeActivityEnergy derives a normalized [0.45..1.0] activity energy score from live streaming,
// active tools, running subagents, reasoning, and voice input so the full-width ice wave responds to real activity.
func computeActivityEnergy(p ComposerProps) float64 {
	energy := 0.52

	draftTextLen := p.Session.DraftTextLen
	draftReasonLen := p.Session.DraftReasonLen
	activeTools := p.Session.ActiveTools
	runningSubs := p.Session.RunningSubagents
	if tr := p.Session.Transcript; tr != nil {
		if draftTextLen == 0 && draftReasonLen == 0 {
			dt, dr := tr.Draft()
			draftTextLen = len(dt)
			draftReasonLen = len(dr)
		}
		if activeTools == 0 {
			activeTools = len(tr.Progress())
		}
		if runningSubs == 0 {
			for _, s := range tr.Subagents() {
				switch s.GetStatus() {
				case "", "running", "queued":
					runningSubs++
				}
			}
		}
	}

	if draftReasonLen > 0 {
		energy = math.Max(energy, 0.70)
	}
	if activeTools > 0 || runningSubs > 0 {
		boost := 0.78 + 0.05*float64(min(4, activeTools+runningSubs))
		energy = math.Max(energy, boost)
	}
	if draftTextLen > 0 {
		energy = math.Max(energy, 0.92)
	}
	if !p.Session.LastActivityAt.IsZero() && time.Since(p.Session.LastActivityAt) < 900*time.Millisecond {
		energy = math.Max(energy, 0.95)
	}
	if p.Voice.Active && len(p.Voice.Energy) > 0 {
		var sum float64
		for _, v := range p.Voice.Energy {
			sum += v
		}
		vEnergy := 0.48 + 0.52*(sum/float64(len(p.Voice.Energy)))
		energy = math.Max(energy, vEnergy)
	}
	return math.Max(0.45, math.Min(1.0, energy))
}
