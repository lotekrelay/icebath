package voice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// dictating is the state of this program's dictation, with its text, which the user can edit.
type dictating struct {
	call    *icebath.Dictation
	opening bool
	on      bool   // The microphone is listening, or the last words are still being transcribed
	ending  bool   // The microphone is closed, and the last words are still being transcribed
	partial string // Words heard so far
	problem string // Why the last dictation did not produce any text
	text    string
}

// reading is the state of the text being read aloud.
type reading struct {
	call    *icebath.Speech
	opening bool
	on      bool
	problem string
}

// dictate starts a dictation.
func (r *rig) dictate(d desk) {
	if now := r.typing.Get(); now.opening || now.on {
		return
	}
	r.typing.Update(func(t dictating) dictating { t.opening, t.problem = true, ""; return t })
	set := r.setup.Get()
	go func() {
		call, err := r.env.Client.Dictate(r.env.Life(), icebath.DictationOptions{
			Profile: d.profile, Session: d.session(), Microphone: set.microphone.value, Endpoint: !set.endless, Events: r.dictated,
		})
		if err != nil {
			r.typing.Update(func(t dictating) dictating { t.opening, t.problem = false, kit.Said(err); return t })
			return
		}
		r.typing.Update(func(t dictating) dictating { t.call, t.opening, t.on = call, false, true; return t })
		<-call.Done()
		r.typing.Update(func(t dictating) dictating {
			t.on, t.ending, t.partial = false, false, ""
			if err := call.Err(); err != nil {
				t.problem = kit.Said(err)
			}
			return t
		})
	}()
}

// dictated handles a dictation event.
func (r *rig) dictated(h *speechv1.Heard) {
	r.typing.Update(func(t dictating) dictating {
		switch e := h.GetEvent().(type) {
		case *speechv1.Heard_Partial:
			t.partial = e.Partial
		case *speechv1.Heard_Ended:
			t.ending = true
		case *speechv1.Heard_Final:
			t.partial = ""
			t.text, t.problem = taken(t.text, e.Final)
		}
		return t
	})
}

// taken returns a text with a transcript's words appended, and a message to show if the transcript is empty.
func taken(text string, heard *speechv1.Transcript) (string, string) {
	switch {
	case heard.GetInstall().GetProgram() != "":
		return text, declined(heard.GetInstall())
	case heard.GetError() == "cancelled":
		return text, kit.T("The dictation was discarded.")
	case heard.GetError() != "":
		return text, heard.GetError()
	case heard.GetEcho():
		return text, kit.T("The microphone picked up the text being read aloud, so it was ignored.")
	case strings.TrimSpace(heard.GetText()) == "":
		return text, kit.T("No words were heard.")
	}
	if text != "" && !strings.HasSuffix(text, "\n") && !strings.HasSuffix(text, " ") {
		text += " "
	}
	return text + strings.TrimSpace(heard.GetText()), ""
}

// readAloud reads a text aloud on this computer's speaker.
func (r *rig) readAloud(d desk, text string) {
	if now := r.reading.Get(); now.opening || now.on || strings.TrimSpace(text) == "" {
		return
	}
	r.reading.Set(reading{opening: true})
	set := r.setup.Get()
	go func() {
		call, err := r.env.Client.ReadAloud(r.env.Life(), text, icebath.SpeechOptions{
			Profile: d.profile, Session: d.session(), Speaker: set.speaker.value, Whole: set.files,
		})
		if err != nil {
			r.reading.Set(reading{problem: kit.Said(err)})
			return
		}
		if typing := r.typing.Get(); typing.on {
			_ = typing.call.Speaking(text)
		}
		r.reading.Set(reading{call: call, on: true})
		<-call.Done()
		r.reading.Update(func(now reading) reading {
			if !now.on {
				return now
			}
			return reading{problem: kit.Said(call.Err())}
		})
	}()
}

// quiet stops reading aloud.
func (r *rig) quiet() {
	call := r.reading.Get().call
	r.reading.Set(reading{})
	if call != nil {
		r.ask(kit.T("Stop reading"), func() error { _ = call.Close(); return nil })
	}
}

// recordings lists the file extensions that can be transcribed.
var recordings = []string{".wav", ".mp3", ".m4a", ".aac", ".ogg", ".oga", ".opus", ".flac", ".webm", ".mp4", ".mpeg", ".mpga", ".amr", ".wma", ".aiff"}

// transcribe asks for a recording on this computer and transcribes it.
func (r *rig) transcribe(d desk) {
	title := kit.T("Transcribe a file")
	r.env.PickFile(kit.FilePick{Title: kit.T("Recording"), Extensions: recordings, Pick: func(_ context.Context, path string) error {
		audio, err := os.ReadFile(path)
		if err != nil {
			return errors.New(kit.T("The file %s could not be read.", path))
		}
		r.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
			log.Line(kit.T("%s, %s", filepath.Base(path), kit.Size(float64(len(audio)))))
			log.Progress(kit.T("Transcribing the recording"), 0, 0)
			heard, err := d.speech().Transcribe(ctx, &speechv1.TranscribeRequest{
				Profile: d.profile, Audio: audio, Format: strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."),
				Session: d.session(), Surface: kit.Surface, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			if heard.GetProvider() != "" {
				log.Quiet(kit.T("Transcribed by %s.", heard.GetProvider()))
			}
			if heard.GetSegments() > 1 {
				log.Quiet(kit.T("The recording was sent in %d pieces.", heard.GetSegments()))
			}
			var problem string
			r.typing.Update(func(t dictating) dictating { t.text, problem = taken(t.text, heard); return t })
			if problem != "" {
				log.Say(style.Warning, problem)
				return nil
			}
			log.Line("")
			log.Line(heard.GetText())
			log.Line("")
			log.Say(style.Success, kit.T("The words were added to the dictation."))
			return nil
		}})
		return nil
	}})
}

