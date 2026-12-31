package fleet_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// judge answers what the server asks about a goal, which the scripted model leaves to it.
type judge struct {
	mu       sync.Mutex
	verdicts []string // The next ones. Without one the goal is not reached yet.
	down     string   // The model fails a request that is not streamed and holds this, which the server tries after a stream that failed.
	price    string   // What a token costs, which the list of models tells.
	terms    string   // The terms it writes, which it cannot when they are empty.
}

// before stands in front of model and passes on what is not about a goal.
func (j *judge) before(t *testing.T, model *harness.Model) {
	t.Helper()
	at, err := url.Parse(strings.TrimSuffix(model.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(at)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if j.price != "" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": "model-a", "object": "model",
				"pricing": map[string]string{"prompt": j.price, "completion": j.price}}}})
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if j.down != "" && strings.Contains(string(body), j.down) && !strings.Contains(string(body), `"stream":true`) {
			http.Error(w, `{"error":{"message":"The scripted model is overloaded."}}`, http.StatusServiceUnavailable)
			return
		}
		said, asked := j.answer(string(body))
		if !asked {
			pass.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "x", "object": "chat.completion", "model": "model-a",
			"choices": []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": said}, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 4, "total_tokens": 14}})
	}))
	t.Cleanup(server.Close)
	t.Cleanup(server.CloseClientConnections)
	model.URL = server.URL + "/v1"
}

func (j *judge) answer(request string) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case strings.Contains(request, "You are a strict judge"):
		if len(j.verdicts) == 0 {
			return `{"verdict": "continue", "reason": "There is more to do"}`, true
		}
		said := j.verdicts[0]
		j.verdicts = j.verdicts[1:]
		return said, true
	case strings.Contains(request, "plain-language objective into a structured"):
		return j.terms, true
	}
	return "", false
}

// TestGoalVerdicts has the model write the terms, and then follows the goal through every verdict: it waits, it is blocked, it is reached.
func TestGoalVerdicts(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			j := &judge{terms: `{"outcome": "The notes are sorted", "verification": "sort -c notes.txt passes", "constraints": "", "boundaries": "", "stop_when": ""}`,
				verdicts: []string{`{"verdict": "wait", "wait_for_seconds": 900, "reason": "The build runs"}`,
					`{"verdict": "blocked", "reason": "The notes are read only"}`, `{"verdict": "done", "reason": "They are sorted"}`}}
			r, model := start(t, o, j.before)
			model.On("Sort the notes", harness.Say{Text: "I sorted some of them."})
			r.Keys("f6")
			do(r, "Set a goal")
			r.See("What the agent achieves")
			r.Type("Sort the notes")
			r.Keys("tab", "space")
			r.TabTo("button", "Set the goal")
			r.Keys("enter")
			id := session(r)
			goalComes(r, id, "the terms the model wrote", func(g *agentv1.Goal) bool {
				return slices.Equal(terms(g), []string{"Outcome=The notes are sorted", "Verification=sort -c notes.txt passes"})
			})
			r.See("Outcome: The notes are sorted")

			still(r, "the wait", sending, func() bool { return controls(r, id).GetWait().GetType() == "until" })
			r.See("Waits until ")
			r.See("The build runs")
			r.See("Last verdict: has to wait")
			r.Shot("verdict-wait-" + name)
			focused(r, "listbox Goal and repeats")
			r.Keys("home")
			do(r, "Go on now")
			goalComes(r, id, "the goal to be blocked", func(g *agentv1.Goal) bool { return g.GetStatus() == "paused" && g.GetLastVerdict() == "blocked" })
			r.See("Last verdict: blocked. The notes are read only.")
			r.Shot("verdict-blocked-" + name)
			r.Keys("home")
			do(r, "Resume with 20 turns")
			goalComes(r, id, "the goal to be reached", func(g *agentv1.Goal) bool { return g == nil })
			r.See("No goal")
		})
	}
}

// TestGoalTermsAreNotWritten has the model fail at the terms. The goal is set all the same, and the notice says that it has none.
func TestGoalTermsAreNotWritten(t *testing.T) {
	r, model := start(t, harness.Options{}, new(judge).before)
	hold := make(chan struct{})
	defer close(hold)
	model.On("Sort the notes", harness.Say{Until: hold, Text: "Sorted."})
	r.Keys("f6")
	do(r, "Set a goal")
	r.See("What the agent achieves")
	r.Type("Sort the notes")
	r.Keys("tab", "space")
	r.TabTo("button", "Set the goal")
	r.Keys("enter")
	id := session(r)
	goalIs(r, id, "the goal", func(g *agentv1.Goal) bool { return g.GetText() == "Sort the notes" && len(terms(g)) == 0 })
	r.See("Could not draft a completion")
	r.Shot("terms-refused")
}

// TestGoalChecksRun lets the server run the checks of a goal: one whose frozen file changed, and one that fails.
func TestGoalChecksRun(t *testing.T) {
	project := t.TempDir()
	file := filepath.Join(project, "parser.txt")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("One parser.\n")
	t.Chdir(project)
	// A check runs once the goal looks reached.
	j := &judge{verdicts: slices.Repeat([]string{`{"verdict": "done", "reason": "It works"}`}, 20)}
	r, model := start(t, harness.Options{}, j.before)
	hold := make(chan struct{})
	model.On("Ship the parser", harness.Say{Until: hold, Text: "I begin."})
	model.On("quality gate failed", harness.Say{Text: "I try again."})
	r.Keys("f6")
	do(r, "Set a goal")
	r.See("What the agent achieves")
	r.Type("Ship the parser")
	r.Keys("ctrl+enter")
	id := session(r)
	focused(r, "listbox Goal and repeats")
	add := func(command, freeze string) {
		t.Helper()
		do(r, "Add check")
		r.See("The command runs in the folder")
		r.Type(command)
		r.Keys("tab")
		r.Type(freeze)
		r.Keys("ctrl+enter")
		goalIs(r, id, "the check "+command, func(g *agentv1.Goal) bool { return slices.Contains(gates(g), command) })
		r.Gone("The command runs in the folder")
	}
	add("true", "parser.txt")
	write("Another parser.\n")
	close(hold)
	goalComes(r, id, "the server to give up", func(g *agentv1.Goal) bool { return g.GetStatus() == "paused" })
	r.See("Something it keeps as it is changed")
	r.See("no attempts left")
	r.Shot("check-frozen")

	r.Keys("home", "down")
	do(r, "Remove")
	goalIs(r, id, "no checks", func(g *agentv1.Goal) bool { return len(g.GetGates()) == 0 })
	r.Gone("Something it keeps as it is changed")
	add("true", "")
	add("exit 3", "")
	r.Keys("home")
	do(r, "Resume with 20 turns")
	goalComes(r, id, "the server to give up again", func(g *agentv1.Goal) bool {
		return g.GetStatus() == "paused" && len(g.GetGates()) == 2 && g.GetGates()[1].GetExitCode() == 3
	})
	r.See("It failed with exit code 3, and it has no attempts")
	r.See("It passed when it last ran.")
	r.Shot("check-failed")
}
