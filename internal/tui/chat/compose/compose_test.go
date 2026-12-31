package compose_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	linesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/compose"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// rig is the window with the composer on the real page, under a plain list of the messages.
type rig struct {
	*harness.Rig
	model *harness.Model
	chat  *thread.Chat
}

// place is the conversation with the composer alone. seen gets the conversation as it is drawn.
func place(seen *thread.Chat) shell.Place {
	body := component.View(func(c *state.Ctx) element.Node {
		chat := state.Use(c, thread.Current)
		*seen = chat
		var lines []element.Node
		if now, has := chat.Now(); has {
			for _, e := range now.Entries() {
				words := e.Notice
				if m := e.Message; m != nil {
					if words = m.GetShown(); words == "" {
						words = m.GetText()
					}
				}
				lines = append(lines, component.Text(words, ui.Line))
			}
		}
		main := component.Col(ui.Filling(component.Props{}), lines...)
		if chat.ID == "" && len(chat.Out) == 0 && chat.First.Due {
			main = component.Col(ui.Filling(component.Props{}), chat.First.Steps())
		}
		var panel element.Node
		switch chat.Panel {
		case thread.Queue:
			panel = compose.Queue()
		case thread.Lines:
			panel = compose.Lines()
		}
		if panel != nil {
			panel = component.Col(ui.Filling(component.Props{Key: "panel"}), panel)
		}
		return component.Col(component.Props{Style: ui.Fill}, component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}), element.Activity(panel == nil || chat.Wide, main), panel),
			component.Col(component.Props{FlexShrink: style.Off}, compose.Composer()))
	})
	return shell.Place{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return body() }) }}}}
}

func start(t *testing.T, o harness.Options) *rig {
	t.Helper()
	return startWith(t, o, func(*harness.Model) {})
}

// startWith is start with a model that prepare changes before the server knows it.
func startWith(t *testing.T, o harness.Options, prepare func(*harness.Model)) *rig {
	t.Helper()
	r := &rig{model: harness.NewModel(t), chat: &thread.Chat{}}
	prepare(r.model)
	fill := o.Prepare
	o.Places = []shell.Place{place(r.chat)}
	if !o.Joins {
		o.Prepare = func(dir string, conn link.Conn) {
			r.model.Connect(t, conn)
			skipSetup(t, conn)
			for key, value := range map[string]string{"agent.image_input_mode": "native", "agent.busy_input_mode": "queue"} {
				if _, err := configv1connect.NewConfigServiceClient(conn).Set(ctx(t), &configv1.SetRequest{Key: key, Value: value}); err != nil {
					t.Fatal(err)
				}
			}
			if fill != nil {
				fill(dir, conn)
			}
		}
	}
	r.Rig = harness.Start(t, o)
	if !o.Joins { // The first server of a window that joins another one has setup due, whose steps have the keyboard.
		r.Until("the message field", func() bool { return r.Focus() == "textbox Message" })
	}
	return r
}

// skipSetup skips first-run setup, whose steps would stand in the window and have the keyboard.
func skipSetup(t *testing.T, conn link.Conn) {
	t.Helper()
	if _, err := setupv1connect.NewSetupServiceClient(conn).Skip(ctx(t), &setupv1.SkipRequest{}); err != nil {
		t.Fatal(err)
	}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return c
}

func (r *rig) agent() agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(r.Conn)
}

// say sends a message and waits for the model to answer it.
func (r *rig) say(text string) {
	r.T.Helper()
	n := len(r.model.Asked())
	r.Type(text)
	r.Keys("enter")
	r.Until("the model to get "+text, func() bool { return len(r.model.Asked()) > n && r.chat.ID != "" })
	r.idle()
}

func (r *rig) idle() {
	r.T.Helper()
	r.Until("the reply to end", func() bool { _, has := r.chat.Now(); return has && !r.chat.Busy() })
}

// asked reports whether the model got a message with words in it.
func (r *rig) asked(words string) bool {
	return slices.ContainsFunc(r.model.Asked(), func(s string) bool { return strings.Contains(s, words) })
}

