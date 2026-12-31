package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
)

// speechService is a scripted speech service on loopback that speaks the OpenAI speech API.
type speechService struct {
	url string

	mu     sync.Mutex
	hears  []string      // What it hears in each recording, in turn. The last one stays.
	reads  []string      // What it was asked to read.
	fails  string        // It refuses recordings with this.
	offers chan string   // The offers of live voice sessions.
	answer chan string   // Their answers.
	long   time.Duration // How long what it reads sounds.
}

func newSpeech(t *testing.T) *speechService {
	s := &speechService{hears: []string{"what is the capital of France"}, offers: make(chan string, 1), answer: make(chan string, 1), long: 500 * time.Millisecond}
	server := httptest.NewServer(s)
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	s.url = server.URL + "/v1"
	return s
}

func (s *speechService) with(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *speechService) read() (all string) {
	s.with(func() { all = strings.Join(s.reads, " ") })
	return all
}

func (s *speechService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/audio/transcriptions"):
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		s.with(func() {
			if s.fails != "" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": s.fails, "type": "invalid_request_error"}})
				return
			}
			words := s.hears[0]
			if len(s.hears) > 1 {
				s.hears = s.hears[1:]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"text": words})
		})
	case strings.HasSuffix(r.URL.Path, "/audio/speech"):
		var asked struct{ Input string }
		_ = json.NewDecoder(r.Body).Decode(&asked)
		var long time.Duration
		s.with(func() { s.reads = append(s.reads, asked.Input); long = s.long })
		w.Header().Set("Content-Type", "audio/pcm;rate=24000")
		_, _ = w.Write(make([]byte, int(long.Seconds()*24000)*2))
	case strings.HasSuffix(r.URL.Path, "/live/sessions"):
		var asked struct{ Transport struct{ SDP string } }
		_ = json.NewDecoder(r.Body).Decode(&asked)
		s.offers <- asked.Transport.SDP
		select {
		case sdp := <-s.answer:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "live-1"}, "transport": map[string]any{"type": "webrtc", "sdp": sdp}})
		case <-r.Context().Done():
		}
	case strings.HasSuffix(r.URL.Path, "/models"):
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"hear-1","object":"model"},{"id":"speak-1","object":"model"},{"id":"gpt-live-1","object":"model"}]}`)
	default:
		http.NotFound(w, r)
	}
}

// micLocks hold the lock voice mode on the server's computer takes before it opens the microphone, until the process ends.
var micLocks []*os.File

// speaking opens the conversation with speech that runs through s, and with a microphone the test talks into: window.voice(true) makes it loud.
// The server is kept away from the sound devices of this computer, and the browser has none.
func speaking(t *testing.T, m *model, s *speechService, o options, more map[string]string) *rig {
	t.Helper()
	for name, value := range map[string]string{"ALSA_CONFIG_PATH": "/dev/null", "ALSA_CONFIG_DIR": "/nonexistent", "PULSE_SERVER": "unix:/nonexistent/pulse", "PIPEWIRE_REMOTE": "/nonexistent/pipewire", "JACK_NO_START_SERVER": "1"} {
		t.Setenv(name, value)
	}
	o.Prepare = func(r *rig) {
		path := filepath.Join(r.Dir, "runtime", "voice-here.lock")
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
		micLocks = append(micLocks, f)
		settings := map[string]string{"stt.openai.base_url": s.url, "stt.openai.model": "hear-1", "stt.streaming": "false", "tts.openai.base_url": s.url, "tts.openai.model": "speak-1", "tts.openai.voice": "calm",
			"voice.silence_duration": "0.5", "voice.speak_replies": "true", "voice.barge_in": "false", "wake_word.capture": "client"}
		for key, value := range more {
			settings[key] = value
		}
		for key, value := range settings {
			ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: key, Value: value, Consented: true})
		}
		kinds := []speechv1.Kind{speechv1.Kind_KIND_RECOGNIZER, speechv1.Kind_KIND_VOICE}
		if more["voice.chat_mode"] == "live" {
			kinds = append(kinds, speechv1.Kind_KIND_TALKER)
		}
		for _, kind := range kinds {
			ask(r, speechv1connect.NewSpeechServiceClient(r.Conn).Choose, &speechv1.ChooseRequest{Kind: kind, Service: "openai"})
		}
	}
	r := talk(t, m, o)
	r.mic()
	return r
}

// mic gives the page a microphone the test talks into.
func (r *rig) mic() {
	r.t.Helper()
	r.Eval(`(() => {
  let gain = null, loud = false
  window.opened = 0
  window.voice = (on) => { loud = on; if (gain) gain.gain.value = on ? 0.5 : 0 }
  navigator.mediaDevices.getUserMedia = async () => {
    window.opened++
    const context = new AudioContext(), tone = context.createOscillator(), out = context.createMediaStreamDestination()
    gain = context.createGain()
    gain.gain.value = loud ? 0.5 : 0
    tone.frequency.value = 220
    tone.connect(gain).connect(out)
    tone.start()
    await context.resume()
    return out.stream
  }
})()`, nil)
}

const strip = `(document.querySelector('.pane.active .voice')?.innerText ?? '')`

func (r *rig) strip(words string) {
	r.t.Helper()
	r.Until("the strip to say "+words, strip+`.includes(`+quoted(words)+`)`)
}

func (r *rig) voices() []*speechv1.Conversation {
	r.t.Helper()
	return ask(r, speechv1connect.NewVoiceServiceClient(r.Conn).Conversations, &speechv1.ConversationsRequest{}).GetConversations()
}

// TestChatSpeakPushToTalk talks with the agent by pressing: what is said is written down, starts a conversation, and the reply is read aloud. The
// microphone is open while the person talks and at no other time.
func TestChatSpeakPushToTalk(t *testing.T) {
	m, s := newModel(t), newSpeech(t)
	m.On("capital of France", say{Text: "It is Paris."})
	r := speaking(t, m, s, options{}, nil)
	r.Press("Alt+V")
	r.strip("Ready")
	r.Until("no microphone before a press", `window.opened === 0`)
	if all := r.voices(); len(all) != 1 || all[0].GetTrigger() != speechv1.Trigger_TRIGGER_PUSH {
		t.Fatalf("The server knows the voice conversations %v.", all)
	}
	r.Press("Alt+W")
	r.strip("Listening")
	r.Until("the focus to stay in the message field", `document.activeElement === `+message)
	r.Eval(`window.voice(true)`, nil)
	r.strip("Hearing you")
	r.Shot("hearing")
	r.Press("Alt+W")
	session := r.Session()
	r.See("It is Paris.")
	r.Eventually("the reply to be read", func() bool { return strings.Contains(s.read(), "It is Paris.") })
	r.strip("Ready")
	r.Until("the microphone to be closed", `!document.querySelector('.voice .level')`)
	r.Eventually("what was said in the conversation", func() bool { return strings.Contains(r.all(session), "what is the capital of France") })
	r.Press("Alt+V")
	r.Until("the strip to go", `!document.querySelector('.voice')`)
	r.Eventually("the end of voice on the server", func() bool { return len(r.voices()) == 0 })
}

// TestChatSpeakHandsFree listens all the time. The voice is stopped while it reads, and a phrase that is typed ends the conversation and is no
// message.
func TestChatSpeakHandsFree(t *testing.T) {
	m, s := newModel(t), newSpeech(t)
	s.long = 20 * time.Second
	m.On("capital of France", say{Text: "It is Paris."})
	r := speaking(t, m, s, options{}, map[string]string{"voice.hands_free": "true"})
	r.Press("Alt+V")
	r.strip("Listening")
	r.Eval(`window.voice(true)`, nil)
	r.strip("Hearing you")
	r.Eval(`window.voice(false)`, nil)
	r.Within(30*time.Second, "the reply to be read", strip+`.includes('Speaking')`)
	r.Shot("speaking")
	r.Press("Alt+Y")
	r.strip("Listening")
	r.Press("Alt+W")
	r.strip("Paused")
	r.Press("Alt+W")
	r.strip("Listening")
	var phrase string
	r.Eval(`import('/webapp/js/chat/speak/talk.js').then(m => m.talk.ready.peek().stopPhrases[0])`, &phrase)
	session := r.Session()
	before := len(m.Asked())
	r.Say(phrase)
	r.Eventually("the end of voice on the server", func() bool { return len(r.voices()) == 0 })
	if len(m.Asked()) != before || strings.Contains(r.all(session), phrase) {
		t.Error("The stop phrase was sent to the agent.")
	}
}

// TestChatSpeakSurvivesTheServer restarts the server in the middle of a spoken conversation, which goes on in the same session.
func TestChatSpeakSurvivesTheServer(t *testing.T) {
	m, s := newModel(t), newSpeech(t)
	m.On("capital of France", say{Text: "It is Paris."})
	r := speaking(t, m, s, options{}, nil)
	r.Allow("401", "403", "404", "503", "WebSocket", "ERR_CONNECTION_REFUSED")
	turnOn(r)
	r.Press("Alt+V")
	r.strip("Ready")
	r.Press("Alt+W")
	r.Eval(`window.voice(true)`, nil)
	r.strip("Hearing you")
	r.Press("Alt+W")
	session := r.Session()
	r.See("It is Paris.")
	r.strip("Ready")
	address := r.Address
	r.stop()
	r.strip("Reaching the server again")
	r.start(t, address)
	r.attach(t, terminal)
	r.Within(40*time.Second, "voice to be back", strip+`.includes('Ready')`)
	if all := r.voices(); len(all) != 1 || all[0].GetSessionId() != session {
		t.Errorf("After the restart the server knows the voice conversations %v, not one in %s.", all, session)
	}
}

// TestChatSpeakDictates writes by voice at the caret, and sends nothing.
func TestChatSpeakDictates(t *testing.T) {
	m, s := newModel(t), newSpeech(t)
	s.hears = []string{"the upload test"}
	r := speaking(t, m, s, options{}, nil)
	r.Type("Look at")
	r.Press("Alt+W")
	r.strip("Listening")
	r.Eval(`window.voice(true); setTimeout(() => window.voice(false), 1200)`, nil)
	r.Until("the words in the field", message+`.value.replace(/\s+/g, ' ').trim() === 'Look at the upload test' && document.activeElement === `+message)
	r.Until("the strip to go", `!document.querySelector('.voice')`)
	if len(m.Asked()) != 0 {
		t.Error("The words were sent.")
	}
	// Dropped, it leaves the field as it is.
	r.Press("Alt+W")
	r.strip("Listening")
	r.Press("Alt+Y")
	r.Until("the strip to go", `!document.querySelector('.voice')`)
	r.Until("the field as it was", message+`.value.replace(/\s+/g, ' ').trim() === 'Look at the upload test'`)
	// A service that fails says why.
	s.with(func() { s.fails = "The recording is broken." })
	r.Press("Alt+W")
	r.strip("Listening")
	r.Eval(`window.voice(true); setTimeout(() => window.voice(false), 1200)`, nil)
	r.Until("why it failed", `document.querySelector('.voice.bad')?.innerText.length > 20`)
	r.Shot("dictation-failed")
}

// TestChatSpeakReadsAloud reads the last reply without its code, and stops.
func TestChatSpeakReadsAloud(t *testing.T) {
	m, s := newModel(t), newSpeech(t)
	s.long = 20 * time.Second
	m.On("How do I", say{Text: "# Use the tool\n\nRun **this** now:\n\n```sh\nrm -rf /tmp/secret\n```\n\nThen `look`."})
	r := speaking(t, m, s, options{}, nil)
	r.Say("How do I do it?")
	r.Idle(r.Session())
	r.See("Then")
	r.Press("Alt+Y")
	r.strip("Reading aloud")
	r.Eventually("the words", func() bool {
		return strings.Contains(s.read(), "Use the tool.") && strings.Contains(s.read(), "Then look.")
	})
	if strings.Contains(s.read(), "rm -rf") || strings.Contains(s.read(), "**") {
		t.Errorf("It reads code or marks: %s", s.read())
	}
	r.Press("Alt+Y")
	r.Until("the strip to go", `!document.querySelector('.voice')`)
}

// TestChatSpeakNoMicrophone starts voice in a browser that refuses the microphone, and says so with the way on.
func TestChatSpeakNoMicrophone(t *testing.T) {
	r := speaking(t, newModel(t), newSpeech(t), options{}, map[string]string{"voice.hands_free": "true"})
	r.Eval(`navigator.mediaDevices.getUserMedia = async () => { throw new DOMException('no', 'NotAllowedError') }`, nil)
	r.Press("Alt+V")
	r.strip("This browser does not let the web client use the microphone.")
	r.Shot("microphone-refused")
	r.Eventually("the end of voice on the server", func() bool { return len(r.voices()) == 0 })
	r.Reach("Set up voice")
	r.Press("Enter")
	r.Until("the page of voice", `location.pathname.startsWith('/webapp/voice')`)
}

// TestChatSpeakLive talks with a live voice over WebRTC. The service is a peer of the test in the same page, which speaks by the events of the
// service's own guide: it hands work over, and gets what the agent answered.
func TestChatSpeakLive(t *testing.T) {
	m, s := newModel(t), newSpeech(t)
	m.On("run the tests", say{Text: "All **50** tests pass."})
	r := speaking(t, m, s, options{}, map[string]string{"voice.chat_mode": "live", "voice.live.openai.base_url": s.url, "voice.live.openai.model": "gpt-live-1"})
	r.Press("Alt+V")
	r.strip("Starting the live voice")
	var offer string
	select {
	case offer = <-s.offers:
	case <-time.After(patience):
		t.Fatalf("No offer reached the service. The page shows:\n%s", r.text())
	}
	var answer string
	r.Eval(`(async () => {
  const peer = window.service = new RTCPeerConnection()
  window.got = []
  peer.ondatachannel = (e) => { const c = window.channel = e.channel; c.onmessage = (m) => { const event = JSON.parse(m.data); window.got.push(event); if (event.type === 'session.close') c.send(JSON.stringify({ type: 'session.closed', reason: 'close_requested' })) }; const begin = () => c.send(JSON.stringify({ type: 'session.started', session: {} })); if (c.readyState === 'open') begin(); else c.onopen = begin }
  await peer.setRemoteDescription({ type: 'offer', sdp: `+quoted(offer)+` })
  await peer.setLocalDescription(await peer.createAnswer())
  if (peer.iceGatheringState !== 'complete') await new Promise((done) => { peer.onicegatheringstatechange = () => { if (peer.iceGatheringState === 'complete') done() } })
  return peer.localDescription.sdp
})()`, &answer)
	s.answer <- answer
	r.strip("Listening")
	r.Shot("live")
	r.Eval(`(() => { const send = (m) => window.channel.send(JSON.stringify(m))
  send({ type: 'session.input_transcript.delta', delta: 'please run ' }); send({ type: 'session.input_transcript.delta', delta: 'the tests' })
  send({ type: 'session.delegation.created', event_id: 'e', offset_ms: 1200, delegation: { id: 'item_1', type: 'delegation', target: 'client' } }) })()`, nil)
	session := r.Session()
	r.Until("the answer of the agent at the service", `window.got.some(e => e.type === 'session.commentary.append' && e.delegation_id === 'item_1' && e.content === 'All 50 tests pass.')`)
	r.Eventually("the request in the conversation", func() bool { return strings.Contains(r.all(session), "please run the tests") })
	r.Press("Alt+V")
	r.Until("the strip to go", `!document.querySelector('.voice')`)
	r.Until("the end at the service", `window.got.some(e => e.type === 'session.close')`)
}

// TestChatSpeakPanel goes over the ways to talk, voice on the server's computer, which has no microphone here, and the open conversations.
func TestChatSpeakPanel(t *testing.T) {
	r := speaking(t, newModel(t), newSpeech(t), options{}, nil)
	r.Visit("chat?panel=voice")
	r.Until("what voice runs on", `document.querySelector('.panel .kv')?.innerText.includes('OpenAI')`)
	r.Shot("panel")
	r.Reach("Push to talk")
	r.Press("Enter")
	r.strip("Ready")
	r.Eval(`document.querySelector('.panel [role=tab][aria-selected=true]').focus()`, nil)
	r.Press("ArrowRight", "Enter")
	r.See("listens and answers by itself")
	r.Until("the state", `document.querySelector('.panel .kv')`)
	r.Shot("panel-server")
	r.Allow("400", "412", "500", "503")
	r.Reach("Start")
	r.Press("Enter")
	r.See("Listen on the server's computer?")
	r.Reach("Start")
	r.Press("Enter")
	r.Until("why it cannot", `document.querySelector('.panel .outcome.bad')`)
	if ask(r, speechv1connect.NewVoiceServiceClient(r.Conn).HereStatus, &speechv1.HereStatusRequest{}).GetRunning() {
		t.Fatal("Voice runs on the server's computer.")
	}
	r.Visit("chat?panel=voice")
	r.Eval(`[...document.querySelectorAll('.panel [role=tab]')].find(e => e.innerText.startsWith('Open')).click()`, nil)
	r.See("This window")
	r.Reach("Follow it")
	r.Press("Enter")
	r.Until("its stage", `document.querySelector('.watched .kv')?.innerText.includes('Ready')`)
	r.Shot("panel-open")
	r.Reach("End it")
	r.Press("Enter")
	r.Eventually("the end of voice on the server", func() bool { return len(r.voices()) == 0 })
}