// dictateProps are the props of dictateTab.
type dictateProps struct {
	desk desk
	rig  *rig
}

// dictateTab transcribes the user's speech into a text that can be sent to the chat, copied to the clipboard or read aloud.
var dictateTab = component.New(func(c *state.Ctx, props dictateProps) element.Node {
	env, d, r := props.desk.env, props.desk, props.rig
	now := state.Use(c, r.typing)
	aloud := state.Use(c, r.reading)
	set := state.Use(c, r.setup)
	session := kit.UseSession(c)
	// The time read aloud updates twice a second.
	_, tick := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	state.UseInterval(c, 500*time.Millisecond, func() {
		if aloud.on {
			tick(struct{}{})
		}
	})
	write := func(text string) { r.typing.Update(func(t dictating) dictating { t.text = text; return t }) }

	start := kit.Action{Label: kit.T("Dictate"), Key: "d", Primary: true, Disabled: now.opening, Do: func() { r.dictate(d) }}
	if now.on {
		start = kit.Action{Label: kit.T("Done talking"), Key: "d", Primary: true, Disabled: now.ending, Do: func() {
			r.typing.Update(func(t dictating) dictating { t.ending = true; return t })
			r.ask(kit.T("Dictate"), now.call.End)
		}}
	}
	read := kit.Action{Label: kit.T("Read aloud"), Key: "r", Disabled: aloud.opening || now.text == "", Do: func() { r.readAloud(d, now.text) }}
	if aloud.on {
		read = kit.Action{Label: kit.T("Stop reading"), Key: "r", Tone: style.Danger, Do: r.quiet}
	}
	stops, files := kit.T("Keep listening until I stop it"), kit.T("Use whole audio files")
	if set.endless {
		stops = kit.T("End when I stop talking")
	}
	if set.files {
		files = kit.T("Stream the audio")
	}
	empty := strings.TrimSpace(now.text) == ""
	actions := []kit.Action{
		start,
		{Label: kit.T("Discard"), Key: "x", Hidden: !now.on, Do: func() { r.ask(kit.T("Discard"), now.call.Cancel) }},
		{Label: kit.T("Send to the chat"), Key: "s", Disabled: empty, Do: func() {
			env.Send(now.text)
			write("")
			env.Notify(style.Success, kit.T("Sent to the chat"), "")
		}},
		{Label: kit.T("Copy"), Key: "c", Disabled: empty, Do: func() { env.Copy(now.text) }},
		read,
		{Label: kit.T("Clear"), Key: "z", Disabled: now.text == "", Do: func() { write("") }},
		{Label: kit.T("Transcribe a file"), Key: "f", Do: func() { r.transcribe(d) }},
		{Label: stops, Key: "e", Do: func() { r.setup.Update(func(s setup) setup { s.endless = !s.endless; return s }) }},
		{Label: files, Key: "w", Do: func() { r.setup.Update(func(s setup) setup { s.files = !s.files; return s }) }},
		{Label: kit.T("Microphone"), Key: "m", Do: r.chooseMicrophone},
		{Label: kit.T("Speaker"), Key: "k", Do: r.chooseSpeaker},
	}

	var status, sounding element.Node
	switch {
	case now.opening:
		status = kit.Banner(style.Neutral, kit.T("Opening the microphone"))
	case now.ending:
		status = kit.Banner(style.Secondary, kit.T("Transcribing what you said"))
	case now.on:
		status = kit.Banner(style.Success, kit.Or(now.partial, kit.T("Listening. Say something.")))
	case now.problem != "":
		status = kit.Banner(style.Warning, now.problem)
	}
	switch {
	case aloud.opening:
		sounding = kit.Banner(style.Neutral, kit.T("Getting the voice ready"))
	case aloud.on:
		sounding = kit.Banner(style.Primary, kit.T("Reading aloud, %s so far", kit.Span(aloud.call.Played().Truncate(time.Second))))
	case aloud.problem != "":
		sounding = kit.Banner(style.Danger, aloud.problem)
	}
	microphone, speaker := set.devices()
	where := kit.T("\"Send to the chat\" starts a new session with this text.")
	if session.ID != "" {
		where = kit.T("\"Send to the chat\" sends this text to the session %s.", kit.Or(session.Title, session.ID))
	}
	return stack(toolbar(actions), status, sounding,
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
			component.TextArea(component.TextAreaProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{Label: kit.T("Text")}, Value: state.Bind(now.text, write), Hint: where,
					},
					Placeholder: kit.T("Your dictation appears here. You can also type or paste text and have it read aloud."),
				},
				Rows: 8, MaxRows: 30,
			})),
		kit.Quiet(kit.T("Listens to: %s. Plays on: %s.", microphone, speaker)),
	)
})
