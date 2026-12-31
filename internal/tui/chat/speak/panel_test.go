package speak_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// panel opens the voice panel, which takes the keyboard to its first control.
func (r *rig) panel() {
	r.T.Helper()
	r.Act(func() { r.chat.Show("voice", "") })
	r.Until("the keyboard at the first way to talk", func() bool { return r.Focus() == "button Hands-free" })
}

// held opens a conversation of another client in the default profile and returns its ID and what ends it.
func held(r *rig, trigger speechv1.Trigger) (id string, end func()) {
	r.T.Helper()
	ctx, cancel := context.WithCancel(r.T.Context())
	stream, err := speechv1connect.NewVoiceServiceClient(r.Conn).Open(ctx, &speechv1.VoiceStart{Trigger: trigger, Surface: "desk-app"})
	if err != nil {
		r.T.Fatal(err)
	}
	first, err := stream.Receive()
	if err != nil {
		r.T.Fatal(err)
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		for {
			if _, err := stream.Receive(); err != nil {
				return
			}
		}
	}()
	id = first.GetReady().GetConversation()
	end = sync.OnceFunc(func() {
		push(r, id, speechv1.ControlKind_CONTROL_KIND_STOP)
		<-gone
		cancel()
		_ = stream.Close()
	})
	r.T.Cleanup(cancel)
	return id, end
}

func push(r *rig, id string, kind speechv1.ControlKind) {
	r.T.Helper()
	done, err := speechv1connect.NewVoiceServiceClient(r.Conn).Push(r.T.Context(), &speechv1.PushRequest{Conversation: id,
		Request: &speechv1.DuplexRequest{Part: &speechv1.DuplexRequest_Control{Control: &speechv1.Control{Kind: kind}}}})
	if err != nil || !done.GetOk() {
		r.T.Fatal("The conversation did not take the control: ", done, err)
	}
}

// stage returns the stage the server says an open conversation is in.
func (r *rig) stage(id string) speechv1.VoiceStage {
	for _, one := range r.conversations() {
		if one.GetId() == id {
			return one.GetStage()
		}
	}
	return speechv1.VoiceStage_VOICE_STAGE_UNSPECIFIED
}

// TestWays starts and ends each way to talk from the panel, with what the person chose for the next conversation in force.
func TestWays(t *testing.T) {
	r := start(t, options{prepare: engine(t, "false")})
	r.panel()
	r.Keys("p")
	r.See("Ready")
	ready := r.Link.Conversation().Ready()
	if ready.GetTrigger() != speechv1.Trigger_TRIGGER_PUSH || !ready.GetSpeak() || ready.GetContinuous() || ready.GetSpeakScope() != "all" {
		t.Errorf("Push to talk runs as %v.", ready)
	}
	r.Until("the panel to offer the end", func() bool { return r.Shows("End voice P") })
	r.Keys("p")
	r.Until("voice to end", func() bool { return len(r.conversations()) == 0 && !r.Shows("Ready") })

	pick := func(label string, downs int) {
		r.TabTo("combobox", label)
		r.Keys("enter")
		r.See("⌃")
		for range downs {
			r.Keys("down")
		}
		r.Keys("enter")
		r.Gone("⌃")
	}
	pick("Reads replies aloud", 2)
	pick("Which replies", 2)
	pick("Listens again after a reply", 1)
	r.TabTo("button", "Push to talk")
	r.Keys("enter")
	r.See("Ready")
	ready = r.Link.Conversation().Ready()
	if ready.GetSpeak() || !ready.GetContinuous() || ready.GetSpeakScope() != "voice_only" {
		t.Errorf("What was chosen is not in force: %v", ready)
	}
	r.Keys("h")
	r.See("! Listening")
	if ready = r.Link.Conversation().Ready(); ready.GetTrigger() != speechv1.Trigger_TRIGGER_OPEN {
		t.Errorf("Hands-free runs as %v.", ready)
	}
	r.Keys("w")
	r.See("Turn the wake word on?")
	r.Keys("n")
	r.Gone("Turn the wake word on?")
	r.See("! Listening")
	if r.Link.Conversation().Ready().GetTrigger() != speechv1.Trigger_TRIGGER_OPEN {
		t.Error("The hands-free conversation ended although the wake word was turned down.")
	}
	r.TabTo("button", "Wake word")
	r.Until("the start that was turned down to be over", func() bool { return !r.Focused().State().Has(style.Busy) })
	r.Keys("w")
	r.See("Turn the wake word on?")
	r.Keys("y")
	r.See("Waiting for \"hey you\"")
	r.Keys("w")
	r.Until("voice to end", func() bool { return len(r.conversations()) == 0 && !r.voice.hears() })
}

