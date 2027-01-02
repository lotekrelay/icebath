package chat

import (
	"math"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// HasModel reports whether either the active session or profile has a configured model.
func HasModel(shell rt.ShellSnapshot, sess rt.SessionSnapshot) bool {
	return sess.Model != "" || shell.PrimaryModel != ""
}

// ComposerProps configures the chat composer strictly obeying Matrix Guide + user rules:
// - Single seamless FramePad recessed well (3 rows tall on 1 line, auto-grows up to 8 lines).
// - Placeholder reflects the live agent config/mode (never static "Ask anything...").
// - Inline animated water/ice braille breathing/flowing wave right beside the live agent state during activity
//   (gliding cleanly to the right cluster while typing so it never collides with user text) + context usage + inline "■" stop icon.
// - NOTHING rendered below the chat input.
type ComposerProps struct {
	Value                 state.Binding[string]
	Shell                 rt.ShellSnapshot
	Session               rt.SessionSnapshot
	Voice                 rt.VoiceSnapshot
	Phase                 int
	Compact               bool
	DockRef               *state.RefObject[*element.Host]
	SessionsOpen          bool
	OnToggleSess          func()
	ModelsOpen            bool
	OnToggleModels        func()
	OnOpenFiles           func()
	OnSubmit              func(string)
	OnStop                func()
	OnOpenContext         func()
	OnOpenSessionSettings func()
	OnRoute               func(nav.Route)
	Compose               ComposeProps
}

type composerArgs struct {
	Theme style.Theme
	Props ComposerProps
}

// Composer renders the clean full-width input well as the bottom-most element of Chat.
func Composer(t style.Theme, p ComposerProps) *element.Element {
	return composerComp(composerArgs{Theme: t, Props: p})
}

var composerComp = component.New(func(c *state.Ctx, args composerArgs) element.Node {
	t, p := args.Theme, args.Props
	sessHint := keys.Hint(c, keys.CmdSessions)
	modelsHint := keys.Hint(c, keys.CmdModels)
	stopHint := keys.Hint(c, keys.CmdBack)
	surf := style.Surface{Material: style.Panel, Elevation: -1}
	restBG, restFG, _ := t.Paint(surf, 0)
	rest := style.Style{Ink: style.Ink{BG: restBG, FG: restFG}}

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

	readOnly := p.Session.ReadOnly()
	submit := func(val string) {
		if readOnly {
			return
		}
		if id := p.Compose.EditingID; id != "" && p.Compose.OnEditSave != nil {
			p.Compose.OnEditSave(id, val)
			return
		}
		if p.OnSubmit != nil {
			var staged []*agentv1.Staged
			if p.Session.Transcript != nil {
				staged = p.Session.Transcript.Attached().GetStaged()
			}
			p.OnSubmit(submitText(val, staged))
		}
	}
	maxRows := 8
	if p.Compact {
		maxRows = 4
	}
	inputArea := composerField(composerFieldProps{Value: p.Value, DockRef: p.DockRef, Commands: p.Shell.SlashCommands, Compose: p.Compose, OnSubmit: submit, Area: component.TextAreaProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "chat-composer",
					Material:  style.Plain,
					AutoFocus: true,
					Disabled:  readOnly,
					FlexGrow:  1,
					FlexBasis: style.Zero,
					MinWidth:  style.Zero,
				},
				Value: p.Value,
			},
			Placeholder: placeholder,
			OnSubmit:    submit,
		},
		Rows:           1,
		MaxRows:        maxRows,
		SubmitOnEnter:  true,
		ExternalEditor: true,
	}})

	// Always keep inputArea permanently mounted at slot 0 of Row so toggling waveCanvas never remounts TextArea or drops focus.
	var overlayWave element.Node
	if waveCanvas != nil && emptyInput {
		overlayWave = waveCanvas
	}
	leftSlot := component.Row(component.Props{
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		Overflow:  style.OverflowHidden,
	}, inputArea, overlayWave)

	var leftRail []element.Node
	if p.OnToggleSess != nil {
		sessFG := t.FGSecondary
		sessTip := "Show sessions"
		if p.SessionsOpen {
			sessFG = t.Primary
			sessTip = "Hide sessions"
		}
		sessText := "◧ Sessions"
		if p.Compact {
			sessText = "◧"
		}
		leftRail = append(leftRail, component.Box(component.Props{
			ID:         "chat-sessions-toggle",
			Label:      sessTip,
			Tooltip:    sessTip,
			Shortcut:   sessHint,
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         sessFG,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				style.Pressed: {Ink: style.Ink{FG: t.Primary}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnToggleSess()
			},
		}, component.Text(sessText, style.Style{TextWrap: style.WrapNone})))
	}
	if p.OnOpenFiles != nil && !readOnly {
		filesText := "+ Files"
		if p.Compact {
			filesText = "+"
		}
		leftRail = append(leftRail, component.Box(component.Props{
			ID:         "chat-files-btn",
			Label:      "Files and attachments",
			Tooltip:    "Browse workspace files, attach, or paste image",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				style.Pressed: {Ink: style.Ink{FG: t.Primary}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnOpenFiles()
			},
		}, component.Text(filesText, style.Style{TextWrap: style.WrapNone})))
	}

	var rightRail []element.Node
	if waveCanvas != nil && !emptyInput {
		rightRail = append(rightRail, waveCanvas)
	}
	if p.Session.Yolo && !p.Compact {
		rightRail = append(rightRail, component.Text("Auto-approve", style.Style{
			FG:         t.Warning,
			TextWrap:   style.WrapNone,
			FlexShrink: style.Off,
		}))
	}
	if !p.Compact && !readOnly {
		if chip, fullModel := activeModelChip(p); chip != "" {
			tip := "Session model, effort, and controls"
			if fullModel != "" {
				tip = fullModel + " · " + tip
			}
			rightRail = append(rightRail, component.Box(component.Props{
				ID:         "composer-model-chip",
				Label:      chip,
				Tooltip:    tip,
				Role:       "button",
				TabIndex:   -1,
				MaxWidth:   style.Cells(36),
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				},
				OnClick: func(*event.MouseEvent) {
					if p.OnOpenSessionSettings != nil {
						p.OnOpenSessionSettings()
					}
				},
			}, component.Text(chip, style.Style{TextWrap: style.WrapTruncate})))
		}
	}
	if p.Session.ContextMax > 0 {
		ctxTxt := formatTokens(p.Session.ContextUse) + " / " + formatTokens(p.Session.ContextMax)
		rightRail = append(rightRail, component.Box(component.Props{
			ID:         "composer-context",
			Label:      "Context usage " + ctxTxt,
			Tooltip:    "Open context usage",
			Role:       "button",
			TabIndex:   -1,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) {
				if p.OnOpenContext != nil {
					p.OnOpenContext()
				}
			},
		}, component.Text(ctxTxt, style.Style{TextWrap: style.WrapNone})))
	}
	if p.Session.Busy {
		stopLabel := "■ Stop"
		if p.Compact {
			stopLabel = "■"
		}
		rightRail = append(rightRail, component.Box(component.Props{
			ID:         "composer-stop",
			Label:      "Stop",
			Tooltip:    "Stop response",
			Shortcut:   stopHint,
			Role:       "button",
			TabIndex:   -1,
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
		}, component.Text(stopLabel, style.Style{TextWrap: style.WrapNone})))
	} else if p.Shell.Connected && !HasModel(p.Shell, p.Session) && p.OnRoute != nil {
		cfgLabel := "Configure model →"
		if p.Compact {
			cfgLabel = "Configure →"
		}
		rightRail = append(rightRail, component.Box(component.Props{
			ID:         "composer-configure-model",
			Label:      "Configure model",
			Tooltip:    "Open Settings / Integrations / Providers",
			Role:       "button",
			TabIndex:   -1,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnRoute(nav.SettingsRoute(nav.SettingsIntegrations, "providers", "providers", ""))
			},
		}, component.Text(cfgLabel, style.Style{TextWrap: style.WrapNone})))
	}
	if p.OnToggleModels != nil {
		mdlFG := t.FGSecondary
		mdlTip := "Show models"
		if p.ModelsOpen {
			mdlFG = t.Primary
			mdlTip = "Hide models"
		}
		mdlText := "Models ◨"
		if p.Compact {
			mdlText = "◨"
		}
		rightRail = append(rightRail, component.Box(component.Props{
			ID:         "chat-models-toggle",
			Label:      mdlTip,
			Tooltip:    mdlTip,
			Shortcut:   modelsHint,
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         mdlFG,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				style.Pressed: {Ink: style.Ink{FG: t.Primary}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnToggleModels()
			},
		}, component.Text(mdlText, style.Style{TextWrap: style.WrapNone})))
	}

	barPadX := style.Cells(2)
	if p.Compact {
		barPadX = style.Cells(1)
	}

	var rail element.Node
	if len(leftRail) > 0 || len(rightRail) > 0 {
		railGap := style.Cells(2)
		if p.Compact {
			railGap = style.Cells(1)
		}
		var leftNode element.Node
		if len(leftRail) > 0 {
			leftNode = component.Row(component.Props{Gap: railGap, AlignItems: style.Center, FlexShrink: style.Off}, leftRail...)
		} else {
			leftNode = component.Box(component.Props{Width: style.Zero})
		}
		railBG := style.Mix(t.BG, restBG, 0.35)
		railHair := style.Mix(t.Border, t.BG, 0.25)
		railLock := style.Style{Ink: style.Ink{BG: railBG}}
		rail = component.Row(component.Props{
			ID:             "chat-composer-rail",
			Width:          style.Full,
			BG:             railBG,
			Border:         style.Border{Frame: style.FrameHairline, Sides: style.Top, Color: railHair},
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Padding:        style.Edges{Left: barPadX, Right: barPadX},
			FlexShrink:     style.Off,
			When: style.When{
				style.Hovered:                     railLock,
				style.Pressed:                     railLock,
				style.FocusWithin:                 railLock,
				style.FocusWithin | style.Hovered: railLock,
			},
		},
			leftNode,
			component.Row(component.Props{Gap: railGap, AlignItems: style.Center, FlexShrink: style.Off}, rightRail...),
		)
	}

	bar := component.Row(component.Props{
		Width:      style.Full,
		FlexShrink: style.Off,
		Material:   surf.Material,
		Elevation:  surf.Elevation,
		Border:     style.Border{Frame: style.FrameNone},
		Padding:    style.Edges{Top: 1, Bottom: 1, Left: barPadX, Right: barPadX},
		AlignItems: style.End,
		MouseShape: style.MouseShapeText,
		When: style.When{
			style.Hovered:                     rest,
			style.Pressed:                     rest,
			style.FocusWithin:                 rest,
			style.FocusWithin | style.Hovered: rest,
		},
	}, leftSlot)

	return component.Col(component.Props{
		Width:      style.Full,
		Gap:        0,
		FlexShrink: style.Off,
	}, rail, bar)
})