// busy starts a reply that goes on until the returned function is called.
func (r *rig) busy() (end func()) {
	r.T.Helper()
	gate := make(chan struct{})
	r.model.On("work for long", harness.Say{Text: "Done at last.", Until: gate})
	r.Type("work for long")
	r.Keys("enter")
	r.Until("a reply to run", func() bool { return r.chat.Busy() })
	return func() { close(gate) }
}

func (r *rig) queue() *agentv1.ListQueueResponse {
	r.T.Helper()
	got, err := r.agent().ListQueue(ctx(r.T), &agentv1.ListQueueRequest{SessionId: r.chat.ID})
	if err != nil {
		r.T.Fatal(err)
	}
	return got
}

func (r *rig) texts() []string {
	var all []string
	for _, m := range r.queue().GetMessages() {
		all = append(all, m.GetText())
	}
	return all
}

func (r *rig) staged() []*agentv1.Staged {
	r.T.Helper()
	if r.chat.ID == "" {
		return nil
	}
	got, err := r.agent().Attached(ctx(r.T), &agentv1.AttachedRequest{SessionId: r.chat.ID})
	if err != nil {
		r.T.Fatal(err)
	}
	return got.GetStaged()
}

func (r *rig) said() []*sessionsv1.Message {
	r.T.Helper()
	got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(ctx(r.T), &sessionsv1.GetRequest{Id: r.chat.ID})
	if err != nil {
		r.T.Fatal(err)
	}
	var all []*sessionsv1.Message
	for _, m := range got.GetMessages() {
		if m.GetRole() == sessionsv1.Role_ROLE_USER {
			all = append(all, m)
		}
	}
	return all
}

func (r *rig) draft() thread.Draft { return r.chat.Draft.Get() }

func (r *rig) holds(text string) {
	r.T.Helper()
	r.Until(fmt.Sprintf("the field to hold %q, which holds %q", text, r.draft().Text), func() bool { return r.draft().Text == text })
}

func picture() []byte {
	m := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for i := range 48 {
		m.Set(i%8, i/8, color.RGBA{uint8(i * 5), 90, 200, 255})
	}
	var out bytes.Buffer
	_ = png.Encode(&out, m)
	return out.Bytes()
}

func file(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSlashCompletion(t *testing.T) {
	r := start(t, harness.Options{})
	r.Type("/sta")
	r.See("/status")
	r.See("Show the state of this session")
	r.Shot("slash-wide")
	r.Keys("esc")
	r.Gone("Show the state of this session (")
	r.holds("/sta")
	r.Keys("ctrl+u")
	r.Type("/sta")
	r.See("Tab takes it")
	r.Keys("enter") // Takes no argument, so it runs at once.
	r.Until("the answer of /status", func() bool { return r.draft().Text == "" && r.Shows("Session") })

	// One that needs an argument waits for it.
	r.Type("/bt")
	r.See("Ask a side question")
	r.Keys("enter")
	r.holds("/btw ")
	r.Keys("enter")
	r.holds("/btw ")
	r.See("<question>")
	r.Shot("slash-argument")
	r.Keys("ctrl+u")

	// Arguments: Down chooses, Tab takes.
	r.Type("/busy ")
	r.See("steer")
	r.Type("st")
	r.Keys("enter")
	r.Until("the handling to change", func() bool { return r.chat.State().GetBusyInputMode() == "steer" })
}

func TestTypedCommandIsNotReplacedByAStaleList(t *testing.T) {
	r := start(t, harness.Options{})
	r.Type("/ste")
	r.See("/steer")
	// The rest arrives with Enter before the server can answer.
	r.Harness.Type("p-nothing")
	r.Press("enter")
	r.Until("the line to go as it was typed", func() bool { return r.Shows("/step-nothing") && r.draft().Text == "" })
}

func TestSuggestionIsTakenWithRight(t *testing.T) {
	r := start(t, harness.Options{})
	r.say("please water the plants")
	r.Type("please wat")
	r.See("please water the plants")
	r.Until("the rest of the line", func() bool { return strings.Count(r.Text(), "please water the plants") == 3 })
	r.Shot("ghost")
	r.Keys("right")
	r.holds("please water the plants")
}

func TestReferences(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "recipes", "soups"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recipes", "soups", "leek.md"), []byte("Leeks and potatoes."), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	r := start(t, harness.Options{})
	r.Type("cook @")
	r.See("@file:")
	r.Shot("references")
	r.Type("file:rec")
	r.See("recipes/")
	r.Until("a choice", func() bool { return r.Shows("Tab or Enter puts it in") })
	r.Keys("tab")
	r.holds("cook @file:recipes/")
	r.See("soups/")
	r.Keys("tab")
	r.holds("cook @file:recipes/soups/")
	r.See("leek.md")
	r.Keys("enter")
	r.holds("cook @file:recipes/soups/leek.md ")
	r.Type("for me")
	r.Keys("enter")
	r.Until("the file at the model", func() bool { return r.asked("Leeks and potatoes") })
}

// TestLongNamesShowWhole completes a file whose name is longer than its description in the narrow window.
func TestLongNamesShowWhole(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		dir := t.TempDir()
		const name = "minutes-of-the-garden-meeting.txt"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("Leeks."), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		r := start(t, o)
		r.Type("read @min")
		r.See(name)
		r.Shot("long-name" + look)
	})
}