// TestLiveVoice says what a live voice model is to this window when the profile talks with one.
func TestLiveVoice(t *testing.T) {
	r := start(t, options{prepare: func(conn link.Conn) { set(t, conn, map[string]string{"voice.chat_mode": "live"}) }})
	r.panel()
	r.See("Live voice")
	r.See("A web browser talks with it.")
}

// TestAnotherConversation goes to a new chat while voice talks in the first one. Voice goes on there, and the strip leads back.
func TestAnotherConversation(t *testing.T) { looks(t, anotherConversation) }

func anotherConversation(t *testing.T, as look) {
	r := start(t, options{}, as)
	r.Keys("alt+v")
	r.See("Ready")
	first := r.chat.ID
	r.Act(func() { r.chat.Open("", "") })
	r.See("In another conversation")
	r.See("Alt V")
	r.shot("another-conversation")
	if r.chat.ID != "" || len(r.conversations()) != 1 {
		t.Errorf("The screen shows %q and %d conversations are open.", r.chat.ID, len(r.conversations()))
	}
	r.TabTo("button", "Show it")
	r.Keys("enter")
	r.Until("the conversation of voice", func() bool { return r.chat.ID == first && !r.Shows("In another conversation") })
}

// TestOpenConversations lists every open conversation of the profile and follows one that another client holds.
func TestOpenConversations(t *testing.T) {
	for _, one := range []struct {
		name string
		o    options
	}{{"open", options{}}, {"open-light", options{light: true}}, {"open-small", options{size: harness.Small}}} {
		t.Run(one.name, func(t *testing.T) {
			r := start(t, one.o)
			r.panel()
			r.Keys("3")
			r.See("No open voice conversation")
			r.Shot(one.name + "-none")
			id, end := held(r, speechv1.Trigger_TRIGGER_PUSH)
			r.See("Desk app")
			r.Until("the keyboard at the list", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
			r.Keys("enter")
			r.See("Hears with")
			push(r, id, speechv1.ControlKind_CONTROL_KIND_BEGIN)
			r.Until("the stage, beside the name and among the facts", func() bool { return strings.Count(r.Text(), "Listening") == 2 && !r.Shows("Ready") })
			r.Shot(one.name)
			r.Keys("esc")
			r.Gone("Hears with")
			defer func() {
				if t.Failed() {
					t.Log("The keyboard is at the ", r.Focus())
				}
			}()
			r.Until("the keyboard at the list again", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
			r.Keys("enter")
			r.See("Hears with")
			end()
			r.See("No open voice conversation")
			r.TabTo("button", "Start voice")
			r.Keys("enter")
			r.See("Ready")
			r.Until("this window in the list", func() bool { return r.Shows("This window") })
		})
	}
}

// TestControls steers the conversation of the server's own computer from this window. A server without a sound device runs none, so a
// conversation of another client stands in for it: the server takes the same controls for both, through the same method.
func TestControls(t *testing.T) {
	at := state.NewStore("")
	r := start(t, options{extra: func(c *state.Ctx) element.Node {
		if id := state.Use(c, at); id != "" {
			return speak.Controlled(id, speechv1.Trigger_TRIGGER_PUSH)
		}
		return nil
	}})
	id, end := held(r, speechv1.Trigger_TRIGGER_PUSH)
	r.Act(func() { at.Set(id) })
	press := func(label string, want speechv1.VoiceStage) {
		t.Helper()
		r.See(label)
		r.TabTo("button", label)
		r.Keys("enter")
		r.Until("the server to take "+label, func() bool { return r.stage(id) == want })
	}
	press("Listen now", speechv1.VoiceStage_VOICE_STAGE_LISTENING)
	press("Drop it", speechv1.VoiceStage_VOICE_STAGE_IDLE)
	press("Pause", speechv1.VoiceStage_VOICE_STAGE_PAUSED)
	press("Resume", speechv1.VoiceStage_VOICE_STAGE_IDLE)
	end()
	r.See("It was stopped from another window or by the server.")
	if r.Shows("Listen now") {
		t.Error("A conversation that ended still takes controls.")
	}
}

// TestHere starts and stops voice mode on the server's own computer as far as a server goes that finds no sound device: it says why it
// cannot run, keeps whether it starts with the server, and refuses the start in its own words.
func TestHere(t *testing.T) {
	for _, one := range []struct {
		name string
		o    options
	}{{"here", options{}}, {"here-light", options{light: true}}, {"here-small", options{size: harness.Small}}} {
		t.Run(one.name, func(t *testing.T) {
			r := start(t, one.o)
			here := func() *speechv1.HereState {
				now, err := speechv1connect.NewVoiceServiceClient(r.Conn).HereStatus(t.Context(), &speechv1.HereStatusRequest{})
				if err != nil {
					t.Fatal(err)
				}
				return now
			}
			if now := here(); now.GetInput().GetName() != "" || now.GetOutput().GetName() != "" || now.GetRunning() {
				t.Fatalf("The server found a sound device of this computer: %v", now)
			}
			r.panel()
			r.Keys("2")
			r.See("It cannot run")
			r.Shot(one.name)
			r.TabTo("combobox", "How it listens")
			r.Keys("enter", "down", "down", "enter")
			r.TabTo("button", "Start")
			r.Keys("g")
			r.See("Listen on the server's computer?")
			r.Shot(one.name + "-asks")
			r.Keys("n")
			r.Gone("Listen on the server's computer?")
			if here().GetEnabled() {
				t.Error("The start was kept without the person's word.")
			}
			r.Keys("o")
			r.See("It also starts with the server from now on.")
			r.Keys("y")
			r.Until("the server to keep it", func() bool { return here().GetEnabled() })
			r.See("Stop, and keep it off")
			r.Shot(one.name + "-refused")
			if now := here(); now.GetRunning() {
				t.Fatal("Voice mode runs on a computer without a sound device.")
			}
			kept, err := configv1connect.NewConfigServiceClient(r.Conn).Get(t.Context(), &configv1.GetRequest{Key: "voice.here.trigger"})
			if err != nil || !strings.Contains(kept.String(), "open") {
				t.Errorf("The way it listens was not kept: %v, %v", kept, err)
			}
			r.Until("the refusal", func() bool { return strings.Contains(r.Text(), "✕") })
			if r.Focus() != "button Start" {
				t.Errorf("The start took the keyboard to the %s.", r.Focus())
			}
			r.Keys("o")
			r.Until("the server to forget it", func() bool { return !here().GetEnabled() })
			r.See("Start, and keep it on")
		})
	}
}

// line is a loopback path to a server that the test can cut.
type line struct {
	address string
	mu      sync.Mutex
	down    bool
	open    map[net.Conn]bool
}

// newLine returns a path to the server at address, with the address to reach it by.
func newLine(t *testing.T, address string) *line {
	t.Helper()
	target, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &line{open: map[net.Conn]bool{}}
	host := target.Host
	target.Host = listener.Addr().String()
	l.address = target.String()
	t.Cleanup(func() { _ = listener.Close(); l.cut(true) })
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", host)
			if err != nil || !l.join(from, to) {
				_ = from.Close()
				if err == nil {
					_ = to.Close()
				}
				continue
			}
			for _, pair := range [][2]net.Conn{{from, to}, {to, from}} {
				go func() {
					_, _ = io.Copy(pair[0], pair[1])
					_, _ = pair[0].Close(), pair[1].Close()
				}()
			}
		}
	}()
	return l
}

