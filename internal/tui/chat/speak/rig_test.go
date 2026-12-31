package speak_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/gorilla/websocket"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == wakeProgram {
		wakes()
		return
	}
	harness.Main(m)
}

// barred are the variables that leave the sound libraries no device to find: the configuration of ALSA is empty and the addresses of the
// sound servers lead nowhere.
var barred = map[string]string{"ALSA_CONFIG_PATH": "/dev/null", "ALSA_CONFIG_DIR": "/nonexistent", "PULSE_SERVER": "unix:/nonexistent/pulse",
	"PIPEWIRE_RUNTIME_DIR": "/nonexistent", "PIPEWIRE_REMOTE": "/nonexistent/pipewire", "JACK_NO_START_SERVER": "1", "JACK_DEFAULT_SERVER": "nonexistent"}

// bar shuts the sound system of this computer out of the test and of every program it starts. The libraries read the variables through
// C, so the test ends here, before anything could look for a device, unless C sees them too.
func bar(t *testing.T) {
	t.Helper()
	at, err := purego.Dlsym(purego.RTLD_DEFAULT, "getenv")
	if err != nil {
		t.Fatal("What the sound libraries see could not be checked: ", err)
	}
	var getenv func(string) string
	purego.RegisterFunc(&getenv, at)
	for name, value := range barred {
		t.Setenv(name, value)
		if got := getenv(name); got != value {
			t.Fatalf("The sound libraries see %s as %q, so they could find a device.", name, got)
		}
	}
}

// voice is the person's voice: a source that delivers silence until the test has it talk. It opens no device.
type voice struct {
	mu     sync.Mutex
	level  float64 // How loud the person is, 0 for silence.
	broken error
	opened int
	halt   chan struct{}
}

func (v *voice) Start(ctx context.Context) (<-chan []int16, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.opened++
	halt, out := make(chan struct{}), make(chan []int16, 4)
	v.halt = halt
	go func() {
		defer close(out)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for n := 0; ; n++ {
			select {
			case <-tick.C:
			case <-halt:
				return
			case <-ctx.Done():
				return
			}
			v.mu.Lock()
			level, broken := v.level, v.broken
			v.mu.Unlock()
			if broken != nil {
				return
			}
			block := make([]int16, 320)
			if level > 0 {
				for i := range block {
					block[i] = int16(level * math.Sin(float64(n*320+i)*2*math.Pi*220/16000))
				}
			}
			select {
			case out <- block:
			case <-halt:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (v *voice) Stop() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.halt != nil {
		close(v.halt)
		v.halt = nil
	}
	return nil
}

func (v *voice) Live() bool { return true }

func (v *voice) Err() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.broken
}

func (v *voice) talk(on bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.level = 0; on {
		v.level = 9000
	}
}

// wake says the wake phrase, which the scripted engine knows by how loud it is.
func (v *voice) wake() {
	v.mu.Lock()
	v.level = 30000
	v.mu.Unlock()
	time.Sleep(150 * time.Millisecond)
	v.talk(false)
}

func (v *voice) fail(err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.broken = err
}

func (v *voice) hears() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.halt != nil
}

// speaker is a sink that keeps what it is given. A clip sounds to its end once the test lets it. It opens no device.
type speaker struct {
	mu      sync.Mutex
	holds   bool // Clips wait for release.
	clips   int
	bytes   int
	cuts    int
	current func(time.Duration, bool, bool)
	waiting []func()
}

func (s *speaker) Tells() bool { return true }

func (s *speaker) Clip(_ *speechv1.AudioFormat, sounded func(time.Duration, bool, bool)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clips++
	s.current = sounded
	return nil
}

func (s *speaker) Write(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes += len(data)
	return nil
}

func (s *speaker) End() {
	s.mu.Lock()
	sounded := s.current
	s.current = nil
	over := func() {
		if sounded != nil {
			sounded(100*time.Millisecond, true, false)
		}
	}
	if s.holds {
		s.waiting = append(s.waiting, over)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	over()
}

func (s *speaker) Cut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cuts++
	s.waiting, s.current = nil, nil
}

func (s *speaker) hold(on bool) {
	s.mu.Lock()
	s.holds = on
	var all []func()
	if !on {
		all, s.waiting = s.waiting, nil
	}
	s.mu.Unlock()
	for _, over := range all {
		over()
	}
}

func (s *speaker) played() (clips, bytes, cuts int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clips, s.bytes, s.cuts
}

// service is a scripted speech service on loopback that speaks the OpenAI speech API, with streamed recognition over a WebSocket.
type service struct {
	url string

	mu    sync.Mutex
	hears []string      // What it hears in each recording, in turn. The last one stays.
	reads []string      // What it was asked to read.
	fails string        // It refuses recordings with this.
	stall chan struct{} // It answers no recording before this closes.
}

func newService(t *testing.T) *service {
	s := &service{hears: []string{"what is the capital of France"}}
	server := httptest.NewServer(s)
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	s.url = server.URL + "/v1"
	return s
}

func (s *service) hear(words ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hears = words
}

func (s *service) refuse(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails = why
}

// hold keeps every recording unanswered until the returned function runs.
func (s *service) hold() (release func()) {
	stall := make(chan struct{})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stall = stall
	return sync.OnceFunc(func() { close(stall) })
}

func (s *service) next() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	words := s.hears[0]
	if len(s.hears) > 1 {
		s.hears = s.hears[1:]
	}
	return words
}