func TestImageGoesAlong(t *testing.T) {
	r := start(t, harness.Options{})
	r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 })
	r.See("✕")
	r.Shot("chip")
	r.Type("what is this")
	r.Keys("enter")
	r.Until("the image at the model", func() bool { return r.asked("image_url") && r.asked("what is this") })
	r.Until("nothing staged", func() bool { return len(r.staged()) == 0 })
	r.idle()

	// One without words goes too, and Backspace in an empty field takes one off.
	r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 })
	r.See("Backspace takes the last attachment off")
	r.Keys("backspace")
	r.Until("nothing staged", func() bool { return len(r.staged()) == 0 })
	r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 })
	r.Keys("enter")
	r.Until("the image alone at the model", func() bool { return r.asked("User attached") })
}

// TestEnterWaitsForTheAttachment presses Enter before the server has what was pasted, without words and with some.
func TestEnterWaitsForTheAttachment(t *testing.T) {
	r := start(t, harness.Options{})
	r.Harness.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Press("enter")
	r.Until("the image alone at the model", func() bool { return r.asked("User attached") && r.asked("image_url") })
	r.idle()
	r.Harness.Paste(file(t, "notes.txt", []byte("Buy leeks.")))
	r.Press("enter")
	r.Until("the file at the model", func() bool { return r.asked("Buy leeks") })
	r.idle()
	if len(r.staged()) != 0 || r.draft().Text != "" {
		t.Fatalf("%q and %d attachments stayed.", r.draft().Text, len(r.staged()))
	}
}

func TestChipIsReachedByKeyboard(t *testing.T) {
	r := start(t, harness.Options{})
	for range 2 {
		n := len(r.staged())
		r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
		r.Until("the image to be staged", func() bool { return len(r.staged()) == n+1 })
	}
	r.Keys("shift+tab")
	if !strings.HasPrefix(r.Focus(), "button Take ") {
		t.Fatalf("Shift+Tab went to %s.", r.Focus())
	}
	r.Keys("delete")
	r.Until("one staged", func() bool { return len(r.staged()) == 1 && r.Focus() == "textbox Message" })
	r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Until("two staged", func() bool { return len(r.staged()) == 2 })
	r.Keys("ctrl+k")
	r.Type("Take every")
	r.See("Take every attachment off")
	r.Keys("enter")
	r.Until("nothing staged", func() bool { return len(r.staged()) == 0 })
}

