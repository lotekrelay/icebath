package compose_test

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// looks runs a test in each window the pictures are taken in.
func looks(t *testing.T, test func(t *testing.T, o harness.Options, look string)) {
	for look, o := range map[string]harness.Options{"dark": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(look, func(t *testing.T) { test(t, o, "-"+look) })
	}
}

// front stands between a window and its server. It holds the next call of one method back. When it refuses that call it refuses the method from
// then on, since the SDK asks some twice, until the method is held again.
type front struct {
	mu      sync.Mutex
	method  string // The end of the method's path, such as "SessionService/Branch".
	reached chan struct{}
	gate    chan bool // Says whether the call passes.
	shut    string    // The method that is refused.
}

const busyStore = "The store is busy. Try again in a moment."

// hold keeps the next call of a method waiting. reached is closed as it arrives, and settle lets it pass or refuses it.
func (f *front) hold(method string) (reached <-chan struct{}, settle func(pass bool)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.method, f.reached, f.gate, f.shut = method, make(chan struct{}), make(chan bool, 1), ""
	gate := f.gate
	return f.reached, func(pass bool) { gate <- pass }
}

// passes waits as long as a call to path is held, and reports whether it goes on to the server.
func (f *front) passes(ctx context.Context, path string) bool {
	f.mu.Lock()
	if f.shut != "" && strings.HasSuffix(path, "."+f.shut) {
		f.mu.Unlock()
		return false
	}
	if f.method == "" || !strings.HasSuffix(path, "."+f.method) {
		f.mu.Unlock()
		return true
	}
	method := f.method
	f.method = ""
	close(f.reached)
	gate := f.gate
	f.mu.Unlock()
	select {
	case pass := <-gate:
		if !pass {
			f.mu.Lock()
			f.shut = method
			f.mu.Unlock()
		}
		return pass
	case <-ctx.Done():
		return false
	}
}

// behind opens the window on a server of its own through a front.
func behind(t *testing.T, o harness.Options) (*rig, *front) {
	t.Helper()
	server, err := url.Parse(harness.Other(t))
	if err != nil {
		t.Fatal(err)
	}
	var plain, over http.Protocols
	plain.SetHTTP1(true)
	plain.SetUnencryptedHTTP2(true)
	over.SetUnencryptedHTTP2(true)
	f, inner := &front{}, server.Host
	pass := &httputil.ReverseProxy{FlushInterval: -1, Transport: &http.Transport{Protocols: &over}, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", inner, inner
	}}
	door := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if f.passes(q.Context(), q.URL.Path) {
			pass.ServeHTTP(w, q)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":"resource_exhausted","message":"` + busyStore + `"}`))
	}))
	door.Config.Protocols = &plain
	door.Start()
	t.Cleanup(door.Close)
	t.Cleanup(door.CloseClientConnections)
	server.Host = strings.TrimPrefix(door.URL, "http://")

	o.Joins = true
	r := start(t, o)
	r.moves(server.String())
	r.model.Connect(t, r.Conn)
	r.skips()
	return r, f
}

// moves has the window go to the server at address.
func (r *rig) moves(address string) {
	r.T.Helper()
	r.Save(address)
	for end := time.Now().Add(40 * time.Second); !r.Link.Here().Remote() || !r.Link.Here().Connected; r.Advance(50 * time.Millisecond) {
		// While its own server is busy, such as with a step of setup, the window stays there and offers the way to the saved one.
		if here := r.Link.Here(); here.Reach.Fell != "" && here.Reach.Answers {
			_ = r.Link.Return(ctx(r.T))
		}
		if time.Sleep(10 * time.Millisecond); time.Now().After(end) {
			r.T.Fatalf("The window did not go to the other server. It is at %+v.\n%s", r.Link.Here(), r.Text())
		}
	}
}

// skips skips setup while its steps are on screen. They begin a run as they show, also one that comes to the server after the skip, so it is
// skipped until it stays away.
func (r *rig) skips() {
	r.T.Helper()
	away := 0
	r.Until("setup to stay away", func() bool {
		if r.chat.First.Due {
			away = 0
			skipSetup(r.T, r.Conn)
		} else if r.Focus() == "textbox Message" {
			away++
		}
		return away > 20
	})
}

// another is a second window on the server of the first. The SDK names its own window as it sends, so this one is put in after it.
type another struct {
	to     link.Conn
	window string // Its ID, "none" for a caller that is no window, as a chat app is none.
}

const secondWindow = "00112233445566778899aabbccddeeff"

func (a another) NewClientStream(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
	stream, err := a.to.CallClientStream(ctx, spec)
	if info, ok := connect.CallInfoForClientContext(ctx); ok {
		info.RequestHeader().Set(icebath.HeaderWindow, a.window)
	}
	return stream, err
}

