package voice

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// front shows the page opened last with its dialogs on top, like the program does.
var front = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var wide = style.Size{W: 100, H: 34}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	if !env.Open(view, arg) {
		t.Fatalf("there is no view %q", view)
	}
	return window{Harness: kittest.Mount(t, env, front(), size), t: t, env: env}
}

// see waits until a text is on the screen and advances the view's clock meanwhile.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is no longer on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label, after any toasts that could cover it have disappeared.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types a text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// deaf turns transcription off, so that no conversation can start and no microphone opens, regardless of what this computer has
// installed.
func deaf(t *testing.T, env *kit.Env) {
	t.Helper()
	if err := (desk{env: env}).set(context.Background(), "", keyHear, false); err != nil {
		t.Fatal(err)
	}
}

func TestTalkIsRefusedWithoutARecognizer(t *testing.T) {
	env := kittest.Start(t, Views()...)
	deaf(t, env)
	w := open(t, env, "voice", "", wide)
	w.see("Understands you with")
	w.see("Your first words start a new session")
	w.print()
	// No wake-word engine is installed, so the server refuses to open the conversation.
	w.Press("w")
	w.gone("Opening the conversation")
	now := rigOf(env).talking.Get()
	if now.failed == "" || now.on {
		t.Fatalf("a conversation with a wake word started without an engine: %+v", now)
	}
	w.print()

	// Push to talk opens because its microphone opens only when the user talks. The view shows what is missing.
	w.Press("p")
	w.see("Ready to listen")
	w.see("The server cannot understand you yet")
	w.print()
	w.Press("i")
	w.see("Talk mode")
	w.Press("esc")
	w.gone("Talk mode")
	w.Press("e")
	w.see("The last conversation")
	w.see("The conversation ended.")
	w.print()

	// The next conversation can override the settings.
	w.Press("o")
	w.see("Options for the next conversations")
	w.print()
	w.press("Apply")
	w.gone("Options for the next conversations")
	w.Press("f")
	w.see("Loudness that counts as speech")
	w.print()
	w.write("Loudness that counts as speech", "300")
	w.Press("enter")
	w.gone("Loudness that counts as speech")
	w.see("Custom")
	w.Press("n")
	w.see("Single requests")
	w.Press("esc")
	w.gone("For a proxy")

	// The server reports a changed setting back to the view.
	w.Press("a")
	w.see("aloud")
}

func TestDictation(t *testing.T) {
	env := kittest.Start(t, Views()...)
	deaf(t, env)
	sent := make(chan string, 1)
	env.Bind(kit.Hooks{Send: func(text string) { sent <- text }})
	w := open(t, env, "voice", "dictate", wide)
	w.see("Listens to")
	w.Press("d")
	w.gone("Opening the microphone")
	if now := rigOf(env).typing.Get(); now.problem == "" {
		t.Fatal("the dictation started without a recognizer")
	}
	w.print()
	w.write("Text", "Good morning")
	w.press("Send to the chat")
	if got := <-sent; got != "Good morning" {
		t.Fatalf("the chat got %q", got)
	}
	w.gone("Good morning")
}

func TestTranscribeAFile(t *testing.T) {
	env := kittest.Start(t, Views()...)
	d := desk{env: env}
	ctx := context.Background()
	if _, err := d.speech().AddProgram(ctx, &speechv1.AddProgramRequest{
		Kind: speechv1.Kind_KIND_RECOGNIZER, Name: "ears", Command: program(t, "hear", "echo buy milk and bread") + " {input_path}",
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.choose(ctx, speechv1.Kind_KIND_RECOGNIZER, "ears", func() {}); err != nil {
		t.Fatal(err)
	}
	// Half a second of a tone, in 16-bit mono PCM at 16 kHz.
	const samples = 8000
	wav := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, 36+2*samples)...)
	wav = append(wav, "WAVEfmt "...)
	for _, n := range []uint32{16, 1 | 1<<16, 16000, 32000, 2 | 16<<16} {
		wav = binary.LittleEndian.AppendUint32(wav, n)
	}
	wav = binary.LittleEndian.AppendUint32(append(wav, "data"...), 2*samples)
	for i := range samples {
		wav = binary.LittleEndian.AppendUint16(wav, uint16(int16(12000-24000*(i/10%2))))
	}
	if err := os.WriteFile(filepath.Join(env.Folder, "note.wav"), wav, 0o644); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "voice", "dictate", wide)
	w.see("Listens to")
	w.Press("f")
	w.see("note.wav")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.print()
	w.press("Choose")
	w.see("The words were added")
	w.print()
	w.press("Close")
	w.gone("The words were added")
	w.see("buy milk and bread")
	w.print()
}