func (s *service) read() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.reads, " ")
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/realtime"):
		s.stream(w, r)
	case strings.HasSuffix(r.URL.Path, "/audio/transcriptions"):
		_, _ = io.Copy(io.Discard, r.Body)
		s.mu.Lock()
		fails, stall := s.fails, s.stall
		s.mu.Unlock()
		if stall != nil {
			select {
			case <-stall:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if fails != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": fails, "type": "invalid_request_error"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"text": s.next()})
	case strings.HasSuffix(r.URL.Path, "/audio/speech"):
		var asked struct{ Input string }
		_ = json.NewDecoder(r.Body).Decode(&asked)
		s.mu.Lock()
		s.reads = append(s.reads, asked.Input)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "audio/pcm;rate=24000")
		_, _ = w.Write(make([]byte, 24000))
	case strings.HasSuffix(r.URL.Path, "/models"):
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"hear-1","object":"model"},{"id":"hear-live-1","object":"model"},{"id":"speak-1","object":"model"}]}`)
	default:
		http.NotFound(w, r)
	}
}

// stream hears one recording over a WebSocket, a word for each fifth of a second of it.
func (s *service) stream(w http.ResponseWriter, r *http.Request) {
	socket, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer socket.Close()
	var words []string
	heard, sent := 0, 0
	for {
		var message struct{ Type, Audio string }
		if socket.ReadJSON(&message) != nil {
			return
		}
		switch message.Type {
		case "input_audio_buffer.append":
			pcm, _ := base64.StdEncoding.DecodeString(message.Audio)
			if !slices.ContainsFunc(pcm, func(b byte) bool { return b != 0 }) {
				continue
			}
			if words == nil {
				words = strings.SplitAfter(s.next(), " ")
			}
			for heard += len(pcm); sent < len(words) && heard >= (sent+1)*24000*2/5; sent++ {
				_ = socket.WriteJSON(map[string]any{"type": "conversation.item.input_audio_transcription.delta", "delta": words[sent]})
			}
		case "input_audio_buffer.commit":
			_ = socket.WriteJSON(map[string]any{"type": "conversation.item.input_audio_transcription.completed", "transcript": strings.Join(words, "")})
			return
		}
	}
}

// set changes settings of the default profile.
func set(t *testing.T, conn link.Conn, settings map[string]string) {
	t.Helper()
	for key, value := range settings {
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(t.Context(), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
			t.Fatal(key, ": ", err)
		}
	}
}

// engines has the server hear and speak through the service, and end what is said after half a second of quiet.
func (s *service) engines(t *testing.T, conn link.Conn) {
	set(t, conn, map[string]string{"stt.openai.base_url": s.url, "stt.openai.model": "hear-1", "stt.streaming": "false",
		"tts.openai.base_url": s.url, "tts.openai.model": "speak-1", "tts.openai.voice": "calm", "voice.silence_duration": "0.5", "voice.speak_replies": "true", "voice.barge_in_grace_seconds": "0"})
	for _, kind := range []speechv1.Kind{speechv1.Kind_KIND_RECOGNIZER, speechv1.Kind_KIND_VOICE} {
		if _, err := speechv1connect.NewSpeechServiceClient(conn).Choose(t.Context(), &speechv1.ChooseRequest{Kind: kind, Service: "openai"}); err != nil {
			t.Fatal(err)
		}
	}
}

// shut keeps the server away from the sound devices of this computer whatever a test asks of it. The wake word hears a client's audio
// alone, and the lock that voice mode on the server's computer takes before it opens the microphone is taken.
func shut(t *testing.T, dir string, conn link.Conn) {
	t.Helper()
	set(t, conn, map[string]string{"wake_word.capture": "client"})
	path := filepath.Join(dir, "runtime", "voice-here.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal("The lock of voice mode on this computer could not be taken: ", err)
	}
	// The file stays open, and with it the lock, until the process ends.
	locks = append(locks, f)
}

var locks []*os.File

// rig is a window with voice in it.
type rig struct {
	*harness.Rig
	voice   *voice
	speaker *speaker
	service *service
	model   *harness.Model
	chat    *thread.Chat
	aloud   *speak.Aloud
	server  *link.Server // Where the window works.
	look    look
}

type options struct {
	size    style.Size
	light   bool
	taps    bool // The terminal does not tell when a key is released.
	silent  bool // The window gets no sound at all.
	bare    bool // The server has no engine set up.
	joins   bool // The window connects as the program does and may move to another server. Nothing is set up on the one it starts with.
	prepare func(conn link.Conn)
	devices func(speak.Sound) speak.Sound   // Gives the window devices to pick from.
	extra   func(c *state.Ctx) element.Node // Shows above the strip.
}

// look is a terminal a state is looked at in, and what its pictures are called.
type look struct {
	name  string
	size  style.Size
	light bool
}

// looks runs a test in a wide window. When pictures are taken it runs in a light one and in a small one as well, which otherwise draw what
// the tests of the panel and of dictation cover.
func looks(t *testing.T, run func(t *testing.T, as look)) {
	all := []look{{}}
	if os.Getenv("ICEBATH_SHOTS") != "" {
		all = append(all, look{name: "-light", light: true}, look{name: "-small", size: harness.Small})
	}
	for _, as := range all {
		t.Run("dark"+as.name, func(t *testing.T) { run(t, as) })
	}
}

// shot takes a picture of a state in the terminal the test runs in.
func (r *rig) shot(name string) { r.Shot(name + r.look.name) }

func start(t *testing.T, o options, as ...look) *rig {
	t.Helper()
	bar(t)
	r := &rig{voice: &voice{}, speaker: &speaker{}, service: newService(t), model: harness.NewModel(t), chat: &thread.Chat{}, aloud: &speak.Aloud{}, server: &link.Server{}}
	if len(as) > 0 {
		r.look, o.size, o.light = as[0], as[0].size, as[0].light
	}
	sound := speak.Through(r.voice, r.speaker)
	if o.devices != nil {
		sound = o.devices(sound)
	}
	if o.silent {
		sound = speak.Sound{}
	}
	body := component.View(func(c *state.Ctx) element.Node {
		chat, here := state.Use(c, thread.Current), state.Use(c, ui.Here)
		*r.chat, *r.aloud, *r.server = chat, speak.UseAloud(c), state.Use(c, state.Use(c, link.Current).Server())
		var panel element.Node
		if chat.Panel == thread.Voice {
			// The place gives each panel a trail of its own, whose item is what the panel shows.
			step := here.Open
			here.Item, here.Open = chat.About, func(key, name string) { step(string(thread.Voice)+" "+key, name) }
			panel = component.Col(ui.Filling(component.Props{Key: "voice", Label: "Voice", Role: "region"}), element.Provide(ui.Here, here, speak.Voice()))
		}
		replies := ""
		if now, has := chat.Now(); has {
			for _, e := range now.Entries() {
				if e.Message != nil {
					replies += e.Message.GetText() + "\n"
				}
			}
		}
		var extra element.Node
		if o.extra != nil {
			extra = o.extra(c)
		}
		field := component.TextAreaProps{}
		field.Ref, field.Label, field.AutoFocus = chat.Field, "Message", true
		field.Value = state.Bind(chat.Draft.Get().Text, func(text string) { chat.Draft.Set(thread.Draft{Text: text}) })
		field.OnKeyDown = func(ev *event.KeyEvent) {
			if ev.Matches("enter") {
				ev.PreventDefault()
				chat.Send(thread.Sending{Text: chat.Draft.Get().Text})
				chat.Draft.Set(thread.Draft{})
			}
		}
		return component.Col(component.Props{Style: ui.Fill},
			component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}), element.Activity(panel == nil || chat.Wide,
				component.Col(ui.Filling(component.Props{FlexGrow: 1.4}), component.Text(replies))), panel),
			extra, speak.Strip(), component.TextArea(field))
	})
	prepare := func(dir string, conn link.Conn) {
		shut(t, dir, conn)
		r.model.Connect(t, conn)
		if !o.bare {
			r.service.engines(t, conn)
		}
		if o.prepare != nil {
			o.prepare(conn)
		}
	}
	if o.joins {
		prepare = nil
	}
	r.Rig = harness.Start(t, harness.Options{Size: o.size, Light: o.light, Taps: o.taps, Joins: o.joins, Prepare: prepare, Places: []shell.Place{
		{ID: "chat", Title: "Chat", Letter: "c", Commands: func(c *state.Ctx, nav shell.Nav) []component.Command {
			return []component.Command{speak.Command(c, nav, sound)}
		}, Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
			View: func(v shell.Visit) element.Node {
				return thread.Page(v, func() element.Node { return speak.Provide(sound, body()) })
			}}}},
		{ID: "settings", Title: "Settings", Letter: "s", Pages: []shell.Page{{ID: "voice", Title: "Voice settings", View: func(shell.Visit) element.Node {
			return component.Text("The engines of voice are set up here.")
		}}}},
	}})
	return r
}

// conversations returns the open voice conversations of the server.
func (r *rig) conversations() []*speechv1.Conversation {
	r.T.Helper()
	all, err := speechv1connect.NewVoiceServiceClient(r.Conn).Conversations(r.T.Context(), &speechv1.ConversationsRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return all.GetConversations()
}

// says has the person say something for a moment and go quiet.
func (r *rig) says(d time.Duration) {
	r.voice.talk(true)
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		r.Advance(20 * time.Millisecond)
	}
	r.voice.talk(false)
}

// honest fails the test when the screen and the microphone keep disagreeing about whether it is open.
func (r *rig) honest(what string) {
	r.T.Helper()
	r.Until("the word Listening to match the microphone while "+what, func() bool { return r.Shows("! Listening") == r.voice.hears() })
}