func composerPlaceholder(p ComposerProps) string {
	if !p.Shell.Connected {
		return "Connecting..."
	}
	if p.Session.ReadOnly() {
		return "Read-only session — clone to send messages"
	}
	if p.Shell.Paused {
		if r := strings.TrimSpace(p.Shell.PauseReason); r != "" && len(r) <= 48 {
			return "Paused · " + r
		}
		return "Paused"
	}

	if !HasModel(p.Shell, p.Session) {
		return "No model configured"
	}
	if p.Compact {
		return "Message..."
	}
	return "Message... (/ commands, @ files, ! shell)"
}

func activeModelChip(p ComposerProps) (label, full string) {
	prov := p.Session.Provider
	mdl := p.Session.Model
	if mdl == "" {
		prov = p.Shell.PrimaryProvider
		mdl = p.Shell.PrimaryModel
	}
	if mdl == "" {
		return "", ""
	}
	full = mdl
	if prov != "" && !strings.Contains(full, "/") {
		full = prov + "/" + full
	}
	short := mdl
	if idx := strings.LastIndex(short, "/"); idx >= 0 && idx+1 < len(short) {
		short = short[idx+1:]
	}
	parts := []string{short}
	if p.Session.Effort != "" {
		parts = append(parts, p.Session.Effort)
	}
	if p.Session.Speed != "" {
		parts = append(parts, p.Session.Speed)
	}
	return strings.Join(parts, " · "), full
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