func TestServices(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "voice", "speech", wide)
	w.see("Use automatic")
	w.see("KittenTTS")
	w.Click(w.Get(utility.Query{Role: "row", Text: "KittenTTS"}))
	w.see("Packages")
	w.print()
	w.Press("c")
	w.see("KittenML/kitten-tts-nano-0.8-fp32")
	w.Press("tab")
	w.Type("fp32")
	w.gone("micro-0.8")
	w.print()
	// Enter moves from the search field to the list, and in the list it picks the value.
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.gone("fp32 60 MB")
	w.Advance(20 * time.Second)
	w.see("kitten-tts-nano")
	w.print()
}

// program writes a script for a speech service to run.
func program(t *testing.T, name, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("this test's programs are shell scripts")
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrograms(t *testing.T) {
	env := kittest.Start(t, Views()...)
	path := program(t, "hear", "echo hello there")
	w := open(t, env, "voice", "recognition", wide)
	w.see("Turn transcription off")
	w.print()
	w.Press("n")
	w.see("Lowercase letters")
	w.write("Name", "my-ears")
	w.write("Command", path+" {input_path}")
	w.print()
	w.press("Add")
	w.gone("Lowercase letters")
	answer, err := (desk{env: env}).speech().Services(context.Background(), &speechv1.ServicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range answer.GetRecognizers() {
		found = found || s.GetName() == "my-ears" && s.GetProgram()
	}
	if !found {
		t.Fatal("the program was not added")
	}
	w.see("Your program")

	// The program's page can rename, use and remove the program.
	env.Push("my-ears", servicePage(servicePageProps{desk: desk{env: env}, kind: speechv1.Kind_KIND_RECOGNIZER, name: "my-ears"}))
	w.see("Command")
	w.print()
	w.Press("m")
	w.see("Rename my-ears")
	w.Type("-too")
	w.press("Rename")
	w.gone("Rename my-ears")
	w.see("Command")
	w.Press("a")
	w.see("In use")
	w.print()
	w.Advance(20 * time.Second)
	w.Press("d")
	w.see("Remove the program")
	w.Press("y")
	w.gone("Command")
}

// ear is a test microphone that hears a tone while loud is set and silence otherwise.
type ear struct {
	loud   atomic.Bool
	mu     sync.Mutex
	blocks chan []int16
	stop   chan struct{}
}

func (s *ear) Start(ctx context.Context) (<-chan []int16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blocks, s.stop = make(chan []int16), make(chan struct{})
	blocks, stop := s.blocks, s.stop
	go func() {
		defer close(blocks)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			// The server recognizes a loud tone as speech.
			block := make([]int16, 160)
			for i := range block {
				if s.loud.Load() {
					block[i] = int16(12000 - 24000*(i/10%2))
				}
			}
			select {
			case <-tick.C:
			case <-stop:
				return
			case <-ctx.Done():
				return
			}
			select {
			case blocks <- block:
			case <-stop:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	return blocks, nil
}

func (s *ear) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
	return nil
}

func (*ear) Live() bool { return true }
func (*ear) Err() error { return nil }

// mute is a test speaker that finishes playing everything immediately.
type mute struct {
	sounded func(time.Duration, bool, bool)
}

func (*mute) Tells() bool { return true }
func (m *mute) Clip(_ *speechv1.AudioFormat, sounded func(time.Duration, bool, bool)) error {
	m.sounded = sounded
	return nil
}
func (*mute) Write([]byte) error { return nil }
func (m *mute) End()             { m.sounded(time.Second, true, false) }
func (*mute) Cut()               {}

// TestFollow opens a conversation with a program that transcribes and a model that answers, and follows it in the view.
func TestFollow(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, func(kittest.Asked) kittest.Reply { return kittest.Reply{Text: "The sky is blue today."} })
	d := desk{env: env}
	ctx := context.Background()
	if _, err := d.speech().AddProgram(ctx, &speechv1.AddProgramRequest{
		Kind: speechv1.Kind_KIND_RECOGNIZER, Name: "ears", Command: program(t, "hear", "echo what color is the sky") + " {input_path}",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.speech().Choose(ctx, &speechv1.ChooseRequest{Kind: speechv1.Kind_KIND_RECOGNIZER, Service: "ears"}); err != nil {
		t.Fatal(err)
	}
	quiet, ear := false, &ear{}
	call, err := env.Client.PushToTalk(ctx, icebath.VoiceOptions{Source: ear, Sink: &mute{}, Speak: &quiet})
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	w := open(t, env, "voice", "open", wide)
	w.see("Ready to listen")
	w.see("Push to talk")
	w.print()
	w.Press("f")
	w.see("You are following this conversation")
	ear.loud.Store(true)
	if err := call.Press(); err != nil {
		t.Fatal(err)
	}
	w.see("Hearing you")
	ear.loud.Store(false)
	if err := call.Release(); err != nil {
		t.Fatal(err)
	}
	w.see("what color is the sky")
	w.see("The sky is blue today.")
	w.see("started a new session")
	w.see("Ready to listen")
	w.print()
	w.Press("p")
	w.see("Paused")
	w.Press("p")
	w.gone("Paused")
	w.Press("i")
	w.see("Stop phrases")
	w.print()
	w.Press("esc")
	w.gone("Stop phrases")
	w.Press("y")
	w.see("End with a stop phrase")
	w.Type("banana")
	w.Press("enter")
	w.see("is not a stop phrase")
	w.Advance(20 * time.Second)
	w.Press("e")
	w.see("End this voice conversation?")
	w.Press("y")
	w.see("The conversation ended.")
	w.print()
}

// TestFollowWithoutARecognizer checks that the view shows why the server cannot understand the user.
func TestFollowWithoutARecognizer(t *testing.T) {
	env := kittest.Start(t, Views()...)
	deaf(t, env)
	ear := &ear{}
	call, err := env.Client.PushToTalk(context.Background(), icebath.VoiceOptions{Source: ear, Sink: &mute{}})
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	w := open(t, env, "voice", "open", wide)
	w.see("Ready to listen")
	w.Press("f")
	w.see("You are following this conversation")
	ear.loud.Store(true)
	if err := call.Press(); err != nil {
		t.Fatal(err)
	}
	w.see("Hearing you")
	ear.loud.Store(false)
	if err := call.Release(); err != nil {
		t.Fatal(err)
	}
	w.see("Transcribe is off")
	w.print()
}

func TestTabs(t *testing.T) {
	env := kittest.Start(t, Views()...)
	for _, size := range []style.Size{wide, {W: 80, H: 24}} {
		w := open(t, env, "voice", "", size)
		w.see("Understands you with")
		w.print()
		w.tab("Dictation")
		w.see("Transcribe a file")
		w.print()
		w.tab("Services")
		w.see("Use automatic")
		w.print()
		w.tab("Live voice")
		w.see("Voice chats run")
		w.print()
		w.tab("Wake word")
		w.see("Who listens")
		w.print()
		w.tab("Server")
		w.see("Starts with the server")
		w.print()
		w.tab("Open")
		w.see("No voice conversation is open")
		w.print()
		w.tab("Sound")
		w.see("This computer")
		w.print()
		w.Unmount()
	}
}

func TestWakeWord(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "voice", "wake", style.Size{W: 110, H: 50})
	w.see("hey icebath")
	w.see("0.6")
	w.see("openWakeWord")
	w.print()
	w.Press("e")
	w.see("Say this to wake icebath up")
	w.write("Phrase", " now")
	w.press("Save")
	w.gone("Say this to wake icebath up")
	w.Advance(20 * time.Second)
	w.see("hey icebath now")
	w.print()

	// The engine is not installed, so the server refuses to listen before any microphone opens.
	w.Press("l")
	w.gone("Getting the wake-word engine ready")
	w.see("is not installed")
	if now := rigOf(env).waking.Get(); now.problem == "" || now.on {
		t.Fatalf("the listener started without an engine: %+v", now)
	}
	w.print()
}

func TestRoutes(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "voice", "speech", wide)
	w.see("Direct use")
	w.Press("i")
	w.see("Text to speech")
	w.print()
}

func TestMeetings(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "meet", "", wide)
	w.see("has not been in a call yet")
	w.see("Joins")
	w.print()
	w.tab("Transcript")
	w.see("There is no call with a transcript yet")
	w.tab("Calls")
	w.see("to send it to a call")
	w.Press("a")
	w.see("Call address")
	w.write("Call address", "https://example.com/nothing")
	w.print()
	w.Press("enter")
	w.see("Only Google Meet")
	w.print()
	w.Unmount()

	w = open(t, env, "meet", "join https://meet.google.com/abc-defg-hij speak for 30m", wide)
	w.see("abc-defg-hij")
	w.see("30m")
}

func TestSpotify(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "spotify", "", wide)
	w.see("Sign in to see and control what plays")
	w.print()
	w.Unmount()
	w = open(t, env, "spotify", "", style.Size{W: 80, H: 24})
	w.see("Sign in to see and control what plays")
}

