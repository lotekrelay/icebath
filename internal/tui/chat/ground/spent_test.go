package ground_test

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// priced puts a provider in front of the scripted model that lists a price for it and serves 800 of the 1,200 tokens of each prompt from its
// cache.
func priced(t *testing.T) *harness.Model {
	t.Helper()
	model := harness.NewModel(t)
	behind := strings.TrimSuffix(model.URL, "/v1")
	door := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		ask, err := http.NewRequestWithContext(q.Context(), q.Method, behind+q.URL.RequestURI(), q.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		ask.Header = q.Header.Clone()
		got, err := http.DefaultTransport.RoundTrip(ask)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer got.Body.Close()
		answer, _ := io.ReadAll(got.Body)
		answer = bytes.ReplaceAll(answer, []byte(`"object":"model"`), []byte(`"object":"model","pricing":{"prompt":"0.000002","completion":"0.00001","input_cache_read":"0.0000002"}`))
		answer = bytes.ReplaceAll(answer, []byte(`"total_tokens":1290`), []byte(`"total_tokens":1290,"prompt_tokens_details":{"cached_tokens":800}`))
		w.Header().Set("Content-Type", got.Header.Get("Content-Type"))
		w.WriteHeader(got.StatusCode)
		_, _ = w.Write(answer)
	}))
	t.Cleanup(door.Close)
	t.Cleanup(door.CloseClientConnections)
	model.URL = door.URL + "/v1"
	return model
}

// TestSpent runs the tests of a provider with prices and a cache.
func TestSpent(t *testing.T) {
	r := startWith(t, harness.Options{}, priced(t))
	for _, s := range []step{{"cost", cost}, {"subagents", subagents}, {"image", imageLost}} {
		t.Run(s.name, func(t *testing.T) {
			r.anew(t)
			s.run(t, r)
		})
	}
}

func all(u *sessionsv1.Usage) int64 {
	return u.GetInput() + u.GetCacheRead() + u.GetCacheWrite() + u.GetOutput()
}

func money(n float64) string {
	if n < 0.01 {
		return "$" + strconv.FormatFloat(n, 'f', 4, 64)
	}
	return "$" + strconv.FormatFloat(n, 'f', 2, 64)
}

// cost compares cached tokens and what they cost with the server's count.
func cost(t *testing.T, r *rig) {
	r.say("Look at the project.")
	r.say("And once more.")
	r.say("And a third time.")
	r.open("alt+2", "Model calls")
	s := r.session()
	u := s.GetUsage()
	if u.GetCacheRead() != 2400 || u.GetEstimatedCost() <= 0 {
		t.Fatalf("The server counted %v.", u)
	}
	r.row("Read, new", u.GetInput())
	r.row("Read, cached", u.GetCacheRead())
	r.row("Together", all(u))
	r.See("About " + money(u.GetEstimatedCost()))
	r.See("At the provider's own prices.")
	r.See("67% of what the model read")
	r.Shot("usage-priced")
	r.open("alt+1", "Prompt cache")
	r.See("67% of the prompt tokens")
	if r.Shows("has not cached") {
		t.Fatalf("The cache is told to be empty.\n%s", r.Text())
	}
	r.Shot("context-cached")
}

