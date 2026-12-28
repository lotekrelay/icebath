package chatapps

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	icebath "github.com/lotekrelay/icebath-server/v2"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the page on top and keeps the pages below it hidden, like the program's shell.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return element.Fragment(all...)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide  = style.Size{W: 110, H: 34}
	small = style.Size{W: 80, H: 24}
)

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, id, arg string, size style.Size) window {
	t.Helper()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %s", id)
	}
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// goTo opens another view in the same window.
func (w window) goTo(id, arg string) {
	w.t.Helper()
	w.Act(func() { w.env.Open(id, arg) })
}

// see waits until a text is on the screen, advancing the view's clock.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 800 {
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

// press clicks the last button with a label, which belongs to the open dialog, if any. It first waits for the toasts to close, because
// they could cover the button.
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
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types a text into the last field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// topicServer is an ntfy server on this computer. The ntfy chat app connects without an account.
type topicServer struct {
	*httptest.Server
	mu     sync.Mutex
	posted []string      // Posted messages with their file names
	reads  chan string   // Lines for whoever reads the topic
	down   bool          // Refuses reads
	end    chan struct{} // Closed when the test ends
}

// newTopic starts an ntfy server that ends with the test.
func newTopic(t *testing.T) *topicServer {
	s := &topicServer{reads: make(chan string, 16), end: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		close(s.end)
		s.Close()
	})
	return s
}

func (s *topicServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	down := s.down
	s.mu.Unlock()
	if r.Method != http.MethodGet {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.posted = append(s.posted, strings.TrimSpace(r.Header.Get("Filename")+" "+string(body)))
		id := fmt.Sprintf("m%d", len(s.posted))
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "event": "message"})
		return
	}
	if down {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	for {
		select {
		case line := <-s.reads:
			_, _ = io.WriteString(w, line+"\n")
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		case <-s.end:
			return
		}
	}
}

// says sends a message to the topic's readers.
func (s *topicServer) says(id, text string) {
	line, _ := json.Marshal(map[string]any{"id": id, "time": time.Now().Unix(), "event": "message", "topic": "harbor", "message": text})
	s.reads <- string(line)
}