func TestDroppedFiles(t *testing.T) {
	r := start(t, harness.Options{})
	shot := file(t, "my shot.png", picture())
	r.Drop(style.Point{X: 20, Y: 40}, event.File{Path: shot})
	r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 && r.draft().Text == "" })
	notes := file(t, "notes.txt", []byte("Buy leeks."))
	r.Paste(notes)
	r.Until("the file to be staged", func() bool { return len(r.staged()) == 2 && r.draft().Text == "" })
	r.See("notes.txt")
	r.Shot("chips")
	r.Type("read it")
	r.Keys("enter")
	r.Until("the file at the model", func() bool { return r.asked("Buy leeks") && r.asked("image_url") })
	r.idle()

	missing := file(t, "locked.png", picture())
	if err := os.Chmod(missing, 0); err != nil {
		t.Fatal(err)
	}
	r.Paste(missing)
	r.See("was not attached")
	r.Shot("refused")
	r.Until("the refusal to be said once the draft holds the path", func() bool { return r.draft().Text == missing })
	if len(r.staged()) != 0 {
		t.Fatalf("The refused path did not stay in the field: %q", r.draft().Text)
	}
	r.Keys("ctrl+u")
	folder := t.TempDir()
	r.Paste(folder)
	r.Until("a reference to the folder", func() bool { return strings.HasPrefix(r.draft().Text, "@folder:") })
}

func TestPDFAndItsPages(t *testing.T) {
	r := start(t, harness.Options{})
	r.Paste(file(t, "paper.pdf", pdf(4)))
	r.Until("the PDF to be staged", func() bool { return len(r.staged()) > 0 && r.draft().Text == "" })
	if r.staged()[0].GetDocument() == "" {
		t.Skipf("This computer has no renderer for PDF pages, so the server staged its text: %s", r.staged()[0].GetReference())
	}
	r.See("pages 1 to 4")
	r.TabTo("button", "Pages")
	r.Keys("enter")
	r.Until("the field for the pages", func() bool { return r.Focus() == "textbox Pages of paper.pdf" })
	r.Type("2-3")
	r.Keys("enter")
	r.Until("two pages", func() bool {
		all := r.staged()
		return len(all) == 2 && all[0].GetPage() == 2 && all[1].GetPage() == 3
	})
	r.See("pages 2 to 3")
	r.Shot("pdf")
}

func TestClipboard(t *testing.T) {
	bin := t.TempDir()
	image := file(t, "clip.png", picture())
	program := "#!/bin/sh\ncase \"$*\" in *list*) echo image/png;; *) cat '" + image + "';; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "wl-paste"), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("WAYLAND_DISPLAY", "stand-in")
	r := start(t, harness.Options{})
	r.Keys("alt+i")
	r.Until("the image, or why not", func() bool { return len(r.staged()) == 1 || r.Shows("✕") })
	if len(r.staged()) != 1 {
		t.Fatal(r.Text())
	}
	r.Keys("ctrl+v")
	r.Until("a second one", func() bool { return len(r.staged()) == 2 })
}

func TestClipboardThatCannotBeRead(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Keys("alt+i")
	r.See("No desktop session is available")
	r.Shot("clipboard-small")
}

func TestLongPasteFolds(t *testing.T) {
	r := start(t, harness.Options{})
	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprintf("line number %d", i))
	}
	long := strings.Join(lines, "\n")
	r.Type("look: ")
	r.Paste(long + "\x1b[31m")
	r.See("40 lines")
	r.See("Tab unfolds the paste")
	r.Shot("fold")
	r.Keys("backspace")
	r.holds("look: ")
	r.Paste(long)
	r.Paste(long)
	r.See("#2")
	r.Keys("backspace")
	r.Keys("tab")
	r.Until("the whole paste", func() bool { return strings.Contains(r.draft().Text, "line number 39") })
	r.Keys("ctrl+z")
	r.Until("the label again", func() bool { return len(r.draft().Text) < 80 })
	r.Type(" thanks")
	r.Keys("enter")
	r.Until("the paste at the model", func() bool { return r.asked(`line number 38\nline number 39 thanks`) })
	r.idle()
	m := r.said()[0]
	if !strings.HasSuffix(m.GetText(), long+" thanks") || !strings.Contains(m.GetShown(), "40 lines") {
		t.Fatalf("The message was kept as %q, shown as %q.", m.GetText(), m.GetShown())
	}
	if r.Shows("line number 38") {
		t.Fatal("The transcript shows the paste rather than its label.")
	}
}

