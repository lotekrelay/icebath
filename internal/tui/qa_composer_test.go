package tui_test

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// qaModel is an OpenAI-compatible endpoint that holds each reply until release is called.
func qaModel(t *testing.T) (url string, release func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"qa-model","object":"model"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","model":"qa-model","choices":[{"index":0,"delta":{"role":"assistant","content":"Working on it"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-gate:
		case <-req.Context().Done():
			return
		}
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","model":"qa-model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(func() { release(); srv.Close() })
	return srv.URL + "/v1", release
}

// TestQAComposer drives completion, attachments, the queue, and workspace files against a live isolated server.
func TestQAComposer(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	work := filepath.Join(t.TempDir(), "demo")
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Demo\n\nA small project.\n")
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	write("docs/design notes.md", "Notes\n")
	write(".git/HEAD", "ref: refs/heads/feature/login\n")
	pic := image.NewRGBA(image.Rect(0, 0, 64, 48))
	f, err := os.Create(filepath.Join(work, "chart one.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, pic); err != nil {
		t.Fatal(err)
	}
	f.Close()
	t.Chdir(work)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()

	model, release := qaModel(t)
	conn, err := runtime.Services().Providers.Connect(ctx, &providerv1.ConnectRequest{Spec: "custom", BaseUrl: model, Fields: map[string]string{"api_key": "sk-qa-0123456789abcdef"}})
	if err != nil {
		t.Fatalf("Connect provider: %v", err)
	}
	if _, err := runtime.Services().Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: conn.GetProvider().GetName(), Model: "qa-model"}); err != nil {
		t.Fatalf("SetPrimary: %v", err)
	}
	runtime.RefreshProviders()

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	shows := func(txt string) bool { return len(h.Find(utility.Query{Text: txt})) > 0 }
	// The debounce runs on real time, so waiting polls instead of advancing the clock.
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		end := time.Now().Add(15 * time.Second)
		for !cond() {
			if time.Now().After(end) {
				savePNG(t, h, qaDir, "composer_failure.png")
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(10 * time.Millisecond)
			h.Advance(16 * time.Millisecond)
		}
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, "composer_"+name+".png")
	}
	small := func(name string) {
		t.Helper()
		h.Resize(style.Size{W: 80, H: 24})
		shot(name + "_80x24")
		h.Resize(style.Size{W: 144, H: 44})
		h.Advance(60 * time.Millisecond)
	}
	attached := func() []*agentv1.Staged {
		tr := runtime.SessionStore.Get().Transcript
		if tr == nil {
			return nil
		}
		return tr.Attached().GetStaged()
	}
	queue := func() []*agentv1.Pending {
		tr := runtime.SessionStore.Get().Transcript
		if tr == nil {
			return nil
		}
		return tr.Queue().GetMessages()
	}
	clear := func() {
		h.Press("ctrl+a")
		h.Press("backspace")
		h.Advance(60 * time.Millisecond)
	}
	palette := func(name, item string) {
		t.Helper()
		h.Press("ctrl+k")
		waitFor("palette", func() bool { return has("command-palette-search") })
		h.Type(name)
		h.Advance(60 * time.Millisecond)
		clickID(t, h, "pal-item-"+item)
	}

	waitFor("slash commands", func() bool { return len(runtime.ShellStore.Get().SlashCommands) > 0 })
	clickID(t, h, "chat-composer")

	// Slash command names, then arguments.
	h.Type("/mo")
	waitFor("command completions", func() bool { return has("composer-offer-/model") })
	shot("01_slash_dark")
	small("01_slash")
	h.Press("alt+t")
	shot("01_slash_light")
	h.Press("alt+t")
	h.Press("esc")
	waitFor("completions to close", func() bool { return !has("composer-complete") })
	clear()
	h.Type("/voi")
	waitFor("voice completion", func() bool { return has("composer-offer-/voice") })
	h.Press("tab")
	waitFor("argument completions", func() bool { return has("composer-complete") && !has("composer-offer-/voice") })
	shot("02_arguments_dark")
	h.Press("esc")
	clear()

	// References.
	h.Type("look at @")
	waitFor("reference kinds", func() bool { return has("composer-complete") && shows("@file:") })
	shot("03_references_dark")
	h.Type("file:READ")
	waitFor("file completion", func() bool { return has("composer-offer-README.md") })
	h.Press("enter")
	waitFor("accepted reference", func() bool { return shows("look at @file:README.md") && !has("composer-complete") })
	if runtime.SessionStore.Get().SessionID != "" {
		t.Fatalf("Enter on a completion sent the message")
	}
	clear()

	// Link preview: the isolated server has no Linear key, so the server's reason shows.
	h.Type("https://linear.app/acme/issue/ENG-12")
	waitFor("link preview", func() bool { return shows("LINEAR_API_KEY") })
	shot("04_preview_dark")
	clear()
	if os.Getenv("ICEBATH_QA_NETWORK") != "" {
		h.Type("https://github.com/cli/cli/pull/1")
		waitFor("pull request preview", func() bool { return has("composer-preview-attach") })
		shot("05_pull_request_dark")
		h.Press("tab")
		waitFor("attached pull request", func() bool { return shows("@pr:cli/cli#1") })
		clear()
	}

	// A pasted image path is staged, a session is created for it, and the text goes away.
	h.Paste("'" + filepath.Join(work, "chart one.png") + "'")
	waitFor("dropped image", func() bool { return len(attached()) == 1 && shows("chart one.png") && !shows("/demo/chart one.png") })
	palette("attach file", "attach-file")
	waitFor("attach dialog", func() bool { return has("attach-path") })
	h.Type("missing.txt")
	h.Press("enter")
	waitFor("attach error", func() bool { return shows("File not found") })
	shot("06_attach_dialog_dark")
	small("06_attach_dialog")
	clear()
	h.Type("docs/design notes.md")
	h.Press("enter")
	waitFor("attached file", func() bool { return len(attached()) == 2 && !has("attach-dialog") })
	shot("07_attachments_dark")
	clickID(t, h, "attach-remove-"+attached()[0].GetId())
	waitFor("detach", func() bool { return len(attached()) == 1 })

	// The remaining file goes with the message as a reference. The reply stays open, so more messages queue.
	clickID(t, h, "chat-composer")
	h.Type("summarize the notes")
	h.Press("enter")
	waitFor("running reply", func() bool { return runtime.SessionStore.Get().Busy && len(attached()) == 0 })
	waitFor("reference in message", func() bool { return shows("design notes.md") })
	sid := runtime.SessionStore.Get().SessionID
	for i, msg := range []string{"first follow-up", "second follow-up", "third follow-up"} {
		// Typing the first letter during a reply must keep the composer focused.
		h.Type("/queue " + msg)
		waitFor("typed text", func() bool { return shows("/queue " + msg) })
		h.Press("enter")
		waitFor("queued message", func() bool { return len(queue()) == i+1 })
	}
	shot("08_queue_dark")
	small("08_queue")

	// Completion works from the first letter while a reply runs, and Suggest offers an earlier message.
	h.Type("/mo")
	waitFor("completions during a reply", func() bool { return has("composer-offer-/model") })
	h.Press("esc")
	clear()
	h.Type("summ")
	waitFor("earlier message", func() bool { return shows("Earlier message") })
	shot("08b_suggest_dark")
	h.Press("tab")
	waitFor("accepted suggestion", func() bool { return shows("summarize the notes") && !has("composer-complete") })
	clear()
	if !runtime.SessionStore.Get().Busy {
		t.Fatalf("Esc on the completions stopped the reply")
	}

	first := queue()[0].GetId()
	clickID(t, h, "queue-down-"+first)
	waitFor("move", func() bool { return queue()[1].GetId() == first })

	clickID(t, h, "chat-composer")
	h.Type("my draft")
	clickID(t, h, "queue-edit-"+first)
	waitFor("edit mode", func() bool { return has("queue-edit-cancel-" + first) })
	shot("09_queue_edit_dark")
	clickID(t, h, "chat-composer")
	clear()
	h.Type("edited follow-up")
	h.Press("enter")
	waitFor("edited message", func() bool { return queue()[1].GetText() == "edited follow-up" && shows("my draft") })
	if queue()[1].GetId() == "" || has("queue-edit-cancel-"+first) {
		t.Fatalf("the queue row is still in edit mode")
	}

	// Stopping a reply with an unread steering message holds the queue. Send now releases it.
	steered := queue()[0].GetId()
	clickID(t, h, "queue-force-"+steered)
	waitFor("steering", func() bool { return !has("queue-force-"+steered) && shows("Steering") })
	shot("10a_queue_steering_dark")
	if _, err := runtime.Services().Agent.Stop(ctx, &agentv1.StopRequest{SessionId: sid}); err != nil {
		t.Fatal(err)
	}
	waitFor("held queue", func() bool { return has("queue-send-held") })
	shot("10_queue_held_dark")
	before := len(queue())
	clickID(t, h, "queue-send-held")
	waitFor("release", func() bool { return len(queue()) < before && !has("queue-send-held") })
	clickID(t, h, "queue-clear")
	waitFor("clear confirm", func() bool { return has("queue-clear-dialog-confirm") })
	shot("11_queue_clear_dark")
	clickID(t, h, "queue-clear-dialog-confirm")
	waitFor("empty queue", func() bool { return len(queue()) == 0 })
	release()

	// Workspace files.
	palette("workspace files", "workspace-files")
	waitFor("file list", func() bool { return has("ws-ref-README.md") && shows("feature/login") })
	shot("12_workspace_dark")
	small("12_workspace")
	clickID(t, h, "ws-rename-main.go")
	waitFor("rename field", func() bool { return has("ws-rename") })
	clear()
	h.Type("app.go")
	h.Press("enter")
	waitFor("renamed file", func() bool { return has("ws-ref-app.go") && !has("ws-rename") })
	if _, err := os.Stat(filepath.Join(work, "app.go")); err != nil {
		t.Fatal(err)
	}
	row := h.Get(utility.Query{ID: "ws-ref-README.md"}).Layout().Bounds
	h.ClickAt(style.Point{X: row.X - 40, Y: row.Y})
	waitFor("editor", func() bool { return has("ws-editor") })
	h.Press("ctrl+a")
	h.Type("# Changed")
	waitFor("typed edit", func() bool { return shows("# Changed") })
	shot("13_workspace_edit_dark")
	small("13_workspace_edit")
	clickID(t, h, "ws-back")
	waitFor("discard confirm", func() bool { return has("workspace-discard-dialog-cancel") })
	clickID(t, h, "workspace-discard-dialog-cancel")
	clickID(t, h, "ws-save")
	waitFor("saved file", func() bool {
		data, _ := os.ReadFile(filepath.Join(work, "README.md"))
		return string(data) == "# Changed"
	})
	waitFor("saved state", func() bool { return has("ws-file-rename") })
	clickID(t, h, "ws-back")
	waitFor("file list", func() bool { return has("ws-ref-docs") })
	clickID(t, h, "ws-new")
	waitFor("name field", func() bool { return has("ws-new-name") })
	h.Type("todo.txt")
	h.Press("enter")
	waitFor("new file editor", func() bool { return has("ws-editor") })
	h.Type("buy ice")
	clickID(t, h, "ws-save")
	waitFor("created file", func() bool {
		data, _ := os.ReadFile(filepath.Join(work, "todo.txt"))
		return string(data) == "buy ice"
	})
	waitFor("saved state", func() bool { return has("ws-file-ref") })
	clickID(t, h, "ws-back")
	waitFor("file list", func() bool { return has("ws-ref-docs") })
	clickID(t, h, "ws-ref-docs")
	clickID(t, h, "ws-done")
	waitFor("folder reference", func() bool { return !has("workspace-dialog") && shows("@folder:") })
	shot("14_reference_dark")
}