// TestPad checks that the talk key listens while it is held, and from one tap to the next.
func TestPad(t *testing.T) {
	env := kittest.Start(t, Views()...)
	r := rigOf(env)
	r.talking.Set(talking{on: true, tale: tale{stage: speechv1.VoiceStage_VOICE_STAGE_IDLE}})
	h := kittest.Mount(t, env, component.New(func(c *state.Ctx, r *rig) element.Node {
		return pad(padProps{rig: r, now: state.Use(c, r.talking)})
	})(r), wide)
	pressed := func(want bool, when string) {
		t.Helper()
		if got := r.talking.Get().pressed; got != want {
			t.Fatalf("%s: pressed is %v, want %v", when, got, want)
		}
	}
	h.Press("space")
	pressed(true, "held down")
	time.Sleep(tapMost + 50*time.Millisecond)
	h.Release("space")
	pressed(false, "released after a while")
	h.Press("space")
	h.Release("space")
	pressed(true, "tapped")
	h.Press("space")
	h.Release("space")
	pressed(false, "tapped again")
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                {Tab: tabTalk, Part: partVoices},
		"speech":          {Tab: tabServices, Part: partVoices},
		"@work speaking":  {Profile: "work", Tab: tabServices, Part: partVoices},
		"recognition":     {Tab: tabServices, Part: partRecognizers},
		"live":            {Tab: tabServices, Part: partLive},
		"@work wake":      {Profile: "work", Tab: tabWake, Part: partVoices},
		"here":            {Tab: tabServer, Part: partVoices},
		"@work":           {Profile: "work", Tab: tabTalk, Part: partVoices},
		"something wrong": {Tab: tabTalk, Part: partVoices},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
	at := parseMeet("@studio join https://meet.google.com/a speak for 2h to telegram")
	if at.node != "studio" || at.join.GetUrl() != "https://meet.google.com/a" || at.join.GetMode() != "speak" ||
		at.join.GetDuration() != "2h" || at.join.GetDeliver() != "telegram" {
		t.Errorf("parseMeet = %+v, %s", at, kit.JSON(at.join))
	}
	if at := parseMeet("transcript 20"); at.tab != meetTranscript || at.last != 20 {
		t.Errorf("parseMeet = %+v", at)
	}
}