func TestQueue(t *testing.T) {
	r := start(t, harness.Options{})
	end := r.busy()
	r.See("Alt+Enter corrects the reply now")
	for _, text := range []string{"first one", "second one", "third one", "fourth one"} {
		r.Type(text)
		r.Keys("enter")
		r.Until(text+" to wait", func() bool { return slices.Contains(r.texts(), text) })
	}
	r.See("and 1 more")
	r.Shot("strip")
	r.Type("something of mine")
	r.Keys("alt+q")
	r.Until("the panel", func() bool {
		return r.Focus() == "listbox Waiting messages" || strings.HasSuffix(r.Focus(), "Waiting messages")
	})
	r.Shot("queue")

	r.Keys("]")
	r.Until("the first to move", func() bool {
		return slices.Equal(r.texts(), []string{"second one", "first one", "third one", "fourth one"})
	})
	r.Keys("[")
	r.Until("the first to move back", func() bool {
		return slices.Equal(r.texts(), []string{"first one", "second one", "third one", "fourth one"})
	})
	r.Press("]") // Quick presses all count.
	r.Press("]")
	r.Press("]")
	r.Press("[")
	r.Until("the first to be the third", func() bool {
		return slices.Equal(r.texts(), []string{"second one", "third one", "first one", "fourth one"})
	})
	r.Press("[")
	r.Press("[")
	r.Until("the first to be back", func() bool {
		return slices.Equal(r.texts(), []string{"first one", "second one", "third one", "fourth one"})
	})
	r.Until("the panel to show it", func() bool {
		text := r.Text()
		return strings.Index(text, "first one") < strings.Index(text, "second one") && strings.Index(text, "second one") < strings.Index(text, "third one")
	})
	r.Keys("down", "x")
	r.Until("the second to go", func() bool { return slices.Equal(r.texts(), []string{"first one", "third one", "fourth one"}) })
	r.Keys("e")
	r.Until("the text in the field", func() bool { return r.Focus() == "textbox Message" && r.draft().Queued != "" })
	r.See("A waiting message.")
	r.Shot("queue-edit")
	text := r.draft().Text
	r.Type(" changed")
	r.Keys("enter")
	r.Until("the change", func() bool { return slices.Contains(r.texts(), text+" changed") })
	r.holds("something of mine") // The draft that was there comes back.

	r.Keys("alt+q")
	r.Keys("alt+q")
	r.Until("the panel again", func() bool { return strings.HasSuffix(r.Focus(), "Waiting messages") })
	r.Keys("s")
	r.Until("one to steer", func() bool {
		return slices.ContainsFunc(r.queue().GetMessages(), func(m *agentv1.Pending) bool { return m.GetState() == agentv1.PendingState_PENDING_STATE_STEERING })
	})
	r.Keys("shift+x")
	r.See("will not be sent")
	// The question is one Tab stop: the arrows choose the answer, and Cancel is chosen first.
	r.Until("the question to have the keyboard", func() bool { return r.Focus() == "button Cancel" })
	r.Shot("queue-clear")
	r.Keys("left")
	r.Until("the other answer", func() bool { return r.Focus() == "button Clear" })
	r.Keys("enter")
	r.Until("an empty queue", func() bool { return len(r.texts()) == 0 })
	r.See("Nothing waits")
	end()
}

func TestQueueSmall(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	end := r.busy()
	defer end()
	for _, text := range []string{"first one with rather more words than fit on a line of eighty columns, so it is cut", "second one"} {
		r.Type(text)
		r.Keys("enter")
		r.Until(text+" to wait", func() bool { return slices.Contains(r.texts(), text) })
	}
	r.See("and 1 more")
	r.Shot("strip-small")
	r.Keys("alt+q")
	r.See("Take out")
	r.Shot("queue-small")
	r.Keys("esc")
	r.Until("the field", func() bool { return r.Focus() == "textbox Message" })
}

