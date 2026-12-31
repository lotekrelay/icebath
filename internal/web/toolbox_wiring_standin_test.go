package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// wiringMCP is an MCP server on loopback that answers over the Streamable HTTP transport. It is what a server of a vendor is to icebath.
type wiringMCP struct {
	URL    string        // Where MCP clients reach it.
	Origin string        // Where it stands.
	Key    string        // The token it wants of every request, empty for none.
	OAuth  bool          // It wants a sign-in, and gives out Key once the person agreed.
	Agree  chan struct{} // Closed once the person agrees on the sign-in page. Nil agrees at once.

	mu     sync.Mutex
	called []string
	asked  int
}

// wiringTools are the tools the stand-in offers.
var wiringTools = []map[string]any{
	{"name": "list_issues", "description": "Find issues by team, state, label or text", "annotations": map[string]any{"readOnlyHint": true}},
	{"name": "get_issue", "description": "Read one issue with its comments and branch name", "annotations": map[string]any{"readOnlyHint": true, "openWorldHint": true}},
	{"name": "create_issue", "description": "Create an issue with labels, a cycle and an assignee", "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false}},
	{"name": "delete_issue", "description": "Remove an issue for good", "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true}},
	{"name": "say_hello", "description": "Greets <img src=x onerror=\"document.title='run'\"> the caller"},
}

// wiringNewMCP starts a stand-in that ends with the test.
func wiringNewMCP(t *testing.T, m *wiringMCP) *wiringMCP {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Cleanup(server.CloseClientConnections)
	m.Origin, m.URL = server.URL, server.URL+"/mcp"
	answer := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if m.Key != "" && r.Header.Get("Authorization") != "Bearer "+m.Key {
			if m.OAuth {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+m.Origin+`/.well-known/oauth-protected-resource"`)
			}
			answer(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var request struct {
			ID     any
			Method string
			Params struct {
				Name            string
				ProtocolVersion string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if request.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch request.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-a")
			result = map[string]any{"protocolVersion": request.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}, "prompts": map[string]any{}, "resources": map[string]any{}}, "serverInfo": map[string]any{"name": "stand-in", "version": "1"}}
		case "tools/list":
			tools := make([]map[string]any, len(wiringTools))
			for i, tool := range wiringTools {
				tools[i] = map[string]any{"name": tool["name"], "description": tool["description"], "annotations": tool["annotations"],
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string", "description": "What it is about"}}}}
				if tool["annotations"] == nil {
					delete(tools[i], "annotations")
				}
			}
			result = map[string]any{"tools": tools}
		case "prompts/list":
			result = map[string]any{"prompts": []any{map[string]any{"name": "triage"}}}
		case "resources/list":
			result = map[string]any{"resources": []any{map[string]any{"name": "teams", "uri": "issues://teams"}, map[string]any{"name": "labels", "uri": "issues://labels"}}}
		case "resources/templates/list":
			result = map[string]any{"resourceTemplates": []any{}}
		case "tools/call":
			m.mu.Lock()
			m.called = append(m.called, request.Params.Name)
			m.mu.Unlock()
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ISSUE-1 The door is stuck"}}}
		case "ping":
			result = map[string]any{}
		default:
			answer(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
			return
		}
		answer(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	})
	if !m.OAuth {
		return m
	}
	resource := func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, map[string]any{"resource": m.URL, "authorization_servers": []string{m.Origin}, "scopes_supported": []string{"read"}})
	}
	mux.HandleFunc("/.well-known/oauth-protected-resource", resource)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", resource)
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, map[string]any{"issuer": m.Origin, "authorization_endpoint": m.Origin + "/authorize", "token_endpoint": m.Origin + "/token", "registration_endpoint": m.Origin + "/register",
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var client map[string]any
		_ = json.NewDecoder(r.Body).Decode(&client)
		client["client_id"], client["token_endpoint_auth_method"] = "client-a", "none"
		answer(w, http.StatusCreated, client)
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.asked++
		m.mu.Unlock()
		if m.Agree != nil {
			select {
			case <-m.Agree:
			case <-r.Context().Done():
				return
			}
		}
		back := r.URL.Query().Get("redirect_uri")
		joint := "?"
		if strings.Contains(back, "?") {
			joint = "&"
		}
		http.Redirect(w, r, fmt.Sprintf("%s%scode=code-a&state=%s", back, joint, r.URL.Query().Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, map[string]any{"access_token": m.Key, "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-a", "scope": "read"})
	})
	return m
}

// Called returns the tools clients ran, oldest first.
func (m *wiringMCP) Called() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.called...)
}

// Asked reports how often the sign-in page was opened.
func (m *wiringMCP) Asked() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.asked
}