// described has the provider say more about its models: about goes into the entry of the model named model-a, and model-b takes images.
func described(t *testing.T, m *harness.Model, about string) {
	t.Helper()
	to, err := url.Parse(strings.TrimSuffix(m.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	pass := &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(p *httputil.ProxyRequest) { p.SetURL(to) }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != http.MethodGet {
			pass.ServeHTTP(w, q)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"object":"list","data":[{"id":"model-a","object":"model",%s},{"id":"model-b","object":"model","input_modalities":["text","image"]}]}`, about)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(server.CloseClientConnections)
	m.URL = server.URL + "/v1"
}

// TestSaveThatFailsHoldsTheMessage presses Ctrl+S and Enter before the window drew anything, and once more after it did, and has the server
// refuse the save each time. The message stays whole and goes nowhere.
func TestSaveThatFailsHoldsTheMessage(t *testing.T) {
	r, f := behind(t, harness.Options{})
	log := strings.Repeat("log line\n", 20) + "the end"
	r.Type("see: ")
	r.Paste(log)
	r.See("Keep it in a file")
	before := r.draft()
	for _, drawn := range []bool{false, true} {
		reached, settle := f.hold("ProfileService/CollapsePaste")
		if drawn {
			r.Keys("ctrl+s")
			r.Keys("enter")
		} else {
			r.Act(func() { r.Press("ctrl+s"); r.Press("enter") })
		}
		r.See("It goes out once the paste is in its file.")
		<-reached
		settle(false)
		r.See("The store is busy.")
		r.Gone("It goes out once the paste is in its file.")
		if now := r.draft(); now.Text != before.Text || now.Full() != "see: "+log || r.chat.ID != "" || len(r.chat.Out) != 0 || len(r.model.Asked()) != 0 {
			t.Fatalf("The draft is %q, the session %q, and the model was asked %q.", now.Text, r.chat.ID, r.model.Asked())
		}
		r.Keys("esc")
		r.Gone("The store is busy.")
	}
	// The same two keys send the name of the file once the save works.
	reached, settle := f.hold("ProfileService/CollapsePaste")
	r.Act(func() { r.Press("ctrl+s"); r.Press("enter") })
	<-reached
	settle(true)
	r.Until("the message at the model", func() bool { return r.asked("[Pasted text #") })
	if r.asked("log line") {
		t.Fatal("The text went along.")
	}
}

// TestLargeAgainstTheRoom pastes what is small by its size alone and large for a model with a small context.
func TestLargeAgainstTheRoom(t *testing.T) {
	const window = 66_000
	r := startWith(t, harness.Options{}, func(m *harness.Model) { described(t, m, fmt.Sprintf(`"context_length":%d`, window)) })
	log := strings.Repeat("a line of a log\n", 70_000/16)
	r.Paste(log)
	r.See("Tab unfolds the paste") // No conversation, so no room is known, and its size alone is fine.
	r.Keys("backspace")
	r.holds("")
	r.say("hello")
	r.Until("the room", func() bool { return r.chat.State().GetContextMax() == window && r.chat.State().GetContextUsed() > 0 })
	r.Paste(log)
	r.See("much for the agent. Ctrl+S keeps it in a file.")
	r.Shot("large-for-the-room")
	r.Keys("backspace")
	r.holds("")
	r.Paste(strings.Repeat("a line of a log\n", 30_000/16))
	r.See("Tab unfolds the paste")
}

// TestLargeButThereIsRoom pastes what is large by its size alone into a conversation that has room for it.
func TestLargeButThereIsRoom(t *testing.T) {
	r := startWith(t, harness.Options{}, func(m *harness.Model) { described(t, m, `"context_length":1000000`) })
	r.say("hello")
	r.Until("the room", func() bool { return r.chat.State().GetContextMax() == 1_000_000 })
	r.Paste(strings.Repeat("a line of a log\n", 120_000/16))
	r.See("Tab unfolds the paste")
}

// TestModelThatTakesNoImages attaches an image for a model that takes text only, and picks one that takes it.
func TestModelThatTakesNoImages(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		o.Prepare = func(_ string, conn link.Conn) {
			// The other tests have the server hand images to any model. This one leaves it to what the provider says about the model.
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(ctx(t), &configv1.SetRequest{Key: "agent.image_input_mode", Value: "auto"}); err != nil {
				t.Fatal(err)
			}
		}
		r := startWith(t, o, func(m *harness.Model) { described(t, m, `"input_modalities":["text"]`) })
		r.say("hello")
		r.Paste(file(t, "shot.png", picture()))
		r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 && r.draft().Text == "" })
		r.See("The model here takes no images.")
		r.Shot("no-images" + look)
		r.Type("/model model-b")
		r.Keys("esc", "enter")
		r.Until("the other model", func() bool { return r.chat.State().GetModel() == "model-b" })
		r.Gone("The model here takes no images.")
		if len(r.staged()) != 1 {
			t.Fatal("The image went with the command.")
		}
	})
}

// TestClipboardOfTheServer attaches the image on the clipboard where this window reaches none and the server of its folder, in a process of
// its own, does. Its clipboard is a program of the test: no other folder is on its path, and this process has no desktop at all.
func TestClipboardOfTheServer(t *testing.T) {
	r := start(t, harness.Options{Joins: true})
	// The window opened before its folder had a server, so it runs one itself. It leaves that for another server and comes back once a process
	// of its own serves the folder.
	r.moves(harness.Other(t))
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "wl-paste"), []byte("#!/bin/sh\necho \"$*\" >> '"+bin+"/asked'\ncase \"$*\" in *list*) echo image/png;; *) exec /usr/bin/cat '"+file(t, "clip.png", picture())+"';; esac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY"} {
		if os.Getenv(name) != "" {
			t.Fatalf("%s is set, so this test could read the clipboard of the person.", name)
		}
	}
	// A server in a test binary keeps no sessions in the folder its process started with, so that is another one.
	start := filepath.Join(filepath.Dir(r.Dir), "start")
	if err := os.MkdirAll(start, 0o700); err != nil {
		t.Fatal(err)
	}
	program := exec.Command(os.Args[0])
	program.Env = append(os.Environ(), "ICEBATH_HARNESS_SERVER="+r.Dir, "ICEBATH_HOME="+start, "PATH="+bin, "WAYLAND_DISPLAY=stand-in")
	program.Stderr = os.Stderr
	in, err := program.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := program.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = program.Wait() })
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal("The server did not start: ", err)
	}
	r.Save("")
	r.Until("the server of the folder", func() bool {
		here := r.Link.Here()
		return here.Connected && here.Reach.Local && here.Reach.Server != ""
	})
	r.model.Connect(t, r.Conn)
	r.skips()
	r.Keys("alt+i")
	r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 })
	if s := r.staged()[0]; s.GetKind() != "image" || s.GetWidth() != 8 || s.GetHeight() != 6 {
		t.Fatalf("The server staged %v.", s)
	}
	if asked, err := os.ReadFile(filepath.Join(bin, "asked")); err != nil || !strings.Contains(string(asked), "--list-types") {
		t.Fatalf("The stand-in was asked %q: %v", asked, err)
	}
	r.See("✕")
}

// TestCloneThatComesLate leaves for a new conversation while the clone is made. The person stays there, and the clone has what was typed.
func TestCloneThatComesLate(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r, f := behind(t, o)
		theirs := connect.NewClient(another{r.Conn, secondWindow})
		done, err := agentv1connect.NewAgentServiceClient(theirs).Send(ctx(t), &agentv1.SendRequest{Text: "from elsewhere", Surface: icebath.KindTUI})
		if err != nil {
			t.Fatal(err)
		}
		held := done.GetSessionId()
		r.Act(func() { r.chat.Open("", held) })
		r.See("has this conversation open.")
		r.idle()
		r.Type("half a thought")
		reached, settle := f.hold("SessionService/Branch")
		r.Keys("alt+enter")
		<-reached
		r.Type(" more")
		r.Act(func() { r.chat.Open("", "") })
		r.Until("a new conversation", func() bool { return r.chat.ID == "" && r.draft().Text == "" })
		r.Type("something else")
		settle(true)
		r.See("The clone is ready")
		r.Shot("clone-late" + look)
		if r.chat.ID != "" || r.draft().Text != "something else" || r.Focus() != "textbox Message" {
			t.Fatalf("The window went to %q with %q, and %s has the keyboard.", r.chat.ID, r.draft().Text, r.Focus())
		}
		r.TabTo("button", "Open it")
		r.Keys("enter")
		r.Until("the clone", func() bool { return r.chat.ID != "" && r.chat.ID != held && r.chat.Mine() })
		r.holds("half a thought more")
		r.See("from elsewhere")
		r.Act(func() { r.chat.Open("", held) })
		r.Until("the held conversation without it", func() bool { return r.chat.ID == held && r.draft().Text == "" })
		r.Act(func() { r.chat.Open("", "") })
		r.holds("something else")
	})
}

// belongs opens a conversation the server runs for something else, types and asks for a clone. No window holds it and none may write to it, so the
// line says whose it is.
func (r *rig) belongs(id, words, shot string) {
	r.T.Helper()
	r.Act(func() { r.chat.Open("", id) })
	r.See("This conversation belongs to " + words + ".")
	r.See("Alt+Enter clones it")
	if r.Shows("has this conversation open") {
		r.T.Fatal("It says that a window has it:\n", r.Text())
	}
	r.Shot(shot)
	if _, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Send(ctx(r.T), &agentv1.SendRequest{SessionId: id, Text: "hello", Surface: icebath.KindTUI}); err == nil {
		r.T.Fatal("The server takes a message that the line says it does not.")
	}
	r.Type("go on")
	r.Keys("alt+enter")
}

func TestConversationOfAChatApp(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r := start(t, o)
		gate := make(chan struct{})
		defer close(gate)
		r.model.On("And in winter", harness.Say{Text: "Thicker.", Until: gate})
		nobody := connect.NewClient(another{r.Conn, "none"})
		made, err := sessionsv1connect.NewSessionServiceClient(nobody).Create(ctx(t), &sessionsv1.CreateRequest{Title: "From afar", Directory: t.TempDir(), Source: "telegram"})
		if err != nil {
			t.Fatal(err)
		}
		id := made.GetSession().GetId()
		for _, text := range []string{"How thick is a glacier?", "And in winter?"} {
			if _, err := agentv1connect.NewAgentServiceClient(nobody).Send(ctx(t), &agentv1.SendRequest{SessionId: id, Text: text, Surface: "telegram"}); err != nil {
				t.Fatal(err)
			}
			r.Until("it at the model", func() bool { return r.asked(text) })
		}
		r.belongs(id, "Telegram", "belongs-app"+look)
		r.Until("the clone", func() bool { return r.chat.ID != id && r.chat.ID != "" && r.chat.Mine() })
		r.holds("go on")
	})
}

// TestConversationOfASubagent has a schedule on another server hand work to a subagent, so no window holds either.
func TestConversationOfASubagent(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r, _ := behind(t, o)
		gate := make(chan struct{})
		defer close(gate)
		r.model.On("Survey the parsers", harness.Say{Text: "There are two parsers.", Until: gate})
		r.model.On("start the work", harness.Say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "Survey the parsers"}}}}, harness.Say{Text: "It is on its way."})
		jobs := cronv1connect.NewCronServiceClient(r.Conn)
		saved, err := jobs.Save(ctx(t), &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: new("Work"), Prompt: new("start the work"), Schedule: new("every 24h")}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := jobs.Run(ctx(t), &cronv1.RunRequest{Id: saved.GetJob().GetId()}); err != nil {
			t.Fatal(err)
		}
		id := ""
		r.Until("the subagent", func() bool {
			all, err := sessionsv1connect.NewSessionServiceClient(r.Conn).List(ctx(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Relations: []string{"subagent"}, IncludeChildren: true}})
			if err != nil || len(all.GetSessions()) != 1 {
				return false
			}
			id = all.GetSessions()[0].GetId()
			return r.asked("Survey the parsers")
		})
		r.belongs(id, "a subagent", "belongs-subagent"+look)
		r.See("Clone the conversation failed") // Its first reply still runs, so there is nothing to clone yet.
		r.holds("go on")
		if r.chat.ID != id {
			t.Fatal("The window left the conversation without a clone.")
		}
	})
}

// TestTypingWhileTheCloneIsMade goes on typing after Alt+Enter. All of it stays in the held conversation until it stands in the clone, also when
// the first try fails.
func TestTypingWhileTheCloneIsMade(t *testing.T) {
	r, f := behind(t, harness.Options{})
	done, err := agentv1connect.NewAgentServiceClient(connect.NewClient(another{r.Conn, secondWindow})).Send(ctx(t), &agentv1.SendRequest{Text: "from elsewhere", Surface: icebath.KindTUI})
	if err != nil {
		t.Fatal(err)
	}
	held := done.GetSessionId()
	r.Act(func() { r.chat.Open("", held) })
	r.See("has this conversation open.")
	r.idle()
	r.Type("half a thought")
	reached, settle := f.hold("SessionService/Branch")
	r.Keys("alt+enter")
	<-reached
	r.Type(" and")
	settle(false)
	r.See("The store is busy.")
	r.holds("half a thought and")
	reached, settle = f.hold("SessionService/Branch")
	r.Keys("alt+enter")
	<-reached
	r.Type(" the rest")
	r.holds("half a thought and the rest")
	settle(true)
	r.Until("the clone", func() bool { return r.chat.ID != held && r.chat.Mine() })
	r.holds("half a thought and the rest")
	r.Act(func() { r.chat.Open("", held) })
	r.Until("the held conversation without it", func() bool { return r.chat.ID == held && r.draft().Text == "" })
}