// fail sets whether the server refuses reads.
func (s *topicServer) fail(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// got waits until a posted message matches a pattern, and returns the match.
func (s *topicServer) got(t *testing.T, pattern string) string {
	t.Helper()
	find := regexp.MustCompile(pattern)
	for range 400 {
		s.mu.Lock()
		all := strings.Join(s.posted, "\n---\n")
		s.mu.Unlock()
		if found := find.FindString(all); found != "" {
			return found
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Fatalf("nothing posted matches %s: %q", pattern, s.posted)
	return ""
}

// save writes server settings without a view.
func save(t *testing.T, env *kit.Env, values ...icebath.SettingValue) {
	t.Helper()
	if _, err := env.Client.SaveSettings(context.Background(), icebath.SettingsSave{Values: values}); err != nil {
		t.Fatal(err)
	}
}

// atTopic fills in the ntfy settings for a test server's topic.
func atTopic(t *testing.T, env *kit.Env, s *topicServer) {
	t.Helper()
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.server_url", Value: s.URL}, icebath.SettingValue{Key: "gateway.ntfy.topic", Value: "harbor"})
}

func TestApps(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	w := open(t, env, "chatapps", "ntfy", wide)
	w.see("chat apps are connected")
	w.print()

	// Turning on an app without its settings shows what is missing.
	w.Press("o")
	w.see("Open the settings")
	w.print()
	w.press("Close")
	w.gone("Open the settings")

	// With its settings, it connects.
	atTopic(t, env, topic)
	w.Press("o")
	w.see("1 chat app is connected")
	w.print()
	w.Press("r")
	w.see("The chat apps are up to date")

	// The app's page and its chats.
	w.Press("enter")
	w.see("Connection")
	w.see("Home chat")
	w.print()
	w.press("Reconnect")
	w.see("is reconnecting")
	w.Press("h")
	w.see("Home chat for ntfy")
	w.see("Type a chat ID")
	w.Press("tab")
	w.Type("harbor")
	w.see("Use \"harbor\"")
	w.press("Use \"harbor\"")
	w.see("Home chat saved")
	w.gone("Home chat for ntfy")
	w.tab("Chats")
	w.see("Write a message")
	w.print()
}

func TestAppsAreSmall(t *testing.T) {
	env := kittest.Start(t, Views()...)
	for _, at := range []struct{ id, arg, want string }{
		{"chatapps", "", "Turn on"}, {"chatapps", "setup slack", "For a new app"}, {"pairing", "", "Nobody is waiting for approval"},
		{"connector", "", "No connector is set up"}, {"send", "", "You can use Markdown"},
	} {
		w := open(t, env, at.id, at.arg, small)
		w.see(at.want)
		w.print()
		if at.arg != "" {
			w.tab("Files")
			w.see("display_information")
			w.print()
		}
		w.Unmount()
	}
}

func TestChats(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.home_channel", Value: "harbor"},
		icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w := open(t, env, "chatapps", "ntfy", wide)
	w.see("1 chat app is connected")
	w.Press("enter")
	w.see("Connection")
	w.tab("Chats")
	w.see("Write a message")
	w.Press("m")
	w.see("Until I unmute it")
	w.Press("tab")
	w.Type("2d")
	w.see("Use \"2d\"")
	w.press("Use \"2d\"")
	w.see("Until ")
	w.print()
	w.Advance(20 * time.Second)
	w.Press("m")
	w.see("no longer muted")
	w.Press("a")
	w.see("Chat address")
	w.write("Chat address", "pier")
	w.press("Next")
	w.see("Mute pier")
	w.Press("esc")
}

func TestFailing(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	topic.fail(true)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w := open(t, env, "chatapps", "", wide)
	w.see("Not connected")
	w.print()
	w.Press("p")
	w.see("Reconnecting paused")
	w.Advance(20 * time.Second)
	w.Press("enter")
	w.see("Stopped until you resume retrying")
	w.print()
	topic.fail(false)
	w.Advance(20 * time.Second)
	w.Press("p")
	w.see("Connected")
	w.press("Turn off")
	w.see("The agent stops replying")
	w.Press("y")
	w.see("is turned off")
}

func TestSetup(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "chatapps", `setup slack --set name="Harbor bot"`, wide)
	w.see("For a new app")
	w.print()
	w.tab("Options")
	w.see("Messaging experience")
	w.see("Harbor bot")
	w.print()
	w.write("Description", "Minds the harbor")
	w.tab("Files")
	w.see("Harbor bot")
	w.see("Minds the harbor")
	w.print()
	w.Press("w")
	w.see("Saved as")
	w.print()
	w.tab("Commands")
	w.see("Description")
	w.print()
	w.tab("Left out")
	w.see("Why, and how")
	w.print()

	// Slack's slash commands open the view with these arguments.
	w.goTo("chatapps", "setup slack --set contents=commands")
	w.see("Select your app")
	w.Press("b")
	w.see("Chat app")
	w.goTo("chatapps", "setup line --save")
	w.see("no setup files to save")
	w.print()
}

func TestSaveHere(t *testing.T) {
	env := kittest.Start(t, Views()...)
	if err := os.Mkdir(filepath.Join(env.Folder, "bots"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "chatapps", "setup slack", wide)
	w.see("For a new app")
	w.tab("Files")
	w.see("Save on this computer")
	w.Press("s")
	w.see("bots")
	w.Click(w.Get(utility.Query{Role: "option", Text: "bots"}))
	w.print()
	w.press("Choose")
	w.see("Saved on this computer")
	w.gone("Choose a folder for")
	found, err := filepath.Glob(filepath.Join(env.Folder, "*", "slack-manifest.json"))
	if err != nil || len(found) != 1 {
		t.Fatalf("the manifest was saved as %v, %v", found, err)
	}
	content, err := os.ReadFile(found[0])
	if err != nil || !json.Valid(content) {
		t.Fatalf("the manifest is not valid JSON: %v", err)
	}
}

func TestCatalogAndNotices(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "chatapps", "catalog", wide)
	w.see("Catalog")
	w.Advance(time.Second)
	time.Sleep(2 * time.Second)
	w.Advance(time.Second)
	w.print()
	w.tab("Needs attention")
	w.see("Nothing needs your attention")
	w.print()

	// The catalog comes from the network, so this test uses a made-up entry. The server refuses to install it.
	app := &setupv1.CatalogApp{Name: "gull", Title: "Gull post", Badge: "verified", Summary: "Letters by gull.",
		Disclosure: "Gulls read what they carry.", Install: "/extensions install gull", Needs: []string{"GULL_TOKEN"}}
	w.Act(func() { env.Push(app.GetTitle(), catalogPage(app)) })
	w.see("Gulls read what they carry")
	w.print()
	w.Press("i")
	w.see("with your permissions")
	w.press("Install")
	w.see("Failed after")
	w.print()
	w.press("Close")
	w.Act(func() { env.Push("ntfy", appPage("ntfy")) })
	w.see("Connection")
	w.Act(func() { fix(env, &gatewayv1.App{Name: "ntfy", Title: "ntfy"}) })
	w.see("Do what ntfy needs")
	w.press("Fix it")
	w.see("Failed after")
	w.print()
}

func TestHandoff(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "chatapps", "handoff", wide)
	w.see("The chat has no session")
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(), &sessionsv1.CreateRequest{Directory: env.Folder})
	if err != nil {
		t.Fatal(err)
	}
	w.Act(func() { env.SetSession(kit.Session{ID: made.GetSession().GetId(), Title: "Harbor plans"}) })
	w.see("The session was not handed off")
	w.print()
	w.Press("m")
	w.see("No chat app is turned on")

	// If the app is not connected, the session waits. Either the app connects later, or the user stops the handoff.
	topic := newTopic(t)
	topic.fail(true)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.home_channel", Value: "harbor"},
		icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w.see("Needs attention")
	hand := func() {
		w.Advance(20 * time.Second)
		w.Press("m")
		w.see("Hand off the session to a chat app")
		w.Press("enter")
		w.see("Continue \"Harbor plans\"")
		w.press("Hand off")
	}
	w.Advance(time.Second)
	time.Sleep(time.Second)
	hand()
	w.see("Waiting for an icebath process")
	w.print()
	w.press("Stop waiting")
	w.see("keeps the reason you enter")
	w.write("Reason", "The tide is out.")
	w.press("Stop waiting")
	w.see("The tide is out.")
	w.print()
	topic.fail(false)
	hand()
	w.see("Moved to the home chat")
	w.print()
}
