package speak

import (
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestSpoken reads Markdown as words.
func TestSpoken(t *testing.T) {
	for given, want := range map[string]string{
		"# The plan\n\nDo **this** and *that*, see [the guide](https://example.com/a).": "The plan.\n\nDo this and that, see the guide.",
		"- first\n- [ ] second `x_y_z`\n3. third!":                                      "first.\nsecond x_y_z.\nthird!",
		"Before\n```go\nfunc main() {}\n```\nAfter":                                     "Before\nAfter",
		"| Name | Age |\n| --- | ---: |\n| Ada | 36 |":                                  "Name, Age.\n\nAda, 36.",
		"> quoted ~~old~~ &amp; __new__":                                                "quoted old & new",
		"snake_case_name and 2 * 3 * 4 stay":                                            "snake_case_name and 2 * 3 * 4 stay",
		"![A cat](cat.png) Look: <https://example.com>":                                 "A cat Look:",
		"```\nonly code\n```":                                                           "",
	} {
		if got := spoken(given); got != want {
			t.Errorf("spoken(%q) = %q, want %q", given, got, want)
		}
	}
}

// TestSpaced keeps dictated words apart from the words around the caret.
func TestSpaced(t *testing.T) {
	for _, one := range []struct {
		draft string
		caret int
		want  string
	}{{"", 0, "new"}, {"old", 3, " new"}, {"old ", 4, "new"}, {"old", 0, "new "}, {"a b", 1, " new"}, {"é", 99, " new"}} {
		if got := spaced(one.draft, one.caret, "new"); got != one.want {
			t.Errorf("spaced(%q, %d) = %q, want %q", one.draft, one.caret, got, one.want)
		}
	}
}

// TestEndings puts each reason of the server into words, and tells an end that needs the person from one that does not.
func TestEndings(t *testing.T) {
	for _, one := range []struct {
		now   told
		voice link.Voice
		text  string
		plain bool
	}{
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_STOPPED}}, link.Voice{}, "It was stopped from another window or by the server.", true},
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_STOP_PHRASE, Said: "enough"}}, link.Voice{}, "It heard the stop phrase \"enough\".", true},
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_SILENT}}, link.Voice{}, "Nothing was said for a while.", true},
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_REPLACED}}, link.Voice{}, "Another window took the conversation over.", true},
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_REFUSED}, need: &speechv1.Install{Program: "ffmpeg", About: "ffmpeg, 80 MB: Converts audio for speech"}},
			link.Voice{}, "Voice ended, because it needs ffmpeg (converts audio for speech), which was not installed.", false},
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_FAILED, Error: "The recognizer broke."}}, link.Voice{}, "The recognizer broke.", false},
		{told{ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_UNAVAILABLE, Error: "The wake word cannot listen."}}, link.Voice{}, "The wake word cannot listen.", false},
		{told{}, link.Voice{Err: "The microphone was unplugged."}, "The microphone was unplugged.", false},
		{told{}, link.Voice{}, "The server ended it without saying why.", true},
	} {
		if text, plain := one.now.ending(one.voice); text != one.text || plain != one.plain {
			t.Errorf("An end for %v reads %q, %v.", one.now.ended, text, plain)
		}
	}
}

// TestWritten says how a dictation went that left no text.
func TestWritten(t *testing.T) {
	for _, one := range []struct {
		got  *speechv1.Transcript
		text string
		ok   bool
	}{
		{&speechv1.Transcript{Success: true, Text: "words"}, "", true},
		{&speechv1.Transcript{Error: "cancelled"}, "", true},
		{&speechv1.Transcript{Echo: true}, "Only the speaker was heard, so nothing was written.", true},
		{&speechv1.Transcript{Filtered: true}, "What was heard sounded like noise, so nothing was written.", true},
		{&speechv1.Transcript{NoSpeech: true}, "No speech was heard, so nothing was written.", true},
		{&speechv1.Transcript{Error: "the service is down"}, "The service is down.", false},
		{&speechv1.Transcript{Install: &speechv1.Install{Program: "ffmpeg"}}, "Writing by voice needs ffmpeg, which was not installed.\nInstall it with /programs install ffmpeg.", false},
		{&speechv1.Transcript{Success: true, Text: "words", Install: &speechv1.Install{Program: "ffmpeg"}}, "This was written down without ffmpeg, which was not installed.\nInstall it with /programs install ffmpeg.", true},
	} {
		if out := written(one.got); out.Text() != one.text || out.OK() != one.ok {
			t.Errorf("A dictation that ended as %v reads %q, %v.", one.got, out.Text(), out.OK())
		}
	}
}

// TestKeyOfTheTerminal names the way to talk that the terminal allows: only some tell when a key is let go.
func TestKeyOfTheTerminal(t *testing.T) {
	d := desk{voice: link.Voice{On: true, Trigger: link.PushToTalk, Stage: speechv1.VoiceStage_VOICE_STAGE_IDLE}}
	do := func(func(*icebath.Conversation) error) func() { return func() {} }
	for holds, want := range map[bool]string{true: "Hold Alt W to talk", false: "Press Alt W to talk, and again to send"} {
		if s := d.talking(told{}, false, holds, func() {}, do); s.about != want {
			t.Errorf("A terminal that tells releases (%v) reads %q.", holds, s.about)
		}
	}
}

// TestOffered keeps a device that was picked in the list while it is not connected, and names the system's own choice.
func TestOffered(t *testing.T) {
	all := offered([]icebath.AudioDevice{{Name: "Desk", Value: "Desk", Default: true}, {Name: "Headset", Value: "Headset, ALSA"}}, "Old one")
	var labels []string
	for _, one := range all {
		labels = append(labels, one.Label+"="+one.Value)
	}
	if got := strings.Join(labels, "|"); got != "The system's default (Desk)=|Desk=Desk|Headset, ALSA=Headset, ALSA|Old one (not connected)=Old one" {
		t.Errorf("The devices are offered as %s", got)
	}
}

// TestTail keeps the newest words, since a person watches whether what they say arrives.
func TestTail(t *testing.T) {
	for _, one := range []struct {
		width int
		want  string
	}{{40, "what is the capital of France"}, {29, "what is the capital of France"}, {22, "... capital of France"}, {10, "... France"}, {3, "France"}} {
		if got := tail("what is the  capital of France", one.width); got != one.want {
			t.Errorf("tail at %d is %q, want %q", one.width, got, one.want)
		}
	}
}
