package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

// msgRelay is the part of a relay connector on loopback that keeps linked accounts: it mints link codes, says how each stands and links the
// account that uses one. It takes no relay connection, so the server's link to it stays down.
type msgRelay struct {
	URL string

	mu       sync.Mutex
	minted   []string
	used     []string
	accounts []string
}

func msgConnector(t *testing.T) *msgRelay {
	c := &msgRelay{}
	server := httptest.NewServer(http.HandlerFunc(c.answer))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	c.URL = server.URL
	return c
}

// Use links the account the way the shared bot does when somebody sends it the code.
func (c *msgRelay) Use(code, account string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.used, c.accounts = append(c.used, code), append(c.accounts, account)
}

func (c *msgRelay) answer(w http.ResponseWriter, r *http.Request) {
	var body struct{ Platform, Code, PlatformUserID string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	c.mu.Lock()
	defer c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/manage/access/list":
		reply(map[string]any{"managedBy": "connector"})
	case "/manage/link":
		c.minted = append(c.minted, "LINK-4821")
		reply(map[string]any{"code": "LINK-4821", "expiresAt": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339)})
	case "/manage/link/state":
		state := "pending"
		if slices.Contains(c.used, body.Code) {
			state = "inactive"
		}
		reply(map[string]any{"state": state})
	case "/manage/link-status":
		accounts := []any{}
		for _, id := range c.accounts {
			accounts = append(accounts, map[string]any{"platformUserId": id, "displayName": "Robin", "linkedAt": time.Now().UTC().Format(time.RFC3339)})
		}
		reply(map[string]any{"statuses": []any{map[string]any{"platform": "telegram", "accounts": accounts}}})
	case "/manage/unlink":
		c.accounts = slices.DeleteFunc(c.accounts, func(id string) bool { return id == body.PlatformUserID })
		reply(map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}
