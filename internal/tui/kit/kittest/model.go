package kittest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Reply is the test model's answer to a request: text, or a call to one of the agent's tools.
type Reply struct {
	Text  string        // Answer text, sent in pieces of a few characters
	Tool  string        // Name of the tool to call instead of answering with text
	Args  string        // The tool call's arguments, as JSON
	Pause time.Duration // Time between two pieces
}

// Asked is a request that the test model received.
type Asked struct {
	Messages []map[string]any // The conversation, with the latest message last
}

// Last returns the latest message's role and text.
func (a Asked) Last() (role, text string) {
	if len(a.Messages) == 0 {
		return "", ""
	}
	last := a.Messages[len(a.Messages)-1]
	role, _ = last["role"].(string)
	switch content := last["content"].(type) {
	case string:
		text = content
	case []any:
		for _, part := range content {
			if p, ok := part.(map[string]any); ok {
				if s, ok := p["text"].(string); ok {
					text += s
				}
			}
		}
	}
	return role, text
}

// Model gives env's server a model provider that answers every request with the result of reply, and makes its model the default
// for new sessions. If reply is nil, every answer is "Hello from the model."
func Model(t testing.TB, env *kit.Env, reply func(Asked) Reply) {
	t.Helper()
	if reply == nil {
		reply = func(Asked) Reply { return Reply{Text: "Hello from the model."} }
	}
	var calls sync.Mutex
	n := 0
	ended := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/v1/models"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"model-a","object":"model"},{"id":"model-b","object":"model"}]}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var request struct {
				Messages []map[string]any `json:"messages"`
				Stream   bool             `json:"stream"`
			}
			_ = json.Unmarshal(body, &request)
			answer := reply(Asked{Messages: request.Messages})
			calls.Lock()
			n++
			id := fmt.Sprintf("call_%d", n)
			calls.Unlock()
			if !request.Stream {
				w.Header().Set("Content-Type", "application/json")
				message := map[string]any{"role": "assistant", "content": answer.Text}
				finish := "stop"
				if answer.Tool != "" {
					finish = "tool_calls"
					message["tool_calls"] = []any{map[string]any{"id": id, "type": "function",
						"function": map[string]any{"name": answer.Tool, "arguments": answer.Args}}}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "object": "chat.completion", "model": "model-a",
					"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}},
					"usage":   map[string]any{"prompt_tokens": 5, "completion_tokens": 5, "total_tokens": 10}})
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(delta map[string]any, finish any) {
				chunk, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "model": "model-a",
					"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
				fmt.Fprintf(w, "data: %s\n\n", chunk)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			finish := "stop"
			if answer.Tool != "" {
				finish = "tool_calls"
				send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function",
					"function": map[string]any{"name": answer.Tool, "arguments": answer.Args}}}}, nil)
			} else {
				text := []rune(answer.Text)
				for len(text) > 0 {
					piece := text[:min(len(text), 12)]
					text = text[len(piece):]
					send(map[string]any{"role": "assistant", "content": string(piece)}, nil)
					if answer.Pause > 0 {
						// A stopped reply and a finished test do not wait for the remaining pieces.
						select {
						case <-time.After(answer.Pause):
						case <-r.Context().Done():
							return
						case <-ended:
							return
						}
					}
				}
			}
			send(map[string]any{}, finish)
			fmt.Fprint(w, "data: {\"id\":\""+id+"\",\"object\":\"chat.completion.chunk\",\"model\":\"model-a\",\"choices\":[],"+
				"\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":5,\"total_tokens\":10}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(func() {
		close(ended)
		ts.Close()
	})
	ctx := context.Background()
	providers := providerv1connect.NewProviderServiceClient(env.Conn())
	if _, err := providers.Add(ctx, &providerv1.AddRequest{Spec: "custom", Name: "fake", BaseUrl: ts.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := providers.SetDefaultModel(ctx, &providerv1.SetDefaultModelRequest{Provider: "fake", Model: "model-a"}); err != nil {
		t.Fatal(err)
	}
}
