package tui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// turnsModel is a chat completions server: "slow" answers stream until cancelled, "delegate" starts two subagents.
func turnsModel(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qa-model","object":"model","context_length":200000}]}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		role, last := "", ""
		for _, m := range body.Messages {
			if m.Role == "user" || m.Role == "tool" {
				raw, _ := json.Marshal(m.Content)
				role, last = m.Role, string(raw)
			}
		}
		if !body.Stream {
			_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","model":"qa-model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Short answer."}}],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(delta map[string]any, finish any) {
			data, _ := json.Marshal(map[string]any{"id": "c", "object": "chat.completion.chunk", "model": "qa-model",
				"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		switch {
		case role == "user" && strings.Contains(last, "delegate"):
			args := `{"tasks":[{"goal":"slow: list the Go packages"},{"goal":"slow: read the changelog"}]}`
			send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": "delegate_task", "arguments": args}}}}, nil)
			send(map[string]any{}, "tool_calls")
		case role == "user" && strings.Contains(last, "slow"):
			for i := 0; i < 300; i++ {
				send(map[string]any{"role": "assistant", "content": fmt.Sprintf("Step %d. ", i+1)}, nil)
				select {
				case <-req.Context().Done():
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
			send(map[string]any{}, "stop")
		default:
			send(map[string]any{"role": "assistant", "content": "The bridge handshake is in `device.go`."}, nil)
			send(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestQATurns drives steering, side questions, message actions, subagents and running sessions against a live server.
func TestQATurns(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	model := turnsModel(t)
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()
	added, err := svcs.Providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "qa", BaseUrl: model.URL + "/v1"})
	if err != nil {
		t.Fatalf("add provider: %v", err)
	}
	t.Logf("provider: %v", added)
	if _, err := svcs.Providers.SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: "qa", Model: "qa-model"}); err != nil {
		t.Fatalf("set primary: %v", err)
	}

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				KittyGraphics: false,
				RoundedCaps:   false,
				MouseSGR:      true,
				UnicodeCore:   true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	hasText := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	snap := func() rt.SessionSnapshot { return runtime.SessionStore.Get() }
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !cond() && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		if !cond() {
			for _, e := range snap().Transcript.Entries() {
				t.Logf("entry %v %d %q %q", e.Message.GetRole(), e.Message.GetId(), e.Message.GetText(), e.Notice)
			}
			savePNG(t, h, qaDir, "turns_fail.png")
			t.Logf("live %v busy %v", snap().Live, snap().Busy)
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	closed := func(id string) {
		t.Helper()
		for i := 0; i < 20 && has(id); i++ {
			h.Advance(100 * time.Millisecond)
		}
		if has(id) {
			t.Fatalf("%s is still open", id)
		}
	}
	entries := func() (user, reply *sessionsv1.Message) {
		tr := snap().Transcript
		if tr == nil {
			return nil, nil
		}
		for _, e := range tr.Entries() {
			switch e.Message.GetRole() {
			case sessionsv1.Role_ROLE_USER:
				user = e.Message
			case sessionsv1.Role_ROLE_ASSISTANT:
				reply = e.Message
			}
		}
		return user, reply
	}
	notedKind := func(kind agentv1.NoticeKind) bool {
		if tr := snap().Transcript; tr != nil {
			for _, e := range tr.Entries() {
				if e.Noted.GetKind() == kind {
					return true
				}
			}
		}
		return false
	}
	compose := func(txt string) {
		t.Helper()
		clickID(t, h, "chat-composer")
		h.Type(txt)
	}
	command := func(label string) {
		t.Helper()
		h.Press("ctrl+k")
		h.Advance(60 * time.Millisecond)
		h.Type(label)
		h.Press("enter")
		h.Advance(80 * time.Millisecond)
	}
	idle := func() bool { return snap().Transcript != nil && snap().Live && !snap().Busy }
	menuOn := func(id string) {
		t.Helper()
		at := h.Get(utility.Query{ID: id}).Layout().Bounds.Point
		at.X += 6
		at.Y++
		p := event.Pointer{Point: at, Button: event.MouseRight}
		h.Dispatch(&event.MouseEvent{Pointer: p, Action: event.MousePress})
		h.Dispatch(&event.MouseEvent{Pointer: p, Action: event.MouseRelease})
		waitFor("message menu", func() bool { return has("msg-menu") })
		h.Advance(80 * time.Millisecond)
	}

	// Run a slash command before any session exists: it answers in the dialog and starts no session.
	command("Run slash command")
	waitFor("command dialog", func() bool { return has("turn-command-dialog") })
	h.Type("/help")
	h.Press("enter")
	waitFor("command output", func() bool { return !hasText("Running /help...") && hasText("/new") })
	if snap().SessionID != "" {
		t.Fatalf("the command started a session")
	}
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_01_command_dark.png")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// First message and reply.
	compose("Where is the bridge handshake?")
	h.Press("enter")
	waitFor("first reply", func() bool { _, reply := entries(); return reply.GetId() != 0 && idle() })

	// Side question from the composer's text.
	compose("Which file was that?")
	command("Side question")
	waitFor("side answer", func() bool {
		return snap().Transcript != nil && len(snap().Transcript.Sides()) == 1 && hasText("/btw Which file was that?")
	})

	// React to the reply through its ● marker.
	_, reply := entries()
	clickID(t, h, fmt.Sprintf("msg-dot-%d", reply.GetId()))
	waitFor("reply menu", func() bool { return has("msg-menu") })
	h.Press("enter")
	waitFor("react dialog", func() bool { return has("react-dialog") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_02_react_dark.png")
	clickID(t, h, "react-👍")
	waitFor("reaction", func() bool { _, r := entries(); return len(r.GetReactions()) == 1 })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_03_side_reaction_dark.png")

	// Edit the user message from its menu.
	user, _ := entries()
	menuOn(fmt.Sprintf("msg-%d", user.GetId()))
	savePNG(t, h, qaDir, "turns_04_message_menu_dark.png")
	h.Press("enter")
	waitFor("edit dialog", func() bool { return has("turn-text-dialog") })
	h.Type(" Name the function too.")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_05_edit_dark.png")
	clickID(t, h, "turn-text-submit")
	waitFor("edited message", func() bool {
		u, r := entries()
		return strings.Contains(u.GetText(), "Name the function too.") && r.GetId() != 0 && idle()
	})
	closed("turn-text-dialog")

	// Rewind to it: the message goes back into the composer.
	user, _ = entries()
	menuOn(fmt.Sprintf("msg-%d", user.GetId()))
	h.Press("down")
	h.Press("down")
	h.Press("enter")
	waitFor("rewind dialog", func() bool { return has("turn-rewind-dialog") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_06_rewind_dark.png")
	clickID(t, h, "turn-rewind-dialog-confirm")
	waitFor("rewound session", func() bool { u, _ := entries(); return u == nil })
	waitFor("the message in the composer", func() bool { return hasText("Name the function too.") })
	clickID(t, h, "chat-composer")
	h.Press("end")
	h.Press("ctrl+u")

	// Steer and correct a running reply.
	compose("Give me a slow answer")
	h.Press("enter")
	waitFor("running reply", func() bool { return snap().Busy && snap().DraftTextLen > 0 })
	command("Steer reply")
	waitFor("steer dialog", func() bool { return has("turn-text-dialog") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_07_steer_dark.png")
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_07b_steer_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	h.Type("Keep it short")
	h.Press("enter")
	waitFor("steered notice", func() bool {
		return notedKind(agentv1.NoticeKind_NOTICE_KIND_STEERED) || snap().Transcript.Queue() != nil
	})
	closed("turn-text-dialog")
	compose("Only name the file")
	command("Correct reply")
	waitFor("redirected notice", func() bool { return notedKind(agentv1.NoticeKind_NOTICE_KIND_REDIRECTED) })
	waitFor("corrected reply", idle)
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_08_corrected_dark.png")

	// Background task.
	compose("Check the docs in the background")
	command("Background task")
	waitFor("background result", func() bool {
		for _, s := range snap().Transcript.Sides() {
			if s.GetKind() == "background" && has("side-"+s.GetTaskId()) && has("side-open-"+s.GetTaskId()) {
				return true
			}
		}
		return false
	})

	// Subagents: the tree, a transcript, steering, stopping and the pause switch.
	compose("delegate this")
	h.Press("enter")
	waitFor("subagents", func() bool { return snap().RunningSubagents == 2 && has("chat-subagents") })
	clickID(t, h, "chat-subagents")
	var subs []*agentv1.Subagent
	waitFor("subagent rows", func() bool {
		subs = snap().Transcript.Subagents()
		return has("subagents-pause") && len(subs) == 2 && has("subagent-stop-"+subs[0].GetId())
	})
	h.Advance(5 * time.Second)
	savePNG(t, h, qaDir, "turns_09_subagents_dark.png")
	clickID(t, h, "subagents-pause")
	waitFor("paused", func() bool {
		resp, err := svcs.Agent.Subagents(ctx, &agentv1.SubagentsRequest{SessionId: snap().SessionID})
		return err == nil && resp.GetPaused()
	})
	clickID(t, h, "subagent-view-"+subs[0].GetId())
	waitFor("subagent transcript", func() bool { return has("subagent-tail") && has("subagent-steer") })
	h.Type("Skip the tests")
	h.Press("enter")
	waitFor("steered subagent", func() bool { return hasText("Subagent steered") })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_10_subagent_dark.png")
	clickID(t, h, "subagent-stop")
	waitFor("stop confirm", func() bool { return has("subagent-stop-dialog") })
	clickID(t, h, "subagent-stop-dialog-confirm")
	waitFor("stopped subagent", func() bool { return snap().RunningSubagents == 1 })
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(5 * time.Second)
	savePNG(t, h, qaDir, "turns_11_subagent_80x24.png")
	clickID(t, h, "subagent-back")
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_12_subagents_80x24.png")
	h.Press("esc")
	h.Advance(80 * time.Millisecond)

	// Running sessions, seen from a new chat.
	worked := snap().SessionID
	runtime.OpenSession("")
	command("Running sessions")
	waitFor("running session row", func() bool { return has("running-open-" + worked) })
	savePNG(t, h, qaDir, "turns_13_running_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_14_running_dark.png")
	clickID(t, h, "running-open-"+worked)
	waitFor("reopened session", func() bool { return snap().SessionID == worked && snap().Transcript != nil })

	// Restart the session: the server asks first in the prompt dock.
	command("Restart session")
	waitFor("confirmation", func() bool { return len(runtime.Prompts.Store.Get().Items) == 1 })
	h.Advance(80 * time.Millisecond)
	savePNG(t, h, qaDir, "turns_15_restart_dark.png")
	ask := runtime.Prompts.Store.Get().Items[0]
	if _, err := svcs.Agent.Approve(ctx, &agentv1.ApproveRequest{SessionId: ask.SessionID, Id: ask.Approval.GetId(), Scope: agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	waitFor("new session", func() bool { return snap().SessionID != "" && snap().SessionID != worked })

	// A list that changes on the server is signalled on the change stream.
	if _, err := svcs.Projects.Create(ctx, &projectsv1.CreateRequest{Name: "QA project", Folders: []string{t.TempDir()}}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	waitFor("projects change signal", func() bool { return runtime.ShellStore.Get().Changes["projects"] > 0 })
}