// subagents has two replies start subagents, one of them in a worktree, and compares what each used with the session it worked in.
func subagents(t *testing.T, r *rig) {
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(r.ctx(), &configv1.SetRequest{Key: "delegation.worktree_isolation", Value: "true"}); err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	release := func() {
		if hold != nil {
			close(hold)
			hold = nil
		}
	}
	defer release()
	delegate := func(goal string) harness.Say {
		return harness.Say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": goal}}}}
	}
	r.model.On("Write in the lane", harness.Say{Tool: "write", Args: map[string]any{"path": "lane.txt", "content": "A lane.\n"}}, harness.Say{Text: "Written.", Until: hold})
	r.model.On("Count the files", harness.Say{Text: "Four."})
	r.model.On("Start the writer", delegate("Write in the lane"), harness.Say{Text: "It writes."})
	r.model.On("Start the counter", delegate("Count the files"), harness.Say{Text: "It counts."})
	r.model.On("ASYNC DELEGATION", harness.Say{Text: "All done."})
	id := func() string { return r.id() }
	r.Type("Start the writer")
	r.Keys("enter")
	agents := agentv1connect.NewAgentServiceClient(r.Conn)
	// Making a worktree and starting an agent in it takes long on a busy computer, so each step is waited for by itself.
	made := func(pattern string) func() bool {
		return func() bool {
			found, _ := filepath.Glob(filepath.Join(r.project, ".worktrees", "subagent-*", pattern))
			return len(found) == 1
		}
	}
	r.works("the end of the first reply", func() bool { return id() != "" && r.answered() })
	r.works("the worktree of the subagent", made("main.go"))
	r.works("the subagent to ask its model", func() bool { return strings.Contains(strings.Join(r.model.Asked(), " "), "WORKTREE ISOLATION") })
	r.works("what the subagent writes", made("lane.txt"))
	r.works("the server to know that it works there", func() bool {
		got, err := agents.Worktrees(r.ctx(), &agentv1.WorktreesRequest{SessionId: id()})
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range got.GetWorktrees() {
			if w.GetSubagentId() != "" {
				return true
			}
		}
		return false
	})
	r.show(thread.Folder, "")
	r.See("Subagent: Write in the lane")
	r.See("Uncommitted changes")
	if r.Shows("ISOLATION") {
		t.Errorf("The instructions of the server show as the goal.\n%s", r.Text())
	}
	r.Shot("folder-subagent")
	r.closed()
	release()
	finished := func(n int) []*sessionsv1.Session {
		var out []*sessionsv1.Session
		r.works(strconv.Itoa(n)+" subagents to end", func() bool {
			now, err := agents.Subagents(r.ctx(), &agentv1.SubagentsRequest{SessionId: id()})
			if err != nil {
				t.Fatal(err)
			}
			listed, err := sessionsv1connect.NewSessionServiceClient(r.Conn).List(r.ctx(), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Relations: []string{"subagent"}, IncludeChildren: true}})
			if err != nil {
				t.Fatal(err)
			}
			out = listed.GetSessions()
			return len(now.GetSubagents()) == 0 && len(out) == n && r.answered()
		})
		return out
	}
	finished(1)
	r.say("Start the counter")
	children := finished(2)
	r.open("alt+2", "Subagents, tokens counted apart")
	sum, calls, costs := int64(0), int64(0), 0.0
	for _, listed := range children {
		got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Get(r.ctx(), &sessionsv1.GetRequest{Id: listed.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		u := got.GetSession().GetUsage()
		if u.GetCacheRead() == 0 || u.GetEstimatedCost() == 0 {
			t.Fatalf("The subagent used %v.", u)
		}
		goal := "Count the files"
		if u.GetApiCalls() > 1 {
			goal = "Write in the lane"
		}
		r.row(goal, all(u))
		r.row(goal, u.GetApiCalls())
		r.Until("the cost of "+goal, func() bool { return r.Shows("~" + money(u.GetEstimatedCost())) })
		sum, calls, costs = sum+all(u), calls+u.GetApiCalls(), costs+u.GetEstimatedCost()
	}
	r.row("model-a, subagents", sum)
	r.See("~" + money(costs) + ".")
	if r.Shows("Helpers, counted apart") {
		t.Errorf("The cost of the subagents shows as a helper.\n%s", r.Text())
	}
	r.row("model-a, subagents", calls)
	r.Shot("usage-subagents")
}

// imageLost goes back to a message that was sent with an image. The question says that the image does not come back, and it does not.
func imageLost(t *testing.T, r *rig) {
	r.say("Look at the project.")
	var dot bytes.Buffer
	if err := png.Encode(&dot, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r.project, "dot.png")
	put(t, path, dot.String())
	r.Type("/image " + path)
	r.Keys("enter")
	r.Until("the staged image", func() bool {
		now, has := r.chat().Now()
		return has && len(now.Attached().GetStaged()) == 1
	})
	r.say("What is in this picture?")
	images := func() int {
		got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Prompts(r.ctx(), &sessionsv1.PromptsRequest{Id: r.id()})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, p := range got.GetPrompts() {
			if p.GetMedia() {
				n++
			}
		}
		return n
	}
	if images() != 1 {
		t.Fatal("The image did not go with the message.")
	}
	r.open("alt+h", "Sent with an attachment.")
	r.Keys("e")
	r.See("The images that went with the message do not come back.")
	r.Shot("goback-image")
	r.yes("Go back to the message")
	r.field()
	r.Keys("end")
	r.Type(" Again.")
	r.Keys("enter")
	r.works("the conversation to go on without the image", func() bool {
		said := r.said(r.id())
		return r.answered() && strings.HasSuffix(said[len(said)-1], "Again.") && images() == 0
	})
}