func (l *line) join(all ...net.Conn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.down {
		return false
	}
	for _, one := range all {
		l.open[one] = true
	}
	return true
}

// cut breaks every connection. While down is set it lets no new one through.
func (l *line) cut(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.down = down; !down {
		return
	}
	for one := range l.open {
		_ = one.Close()
	}
	clear(l.open)
}

// TestBrokenStream loses the server in the middle of a conversation. The microphone closes, the strip says so, and the same conversation
// goes on once the server is there again.
func TestBrokenStream(t *testing.T) { looks(t, brokenStream) }

func brokenStream(t *testing.T, as look) {
	path := newLine(t, harness.Other(t))
	r := start(t, options{joins: true}, as)
	before := r.server.Join
	r.Save(path.address)
	r.Until("the window to reach the other server", func() bool { return r.server.Join != before && r.server.Connected })
	r.Conn = r.Link.Client().Conn()
	set(t, r.Conn, map[string]string{"wake_word.capture": "client", "voice.hands_free": "true"})
	r.model.Connect(t, r.Conn)
	r.service.engines(t, r.Conn)
	r.Keys("alt+v")
	r.See("! Listening")
	id := r.Link.Conversation().ID()

	path.cut(true)
	r.See("Reaching the server again")
	r.honest("the server is gone")
	if r.voice.hears() {
		t.Error("The microphone stays open without a server.")
	}
	r.shot("broken")
	time.Sleep(100 * time.Millisecond)
	path.cut(false)
	r.See("! Listening")
	r.honest("the server is back")
	if now := r.Link.Conversation().ID(); now != id {
		t.Errorf("Conversation %s went on as %s.", id, now)
	}
	r.says(600 * time.Millisecond)
	r.Until("the words at the model", func() bool { return asked(r, "capital of France") })
}

