package fleet_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// work has the model start two subagents, one of which starts another. survey and count hold two of them until they close.
func work(m *harness.Model, survey, count chan struct{}) {
	m.On("Survey the parsers", harness.Say{Text: "Reading the folder first.", Tool: "read_file", Args: map[string]any{"path": "notes.txt"}},
		harness.Say{Until: survey, Text: "One more file.", Tool: "read_file", Args: map[string]any{"path": "more.txt"}}, harness.Say{Text: "Three parsers, all tested."})
	m.On("Check the tests", delegate(task{"goal": "Count the skipped tests"}), harness.Say{Text: "Two tests are skipped."})
	m.On("Count the skipped tests", harness.Say{Until: count, Text: "Two."})
	m.On("Start the work", delegate(task{"goal": "Survey the parsers"}, task{"goal": "Check the tests"}), harness.Say{Text: "They work on it."})
	m.On("List the open ends", harness.Say{Text: "None."})
	m.On("Look once more", delegate(task{"goal": "List the open ends"}), harness.Say{Text: "On it."})
	m.On("ASYNC DELEGATION", harness.Say{Text: "All done."})
}

// nested lets a subagent start others.
func nested(t *testing.T) func(string, link.Conn) {
	return func(_ string, conn link.Conn) { set(t, conn, "delegation.max_spawn_depth", "2") }
}

// running waits until n subagents work.
func running(r *harness.Rig, id string, n int) {
	r.T.Helper()
	count := func() int { return len(subagents(r, id).GetSubagents()) }
	still(r, fmt.Sprintf("%d subagents", n), func() string { return fmt.Sprintf("%d of them", count()) }, func() bool { return count() == n })
}

// ended waits until no subagent works and the fan-outs are saved.
func ended(r *harness.Rig, id string, saved int) []*agentv1.SpawnTree {
	r.T.Helper()
	var trees []*agentv1.SpawnTree
	still(r, "the saved subagents", func() string {
		now := subagents(r, id)
		all := []string{fmt.Sprintf("%d saved", len(trees))}
		for _, s := range now.GetCurrent().GetSubagents() {
			all = append(all, fmt.Sprintf("%s %s %d", s.GetGoal(), s.GetStatus(), s.GetToolCount()))
		}
		return strings.Join(all, ", ")
	}, func() bool {
		got, err := agent(r).Trees(background(r.T), &agentv1.TreesRequest{SessionId: id})
		if err != nil {
			r.T.Fatal(err)
		}
		trees = got.GetTrees()
		return len(trees) == saved && len(subagents(r, id).GetSubagents()) == 0
	})
	return trees
}

func status(r *harness.Rig, id, goal string) string {
	for _, s := range subagents(r, id).GetCurrent().GetSubagents() {
		if s.GetGoal() == goal {
			return s.GetStatus()
		}
	}
	return ""
}

func TestSubagents(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = nested(t)
			r, model := start(t, o)
			survey, count := make(chan struct{}), make(chan struct{})
			work(model, survey, count)
			say(r, "Start the work")
			id := session(r)
			running(r, id, 3)
			r.Keys("alt+u")
			r.See("3 running")
			r.See("Count the skipped tests")
			focused(r, "tree Subagents")
			r.Until("the server's limits", func() bool { return r.Shows("Up to 10 at once, 2 levels deep") })
			r.Shot("running-" + name)

			// The nested one folds away under the one that started it.
			r.Keys("down", "left")
			r.Gone("Count the skipped tests")
			r.Keys("right")
			r.See("Count the skipped tests")

			// Its transcript, live, in the whole panel.
			r.Keys("up", "enter")
			r.See("Find in the transcript")
			r.See("Reading the folder first.")
			r.Until("the keyboard on the transcript", func() bool { return strings.Contains(r.Focus(), "Transcript of Survey the parsers") })
			r.Shot("reading-" + name)

			// An empty instruction is not sent. A real one reaches the subagent's next request.
			do(r, "Steer")
			r.See("It reads this at its next step")
			r.Keys("enter")
			r.See("Steer the subagent")
			r.Type("Leave out the generated parser")
			r.Shot("steer-" + name)
			r.Keys("enter")
			r.Gone("It reads this at its next step")
			close(survey)
			still(r, "the instruction at the subagent", sending, func() bool {
				return asked(model, "Leave out the generated parser") || told(model, "Leave out the generated parser")
			})
			r.See("One more file.")
			r.Keys("2")
			r.See("Model")
			r.Shot("facts-" + name)

			// Esc comes back to the tree with the keyboard on it.
			r.Keys("esc")
			focused(r, "tree Subagents")

			// Stopping new ones, and letting them start.
			do(r, "Stop new ones")
			r.Until("the pause", func() bool { return subagents(r, id).GetPaused() })
			r.See("New subagents may not start.")
			r.Shot("paused-" + name)
			do(r, "Let new ones start")
			r.Until("the end of the pause", func() bool { return !subagents(r, id).GetPaused() })
			r.See("Up to 10 at once")

			// Stop the nested one, which holds the one above it.
			r.See("1 done") // What works comes first, so the one that ended is last.
			r.Keys("home", "down")
			do(r, "Stop")
			still(r, "the nested one to stop", sending, func() bool { return !live(r, id, "Count the skipped tests") })
			close(count)
			first := ended(r, id, 1)
			states := map[string]string{}
			loaded, err := agent(r).LoadTree(background(t), &agentv1.LoadTreeRequest{Path: first[0].GetPath()})
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range loaded.GetTree().GetSubagents() {
				states[s.GetGoal()] = s.GetStatus()
			}
			if states["Count the skipped tests"] != "interrupted" || states["Check the tests"] != "completed" || states["Survey the parsers"] != "completed" {
				t.Fatalf("The subagents ended as %v.", states)
			}
			r.See("stopped")
			r.Shot("ended-" + name)
		})
	}
}

