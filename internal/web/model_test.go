package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"

	"connectrpc.com/connect/v2"
)

// say is one answer of a [model]. A turn that calls tools is asked again with their results, and gets the next say.
type say struct {
	Think string          // What it reasons before it answers.
	Text  string          // What it says, sent word by word.
	Tool  string          // The tool it calls: the start of the tool's name, such as "terminal".
	Args  map[string]any  // The tool's arguments.
	Pause time.Duration   // How long it waits after each word.
	Until <-chan struct{} // It says nothing more until this closes.
	Fail  int             // It answers with this HTTP status instead.
}

// model is a scripted model provider on loopback, which speaks the OpenAI chat API.
type model struct {
	URL string

	mu     sync.Mutex
	script []scripted
	asked  []string
	told   []string
}

type scripted struct {
	words string
	turns []say
}

// newModel starts a model that ends with the test. Without a script it answers "Understood."
func newModel(t *testing.T) *model {
	m := &model{}
	server := httptest.NewServer(http.HandlerFunc(m.answer))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	m.URL = server.URL + "/v1"
	return m
}

// On sets what the model answers to a message that holds words. The latest script that fits wins.
func (m *model) On(words string, turns ...say) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script = append([]scripted{{words, turns}}, m.script...)
}

// Asked returns the last user message of each request, oldest first.
func (m *model) Asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.asked...)
}

// Told returns the results of the tools the model called, oldest first.
func (m *model) Told() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.told...)
}

// Connect makes the model the default of the server behind conn, and has risky commands ask the person.
func (m *model) Connect(t *testing.T, conn *connect.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	name := m.Offer(t, conn)
	if _, err := providerv1connect.NewProviderServiceClient(conn).SetPrimary(ctx, &providerv1.SetPrimaryRequest{Provider: name, Model: "model-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := approvalsv1connect.NewApprovalsServiceClient(conn).Mode(ctx, &approvalsv1.ModeRequest{Mode: "manual"}); err != nil {
		t.Fatal(err)
	}
}

// Offer makes the model a provider of the server and leaves it to the person to choose a model of it. It returns the provider's name.
func (m *model) Offer(t *testing.T, conn *connect.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	providers := providerv1connect.NewProviderServiceClient(conn)
	specs, err := providers.Specs(ctx, &providerv1.SpecsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	name := ""
	for _, spec := range specs.GetSpecs() {
		if spec.GetNeedsAddress() && (name == "" || strings.Contains(spec.GetName(), "openai") || spec.GetName() == "custom") {
			name = spec.GetName()
		}
	}
	connected, err := providers.Connect(ctx, &providerv1.ConnectRequest{Spec: name, BaseUrl: m.URL, Fields: map[string]string{"api_key": "sk-test-0123456789abcdefghijklmnop"}})
	if err != nil {
		t.Fatal(err)
	}
	return connected.GetProvider().GetName()
}

// answer serves the models and the chat completions.
func (m *model) answer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"model-a","object":"model","owned_by":"test"},{"id":"model-b","object":"model","owned_by":"test"}]}`)
		return
	}
	var request struct {
		Stream   bool
		Messages []struct {
			Role    string
			Content any
		}
		Tools []struct{ Function struct{ Name string } }
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	last, answered := "", 0
	var told []string
	for _, message := range request.Messages {
		switch message.Role {
		case "user":
			text, _ := json.Marshal(message.Content)
			last, answered = string(text), 0
		case "assistant":
			answered++
		case "tool":
			text, _ := json.Marshal(message.Content)
			told = append(told, string(text))
		}
	}
	if !request.Stream {
		fmt.Fprint(w, `{"id":"x","object":"chat.completion","model":"model-a","choices":[{"index":0,"message":{"role":"assistant","content":"A short title"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`)
		return
	}
	now := say{Text: "Understood."}
	m.mu.Lock()
	m.asked = append(m.asked, last)
	if len(told) > len(m.told) {
		m.told = told
	}
	for _, s := range m.script {
		if strings.Contains(last, s.words) {
			if answered < len(s.turns) {
				now = s.turns[answered]
			}
			break
		}
	}
	m.mu.Unlock()
	if now.Fail != 0 {
		w.WriteHeader(now.Fail)
		fmt.Fprint(w, `{"error":{"message":"The scripted model failed.","type":"invalid_request_error","code":"scripted"}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(delta any, finish any) {
		chunk, _ := json.Marshal(map[string]any{"id": "x", "object": "chat.completion.chunk", "model": "model-a",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		fmt.Fprintf(w, "data: %s\n\n", chunk)
		w.(http.Flusher).Flush()
	}
	if now.Think != "" {
		send(map[string]string{"reasoning_content": now.Think}, nil)
	}
	if now.Until != nil {
		select {
		case <-now.Until:
		case <-r.Context().Done():
			return
		}
	}
	for _, word := range strings.SplitAfter(now.Text, " ") {
		send(map[string]string{"content": word}, nil)
		time.Sleep(now.Pause)
	}
	if now.Tool == "" {
		send(map[string]string{}, "stop")
	} else {
		name := now.Tool
		for _, tool := range request.Tools {
			if strings.HasPrefix(tool.Function.Name, now.Tool) {
				name = tool.Function.Name
				break
			}
		}
		args, _ := json.Marshal(now.Args)
		send(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprintf("call-%d", time.Now().UnixNano()), "type": "function",
			"function": map[string]string{"name": name, "arguments": string(args)}}}}, nil)
		send(map[string]string{}, "tool_calls")
	}
	fmt.Fprint(w, "data: {\"id\":\"x\",\"object\":\"chat.completion.chunk\",\"model\":\"model-a\",\"choices\":[],\"usage\":{\"prompt_tokens\":1200,\"completion_tokens\":90,\"total_tokens\":1290}}\n\ndata: [DONE]\n\n")
}