// TestStopSendsTheQueue stops the reply. A queued message goes next, since only one that was to steer the stopped reply is held.
func TestStopSendsTheQueue(t *testing.T) {
	r := start(t, harness.Options{})
	defer r.busy()()
	r.Type("go on with this")
	r.Keys("enter")
	r.Until("it to wait", func() bool { return len(r.texts()) == 1 })
	r.Keys("esc")
	r.Until("it to go", func() bool { return r.asked("go on with this") && len(r.texts()) == 0 })
}

// handle sets what the conversation does with a message sent while a reply runs.
func (r *rig) handle(mode string) {
	r.T.Helper()
	if _, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).SetBusy(ctx(r.T), &agentv1.SetBusyRequest{SessionId: r.chat.ID, Mode: mode}); err != nil {
		r.T.Fatal(err)
	}
	r.Until("the handling", func() bool { return r.chat.Handling() == mode })
}

// TestHeldQueue stops the reply before the agent read a message that steers it, which holds the message, and releases it.
func TestHeldQueue(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r := start(t, o)
		end := r.busy()
		defer end()
		r.handle("steer")
		r.Type("go on with this")
		r.Keys("enter")
		r.Until("it to wait", func() bool { return len(r.texts()) == 1 })
		r.Keys("esc")
		r.Until("it to be held", func() bool { return !r.chat.Busy() && r.queue().GetHeld() != "" })
		r.See("held because")
		r.Shot("held" + look)
		r.Keys("alt+q")
		r.See("Send the held now")
		r.Shot("queue-held" + look)
		r.Keys("r")
		r.Until("it to go", func() bool { return r.asked("go on with this") })
	})
}

func TestOtherWay(t *testing.T) {
	r := start(t, harness.Options{})
	end := r.busy()
	r.Type("no, the other one")
	r.Keys("alt+enter")
	r.Until("the correction at the model", func() bool { return r.asked("no, the other one") })
	end()
	r.idle()
	r.handle("interrupt")
	end = r.busy()
	r.See("Alt+Enter queues it")
	r.Type("clear the table")
	r.Keys("alt+enter")
	r.Until("it to wait", func() bool { return slices.Equal(r.texts(), []string{"clear the table"}) })
	end()
	r.Until("it to go", func() bool { return r.asked("clear the table") })
}

func TestSideAndBackground(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("alt+x")
	r.holds("/btw ")
	r.Keys("ctrl+u")
	r.Keys("alt+z")
	r.holds("/background ")
	r.Keys("ctrl+u")
	r.say("hello")
	r.Type("what is a leek")
	r.Keys("alt+x")
	r.Until("the side question at the model", func() bool { return r.asked("what is a leek") })
	r.Type("count the plants")
	r.Keys("alt+z")
	r.Until("the background task at the model", func() bool { return r.asked("count the plants") })
	for _, m := range r.said() {
		if m.GetText() != "hello" {
			t.Fatalf("%q went into the conversation.", m.GetText())
		}
	}
}

func TestEditAndSendAgain(t *testing.T) {
	r := start(t, harness.Options{})
	r.say("first question")
	r.say("second question")
	first := r.said()[0].GetId()
	r.Act(func() { r.chat.Write(thread.Draft{Text: "first question", Edits: first}) })
	r.See("takes back its reply and the message after it")
	r.Shot("edit")
	r.Keys("esc")
	r.holds("")
	if r.draft().Edits != 0 || len(r.said()) != 2 {
		t.Fatal("Esc did not leave the conversation as it was.")
	}
	r.Act(func() { r.chat.Write(thread.Draft{Text: "first question", Edits: first}) })
	r.Type(", better")
	r.Keys("enter")
	r.Until("the conversation to go on from there", func() bool {
		all := r.said()
		return len(all) == 1 && all[0].GetText() == "first question, better"
	})
}