// TestDeclinedInstall turns down a program the recognizer needs. Voice ends and says so with the ways out, and dictation goes on
// without it and says so. The program is ffmpeg, which the server asks for to cut the quiet out of a recording. The server looks for it in the folders of
// the system whatever PATH says, so on a computer that has it the test runs in a sandbox that hides it.
func TestDeclinedInstall(t *testing.T) {
	var hidden []string
	for _, dir := range append(filepath.SplitList(os.Getenv("PATH")), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin") {
		if path, err := filepath.EvalSymlinks(filepath.Join(dir, "ffmpeg")); err == nil && !slices.Contains(hidden, path) {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				hidden = append(hidden, path)
			}
		}
	}
	if len(hidden) == 0 {
		looks(t, declinedInstall)
		return
	}
	sandbox, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("This computer has ffmpeg and no bwrap to hide it with, so the server has nothing to ask for.")
	}
	args := []string{"--bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--die-with-parent"}
	for _, path := range hidden {
		args = append(args, "--ro-bind", "/dev/null", path)
	}
	out, err := exec.CommandContext(t.Context(), sandbox, append(args, os.Args[0], "-test.run=^TestDeclinedInstall$", "-test.v")...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestDeclinedInstall") {
		t.Fatalf("The test failed in the sandbox: %v\n%s", err, out)
	}
}

func declinedInstall(t *testing.T, as look) {
	r := start(t, options{prepare: func(conn link.Conn) { set(t, conn, map[string]string{"stt.cloud_trim_silence": "true"}) }}, as)
	r.Keys("alt+v")
	r.See("Ready")
	r.Keys("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.Keys("alt+w")
	var ask *agentv1.Approval
	r.Until("the server to ask for the install", func() bool {
		for _, one := range r.Root().Read(r.Link.Waiting()) {
			if one.Approval != nil {
				ask = one.Approval
			}
		}
		return ask != nil
	})
	if _, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Deny(t.Context(), &agentv1.DenyRequest{SessionId: r.chat.ID, Id: ask.GetId()}); err != nil {
		t.Fatal(err)
	}
	r.See("Voice ended, because it needs ffmpeg (converts audio for speech)")
	r.See("Install it")
	r.honest("voice ended")
	r.shot("declined-install")
	r.TabTo("button", "Dismiss voice")
	r.Keys("enter")
	r.Gone("was not installed")

	// Without a conversation there is no one to ask, so the server takes it for a no at once. It writes the recording down as it is.
	r.Act(func() { r.chat.Open("", "") })
	r.Until("an empty conversation", func() bool { return r.chat.ID == "" })
	r.Keys("alt+w")
	r.See("! Listening")
	r.says(600 * time.Millisecond)
	r.Keys("alt+w")
	r.See("This was written down")
	if r.chat.Draft.Get().Text != "what is the capital of France" {
		t.Errorf("The draft is %q.", r.chat.Draft.Get().Text)
	}
	r.honest("dictation ended")
	r.shot("dictation-declined")
}

// TestDevices picks a microphone and a speaker from made-up ones, which this computer keeps.
func TestDevices(t *testing.T) { looks(t, pickDevices) }

func pickDevices(t *testing.T, as look) {
	microphones := []icebath.AudioDevice{{Name: "Desk microphone", Host: "Made up", Default: true, Value: "Desk microphone"}, {Name: "Headset", Host: "Made up", Value: "Headset, Made up"}}
	speakers := []icebath.AudioDevice{{Name: "Room speaker", Host: "Made up", Default: true, Value: "Room speaker"}, {Name: "Headset", Host: "Made up", Value: "Headset"}}
	r := start(t, options{devices: func(sound speak.Sound) speak.Sound { return speak.Picking(sound, microphones, speakers, nil) }}, as)
	r.panel()
	pick := func(label, first string) {
		r.TabTo("combobox", label)
		r.Keys("enter")
		r.See("⌃")
		r.See(first)
		r.shot("devices-" + strings.ToLower(label))
		r.Keys("down", "down", "enter")
		r.Gone("⌃")
	}
	r.TabTo("combobox", "Microphone")
	r.See("The system's default (Desk microphone)")
	pick("Microphone", "Headset, Made up")
	pick("Speaker", "Headset")
	r.shot("devices")
	file, err := link.File()
	if err != nil {
		t.Fatal(err)
	}
	r.Until("the choice in the client's own file", func() bool {
		kept, err := os.ReadFile(file)
		return err == nil && strings.Contains(string(kept), "Headset, Made up") && strings.Contains(string(kept), "speaker")
	})
	if r.voice.opened != 0 {
		t.Error("Picking a microphone opened it.")
	}
}

// TestNoDevices says why the devices of this computer could not be listed.
func TestNoDevices(t *testing.T) {
	r := start(t, options{devices: func(sound speak.Sound) speak.Sound {
		return speak.Picking(sound, nil, nil, errors.New("This computer has no sound system."))
	}})
	r.panel()
	r.See("This computer has no sound system.")
}
