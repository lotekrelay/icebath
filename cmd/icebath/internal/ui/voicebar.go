package ui

import (
	"cmp"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
)

// voiceProps configure the voice conversation row.
type voiceProps struct {
	app *core.App
}

// voiceBar draws one row over the message field while voice mode is active, showing status, live transcript, and controls.
var voiceBar = m.Component(func(c *m.Ctx, p voiceProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	voice := m.UseStore(c, p.app.Voice)
	if !voice.On() {
		return nil
	}
	held := handle.Capabilities().KittyKeyboard
	listening := voice.Stage == speechv1.VoiceStage_VOICE_STAGE_LISTENING || voice.Stage == speechv1.VoiceStage_VOICE_STAGE_HEARING
	says, tone, busy := "", core.ToneInfo, false
	switch {
	case voice.Starting:
		says, busy = w.T("Starting microphone..."), true
	case voice.Stage == speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		says = w.T("Say %s to start", cmp.Or(voice.Phrase, w.T("the wake phrase")))
	case listening:
		says, tone = w.T("Listening"), core.ToneGood
	case voice.Stage == speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING:
		says, busy = w.T("Transcribing..."), true
	case voice.Stage == speechv1.VoiceStage_VOICE_STAGE_THINKING:
		says, busy = w.T("Thinking"), true
	case voice.Stage == speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		says, tone = w.As("state", "Speaking"), core.ToneGood
	case voice.Stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		says, tone = w.T("Paused"), core.ToneWarn
	case voice.Mode == core.VoicePush && held:
		says = w.T("Hold space to talk")
	case voice.Mode == core.VoicePush:
		says = w.T("Press space to talk, then press again to stop")
	default:
		says = w.T("Ready")
	}
	var mark m.Node = kit.Dot(th, tone)
	if busy {
		mark = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	}
	hints := []kit.Hint{}
	switch {
	case voice.Stage == speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		hints = append(hints, kit.Hint{Key: "space", Does: w.T("interrupt"), Run: p.app.Hush})
	case voice.Mode == core.VoicePush && listening:
		hints = append(hints, kit.Hint{Key: "space", Does: w.T("stop talking"), Run: p.app.Release})
	case voice.Mode == core.VoicePush:
		hints = append(hints, kit.Hint{Key: "space", Does: w.T("talk"), Run: p.app.Press})
	}
	hints = append(hints, kit.Hint{Key: "esc", Does: w.T("end"), Run: p.app.StopVoice})
	heard := cmp.Or(voice.Hearing, voice.Said)
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(0, 1, 0, 1).GapAll(2)},
		m.Row(m.Props{Style: m.NewStyle().H(1).Fixed().GapAll(1)}, mark, m.Text(says, kit.Line().FGColor(th.FG))),
		m.Text(kit.OneLine(heard), kit.Line().FGColor(th.FGSecondary).Italic().Flex(1).MinW(0)),
		kit.Hints(th, hints...),
	)
})