// live reports whether a subagent with the goal runs or waits for its turn.
func live(r *harness.Rig, id, goal string) bool {
	for _, s := range subagents(r, id).GetSubagents() {
		if s.GetGoal() == goal {
			return true
		}
	}
	return false
}

func told(m *harness.Model, words string) bool {
	return strings.Contains(strings.Join(m.Told(), "\n"), words)
}

// TestSavedSubagents opens the fan-outs of two earlier replies, compares them, and opens the session one of the subagents ran in.
func TestSavedSubagents(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = nested(t)
			r, model := start(t, o)
			done := make(chan struct{})
			close(done)
			work(model, done, done)
			say(r, "Start the work")
			id := session(r)
			ended(r, id, 1)
			say(r, "Look once more")
			trees := ended(r, id, 2)

			r.Keys("alt+u", "2")
			r.See("List the open ends")
			focused(r, "listbox Earlier replies")
			r.Shot("earlier-" + name)
			// The server saves a subagent that waited for its turn with the zero time as its start, and then nothing is said of a duration.
			started := slices.ContainsFunc(trees, func(tree *agentv1.SpawnTree) bool { return tree.GetStarted().GetSeconds() > 0 })
			if !started && (r.Shows("subagent, ") || r.Shows("subagents, ")) {
				t.Fatalf("A reply without a known start shows a duration.\n%s", r.Text())
			}

			// The older one opens as the tree it was.
			r.Keys("down", "enter")
			r.See("Ended ")
			r.See("3 done")
			r.See("Count the skipped tests")
			focused(r, "tree Subagents")
			r.Shot("saved-" + name)
			for _, no := range []string{"Steer", "Stop X"} {
				if r.Shows(no) {
					t.Fatalf("A subagent that ended long ago offers %q.\n%s", no, r.Text())
				}
			}
			r.Keys("esc")
			focused(r, "listbox Earlier replies")

			// The older one against the newer one.
			do(r, "Compare")
			r.Keys("up")
			do(r, "Compare with the marked one")
			r.See("Two replies compared")
			r.See("Tool calls")
			r.Shot("compared-" + name)
			want, err := agent(r).CompareTrees(background(t), &agentv1.CompareTreesRequest{SessionId: id, Baseline: trees[1].GetPath(), Candidate: trees[0].GetPath()})
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range want.GetMetrics() {
				if !r.Shows(m.GetTitle()) {
					t.Errorf("The comparison lacks %s.", m.GetTitle())
				}
				if m.GetName() == "subagents" && (m.GetBaseline() != 3 || m.GetCandidate() != 1 || !r.Shows("-2")) {
					t.Errorf("The subagents compare as %v.\n%s", m, r.Text())
				}
			}
			r.Keys("esc")
			focused(r, "listbox Earlier replies")

			// The session of a subagent opens in the conversation.
			r.Keys("home", "enter")
			r.See("1 done")
			do(r, "Open session")
			tail, err := agent(r).Tail(background(t), &agentv1.TailRequest{SessionId: id, SubagentId: subagentOf(r, trees[0])})
			if err != nil {
				t.Fatal(err)
			}
			if tail.GetChildSessionId() == "" {
				t.Fatal("The subagent has no session.")
			}
			r.Until("the session of the subagent", func() bool { return r.Shows(tail.GetChildSessionId()) })
		})
	}
}

// subagentOf returns the ID of the first subagent of a saved tree.
func subagentOf(r *harness.Rig, tree *agentv1.SpawnTree) string {
	r.T.Helper()
	got, err := agent(r).LoadTree(background(r.T), &agentv1.LoadTreeRequest{Path: tree.GetPath()})
	if err != nil {
		r.T.Fatal(err)
	}
	return got.GetTree().GetSubagents()[0].GetId()
}

// TestSubagentsArriveWhileThePanelIsOpen starts them with the panel open and empty.
func TestSubagentsArriveWhileThePanelIsOpen(t *testing.T) {
	r, model := start(t, harness.Options{Prepare: nested(t)})
	hold := make(chan struct{})
	work(model, hold, hold)
	r.Type("Start the work")
	r.Keys("alt+u")
	r.See("No subagents")
	r.Shot("none")
	focused(r, "button Ask for subagents")
	r.TabTo("textbox", "Message")
	r.Keys("enter")
	id := session(r)
	r.Keys("esc", "alt+u")
	running(r, id, 3)
	r.See("Count the skipped tests")
	focused(r, "tree Subagents")
	close(hold)
	ended(r, id, 1)
}