func TestHistory(t *testing.T) {
	entered := 0
	r := start(t, harness.Options{})
	r.Act(func() { r.chat.Log.Current = thread.Transcript{Enter: func() { entered++ }} })
	r.See("Up goes to your conversations")
	r.Keys("up")
	if entered != 1 {
		t.Fatal("Up in an empty conversation did not leave the field.")
	}
	r.say("older message")
	r.say("newer message")
	r.Keys("up")
	r.holds("newer message")
	r.Keys("up")
	r.holds("older message")
	r.Keys("down", "down")
	r.holds("")

	// Ctrl+Up works over a draft, which comes back.
	r.Type("half a thought")
	r.Keys("up")
	r.holds("half a thought")
	r.Keys("ctrl+up")
	r.holds("newer message")
	r.Keys("ctrl+down")
	r.holds("half a thought")
	r.Keys("ctrl+u")

	// Up moves inside a text of several lines.
	r.Type("one")
	r.Keys("shift+enter")
	r.Type("two")
	r.Keys("up")
	r.holds("one\ntwo")
	r.Keys("enter")
	r.Until("the message", func() bool { return r.draft().Text == "" })
	r.idle()

	// Another window has the same history.
	file, err := link.File()
	if err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(kept), "older message") {
		t.Fatalf("The history was not kept: %v %s", err, kept)
	}
	r.Act(func() { r.chat.Open("", "") })
	r.Until("a new conversation", func() bool { return r.chat.ID == "" })
	r.Keys("ctrl+up")
	r.holds("one\ntwo")
}

func TestShellLine(t *testing.T) {
	r := start(t, harness.Options{})
	r.Type("!echo leeks; exit 3")
	r.See("out of the agent's sight")
	r.Keys("enter")
	r.See("exit code 3")
	r.Shot("line")
	r.Until("the field to be empty", func() bool { return r.draft().Text == "" })
	r.Type("!echo beg''un; sleep 60")
	r.Keys("enter")
	r.See("begun")
	r.See("Esc stops it")
	r.Shot("line-running")
	r.Keys("esc")
	r.See("stopped")
	r.Until("the record", func() bool {
		all, err := linesv1connect.NewLineServiceClient(r.Conn).List(ctx(t), &linesv1.ListRequest{SessionId: r.chat.ID})
		return err == nil && len(all.GetLines()) == 2 && all.GetLines()[1].GetStopped() && all.GetLines()[0].GetCode() == 3
	})
	r.Keys("esc")
	r.Gone("begun")

	r.Keys("ctrl+k")
	r.Type("Shell lines")
	r.See("Shell lines")
	r.Keys("enter")
	r.Until("the panel", func() bool { return strings.HasSuffix(r.Focus(), "Shell lines") })
	r.Shot("lines")
	r.Keys("down")
	r.See("exit code 3")
	r.Keys("r")
	r.Until("it to run again", func() bool {
		all, err := linesv1connect.NewLineServiceClient(r.Conn).List(ctx(t), &linesv1.ListRequest{SessionId: r.chat.ID})
		return err == nil && len(all.GetLines()) == 3 && all.GetLines()[2].GetCommand() == "echo leeks; exit 3"
	})
	r.Keys("e")
	r.Until("a line in the field", func() bool { return strings.HasPrefix(r.draft().Text, "!") && r.Focus() == "textbox Message" })
}

func TestDraftsPerConversation(t *testing.T) {
	r := start(t, harness.Options{})
	r.say("hello")
	id := r.chat.ID
	r.Type("for the first")
	r.Act(func() { r.chat.Open("", "") })
	r.Until("a new conversation", func() bool { return r.chat.ID == "" && r.draft().Text == "" })
	r.Type("for the new one")
	r.Act(func() { r.chat.Open("", id) })
	r.holds("for the first")
	r.Act(func() { r.chat.Open("", "") })
	r.holds("for the new one")
}

// fresh opens a window on a server that has no model, where setup shows its steps, and goes to the field.
func fresh(t *testing.T, o harness.Options) *rig {
	t.Helper()
	seen := &thread.Chat{}
	o.Places = []shell.Place{place(seen)}
	r := &rig{model: harness.NewModel(t), chat: seen, Rig: harness.Start(t, o)}
	r.Until("the steps of setup", func() bool { return seen.First.Due && r.Focus() != "nothing" })
	if r.Focus() == "textbox Message" {
		t.Fatal("The field took the keyboard from the steps.")
	}
	r.TabTo("textbox", "Message")
	return r
}