// TestTale checks how a conversation's lines show a reply that is spoken and then cut off.
func TestTale(t *testing.T) {
	now := tale{}
	for _, e := range []*speechv1.DuplexEvent{
		{Event: &speechv1.DuplexEvent_Transcribed{Transcribed: &speechv1.Transcribed{Text: "Tell me a story"}}},
		{Event: &speechv1.DuplexEvent_Reply{Reply: &speechv1.ReplyText{Reply: 1, Delta: "One. Two. Three."}}},
		{Event: &speechv1.DuplexEvent_Sentence{Sentence: &speechv1.ReplySentence{Index: 0, Text: "One.", Reply: 1}}},
		{Event: &speechv1.DuplexEvent_Sentence{Sentence: &speechv1.ReplySentence{Index: 1, Text: "Two.", Reply: 1}}},
		{Event: &speechv1.DuplexEvent_Sentence{Sentence: &speechv1.ReplySentence{Index: 2, Text: "Three.", Reply: 1}}},
		{Event: &speechv1.DuplexEvent_Cut{Cut: &speechv1.Cut{Sentence: 1, PlayedMs: 200, Heard: "One. Tw", Phase: speechv1.CutPhase_CUT_PHASE_PLAYBACK}}},
		{Event: &speechv1.DuplexEvent_Ended{Ended: &speechv1.VoiceEnded{Reason: speechv1.EndReason_END_REASON_STOP_PHRASE, Said: "stop"}}},
	} {
		before := len(now.lines)
		next := now.tell(e)
		if len(now.lines) != before {
			t.Fatal("tell changed its receiver")
		}
		now = next
	}
	var got []string
	for _, l := range now.lines {
		got = append(got, l.text+"|"+l.note)
	}
	want := []string{
		"Tell me a story|", "One.|", "Two.|cut off", "Three.|not spoken",
		"The reply was cut off because you talked over it. You heard: \"One. Tw\"|",
		"The conversation ended because of the stop phrase \"stop\".|",
	}
	if len(got) != len(want) {
		t.Fatalf("the lines are %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d is %q, want %q", i, got[i], want[i])
		}
	}
}
