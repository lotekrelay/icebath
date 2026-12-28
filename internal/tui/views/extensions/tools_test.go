package extensions

import (
	"context"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestParseTools(t *testing.T) {
	for arg, want := range map[string]toolsAim{
		"":                {tab: tabTools},
		"list":            {tab: tabSets},
		"search a file":   {tab: tabSearch, ref: "a file"},
		"place telegram":  {tab: tabPlaces, ref: "telegram"},
		"Long sessions":   {tab: tabTools, ref: "Long sessions", find: true},
		"enable terminal": {tab: tabTools},
	} {
		if got := parseTools(arg); got != want {
			t.Errorf("parseTools(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

// TestTools turns a tool group off and on, and opens the other tabs.
func TestTools(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "tools", "", wide)
	w.see("Files")
	w.print("groups")
	w.to("tools", "Files")
	w.see("Turn all off")
	w.print("group")
	w.Press("f")
	w.see("Tools turned off")
	w.see("Turn all on")
	w.gone("Turn all off")
	w.Press("t")
	w.see("Tools turned on")
	w.see("Turn all off")
	w.Press("n")
	w.gone("Turn all on")
	w.back()
	w.see("All tools")
	w.Advance(time.Second)
	w.see("All tools")

	w.to("tools", "read_file")
	w.see("Description for the model")
	w.print("tool")

	w.to("tools", "list")
	w.see("Contents")
	w.print("toolsets")

	w.to("tools", "place local")
	w.see("Origin")
	w.print("place")
	w.Press("f")
	w.see("Turn off in")
	w.Type("terminal")
	w.Advance(time.Second)
	w.print("choose")
	w.Press("enter")
	w.see("You turned off          terminal")
	w.Press("d")
	w.see("All your changes")
	w.Press("y")
	w.gone("You turned off")

	w.to("tools", "search read a file, run a command")
	w.see("Description for the model")
	w.print("search")

	w.to("tools", "")
	w.see("All tools")
	w.tab("Recorded")
	w.see("use these tools on their own")
	w.print("recorded")
	w.tab("Environment")
	w.see("Server rules")
	w.print("environment")
}

// TestSaved reads a tool's output that was saved because it was too large.
func TestSaved(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, func(a kittest.Asked) kittest.Reply {
		if role, _ := a.Last(); role == "tool" {
			return kittest.Reply{Text: "All done."}
		}
		return kittest.Reply{Tool: "terminal", Args: `{"command": "seq 1 60000"}`}
	})
	w := open(t, env, "tools", "", wide)
	w.see("All tools")
	w.tab("Saved output")
	w.see("The chat does not have a session yet")

	ctx := context.Background()
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(ctx, &sessionsv1.CreateRequest{Directory: env.Folder})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	if _, err := agentv1connect.NewAgentServiceClient(env.Conn()).Send(ctx,
		&agentv1.SendRequest{SessionId: id, Text: "Count."}); err != nil {
		t.Fatal(err)
	}
	saved := func() bool {
		limit := int32(50)
		page, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Page(ctx,
			&sessionsv1.PageRequest{Id: id, View: "all", Limit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page.GetMessages() {
			if len(m.GetResult().GetSaved()) > 0 {
				return true
			}
		}
		return false
	}
	for range 400 {
		if saved() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	env.SetSession(kit.Session{ID: id, Title: "Session A", Folder: env.Folder})
	w.see("terminal")
	w.print("saved outputs")
	w.press("Read by path")
	w.see("The path from the tool's result")
	w.press("Cancel")
	w.Click(w.Get(utility.Query{Role: "row", Text: "terminal"}))
	w.see("60000")
	w.print("saved output")
}