// TestRefusedWithoutAModel sends without a model once the person skipped setup, so nothing keeps the message and it comes back.
func TestRefusedWithoutAModel(t *testing.T) {
	seen := &thread.Chat{}
	r := &rig{chat: seen, Rig: harness.Start(t, harness.Options{Places: []shell.Place{place(seen)}, Size: harness.Small,
		Prepare: func(_ string, conn link.Conn) { skipSetup(t, conn) }})}
	r.Until("the field", func() bool { return r.Focus() == "textbox Message" })
	r.Type("my words")
	r.See("What you wrote stays")
	r.Keys("enter")
	r.Until("the message to come back", func() bool { return r.draft().Why != "" && r.draft().Text == "my words" })
	r.Shot("came-back-small")
	r.Type("!")
	r.Until("the reason to go", func() bool { return r.draft().Why == "" })
}

// TestRefusedAfterAnAttachment sends without a model in a conversation an attachment started, which keeps nothing for later either.
func TestRefusedAfterAnAttachment(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r := fresh(t, o)
		r.Until("the state of the models", func() bool { k, known := r.chat.Knobs.Value(); return known && !k.GetReady() })
		if r.Shows("/providers") {
			t.Fatal("The field repeats what the steps say:\n", r.Text())
		}
		r.Act(func() { r.chat.Show(thread.Lines, "") }) // The panel hides the steps here.
		if o.Size == harness.Small {                    // A wide window shows the steps beside it.
			r.See("/providers")
		}
		r.Shot("unready-panel" + look)
		r.Keys("esc")
		r.Gone("No shell lines")
		r.TabTo("textbox", "Message")
		r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
		r.Until("the image to be staged", func() bool { return len(r.staged()) == 1 })
		r.Type("my words")
		r.See("What you wrote stays")
		r.Shot("unready" + look)
		r.Keys("enter")
		r.Until("the message to come back", func() bool { return r.draft().Why != "" && r.draft().Text == "my words" })
		r.Shot("came-back-attached" + look)
	})
}

// TestHeldByAnotherWindow opens a conversation another client made and writes in.
func TestHeldByAnotherWindow(t *testing.T) {
	id := ""
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		done, err := agentv1connect.NewAgentServiceClient(conn).Send(ctx(t), &agentv1.SendRequest{Text: "theirs", Surface: icebath.KindTUI})
		if err != nil {
			t.Fatal(err)
		}
		id = done.GetSessionId()
	}})
	r.Act(func() { r.chat.Open("", id) })
	r.Until("the conversation", func() bool { _, has := r.chat.Now(); return has })
	r.See("has this conversation open. Alt+Enter clones it")
	r.Type("mine")
	r.Keys("enter")
	r.Until("the refusal", func() bool { return r.draft().Text == "mine" && r.draft().Why != "" })
	r.Shot("held-elsewhere")
}

func TestScroll(t *testing.T) {
	r := start(t, harness.Options{})
	var did []string
	r.Act(func() {
		r.chat.Log.Current = thread.Transcript{Scroll: func(n int) { did = append(did, fmt.Sprint(n > 0, n*n == 1)) }, End: func() { did = append(did, "end") }}
	})
	r.Type("text")
	r.Keys("pgup", "pgdown", "ctrl+home", "ctrl+end")
	if !slices.Equal(did, []string{"false true", "true true", "false false", "end"}) {
		t.Fatal(did)
	}
}

// pdf returns a PDF of n empty pages.
func pdf(n int) []byte {
	var out bytes.Buffer
	var at []int
	object := func(body string) {
		at = append(at, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(at), body)
	}
	out.WriteString("%PDF-1.4\n")
	object("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := range n {
		kids += fmt.Sprintf("%d 0 R ", i+3)
	}
	object(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n))
	for range n {
		object("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, o := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, xref)
	return out.Bytes()
}
