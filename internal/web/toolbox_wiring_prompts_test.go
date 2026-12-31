package web

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
)

// TestToolboxMcpAskedFor answers a request of the agent to connect a server, from the page of the servers, and sees how it ended.
func TestToolboxMcpAskedFor(t *testing.T) {
	issues := wiringNewMCP(t, &wiringMCP{Key: "key-one"})
	m := newModel(t)
	m.On("connect the issues", say{Tool: "manage_connections", Args: map[string]any{"action": "install", "connectors": []any{"issues"}}}, say{Text: "Connected."})
	r := open(t, options{Path: "mcp?tab=connections", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		wiringCatalog(r, map[string]string{"issues": "manifest_version: 1\nname: issues\ndescription: Issues\nsource: https://docs.example.test/issues\ntransport:\n  type: http\n  url: " + issues.URL + "\nauth:\n  type: api_key\n  env:\n    - name: MCP_ISSUES_API_KEY\n      prompt: Your API key\n      required: true\n      secret: true\n"})
	}})
	// The server forgets a request once it ended, and the page keeps what it had.
	r.Allow("McpService/Snapshot")
	r.See("Nothing asks to be connected")
	r.Press("Escape")
	// The agent asks in a prompt only while a window follows the connections of that one conversation, as a conversation that shows does.
	session := begin(r, "Say hello.")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	followed, err := mcpv1connect.NewMcpServiceClient(r.Conn).Watch(ctx, &mcpv1.WatchRequest{Session: session})
	if err != nil {
		t.Fatal(err)
	}
	defer followed.Close()
	if _, err := followed.Receive(); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the first answer", func() bool { return len(m.Asked()) == 1 })
	begin(r, "Please connect the issues.", session)
	r.Until("the request", wiringPage+`.querySelector('.tabbody .ask .connect')?.innerText.includes('issues')`)
	r.Shot("mcp-asked-for")
	r.Reach("Check it again now")
	r.Press("Enter")
	r.Until("that the server looks again", wiringPage+`.querySelector('.tabbody .outcome.good')`)
	r.ReachBack("Your API key")
	r.Type("key-one")
	r.Reach("Connect")
	r.Press("Enter")
	r.Eventually("the server", func() bool { return wiringServer(r, "issues").GetState() == "connected" })
	r.Until("how it ended", wiringPage+`.querySelector('.tabbody .line .st')?.innerText.length > 3 && !`+wiringPage+`.querySelector('.tabbody .ask')`)
	r.Shot("mcp-asked-for-ended")
}

// TestToolboxMcpEvents pauses, resumes and removes an event subscription and forgets an approval. The subscriptions are what the server keeps of them
// in the profile, since only a vendor's server with events makes one.
func TestToolboxMcpEvents(t *testing.T) {
	r := open(t, options{Path: "mcp?tab=events", Prepare: func(r *rig) {
		at := time.Now().Add(-time.Hour)
		data, _ := json.Marshal(map[string]any{
			"subscriptions": map[string]any{"route-a": map[string]any{"route": "route-a", "server": "issues", "event": "issue.created", "arguments": map[string]any{"team": "door"}, "instructions": "Say who made it.", "deliver": "local", "created_at": at, "granted_at": at, "refresh_before": at.Add(48 * time.Hour), "deliveries": 3, "last_delivery": at, "paused": "person"}},
			"grants":        []any{map[string]any{"server": "issues", "event": "issue.closed", "deliver": "local", "approved_at": at}},
		})
		if err := os.WriteFile(filepath.Join(r.Dir, "profiles", "default", "mcp_event_subscriptions.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}})
	client := mcpv1connect.NewMcpServiceClient(r.Conn)
	events := func() *mcpv1.EventsResponse { return ask(r, client.Events, &mcpv1.EventsRequest{}) }
	r.Until("the subscription", wiringPage+`?.querySelector('.tabbody .dh h2')?.innerText === 'issue.created'`)
	r.Press("Escape")
	r.Shot("mcp-events")
	r.Reach("Forget")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Forget this approval?')`)
	r.ReachBack("Forget it")
	r.Press("Enter")
	r.Eventually("no approval", func() bool { return len(events().GetGrants()) == 0 })
	r.Until("the page without it", `!`+inDialog+` && !`+wiringPage+`.querySelector('.tabbody').innerText.includes('issue.closed of') && `+wiringPage+`.querySelector('.tabbody .outcome')`)
	r.Press("p")
	r.Eventually("it going on", func() bool { return events().GetSubscriptions()[0].GetPaused() == "" })
	r.Until("that it can be paused", wiringPage+`.querySelector('.tabbody .outcome.good')?.innerText.includes('Resumed') && [...`+wiringPage+`.querySelectorAll('.tabbody .dh button')].some(b => b.innerText.startsWith('Pause'))`)
	r.Press("p")
	r.Eventually("it paused", func() bool { return events().GetSubscriptions()[0].GetPaused() == "person" })
	r.Until("that it can go on", wiringPage+`.querySelector('.tabbody .outcome.good')?.innerText.includes('Paused') && [...`+wiringPage+`.querySelectorAll('.tabbody .dh button')].some(b => b.innerText.startsWith('Resume'))`)
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Stop following')`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no subscription", func() bool { return len(events().GetSubscriptions()) == 0 })
}
